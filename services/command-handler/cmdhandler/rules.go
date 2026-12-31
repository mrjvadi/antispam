package cmdhandler

import (
	"context"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// handleRulesCommand replies with the group's stored rules (plan 008
// §5.1/§8.4). Read-only and public — any group member may view rules, so
// this is dispatched before the generic admin-permission gate (see
// handler.go), the same "handled specially" precedent as Info/Id.
func (h *Handler) handleRulesCommand(ctx context.Context, event models.CommandEvent) {
	lang := locale.DefaultLang
	var tpl groupsettings.MessageTemplate
	if snap, err := h.settings.Get(ctx, event.ChatID); err == nil {
		lang = locale.Lang(snap.Settings.Language)
		tpl = snap.Settings.RulesTemplate
	} else {
		h.log.Warn("rules: settings lookup failed", logger.Error(err))
	}

	if tpl.IsEmpty() {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.rules_empty"))
		return
	}

	title, _ := h.getChatTitle(ctx, event.ChatID)
	vars := groupsettings.TemplateVars{UserID: event.UserID, Username: event.Username, GroupTitle: title}
	publishTemplate(ctx, h, event.ChatID, tpl, vars, "")
	h.cleanupCommandMessage(ctx, event)
}

// parseTemplateArgs splits /setrules-style args into (text, buttons) — any
// line after the first formatted `label|https://url` becomes a button;
// anything else is silently dropped from the button list (not an error —
// an admin experimenting with the syntax shouldn't get a wall of parse
// errors, just a template missing the malformed line).
func parseTemplateArgs(args string) (text string, buttons []groupsettings.TemplateButton) {
	lines := strings.Split(args, "\n")
	text = strings.TrimSpace(lines[0])
	for _, line := range lines[1:] {
		label, url, ok := strings.Cut(line, "|")
		label, url = strings.TrimSpace(label), strings.TrimSpace(url)
		if !ok || label == "" || !(strings.HasPrefix(url, "https://") || strings.HasPrefix(url, "http://")) {
			continue
		}
		if len(buttons) >= groupsettings.MaxTemplateButtons {
			break
		}
		buttons = append(buttons, groupsettings.TemplateButton{Text: label, URL: url})
	}
	return text, buttons
}

// handleSetRulesCommand sets RulesTemplate from either a reply to a photo
// (caption or command args become the text, the photo becomes the media)
// or plain text/button args.
func (h *Handler) handleSetRulesCommand(ctx context.Context, event models.CommandEvent) error {
	tpl := templateFromCommand(event)
	if tpl.IsEmpty() {
		return nil // nothing usable — silent no-op, matches resolveTarget's convention
	}
	tpl.SetBy = event.UserID

	if len(tpl.Text) > groupsettings.MaxTemplateTextLength {
		tpl.Text = tpl.Text[:groupsettings.MaxTemplateTextLength]
	}

	after, err := h.settings.UpdateSettings(ctx, event.ChatID, func(s *groupsettings.Settings) {
		s.RulesTemplate = tpl
	})
	if err != nil {
		return err
	}

	lang := locale.Lang(after.Settings.Language)
	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, ActorID: event.UserID, Action: "setrules",
		Reason: "rules template updated", Metadata: map[string]any{"version": after.Version},
	}); err != nil {
		h.replyAndCleanup(ctx, event, auditFailureText(lang))
		return nil
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.setrules_done"))
	return nil
}

func (h *Handler) handleClearRulesCommand(ctx context.Context, event models.CommandEvent) error {
	after, err := h.settings.UpdateSettings(ctx, event.ChatID, func(s *groupsettings.Settings) {
		s.RulesTemplate = groupsettings.MessageTemplate{}
	})
	if err != nil {
		return err
	}
	lang := locale.Lang(after.Settings.Language)
	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, ActorID: event.UserID, Action: "clearrules",
		Reason: "rules template cleared", Metadata: map[string]any{"version": after.Version},
	}); err != nil {
		h.replyAndCleanup(ctx, event, auditFailureText(lang))
		return nil
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.clearrules_done"))
	return nil
}

// templateFromCommand builds a MessageTemplate from a /setwelcome-shaped
// command: a reply to a photo supplies the media (caption falls back to
// event.Args when the reply has none — an admin can type the text either
// as the photo's caption or as the command's own argument), otherwise
// event.Args is parsed as text+buttons directly.
func templateFromCommand(event models.CommandEvent) groupsettings.MessageTemplate {
	if event.ReplyPhotoFileID != "" {
		text, buttons := parseTemplateArgs(event.Args)
		if text == "" {
			text = event.ReplyCaption
		}
		return groupsettings.MessageTemplate{Text: text, MediaType: "photo", FileID: event.ReplyPhotoFileID, Buttons: buttons}
	}
	text, buttons := parseTemplateArgs(event.Args)
	return groupsettings.MessageTemplate{Text: text, Buttons: buttons}
}
