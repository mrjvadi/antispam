package cmdhandler

import (
	"context"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// templateButtonKeyboard converts MessageTemplate buttons into a Bot API
// inline keyboard (one button per row — plan 008's welcome/rules buttons
// are simple link buttons, not a grid).
func templateButtonKeyboard(buttons []groupsettings.TemplateButton) string {
	if len(buttons) == 0 {
		return ""
	}
	rows := make([][]inlineButton, 0, len(buttons))
	for _, b := range buttons {
		rows = append(rows, []inlineButton{{Text: b.Text, URL: b.URL}})
	}
	return marshalKeyboard(rows)
}

// publishTemplate renders and publishes a MessageTemplate (Rules/Welcome/
// Goodbye) as a single ActionRequest via h.publishBestEffort (so a
// publish failure is logged, not silently dropped — 2026-08-10 audit
// fix). Photo media is sent via the existing ActionSendPhoto; any other
// MediaType value is accepted for forward-compatibility (validated at
// write time) but not yet wired to a Telegram send call — falls back to
// text-only, flagged as a follow-up rather than adding three more
// near-identical ActionTypes/telegramClient methods for a first pass.
func publishTemplate(ctx context.Context, h *Handler, groupID int64, tpl groupsettings.MessageTemplate, vars groupsettings.TemplateVars, priority string) {
	text := groupsettings.RenderTemplate(tpl, vars)
	markup := templateButtonKeyboard(tpl.Buttons)

	req := models.ActionRequest{
		GroupID:     groupID,
		Action:      models.ActionSendMessage,
		Reason:      text,
		Priority:    priority,
		ReplyMarkup: markup,
	}
	if tpl.MediaType == "photo" && tpl.FileID != "" {
		req.Action = models.ActionSendPhoto
		req.PhotoFileID = tpl.FileID
	}
	h.publishBestEffort(ctx, req.ActionSubject(), req)
}
