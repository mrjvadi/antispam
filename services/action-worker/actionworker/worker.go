package actionworker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/mrjvadi/antispamV2/shared/botregistry"
	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/deadletter"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/publisher"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
	"github.com/mrjvadi/antispamV2/shared/scheduler"
	"github.com/mrjvadi/antispamV2/shared/tracer"
)

// Durable scheduled task types (prog.md §22) this worker knows how to run.
const (
	taskTypeDeleteMessage = "delete_message"
	taskTypeReopenGroup   = "reopen_group"
	// taskTypeRevertSetting backs prog.md §47's Temporary Rules/Permissions
	// (e.g. "lock links for 30 minutes"): a caller schedules a revert to
	// the group's settings as they were before a temporary change,
	// instead of applying that change permanently. Registered here (not a
	// new mechanism — this worker already owns the durable scheduler and
	// already holds a groupsettings.Store reference for auto-delete
	// resolution) even though, unlike this worker's other task types, it
	// needs no Telegram client at all.
	taskTypeRevertSetting = "revert_setting"
)

type deleteMessageTask struct {
	BotID     int64 `json:"bot_id"`
	ChatID    int64 `json:"chat_id"`
	MessageID int64 `json:"message_id"`
}

type reopenGroupTask struct {
	ChatID int64  `json:"chat_id"`
	Reason string `json:"reason"`
}

// revertSettingTask carries a full previous Settings snapshot rather than
// one field's old value — simpler than per-field reflection, at the cost
// that any other settings change made between scheduling and firing gets
// overwritten too. Acceptable for a first cut of temporary rules; a
// narrower per-field revert can replace this if that trade-off proves
// wrong in practice.
type revertSettingTask struct {
	GroupID  int64                  `json:"group_id"`
	Previous groupsettings.Settings `json:"previous"`
}

type Worker struct {
	js jetstream.JetStream
	// pub is used only for behavior-signal emission (plan 008 §7.3) — this
	// worker's own Telegram execution never goes through NATS. nil-safe
	// (emitBehaviorSignal no-ops) so tests constructing a bare Worker{}
	// don't need updating.
	pub       *publisher.Publisher
	store     *redisstore.Store
	pg        *pgstore.Store
	settings  *groupsettings.Store
	registry  *botregistry.Store
	dl        *deadletter.Store
	scheduler *scheduler.Store
	cfg       sharedcfg.NATSConfig
	// bots maps bot_id → telegram client
	bots   map[int64]*telegramClient
	botsMu sync.RWMutex
	// pending tracks in-flight count per bot — reported to the Bot Registry
	// as one of the Health Score factors (prog.md §8).
	pending map[int64]*atomic.Int64
	// autoDeleteSecs is the system-default fallback, used when a group has
	// no per-group override (> 0 deletes the bot's own warn/reply messages
	// this many seconds after sending them; 0 = disabled, keep messages).
	autoDeleteSecs int
	idempotencyTTL time.Duration
	// aggregationWindow is how long the Action Aggregator (prog.md §18)
	// buffers requests for the same decision before coalescing and
	// executing once. 0 disables aggregation (each request executes
	// immediately, as before).
	aggregationWindow time.Duration
	// adminReconcileEnabled/adminReconcileInterval back plan 037's admin
	// reconciliation sweep — disabled by default, see New().
	adminReconcileEnabled  bool
	adminReconcileInterval time.Duration
	// reconcileCursor rotates across pg.GetAllGroupIDs, one group per
	// sweep tick — safe without a mutex because taskTypeAdminReconcile's
	// fixed dedup key guarantees at most one instance of the handler ever
	// runs at a time (see adminreconcile.go).
	reconcileCursor int
	// chatStatusSweepEnabled/chatStatusSweepInterval back plan 050's
	// ChatFullInfo group-status sweep (Plan 017 Phase B, sub-step 2) —
	// disabled by default, same reasoning and same shape as
	// adminReconcileEnabled/adminReconcileInterval above.
	chatStatusSweepEnabled  bool
	chatStatusSweepInterval time.Duration
	// chatStatusCursor rotates across pg.GetAllGroupIDs independently of
	// reconcileCursor — the two sweeps run as separate scheduled tasks with
	// separate dedup keys, so each needs its own cursor (see
	// chatstatussweep.go).
	chatStatusCursor int
	// messageLifecycleReceiptsEnabled backs plan 015 Phase D items 4-5's
	// first live-wiring step (plans 057-063 built the pure policy/storage
	// layer with zero call sites; this is the first real one) — disabled
	// by default, same reasoning and same shape as adminReconcileEnabled/
	// chatStatusSweepEnabled above. messageCleanupDeadlineAfter bounds how
	// long past a message's own DeleteAfterSeconds a future cleanup-job
	// consumer (not built yet — see recordMessageReceipt's own doc
	// comment) is allowed to keep retrying before the job expires.
	messageLifecycleReceiptsEnabled bool
	messageCleanupDeadlineAfter     time.Duration
	// messageCleanupMetricsSweepEnabled/Interval back plan 015 Phase E's
	// shadow cleanup planner (child plan 070) — disabled by default, same
	// reasoning and same shape as chatStatusSweepEnabled/Interval above.
	// Purely a read (see messagecleanupmetrics.go), but still a new
	// periodic Postgres query across every group's jobs, so it gets the
	// same explicit-opt-in treatment as every other autonomous sweep.
	messageCleanupMetricsSweepEnabled  bool
	messageCleanupMetricsSweepInterval time.Duration
	log                                *logger.Logger
}

