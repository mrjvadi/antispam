package actionworker

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/tracer"
)

// gate.go is action-worker's final immunity + dry-run gate and terminal
// recorder (fix-COURT.md §1, categories 1/3/5/6, packages 1/2/5). Every punitive
// execution path in this service — the normal queue, aggregation, warn
// escalation, scheduled captcha/join-request tasks and the per-group
// fan-out of a global ban — passes checkImmunityGate before any Telegram
// call, and every terminal disposition (succeeded, already-applied,
// permanent, immune-blocked, unknown-blocked, duplicate, pause-drop,
// superseded) is recorded through recordTerminal: structured log, audit
// row carrying ActorID/Producer/DecisionID, outcome event, and a visible
// notification. A producer that forgot its own gate is no longer an
// excuse to punish a VIP/exempt/admin/creator, and a manual request
// carrying an ActorID is gated exactly like an automated one — the only
// exemption is a named service delete (command/panel/bot-message cleanup).

// isPunitiveRequest is models.ActionRequest.IsPunitive: only an exact
// named service producer (models.namedServiceDeleteProducers) exempts a
// delete; a legacy Reason label or a Producer merely containing
// "cleanup"/"panel" never does.
func isPunitiveRequest(req models.ActionRequest) bool {
	return req.IsPunitive()
}

// isAutomatedRequest reports whether the fleet-wide automation pause
// applies: a punitive request with no human actor, or any rule-driven
// request. A manual/fan-out/federation request carries its ActorID and is
// never pause-dropped; guessing from an empty RuleName is gone.
func isAutomatedRequest(req models.ActionRequest) bool {
	if req.ActorID != 0 {
		return false
	}
	return req.RuleName != "" || isPunitiveRequest(req)
}

// gateOutcome is checkImmunityGate's verdict.
type gateOutcome struct {
	blocked bool
	outcome string // "immune_blocked" | "unknown_blocked" | "dry_run" when blocked
	result  groupsettings.ImmunityResult
	err     error // the lookup error behind an unknown verdict, if any
}

// checkImmunityGate decides whether req may execute. Non-punitive
// requests pass; demote passes unless the target is the creator (or
// immunity is unknown — demoting on an unread snapshot could demote the
// creator); a global ban is gated per destination group inside
// executeGlobalBan, not here, since it has no single group. An unknown
// target or an unknown immunity verdict blocks (fail-closed).
//
// Dry-run is enforced here, at execution time, not only by producers
// (fix-COURT.md category 6, LAW-ANTISPAM-DRYRUN-01): a punitive request
// queued before dry-run was switched on, a manual command, a fan-out
// destination and a scheduled punitive task all stop here with a
// recorded dry_run disposition and a visible notice — no Telegram call.
// An unreadable/degraded settings snapshot is unknown, never "dry-run
// off": punitive execution fails closed.
func (w *Worker) checkImmunityGate(ctx context.Context, req models.ActionRequest) gateOutcome {
	demote := req.Action == models.ActionDemote
	// A whole-group lock (or a restrictive permission flip) mutes every
	// member at once; it has no single target for immunity, but dry-run
	// still stops it. Reopen/granting a permission restores and passes.
	groupLock := req.Action == models.ActionLockGroup ||
		(req.Action == models.ActionSetChatPermission && !req.PermissionValue)
	if groupLock {
		if dryRun, err := w.lookupDryRun(ctx, req.GroupID); err != nil {
			return gateOutcome{
				blocked: true, outcome: "unknown_blocked",
				result: groupsettings.ImmunityResult{State: groupsettings.ImmunityUnknown, Reason: groupsettings.ImmunityReasonUnknown},
				err:    fmt.Errorf("dry-run settings read: %w", err),
			}
		} else if dryRun {
			return gateOutcome{blocked: true, outcome: "dry_run",
				result: groupsettings.ImmunityResult{State: groupsettings.ImmunityUnknown, Reason: "dry_run"}}
		}
		return gateOutcome{}
	}
	if !demote && !isPunitiveRequest(req) {
		return gateOutcome{}
	}
	// Origin contract enforced at the execution boundary: a punitive
	// (or demote) request with no Producer is a recorded rejection,
	// never executed and never laundered into a default producer.
	// This includes ActionGlobalBan, whose per-group fan-out would
	// otherwise invent an origin for it.
	if strings.TrimSpace(req.Producer) == "" {
		return gateOutcome{
			blocked: true, outcome: "missing_producer",
			result: groupsettings.ImmunityResult{State: groupsettings.ImmunityUnknown, Reason: groupsettings.ImmunityReasonUnknown},
			err:    errors.New("punitive request has no producer"),
		}
	}
	if req.Action == models.ActionGlobalBan {
		return gateOutcome{}
	}
	if dryRun, err := w.lookupDryRun(ctx, req.GroupID); err != nil {
		return gateOutcome{
			blocked: true, outcome: "unknown_blocked",
			result: groupsettings.ImmunityResult{State: groupsettings.ImmunityUnknown, Reason: groupsettings.ImmunityReasonUnknown},
			err:    fmt.Errorf("dry-run settings read: %w", err),
		}
	} else if dryRun {
		return gateOutcome{blocked: true, outcome: "dry_run",
			result: groupsettings.ImmunityResult{State: groupsettings.ImmunityUnknown, Reason: "dry_run"}}
	}
	target := req.PunitiveTargetID()
	if target == 0 {
		return gateOutcome{
			blocked: true, outcome: "unknown_blocked",
			result: groupsettings.ImmunityResult{State: groupsettings.ImmunityUnknown, Reason: groupsettings.ImmunityReasonUnknown},
			err:    errors.New("punitive request has no target/author id"),
		}
	}
	res, err := w.lookupImmunity(ctx, req.GroupID, target)
	if err != nil || res.State == groupsettings.ImmunityUnknown {
		if err == nil {
			err = errors.New("immunity unknown")
		}
		return gateOutcome{blocked: true, outcome: "unknown_blocked", result: res, err: err}
	}
	if res.State == groupsettings.ImmunityImmune && (!demote || res.Creator) {
		return gateOutcome{blocked: true, outcome: "immune_blocked", result: res}
	}
	return gateOutcome{result: res}
}

