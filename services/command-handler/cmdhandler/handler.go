package cmdhandler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"net/http"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/mrjvadi/antispamV2/shared/commands"
	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/deadletter"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/mongostore"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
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
	botToken   string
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
	log                    *logger.Logger
}

func New(js jetstream.JetStream, pub *publisher.Publisher, redis *redisstore.Store, pg *pgstore.Store, mongo *mongostore.Store, settings *groupsettings.Store, dl *deadletter.Store, sched *scheduler.Store, cfg sharedcfg.NATSConfig, log *logger.Logger) *Handler {
	rawTokens := sharedcfg.Env("BOT_TOKENS", sharedcfg.Env("BOT_TOKEN", ""))
	firstToken, _, _ := strings.Cut(rawTokens, ",")

	return &Handler{
		js:                     js,
		pub:                    pub,
		redis:                  redis,
		pg:                     pg,
		mongo:                  mongo,
		settings:               settings,
		dl:                     dl,
		sched:                  sched,
		cfg:                    cfg,
		dedupTTL:               sharedcfg.Duration("REDIS_DEDUP_TTL", 120*time.Second),
		botToken:               strings.TrimSpace(firstToken),
		httpClient:             &http.Client{Timeout: 10 * time.Second},
		rootSuperAdminIDs:      parseSuperAdminIDs(sharedcfg.Env("SUPER_ADMIN_IDS", "")),
		settingsUIPilotEnabled: sharedcfg.Bool("SETTINGSUI_PILOT_ENABLED", false),
		log:                    log,
	}
}

