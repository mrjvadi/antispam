// Package cmdhandler's federation.go: /newfed, /renamefed, /joinfed,
// /leavefed, /fedinfo, /fedadmins, /addfedadmin, /removefedadmin, /fban,
// /unfban, /fedbans (plan 008 §10). Every command is typed inside the
// group it affects — there is no separate PM-based federation management
// surface this pass (flagged as a follow-up).
//
// fban/unfban fan-out deliberately reuses the existing per-group
// models.ActionBan/ActionUnban path instead of a new ActionType or a
// dedicated federation-service: action-worker already executes and
// audits a per-group ban/unban exactly once each, idempotently, so
// looping ListFederationGroupIDs and publishing one plain ActionRequest
// per group needs zero new action-worker code — matching the plan's own
// "Telegram actionها همچنان از action-worker عبور کنند" instruction
// literally, since action-worker never needs to know federations exist.
package cmdhandler

import (
	"context"
	"fmt"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

func (h *Handler) handleNewFedCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	name := strings.TrimSpace(event.Args)
	if name == "" {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.newfed_usage"))
		return
	}
	if h.pg == nil {
		return
	}
	_, publicID, err := h.pg.CreateFederation(ctx, name, event.UserID)
	if err != nil {
		h.log.Error("newfed: create failed", logger.Error(err))
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
		return
	}
	if err := h.auditOrLog(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, ActorID: event.UserID, Action: "fed_create",
		Reason:   fmt.Sprintf("federation %q created", name),
		Metadata: map[string]any{"producer": producerFederation, "federation_name": name},
	}); err != nil {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
		return
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.newfed_done", name, publicID))
}

// requireFederationAdmin resolves the current group's federation and
// checks the caller is one of its admins (or its owner) — the shared gate
// every federation-management command (not the plain read-only ones)
// needs. Returns the federation, or nil with the appropriate reply already
// sent.
func (h *Handler) requireFederationAdmin(ctx context.Context, event models.CommandEvent, lang locale.Lang) *pgstore.Federation {
	if h.pg == nil {
		return nil
	}
	fed, err := h.pg.GetFederationForGroup(ctx, event.ChatID)
	if err != nil {
		h.log.Warn("federation lookup failed", logger.Error(err))
		return nil
	}
	if fed == nil {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.fed_none"))
		return nil
	}
	isAdmin, err := h.pg.IsFederationAdmin(ctx, fed.ID, event.UserID)
	if err != nil || !isAdmin {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.fed_admin_required"))
		return nil
	}
	return fed
}

func (h *Handler) handleRenameFedCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	name := strings.TrimSpace(event.Args)
	if name == "" {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.renamefed_usage"))
		return
	}
	fed := h.requireFederationAdmin(ctx, event, lang)
	if fed == nil {
		return
	}
	if err := h.pg.RenameFederation(ctx, fed.ID, name); err != nil {
		h.log.Error("renamefed: failed", logger.Error(err))
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
		return
	}
	if err := h.auditOrLog(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, ActorID: event.UserID, Action: "fed_rename",
		Reason:   fmt.Sprintf("federation %d renamed to %q", fed.ID, name),
		Metadata: map[string]any{"producer": producerFederation, "federation_id": fed.ID},
	}); err != nil {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
		return
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.renamefed_done", name))
}

// parseJoinFedCode extracts the federation public_id code a /joinfed
// caller typed — a plain trimmed string, ok=false when nothing (or only
// whitespace) was given. Replaces the old commands.ParseInt(..., 10, 64)
// numeric parse: direct user feedback ("شناسه از ۱ نباشه بیاد یه UUID ۱۰
// کاراکتری") moved federation ids from a bare sequential integer to a
// random public_id code, so there is no numeric format left to validate
// here — GetFederationByPublicID's lookup itself is what rejects an
// unknown/malformed code (cmd.joinfed_not_found). Factored out as its own
// function purely so this parsing step has a test that doesn't need a
// live Handler/pgstore at all.
func parseJoinFedCode(args string) (string, bool) {
	code := strings.TrimSpace(args)
	return code, code != ""
}

