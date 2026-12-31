package cmdhandler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"net/http"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/mrjvadi/antispamV2/shared/botregistry"
	"github.com/mrjvadi/antispamV2/shared/commandengine"
	"github.com/mrjvadi/antispamV2/shared/commands"
	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/deadletter"
	"github.com/mrjvadi/antispamV2/shared/features"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/mongostore"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/promclient"
	"github.com/mrjvadi/antispamV2/shared/publisher"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
	"github.com/mrjvadi/antispamV2/shared/safeobs"
	"github.com/mrjvadi/antispamV2/shared/scheduler"
	"github.com/mrjvadi/antispamV2/shared/tracer"
)

type Handler struct {
	js       jetstream.JetStream
	pub      *publisher.Publisher
	redis    *redisstore.Store
	pg       *pgstore.Store
	mongo    *mongostore.Store
	settings *groupsettings.Store
	// features is the fleet-wide capability kill-switch. Nil-safe: a nil
	// store reports everything enabled, so a Handler built without one
	// (unit tests) behaves exactly as before this existed.
	features *features.Store
	bots     *botregistry.Store
	dl       *deadletter.Store
	// sched backs the panel-inactivity auto-close (see publishPanelEdit/
	// schedulePanelTimeout) — nil-safe (schedulePanelTimeout no-ops) so
	// existing tests that construct a bare Handler{} don't need updating.
	sched    *scheduler.Store
	cfg      sharedcfg.NATSConfig
	dedupTTL time.Duration
	// botToken is used only for the read-only getChatMember lookup behind
	// /info's rank display — any configured bot that's a member of the
	// group works, this isn't the action-execution bot-selection path.
	botToken string
	// botUser/botUserOnce cache this bot's own @username from a single
	// getMe — see botUsername() in telegram.go.
	botUser     string
	botUserOnce sync.Once
	// botIDCache/botIDOnce cache this bot's own numeric id from a single
	// getMe — see botNumericID() in telegram.go. Deliberately separate
	// from botUser/botUserOnce above rather than one getMe call filling
	// both: sync.Once has no way to report which of two values it also
	// happened to populate on a given call, and the two caches already
	// have independent callers/failure-logging today.
	botIDCache int64
	botIDOnce  sync.Once
	httpClient *http.Client
	// rootSuperAdminIDs is /superpanel's root/bootstrap authorization tier
	// (SUPER_ADMIN_IDS, env-config, always trusted even if the database is
	// unreachable) — additional super admins the root tier grants live in
	// mongo instead (see superpanel.go's isSuperAdmin/isRootSuperAdmin).
	rootSuperAdminIDs map[int64]struct{}
	// settingsUIPilotEnabled backs Plan 020 Phase A's 3-pilot-page
	// integration (settingsuipanel.go) — disabled by default, matching
	// this project's unconditional "ships disabled by default" rule for
	// every new-behavior change. When false, the pilot's home-menu button
	// is not rendered at all (not just non-functional if pressed).
	settingsUIPilotEnabled bool
	// prom queries the Prometheus that already scrapes every service (see
	// infra/prometheus/prometheus.yml) — backs superpanel's dashboard
	// screen (dashboard.go). Never nil: promclient.New tolerates an
	// unreachable server and every call site treats a failed Query as
	// "unknown", not fatal.
	prom *promclient.Client
	// moderationEvidenceBatch* are the batch consumer's
	// (moderationevidencebatch.go) thresholds/knobs — same shape and same
	// reasoning as dispatcher's groupMemberBatch* fields (see
	// services/dispatcher/dispatcher/dispatcher.go's own doc comments),
	// just for moderation-evidence Postgres writes instead of group-member
	// ones. Defaults are deliberately smaller/slower than the group-member
	// consumer's 200/300ms: a row only exists per manual admin
	// ban/mute/kick/warn — a tiny fraction of message volume — so a small
	// batch size (25) comfortably drains under normal load, and a longer
	// max-wait (3s) is fine because only the periodic learning-worker
	// miner ever reads moderation_evidence (see recordModerationEvidence's
	// own doc comment) — a few extra seconds of staleness for a
	// periodically-mined table costs nothing.
	moderationEvidenceBatchSize          int
	moderationEvidenceBatchMaxWait       time.Duration
	moderationEvidenceBatchAckWait       time.Duration
	moderationEvidenceBatchMaxAckPending int
	log                                  *logger.Logger
	// Test seams for the immunity/audit/publish paths (immunity.go).
	// Nil in production: checkTargetImmunity reads the real settings
	// snapshot + Telegram, writeAudit writes to pgstore, publishChecked
	// publishes through h.pub, and the review-queue seams read/resolve
	// through pgstore. They exist because none of those stores can be
	// faked from this package, and the court-ordered refusal/counting
	// behavior must be regression-testable without live services.
	immunityLookup func(ctx context.Context, groupID, targetID int64) (immune bool, kind string, err error)
	dryRunLookup   func(ctx context.Context, groupID int64) (bool, error)
	auditWrite     func(ctx context.Context, entry pgstore.AuditEntry) error
	publishAction  func(ctx context.Context, subject string, req models.ActionRequest) error
	reviewList     func(ctx context.Context, groupID int64, limit int) ([]pgstore.ReviewQueueEntry, error)
	reviewResolve  func(ctx context.Context, id, resolvedBy int64, status string) (pgstore.ReviewQueueEntry, error)
	listPresent    func(ctx context.Context, groupID, targetID int64, kind string) (bool, error)
}

func New(js jetstream.JetStream, pub *publisher.Publisher, redis *redisstore.Store, pg *pgstore.Store, mongo *mongostore.Store, settings *groupsettings.Store, feats *features.Store, bots *botregistry.Store, dl *deadletter.Store, sched *scheduler.Store, cfg sharedcfg.NATSConfig, log *logger.Logger) *Handler {
	rawTokens := sharedcfg.Env("BOT_TOKENS", sharedcfg.Env("BOT_TOKEN", ""))
	firstToken, _, _ := strings.Cut(rawTokens, ",")

	// Declarative command engine (Phase 0, shared/commandengine): loads
	// and validates config/commands/**/*.yaml, wiring shared/commands.Get
	// to consult it before falling back to that package's own hardcoded
	// registry. configRoot defaults to "config" (this project's repo-root
	// layout, see config/'s own directory structure) — override with
	// COMMAND_ENGINE_CONFIG_DIR for a deployment that ships it elsewhere.
	// Fail-closed by construction: a missing/unreadable directory just
	// means the new registry never matches anything, so every command
	// (including ban) keeps running through the old system unchanged —
	// this is never fatal to startup.
	if err := commandengine.Init(sharedcfg.Env("COMMAND_ENGINE_CONFIG_DIR", "config"), log); err != nil {
		log.Warn("commandengine: init did not find a usable config directory — every command falls back to the old registry", logger.Error(err))
	}

	// /setup's group-type profiles (2026-08-29, "بیرون از کد باشه داخل ی
	// yaml", then "فایل بندی کن"): config/profiles/setup/*.yaml, one file
	// per profile, under the exact same config/ root as commandengine.Init
	// right above — see setupprofiles.go's own doc comment. Fail-open,
	// same discipline: a missing/broken catalog just means every /setup
	// command keeps running on the one safe "chat" profile
	// (defaultSetupProfiles), never fatal to startup.
	if err := loadSetupProfiles(sharedcfg.Env("COMMAND_ENGINE_CONFIG_DIR", "config")); err != nil {
		log.Warn("setup profiles: could not load config/profiles/setup — falling back to the built-in \"chat\" profile only", logger.Error(err))
	}

	// moderationEvidenceBatchMaxAckPending is clamped to at least
	// moderationEvidenceBatchSize — same JetStream constraint dispatcher's
	// groupMemberBatchMaxAckPending guards against (see its own doc
	// comment).
	moderationEvidenceBatchSize := sharedcfg.Int("MODERATION_EVIDENCE_BATCH_SIZE", 25)
	if moderationEvidenceBatchSize < 1 {
		moderationEvidenceBatchSize = 1
	}
	moderationEvidenceBatchMaxAckPending := sharedcfg.Int("MODERATION_EVIDENCE_BATCH_MAX_ACK_PENDING", 250)
	if moderationEvidenceBatchMaxAckPending < moderationEvidenceBatchSize {
		moderationEvidenceBatchMaxAckPending = moderationEvidenceBatchSize
	}

	return &Handler{
		js:                                   js,
		pub:                                  pub,
		redis:                                redis,
		pg:                                   pg,
		mongo:                                mongo,
		settings:                             settings,
		features:                             feats,
		bots:                                 bots,
		dl:                                   dl,
		sched:                                sched,
		cfg:                                  cfg,
		dedupTTL:                             sharedcfg.Duration("REDIS_DEDUP_TTL", 120*time.Second),
		botToken:                             strings.TrimSpace(firstToken),
		httpClient:                           &http.Client{Timeout: 10 * time.Second},
		rootSuperAdminIDs:                    parseSuperAdminIDs(sharedcfg.Env("SUPER_ADMIN_IDS", "")),
		settingsUIPilotEnabled:               sharedcfg.Bool("SETTINGSUI_PILOT_ENABLED", false),
		prom:                                 promclient.New(sharedcfg.Env("PROMETHEUS_URL", "http://prometheus:9090")),
		moderationEvidenceBatchSize:          moderationEvidenceBatchSize,
		moderationEvidenceBatchMaxWait:       sharedcfg.Duration("MODERATION_EVIDENCE_BATCH_MAX_WAIT", 3*time.Second),
		moderationEvidenceBatchAckWait:       sharedcfg.Duration("MODERATION_EVIDENCE_BATCH_ACK_WAIT", 60*time.Second),
		moderationEvidenceBatchMaxAckPending: moderationEvidenceBatchMaxAckPending,
		log:                                  log,
	}
}