func (w *Worker) lookupImmunity(ctx context.Context, groupID, userID int64) (groupsettings.ImmunityResult, error) {
	if w.immunityCheck != nil {
		return w.immunityCheck(ctx, groupID, userID)
	}
	if w.settings == nil {
		return groupsettings.ImmunityResult{State: groupsettings.ImmunityUnknown, Reason: groupsettings.ImmunityReasonUnknown},
			errors.New("groupsettings store unavailable")
	}
	return w.settings.CheckImmunity(ctx, groupID, userID)
}

// lookupDryRun reads the group's CURRENT dry-run flag at execution time.
// A read error, a nil/degraded snapshot (defaults carry DryRunEnabled=false
// because the read failed, not because the group chose it) or a snapshot
// of another group is an error — unknown — and the caller fails closed.
func (w *Worker) lookupDryRun(ctx context.Context, groupID int64) (bool, error) {
	if w.dryRunCheck != nil {
		return w.dryRunCheck(ctx, groupID)
	}
	if w.settings == nil {
		return false, errors.New("groupsettings store unavailable")
	}
	snap, err := w.settings.Get(ctx, groupID)
	if err != nil {
		return false, err
	}
	if snap == nil || snap.Degraded || snap.GroupID != groupID {
		return false, errors.New("settings snapshot degraded or mismatched")
	}
	return snap.Settings.DryRunEnabled, nil
}

// ── structured action log ────────────────────────────────────────────────────

func (w *Worker) actionLogFields(req models.ActionRequest) []logger.Field {
	return []logger.Field{
		logger.String("producer", req.Producer),
		logger.String("decision_id", req.DecisionID),
		logger.Int64("actor_id", req.ActorID),
		logger.Int64("group_id", req.GroupID),
		logger.Int64("user_id", req.UserID),
		logger.Int64("author_id", req.AuthorID),
		logger.Int64("message_id", req.MessageID),
		logger.String("action", string(req.Action)),
		logger.String("reason", req.Reason),
		logger.String("rule", req.RuleName),
	}
}

func (w *Worker) logActionStart(req models.ActionRequest) {
	if w.log == nil || (!isPunitiveRequest(req) && req.Action != models.ActionDemote) {
		return
	}
	w.log.Info("punitive action started", w.actionLogFields(req)...)
}

func (w *Worker) logActionEnd(req models.ActionRequest, outcome string, err error) {
	if w.log == nil || (!isPunitiveRequest(req) && req.Action != models.ActionDemote) {
		return
	}
	fields := append(w.actionLogFields(req), logger.String("outcome", outcome))
	if err != nil {
		fields = append(fields, logger.Error(err))
		w.log.Warn("punitive action finished", fields...)
		return
	}
	w.log.Info("punitive action finished", fields...)
}

