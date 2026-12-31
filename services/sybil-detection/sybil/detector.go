package sybil

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/nats-io/nats.go/jetstream"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/publisher"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
	"github.com/mrjvadi/antispamV2/shared/scheduler"
	"github.com/mrjvadi/antispamV2/shared/tracer"
)

// taskTypeReopenGroup must match action-worker's own constant of the same
// name — action-worker is the one process that registers a handler and runs
// the scheduler poll loop; this service only ever calls Schedule.
const taskTypeReopenGroup = "reopen_group"

type reopenGroupTask struct {
	ChatID int64  `json:"chat_id"`
	Reason string `json:"reason"`
}

type Detector struct {
	js        jetstream.JetStream
	pub       *publisher.Publisher
	store     *redisstore.Store
	scheduler *scheduler.Store
	pg        *pgstore.Store
	// settings is the producer-gate read (group anti-spam switch,
	// dry-run, VIP/exempt/admin immunity). Nil means unknown: no
	// lockdown and no ban may be built (fail-closed).
	settings             groupsettings.SettingsGetter
	cfg                  sharedcfg.NATSConfig
	raidThreshold        int // joins per window before lockdown
	raidWindow           time.Duration
	lockDuration         time.Duration
	similarNameThreshold int // joins sharing a name base per window before lockdown (prog.md §6.6)
	log                  *logger.Logger
}

// Option configures a Detector. Variadic so existing callers keep
// compiling; a caller that does not pass WithSettings gets the
// fail-closed gate (no lockdown/ban) until it wires the settings store.
type Option func(*Detector)

// WithSettings wires the group-settings read the producer gate needs.
func WithSettings(settings groupsettings.SettingsGetter) Option {
	return func(d *Detector) { d.settings = settings }
}

func New(js jetstream.JetStream, pub *publisher.Publisher, store *redisstore.Store, sched *scheduler.Store, pg *pgstore.Store, cfg sharedcfg.NATSConfig, log *logger.Logger, opts ...Option) *Detector {
	d := &Detector{
		js:                   js,
		pub:                  pub,
		store:                store,
		scheduler:            sched,
		pg:                   pg,
		cfg:                  cfg,
		raidThreshold:        sharedcfg.Int("RAID_THRESHOLD", 10),
		raidWindow:           sharedcfg.Duration("RAID_WINDOW", 10*time.Second),
		lockDuration:         sharedcfg.Duration("LOCK_DURATION", 300*time.Second),
		similarNameThreshold: sharedcfg.Int("SIMILAR_NAME_THRESHOLD", 5),
		log:                  log,
	}
	for _, opt := range opts {
		opt(d)
	}
	return d
}

// lockdownGateOutcome is the pure producer gate for a raid lockdown and
// the triggering user's ban: "" allows both; anything else suppresses
// both. The group's anti-spam switch, dry-run, the triggering user's
// VIP/exempt/admin immunity in this group, and an unknown settings read
// all suppress (fix-court categories 1+6).
func lockdownGateOutcome(snap *groupsettings.Snapshot, settingsErr error, userID int64) string {
	// Shared three-state gate first: a degraded/default snapshot
	// (anti-spam on by default, immunity lists empty) is unknown.
	immunity := groupsettings.ProducerImmunityInSnapshot(snap, 0, userID, time.Now())
	switch {
	case settingsErr != nil || immunity.State == groupsettings.ImmunityUnknown:
		return "immunity_unknown"
	case !snap.Settings.AntiSpamEnabled:
		return "antispam_disabled"
	case immunity.State == groupsettings.ImmunityImmune:
		return "immune"
	case snap.Settings.DryRunEnabled:
		return "dry_run"
	}
	return ""
}

func (d *Detector) Name() string { return "sybil-detection" }

func (d *Detector) Start(ctx context.Context) error {
	cons, err := d.js.CreateOrUpdateConsumer(ctx, models.StreamName, jetstream.ConsumerConfig{
		Name: "sybil-detection", Durable: "sybil-detection",
		FilterSubject: models.SubjectChatAction,
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       d.cfg.AckWait,
		MaxDeliver:    d.cfg.MaxDeliver,
		MaxAckPending: d.cfg.MaxAckPending,
	})
	if err != nil {
		return fmt.Errorf("consumer: %w", err)
	}

	d.log.Info("sybil-detection started",
		logger.Int("raid_threshold", d.raidThreshold),
		logger.Duration("raid_window", d.raidWindow),
	)
	cc, err := cons.Consume(func(msg jetstream.Msg) { d.handle(ctx, msg) })
	if err != nil {
		return fmt.Errorf("consume: %w", err)
	}
	defer cc.Stop()
	<-ctx.Done()
	return nil
}