func (h *Handler) Name() string { return "command-handler" }

type commandInvocationContextKey struct{}

type commandInvocation struct {
	chatID    int64
	messageID int64
}

func withCommandInvocation(ctx context.Context, chatID, messageID int64) context.Context {
	if messageID == 0 {
		return ctx
	}
	return context.WithValue(ctx, commandInvocationContextKey{}, commandInvocation{chatID: chatID, messageID: messageID})
}

func replyToCommandInvocation(ctx context.Context, req models.ActionRequest) models.ActionRequest {
	invocation, ok := ctx.Value(commandInvocationContextKey{}).(commandInvocation)
	if !ok || invocation.messageID == 0 || req.GroupID != invocation.chatID || req.ReplyToMessageID != 0 {
		return req
	}
	if req.Action == models.ActionSendMessage || req.Action == models.ActionSendPhoto {
		req.ReplyToMessageID = invocation.messageID
	}
	return req
}

// publishBestEffort is the standard wrapper for every fire-and-forget
// publish this package makes (replies, confirmations, cleanup deletes,
// the actual moderation action requests behind /warn, review-queue
// approvals, federation/global fan-out, ...) — found via a whole-codebase
// audit (2026-08-10) that every one of these ~54 call sites discarded
// the publish error with a bare `_ =`, completely invisible even in a
// debug-level run. This does not add a retry (matching this project's
// existing best-effort convention for these publishes — see
// publishActionOutcome's identical non-blocking rationale elsewhere in
// this codebase) — it only makes the failure visible instead of silent.
// For a models.ActionRequest specifically (the majority of call sites,
// including primary moderation actions, not just UI replies), the log
// line carries the action type and target group so an operator can tell
// exactly what silently failed to happen.
func (h *Handler) publishBestEffort(ctx context.Context, subject string, v any) {
	if req, ok := v.(models.ActionRequest); ok {
		// Named service delete (court §1.2): deleting the admin's own
		// command message or the bot's own panel message is service
		// cleanup, not punishment — stamp the exact producer for the
		// reason so the final gate can tell it apart from a punitive
		// delete of a user's message. "panel closed" is panel cleanup,
		// not command cleanup (round-2 fix: it previously carried the
		// misleading command-cleanup stamp).
		if req.Action == models.ActionDelete && req.Producer == "" {
			switch req.Reason {
			case "command message cleanup", "disabled command invocation":
				req.Producer = models.ProducerServiceCommandCleanup
			case "panel closed":
				req.Producer = models.ProducerServicePanelCleanup
			}
			if req.Producer != "" && req.AuthorID == 0 {
				req.AuthorID = req.UserID
			}
		}
		req = replyToCommandInvocation(ctx, req)
		if req.Action == models.ActionDelete && req.Reason == "command message cleanup" && req.DeleteAfterSeconds == 0 {
			var publish bool
			req, publish = withCommandCleanupDelay(req, h.commandCleanupSeconds(ctx, req.GroupID))
			if !publish {
				return
			}
		}
		v = req
	}
	if h.publishAction != nil {
		if req, ok := v.(models.ActionRequest); ok {
			_ = h.publishAction(ctx, subject, req)
			return
		}
	}
	if h.pub == nil {
		return
	}
	if err := h.pub.Publish(ctx, subject, v); err != nil {
		if req, ok := v.(models.ActionRequest); ok {
			h.log.Warn("publish failed", logger.Error(err), logger.String("subject", subject),
				logger.String("action", string(req.Action)), logger.Int64("group_id", req.GroupID))
			return
		}
		h.log.Warn("publish failed", logger.Error(err), logger.String("subject", subject))
	}
}

func (h *Handler) commandCleanupSeconds(ctx context.Context, groupID int64) int {
	if h.settings != nil {
		if snap, err := h.settings.Get(ctx, groupID); err == nil {
			return snap.Settings.CommandCleanupSecs
		}
	}
	return groupsettings.DefaultCommandCleanupSecs
}

func withCommandCleanupDelay(req models.ActionRequest, configuredSeconds int) (models.ActionRequest, bool) {
	if configuredSeconds <= 0 {
		return req, false
	}
	req.DeleteAfterSeconds = configuredSeconds
	return req, true
}

func (h *Handler) Start(ctx context.Context) error {
	cons, err := h.js.CreateOrUpdateConsumer(ctx, models.StreamName, jetstream.ConsumerConfig{
		Name: "command-handler", Durable: "command-handler",
		FilterSubject: models.SubjectCommand,
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       h.cfg.AckWait,
		MaxDeliver:    h.cfg.MaxDeliver,
		MaxAckPending: h.cfg.MaxAckPending,
	})
	if err != nil {
		return fmt.Errorf("consumer: %w", err)
	}

	panelCons, err := h.js.CreateOrUpdateConsumer(ctx, models.StreamName, jetstream.ConsumerConfig{
		Name: "command-handler-panel", Durable: "command-handler-panel",
		FilterSubject: models.SubjectPanelCallback,
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       h.cfg.AckWait,
		MaxDeliver:    h.cfg.MaxDeliver,
		MaxAckPending: h.cfg.MaxAckPending,
	})
	if err != nil {
		return fmt.Errorf("panel consumer: %w", err)
	}

	h.log.Info("command-handler started")
	cc, err := cons.Consume(func(msg jetstream.Msg) { h.handle(ctx, msg) })
	if err != nil {
		return fmt.Errorf("consume: %w", err)
	}
	defer cc.Stop()

	panelCC, err := panelCons.Consume(func(msg jetstream.Msg) { h.handlePanelMsg(ctx, msg) })
	if err != nil {
		return fmt.Errorf("panel consume: %w", err)
	}
	defer panelCC.Stop()

	// Third, independent JetStream consumer (Lever 2 batching, Bucket C
	// item 2) — same "one Consume/Fetch loop per data path" shape as the
	// command/panel pair above and as dispatcher's own raw-update/
	// group-member-batch pair. Runs in its own goroutine so a slow or
	// stalled Postgres batch write never blocks command/panel handling.
	moderationEvidenceBatchDone := make(chan struct{})
	go func() {
		defer close(moderationEvidenceBatchDone)
		h.runModerationEvidenceBatchConsumer(ctx)
	}()

	<-ctx.Done()
	// Wait for the batch consumer's own loop to notice ctx.Done() (bounded
	// by moderationEvidenceBatchMaxWait between checks) and finish any
	// in-flight Ack/Nak calls before returning — same reasoning as
	// dispatcher's own <-groupMemberBatchDone wait.
	<-moderationEvidenceBatchDone
	return nil
}