// ── audit + outcome + notification ───────────────────────────────────────────

// writeAudit is the one audit sink for this service. An absent Postgres
// store is an error, not a silent success: a punitive action whose audit
// cannot be written must retry/dead-letter, never report ok.
var errAuditUnavailable = errors.New("audit store unavailable")

func (w *Worker) writeAudit(ctx context.Context, e pgstore.AuditEntry) error {
	if w.auditWrite != nil {
		return w.auditWrite(ctx, e)
	}
	if w.pg == nil {
		return errAuditUnavailable
	}
	return w.pg.WriteAuditLog(ctx, e)
}

func (w *Worker) auditEntryFor(ctx context.Context, req models.ActionRequest, botID int64, outcome, telegramResult string, extra map[string]any) pgstore.AuditEntry {
	meta := map[string]any{
		"message_id":  req.MessageID,
		"bot_id":      botID,
		"global":      req.Global,
		"duration":    req.Duration,
		"producer":    req.Producer,
		"decision_id": req.DecisionID,
		"actor_id":    req.ActorID,
		"author_id":   req.AuthorID,
		"outcome":     outcome,
	}
	for k, v := range extra {
		meta[k] = v
	}
	target := req.UserID
	if target == 0 {
		target = req.AuthorID
	}
	return pgstore.AuditEntry{
		GroupID:           req.GroupID,
		TargetID:          target,
		ActorID:           req.ActorID,
		Action:            string(req.Action),
		Reason:            req.Reason,
		Metadata:          meta,
		RuleName:          req.RuleName,
		RuleVersion:       req.RuleVersion,
		Confidence:        req.Confidence,
		SelectedActionBot: botID,
		TelegramAPIResult: telegramResult,
		TraceID:           tracer.TraceIDFromContext(ctx),
	}
}

// recordTerminal records one terminal disposition: audit row first (its
// failure is returned so the caller can Nak/retry instead of Acking a
// fake success), then the outcome event and the end log. Notification is
// the caller's step (notifyDefault) so a confirmation text can be ordered
// after the audit write; pass notify=true for dispositions with no
// confirmation of their own (blocked, permanent, duplicate, pause-drop).
func (w *Worker) recordTerminal(ctx context.Context, req models.ActionRequest, botID int64, client *telegramClient, outcome, telegramResult string, extra map[string]any, notify bool) error {
	if err := w.writeAudit(ctx, w.auditEntryFor(ctx, req, botID, outcome, telegramResult, extra)); err != nil {
		if w.log != nil {
			fields := append(w.actionLogFields(req),
				logger.String("outcome", outcome), logger.Error(err))
			w.log.Error("audit write failed — action not acknowledged as success", fields...)
		}
		return fmt.Errorf("write audit log: %w", err)
	}
	if notify {
		w.notifyDefault(ctx, client, req, outcome)
	}
	var sentMessageID int64
	if extra != nil {
		if v, ok := extra["sent_message_id"].(int64); ok {
			sentMessageID = v
		}
	}
	w.publishActionOutcome(ctx, req, outcome, telegramClassForOutcome(outcome), sentMessageID)
	w.logActionEnd(req, outcome, nil)
	return nil
}

func telegramClassForOutcome(outcome string) string {
	if outcome == "failed" {
		return "permanent"
	}
	return ""
}