func (h *Handler) handleJoinFedCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	code, ok := parseJoinFedCode(event.Args)
	if !ok {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.joinfed_usage"))
		return
	}
	if h.pg == nil {
		return
	}
	fed, err := h.pg.GetFederationByPublicID(ctx, code)
	if err != nil || fed == nil {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.joinfed_not_found"))
		return
	}
	// Court category 2: joinfed without the federation owner/manager's
	// approval must not complete membership — a leaked code must not
	// pull a group under another federation's fban fan-out. There is
	// no pending-join store yet (pgstore is outside this change), so
	// the nearest correct interim is: only a federation owner/admin
	// completes the join here; anyone else's attempt is recorded as
	// an audited join REQUEST, the federation owner is notified, and
	// membership does not change. A durable pending-join table with
	// an approve action is the store-side follow-up.
	isFedAdmin, err := h.pg.IsFederationAdmin(ctx, fed.ID, event.UserID)
	if err != nil {
		h.log.Warn("joinfed: federation admin check failed — refusing (fail-closed)", logger.Error(err))
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
		return
	}
	if !isFedAdmin {
		if err := h.auditOrLog(ctx, pgstore.AuditEntry{
			GroupID: event.ChatID, ActorID: event.UserID, TargetID: fed.OwnerID, Action: "fed_join_request",
			Reason:   fmt.Sprintf("join requested for federation %d (%s); awaiting owner/manager approval", fed.ID, fed.Name),
			Metadata: map[string]any{"producer": producerFederation, "federation_id": fed.ID, "outcome": "pending_approval"},
		}); err != nil {
			h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
			return
		}
		// Notify the federation owner (private chat id == user id),
		// pinned to the bot this command arrived on when known.
		if botID, has := resolveBotIDFromLabel(event.BotLabel); has && fed.OwnerID != 0 {
			notice := models.ActionRequest{
				GroupID: fed.OwnerID, Action: models.ActionSendMessage, BotID: botID,
				Reason:   fmt.Sprintf("درخواست پیوستن گروه %d به فدراسیون «%s» ثبت شد و منتظر تایید شماست؛ عضویت هنوز انجام نشده است.", event.ChatID, fed.Name),
				Producer: producerFederation, ActorID: event.UserID,
			}
			h.publishBestEffort(ctx, notice.ActionSubject(), notice)
		}
		h.replyAndCleanup(ctx, event, "درخواست پیوستن ثبت شد و برای مالک فدراسیون ارسال شد؛ عضویت فقط بعد از تایید مالک/مدیر فدراسیون کامل می‌شود.")
		return
	}
	if err := h.pg.JoinFederation(ctx, fed.ID, event.ChatID, event.UserID); err != nil {
		h.log.Error("joinfed: failed", logger.Error(err))
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
		return
	}
	if err := h.auditOrLog(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, ActorID: event.UserID, Action: "fed_join",
		Reason:   fmt.Sprintf("group joined federation %d (%s) by federation owner/admin", fed.ID, fed.Name),
		Metadata: map[string]any{"producer": producerFederation, "federation_id": fed.ID},
	}); err != nil {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
		return
	}
	h.replyAndCleanup(ctx, event, locale.TSafeHTML(lang, "cmd.joinfed_done", fed.Name))
}

func (h *Handler) handleLeaveFedCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	if h.pg == nil {
		return
	}
	fed, err := h.pg.GetFederationForGroup(ctx, event.ChatID)
	if err != nil || fed == nil {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.fed_none"))
		return
	}
	if err := h.pg.LeaveFederation(ctx, event.ChatID); err != nil {
		h.log.Error("leavefed: failed", logger.Error(err))
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
		return
	}
	if err := h.auditOrLog(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, ActorID: event.UserID, Action: "fed_leave",
		Reason:   fmt.Sprintf("group left federation %d (%s)", fed.ID, fed.Name),
		Metadata: map[string]any{"producer": producerFederation, "federation_id": fed.ID},
	}); err != nil {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
		return
	}
	h.replyAndCleanup(ctx, event, locale.TSafeHTML(lang, "cmd.leavefed_done", fed.Name))
}

func (h *Handler) handleFedInfoCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	if h.pg == nil {
		return
	}
	fed, err := h.pg.GetFederationForGroup(ctx, event.ChatID)
	if err != nil || fed == nil {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.fed_none"))
		return
	}
	count, _ := h.pg.CountFederationGroups(ctx, fed.ID)
	h.replyAndCleanup(ctx, event, locale.TSafeHTML(lang, "cmd.fedinfo_card", fed.Name, fed.PublicID, locale.Mention(fed.OwnerID, ""), count))
}