func New(
	js jetstream.JetStream,
	pub *publisher.Publisher,
	store *redisstore.Store,
	pg *pgstore.Store,
	settings *groupsettings.Store,
	registry *botregistry.Store,
	dl *deadletter.Store,
	sched *scheduler.Store,
	cfg sharedcfg.NATSConfig,
	log *logger.Logger,
) *Worker {
	// Parse bot tokens from env: BOT_TOKENS=token1,token2,...
	rawTokens := sharedcfg.Env("BOT_TOKENS", sharedcfg.Env("BOT_TOKEN", ""))
	tokens := splitCSV(rawTokens)

	bots := make(map[int64]*telegramClient, len(tokens))
	pending := make(map[int64]*atomic.Int64, len(tokens))

	for _, tok := range tokens {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			continue
		}
		client := newTelegramClient(tok, log)
		id := client.botID()
		if id == 0 {
			log.Warn("could not resolve bot ID for token — skipping", logger.String("token_prefix", tok[:min(8, len(tok))]+"..."))
			continue
		}
		bots[id] = client
		pending[id] = &atomic.Int64{}
		log.Info("bot registered", logger.Int64("bot_id", id))
	}

	if len(bots) == 0 {
		log.Fatal("no valid BOT_TOKENS configured")
	}

	return &Worker{
		js:                js,
		pub:               pub,
		store:             store,
		pg:                pg,
		settings:          settings,
		registry:          registry,
		dl:                dl,
		scheduler:         sched,
		cfg:               cfg,
		bots:              bots,
		pending:           pending,
		autoDeleteSecs:    sharedcfg.Int("AUTO_DELETE_SECS", 0),
		idempotencyTTL:    sharedcfg.Duration("ACTION_IDEMPOTENCY_TTL", 5*time.Minute),
		aggregationWindow: sharedcfg.Duration("ACTION_AGGREGATION_WINDOW", 300*time.Millisecond),
		// Disabled by default (plan 037): a real fleet-wide autonomous
		// group_admins mutation needs deliberate opt-in, matching plan
		// 028's precedent for any behavior change of this kind.
		adminReconcileEnabled:  sharedcfg.Bool("ADMIN_RECONCILE_ENABLED", false),
		adminReconcileInterval: sharedcfg.Duration("ADMIN_RECONCILE_INTERVAL", 60*time.Second),
		// Disabled by default (plan 050), matching plan 037's own precedent:
		// a periodic getChat call per group is a real, fleet-wide autonomous
		// behavior (new outbound Telegram calls + new writes to every
		// group's settings document) that needs deliberate opt-in, not a
		// silent default flip.
		chatStatusSweepEnabled:  sharedcfg.Bool("CHAT_STATUS_SWEEP_ENABLED", false),
		chatStatusSweepInterval: sharedcfg.Duration("CHAT_STATUS_SWEEP_INTERVAL", 60*time.Second),
		// Disabled by default (plan 015 Phase D), same reasoning as every
		// other autonomous behavior change above: this is the first real
		// write path for plans 057-063's message-lifecycle schema — a new
		// Postgres write on every successful ActionSendMessage/
		// ActionSendPhoto — and needs deliberate opt-in, not a silent
		// default flip. Existing ActionWarn auto-delete behavior is
		// completely unaffected either way (see recordMessageReceipt's own
		// doc comment).
		messageLifecycleReceiptsEnabled: sharedcfg.Bool("MESSAGE_LIFECYCLE_RECEIPTS_ENABLED", false),
		messageCleanupDeadlineAfter:     sharedcfg.Duration("MESSAGE_CLEANUP_DEADLINE_AFTER", 24*time.Hour),
		// Disabled by default (plan 015 Phase E), same reasoning as every
		// other autonomous sweep above.
		messageCleanupMetricsSweepEnabled:  sharedcfg.Bool("MESSAGE_CLEANUP_METRICS_SWEEP_ENABLED", false),
		messageCleanupMetricsSweepInterval: sharedcfg.Duration("MESSAGE_CLEANUP_METRICS_SWEEP_INTERVAL", 60*time.Second),
		log:                                log,
	}
}