func (d *Detector) handle(ctx context.Context, msg jetstream.Msg) {
	start := time.Now()
	defer func() { handleDuration.Observe(time.Since(start).Seconds()) }()

	ctx = tracer.FromNATSHeaders(ctx, msg.Headers())
	ctx, span := tracer.Start(ctx, "handle")
	defer span.End()

	var event models.ChatActionEvent
	if err := json.Unmarshal(msg.Data(), &event); err != nil {
		_ = msg.Term()
		return
	}

	switch event.Action {
	case "join":
		d.handleJoin(ctx, event)
	case "bot_added":
		d.handleBotAdded(ctx, event)
	}

	_ = msg.Ack()
}

func (d *Detector) handleJoin(ctx context.Context, event models.ChatActionEvent) {
	joinsProcessed.Inc()

	// Increment join counter for this group in the time window
	count, err := d.store.IncrJoin(ctx, event.ChatID, d.raidWindow)
	if err != nil {
		d.log.Warn("IncrJoin failed", logger.Error(err))
		return
	}

	d.log.Debug("join event",
		logger.Int64("group_id", event.ChatID),
		logger.Int64("joins_in_window", count),
	)

	if count >= int64(d.raidThreshold) {
		if err := d.triggerRaidLockdown(ctx, event, fmt.Sprintf("raid detected: %d joins in %s", count, d.raidWindow)); err != nil {
			d.log.Error("raid lockdown failed", logger.Error(err), logger.Int64("group_id", event.ChatID))
		}
		return
	}

	// Similar-username/profile pattern signal (prog.md §6.6): a raid-bot
	// wave often shares a name base with a varying numeric suffix (e.g.
	// "user123", "user456") even when the plain join-burst count alone
	// hasn't yet crossed raidThreshold — a second, independent way to
	// reach the same lockdown.
	base := nameBase(event.Username)
	if base == "" {
		base = nameBase(event.FirstName)
	}
	if base == "" {
		return
	}
	nameCount, err := d.store.IncrNameBase(ctx, event.ChatID, base, d.raidWindow)
	if err != nil {
		d.log.Warn("IncrNameBase failed", logger.Error(err))
		return
	}
	if d.similarNameThreshold > 0 && nameCount >= int64(d.similarNameThreshold) {
		if err := d.triggerRaidLockdown(ctx, event, fmt.Sprintf("raid detected: %d joins sharing name pattern %q in %s", nameCount, base, d.raidWindow)); err != nil {
			d.log.Error("raid lockdown failed", logger.Error(err), logger.Int64("group_id", event.ChatID))
		}
	}
}

