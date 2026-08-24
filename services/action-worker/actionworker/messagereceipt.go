package actionworker

import (
	"context"
	"time"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// messagereceipt.go is plan 015 Phase D's first live-wiring step (items
// 4-5's "action success → receipt/job persist" half) — the pure
// policy/precedence layer (plans 057-059) and the durable schema/
// repository (plan 063) both already existed with zero call sites; this
// file is their first real caller.
//
// Deliberately narrow: item 5 ("remove production timer fallback",
// i.e. stop ActionWarn's sendWarnMessage from using its own scheduler-
// task/in-process-timer auto-delete and make message_cleanup_jobs the
// sole mechanism) is explicitly NOT done here. Nothing yet reads
// message_cleanup_jobs to actually delete a message — that needs a real
// consumer (a claim/poll loop, mirroring shared/scheduler's own poll
// loop), which the master plan's own Phase E ("shadow cleanup planner":
// resolve the policy and create the job, but don't delete yet) and Phase
// F (the real spare-capacity-gated deleter) explicitly sequence AFTER
// this durable-schema phase — attempting item 5 before a working consumer
// exists would leave nothing enforcing deletion at all. This file is
// therefore purely additive: existing ActionWarn auto-delete behavior
// (the scheduler-task/in-process-timer path in worker.go's
// sendWarnMessage) is completely untouched, on or off. Enabling
// MESSAGE_LIFECYCLE_RECEIPTS_ENABLED only makes new receipt/job ROWS
// start existing; nothing consumes them yet.

// recordMessageReceipt persists a durable receipt (and, when the resolved
// policy calls for eventual deletion, a paired cleanup job) for one
// successful send. Called from finish() only when
// messageLifecycleReceiptsEnabled is true and sentRef.MessageID != 0 (a
// real ActionSendMessage/ActionSendPhoto send — see execute()'s own
// sentRef out-parameter, plan 062). Best-effort and fully non-critical,
// matching Group Intelligence's own §8.4 "noncritical, log-and-continue"
// posture applied here to the same principle: a lost receipt degrades
// this future feature's own bookkeeping, never the actual moderation/send
// path that already succeeded before this function was ever called.
func (w *Worker) recordMessageReceipt(ctx context.Context, req models.ActionRequest, sentRef TelegramMessageRef) {
	if w.pg == nil || sentRef.MessageID == 0 {
		return
	}

	policy := w.resolveMessageLifetimePolicy(ctx, req.GroupID)

	var deleteDueAt *time.Time
	lifetimeMode := string(policy.Mode)
	if tg, err := groupsettings.ToTelegramUILifetime(policy); err == nil && !tg.Permanent {
		due := sentRef.SentAt.Add(time.Duration(tg.AfterSeconds) * time.Second)
		deleteDueAt = &due
	}
	// A LifetimeSession policy (or any ToTelegramUILifetime error) has no
	// fixed duration to compute here — falls through with deleteDueAt
	// left nil, i.e. no cleanup job, same as an explicit "keep". Session
	// mode's own close/timeout-driven deletion (§5.1) needs a real
	// consumer of that event, out of scope for this pass same as item 5
	// above.

	receipt := pgstore.TelegramMessageReceipt{
		ActionID:     idempotencyKeyFor(req),
		ChatID:       sentRef.ChatID,
		MessageID:    sentRef.MessageID,
		SenderBotID:  sentRef.SenderBotID,
		Surface:      surfaceForAction(req.Action),
		SentAt:       sentRef.SentAt,
		LifetimeMode: lifetimeMode,
		DeleteDueAt:  deleteDueAt,
		ThreadID:     sentRef.ThreadID,
	}

	if _, _, err := w.pg.CreateMessageReceipt(ctx, receipt, w.messageCleanupDeadlineAfter); err != nil {
		w.log.Warn("message lifecycle: create receipt failed — non-critical",
			logger.Error(err), logger.Int64("group_id", req.GroupID), logger.Int64("message_id", sentRef.MessageID))
	}
}

// resolveMessageLifetimePolicy walks plan 015 §5.2's precedence chain
// using what's actually available at this call site today: a group's
// stored MessageLifetimeDefault as the group-default level, and the
// durable per-group AutoDeleteSecs as the fallback. No ENV setting
// participates in message lifetime resolution. TrustedExplicit,
// TemplateDeleteAfterSecs, and
// PerSurfaceGroupPolicy are all left nil: no caller of execute() sets a
// per-message policy yet, ActionWarn/ActionSendMessage/ActionSendPhoto
// aren't associated with a groupsettings.MessageTemplate the way
// /rules or /welcome are, and MessageLifetimeSurfaces has no per-surface
// read path built yet (Settings.MessageLifetimeSurfaces exists as
// storage, plan 058, but nothing populates a per-surface lookup here —
// flagged as a real future improvement, not guessed at). A resolve
// error (an invalid stored policy) degrades to LifetimeKeep, matching
// this whole subsystem's established fail-closed posture rather than
// blocking or guessing.
func (w *Worker) resolveMessageLifetimePolicy(ctx context.Context, groupID int64) groupsettings.MessageLifetimePolicy {
	var groupDefault *groupsettings.MessageLifetimePolicy
	autoDeleteSecs := groupsettings.DefaultAutoDeleteSecs
	if w.settings != nil {
		if snap, err := w.settings.Get(ctx, groupID); err == nil {
			groupDefault = snap.Settings.MessageLifetimeDefault
			if snap.Settings.AutoDeleteSecs != nil {
				autoDeleteSecs = *snap.Settings.AutoDeleteSecs
			}
		}
	}

	databaseDefault := groupsettings.LegacyAutoDeleteSecsToPolicy(&autoDeleteSecs)

	policy, err := groupsettings.ResolveMessageLifetime(groupsettings.LifetimePrecedenceInputs{
		GroupDefault:  groupDefault,
		SystemDefault: &databaseDefault,
	}, groupsettings.DefaultPlatformLifetimeBounds)
	if err != nil {
		w.log.Warn("message lifecycle: resolve policy failed — falling back to keep", logger.Error(err), logger.Int64("group_id", groupID))
		return groupsettings.MessageLifetimePolicy{Mode: groupsettings.LifetimeKeep}
	}
	return policy
}

// surfaceForAction is a minimal, honest v1 surface mapping — plan 013's
// own MessageSurface enum (shared/groupsettings, plan 057) is the eventual
// intended vocabulary, but nothing threads a real MessageSurface value
// through models.ActionRequest yet (that needs its own dedicated pass:
// every one of the 57 ActionRequest producer call sites plan 055's
// inventory found would need to set it). This function only ever sees the
// two action types execute() actually populates a sentRef for
// (ActionSendMessage/ActionSendPhoto — see execute()'s own sentRef
// out-parameter), so it maps directly off ActionType rather than
// guessing at a fuller taxonomy this pass has no real signal for.
func surfaceForAction(action models.ActionType) string {
	switch action {
	case models.ActionSendPhoto:
		return "send_photo"
	default:
		return "send_message"
	}
}
