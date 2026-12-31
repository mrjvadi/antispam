// commandengine.go is this service's ONE integration point with the new
// declarative command engine (shared/commandengine) — Phase 0 of the plan
// in /home/javad/.claude/plans/shimmying-rolling-pillow.md. Everything
// else in this package is completely unmodified: handle()'s generic tail
// (handler.go) gained exactly one new branch, right where it already
// resolves a command's Spec, that hands off to handleEngineCommand below
// instead of falling into the rest of that same generic tail — see that
// branch's own comment for why that exact spot was chosen.
//
// Every side effect handleEngineCommand's executor.Deps wires in is a
// bound method value from this same Handler — resolveTarget,
// isProtectedTarget, h.pub.Publish, h.publishBestEffort,
// modActionConfirmText, h.pg.WriteAuditLog, recordModerationEvidence,
// langFor, and the already-exported ParseDuration — so /ban's real,
// user-visible behavior through this new path is backed by exactly the
// same code the old generic tail used, not a reimplementation of it. See
// the Phase 0 report for the one deliberate exception (audit event
// naming) and why it's deliberate.
package cmdhandler

import (
	"context"

	"github.com/mrjvadi/antispamV2/shared/commandengine/executor"
	"github.com/mrjvadi/antispamV2/shared/commandengine/registry"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/nats-io/nats.go/jetstream"
)

// engineDeps builds one executor.Deps bound to this Handler. A fresh
// value per call (not cached on Handler) — construction is a handful of
// method-value assignments, cheap enough that caching would only add a
// second place these bindings could drift from Handler's own fields.
func (h *Handler) engineDeps() executor.Deps {
	return executor.Deps{
		ResolveTarget:     h.resolveTarget,
		IsProtectedTarget: h.isProtectedTarget,
		// Full immunity gate (immunity.go) + demote hierarchy gate,
		// wired so the declarative engine enforces the court's rule
		// keyed on the action, not on YAML protected_targets.
		IsImmune:          h.checkTargetImmunity,
		IsDemoteProtected: h.isDemoteProtectedTarget,
		IsDryRun:          h.checkDryRun,
		IsFleetAccount:    h.isFleetAccountCached,
		// h.pub.Publish/h.publishBestEffort both take `any` (they're
		// shared across every request shape this service publishes, not
		// just models.ActionRequest) — thin signature adapters, no
		// behavior of their own, so the actual publish logic (including
		// publishBestEffort's command-cleanup-delay and reply-to-
		// invocation rewriting) stays exactly the one existing
		// implementation.
		Publish: func(ctx context.Context, subject string, req models.ActionRequest) error {
			return h.pub.Publish(ctx, subject, req)
		},
		PublishBestEffort: func(ctx context.Context, subject string, req models.ActionRequest) {
			h.publishBestEffort(ctx, subject, req)
		},
		ConfirmText:   h.modActionConfirmText,
		WriteAuditLog: h.writeAudit,
		OnAuditError: func(err error) {
			h.log.Error("commandengine: audit write failed", logger.Error(err))
		},
		RecordEvidence: h.recordModerationEvidence,
		Lang:           h.langFor,
		ParseDuration:  ParseDuration,
		// SplitArgsRemainder reuses the exact same splitCommandArgs
		// resolveTarget itself is built on (commandargs.go) — see
		// executor.Deps' own doc comment for why a second, independent
		// classifier here would silently reintroduce the 2026-08-21
		// "two parsers disagree about which token is the target" bug
		// this file's neighbor was written to fix once already.
		SplitArgsRemainder: SplitArgsRemainder,
		// TitleFromArgs is promoteTitleFromArgs (modconfirm.go), unmodified
		// — Phase 1's moderation.promote is the first migrated command
		// that needs it, see executor.Deps.TitleFromArgs' own doc comment.
		TitleFromArgs: promoteTitleFromArgs,
	}
}