func (h *Handler) handleFedAdminsCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	if h.pg == nil {
		return
	}
	fed, err := h.pg.GetFederationForGroup(ctx, event.ChatID)
	if err != nil || fed == nil {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.fed_none"))
		return
	}
	admins, err := h.pg.ListFederationAdmins(ctx, fed.ID)
	if err != nil || len(admins) == 0 {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.fedadmins_empty"))
		return
	}
	// Owner first, then every admin — resolved in one concurrent pass
	// (parallel.go) rather than one live getChatMember after another; a
	// federation can hold many admins and this is a plain read-only
	// render. Output order is unchanged.
	ids := make([]int64, 0, len(admins)+1)
	ids = append(ids, fed.OwnerID)
	for _, a := range admins {
		ids = append(ids, a.UserID)
	}
	labels := h.userLabels(ctx, event.ChatID, ids)
	lines := make([]string, 0, len(admins)+1)
	lines = append(lines, locale.T(lang, "cmd.fedadmins_owner_line", locale.Mention(fed.OwnerID, labels[0])))
	for i, a := range admins {
		lines = append(lines, locale.T(lang, "cmd.fedadmins_line", locale.Mention(a.UserID, labels[i+1])))
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.fedadmins_header", fed.Name, strings.Join(lines, "\n")))
}

func (h *Handler) handleAddFedAdminCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	targetID, err := h.resolveTarget(ctx, event)
	if err != nil || targetID == 0 {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.addfedadmin_usage"))
		return
	}
	fed := h.requireFederationAdmin(ctx, event, lang)
	if fed == nil {
		return
	}
	if err := h.pg.AddFederationAdmin(ctx, fed.ID, targetID, event.UserID); err != nil {
		h.log.Error("addfedadmin: failed", logger.Error(err))
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
		return
	}
	if err := h.auditOrLog(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, ActorID: event.UserID, TargetID: targetID, Action: "fed_admin_add",
		Reason:   fmt.Sprintf("federation %d admin added", fed.ID),
		Metadata: map[string]any{"producer": producerFederation, "federation_id": fed.ID},
	}); err != nil {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
		return
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.addfedadmin_done", locale.Mention(targetID, h.userLabel(ctx, event.ChatID, targetID))))
}

func (h *Handler) handleRemoveFedAdminCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	targetID, err := h.resolveTarget(ctx, event)
	if err != nil || targetID == 0 {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.addfedadmin_usage"))
		return
	}
	fed := h.requireFederationAdmin(ctx, event, lang)
	if fed == nil {
		return
	}
	if err := h.pg.RemoveFederationAdmin(ctx, fed.ID, targetID); err != nil {
		h.log.Error("removefedadmin: failed", logger.Error(err))
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
		return
	}
	if err := h.auditOrLog(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, ActorID: event.UserID, TargetID: targetID, Action: "fed_admin_remove",
		Reason:   fmt.Sprintf("federation %d admin removed", fed.ID),
		Metadata: map[string]any{"producer": producerFederation, "federation_id": fed.ID},
	}); err != nil {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
		return
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.removefedadmin_done", locale.Mention(targetID, h.userLabel(ctx, event.ChatID, targetID))))
}

// fbanFanoutWarnThreshold is when /fban starts asking for confirmation
// instead of fanning out immediately (plan 008 §10: "fban باید scope
// مشخص و confirmation برای fan-out بزرگ داشته باشد"). A federation this
// small is common (most are a handful of related groups); a real
// confirmation *flow* (a second command/button) is a follow-up — for now
// a fan-out at or above this size is simply refused with a clear error
// telling the admin the federation is too large for this pass's
// one-shot /fban, rather than silently fanning out unbounded.
const fbanFanoutWarnThreshold = 50

