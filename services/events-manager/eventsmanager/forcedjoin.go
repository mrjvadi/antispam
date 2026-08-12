package eventsmanager

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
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
	mute := models.ActionRequest{GroupID: groupID, UserID: userID, Action: models.ActionMute, Reason: locale.T(lang, "em.forced_join_muted")}
	m.emit(ctx, mute.ActionSubject(), mute)

	prompt := models.ActionRequest{
		GroupID:     groupID,
		UserID:      userID,
		Action:      models.ActionSendMessage,
		Reason:      locale.T(lang, "em.forced_join_prompt", channel),
		ReplyMarkup: joinGateMarkup(models.JoinGateForcedJoin, userID, locale.TPlain(lang, "em.forced_join_button")),
	}
	m.emit(ctx, prompt.ActionSubject(), prompt)

	if m.redis != nil {
		if err := m.redis.AddPendingGate(ctx, groupID, userID, models.JoinGateForcedJoin); err != nil {
			// Same combined-gate-coordination risk as captcha's identical
			// call (2026-08-10 audit fix) — a failure here means this
			// gate never registers as pending, risking a premature unmute
			// via another gate's RemovePendingGate seeing "none remaining".
			m.log.Warn("forcedjoin: AddPendingGate failed", logger.Error(err), logger.Int64("group_id", groupID), logger.Int64("user_id", userID))
		}
	}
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

	if m.redis != nil {
		anyRemaining, rerr := m.redis.RemovePendingGate(ctx, event.ChatID, event.UserID, models.JoinGateForcedJoin)
		if rerr != nil {
			// Fails safe (matches captcha's identical fix): skips the
			// unmute below rather than risking one while another gate may
			// still be pending — just previously invisible why.
			m.log.Warn("forcedjoin: RemovePendingGate failed", logger.Error(rerr), logger.Int64("group_id", event.ChatID), logger.Int64("user_id", event.UserID))
		} else if !anyRemaining {
			unmute := models.ActionRequest{GroupID: event.ChatID, UserID: event.UserID, Action: models.ActionUnlock, Reason: "forced-join satisfied"}
			m.emit(ctx, unmute.ActionSubject(), unmute)
		}
	}

	del := models.ActionRequest{GroupID: event.ChatID, MessageID: event.MessageID, Action: models.ActionDelete, Reason: "forced-join satisfied"}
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