// engineLockDeps builds one executor.LockDeps bound to this Handler, for
// def.IsSettingsToggle() definitions (lock/unlock) only — see
// handleEngineCommand's own branch below. Embeds engineDeps() unchanged
// (LockDeps.Deps) because ExecuteLock's own "whole group" branch
// ("قفل گروه"/"unlock group") delegates straight to executor.Execute with
// that exact same Deps value.
//
// The three HandleLockXxx fields are small unexported methods
// (immediately below) rather than the real cmdhandler.handleLockNameCommand
// et al. bound directly, ONLY because those take an unexported
// *panelToggle — shared/commandengine/executor cannot know that type (see
// executor.LockDeps' own doc comment). Each wrapper does nothing but look
// the toggle up by its string key (findToggle, the exact same lookup
// resolveLockToggleWord itself already uses) and call straight through to
// the real, unmodified method — no settings-mutation or word-matching
// logic is reimplemented here.
func (h *Handler) engineLockDeps() executor.LockDeps {
	return executor.LockDeps{
		Deps:                          h.engineDeps(),
		SplitTopicQualifier:           splitTopicQualifier,
		SplitLockMode:                 splitLockMode,
		ResolveLockCommand:            ResolveLockCommand,
		HandleLockNameCommand:         h.engineHandleLockNameCommand,
		HandleLockModeCommand:         h.engineHandleLockModeCommand,
		HandleLockNameCommandForTopic: h.engineHandleLockNameCommandForTopic,
	}
}

func (h *Handler) engineHandleLockNameCommand(ctx context.Context, event models.CommandEvent, toggleKey string, locked bool) {
	if toggle, _, _ := findToggle(toggleKey); toggle != nil {
		h.handleLockNameCommand(ctx, event, toggle, locked)
	}
}

func (h *Handler) engineHandleLockModeCommand(ctx context.Context, event models.CommandEvent, toggleKey string, mode string, durationSeconds int) {
	if toggle, _, _ := findToggle(toggleKey); toggle != nil {
		h.handleLockModeCommand(ctx, event, toggle, mode, durationSeconds)
	}
}

func (h *Handler) engineHandleLockNameCommandForTopic(ctx context.Context, event models.CommandEvent, toggleKey string, locked bool, topicID int64) {
	if toggle, _, _ := findToggle(toggleKey); toggle != nil {
		h.handleLockNameCommandForTopic(ctx, event, toggle, locked, topicID)
	}
}

// engineWarnDeps builds one executor.WarnDeps for def.IsWarnEscalation()
// definitions (warn.yaml) — see handleEngineCommand's own branch below.
// Embeds engineDeps() unchanged (WarnDeps.Deps) because ExecuteWarn's own
// protected-target denial reply/cleanup reuses that same Deps exactly like
// Execute itself does. HandleWarn is h.handleWarn bound directly — its
// signature already matches executor.WarnDeps.HandleWarn exactly, so no
// wrapper is needed here (unlike engineLockDeps' three HandleLockXxx
// fields, which exist only to hide handleLockNameCommand et al.'s
// unexported *panelToggle parameter from shared/commandengine).
func (h *Handler) engineWarnDeps() executor.WarnDeps {
	return executor.WarnDeps{
		Deps:       h.engineDeps(),
		HandleWarn: h.handleWarn,
	}
}

// engineListDeps builds one executor.ListDeps for def.IsListMembership()
// definitions (exempt/unexempt/addvip/removevip/addfedadmin/
// removefedadmin) — see handleEngineCommand's own branch below.
// HandleExempt/HandleVIP are h.handleExemptCommand/h.handleVIPCommand
// bound directly, same no-wrapper-needed reasoning as engineWarnDeps'
// HandleWarn. HandleFedAdmin is NOT bound directly — see
// engineHandleFedAdminCommand's own doc comment below for why it needs a
// thin wrapper (the same "hide a signature mismatch behind a small
// wrapper" reasoning engineLockDeps' three HandleLockXxx fields already
// established, though the mismatch here is a different shape: two
// separate real functions instead of one unexported parameter type).
func (h *Handler) engineListDeps() executor.ListDeps {
	return executor.ListDeps{
		Deps:           h.engineDeps(),
		HandleExempt:   h.handleExemptCommand,
		HandleVIP:      h.handleVIPCommand,
		HandleFedAdmin: h.engineHandleFedAdminCommand,
	}
}

// engineHandleFedAdminCommand is the thin DI wrapper
// executor.ListDeps.HandleFedAdmin needs: unlike HandleExempt/HandleVIP,
// cmdhandler has no single real function taking an `add bool` for the
// federation-admin roster — (*Handler).handleAddFedAdminCommand and
// (*Handler).handleRemoveFedAdminCommand (federation.go) are two
// genuinely separate real functions. This wrapper does nothing but pick
// which one to call; every actual decision (resolveTarget,
// requireFederationAdmin, the pgstore.AddFederationAdmin/
// RemoveFederationAdmin write, the confirmation reply) still happens
// inside those real, unmodified functions.
func (h *Handler) engineHandleFedAdminCommand(ctx context.Context, event models.CommandEvent, add bool) {
	if add {
		h.handleAddFedAdminCommand(ctx, event)
	} else {
		h.handleRemoveFedAdminCommand(ctx, event)
	}
}

