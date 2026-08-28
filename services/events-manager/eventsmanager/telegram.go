package eventsmanager

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"

	"github.com/mrjvadi/antispamV2/shared/telegramapi"
)

// getChatTitle returns a group's display title via a live getChat call —
// best-effort, mirroring
// services/command-handler/cmdhandler/telegram.go's identical helper (a
// separate Go module, so this is its own small copy rather than an
// import). Built 2026-08-27 so the welcome message can greet new members
// with the group's real name instead of a generic "به جمع ما". Any
// configured bot can call this; a failure here must never block the join
// pipeline, so every caller treats an error as "render the line without a
// title" rather than surfacing it to the member.
func (m *Manager) getChatTitle(ctx context.Context, groupID int64) (string, error) {
	if m.botToken == "" {
		return "", fmt.Errorf("no bot token configured for getChat")
	}

	q := url.Values{}
	q.Set("chat_id", fmt.Sprintf("%d", groupID))
	raw, err := telegramapi.FetchJSON(ctx, m.httpClient, m.telegramAPIBase(), m.botToken, "getChat", q, 0)
	if err != nil {
		return "", err
	}

	var result struct {
		Title string `json:"title"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return "", err
	}
	return result.Title, nil
}