func (w *Worker) Name() string { return "action-worker" }

// priorityConsumers defines the Priority Action Queue's three independent
// consumers (prog.md §19): critical gets more in-flight headroom so a burst
// of bans/deletes never has to wait on normal/low traffic; low gets a
// relaxed AckWait and a small cap so it can never starve the other two of
// consumer resources.
func (w *Worker) priorityConsumers() []struct {
	name          string
	filterSubject string
	ackWait       time.Duration
	maxAckPending int
} {
	return []struct {
		name          string
		filterSubject string
		ackWait       time.Duration
		maxAckPending int
	}{
		{"action-worker-critical", "action.queue.critical.>", w.cfg.AckWait, w.cfg.MaxAckPending * 2},
		{"action-worker-normal", "action.queue.normal.>", w.cfg.AckWait, w.cfg.MaxAckPending},
		{"action-worker-low", "action.queue.low.>", w.cfg.AckWait * 2, max(w.cfg.MaxAckPending/4, 10)},
	}
}

func (w *Worker) Start(ctx context.Context) error {
	var stops []func()
	for _, c := range w.priorityConsumers() {
		cons, err := w.js.CreateOrUpdateConsumer(ctx, models.StreamName, jetstream.ConsumerConfig{
			Name: c.name, Durable: c.name,
			FilterSubject: c.filterSubject,
			AckPolicy:     jetstream.AckExplicitPolicy,
			AckWait:       c.ackWait,
			MaxDeliver:    w.cfg.MaxDeliver,
			MaxAckPending: c.maxAckPending,
		})
		if err != nil {
			return fmt.Errorf("consumer %s: %w", c.name, err)
		}
		cc, err := cons.Consume(func(msg jetstream.Msg) {
			w.handle(ctx, msg)
		})
		if err != nil {
			return fmt.Errorf("consume %s: %w", c.name, err)
		}
		stops = append(stops, cc.Stop)
	}
	defer func() {
		for _, stop := range stops {
			stop()
		}
	}()

	// Start health reporter — updates the Bot Registry every 5s
	go w.reportHealth(ctx)

	// Register and run the durable scheduler (prog.md §22) — this worker
	// holds the Telegram clients every registered handler needs.
	if w.scheduler != nil {
		w.scheduler.Register(taskTypeDeleteMessage, w.handleDeleteMessageTask)
		w.scheduler.Register(taskTypeReopenGroup, w.handleReopenGroupTask)
		w.scheduler.Register(taskTypeRevertSetting, w.handleRevertSettingTask)
		w.scheduler.Register(models.TaskTypeCaptchaTimeout, w.handleCaptchaTimeoutTask)
		w.scheduler.Register(models.TaskTypePanelTimeout, w.handlePanelTimeoutTask)
		w.scheduler.Register(models.TaskTypeJoinRequestTimeout, w.handleJoinRequestTimeoutTask)
		w.scheduler.Register(models.TaskTypeEmergencyExpire, w.handleEmergencyExpireTask)
		w.scheduler.Register(models.TaskTypeScheduledPost, w.handleScheduledPostTask)
		w.scheduler.Register(models.TaskTypeNightModeCheck, w.handleNightModeCheckTask)
		w.scheduler.Register(models.TaskTypeLotteryDraw, w.handleLotteryDrawTask)
		if w.adminReconcileEnabled && w.pg != nil && w.settings != nil && w.registry != nil {
			w.scheduler.Register(taskTypeAdminReconcile, w.handleAdminReconcileTask)
			if err := w.scheduler.Schedule(ctx, taskTypeAdminReconcile, nil, time.Now().Add(w.adminReconcileInterval), scheduler.WithDedupKey(adminReconcileDedupKey)); err != nil {
				w.log.Warn("failed to schedule initial admin reconcile sweep", logger.Error(err))
			}
		}
		if w.chatStatusSweepEnabled && w.pg != nil && w.settings != nil && w.registry != nil {
			w.scheduler.Register(taskTypeChatStatusSweep, w.handleChatStatusSweepTask)
			if err := w.scheduler.Schedule(ctx, taskTypeChatStatusSweep, nil, time.Now().Add(w.chatStatusSweepInterval), scheduler.WithDedupKey(chatStatusSweepDedupKey)); err != nil {
				w.log.Warn("failed to schedule initial chat status sweep", logger.Error(err))
			}
		}
		if w.messageCleanupMetricsSweepEnabled && w.pg != nil {
			w.scheduler.Register(taskTypeMessageCleanupMetricsSweep, w.handleMessageCleanupMetricsSweepTask)
			if err := w.scheduler.Schedule(ctx, taskTypeMessageCleanupMetricsSweep, nil, time.Now().Add(w.messageCleanupMetricsSweepInterval), scheduler.WithDedupKey(messageCleanupMetricsSweepDedupKey)); err != nil {
				w.log.Warn("failed to schedule initial message cleanup metrics sweep", logger.Error(err))
			}
		}
		go w.scheduler.Run(ctx)
	}

	w.log.Info("action-worker started",
		logger.Int("bots", len(w.bots)),
	)

	<-ctx.Done()
	return nil
}

