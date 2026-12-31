package cmdhandler

import (
	"context"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// handleSetWelcomeCommand / handleSetGoodbyeCommand set WelcomeTemplate/
// GoodbyeTemplate (plan 008 §8.5) — same reply-to-photo-or-plain-args
// shape as /setrules (see templateFromCommand). Setting content does not
// itself turn the feature on: WelcomeEnabled/GoodbyeEnabled stay
// independent switches (/panel's lock toggle for welcome, /setup's own
// default) so editing the message never silently re-enables a feature an
// admin turned off.
func (h *Handler) handleSetWelcomeCommand(ctx context.Context, event models.CommandEvent) error {
	return h.setTemplateCommand(ctx, event, "setwelcome", "cmd.setwelcome_done",
		func(s *groupsettings.Settings, tpl groupsettings.MessageTemplate) { s.WelcomeTemplate = tpl })
}

func (h *Handler) handleClearWelcomeCommand(ctx context.Context, event models.CommandEvent) error {
	return h.clearTemplateCommand(ctx, event, "clearwelcome", "cmd.clearwelcome_done",
		func(s *groupsettings.Settings) { s.WelcomeTemplate = groupsettings.MessageTemplate{} })
}

func (h *Handler) handleSetGoodbyeCommand(ctx context.Context, event models.CommandEvent) error {
	return h.setTemplateCommand(ctx, event, "setgoodbye", "cmd.setgoodbye_done",
		func(s *groupsettings.Settings, tpl groupsettings.MessageTemplate) { s.GoodbyeTemplate = tpl })
}

func (h *Handler) handleClearGoodbyeCommand(ctx context.Context, event models.CommandEvent) error {
	return h.clearTemplateCommand(ctx, event, "cleargoodbye", "cmd.cleargoodbye_done",
		func(s *groupsettings.Settings) { s.GoodbyeTemplate = groupsettings.MessageTemplate{} })
}

// setTemplateCommand/clearTemplateCommand factor out the
// build-template/UpdateSettings/confirm/audit shape shared by
// /setrules,/setwelcome,/setgoodbye and their clear counterparts (see
// rules.go's handleSetRulesCommand/handleClearRulesCommand, which predate
// these and could be migrated onto the same helpers in a follow-up without
// behavior change).
func (h *Handler) setTemplateCommand(ctx context.Context, event models.CommandEvent, auditAction, doneKey string, apply func(*groupsettings.Settings, groupsettings.MessageTemplate)) error {
	tpl := templateFromCommand(event)
	if tpl.IsEmpty() {
		return nil
	}
	tpl.SetBy = event.UserID
	if len(tpl.Text) > groupsettings.MaxTemplateTextLength {
		tpl.Text = tpl.Text[:groupsettings.MaxTemplateTextLength]
	}

	after, err := h.settings.UpdateSettings(ctx, event.ChatID, func(s *groupsettings.Settings) { apply(s, tpl) })
	if err != nil {
		return err
	}
	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, ActorID: event.UserID, Action: auditAction,
		Reason: auditAction + " template updated", Metadata: map[string]any{"version": after.Version},
	}); err != nil {
		h.replyAndCleanup(ctx, event, auditFailureText(locale.Lang(after.Settings.Language)))
		return nil
	}
	h.replyAndCleanup(ctx, event, locale.T(locale.Lang(after.Settings.Language), doneKey))
	return nil
}

func (h *Handler) clearTemplateCommand(ctx context.Context, event models.CommandEvent, auditAction, doneKey string, clear func(*groupsettings.Settings)) error {
	after, err := h.settings.UpdateSettings(ctx, event.ChatID, clear)
	if err != nil {
		return err
	}
	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, ActorID: event.UserID, Action: auditAction,
		Reason: auditAction + " template cleared", Metadata: map[string]any{"version": after.Version},
	}); err != nil {
		h.replyAndCleanup(ctx, event, auditFailureText(locale.Lang(after.Settings.Language)))
		return nil
	}
	h.replyAndCleanup(ctx, event, locale.T(locale.Lang(after.Settings.Language), doneKey))
	return nil
}