// modActionConfirmKey maps an ActionType mapCommandToAction can produce to
// its confirmation locale key — found missing entirely via a reference-bot
// (DigiAnti/Rose/GroupHelp) comparison (2026-08-10): ban/unban/kick/mute/
// unmute/promote/demote/lock/unlock previously produced zero Telegram-
// facing message, only the restriction/removal itself. ActionLockGroup/
// ActionReopenGroup's keys take no target-user argument (see handle()'s
// own call site) since /lock and /unlock are group-scoped, not per-user.
var modActionConfirmKey = map[models.ActionType]string{
	models.ActionBan:         "cmd.mod_ban_done",
	models.ActionUnban:       "cmd.mod_unban_done",
	models.ActionKick:        "cmd.mod_kick_done",
	models.ActionMute:        "cmd.mod_mute_done",
	models.ActionUnlock:      "cmd.mod_unmute_done", // ActionUnlock = unmute one user, see its own doc comment in shared/models
	models.ActionPromote:     "cmd.mod_promote_done",
	models.ActionDemote:      "cmd.mod_demote_done",
	models.ActionLockGroup:   "cmd.mod_lock_done",
	models.ActionReopenGroup: "cmd.mod_unlock_done",
}

func (h *Handler) handle(ctx context.Context, msg jetstream.Msg) {
	start := time.Now()
	defer func() { handleDuration.Observe(time.Since(start).Seconds()) }()

	ctx = tracer.FromNATSHeaders(ctx, msg.Headers())
	ctx, span := tracer.Start(ctx, "handle")
	defer span.End()

	var event models.CommandEvent
	if err := json.Unmarshal(msg.Data(), &event); err != nil {
		_ = msg.Term()
		return
	}
	ctx = withCommandInvocation(ctx, event.ChatID, event.MessageID)

	// Dedup
	if dup, _ := h.redis.IsDuplicate(ctx, event.ChatID, event.MessageID, h.dedupTTL); dup {
		_ = msg.Ack()
		return
	}

	// ── Fleet-wide feature kill-switch (shared/features) ──────────────────────
	// The owner-level layer above the per-group policy below: when a
	// capability is switched off in /superpanel it stops existing for
	// everyone, in every group and in private chat alike, so this is
	// checked first and without the ChatID<0 restriction.
	//
	// Silently acked, exactly like an unrecognized command: a switched-off
	// feature should look absent, not forbidden. Telling a user "that is
	// disabled" would advertise a capability they cannot have and invite
	// them to ask an admin who also cannot grant it.
	if h.features != nil && !h.features.CommandEnabled(ctx, event.Command) {
		commandsProcessed.WithLabelValues(event.Command, "feature_disabled").Inc()
		_ = msg.Ack()
		return
	}

	// ── Disabled-command policy (plan 008 §8.7) — checked before anything
	// else, including permission, so a disabled command never even reaches
	// its own handler. Only applies inside a group (ChatID < 0); private-
	// chat commands like /panel's PV flow have no group policy to check.
	if event.ChatID < 0 {
		if disabled, deleteInvocation := h.isCommandDisabledForGroup(ctx, event.ChatID, event.Command); disabled {
			if deleteInvocation {
				cleanup := models.ActionRequest{
					GroupID: event.ChatID, UserID: event.UserID, MessageID: event.MessageID,
					Action: models.ActionDelete, Reason: "disabled command invocation",
				}
				h.publishBestEffort(ctx, cleanup.ActionSubject(), cleanup)
			}
			_ = msg.Ack()
			return
		}
	}

	// ── Setup command (bootstraps default group settings) ─────────────────────
	// Handled before the generic permission gate below: a brand-new group has
	// no synced admin list yet, so gating /setup the same as other settings
	// commands would make it unusable exactly when it's needed for bootstrap.
	// /start — private-chat onboarding. Placed with /setup, before the
	// generic permission gate: someone opening a DM for the first time is
	// in no group and has no permissions to check.
	if event.Command == string(commands.Start) {
		h.handleStartCommand(ctx, event)
		_ = msg.Ack()
		return
	}

	if category, ok := setupPresetCommands[commands.ID(event.Command)]; ok {
		h.handleSetupCommand(ctx, event, category, false)
		_ = msg.Ack()
		return
	}

	if category, ok := reinstallPresetCommands[commands.ID(event.Command)]; ok {
		h.handleSetupCommand(ctx, event, category, true)
		_ = msg.Ack()
		return
	}

	// ── /panel from a private chat (no group context yet — see panelpv.go) ────
	// Same reasoning as /setup above: event.ChatID here is the private chat
	// (Telegram guarantees positive ids for private chats, negative for
	// groups/supergroups/channels — dispatcher.routePrivateAdminCommand is
	// the only path that ever publishes a Panel CommandEvent with a
	// positive ChatID, so this check is unambiguous), never a group, so
	// the generic CanManageLocks(ctx, ChatID, ...) gate below would always
	// reject it. handlePanelCommandPV asks its own authorization question
	// instead — does this user manage any group at all — and re-verifies
	// the specific group again on every subsequent button press.
	if event.Command == string(commands.Panel) && event.ChatID > 0 {
		h.handlePanelCommandPV(ctx, event)
		_ = msg.Ack()
		return
	}

	// ── /superpanel (bot-owner/developer surface, see superpanel.go) ──────────
	// Same "handled specially, bypasses the generic gate" precedent as
	// /setup and /panel's PV entry above: this isn't a groupsettings
	// capability at all, so CanManageLocks(ctx, ChatID, ...) below has
	// nothing to check it against. handleSuperPanelCommand asks its own
	// authorization question instead (SUPER_ADMIN_IDS).
	if event.Command == string(commands.SuperPanel) {
		h.handleSuperPanelCommand(ctx, event)
		_ = msg.Ack()
		return
	}
	if event.Command == string(commands.AddSuperAdmin) {
		h.handleAddSuperAdminCommand(ctx, event)
		_ = msg.Ack()
		return
	}
	if event.Command == string(commands.RemoveSuperAdmin) {
		h.handleRemoveSuperAdminCommand(ctx, event)
		_ = msg.Ack()
		return
	}

	// ── /global* (fan-out across every group, see globaladmin.go) ─────────────
	switch event.Command {
	case string(commands.GlobalBan):
		h.handleGlobalBanCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.GlobalUnban):
		h.handleGlobalUnbanCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.GlobalMute):
		h.handleGlobalMuteCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.GlobalUnmute):
		h.handleGlobalUnmuteCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.GlobalExempt):
		h.handleGlobalExemptCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.GlobalUnexempt):
		h.handleGlobalUnexemptCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.GlobalTitle):
		h.handleGlobalTitleCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.GlobalBroadcast):
		h.handleGlobalBroadcastCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.GlobalPause):
		h.handleGlobalPauseCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.GlobalResume):
		h.handleGlobalResumeCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.Userbotlogin):
		h.handleUserbotloginCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.JoinToLink):
		h.handleJoinToLinkCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.JoinAllBots):
		h.handleJoinAllBotsCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.FindUser):
		h.handleFindUserCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.FindGroup):
		h.handleFindGroupCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.Ping):
		h.handlePingCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.Bot):
		h.handleBotCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.BotStatus):
		h.handleBotStatusCommand(ctx, event)
		_ = msg.Ack()
		return
	}

	// ── Rules / Report (public, read-only or member-usable — no admin
	// permission required, so both bypass the generic gate below entirely,
	// same "handled specially" precedent as /global* above) ───────────────────
	if event.Command == string(commands.Rules) {
		h.handleRulesCommand(ctx, event)
		_ = msg.Ack()
		return
	}
	if event.Command == string(commands.Report) {
		h.handleReportCommand(ctx, event)
		_ = msg.Ack()
		return
	}

	// ── Points/Lottery public commands (plan 008 §14.1/§14.2) — any
	// member usable, no admin permission, same "handled specially"
	// precedent as Rules/Report above. ──────────────────────────────────
	switch event.Command {
	case string(commands.Points):
		h.handlePointsCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.Leaderboard):
		h.handleLeaderboardCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.Checkin):
		h.handleCheckinCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.JoinLottery):
		h.handleJoinLotteryCommand(ctx, event)
		_ = msg.Ack()
		return
	}

	// ── Admin permission check (named capability, via groupsettings) ──────────
	requiredPerm := h.requiredPermission(event.Command)
	allowed, err := h.checkCapability(ctx, event.ChatID, event.UserID, requiredPerm, event.IsAnonymousAdmin)
	if err != nil {
		commandsProcessed.WithLabelValues(event.Command, "error").Inc()
		h.log.Warn("admin check failed — denying", logger.Error(err))
		_ = msg.Ack()
		return
	}
	if !allowed {
		commandsProcessed.WithLabelValues(event.Command, "denied").Inc()
		// Info, not Debug: this project's default LOG_LEVEL is Info, so a
		// Debug-only line here left every permission denial completely
		// invisible in a normal run — no error, no user-facing reply
		// either (permission denials on plain commands are silent by
		// design, unlike /panel's own callback path, which does answer
		// with cmd.panel_no_permission), so this was the only trace at all.
		h.log.Info("non-admin command attempt",
			logger.String("cmd", event.Command),
			logger.Int64("user_id", event.UserID),
			logger.Int64("group_id", event.ChatID),
		)
		// Court category 7: a rejected command for a KNOWN admin gets a
		// short reason (here: permission). Silence stays for strangers,
		// so the bot does not advertise capabilities to non-admins.
		if event.ChatID < 0 && h.isKnownAdmin(ctx, event.ChatID, event.UserID, event.IsAnonymousAdmin) {
			reply := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage,
				Reason: locale.T(h.langFor(ctx, event.ChatID), "cmd.panel_no_permission")}
			h.publishBestEffort(ctx, reply.ActionSubject(), reply)
		}
		_ = msg.Ack()
		return
	}
	commandsProcessed.WithLabelValues(event.Command, "allowed").Inc()

	// ── Echo («اکو») — admin-only by virtue of reaching this point at all.
	if event.Command == string(commands.Echo) {
		h.handleEchoCommand(ctx, event)
		_ = msg.Ack()
		return
	}

	// ── Warn limit + escalation («تنظیم اخطار») ──────────────────────────────
	if event.Command == string(commands.WarnSettings) {
		h.handleWarnSettingsCommand(ctx, event)
		_ = msg.Ack()
		return
	}

	// ── Anti-Betrayal («ضد خیانت», plan 090) — owner-only, see its own
	// handler doc comment for the permission-gating rationale.
	if event.Command == string(commands.AntiBetraySettings) {
		h.handleAntiBetraySettingsCommand(ctx, event)
		_ = msg.Ack()
		return
	}

	// ── Set/clear custom title/nickname — MIGRATED (Phase 4, "custom_title"
	// kind, config/commands/users/{settitle,cleartitle}.yaml). Used to be
	// dispatched right here, ahead of the declarative engine's own hand-off
	// point (the `commandengine.LookupDefinition` check further down this
	// function) — same "needed its early intercept actually removed"
	// situation as exempt/unexempt/addvip/removevip below, or the new
	// engine path would have been unreachable dead code. The two blocks
	// that used to be here were a straight `h.handleSetTitleCommand(ctx,
	// event)` / `h.handleClearTitleCommand(ctx, event)` call each — still
	// the same real functions the new engine calls via TitleDeps — see
	// commandengine.go's own engineTitleDeps.

	// ── Exempt/unexempt/addvip/removevip (معاف، اعضای ویژه — no Telegram
	// action, just a DB write) — MIGRATED (Phase 3, "list_membership" kind,
	// config/commands/users/{exempt,unexempt,addvip,removevip}.yaml). These
	// four used to be dispatched right here, ahead of the declarative
	// engine's own hand-off point (the `commandengine.LookupDefinition`
	// check further down this function) — unlike ban/mute/kick/.../
	// lock/unlock, whose only old dispatch lived INSIDE the generic tail
	// AFTER that hand-off point, so migrating them needed no deletion here
	// at all. These four needed their early intercept actually removed, or
	// the new engine path would have been unreachable dead code: this
	// comment marks exactly the four `if` blocks that used to be here
	// (each a straight `h.handleExemptCommand(ctx, event, <bool>)` /
	// `h.handleVIPCommand(ctx, event, <bool>)` call, still the same real
	// functions the new engine calls via ListDeps — see
	// commandengine.go's own engineListDeps).

	// ── Global verified-user revoke (plan 008 §9.2) — Postgres-only
	// mutation, never a Telegram action, so it's dispatched here rather
	// than through mapCommandToAction's action-mapping table.
	if event.Command == string(commands.Unverify) {
		h.handleUnverifyCommand(ctx, event)
		_ = msg.Ack()
		return
	}

	// ── Federation admin management (plan 008 §10) — each resolves its
	// own target via resolveTarget internally, same pattern as
	// Exempt/Unexempt/Unverify above. fban/unfban — MIGRATED (earlier this
	// task, "federation_ban_action" kind, config/commands/federation/
	// {fban,unfban}.yaml). addfedadmin/removefedadmin — also MIGRATED
	// (this task, "list_membership" kind reused across a federation scope
	// instead of a group scope, config/commands/federation/
	// {addfedadmin,removefedadmin}.yaml). Used to be dispatched right
	// here, ahead of the declarative engine's own hand-off point (the
	// `commandengine.LookupDefinition` check further down this function)
	// — same "needed its early intercept actually removed" situation as
	// exempt/unexempt/addvip/removevip above, or the new engine path
	// would have been unreachable dead code. The two blocks that used to
	// be here were a straight `h.handleAddFedAdminCommand(ctx, event)` /
	// `h.handleRemoveFedAdminCommand(ctx, event)` call each — still the
	// same real functions the new engine calls via ListDeps.HandleFedAdmin
	// (a thin wrapper picking one or the other by direction — see
	// commandengine.go's own engineHandleFedAdminCommand). ──────────────
	switch event.Command {
	case string(commands.AddPoints):
		h.handleAddPointsCommand(ctx, event)
		_ = msg.Ack()
		return
	}

	// ── Per-group custom command trigger word ──────────────────────────────────
	if event.Command == string(commands.SetCommandWord) {
		h.handleSetCommandWordCommand(ctx, event)
		_ = msg.Ack()
		return
	}

	// ── Notes & Filters (phase 3I) — no target user, just trigger/content.
	// savenote/clearnote/savefilter/stopfilter — MIGRATED (Phase 4,
	// "named_entry" kind, config/commands/{notes,filters}/*.yaml). Used to
	// be dispatched right here, ahead of the declarative engine's own
	// hand-off point (the `commandengine.LookupDefinition` check further
	// down this function) — same "needed its early intercept actually
	// removed" situation as exempt/unexempt/addvip/removevip above, or the
	// new engine path would have been unreachable dead code. The four
	// blocks that used to be here were a straight
	// `h.handleSaveNoteCommand(ctx, event)` /
	// `h.handleClearNoteCommand(ctx, event)` /
	// `h.handleSaveFilterCommand(ctx, event)` /
	// `h.handleStopFilterCommand(ctx, event)` call each — still the same
	// real functions the new engine calls via NamedEntryDeps — see
	// commandengine.go's own engineNamedEntryDeps. getnote/listnotes/
	// listfilters/clearfilters/clearvips below are deliberately NOT
	// migrated this pass (read-only lookups or a bulk "no name given at
	// all" clear — see executor/namedentry.go's own doc comment) and keep
	// their real dispatch exactly as it was. ─────────────────────────────
	switch event.Command {
	case string(commands.GetNote):
		h.handleGetNoteCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.ListNotes):
		h.handleListNotesCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.ListFilters):
		h.handleListFiltersCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.ClearFilters):
		h.handleClearFiltersCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.ClearVIPs):
		h.handleClearVIPsCommand(ctx, event)
		_ = msg.Ack()
		return
	}

	// ── Settings panel (inline keyboard) ────────────────────────────────────────
	// "/panel pv" (or "پنل پی‌وی") typed inside the group delivers the
	// panel to the admin's private chat instead of into the group — see
	// handlePanelSendToPV. Any other argument (or none) behaves exactly
	// as before.
	if event.Command == string(commands.Panel) {
		if isPanelPVRequest(event.Args) {
			h.handlePanelSendToPV(ctx, event)
		} else {
			h.handlePanelCommand(ctx, event)
		}
		_ = msg.Ack()
		return
	}

	// ── Settings commands (value argument, not a target user) ─────────────────
	if isSettingsCommand(event.Command) {
		if err := h.handleSettingsCommand(ctx, event); err != nil {
			h.log.Error("settings command failed", logger.Error(err))
			h.dl.HandleNak(ctx, msg, h.cfg.MaxDeliver, 0, models.SubjectCommand, err)
			return
		}
		_ = msg.Ack()
		return
	}

	// ── Info command (read-only lookup, not an action) ─────────────────────────
	if event.Command == string(commands.Info) {
		h.handleInfoCommand(ctx, event)
		_ = msg.Ack()
		return
	}

	// ── Id command (read-only lookup, full profile card) ───────────────────────
	if event.Command == string(commands.Id) {
		h.handleIdCommand(ctx, event)
		_ = msg.Ack()
		return
	}

	// ── ChatStatus command (read-only lookup of the cached ChatFullInfo
	// group-status snapshot — plan 050) ─────────────────────────────────────
	if event.Command == string(commands.ChatStatus) {
		h.handleChatStatusCommand(ctx, event)
		_ = msg.Ack()
		return
	}

	// ── GroupIntel command (read-only lookup of Plan 011's local
	// group-intelligence profile — plan 073) ────────────────────────────────
	if event.Command == string(commands.GroupIntel) {
		h.handleGroupIntelCommand(ctx, event)
		_ = msg.Ack()
		return
	}

	// ── ReloadAdmins command (manual admin-permission resync — plan 081) ────
	if event.Command == string(commands.ReloadAdmins) {
		h.handleReloadAdminsCommand(ctx, event)
		_ = msg.Ack()
		return
	}

	// ── BotAdmin / RemoveBotAdmin (bot-only admin, independent of
	// Telegram's own admin status — 2026-08-18) ─────────────────────────────
	if event.Command == string(commands.BotAdmin) {
		h.handleBotAdminCommand(ctx, event)
		_ = msg.Ack()
		return
	}
	if event.Command == string(commands.RemoveBotAdmin) {
		h.handleRemoveBotAdminCommand(ctx, event)
		_ = msg.Ack()
		return
	}

	// ── InstallHelper (join the userbot-pool helper account into THIS
	// group and, when this bot already has promote rights here, promote it
	// too — 2026-08-31, see commands.InstallHelper's own doc comment) ──────
	if event.Command == string(commands.InstallHelper) {
		h.handleInstallHelperCommand(ctx, event)
		_ = msg.Ack()
		return
	}

	// ── Help command (standalone command list, PermBan-tier — plan 082) ────
	if event.Command == string(commands.Help) {
		h.handleHelpCommand(ctx, event)
		_ = msg.Ack()
		return
	}

	// ── SetGroupTitle command (renames the group itself — plan 083) ────────
	if event.Command == string(commands.SetGroupTitle) {
		h.handleSetGroupTitleCommand(ctx, event)
		_ = msg.Ack()
		return
	}

	// ── Warn/ban/violation management (plan 008 §8.3, read-only or
	// group/global-scoped — none of these need resolveTarget's generic
	// reply/@username/id flow, each resolves its own target) ────────────────
	switch event.Command {
	case string(commands.ListWarns):
		h.handleWarnsCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.ClearWarns):
		if err := h.handleClearWarnsCommand(ctx, event); err != nil {
			h.log.Error("clearwarns command failed", logger.Error(err))
			h.dl.HandleNak(ctx, msg, h.cfg.MaxDeliver, 0, models.SubjectCommand, err)
			return
		}
		_ = msg.Ack()
		return
	case string(commands.BanList):
		h.handleBanlistCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.MuteList):
		h.handleMutelistCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.Admins):
		h.handleAdminsCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.ListViolations):
		h.handleViolationsCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.ResolveViolation):
		h.handleResolveViolationCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.IgnoreViolation):
		h.handleIgnoreViolationCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.InviteLinks):
		h.handleInviteLinksCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.NewLink):
		h.handleNewLinkCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.RevokeLink):
		h.handleRevokeLinkCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.LinkStats):
		h.handleLinkStatsCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.UnderAttack):
		h.handleUnderAttackCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.NoAttack):
		h.handleNoAttackCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.VerifyStats):
		h.handleVerifyStatsCommand(ctx, event)
		_ = msg.Ack()
		return
	// newfed/renamefed/joinfed/leavefed/fedinfo — MIGRATED (Phase 4,
	// "federation_action" kind, config/commands/federation/*.yaml).
	// fban/unfban — also MIGRATED (earlier this task, "federation_ban_action"
	// kind, config/commands/federation/{fban,unfban}.yaml) and
	// addfedadmin/removefedadmin — also MIGRATED (this task,
	// "list_membership" kind, config/commands/federation/
	// {addfedadmin,removefedadmin}.yaml) — all had their own early-intercept
	// switch further up this function removed, see that switch's own
	// comment. Used to be dispatched right here, ahead of the declarative
	// engine's own hand-off point, same situation as settitle/cleartitle
	// and exempt/unexempt/addvip/removevip above — their early intercepts
	// had to be removed too, or the new engine path would have been
	// unreachable dead code. fedadmins/fedbans below are deliberately NOT
	// migrated (read-only listings, same class as /warns — verified:
	// handleFedAdminsCommand/handleFedBansCommand only call
	// GetFederationForGroup/ListFederationAdmins/ListFederationBans and
	// reply, no mutation, no natural single-action shape) and keep their
	// real dispatch exactly as it was.
	case string(commands.FedAdmins):
		h.handleFedAdminsCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.FedBans):
		h.handleFedBansCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.ListPosts):
		h.handleListPostsCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.PausePost):
		h.handlePausePostCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.ResumePost):
		h.handleResumePostCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.CancelPost):
		h.handleCancelPostCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.NightMode):
		h.handleNightModeCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.RemAutoLock):
		h.handleRemoveAutoLockCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.AutoLockStatus):
		h.handleAutoLockStatusCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.Lottery):
		h.handleLotteryCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.EndLottery):
		h.handleEndLotteryCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.CancelLottery):
		h.handleCancelLotteryCommand(ctx, event)
		_ = msg.Ack()
		return
	}

	// ── Message-targeted commands (act on ReplyToID, never on a target
	// user or the command's own message id — plan 008 §5.1/§5.3) ─────────────
	switch event.Command {
	case string(commands.Delete):
		if err := h.handleDeleteCommand(ctx, event); err != nil {
			h.log.Error("del command failed", logger.Error(err))
			h.dl.HandleNak(ctx, msg, h.cfg.MaxDeliver, 0, models.SubjectCommand, err)
			return
		}
		_ = msg.Ack()
		return
	case string(commands.Pin):
		if err := h.handlePinCommand(ctx, event); err != nil {
			h.log.Error("pin command failed", logger.Error(err))
			h.dl.HandleNak(ctx, msg, h.cfg.MaxDeliver, 0, models.SubjectCommand, err)
			return
		}
		_ = msg.Ack()
		return
	case string(commands.Unpin):
		if err := h.handleUnpinCommand(ctx, event); err != nil {
			h.log.Error("unpin command failed", logger.Error(err))
			h.dl.HandleNak(ctx, msg, h.cfg.MaxDeliver, 0, models.SubjectCommand, err)
			return
		}
		_ = msg.Ack()
		return
	case string(commands.Unwarn):
		if err := h.handleUnwarnCommand(ctx, event); err != nil {
			h.log.Error("unwarn command failed", logger.Error(err))
			h.dl.HandleNak(ctx, msg, h.cfg.MaxDeliver, 0, models.SubjectCommand, err)
			return
		}
		_ = msg.Ack()
		return
	case string(commands.Purge):
		if err := h.handlePurgeCommand(ctx, event, false); err != nil {
			h.log.Error("purge command failed", logger.Error(err))
			h.dl.HandleNak(ctx, msg, h.cfg.MaxDeliver, 0, models.SubjectCommand, err)
			return
		}
		_ = msg.Ack()
		return
	case string(commands.SPurge):
		if err := h.handlePurgeCommand(ctx, event, true); err != nil {
			h.log.Error("spurge command failed", logger.Error(err))
			h.dl.HandleNak(ctx, msg, h.cfg.MaxDeliver, 0, models.SubjectCommand, err)
			return
		}
		_ = msg.Ack()
		return
	// schedulepost — MIGRATED (Phase 4, "scheduled_post_action" kind,
	// config/commands/scheduling/schedulepost.yaml). Used to be dispatched
	// right here, ahead of the declarative engine's own hand-off point,
	// same situation as settitle/cleartitle and newfed/renamefed/joinfed/
	// leavefed/fedinfo above — its early intercept had to be removed too,
	// or the new engine path would have been unreachable dead code. The
	// block that used to be here was a straight
	// `h.handleSchedulePostCommand(ctx, event)` call — still the same real
	// function the new engine calls via ScheduledPostDeps — see
	// commandengine.go's own engineScheduledPostDeps. listposts/pausepost/
	// resumepost/cancelpost (handled in the switch above, "Warn/ban/
	// violation management") are deliberately NOT migrated this pass (each
	// an id-keyed lookup/status mutation — see executor/scheduledpost.go's
	// own doc comment) and keep their real dispatch exactly as it was.
	case string(commands.SetRules):
		if err := h.handleSetRulesCommand(ctx, event); err != nil {
			h.log.Error("setrules command failed", logger.Error(err))
			h.dl.HandleNak(ctx, msg, h.cfg.MaxDeliver, 0, models.SubjectCommand, err)
			return
		}
		_ = msg.Ack()
		return
	case string(commands.ClearRules):
		if err := h.handleClearRulesCommand(ctx, event); err != nil {
			h.log.Error("clearrules command failed", logger.Error(err))
			h.dl.HandleNak(ctx, msg, h.cfg.MaxDeliver, 0, models.SubjectCommand, err)
			return
		}
		_ = msg.Ack()
		return
	case string(commands.SetWelcome):
		if err := h.handleSetWelcomeCommand(ctx, event); err != nil {
			h.log.Error("setwelcome command failed", logger.Error(err))
			h.dl.HandleNak(ctx, msg, h.cfg.MaxDeliver, 0, models.SubjectCommand, err)
			return
		}
		_ = msg.Ack()
		return
	case string(commands.ClearWelcome):
		if err := h.handleClearWelcomeCommand(ctx, event); err != nil {
			h.log.Error("clearwelcome command failed", logger.Error(err))
			h.dl.HandleNak(ctx, msg, h.cfg.MaxDeliver, 0, models.SubjectCommand, err)
			return
		}
		_ = msg.Ack()
		return
	case string(commands.SetGoodbye):
		if err := h.handleSetGoodbyeCommand(ctx, event); err != nil {
			h.log.Error("setgoodbye command failed", logger.Error(err))
			h.dl.HandleNak(ctx, msg, h.cfg.MaxDeliver, 0, models.SubjectCommand, err)
			return
		}
		_ = msg.Ack()
		return
	case string(commands.ClearGoodbye):
		if err := h.handleClearGoodbyeCommand(ctx, event); err != nil {
			h.log.Error("cleargoodbye command failed", logger.Error(err))
			h.dl.HandleNak(ctx, msg, h.cfg.MaxDeliver, 0, models.SubjectCommand, err)
			return
		}
		_ = msg.Ack()
		return
	case string(commands.DisableCommand):
		if err := h.handleDisableCommand(ctx, event); err != nil {
			h.log.Error("disable command failed", logger.Error(err))
			h.dl.HandleNak(ctx, msg, h.cfg.MaxDeliver, 0, models.SubjectCommand, err)
			return
		}
		_ = msg.Ack()
		return
	case string(commands.EnableCommand):
		if err := h.handleEnableCommand(ctx, event); err != nil {
			h.log.Error("enable command failed", logger.Error(err))
			h.dl.HandleNak(ctx, msg, h.cfg.MaxDeliver, 0, models.SubjectCommand, err)
			return
		}
		_ = msg.Ack()
		return
	case string(commands.ListDisabled):
		h.handleListDisabledCommand(ctx, event)
		_ = msg.Ack()
		return
	// AllowMention/UnallowMention/AllowLink/UnallowLink — MIGRATED (this
	// task, "named_entry" kind, config/commands/moderation/{allowmention,
	// unallowmention,allowlink,unallowlink}.yaml). Used to be dispatched
	// right here, ahead of the declarative engine's own hand-off point
	// (the `commandengine.LookupDefinition` check further down this
	// function) — same "needed its early intercept actually removed"
	// situation as exempt/unexempt/addvip/removevip and savenote/
	// clearnote/savefilter/stopfilter above. The four blocks that used to
	// be here were each a straight `h.handleAllowMentionCommand(ctx,
	// event)` / `h.handleUnallowMentionCommand(ctx, event)` /
	// `h.handleAllowLinkCommand(ctx, event)` /
	// `h.handleUnallowLinkCommand(ctx, event)` call (logging and NAKing on
	// error) — still the same real functions the new engine calls via
	// NamedEntryDeps' HandleAllowMention/HandleUnallowMention/
	// HandleAllowLink/HandleUnallowLink (through the small
	// engineHandleAllowMention-family wrappers in commandengine.go, which
	// only adapt the error-returning signature — see
	// executor/namedentry.go's own doc comment).
	case string(commands.Backup):
		h.handleBackupCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.CurrentSettings):
		h.handleCurrentSettingsCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.Restore):
		if err := h.handleRestoreCommand(ctx, event); err != nil {
			h.log.Error("restore command failed", logger.Error(err))
			h.dl.HandleNak(ctx, msg, h.cfg.MaxDeliver, 0, models.SubjectCommand, err)
			return
		}
		_ = msg.Ack()
		return
	}

	// ── Resolve target ─────────────────────────────────────────────────────────
	// Group-scoped commands (/lock, /unlock — TargetNone) never resolve a
	// target user (plan 008 §5.2): resolveTarget used to run unconditionally
	// here, so a bare "/lock" with no reply/username/id failed to resolve
	// and the command silently no-op'd.
	var targetID int64
	id, _ := commands.Resolve(event.Command)
	spec, _ := commands.Get(id)

	// ── Declarative command engine hand-off (Phase 0-4 + allow-lists) ───────────
	// The ONLY integration point with shared/commandengine in this whole
	// file. As of this task (allow-lists), thirty command ids resolve to a
	// loaded YAML definition — ban/unban/mute/unmute/kick/promote/demote
	// (config/commands/moderation/*.yaml, plain ActionType shape) plus
	// lock/unlock (settings_toggle shape, executor.ExecuteLock) plus warn
	// (warn_escalation shape, executor.ExecuteWarn) plus exempt/unexempt/
	// addvip/removevip/settitle/cleartitle (config/commands/users/*.yaml —
	// exempt/unexempt/addvip/removevip use list_membership,
	// executor.ExecuteListMembership; settitle/cleartitle use
	// custom_title, executor.ExecuteCustomTitle) plus newfed/renamefed/
	// joinfed/leavefed/fedinfo (config/commands/federation/*.yaml,
	// federation_action shape, executor.ExecuteFederation) plus
	// schedulepost (config/commands/scheduling/schedulepost.yaml,
	// scheduled_post_action shape, executor.ExecuteScheduledPost) plus
	// savenote/clearnote/savefilter/stopfilter/allowmention/
	// unallowmention/allowlink/unallowlink
	// (config/commands/{notes,filters,moderation}/*.yaml, named_entry
	// shape, executor.ExecuteNamedEntry) plus fban/unfban
	// (config/commands/federation/{fban,unfban}.yaml, federation_ban_action
	// shape, executor.ExecuteFederationBan) — every other command id still
	// gets ok == false here and falls straight through to the rest of this
	// function exactly as before this branch existed.
	//
	// Placed here (not earlier, e.g. right after the permission gate) so
	// the dedup/feature-kill-switch/disabled-command/permission checks
	// above — all genuinely command-agnostic — still apply identically to
	// every migrated command. This DOES mean a migrated command's own
	// pre-existing early dispatch block (if any) had to be deleted from
	// above this point for the hand-off to actually take effect — see the
	// comments left where exempt/unexempt/addvip/removevip's four blocks,
	// settitle/cleartitle's two blocks, newfed/renamefed/joinfed/
	// leavefed/fedinfo's five case arms, schedulepost's one case arm,
	// savenote/clearnote/savefilter/stopfilter's four blocks, and
	// allowmention/unallowmention/allowlink/unallowlink's four case arms
	// used to sit — while ban/mute/kick/.../lock/unlock needed no such
	// deletion, since their only old dispatch already lived inside the
	// generic tail BELOW this point (mapCommandToAction's own switch),
	// never above it.
	if def, ok := commandengine.LookupDefinition(id); ok {
		h.handleEngineCommand(ctx, msg, event, def)
		return
	}

	if spec.Target != commands.TargetNone {
		resolved, err := h.resolveTarget(ctx, event)
		if err != nil {
			h.log.Warn("cannot resolve target",
				logger.Error(err),
				logger.String("cmd", event.Command),
			)
			// The caller already passed the admin gate, so they are a
			// known admin owed the short reason (court category 7).
			reply := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage,
				Reason: targetNotFoundText(h.langFor(ctx, event.ChatID))}
			h.publishBestEffort(ctx, reply.ActionSubject(), reply)
			h.cleanupCommandMessage(ctx, event)
			_ = msg.Ack()
			return
		}
		targetID = resolved
	}

	// ── Map command → action ──────────────────────────────────────────────────
	// Defense in depth for mute/ban's duration argument, mirroring the fix
	// already made where these two normally run today (commandengine's
	// Execute) — this whole generic tail is only reached at all when
	// commandengine.Init failed to load a usable config (see New's own
	// doc comment: "every command ... keeps running through the old
	// system unchanged"), but if that ever happens, mapCommandToAction's
	// Mute case still has the old "0 -> 1 hour" default and Ban's own "0
	// means permanent" convention, with no way to tell an admin's explicit
	// "0"/"-5" apart from no duration at all. Scoped to just these two —
	// every other command reaching this tail ignores `duration` entirely,
	// so checking them too would only risk rejecting an unrelated bare
	// number in their args for no benefit.
	if cmdID, ok := commands.Resolve(event.Command); ok && (cmdID == commands.Mute || cmdID == commands.Ban) {
		if explicitNonPositiveDuration(strings.ToLower(strings.TrimSpace(event.Args))) {
			h.replyAndCleanup(ctx, event, locale.T(h.langFor(ctx, event.ChatID), "cmd.invalid_duration"))
			_ = msg.Ack()
			return
		}
	}
	action, duration := mapCommandToAction(event.Command, event.Args)
	if action == "" {
		_ = msg.Ack()
		return
	}

	// /lock and /unlock are verbs that always require an explicit object.
	// "قفل گروه"/"باز کردن گروه" affect the whole group; "قفل اینلاین"/
	// "باز کردن اینلاین" toggle one setting. Bare or unknown input is
	// rejected because closing/reopening a group is too consequential to
	// infer from an incomplete command.
	if action == models.ActionLockGroup || action == models.ActionReopenGroup {
		// "قفل <name> این تاپیک" / "unlock <name> topic" (2026-08-18,
		// explicit user request): a trailing topic qualifier scopes this
		// one lock to the forum topic the command was sent in, instead of
		// the whole group. A whole-group action ("قفل گروه این تاپیک")
		// isn't a meaningful combination, so the qualifier is only
		// consulted once resolveLockCommand below confirms this resolved
		// to a single named lock, not the group-wide verb.
		unqualifiedArgs, topicScoped := splitTopicQualifier(event.Args)
		lockArgs := event.Args
		if topicScoped {
			lockArgs = unqualifiedArgs
		}
		// "قفل <name> اخطار|سکوت|مسدود" — an optional action mode, peeled
		// off after the topic qualifier so both can appear. Only meaningful
		// when locking; "باز کردن لینک اخطار" would be contradictory, so
		// the mode is ignored on the unlock verb.
		var lockMode string
		var lockModeDurationSecs int
		if action == models.ActionLockGroup {
			lockArgs, lockMode, lockModeDurationSecs = splitLockMode(lockArgs)
		}
		toggle, groupWide, ok := resolveLockCommand(lockArgs)
		if !ok {
			_ = msg.Ack()
			return
		}
		if !groupWide {
			if topicScoped {
				if event.MessageThreadID == 0 {
					lang := h.langFor(ctx, event.ChatID)
					reply := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: locale.T(lang, "cmd.locktopic_not_in_topic")}
					h.publishBestEffort(ctx, reply.ActionSubject(), reply)
					h.cleanupCommandMessage(ctx, event)
					_ = msg.Ack()
					return
				}
				h.handleLockNameCommandForTopic(ctx, event, toggle, action == models.ActionLockGroup, event.MessageThreadID)
				_ = msg.Ack()
				return
			}
			if lockMode != "" {
				h.handleLockModeCommand(ctx, event, toggle, lockMode, lockModeDurationSecs)
				_ = msg.Ack()
				return
			}
			h.handleLockNameCommand(ctx, event, toggle, action == models.ActionLockGroup)
			_ = msg.Ack()
			return
		}
	}

	// ── Immunity gate (fix-COURT.md §1.2): creator/admin/VIP/exempt are
	// immune to a manual punitive command; unknown immunity refuses too
	// (fail-closed). Demote is step one of the two-step route and gets
	// the hierarchy gate instead (creator absolute, fellow admin only
	// by the creator) — see isDemoteProtectedTarget.
	if targetID != 0 && (harmfulModerationActions[action] || action == models.ActionDemote) {
		var proceed bool
		var kind string
		var unknown bool
		if action == models.ActionDemote {
			// Demote skips the immunity gate, not dry-run (category 6).
			proceed, kind, unknown = h.gateDryRun(ctx, event.ChatID, event.UserID, targetID, string(action), producerManual)
			if proceed {
				blocked, isCreator, checkErr := h.isDemoteProtectedTarget(ctx, event.ChatID, event.UserID, targetID)
				unknown = checkErr != nil
				proceed = !blocked && !unknown
				if isCreator {
					kind = immunityCreator
				} else if blocked {
					kind = immunityAdmin
				}
				if !proceed {
					h.auditRefusal(ctx, event.ChatID, event.UserID, targetID, string(action), producerManual, kind, unknown)
				}
			}
		} else {
			proceed, kind, unknown = h.gatePunitiveTarget(ctx, event.ChatID, event.UserID, targetID, string(action), producerManual)
		}
		if !proceed {
			reply := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage,
				Reason: immunityRefusalText(h.langFor(ctx, event.ChatID), kind, unknown)}
			h.publishBestEffort(ctx, reply.ActionSubject(), reply)
			h.cleanupCommandMessage(ctx, event)
			_ = msg.Ack()
			return
		}
	}

	// ── Refuse a harmful action against one of this fleet's own accounts ────
	// Checked here — before the ActionRequest is ever published — rather
	// than inside action-worker's execute(): no wasted NATS round trip, no
	// audit-log noise for an action that was never going to be allowed, and
	// an immediate same-turn admin-facing explanation instead of a silent
	// later no-op. Covers a userbot account (services/userbot-pool) as well
	// as this fleet's own Bot-API bot(s) — see pgstore.IsFleetAccount's own
	// doc comment for why one query answers both. Same harmfulModerationActions
	// set as the creator/admin protection block above (ban/kick/mute/warn).
	if harmfulModerationActions[action] && targetID != 0 {
		if isFleet, checkErr := h.isFleetAccountCached(ctx, targetID); checkErr != nil {
			// Fail-closed, same as the immunity gate: unknown standing
			// never publishes a punitive action.
			h.log.Warn("fleet-account target check failed — refusing (fail-closed)", logger.Error(checkErr), logger.Int64("target_id", targetID))
			h.auditRefusal(ctx, event.ChatID, event.UserID, targetID, string(action), producerManual, "", true)
			reply := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage,
				Reason: immunityRefusalText(h.langFor(ctx, event.ChatID), "", true)}
			h.publishBestEffort(ctx, reply.ActionSubject(), reply)
			h.cleanupCommandMessage(ctx, event)
			_ = msg.Ack()
			return
		} else if isFleet {
			lang := h.langFor(ctx, event.ChatID)
			reply := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: locale.T(lang, "cmd.mod_target_protected_fleet")}
			h.publishBestEffort(ctx, reply.ActionSubject(), reply)
			h.cleanupCommandMessage(ctx, event)
			_ = msg.Ack()
			return
		}
	}

	// ── Special handling for warn (needs DB counter + auto-ban threshold) ─────
	if action == models.ActionWarn {
		if err := h.handleWarn(ctx, event, targetID); err != nil {
			h.log.Error("warn handler failed", logger.Error(err))
			h.dl.HandleNak(ctx, msg, h.cfg.MaxDeliver, 0, models.SubjectCommand, err)
			return
		}
		_ = msg.Ack()
		return
	}

	// ── Publish action to per-group queue ─────────────────────────────────────
	req := models.ActionRequest{
		GroupID:   event.ChatID,
		UserID:    targetID,
		MessageID: event.MessageID,
		Action:    action,
		Reason:    fmt.Sprintf("cmd:%s by admin:%d", event.Command, event.UserID),
		Duration:  duration,
		// ActorID (plan 090) — see models.ActionRequest.ActorID's own doc
		// comment; mirrors shared/commandengine/executor.Execute's identical
		// field, which is the actual live path for most of these commands
		// today (this generic tail is a fallback — see commandengine.go's
		// own doc comment).
		ActorID:    event.UserID,
		Producer:   producerManual,
		AuthorID:   targetID,
		DecisionID: fmt.Sprintf("cmd:%d:%d:%s", event.ChatID, event.MessageID, event.Command),
	}

	// «ارتقا پشمک شمشیری» — promote and set that admin's custom title in
	// one command (2026-08-21 user request). The client call for this
	// existed already and had only ever been reached from a test.
	if action == models.ActionPromote {
		req.CustomTitle = promoteTitleFromArgs(event)
	}

	// The confirmation rides along with the action instead of being
	// published as its own request, so action-worker sends it only after
	// the action has actually succeeded (2026-08-21 user request: "اول
	// باید اکشن انجام بشه بعد پیام ارسال بشه"). Two independently queued
	// requests could otherwise arrive in either order, and the message was
	// sent even when the action itself failed.
	req.ConfirmText = h.modActionConfirmText(ctx, event, action, targetID, duration)

	// Audit intent BEFORE publishing a punitive/demote action: if the
	// audit write fails, nothing is published and the command Naks —
	// an unaudited punishment must never report success (court
	// categories 3 and 7). The row says outcome=queued; the execution
	// outcome itself is action-worker's record.
	if harmfulModerationActions[action] || action == models.ActionDemote {
		if err := h.writeAudit(ctx, pgstore.AuditEntry{
			GroupID: event.ChatID, TargetID: targetID, ActorID: event.UserID,
			Action: string(action), Reason: req.Reason,
			Metadata: map[string]any{"command": event.Command, "args": safeobs.SafeString("args", event.Args).Val, "duration": duration, "producer": producerManual, "outcome": "queued"},
		}); err != nil {
			h.log.Error("audit write failed — punitive action not published", logger.Error(err))
			h.dl.HandleNak(ctx, msg, h.cfg.MaxDeliver, 0, models.SubjectCommand, err)
			return
		}
	}

	if err := h.pub.Publish(ctx, req.ActionSubject(), req); err != nil {
		h.log.Error("publish action", logger.Error(err))
		h.dl.HandleNak(ctx, msg, h.cfg.MaxDeliver, 0, models.SubjectCommand, err)
		return
	}

	// Learning capture (prog.md §32.4): snapshot what this decision was
	// about before anything else, while the target's recent-message buffer
	// is still warm. Best-effort and non-blocking — see
	// moderationevidence.go.
	if manualModerationActions[action] {
		h.recordModerationEvidence(ctx, event.ChatID, targetID, event.UserID, string(action))
	}

	// The offending message itself — found missing 2026-08-18 at explicit
	// user request: banning/muting/kicking/warning a user by replying to
	// their message left that message sitting in chat, only the /command
	// invocation got cleaned up. harmfulModerationActions is the same set
	// already gated above by the owner/admin target-protection check.
	if harmfulModerationActions[action] && event.ReplyToID != 0 {
		del := models.ActionRequest{GroupID: event.ChatID, UserID: targetID, MessageID: event.ReplyToID, Action: models.ActionDelete, Reason: fmt.Sprintf("cmd:%s target message cleanup", event.Command), ActorID: event.UserID, Producer: producerManual, AuthorID: targetID}
		h.publishBestEffort(ctx, del.ActionSubject(), del)
	}

	// A visible confirmation for every moderation action this dispatch
	// covers — found missing via a reference-bot comparison (2026-08-10):
	// ban/unban/kick/mute/unmute/promote/demote/lock/unlock previously
	// produced zero Telegram-facing message at all, only the restriction/
	// removal itself and whatever native service message Telegram may add.
	// (The confirmation is attached to req above and sent by action-worker
	// after the action succeeds — see modActionConfirmText.)

	// Remove the admin command after the configured grace period. This is
	// intentionally delayed; deleting it immediately made the bot appear to
	// erase an admin's message before answering.
	cleanup := models.ActionRequest{
		GroupID:   event.ChatID,
		UserID:    event.UserID,
		MessageID: event.MessageID,
		Action:    models.ActionDelete,
		Reason:    "command message cleanup",
	}
	h.publishBestEffort(ctx, cleanup.ActionSubject(), cleanup)

	// Audit log (punitive/demote already wrote its intent row above,
	// before publishing; this row covers the remaining actions).
	if !(harmfulModerationActions[action] || action == models.ActionDemote) {
		if err := h.writeAudit(ctx, pgstore.AuditEntry{
			GroupID:  event.ChatID,
			TargetID: targetID,
			ActorID:  event.UserID,
			Action:   string(action),
			Reason:   req.Reason,
			Metadata: map[string]any{"command": event.Command, "args": safeobs.SafeString("args", event.Args).Val, "duration": duration, "producer": producerManual},
		}); err != nil {
			h.log.Error("audit write failed", logger.Error(err), logger.String("action", string(action)))
		}
	}

	h.log.Info("command executed",
		logger.String("cmd", event.Command),
		logger.Int64("target", targetID),
		logger.Int64("group", event.ChatID),
		logger.Int64("by", event.UserID),
	)

	if err := msg.Ack(); err != nil && !errors.Is(err, jetstream.ErrMsgAlreadyAckd) {
		h.log.Warn("ack failed", logger.Error(err))
	}
}

// ── Exported helpers for testing ──────────────────────────────────────────────
