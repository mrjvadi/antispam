package eventsmanager

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/telegramapi"
)

// startForcedJoin mutes a newly joined member and sends a prompt asking
// them to join the configured channel first, with an "I joined" button
// that re-checks membership live on click (Rose §4.3's forced-join —
// DigiAnti's عضویت اجباری). Unlike captcha there's no auto-kick timer:
// staying muted indefinitely until they join is the intended behavior, not
// a time-boxed challenge.
func (m *Manager) startForcedJoin(ctx context.Context, groupID, userID int64, lang locale.Lang, channel string) {
	m.registerGateMute(ctx, groupID, userID, models.JoinGateForcedJoin)
	mute := models.ActionRequest{GroupID: groupID, UserID: userID, Action: models.ActionMute, Reason: locale.T(lang, "em.forced_join_muted"), RuleName: models.JoinGateForcedJoin, Producer: "events-manager/join-gate"}
	m.emit(ctx, mute.ActionSubject(), mute)

	prompt := models.ActionRequest{
		GroupID:     groupID,
		UserID:      userID,
		Action:      models.ActionSendMessage,
		Reason:      locale.T(lang, "em.forced_join_prompt", channel),
		ReplyMarkup: joinGateMarkup(models.JoinGateForcedJoin, userID, locale.TPlain(lang, "em.forced_join_button")),
	}
	m.emit(ctx, prompt.ActionSubject(), prompt)

}

// verifyForcedJoin re-checks the target channel membership live and
// unmutes on success — same "only the target user's own click counts"
// guard as verifyCaptcha.
func (m *Manager) verifyForcedJoin(ctx context.Context, event models.JoinGateCallbackEvent, lang locale.Lang) string {
	if event.UserID != event.TargetUserID {
		return locale.T(lang, "em.joingate_not_yours")
	}

	snap, err := m.settings.Get(ctx, event.ChatID)
	if err != nil || snap.Settings.ForcedJoinChannel == "" {
		// Setting was cleared/unreadable mid-flow — nothing sensible to
		// verify against.
		return locale.T(lang, "em.joingate_error")
	}

	member, err := m.isChannelMember(ctx, snap.Settings.ForcedJoinChannel, event.UserID)
	if err != nil || !member {
		return locale.T(lang, "em.forced_join_not_yet")
	}

	if !m.satisfyGate(ctx, event.ChatID, event.UserID, models.JoinGateForcedJoin, "forced-join satisfied") {
		return locale.T(lang, "em.joingate_error")
	}

	del := models.ActionRequest{GroupID: event.ChatID, UserID: event.UserID, MessageID: event.MessageID, Action: models.ActionDelete, Reason: "forced-join satisfied", RuleName: models.JoinGateForcedJoin, Producer: "events-manager/join-gate-cleanup", AuthorID: event.BotID}
	m.emit(ctx, del.ActionSubject(), del)

	return locale.T(lang, "em.forced_join_verified")
}

// isChannelMember checks whether a user is currently a member of channel
// (e.g. "@channelusername" or a numeric chat id) via a live getChatMember
// call — same pattern as command-handler/telegram.go's lookups, not
// cached, since forced-join's whole point is checking membership at the
// moment of the click, not a possibly-stale snapshot.
func (m *Manager) isChannelMember(ctx context.Context, channel string, userID int64) (bool, error) {
	if m.botToken == "" {
		return false, fmt.Errorf("no bot token configured for getChatMember")
	}

	q := url.Values{}
	q.Set("chat_id", channel)
	q.Set("user_id", fmt.Sprintf("%d", userID))
	raw, err := telegramapi.FetchJSON(ctx, m.httpClient, m.telegramAPIBase(), m.botToken, "getChatMember", q, 0)
	if err != nil {
		return false, err
	}

	var result struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return false, err
	}
	switch result.Status {
	case "left", "kicked":
		return false, nil
	default:
		return true, nil
	}
}

func (m *Manager) telegramAPIBase() string {
	return telegramapi.DefaultAPIBase()
}
