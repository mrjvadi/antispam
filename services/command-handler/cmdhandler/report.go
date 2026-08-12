package cmdhandler

import (
	"context"
	"fmt"
	"html"
	"strconv"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// handleReportCommand notifies a group's admins about a reply-reported
// message (plan 008 §5.1: "report باید پیام Replyشده و مدیران مقصد را
// درست resolve کند"). Public — any group member may report, so this is
// dispatched before the generic admin-permission gate (see handler.go).
// Silently no-ops when not sent as a reply: there is nothing to report.
func (h *Handler) handleReportCommand(ctx context.Context, event models.CommandEvent) {
	if event.ReplyToID == 0 {
		// Info, not Debug — this project's default LOG_LEVEL is Info, so a
		// Debug-only line here left no visible trace unless LOG_LEVEL=debug
		// was explicitly set.
		h.log.Info("report: no reply — ignoring", logger.Int64("group_id", event.ChatID), logger.Int64("user_id", event.UserID))
		return
	}

	lang := locale.DefaultLang
	if snap, err := h.settings.Get(ctx, event.ChatID); err == nil {
		lang = locale.Lang(snap.Settings.Language)
	}

	admins, err := h.getChatAdministrators(ctx, event.ChatID)
	if err != nil {
		h.log.Warn("report: admin lookup failed", logger.Error(err))
		return
	}

	var mentions []string
	for _, a := range admins {
		if a.IsBot || a.UserID == event.UserID {
			continue
		}
		name := strings.TrimSpace(a.Name)
		if name == "" {
			name = strconv.FormatInt(a.UserID, 10)
		}
		mentions = append(mentions, fmt.Sprintf(`<a href="tg://user?id=%d">%s</a>`, a.UserID, html.EscapeString(name)))
	}
	if len(mentions) == 0 {
		h.log.Info("report: no admins to notify", logger.Int64("group_id", event.ChatID), logger.Int64("user_id", event.UserID))
		return
	}

	reply := models.ActionRequest{
		GroupID:          event.ChatID,
		Action:           models.ActionSendMessage,
		Reason:           locale.T(lang, "cmd.report_notify", strings.Join(mentions, " ")),
		ReplyToMessageID: event.ReplyToID,
	}
	h.publishBestEffort(ctx, reply.ActionSubject(), reply)

	h.cleanupCommandMessage(ctx, event)

	_ = h.pg.WriteAuditLog(ctx, pgstore.AuditEntry{
		GroupID:  event.ChatID,
		TargetID: event.TargetID,
		ActorID:  event.UserID,
		Action:   "report",
		Reason:   fmt.Sprintf("reported message %d", event.ReplyToID),
	})
}