func (h *Handler) handleFBanCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	targetID, err := h.resolveTarget(ctx, event)
	if err != nil || targetID == 0 {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.fban_usage"))
		return
	}
	fed := h.requireFederationAdmin(ctx, event, lang)
	if fed == nil {
		return
	}
	reason := strings.TrimSpace(event.Args)
	if event.TargetID == 0 {
		// No reply — the first token of Args was the target, not the reason.
		if _, rest, found := strings.Cut(reason, " "); found {
			reason = strings.TrimSpace(rest)
		} else {
			reason = ""
		}
	}

	groupIDs, err := h.pg.ListFederationGroupIDs(ctx, fed.ID)
	if err != nil {
		h.log.Error("fban: list groups failed", logger.Error(err))
		return
	}
	if len(groupIDs) >= fbanFanoutWarnThreshold {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.fban_too_large", len(groupIDs), fbanFanoutWarnThreshold))
		return
	}

	// Per-destination immunity gate + honest counts (fix-COURT.md
	// §1.2): a target who is VIP/admin/creator in a destination group
	// is refused there, and the reply reports succeeded/refused/
	// failed, never attempts. The durable federation-ban record is
	// written only when at least one group accepted the ban.
	res := h.fanOutChecked(ctx, groupIDs, models.ActionBan, targetID, event.UserID, 0, reason, producerFederation, fmt.Sprintf("cmd:%d:%d:%s", event.ChatID, event.MessageID, event.Command), true)
	recordNote := ""
	if res.Succeeded > 0 {
		if err := h.pg.FBan(ctx, fed.ID, targetID, event.UserID, reason); err != nil {
			h.log.Error("fban: record failed", logger.Error(err))
			recordNote = " [federation ban record failed]"
		}
	}
	auditErr := h.auditFanout(ctx, event.ChatID, event.UserID, targetID, "fban", producerFederation,
		fmt.Sprintf("federation %d ban: %s%s", fed.ID, reason, recordNote), res)
	text := locale.T(lang, "cmd.fban_done", locale.Mention(targetID, h.userLabel(ctx, event.ChatID, targetID)), res.Succeeded) +
		"\n" + fanoutSummaryText(lang, res)
	if auditErr != nil {
		h.log.Error("fban: audit write failed", logger.Error(auditErr))
		text += "\nهشدار: رکورد حسابرسی این اقدام نوشته نشد."
	}
	h.replyAndCleanup(ctx, event, text)
}

func (h *Handler) handleUnFBanCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	targetID, err := h.resolveTarget(ctx, event)
	if err != nil || targetID == 0 {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.fban_usage"))
		return
	}
	fed := h.requireFederationAdmin(ctx, event, lang)
	if fed == nil {
		return
	}
	groupIDs, err := h.pg.ListFederationGroupIDs(ctx, fed.ID)
	if err != nil {
		h.log.Error("unfban: list groups failed", logger.Error(err))
		return
	}
	if err := h.pg.UnFBan(ctx, fed.ID, targetID); err != nil {
		h.log.Error("unfban: record failed", logger.Error(err))
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.panel_error"))
		return
	}
	res := h.fanOutChecked(ctx, groupIDs, models.ActionUnban, targetID, event.UserID, 0,
		fmt.Sprintf("federation %d unban by %d", fed.ID, event.UserID), producerFederation, fmt.Sprintf("cmd:%d:%d:%s", event.ChatID, event.MessageID, event.Command), false)
	auditErr := h.auditFanout(ctx, event.ChatID, event.UserID, targetID, "unfban", producerFederation,
		fmt.Sprintf("federation %d unban", fed.ID), res)
	text := locale.T(lang, "cmd.unfban_done", locale.Mention(targetID, h.userLabel(ctx, event.ChatID, targetID)), res.Succeeded) +
		"\n" + fanoutSummaryText(lang, res)
	if auditErr != nil {
		h.log.Error("unfban: audit write failed", logger.Error(auditErr))
		text += "\nهشدار: رکورد حسابرسی این اقدام نوشته نشد."
	}
	h.replyAndCleanup(ctx, event, text)
}

func (h *Handler) handleFedBansCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	if h.pg == nil {
		return
	}
	fed, err := h.pg.GetFederationForGroup(ctx, event.ChatID)
	if err != nil || fed == nil {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.fed_none"))
		return
	}
	bans, err := h.pg.ListFederationBans(ctx, fed.ID, 30)
	if err != nil || len(bans) == 0 {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.fedbans_empty"))
		return
	}
	lines := make([]string, 0, len(bans))
	for _, b := range bans {
		lines = append(lines, locale.TSafeHTML(lang, "cmd.fedbans_line", locale.Mention(b.UserID, ""), b.Reason))
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.fedbans_header", fed.Name, strings.Join(lines, "\n")))
}
