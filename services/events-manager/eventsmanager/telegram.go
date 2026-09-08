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

// botCanPromoteHere answers "does this fleet's own Bot-API bot currently
// have promote rights in this group" via a live getChatAdministrators
// call — the same question services/command-handler/cmdhandler/
// installhelper.go's own apiBotCanPromoteHere already asks, mirrored here
// as its own small copy (services depend on shared, never on each other —
// same reasoning as getChatTitle's own doc comment above). Unlike
// apiBotCanPromoteHere, there is no BotLabel on a ChatActionEvent to
// resolve "this exact bot" from, so this checks whether ANY administrator
// Telegram reports for this chat is both a bot (User.IsBot) and holds
// can_promote_members — matching action-worker's own ActionPromote
// dispatch, which likewise carries no BotID pin and lets any candidate bot
// present in the group execute it (see installhelper.go's comment on that
// exact point). Built for handleUserbotJoin (userbotjoin.go): a userbot
// account joining should be auto-promoted only when some admin bot here
// can actually do it.
func (m *Manager) botCanPromoteHere(ctx context.Context, groupID int64) (bool, error) {
	if m.botToken == "" {
		return false, fmt.Errorf("no bot token configured for getChatAdministrators")
	}

	q := url.Values{}
	q.Set("chat_id", fmt.Sprintf("%d", groupID))
	raw, err := telegramapi.FetchJSON(ctx, m.httpClient, m.telegramAPIBase(), m.botToken, "getChatAdministrators", q, 0)
	if err != nil {
		return false, err
	}

	var result []struct {
		Status string `json:"status"`
		User   struct {
			IsBot bool `json:"is_bot"`
		} `json:"user"`
		CanPromoteMembers bool `json:"can_promote_members"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return false, err
	}
	for _, a := range result {
		if a.Status == "administrator" && a.User.IsBot && a.CanPromoteMembers {
			return true, nil
		}
	}
	return false, nil
}