// engineTitleDeps builds one executor.TitleDeps for def.IsCustomTitle()
// definitions (users.settitle/users.cleartitle) — see
// handleEngineCommand's own branch below. HandleSetTitle/HandleClearTitle
// are h.handleSetTitleCommand/h.handleClearTitleCommand bound directly,
// same no-wrapper-needed reasoning as engineWarnDeps' HandleWarn (both
// already have the exact signature TitleDeps declares).
func (h *Handler) engineTitleDeps() executor.TitleDeps {
	return executor.TitleDeps{
		Deps:             h.engineDeps(),
		HandleSetTitle:   h.handleSetTitleCommand,
		HandleClearTitle: h.handleClearTitleCommand,
	}
}

// engineFederationDeps builds one executor.FederationDeps for
// def.IsFederationAction() definitions (federation.newfed/renamefed/
// joinfed/leavefed/fedinfo) — see handleEngineCommand's own branch below.
// Every HandleXxx field is the real cmdhandler function bound directly,
// same no-wrapper-needed reasoning as engineListDeps above.
func (h *Handler) engineFederationDeps() executor.FederationDeps {
	return executor.FederationDeps{
		Deps:            h.engineDeps(),
		HandleNewFed:    h.handleNewFedCommand,
		HandleRenameFed: h.handleRenameFedCommand,
		HandleJoinFed:   h.handleJoinFedCommand,
		HandleLeaveFed:  h.handleLeaveFedCommand,
		HandleFedInfo:   h.handleFedInfoCommand,
	}
}

// engineScheduledPostDeps builds one executor.ScheduledPostDeps for
// def.IsScheduledPostAction() definitions (scheduling.schedulepost only —
// see handleEngineCommand's own branch below). HandleSchedulePost is
// h.handleSchedulePostCommand bound directly, same no-wrapper-needed
// reasoning as engineFederationDeps above.
func (h *Handler) engineScheduledPostDeps() executor.ScheduledPostDeps {
	return executor.ScheduledPostDeps{
		Deps:               h.engineDeps(),
		HandleSchedulePost: h.handleSchedulePostCommand,
	}
}

// engineNamedEntryDeps builds one executor.NamedEntryDeps for
// def.IsNamedEntry() definitions (notes.savenote/notes.clearnote/
// filters.savefilter/filters.stopfilter, plus this task's
// moderation.allowmention/unallowmention/allowlink/unallowlink) — see
// handleEngineCommand's own branch below. HandleSaveNote/HandleClearNote/
// HandleSaveFilter/HandleStopFilter are the real cmdhandler functions
// bound directly, same no-wrapper-needed reasoning as
// engineFederationDeps above. HandleAllowMention/HandleUnallowMention/
// HandleAllowLink/HandleUnallowLink instead go through the small
// engineHandleXxx wrappers below, ONLY because allowlists.go's real
// functions return an error (unlike handleSaveNoteCommand et al.) and
// NamedEntryDeps' fields don't — same "adapt the signature, don't
// reimplement the logic" reasoning as engineLockDeps' HandleLockNameCommand
// wrappers, and the exact same log-and-continue behavior handler.go's own
// OLD dispatch used for these four commands before this migration.
func (h *Handler) engineNamedEntryDeps() executor.NamedEntryDeps {
	return executor.NamedEntryDeps{
		Deps:                 h.engineDeps(),
		HandleSaveNote:       h.handleSaveNoteCommand,
		HandleClearNote:      h.handleClearNoteCommand,
		HandleSaveFilter:     h.handleSaveFilterCommand,
		HandleStopFilter:     h.handleStopFilterCommand,
		HandleAllowMention:   h.engineHandleAllowMention,
		HandleUnallowMention: h.engineHandleUnallowMention,
		HandleAllowLink:      h.engineHandleAllowLink,
		HandleUnallowLink:    h.engineHandleUnallowLink,
	}
}

// engineHandleAllowMention/engineHandleUnallowMention/engineHandleAllowLink/
// engineHandleUnallowLink adapt allowlists.go's real
// handleAllowMentionCommand/handleUnallowMentionCommand/
// handleAllowLinkCommand/handleUnallowLinkCommand (each `(ctx, event)
// error`) to executor.NamedEntryDeps' `func(ctx, event)` field shape —
// logging the error exactly the way handler.go's OLD early-intercept
// dispatch for these four commands used to (see handler.go's own comment
// where those four case arms used to live), so a store-write failure is
// observed identically through the new path.
func (h *Handler) engineHandleAllowMention(ctx context.Context, event models.CommandEvent) {
	if err := h.handleAllowMentionCommand(ctx, event); err != nil {
		h.log.Error("allowmention command failed", logger.Error(err))
	}
}

