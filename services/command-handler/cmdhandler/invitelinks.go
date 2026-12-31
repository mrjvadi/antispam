package cmdhandler

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// parseNewLinkArgs reads /newlink's free-form argument list — any token
// matching a recognized flag is consumed, everything else joins back into
// the link's display name. Recognized flags: "jr" (creates_join_request),
// "limit=N" (member cap), "expire=<duration>" (same duration vocabulary
// mapCommandToAction's mute duration parsing already uses — 1h/7d/...).
func parseNewLinkArgs(args string) (name string, expireDate int64, memberLimit int, joinRequest bool) {
	var nameParts []string
	for _, tok := range strings.Fields(args) {
		lower := strings.ToLower(tok)
		switch {
		case lower == "jr" || lower == "joinrequest":
			joinRequest = true
		case strings.HasPrefix(lower, "limit="):
			if n, err := commands.Atoi(lower[len("limit="):]); err == nil && n > 0 {
				memberLimit = n
			}
		case strings.HasPrefix(lower, "expire="):
			if d := parseDuration(lower[len("expire="):]); d > 0 {
				expireDate = time.Now().Add(time.Duration(d) * time.Second).Unix()
			}
		default:
			nameParts = append(nameParts, tok)
		}
	}
	return strings.Join(nameParts, " "), expireDate, memberLimit, joinRequest
}

// handleNewLinkCommand creates a real Telegram invite link (plan 008
// §8.8's /newlink) and records its metadata. Runs the Telegram call
// directly (see createInviteLink's comment on why this mutation
// deliberately bypasses action-worker).
func (h *Handler) handleNewLinkCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	name, expireDate, memberLimit, joinRequest := parseNewLinkArgs(event.Args)

	link, err := h.createInviteLink(ctx, event.ChatID, name, expireDate, memberLimit, joinRequest)
	if err != nil {
		h.log.Warn("newlink: create failed", logger.Error(err))
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.newlink_failed"))
		return
	}

	var expiresAt *time.Time
	if expireDate > 0 {
		t := time.Unix(expireDate, 0)
		expiresAt = &t
	}
	var memberLimitPtr *int
	if memberLimit > 0 {
		memberLimitPtr = &memberLimit
	}
	if h.pg != nil {
		if err := h.pg.RecordCreatedInviteLink(ctx, link, event.ChatID, event.UserID, name, expiresAt, memberLimitPtr, joinRequest); err != nil {
			h.log.Warn("newlink: record failed", logger.Error(err))
		}
	}
	// The link is handed to the admin only after its audit row lands;
	// an unaudited invite link must not be reported as success.
	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, ActorID: event.UserID, Action: "newlink",
		Reason: fmt.Sprintf("created invite link %q", name),
	}); err != nil {
		h.replyAndCleanup(ctx, event, auditFailureText(lang))
		return
	}

	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.newlink_done", link))
}

// handleInviteLinksCommand lists a group's known invite links (created via
// /newlink or only ever observed through a join), bounded and newest first.
func (h *Handler) handleInviteLinksCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)

	var entries []pgstore.InviteLinkEntry
	var err error
	if h.pg != nil {
		entries, err = h.pg.ListInviteLinks(ctx, event.ChatID, listCommandLimit)
	}
	if err != nil {
		h.log.Warn("invitelinks: lookup failed", logger.Error(err))
	}

	body := locale.T(lang, "cmd.invitelinks_empty")
	if len(entries) > 0 {
		lines := make([]string, 0, len(entries))
		for _, e := range entries {
			status := locale.T(lang, "cmd.invitelinks_status_active")
			if e.Revoked {
				status = locale.T(lang, "cmd.invitelinks_status_revoked")
			} else if e.Flagged {
				status = locale.T(lang, "cmd.invitelinks_status_flagged")
			}
			name := e.Name
			if name == "" {
				name = locale.T(lang, "cmd.invitelinks_unnamed")
			}
			lines = append(lines, locale.TSafeHTML(lang, "cmd.invitelinks_line", e.ID, name, e.JoinCount, status))
		}
		body = strings.Join(lines, "\n")
	}

	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.invitelinks_header", body))
}

// handleRevokeLinkCommand revokes a link on Telegram's side and marks it
// revoked in our own bookkeeping — the id comes from /invitelinks'
// display, not the raw Telegram URL (plan 008 §8.8: "revoke از طریق
// action-worker" — here the Telegram call runs directly for the same
// synchronous-result reason /newlink does; command-handler still owns the
// only write to our own revoked/audit state, matching the spirit of
// "revoke isn't a fire-and-forget action a rule engine would ever queue").
func (h *Handler) handleRevokeLinkCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	id, err := commands.ParseInt(strings.TrimSpace(event.Args), 10, 64)
	if err != nil || h.pg == nil {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.revokelink_notfound", event.Args))
		return
	}

	entry, found, err := h.pg.GetInviteLinkByID(ctx, event.ChatID, id)
	if err != nil || !found {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.revokelink_notfound", id))
		return
	}

	if err := h.revokeInviteLinkAPI(ctx, event.ChatID, entry.Link); err != nil {
		h.log.Warn("revokelink: telegram call failed", logger.Error(err))
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.revokelink_failed"))
		return
	}
	if err := h.pg.MarkInviteLinkRevoked(ctx, event.ChatID, id); err != nil {
		h.log.Warn("revokelink: bookkeeping update failed", logger.Error(err))
	}

	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, ActorID: event.UserID, Action: "revokelink",
		Reason: fmt.Sprintf("revoked invite link #%d", id),
	}); err != nil {
		h.replyAndCleanup(ctx, event, auditFailureText(lang))
		return
	}
	if snap, err := h.settings.Get(ctx, event.ChatID); err == nil {
		h.forwardToLogChannel(ctx, snap.Settings.LogChannelID, lang, "revokelink", event.ChatID, event.UserID, fmt.Sprintf("revoked invite link #%d", id))
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.revokelink_done", id))
}

// handleLinkStatsCommand replies with one invite link's join count and
// status.
func (h *Handler) handleLinkStatsCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	id, err := commands.ParseInt(strings.TrimSpace(event.Args), 10, 64)
	if err != nil || h.pg == nil {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.linkstats_notfound", event.Args))
		return
	}

	entry, found, err := h.pg.GetInviteLinkByID(ctx, event.ChatID, id)
	if err != nil || !found {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.linkstats_notfound", id))
		return
	}

	status := locale.T(lang, "cmd.invitelinks_status_active")
	if entry.Revoked {
		status = locale.T(lang, "cmd.invitelinks_status_revoked")
	} else if entry.Flagged {
		status = locale.T(lang, "cmd.invitelinks_status_flagged")
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.linkstats_card", id, entry.JoinCount, status, formatGroupDate(lang, entry.CreatedAt)))
}