// notifyDefault is the default visible notification every punitive
// disposition gets (fix-COURT.md category 3): at least one visible
// group/user notice PLUS the group's log channel when configured —
// the log channel never replaces the visible notice, so a configured
// log channel cannot make a ban/delete silent to the group. When the
// producer supplied ConfirmText and the action succeeded, that text is
// the visible notice and only the log channel is added here (no second
// group message). Internal reasons are never published to the group;
// the log-channel entry carries the reason as before. Best-effort: a
// failed notice is logged, never un-executes the action, but it is
// never silent in the log either.
func (w *Worker) notifyDefault(ctx context.Context, client *telegramClient, req models.ActionRequest, outcome string) {
	if !isPunitiveRequest(req) && req.Action != models.ActionDemote &&
		req.Action != models.ActionLockGroup && req.Action != models.ActionReopenGroup {
		return
	}
	if client == nil {
		client = w.anyBotClient()
	}
	if client == nil {
		if w.log != nil {
			w.log.Warn("default notification skipped — no bot client available",
				append(w.actionLogFields(req), logger.String("outcome", outcome))...)
		}
		return
	}
	w.forwardToLogChannel(ctx, req, client.botID(), outcome)
	succeeded := outcome == "succeeded" || outcome == "already_applied"
	if succeeded && req.ConfirmText != "" {
		return // the confirmation is the visible group notice
	}
	switch req.Action {
	case models.ActionBan, models.ActionKick, models.ActionMute,
		models.ActionDelete, models.ActionPurge, models.ActionDeclineJoinRequest:
	default:
		if outcome != "dry_run" {
			return // warn/demote/lock: own message or log channel is the notice
		}
		// A dry-run-suppressed warn/demote has no message of its own;
		// the dry-run notice below is its visible اطلاع.
	}
	if req.GroupID == 0 {
		return // no group to notify (e.g. rejected global ban); audit+log stand
	}
	text := w.defaultNoticeText(ctx, req, outcome)
	if text == "" {
		return
	}
	if _, err := client.sendMessageWithOptions(ctx, req.GroupID, text, SendOptions{}); err != nil && w.log != nil {
		w.log.Warn("default group notification failed",
			append(w.actionLogFields(req), logger.String("outcome", outcome), logger.Error(err))...)
	}
}

func (w *Worker) anyBotClient() *telegramClient {
	w.botsMu.RLock()
	defer w.botsMu.RUnlock()
	for _, c := range w.bots {
		return c
	}
	return nil
}

func (w *Worker) groupLang(ctx context.Context, groupID int64) locale.Lang {
	if w.settings != nil {
		if snap, err := w.settings.Get(ctx, groupID); err == nil && snap.Settings.Language != "" {
			return locale.Lang(snap.Settings.Language)
		}
	}
	return locale.DefaultLang
}

// defaultNoticeText renders the short group notice. Successful actions
// reuse the existing locale templates; blocked/failed dispositions use
// plain fa/en strings because shared/locale is outside this change's
// scope and no existing key states them.
func (w *Worker) defaultNoticeText(ctx context.Context, req models.ActionRequest, outcome string) string {
	lang := w.groupLang(ctx, req.GroupID)
	target := req.PunitiveTargetID()
	if outcome != "succeeded" && outcome != "already_applied" {
		if lang == locale.En {
			switch outcome {
			case "immune_blocked":
				return "No action was taken: this user is immune in this group."
			case "unknown_blocked":
				return "No action was taken: immunity could not be verified."
			case "missing_producer":
				return "No action was taken: the request had no recorded origin."
			case "dry_run":
				return "No action was taken: this group is in dry-run mode, so the action was only recorded."
			default:
				return "The requested action could not be completed."
			}
		}
		switch outcome {
		case "immune_blocked":
			return "اقدامی انجام نشد: این کاربر در این گروه مصون است."
		case "unknown_blocked":
			return "اقدامی انجام نشد: مصونیت کاربر قابل بررسی نبود."
		case "missing_producer":
			return "اقدامی انجام نشد: منشأ این درخواست ثبت نشده بود."
		case "dry_run":
			return "اقدامی انجام نشد: این گروه در حالت dry-run است و اقدام فقط ثبت شد."
		default:
			return "اقدام درخواستی انجام نشد."
		}
	}
	switch req.Action {
	case models.ActionBan, models.ActionGlobalBan:
		return locale.T(lang, "auto.action_ban", locale.Mention(target, ""))
	case models.ActionKick:
		return locale.T(lang, "auto.action_kick", locale.Mention(target, ""))
	case models.ActionMute:
		return locale.T(lang, "auto.action_mute", locale.Mention(target, ""), durationNoticeText(req.Duration))
	case models.ActionDelete:
		return locale.T(lang, "cmd.del_user_done", locale.Mention(target, ""), 1)
	case models.ActionPurge:
		return locale.T(lang, "cmd.purge_done", len(req.MessageIDs))
	case models.ActionDeclineJoinRequest:
		if lang == locale.En {
			return "A join request was declined."
		}
		return "درخواست عضویت رد شد."
	default:
		return ""
	}
}

func durationNoticeText(seconds int) string {
	switch {
	case seconds <= 0:
		return "∞"
	case seconds%86400 == 0:
		return fmt.Sprintf("%dd", seconds/86400)
	case seconds%3600 == 0:
		return fmt.Sprintf("%dh", seconds/3600)
	case seconds%60 == 0:
		return fmt.Sprintf("%dm", seconds/60)
	default:
		return fmt.Sprintf("%ds", seconds)
	}
}
