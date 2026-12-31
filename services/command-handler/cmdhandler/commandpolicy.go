package cmdhandler

import (
	"context"
	"fmt"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// resolveDisableTarget maps /disable's argument (any trigger word or an
// already-canonical ID) to a canonical command ID, rejecting anything in
// groupsettings.ProtectedCommands (plan 008 §8.7's un-disableable
// allowlist) or that doesn't resolve to a real command at all.
func resolveDisableTarget(raw string) (id string, ok bool) {
	raw = strings.TrimSpace(raw)
	resolved, found := commands.Resolve(raw)
	if !found {
		return "", false
	}
	if groupsettings.ProtectedCommands[string(resolved)] {
		return "", false
	}
	return string(resolved), true
}

func (h *Handler) handleDisableCommand(ctx context.Context, event models.CommandEvent) error {
	lang := h.langFor(ctx, event.ChatID)
	// Args=="" is a "which command?" usage question, not an invalid
	// command name — found live 2026-08-30: Sprintf-ing an empty string
	// into cmd.disable_invalid rendered as "دستور «» نامعتبر است", an
	// empty pair of guillemets instead of a helpful prompt.
	if strings.TrimSpace(event.Args) == "" {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.disable_usage"))
		return nil
	}
	target, ok := resolveDisableTarget(event.Args)
	if !ok {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.disable_invalid", event.Args))
		return nil
	}

	after, err := h.settings.UpdateSettings(ctx, event.ChatID, func(s *groupsettings.Settings) {
		if s.IsCommandDisabled(target) {
			return
		}
		if len(s.DisabledCommands) >= groupsettings.MaxDisabledCommands {
			return
		}
		s.DisabledCommands = append(s.DisabledCommands, target)
	})
	if err != nil {
		return err
	}

	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, ActorID: event.UserID, Action: "disable_command",
		Reason: "disabled /" + target, Metadata: map[string]any{"command": target, "version": after.Version},
	}); err != nil {
		h.replyAndCleanup(ctx, event, auditFailureText(lang))
		return nil
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.disable_done", target))
	return nil
}

func (h *Handler) handleEnableCommand(ctx context.Context, event models.CommandEvent) error {
	lang := h.langFor(ctx, event.ChatID)
	if strings.TrimSpace(event.Args) == "" {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.enable_usage"))
		return nil
	}
	resolved, found := commands.Resolve(strings.TrimSpace(event.Args))
	if !found {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.disable_invalid", event.Args))
		return nil
	}
	target := string(resolved)

	after, err := h.settings.UpdateSettings(ctx, event.ChatID, func(s *groupsettings.Settings) {
		out := make([]string, 0, len(s.DisabledCommands))
		for _, d := range s.DisabledCommands {
			if d != target {
				out = append(out, d)
			}
		}
		s.DisabledCommands = out
	})
	if err != nil {
		return err
	}

	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, ActorID: event.UserID, Action: "enable_command",
		Reason: "enabled /" + target, Metadata: map[string]any{"command": target, "version": after.Version},
	}); err != nil {
		h.replyAndCleanup(ctx, event, auditFailureText(lang))
		return nil
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.enable_done", target))
	return nil
}

func (h *Handler) handleListDisabledCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	snap, err := h.settings.Get(ctx, event.ChatID)
	if err != nil {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.disabled_empty"))
		return
	}
	if len(snap.Settings.DisabledCommands) == 0 {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.disabled_empty"))
		return
	}
	lines := make([]string, 0, len(snap.Settings.DisabledCommands))
	for i, c := range snap.Settings.DisabledCommands {
		lines = append(lines, fmt.Sprintf("%d. /%s", i+1, c))
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.disabled_header", strings.Join(lines, "\n")))
}

// isCommandDisabledForGroup is handle()'s early enforcement check — cmd
// must already be canonical (dispatcher resolves it before publishing).
// Deliberately takes only a *groupsettings.Store lookup, not the full
// Handler, so it stays trivially unit-testable against a fake/nil store
// the same way the rest of this file's pure helpers are.
func (h *Handler) isCommandDisabledForGroup(ctx context.Context, groupID int64, cmd string) (disabled, deleteInvocation bool) {
	if groupsettings.ProtectedCommands[cmd] {
		return false, false
	}
	snap, err := h.settings.Get(ctx, groupID)
	if err != nil {
		return false, false
	}
	if !snap.Settings.IsCommandDisabled(cmd) {
		return false, false
	}
	return true, snap.Settings.DeleteDisabledInvocations
}