// IdempotencyKeyFor exposes idempotencyKeyFor for tests.
func IdempotencyKeyFor(req models.ActionRequest) string {
	return idempotencyKeyFor(req)
}

// idempotencyKeyFor returns the producer's key if it set one, otherwise
// derives a stable default from the request itself (prog.md §32): message-
// scoped actions key on group+message+action, user-scoped actions (ban/mute
// applied directly, not via a specific message) key on group+user+action,
// and global actions key on user+action since they have no single group.
func idempotencyKeyFor(req models.ActionRequest) string {
	if req.IdempotencyKey != "" {
		return req.IdempotencyKey
	}
	if req.Global {
		return fmt.Sprintf("global:%d:%s", req.UserID, req.Action)
	}
	if req.MessageID != 0 {
		return fmt.Sprintf("%d:%d:%s", req.GroupID, req.MessageID, req.Action)
	}
	return fmt.Sprintf("%d:%d:%s", req.GroupID, req.UserID, req.Action)
}

// capabilityFor maps an action to the Telegram admin right a candidate bot
// must hold to execute it (prog.md §9 — selection must verify the bot has
// the required capability, not just group membership).
func capabilityFor(action models.ActionType) botregistry.Capability {
	switch action {
	case models.ActionEditMessage:
		// No tracked capability bit — eligibility for this action is
		// "is the exact bot named by ActionRequest.BotID", enforced in
		// candidateBotsFor, not a Telegram admin right.
		return botregistry.CapNone
	case models.ActionDelete, models.ActionPurge:
		return botregistry.CapDelete
	case models.ActionBan, models.ActionKick, models.ActionUnban, models.ActionGlobalBan:
		return botregistry.CapBan
	case models.ActionMute, models.ActionUnlock, models.ActionLockGroup, models.ActionReopenGroup:
		return botregistry.CapRestrict
	case models.ActionApproveJoinRequest, models.ActionDeclineJoinRequest:
		// No tracked capability bit for "can invite users" — approving/
		// declining a join request needs that specific admin right, which
		// isn't one of botregistry's tracked bits; any bot recorded as a
		// group member is treated as eligible, same as Warn/unpin below.
		return botregistry.CapNone
	default:
		// Warn (send message), unpin: no tracked capability bit maps
		// cleanly — any bot recorded as a group member is eligible.
		return botregistry.CapNone
	}
}