func (h *Handler) engineHandleUnallowMention(ctx context.Context, event models.CommandEvent) {
	if err := h.handleUnallowMentionCommand(ctx, event); err != nil {
		h.log.Error("unallowmention command failed", logger.Error(err))
	}
}

func (h *Handler) engineHandleAllowLink(ctx context.Context, event models.CommandEvent) {
	if err := h.handleAllowLinkCommand(ctx, event); err != nil {
		h.log.Error("allowlink command failed", logger.Error(err))
	}
}

func (h *Handler) engineHandleUnallowLink(ctx context.Context, event models.CommandEvent) {
	if err := h.handleUnallowLinkCommand(ctx, event); err != nil {
		h.log.Error("unallowlink command failed", logger.Error(err))
	}
}

// engineFederationBanDeps builds one executor.FederationBanDeps for
// def.IsFederationBanAction() definitions (federation.fban/
// federation.unfban) — see handleEngineCommand's own branch below.
// HandleFBan/HandleUnFBan are h.handleFBanCommand/h.handleUnFBanCommand
// bound directly, same no-wrapper-needed reasoning as
// engineFederationDeps above.
func (h *Handler) engineFederationBanDeps() executor.FederationBanDeps {
	return executor.FederationBanDeps{
		Deps:         h.engineDeps(),
		HandleFBan:   h.handleFBanCommand,
		HandleUnFBan: h.handleUnFBanCommand,
	}
}

// handleEngineCommand runs event through shared/commandengine/executor
// for def, then Acks/Naks msg exactly the way handle()'s own generic tail
// already does for a publish failure — same retry semantics, same
// dead-letter path, nothing new invented here.
//
// The Execute vs ExecuteLock vs ExecuteWarn vs ExecuteListMembership vs
// ExecuteCustomTitle vs ExecuteFederation vs ExecuteScheduledPost vs
// ExecuteNamedEntry vs ExecuteFederationBan branch is the one place this
// file distinguishes def's shape — every other line here is unchanged
// since Phase 0.
func (h *Handler) handleEngineCommand(ctx context.Context, msg jetstream.Msg, event models.CommandEvent, def *registry.Definition) {
	var result executor.Result
	var err error
	switch {
	case def.IsSettingsToggle():
		result, err = executor.ExecuteLock(ctx, h.engineLockDeps(), def, event)
	case def.IsWarnEscalation():
		result, err = executor.ExecuteWarn(ctx, h.engineWarnDeps(), def, event)
	case def.IsListMembership():
		result, err = executor.ExecuteListMembership(ctx, h.engineListDeps(), def, event)
	case def.IsCustomTitle():
		result, err = executor.ExecuteCustomTitle(ctx, h.engineTitleDeps(), def, event)
	case def.IsFederationAction():
		result, err = executor.ExecuteFederation(ctx, h.engineFederationDeps(), def, event)
	case def.IsScheduledPostAction():
		result, err = executor.ExecuteScheduledPost(ctx, h.engineScheduledPostDeps(), def, event)
	case def.IsNamedEntry():
		result, err = executor.ExecuteNamedEntry(ctx, h.engineNamedEntryDeps(), def, event)
	case def.IsFederationBanAction():
		result, err = executor.ExecuteFederationBan(ctx, h.engineFederationBanDeps(), def, event)
	default:
		result, err = executor.Execute(ctx, h.engineDeps(), def, event)
	}
	if err != nil {
		h.log.Error("commandengine: execute failed",
			logger.String("cmd", event.Command),
			logger.String("engine_id", def.ID),
			logger.Error(err),
		)
		h.dl.HandleNak(ctx, msg, h.cfg.MaxDeliver, 0, models.SubjectCommand, err)
		return
	}

	if result.Deny != "" {
		h.log.Info("commandengine: command not executed",
			logger.String("cmd", event.Command),
			logger.String("engine_id", def.ID),
			logger.String("reason", string(result.Deny)),
		)
	} else {
		h.log.Info("commandengine: command executed",
			logger.String("cmd", event.Command),
			logger.String("engine_id", def.ID),
			logger.Int64("target", result.TargetID),
			logger.Int64("group", event.ChatID),
			logger.Int64("by", event.UserID),
		)
	}

	_ = msg.Ack()
}
