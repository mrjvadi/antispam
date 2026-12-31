package actionworker

import (
	"context"
	"time"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// automatedwarn.go makes an automated warn actually count.
//
// Live report, 2026-08-21: with «قفل لینک اخطار» set, every matching
// message sent the user a warning and nothing else — "اصلا به اخطار های
// کاربر اضافه نمیکنه". Correct: pgstore.AddWarn had exactly one caller,
// command-handler's admin /warn. A Rule Engine ActionWarn reached
// action-worker, which only ever sent a chat message, so an automated warn
// never touched the warns table, never appeared in /info or «اخطارها», and
// could never reach the group's warn limit. A lock in warn mode was, in
// effect, a lock in "annoy" mode.
//
// AddWarn had already anticipated this — its doc comment describes
// warnedBy=0 as "an automated/system warn with no human actor" and routes
// it through nullInt64 — but no producer ever passed it. Same
// capability-built-setter-never-wired shape as the ephemeral send fixed
// the same day.
//
// Escalation lives here rather than being published back as a separate
// ActionBan: action-worker is already holding the Telegram client and the
// bot has already been capability-checked for this group, so the ban is a
// direct call. That also keeps the count and the decision atomic from the
// group's point of view — no window where the warn is recorded but the
// resulting ban is still queued behind other traffic.

// defaultWarnLimit mirrors command-handler's own fallback for a group whose
// settings can't be read; both paths must agree or an automated warn would
// escalate on a different count than an admin's.
const defaultWarnLimit = 3

// applyAutomatedWarn records the warn, then either escalates to a ban at
// the group's limit or tells the offender where they now stand.
//
// The notice is ephemeral — only the offender sees it, same as every other
// automated moderation notice (see models.appendAutoNotice).
func (w *Worker) applyAutomatedWarn(ctx context.Context, client *telegramClient, req models.ActionRequest) error {
	// Final immunity gate, re-checked here because escalation executes
	// ban/kick/mute directly inside this path (fix-COURT.md D-01): an
	// immune or unknown target is neither counted nor escalated.
	if gate := w.checkImmunityGate(ctx, req); gate.blocked {
		extra := map[string]any{"immunity_reason": gate.result.Reason, "immunity_state": gate.result.State.String()}
		if gate.err != nil {
			extra["gate_error"] = gate.err.Error()
		}
		return w.recordTerminal(ctx, req, client.botID(), client, gate.outcome, gate.outcome, extra, true)
	}
	if w.pg == nil && w.addWarnHook == nil {
		// Recording is the whole point of this path; without Postgres the
		// warn cannot count, so this is a retryable failure, never a
		// silent fake success.
		return errAuditUnavailable
	}

	// warnedBy = 0: no human actor. Deliberately not the bot's own id — the
	// bot is not a group member with a users(id) row, and "who warned" is
	// meaningfully absent here, not merely unknown.
	var count int64
	var err error
	if w.addWarnHook != nil {
		count, err = w.addWarnHook(ctx, req.GroupID, req.UserID, req.Reason)
	} else {
		count, err = w.pg.AddWarn(ctx, req.GroupID, req.UserID, 0, req.Reason)
	}
	if err != nil {
		// Retryable: returning the error lets JetStream redeliver rather
		// than dropping a warn on a transient database blip.
		return err
	}

	limit, lang, escalation, escalationSecs := w.warnPolicy(ctx, req.GroupID)

	if count >= int64(limit) {
		// Re-check immunity for the escalation action itself: immunity
		// granted between the warn gate and now must stop the ban/mute.
		escReq := req
		escReq.Action = escalationActionType(escalation)
		escReq.Duration = escalationSecs
		if escReq.Action != models.ActionWarn {
			if gate := w.checkImmunityGate(ctx, escReq); gate.blocked {
				extra := map[string]any{"immunity_reason": gate.result.Reason, "immunity_state": gate.result.State.String(), "warn_count": count, "warn_limit": limit}
				if gate.err != nil {
					extra["gate_error"] = gate.err.Error()
				}
				if err := w.writeWarnAudit(ctx, req, count, limit, "auto_warn_escalation_blocked"); err != nil {
					return err
				}
				return w.recordTerminal(ctx, escReq, client.botID(), client, gate.outcome, gate.outcome, extra, true)
			}
		}
		// Whatever the group configured — a mute unless its admins chose
		// otherwise. This used to be an unconditional ban.
		if err := w.applyWarnEscalation(ctx, client, req, escalation, escalationSecs); err != nil {
			return err
		}
		w.log.Warn("automated warn limit reached",
			logger.Int64("group_id", req.GroupID), logger.Int64("user_id", req.UserID),
			logger.Int64("warn_count", count), logger.Int("warn_limit", limit),
			logger.String("escalation", string(escalation)), logger.String("rule", req.RuleName))
		w.notifyOffender(ctx, client, req, warnLimitNotice(lang, escalation, req.UserID, count, limit))
		// Announced to the group as well, not only to the person
		// (2026-08-23 request). Reaching a warn limit is the one automated
		// outcome the rest of the group has a stake in: it is the moment
		// somebody stops being able to post, and an admin watching the chat
		// needs to see it happen without going to look for it.
		w.announceToGroup(ctx, client, req, warnLimitAnnouncement(lang, escalation, req.UserID, count, limit))
		// Log-channel mirror of the escalation itself, in addition to the
		// group announcement above.
		w.forwardToLogChannel(ctx, escReq, client.botID(), "succeeded")
		return w.writeWarnAudit(ctx, req, count, limit, "auto_warn_"+string(escalation))
	}

	w.notifyOffender(ctx, client, req, locale.T(lang, "auto.action_warn_count", locale.Mention(req.UserID, ""), count, limit))
	return w.writeWarnAudit(ctx, req, count, limit, "auto_warn")
}

func escalationActionType(action models.PolicyAction) models.ActionType {
	switch action {
	case models.PolicyActionBan:
		return models.ActionBan
	case models.PolicyActionKick:
		return models.ActionKick
	case models.PolicyActionDeleteOnly:
		return models.ActionDelete
	case models.PolicyActionWarn:
		return models.ActionWarn
	default:
		return models.ActionMute
	}
}

// warnPolicy reads the group's warn limit, language, and what it wants done
// when that limit is reached.
//
// Every fallback here is the safe one: a group whose settings cannot be read
// gets a mute, never a ban. See groupsettings.EffectiveWarnLimitAction.
func (w *Worker) warnPolicy(ctx context.Context, groupID int64) (limit int, lang locale.Lang, escalation models.PolicyAction, escalationSecs int) {
	limit, lang = defaultWarnLimit, locale.DefaultLang
	escalation, escalationSecs = models.PolicyActionMute, int(groupsettings.DefaultWarnLimitDurationSecs)
	if w.settings == nil {
		return
	}
	snap, err := w.settings.Get(ctx, groupID)
	if err != nil {
		w.log.Warn("automated warn: settings read failed — using defaults",
			logger.Error(err), logger.Int64("group_id", groupID))
		return
	}
	if snap.Settings.WarnLimit > 0 {
		limit = snap.Settings.WarnLimit
	}
	if snap.Settings.Language != "" {
		lang = locale.Lang(snap.Settings.Language)
	}
	escalation, escalationSecs = snap.Settings.EffectiveWarnLimitAction()
	return
}

// applyWarnEscalation carries out the group's chosen warn-limit action.
func (w *Worker) applyWarnEscalation(ctx context.Context, client *telegramClient, req models.ActionRequest, action models.PolicyAction, seconds int) error {
	switch action {
	case models.PolicyActionBan:
		return client.banUser(ctx, req.GroupID, req.UserID, 0, false)
	case models.PolicyActionKick:
		// A kick is a ban immediately followed by an unban: the user is
		// removed but may rejoin, which is what "اخراج" means here.
		if err := client.banUser(ctx, req.GroupID, req.UserID, 0, false); err != nil {
			return err
		}
		return client.unbanUser(ctx, req.GroupID, req.UserID)
	case models.PolicyActionDeleteOnly, models.PolicyActionWarn:
		// Nothing further to do to the sender; the warn itself is recorded.
		return nil
	default: // mute
		until := time.Now().Add(time.Duration(seconds) * time.Second).Unix()
		return client.restrictUser(ctx, req.GroupID, req.UserID, until, false, nil)
	}
}

// warnLimitNotice builds what the offender sees when they hit the limit.
//
// Every branch spells its key out as a literal rather than computing one.
// The previous version returned the key from a helper, and the arity guard
// in localeargs_test.go can only inspect literal keys — so it could not see
// that three of these four templates contain {mention} while the call
// passed no locale.Mention. The result reached users as the literal text
// "{mention}" in their warning. A key that a tool cannot read is a key
// nothing checks.
func warnLimitNotice(lang locale.Lang, action models.PolicyAction, userID int64, count int64, limit int) string {
	switch action {
	case models.PolicyActionBan:
		return locale.T(lang, "auto.warn_limit_ban", locale.Mention(userID, ""), count, limit)
	case models.PolicyActionKick:
		return locale.T(lang, "auto.warn_limit_kick", locale.Mention(userID, ""), count, limit)
	case models.PolicyActionDeleteOnly, models.PolicyActionWarn:
		return locale.T(lang, "auto.warn_limit_reached", locale.Mention(userID, ""), count, limit)
	default:
		return locale.T(lang, "auto.warn_limit_mute", locale.Mention(userID, ""), count, limit)
	}
}

// warnLimitAnnouncement is the group-visible counterpart — third person,
// where the notice above is second person.
func warnLimitAnnouncement(lang locale.Lang, action models.PolicyAction, userID int64, count int64, limit int) string {
	switch action {
	case models.PolicyActionBan:
		return locale.T(lang, "auto.warn_limit_public_ban", locale.Mention(userID, ""), count, limit)
	case models.PolicyActionKick:
		return locale.T(lang, "auto.warn_limit_public_kick", locale.Mention(userID, ""), count, limit)
	case models.PolicyActionDeleteOnly, models.PolicyActionWarn:
		return locale.T(lang, "auto.warn_limit_public_reached", locale.Mention(userID, ""), count, limit)
	default:
		return locale.T(lang, "auto.warn_limit_public_mute", locale.Mention(userID, ""), count, limit)
	}
}

// announceToGroup posts a message everyone in the chat can see.
//
// Best-effort, like every other notice here: the enforcement already
// happened and is already audited, so a failed announcement must not fail
// or retry the warn.
func (w *Worker) announceToGroup(ctx context.Context, client *telegramClient, req models.ActionRequest, text string) {
	if text == "" {
		return
	}
	if _, err := client.sendMessageWithOptions(ctx, req.GroupID, text, SendOptions{}); err != nil {
		w.log.Warn("warn limit: public announcement failed", logger.Error(err),
			logger.Int64("group_id", req.GroupID), logger.Int64("user_id", req.UserID))
	}
}

// notifyOffender sends one ephemeral message to the warned user. Failing to
// deliver it must not fail the warn itself — the record and any ban already
// happened, and Telegram does not guarantee ephemeral delivery anyway.
func (w *Worker) notifyOffender(ctx context.Context, client *telegramClient, req models.ActionRequest, text string) {
	if _, err := client.sendMessageWithOptions(ctx, req.GroupID, text, SendOptions{
		ReceiverUserID: req.UserID,
	}); err != nil {
		w.log.Warn("automated warn notice failed", logger.Error(err),
			logger.Int64("group_id", req.GroupID), logger.Int64("user_id", req.UserID))
	}
}

// writeWarnAudit records the warn decision with its full origin; the
// error is returned so a failed audit retries instead of reporting a
// fake success (fix-COURT.md category 3).
func (w *Worker) writeWarnAudit(ctx context.Context, req models.ActionRequest, count int64, limit int, action string) error {
	entry := w.auditEntryFor(ctx, req, 0, "succeeded", "ok",
		map[string]any{"warn_count": count, "warn_limit": limit})
	entry.Action = action
	return w.writeAudit(ctx, entry)
}

// compile-time guard that the settings snapshot field this file relies on
// still exists under that name.
var _ = groupsettings.Settings{}.WarnLimit

// sendConfirmText delivers an ActionRequest's confirmation, if it carries
// one, after the action itself has succeeded.
//
// Best-effort by design: the moderation action has already happened and is
// already audited, so a failed confirmation must not fail or retry the
// request — a retry would re-execute the action to re-send a message.
func (w *Worker) sendConfirmText(ctx context.Context, client *telegramClient, req models.ActionRequest) {
	if req.ConfirmText == "" {
		return
	}
	if _, err := client.sendMessageWithOptions(ctx, req.GroupID, req.ConfirmText, SendOptions{}); err != nil {
		w.log.Warn("action confirmation failed to send", logger.Error(err),
			logger.Int64("group_id", req.GroupID), logger.String("action", string(req.Action)))
	}
}