func (w *Worker) handle(ctx context.Context, msg jetstream.Msg) {
	ctx = tracer.FromNATSHeaders(ctx, msg.Headers())
	ctx, span := tracer.Start(ctx, "handle")
	defer span.End()

	var req models.ActionRequest
	if err := json.Unmarshal(msg.Data(), &req); err != nil {
		w.log.Error("unmarshal action request", logger.Error(err))
		_ = msg.Term()
		return
	}

	subj := req.ActionSubject()

	// Action Aggregation (prog.md §18): buffer this request under a key
	// shared by every rule/service opining on the same message/user, so
	// e.g. message-analyzer's Delete+Warn and nsfw-scanner's Delete+Mute on
	// the same message coalesce into one Delete + the stronger of the two
	// punitive actions, instead of both executing independently. Disabled
	// (aggregationWindow == 0) falls straight through to normal handling.
	if w.store != nil && w.aggregationWindow > 0 && !req.SkipAggregation {
		if handled := w.aggregate(ctx, msg, req); handled {
			return
		}
	}

	// Action-execution idempotency (prog.md §32): a redelivered/duplicate
	// ActionRequest for the same decision becomes a no-op ack instead of a
	// second Telegram call. Every candidate bot shares the same key, so this
	// check happens once up front rather than per-candidate.
	if w.store != nil {
		key := idempotencyKeyFor(req)
		claimed, err := w.store.TryClaimActionIdempotency(ctx, key, w.idempotencyTTL)
		if err == nil && !claimed {
			w.log.Debug("action already claimed — skipping duplicate", logger.String("idempotency_key", key))
			_ = msg.Ack()
			return
		}
	}

	// Per-group pause check
	if paused, _ := w.store.IsGroupPaused(ctx, req.GroupID); paused {
		w.dl.HandleNak(ctx, msg, w.cfg.MaxDeliver, 10*time.Second, subj, nil)
		return
	}

	candidates, err := w.candidateBotsFor(ctx, req)
	if err != nil {
		w.log.Error("candidate bot lookup failed", logger.Error(err), logger.Int64("group_id", req.GroupID))
		w.dl.HandleNak(ctx, msg, w.cfg.MaxDeliver, 0, subj, err)
		return
	}
	if len(candidates) == 0 {
		w.log.Warn("no eligible action bot for group — retrying later",
			logger.Int64("group_id", req.GroupID), logger.String("action", string(req.Action)))
		w.dl.HandleNak(ctx, msg, w.cfg.MaxDeliver, 15*time.Second, subj, errors.New("no eligible action bot"))
		return
	}

	for _, botID := range candidates {
		w.botsMu.RLock()
		client, ok := w.bots[botID]
		w.botsMu.RUnlock()
		if !ok {
			continue // this worker instance doesn't hold that bot's token
		}

		w.pending[botID].Add(1)
		pendingActions.Inc()
		var sentRef TelegramMessageRef
		err := w.execute(ctx, client, req, &sentRef)
		w.pending[botID].Add(-1)
		pendingActions.Dec()

		if err == nil {
			actionsExecuted.WithLabelValues(string(req.Action), "ok").Inc()
			w.finish(ctx, msg, req, botID, "ok", sentRef)
			return
		}

		var tgErr *telegramError
		isTgErr := errors.As(err, &tgErr)
		class := ClassifyTelegramError(err)

		switch class {
		case ErrClassRateLimited:
			pause := time.Duration(tgErr.RetryAfter+5) * time.Second
			w.log.Warn("Telegram 429 — pausing group",
				logger.Int64("group_id", req.GroupID), logger.Duration("pause", pause))
			if err := w.store.PauseGroup(ctx, req.GroupID, pause); err != nil {
				// If this fails, the group never actually gets paused in
				// Redis, so other queued actions for it aren't held back
				// and may immediately re-trip the same 429 — worth its own
				// log line, not just implied by the pause-intent line above
				// (2026-08-10 audit fix).
				w.log.Warn("PauseGroup failed", logger.Error(err), logger.Int64("group_id", req.GroupID))
			}
			w.reportFlood(ctx, botID, tgErr.RetryAfter)
			rateLimitHits.Inc()
			w.dl.HandleNak(ctx, msg, w.cfg.MaxDeliver, pause, subj, err)
			return

		case ErrClassAlreadyApplied:
			w.log.Info("action already applied — treating as success",
				logger.String("action", string(req.Action)), logger.Int64("group_id", req.GroupID), logger.Error(err))
			actionsExecuted.WithLabelValues(string(req.Action), "already_applied").Inc()
			w.finish(ctx, msg, req, botID, "already_applied", TelegramMessageRef{})
			return

		case ErrClassPermanent:
			w.log.Warn("action cannot succeed — not retrying",
				logger.String("action", string(req.Action)), logger.Int64("group_id", req.GroupID), logger.Error(err))
			actionsExecuted.WithLabelValues(string(req.Action), "permanent").Inc()
			w.dl.Record(ctx, subj, msg.Data(), err)
			// Plan 011 §6.3: this is the one genuinely terminal failure this
			// worker reaches (no more retries, ever) — a retryable/rate-limited
			// Nak below is not terminal, so it stays silent. Published before
			// Term, matching §6.3's own before-Ack ordering requirement.
			w.publishActionOutcome(ctx, req, "failed", "permanent", 0)
			_ = msg.Term()
			return

		case ErrClassPermission:
			// Info, not Debug: a bot missing a required permission in a
			// specific group is a real, diagnosable setup problem (e.g. the
			// bot was never promoted to admin, or a specific right wasn't
			// granted) — silent by default (this project's default
			// LOG_LEVEL is Info) left this invisible even though the
			// overall action might still succeed via another candidate,
			// masking a per-bot misconfiguration an operator would want to
			// see and fix.
			w.log.Info("bot lacks permission for this action — trying next candidate",
				logger.Int64("bot_id", botID), logger.Int64("group_id", req.GroupID), logger.String("action", string(req.Action)))
			continue // next candidate

		default: // ErrClassRetryable
			w.log.Info("action failed on candidate — trying next",
				logger.Int64("bot_id", botID), logger.Int64("group_id", req.GroupID), logger.String("action", string(req.Action)), logger.Bool("is_telegram_error", isTgErr))
			continue // next candidate
		}
	}

	// Every candidate failed with a retryable/permission error.
	actionsExecuted.WithLabelValues(string(req.Action), "error").Inc()
	w.dl.HandleNak(ctx, msg, w.cfg.MaxDeliver, 0, subj, errors.New("all candidate bots failed"))
}