// triggerRaidLockdown is the shared response to either raid signal
// (join-burst or similar-username): pause the group, lock it, schedule an
// automatic reopen, ban the triggering user, and — when the join carried an
// invite link — flag that link (prog.md §34) so it can be reviewed or
// disabled.
func (d *Detector) triggerRaidLockdown(ctx context.Context, event models.ChatActionEvent, reason string) error {
	raidDetections.Inc()

	// Producer gate first: no pause, no lock, no reopen schedule, and no
	// ban when the group has anti-spam off or dry-run on, when the
	// triggering user is VIP/exempt/admin in this group, or when the
	// settings read is unknown.
	var snap *groupsettings.Snapshot
	var settingsErr error
	if d.settings == nil {
		settingsErr = fmt.Errorf("settings store unwired")
	} else {
		snap, settingsErr = d.settings.Get(ctx, event.ChatID)
	}
	if outcome := lockdownGateOutcome(snap, settingsErr, event.UserID); outcome != "" {
		d.log.Warn("raid lockdown suppressed by producer gate",
			logger.String("outcome", outcome),
			logger.Int64("group_id", event.ChatID),
			logger.Int64("user_id", event.UserID),
			logger.String("reason", reason),
		)
		if d.pg != nil {
			if err := d.pg.WriteAuditLog(ctx, pgstore.AuditEntry{
				GroupID:           event.ChatID,
				TargetID:          event.UserID,
				Action:            string(models.ActionLockGroup),
				Reason:            reason,
				RuleName:          "sybil",
				TelegramAPIResult: outcome,
				Metadata:          map[string]any{"producer": "sybil-detection"},
			}); err != nil {
				d.log.Warn("producer gate audit log write failed", logger.Error(err))
			}
		}
		return nil
	}

	d.log.Warn("RAID DETECTED — triggering group lockdown",
		logger.Int64("group_id", event.ChatID),
		logger.String("reason", reason),
	)

	// 1. Pause group in Redis so action workers back off
	if d.store != nil {
		if err := d.store.PauseGroup(ctx, event.ChatID, d.lockDuration); err != nil {
			d.log.Error("PauseGroup failed", logger.Error(err))
		}
	}

	// 2. Send lockdown action to the group's action queue
	lockReq := models.ActionRequest{
		GroupID:  event.ChatID,
		UserID:   event.UserID,
		Action:   models.ActionLockGroup,
		Reason:   reason,
		RuleName: "sybil",
		Producer: "sybil-detection/raid",
	}
	if err := d.pub.Publish(ctx, lockReq.ActionSubject(), lockReq); err != nil {
		d.log.Error("publish lockdown", logger.Error(err))
		return fmt.Errorf("publish lockdown: %w", err)
	}

	// Schedule an automatic reopen once the lockdown window passes — a
	// durable task (prog.md §22), not an in-process timer, so a
	// sybil-detection restart during the lockdown doesn't lose the reopen.
	if d.scheduler != nil {
		task := reopenGroupTask{ChatID: event.ChatID, Reason: "raid lockdown expired"}
		if err := d.scheduler.Schedule(ctx, taskTypeReopenGroup, task, time.Now().Add(d.lockDuration)); err != nil {
			d.log.Error("schedule reopen failed", logger.Error(err))
		}
	}

	// 3. Ban the triggering user. A publish failure is returned, never
	// swallowed: the caller logs it as a failed lockdown outcome.
	banReq := models.ActionRequest{
		GroupID:  event.ChatID,
		UserID:   event.UserID,
		Action:   models.ActionBan,
		Reason:   "raid participant",
		RuleName: "sybil",
		Producer: "sybil-detection/raid",
	}
	if err := d.pub.Publish(ctx, banReq.ActionSubject(), banReq); err != nil {
		d.log.Error("publish raid ban failed", logger.Error(err),
			logger.Int64("group_id", event.ChatID), logger.Int64("user_id", event.UserID))
		return fmt.Errorf("publish raid ban: %w", err)
	}

	// 4. Attribute the raid to its invite link, if this join came through
	// one — a flagged link can be reviewed or disabled, unlike a bare
	// join-count that says nothing about how the raid got in.
	if event.InviteLink != "" && d.pg != nil {
		if err := d.pg.FlagInviteLink(ctx, event.InviteLink); err != nil {
			d.log.Warn("FlagInviteLink failed", logger.Error(err), logger.Int64("group_id", event.ChatID))
		}
	}
	return nil
}

// nameBase strips a trailing run of digits/underscores from a
// lowercased, trimmed name — the shared prefix a batch of raid-bot
// accounts (e.g. "user123", "user456") is likely to have in common.
// Returns "" for a name that's all digits/underscore or empty, since that
// has no meaningful base to group by.
func nameBase(name string) string {
	base := strings.ToLower(strings.TrimSpace(name))
	base = strings.TrimRight(base, "0123456789_")
	return base
}

// NameBase exposes nameBase for tests.
func NameBase(name string) string { return nameBase(name) }

func (d *Detector) handleBotAdded(ctx context.Context, event models.ChatActionEvent) {
	// Log unauthorized bot additions for review
	d.log.Warn("bot added to group",
		logger.Int64("group_id", event.ChatID),
		logger.Int64("by_user", event.UserID),
	)
	// Future: check against whitelist, remove if unauthorized
}

// NewWithConfig creates a Detector driven by a typed Config.
func NewWithConfig(
	js jetstream.JetStream,
	pub *publisher.Publisher,
	store *redisstore.Store,
	sched *scheduler.Store,
	cfg sharedcfg.NATSConfig,
	acfg Config,
	log *logger.Logger,
	opts ...Option,
) *Detector {
	// A zero similar-name threshold would lock the group on the first
	// named join (nameCount >= 0 always): default it like New does.
	similarNameThreshold := acfg.SimilarNameThreshold
	if similarNameThreshold <= 0 {
		similarNameThreshold = 5
	}
	raidThreshold := acfg.RaidThreshold
	if raidThreshold <= 0 {
		raidThreshold = 10
	}
	d := &Detector{
		js:                   js,
		pub:                  pub,
		store:                store,
		scheduler:            sched,
		cfg:                  cfg,
		raidThreshold:        raidThreshold,
		raidWindow:           acfg.RaidWindow,
		lockDuration:         acfg.LockDuration,
		similarNameThreshold: similarNameThreshold,
		log:                  log,
	}
	for _, opt := range opts {
		opt(d)
	}
	return d
}
