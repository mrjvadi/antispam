package cmdhandler

import (
	"context"
	"slices"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// allowlists.go (2026-08-25, "این ها رو میتونی وایت لیست کنی؟"): admin
// commands that add/remove one entry from Settings.AllowedUsernames /
// AllowedDomains — the write side of two fields that MentionRule/LinkRule
// (rules/checks_lang.go, rules/checks.go) and /panel's لیست‌ها already read
// and display, but that nothing ever wrote until now.

func normalizeMentionArg(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.HasPrefix(raw, "@") {
		raw = "@" + raw
	}
	return raw
}

func normalizeDomainArg(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

func (h *Handler) handleAllowMentionCommand(ctx context.Context, event models.CommandEvent) error {
	lang := h.langFor(ctx, event.ChatID)
	target := normalizeMentionArg(event.Args)
	if target == "" {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.allowmention_usage"))
		return nil
	}

	after, err := h.settings.UpdateSettings(ctx, event.ChatID, func(s *groupsettings.Settings) {
		if slices.Contains(s.AllowedUsernames, target) {
			return
		}
		if len(s.AllowedUsernames) >= groupsettings.MaxAllowedUsernames {
			return
		}
		s.AllowedUsernames = append(s.AllowedUsernames, target)
	})
	if err != nil {
		return err
	}

	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, ActorID: event.UserID, Action: "allow_mention",
		Reason: "whitelisted mention " + target, Metadata: map[string]any{"username": target, "version": after.Version},
	}); err != nil {
		h.replyAndCleanup(ctx, event, auditFailureText(lang))
		return nil
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.allowmention_done", target))
	return nil
}

func (h *Handler) handleUnallowMentionCommand(ctx context.Context, event models.CommandEvent) error {
	lang := h.langFor(ctx, event.ChatID)
	target := normalizeMentionArg(event.Args)
	if target == "" {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.allowmention_usage"))
		return nil
	}

	after, err := h.settings.UpdateSettings(ctx, event.ChatID, func(s *groupsettings.Settings) {
		out := make([]string, 0, len(s.AllowedUsernames))
		for _, v := range s.AllowedUsernames {
			if v != target {
				out = append(out, v)
			}
		}
		s.AllowedUsernames = out
	})
	if err != nil {
		return err
	}

	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, ActorID: event.UserID, Action: "unallow_mention",
		Reason: "removed mention whitelist " + target, Metadata: map[string]any{"username": target, "version": after.Version},
	}); err != nil {
		h.replyAndCleanup(ctx, event, auditFailureText(lang))
		return nil
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.unallowmention_done", target))
	return nil
}

func (h *Handler) handleAllowLinkCommand(ctx context.Context, event models.CommandEvent) error {
	lang := h.langFor(ctx, event.ChatID)
	target := normalizeDomainArg(event.Args)
	if target == "" {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.allowlink_usage"))
		return nil
	}

	after, err := h.settings.UpdateSettings(ctx, event.ChatID, func(s *groupsettings.Settings) {
		if slices.Contains(s.AllowedDomains, target) {
			return
		}
		if len(s.AllowedDomains) >= groupsettings.MaxAllowedDomains {
			return
		}
		s.AllowedDomains = append(s.AllowedDomains, target)
	})
	if err != nil {
		return err
	}

	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, ActorID: event.UserID, Action: "allow_link",
		Reason: "whitelisted domain " + target, Metadata: map[string]any{"domain": target, "version": after.Version},
	}); err != nil {
		h.replyAndCleanup(ctx, event, auditFailureText(lang))
		return nil
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.allowlink_done", target))
	return nil
}

func (h *Handler) handleUnallowLinkCommand(ctx context.Context, event models.CommandEvent) error {
	lang := h.langFor(ctx, event.ChatID)
	target := normalizeDomainArg(event.Args)
	if target == "" {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.allowlink_usage"))
		return nil
	}

	after, err := h.settings.UpdateSettings(ctx, event.ChatID, func(s *groupsettings.Settings) {
		out := make([]string, 0, len(s.AllowedDomains))
		for _, v := range s.AllowedDomains {
			if v != target {
				out = append(out, v)
			}
		}
		s.AllowedDomains = out
	})
	if err != nil {
		return err
	}

	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, ActorID: event.UserID, Action: "unallow_link",
		Reason: "removed domain whitelist " + target, Metadata: map[string]any{"domain": target, "version": after.Version},
	}); err != nil {
		h.replyAndCleanup(ctx, event, auditFailureText(lang))
		return nil
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.unallowlink_done", target))
	return nil
}