// candidateBotsFor returns eligible Action Bots for a request, falling back
// to any configured bot (old balancer-less behavior) when the Bot Registry
// isn't wired — keeps this worker usable in tests/dev without live infra.
func (w *Worker) candidateBotsFor(ctx context.Context, req models.ActionRequest) ([]int64, error) {
	if req.BotID != 0 {
		// Pinned to one exact bot (e.g. ActionEditMessage/ActionAnswerCallback
		// on a /panel message) — Telegram only accepts these from the bot
		// that owns the message/callback, so registry-based candidate
		// selection doesn't apply here at all.
		return []int64{req.BotID}, nil
	}
	if w.registry == nil {
		w.botsMu.RLock()
		defer w.botsMu.RUnlock()
		ids := make([]int64, 0, len(w.bots))
		for id := range w.bots {
			ids = append(ids, id)
		}
		return ids, nil
	}
	return w.registry.CandidateActionBots(ctx, req.GroupID, capabilityFor(req.Action))
}

// finish writes the audit log entry and acks the message — the shared tail
// of both the clean-success and already-applied-success paths.
func (w *Worker) finish(ctx context.Context, msg jetstream.Msg, req models.ActionRequest, botID int64, telegramResult string, sentRef TelegramMessageRef) {
	_ = w.pg.WriteAuditLog(ctx, pgstore.AuditEntry{
		GroupID:  req.GroupID,
		TargetID: req.UserID,
		Action:   string(req.Action),
		Reason:   req.Reason,
		Metadata: map[string]any{
			"message_id": req.MessageID,
			"bot_id":     botID,
			"global":     req.Global,
			"duration":   req.Duration,
		},
		RuleName:          req.RuleName,
		RuleVersion:       req.RuleVersion,
		Confidence:        req.Confidence,
		SelectedActionBot: botID,
		TelegramAPIResult: telegramResult,
		TraceID:           tracer.TraceIDFromContext(ctx),
	})
	w.forwardToLogChannel(ctx, req, botID)
	w.emitBehaviorSignal(ctx, req)
	// Plan 011 §6.3: published before Ack, matching that section's own
	// ordering requirement — telegramResult is finish's only caller-passed
	// disposition ("ok"/"already_applied"), reused directly as Outcome.
	// sentRef.MessageID is 0 for every action type except
	// ActionSendMessage/ActionSendPhoto (plan 015 §8 item 4) — carried
	// into ActionOutcomeEvent.SentMessageID, omitted when zero.
	w.publishActionOutcome(ctx, req, outcomeFromTelegramResult(telegramResult), "", sentRef.MessageID)
	// Plan 015 Phase D (items 4-5's "persist" half): disabled by default —
	// see messagereceipt.go's own doc comment for why this is purely
	// additive bookkeeping, not a replacement for ActionWarn's existing
	// auto-delete mechanism.
	if w.messageLifecycleReceiptsEnabled {
		w.recordMessageReceipt(ctx, req, sentRef)
	}
	if err := msg.Ack(); err != nil && !errors.Is(err, jetstream.ErrMsgAlreadyAckd) {
		w.log.Warn("ack failed", logger.Error(err))
	}
}