func (h *Handler) Name() string { return "command-handler" }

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
	if err := h.pub.Publish(ctx, subject, v); err != nil {
		if req, ok := v.(models.ActionRequest); ok {
			h.log.Warn("publish failed", logger.Error(err), logger.String("subject", subject),
				logger.String("action", string(req.Action)), logger.Int64("group_id", req.GroupID))
			return
		}
		h.log.Warn("publish failed", logger.Error(err), logger.String("subject", subject))
	}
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

	<-ctx.Done()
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
	ctx = tracer.FromNATSHeaders(ctx, msg.Headers())
	ctx, span := tracer.Start(ctx, "handle")
	defer span.End()

	var event models.CommandEvent
	if err := json.Unmarshal(msg.Data(), &event); err != nil {
		_ = msg.Term()
		return
	}

	// Dedup
	if dup, _ := h.redis.IsDuplicate(ctx, event.ChatID, event.MessageID, h.dedupTTL); dup {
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
					GroupID: event.ChatID, MessageID: event.MessageID,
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
	if event.Command == string(commands.Setup) {
		h.handleSetupCommand(ctx, event)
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
	case string(commands.GlobalTitle):
		h.handleGlobalTitleCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.FindUser):
		h.handleFindUserCommand(ctx, event)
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
	allowed, err := h.checkCapability(ctx, event.ChatID, event.UserID, requiredPerm)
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
		_ = msg.Ack()
		return
	}
	commandsProcessed.WithLabelValues(event.Command, "allowed").Inc()

	// ── Set custom title/nickname ───────────────────────────────────────────────
	if event.Command == string(commands.SetTitle) {
		h.handleSetTitleCommand(ctx, event)
		_ = msg.Ack()
		return
	}

	// ── Exempt / unexempt (معاف — no Telegram action, just a DB write) ────────
	if event.Command == string(commands.Exempt) {
		h.handleExemptCommand(ctx, event, true)
		_ = msg.Ack()
		return
	}
	if event.Command == string(commands.Unexempt) {
		h.handleExemptCommand(ctx, event, false)
		_ = msg.Ack()
		return
	}

	// ── Global verified-user revoke (plan 008 §9.2) — Postgres-only
	// mutation, never a Telegram action, so it's dispatched here rather
	// than through mapCommandToAction's action-mapping table.
	if event.Command == string(commands.Unverify) {
		h.handleUnverifyCommand(ctx, event)
		_ = msg.Ack()
		return
	}

	// ── Federation admin/ban management (plan 008 §10) — each resolves
	// its own target via resolveTarget internally, same pattern as
	// Exempt/Unexempt/Unverify above. ───────────────────────────────────
	switch event.Command {
	case string(commands.AddFedAdmin):
		h.handleAddFedAdminCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.RemoveFedAdmin):
		h.handleRemoveFedAdminCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.FBan):
		h.handleFBanCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.UnFBan):
		h.handleUnFBanCommand(ctx, event)
		_ = msg.Ack()
		return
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

	// ── Notes & Filters (phase 3I) — no target user, just trigger/content ─────
	switch event.Command {
	case string(commands.SaveNote):
		h.handleSaveNoteCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.GetNote):
		h.handleGetNoteCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.ListNotes):
		h.handleListNotesCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.ClearNote):
		h.handleClearNoteCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.SaveFilter):
		h.handleSaveFilterCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.StopFilter):
		h.handleStopFilterCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.ListFilters):
		h.handleListFiltersCommand(ctx, event)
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
	case string(commands.NewFed):
		h.handleNewFedCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.RenameFed):
		h.handleRenameFedCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.JoinFed):
		h.handleJoinFedCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.LeaveFed):
		h.handleLeaveFedCommand(ctx, event)
		_ = msg.Ack()
		return
	case string(commands.FedInfo):
		h.handleFedInfoCommand(ctx, event)
		_ = msg.Ack()
		return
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
	case string(commands.SchedulePost):
		h.handleSchedulePostCommand(ctx, event)
		_ = msg.Ack()
		return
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
	case string(commands.Backup):
		h.handleBackupCommand(ctx, event)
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
	if spec.Target != commands.TargetNone {
		resolved, err := h.resolveTarget(ctx, event)
		if err != nil {
			h.log.Warn("cannot resolve target",
				logger.Error(err),
				logger.String("cmd", event.Command),
			)
			_ = msg.Ack()
			return
		}
		targetID = resolved
	}

	// ── Map command → action ──────────────────────────────────────────────────
	action, duration := mapCommandToAction(event.Command, event.Args)
	if action == "" {
		_ = msg.Ack()
		return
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
	}

	if err := h.pub.Publish(ctx, req.ActionSubject(), req); err != nil {
		h.log.Error("publish action", logger.Error(err))
		h.dl.HandleNak(ctx, msg, h.cfg.MaxDeliver, 0, models.SubjectCommand, err)
		return
	}

	// A visible confirmation for every moderation action this dispatch
	// covers — found missing via a reference-bot comparison (2026-08-10):
	// ban/unban/kick/mute/unmute/promote/demote/lock/unlock previously
	// produced zero Telegram-facing message at all, only the restriction/
	// removal itself and whatever native service message Telegram may add.
	if key, ok := modActionConfirmKey[action]; ok {
		lang := h.langFor(ctx, event.ChatID)
		text := locale.T(lang, key, targetID)
		if action == models.ActionLockGroup || action == models.ActionReopenGroup {
			text = locale.T(lang, key) // group-scoped — no target user to mention
		}
		confirm := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: text}
		h.publishBestEffort(ctx, confirm.ActionSubject(), confirm)
	}

	// Always delete the command message itself
	cleanup := models.ActionRequest{
		GroupID:   event.ChatID,
		UserID:    event.UserID,
		MessageID: event.MessageID,
		Action:    models.ActionDelete,
		Reason:    "command message cleanup",
	}
	h.publishBestEffort(ctx, cleanup.ActionSubject(), cleanup)

	// Audit log
	_ = h.pg.WriteAuditLog(ctx, pgstore.AuditEntry{
		GroupID:  event.ChatID,
		TargetID: targetID,
		ActorID:  event.UserID,
		Action:   string(action),
		Reason:   req.Reason,
		Metadata: map[string]any{"command": event.Command, "args": safeobs.SafeString("args", event.Args).Val, "duration": duration},
	})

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
