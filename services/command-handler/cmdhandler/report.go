package cmdhandler

import (
	"context"
	"fmt"
	"html"
	"strconv"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/telegramfmt"
)

// handleReportCommand notifies a group's admins about a reply-reported
// message (plan 008 §5.1: "report باید پیام Replyشده و مدیران مقصد را
// درست resolve کند"). Public — any group member may report, so this is
// dispatched before the generic admin-permission gate (see handler.go).
// Silently no-ops when not sent as a reply: there is nothing to report.
//
// Configurable since 2026-09-03 (DigiAnti's own «گزارش تخلف» screen shape,
// see paneladvreport.go): Settings.ReportEnabled is the master switch,
// ReportTagAdmins decides whether the in-group notice @-mentions every
// admin, and ReportNotifyOwner additionally DMs the group's creator. The
// first two resolve nil-as-true — this command has notified by tagging
// every admin since it shipped, and adding a settings field must not
// silently switch that off for groups that never opted into anything.
func (h *Handler) handleReportCommand(ctx context.Context, event models.CommandEvent) {
	if event.ReplyToID == 0 {
		// Info, not Debug — this project's default LOG_LEVEL is Info, so a
		// Debug-only line here left no visible trace unless LOG_LEVEL=debug
		// was explicitly set.
		h.log.Info("report: no reply — ignoring", logger.Int64("group_id", event.ChatID), logger.Int64("user_id", event.UserID))
		return
	}

	lang := locale.DefaultLang
	var settings groupsettings.Settings
	if snap, err := h.settings.Get(ctx, event.ChatID); err == nil {
		settings = snap.Settings
		lang = locale.Lang(settings.Language)
	}

	if !settings.ReportViolationEnabled() {
		h.log.Info("report: disabled for this group — ignoring", logger.Int64("group_id", event.ChatID))
		h.cleanupCommandMessage(ctx, event)
		return
	}

	admins, err := h.getChatAdministrators(ctx, event.ChatID)
	if err != nil {
		h.log.Warn("report: admin lookup failed", logger.Error(err))
		return
	}

	notice, ok := reportGroupNotice(lang, settings, admins, event.UserID)
	if !ok {
		h.log.Info("report: no admins to notify", logger.Int64("group_id", event.ChatID), logger.Int64("user_id", event.UserID))
		return
	}

	reply := models.ActionRequest{
		GroupID:          event.ChatID,
		Action:           models.ActionSendMessage,
		Reason:           notice,
		ReplyToMessageID: event.ReplyToID,
	}
	h.publishBestEffort(ctx, reply.ActionSubject(), reply)

	if settings.ReportNotifyOwner {
		h.notifyOwnerOfReport(ctx, lang, event, admins)
	}

	h.cleanupCommandMessage(ctx, event)

	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID:  event.ChatID,
		TargetID: event.TargetID,
		ActorID:  event.UserID,
		Action:   "report",
		Reason:   fmt.Sprintf("reported message %d", event.ReplyToID),
	}); err != nil {
		h.replyAndCleanup(ctx, event, auditFailureText(lang))
		return
	}
}

// reportGroupNotice builds the in-group reply text for one report. ok is
// false only in the tag-admins mode with nobody left to tag — the same
// "there is nobody to notify, so say nothing" no-op this command has always
// had. With tagging switched off the notice never depends on the admin
// list, so it is always sent.
func reportGroupNotice(lang locale.Lang, settings groupsettings.Settings, admins []chatAdmin, reporterID int64) (string, bool) {
	if !settings.ReportTagAdminsEnabled() {
		return locale.T(lang, "cmd.report_notify_plain"), true
	}
	var mentions []string
	for _, a := range admins {
		if a.IsBot || a.UserID == reporterID {
			continue
		}
		name := strings.TrimSpace(a.Name)
		if name == "" {
			name = strconv.FormatInt(a.UserID, 10)
		}
		mentions = append(mentions, fmt.Sprintf(`<a href="tg://user?id=%d">%s</a>`, a.UserID, html.EscapeString(name)))
	}
	if len(mentions) == 0 {
		return "", false
	}
	return locale.T(lang, "cmd.report_notify", strings.Join(mentions, " ")), true
}

// reportOwnerID picks the group's creator out of a getChatAdministrators
// result — Telegram reports exactly one "creator" per chat. 0 when the
// owner isn't in the list (an anonymous/deleted owner, or a lookup that
// returned only bots).
func reportOwnerID(admins []chatAdmin) int64 {
	for _, a := range admins {
		if a.Status == "creator" && !a.IsBot {
			return a.UserID
		}
	}
	return 0
}

// messageLink builds a t.me deep link to one message in a supergroup —
// Telegram's own "/c/<id without the -100 prefix>/<message id>" scheme,
// which is the only link shape that works for a private supergroup. ok is
// false for a basic group or a chat id without that prefix, where no such
// link exists at all and inventing one would produce a dead link.
func messageLink(groupID, messageID int64) (string, bool) {
	const supergroupPrefix = "-100"
	id := strconv.FormatInt(groupID, 10)
	if !strings.HasPrefix(id, supergroupPrefix) || messageID <= 0 {
		return "", false
	}
	return fmt.Sprintf("https://t.me/c/%s/%d", strings.TrimPrefix(id, supergroupPrefix), messageID), true
}

// notifyOwnerOfReport sends the group owner a private message about a
// report — the one genuinely new behavior of the 2026-09-03 report
// settings, and therefore off unless an admin turned ReportNotifyOwner on.
// Best-effort throughout: an owner who has never started the bot simply
// can't be DMed, and that must never stop the in-group notice that already
// went out.
func (h *Handler) notifyOwnerOfReport(ctx context.Context, lang locale.Lang, event models.CommandEvent, admins []chatAdmin) {
	ownerID := reportOwnerID(admins)
	if ownerID == 0 {
		h.log.Info("report: no owner to DM", logger.Int64("group_id", event.ChatID))
		return
	}
	botID, ok := resolveBotIDFromToken(h.botToken)
	if !ok {
		h.log.Warn("report: could not resolve a bot id to DM the owner through", logger.Int64("group_id", event.ChatID))
		return
	}

	title, err := h.getChatTitle(ctx, event.ChatID)
	if err != nil || strings.TrimSpace(title) == "" {
		title = strconv.FormatInt(event.ChatID, 10)
	}

	link := locale.TPlain(lang, "cmd.report_owner_dm_no_link")
	if url, ok := messageLink(event.ChatID, event.ReplyToID); ok {
		link = fmt.Sprintf(`<a href="%s">%s</a>`, url, locale.TPlain(lang, "cmd.report_owner_dm_open"))
	}

	// locale.T, not TSafeHTML: link is trusted markup this function just
	// built, and TSafeHTML would escape the anchor into visible tag text.
	// The one untrusted argument (the group's own title) is escaped here
	// instead — the same hand-escape-then-T shape reportGroupNotice uses for
	// its admin mentions.
	dm := models.ActionRequest{
		GroupID: ownerID,
		BotID:   botID,
		Action:  models.ActionSendMessage,
		Reason: locale.T(lang, "cmd.report_owner_dm",
			telegramfmt.EscapeHTML(title), link, locale.Mention(event.UserID, event.Username)),
	}
	h.publishBestEffort(ctx, dm.ActionSubject(), dm)
}
