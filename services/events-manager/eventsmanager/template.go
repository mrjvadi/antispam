package eventsmanager

import (
	"context"
	"encoding/json"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// templateButtonKeyboard mirrors command-handler's own helper of the same
// shape (services/command-handler/cmdhandler/templatesend.go) — kept as a
// small local copy rather than a shared package dependency, since it's
// just a JSON literal shape (`{"inline_keyboard":[[{"text","url"}]]}`) and
// pulling in command-handler's larger panel-button vocabulary here would
// couple two otherwise-independent services over one struct.
func templateButtonKeyboard(buttons []groupsettings.TemplateButton) string {
	if len(buttons) == 0 {
		return ""
	}
	type btn struct {
		Text string `json:"text"`
		URL  string `json:"url"`
	}
	rows := make([][]btn, 0, len(buttons))
	for _, b := range buttons {
		rows = append(rows, []btn{{Text: b.Text, URL: b.URL}})
	}
	b, _ := json.Marshal(struct {
		InlineKeyboard [][]btn `json:"inline_keyboard"`
	}{rows})
	return string(b)
}

// publishTemplate renders tpl (Welcome or Goodbye) and emits it as one
// ActionRequest — same media/button handling as command-handler's
// publishTemplate (see that file's comment for why MediaType values other
// than "photo" are accepted but not yet wired to a send call).
func (m *Manager) publishTemplate(ctx context.Context, groupID int64, tpl groupsettings.MessageTemplate, vars groupsettings.TemplateVars, priority string) {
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
	m.emit(ctx, req.ActionSubject(), req)
}