// sentRef, when non-nil, is populated with the sent message's
// TelegramMessageRef by the two action types that produce one
// (ActionSendMessage/ActionSendPhoto) — plan 015 §8 item 4. An optional
// out-pointer rather than a second return value everywhere: every other
// action type in this switch has nothing to report here, and threading a
// second return value through all ~18 of those branches for the 2 that
// actually need it would be a much larger, purely mechanical diff than
// the value case; callers that don't need the ref (candidateBotsFor's
// other two call sites) simply pass nil.
func (w *Worker) execute(ctx context.Context, client *telegramClient, req models.ActionRequest, sentRef *TelegramMessageRef) error {
	w.log.Info("executing action",
		logger.String("action", string(req.Action)),
		logger.Int64("group_id", req.GroupID),
		logger.Int64("user_id", req.UserID),
	)

	switch req.Action {
	case models.ActionDelete:
		return client.deleteMessage(ctx, req.GroupID, req.MessageID)

	case models.ActionPurge:
		return client.purgeMessages(ctx, req.GroupID, req.MessageIDs)

	case models.ActionBan:
		// plan 018 §Phase A native-first time contract: validate before
		// ever building an until_date, rather than silently letting an
		// out-of-Telegram's-forever-window value (1-29s) become an
		// unintended permanent ban. A validation failure here is a
		// producer bug that will never become valid on retry — same
		// "permanent failure, not retryable" classification the plan's
		// own action-execution state machine reserves for deterministic
		// errors (shared/pgstore/actionexecutions.go's ActionExecPermanentFailed).
		if err := models.ValidateDuration(req.Duration); err != nil {
			w.log.Warn("ban: invalid duration — not retrying", logger.Error(err), logger.Int64("group_id", req.GroupID), logger.Int64("user_id", req.UserID))
			return nil
		}
		var untilDate int64
		if req.Duration > 0 {
			untilDate = time.Now().Add(time.Duration(req.Duration) * time.Second).Unix()
		}
		if err := client.banUser(ctx, req.GroupID, req.UserID, untilDate, w.resolveBanRevokeMessages(ctx, req.GroupID)); err != nil {
			return err
		}
		w.clearMuteTracking(ctx, req.GroupID, req.UserID)
		return nil

	case models.ActionKick:
		if err := client.kickUser(ctx, req.GroupID, req.UserID); err != nil {
			return err
		}
		w.clearMuteTracking(ctx, req.GroupID, req.UserID)
		return nil

	case models.ActionUnban:
		return client.unbanUser(ctx, req.GroupID, req.UserID)

	case models.ActionMute:
		if err := models.ValidateDuration(req.Duration); err != nil {
			w.log.Warn("mute: invalid duration — not retrying", logger.Error(err), logger.Int64("group_id", req.GroupID), logger.Int64("user_id", req.UserID))
			return nil
		}
		until := time.Now().Add(time.Duration(req.Duration) * time.Second).Unix()
		if err := client.restrictUser(ctx, req.GroupID, req.UserID, until, false); err != nil {
			return err
		}
		w.recordMuteTracking(ctx, req)
		return nil

	case models.ActionUnlock:
		if err := client.restrictUser(ctx, req.GroupID, req.UserID, 0, true); err != nil {
			return err
		}
		w.clearMuteTracking(ctx, req.GroupID, req.UserID)
		return nil

	case models.ActionWarn:
		return w.sendWarnMessage(ctx, client, req.GroupID, locale.PlainEmoji("warn", "⚠️")+" "+req.Reason)

	case models.ActionLockGroup:
		return client.setChatPermissions(ctx, req.GroupID, false)

	case models.ActionReopenGroup:
		return client.setChatPermissions(ctx, req.GroupID, true)

	case models.ActionPromote:
		return client.promoteUser(ctx, req.GroupID, req.UserID, true)

	case models.ActionDemote:
		return client.promoteUser(ctx, req.GroupID, req.UserID, false)

	case models.ActionPin:
		return client.pinMessage(ctx, req.GroupID, req.MessageID, false)

	case models.ActionUnpin:
		if req.MessageID != 0 {
			return client.unpinMessage(ctx, req.GroupID, req.MessageID)
		}
		return client.unpinAllMessages(ctx, req.GroupID)

	case models.ActionGlobalBan:
		return w.executeGlobalBan(ctx, client, req)

	case models.ActionSendPhoto:
		msgID, err := client.sendPhotoResult(ctx, req.GroupID, req.PhotoFileID, req.Reason, req.ReplyMarkup)
		if err != nil {
			return err
		}
		if msgID == 0 {
			return errSendReturnedNoMessageID("sendPhoto")
		}
		if sentRef != nil {
			*sentRef = TelegramMessageRef{ChatID: req.GroupID, MessageID: msgID, SenderBotID: client.botID(), SentAt: time.Now()}
		}
		return nil

	case models.ActionSendMessage:
		// Always routed through sendMessageWithOptions now (plan 015 Phase
		// C, "send result parity") — it already returns the sent message's
		// id via callResult and already threads ReplyToMessageID through
		// the modern reply_parameters object, so the Ephemeral/plain split
		// that used to exist here (plan 018 §Phase D) collapses to one
		// path: SendOptions' own applyTo already omits every
		// ephemeral-only field when unset, so a non-ephemeral send takes
		// the exact same wire shape it always did except for one genuine
		// fix (see below).
		//
		// Real bug fixed here, found while doing this migration: the
		// eliminated sendMessageWithMarkup used the legacy flat
		// reply_to_message_id parameter, deprecated by Telegram in favor
		// of reply_parameters since Bot API 7.0 (this project targets
		// 10.2) — verified against 2 independent sources (python-telegram-
		// bot's own changelog and its API-7.0 migration PR), since
		// core.telegram.org is DNS-filtered here. /report is this
		// project's only producer that sets ReplyToMessageID; its replies
		// now use the same modern mechanism sendMessageWithOptions already
		// used correctly for the ephemeral path.
		msgID, err := client.sendMessageWithOptions(ctx, req.GroupID, req.Reason, SendOptions{
			ReplyMarkup:      req.ReplyMarkup,
			ReplyToMessageID: req.ReplyToMessageID,
			ReceiverUserID:   req.ReceiverUserID,
			CallbackQueryID:  req.CallbackQueryID,
		})
		if err != nil {
			return err
		}
		if msgID == 0 {
			return errSendReturnedNoMessageID("sendMessage")
		}
		if sentRef != nil {
			*sentRef = TelegramMessageRef{ChatID: req.GroupID, MessageID: msgID, SenderBotID: client.botID(), SentAt: time.Now()}
		}
		return nil

	case models.ActionEditMessage:
		return client.editMessageText(ctx, req.GroupID, req.MessageID, req.Reason, req.ReplyMarkup)

	case models.ActionAnswerCallback:
		return client.answerCallbackQuery(ctx, req.CallbackQueryID, req.Reason)

	case models.ActionApproveJoinRequest:
		return client.approveJoinRequest(ctx, req.GroupID, req.UserID)

	case models.ActionDeclineJoinRequest:
		return client.declineJoinRequest(ctx, req.GroupID, req.UserID)

	default:
		w.log.Warn("unknown action", logger.String("action", string(req.Action)))
		return fmt.Errorf("unknown action type %q", req.Action)
	}
}

// NewWithConfig creates a Worker driven by a typed Config.
func NewWithConfig(
	js jetstream.JetStream,
	pub *publisher.Publisher,
	store *redisstore.Store,
	pg *pgstore.Store,
	settings *groupsettings.Store,
	registry *botregistry.Store,
	dl *deadletter.Store,
	sched *scheduler.Store,
	cfg sharedcfg.NATSConfig,
	acfg Config,
	log *logger.Logger,
) *Worker {
	bots := make(map[int64]*telegramClient, len(acfg.BotTokens))
	pending := make(map[int64]*atomic.Int64, len(acfg.BotTokens))

	for _, tok := range acfg.BotTokens {
		client := newTelegramClient(tok, log)
		id := client.botID()
		if id == 0 {
			log.Warn("could not resolve bot ID — skipping token")
			continue
		}
		bots[id] = client
		pending[id] = &atomic.Int64{}
		log.Info("bot registered", logger.Int64("bot_id", id))
	}

	if len(bots) == 0 {
		log.Fatal("no valid bot tokens resolved")
	}

	return &Worker{
		js:                js,
		pub:               pub,
		store:             store,
		pg:                pg,
		settings:          settings,
		registry:          registry,
		dl:                dl,
		scheduler:         sched,
		cfg:               cfg,
		bots:              bots,
		pending:           pending,
		autoDeleteSecs:    acfg.AutoDeleteSecs,
		idempotencyTTL:    sharedcfg.Duration("ACTION_IDEMPOTENCY_TTL", 5*time.Minute),
		aggregationWindow: sharedcfg.Duration("ACTION_AGGREGATION_WINDOW", 300*time.Millisecond),
		log:               log,
	}
}
