package eventsmanager

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/tracer"
)

// handleJoinRequestMsg is the consumer for models.SubjectChatJoinRequest
// (plan 008 §9.3) — Telegram's chat_join_request update for a group that
// requires admin approval to join. Unlike handleJoin, the user isn't a
// member yet: there's no group message to mute-and-prompt in, and
// "reject" (decline the request outright) is a real, distinct option
// alongside mute/kick.
func (m *Manager) handleJoinRequestMsg(ctx context.Context, msg jetstream.Msg) {
	ctx = tracer.FromNATSHeaders(ctx, msg.Headers())
	ctx, span := tracer.Start(ctx, "handleJoinRequestMsg")
	defer span.End()

	var event models.ChatJoinRequestEvent
	if err := json.Unmarshal(msg.Data(), &event); err != nil {
		_ = msg.Term()
		return
	}

	if banned, err := m.isBlacklisted(ctx, event.UserID); err == nil && banned {
		m.declineJoinRequest(ctx, event.ChatID, event.UserID, 0)
		_ = msg.Ack()
		return
	}

	lang := locale.DefaultLang
	var settings groupsettings.Settings
	governed := false
	if snap, err := m.settings.Get(ctx, event.ChatID); err == nil {
		settings = snap.Settings
		lang = locale.Lang(settings.Language)
		governed = snap.Version > 0
	}

	if governed {
		// Emergency/Under-Attack mode: "reject" only has real meaning here
		// — a plain group join (handleJoin/applyEmergencyJoinPolicy) can
		// only mute or kick an already-admitted member, but a join
		// request hasn't admitted anyone yet, so declining it outright is
		// possible (plan 008 §9.4).
		if m.redis != nil {
			if active, _, err := m.redis.EmergencyStatus(ctx, event.ChatID); err == nil && active && settings.EmergencyJoinPolicy == "reject" {
				m.declineJoinRequest(ctx, event.ChatID, event.UserID, event.Envelope.BotID)
				_ = msg.Ack()
				return
			}
		}

		if settings.CaptchaEnabled && !(settings.SkipVerifiedUsers && m.isGloballyVerified(ctx, event.UserID)) {
			m.startJoinRequestCaptcha(ctx, event, lang, settings)
			_ = msg.Ack()
			return
		}
	}

	// No gate configured for this join request — approve immediately.
	m.approveJoinRequest(ctx, event.ChatID, event.UserID, event.Envelope.BotID)
	_ = msg.Ack()
}

func (m *Manager) approveJoinRequest(ctx context.Context, groupID, userID, botID int64) {
	req := models.ActionRequest{GroupID: groupID, UserID: userID, Action: models.ActionApproveJoinRequest, BotID: botID}
	m.emit(ctx, req.ActionSubject(), req)
}

func (m *Manager) declineJoinRequest(ctx context.Context, groupID, userID, botID int64) {
	req := models.ActionRequest{GroupID: groupID, UserID: userID, Action: models.ActionDeclineJoinRequest, BotID: botID}
	m.emit(ctx, req.ActionSubject(), req)
}

// joinRequestGateMarkup encodes the target group alongside the user in the
// callback data ("jg:join_request:<group_id>:<user_id>") since the prompt
// is DM'd — cq.Message.Chat.ID in that private chat is the user's own id,
// not the group the request was for.
func joinRequestGateMarkup(groupID, userID int64, label string) string {
	rows := [][]joinGateButton{{{Text: label, CallbackData: fmt.Sprintf("jg:%s:%d:%d", models.JoinGateJoinRequest, groupID, userID)}}}
	b, _ := json.Marshal(joinGateKeyboard{InlineKeyboard: rows})
	return string(b)
}

// startJoinRequestCaptcha DMs a button-mode verification prompt to the
// requesting user's own private chat. Telegram allows a bot to message a
// user who just sent it a chat_join_request even if they've never started
// a conversation with it, specifically to support this flow — but only
// from the exact bot the request went to (event.Envelope.BotID, resolved
// by dispatcher straight from that bot's own token). If BotID couldn't be
// resolved, DM'ing reliably isn't possible; fail open and approve rather
// than leave the request stuck forever with a prompt that can never send.
// Only the "button" mode is offered here (not digits/math/multi_choice/
// image/poll) — a deliberately narrower scope than the in-group captcha,
// flagged as a follow-up, not silently matched to full parity.
func (m *Manager) startJoinRequestCaptcha(ctx context.Context, event models.ChatJoinRequestEvent, lang locale.Lang, settings groupsettings.Settings) {
	if event.Envelope.BotID == 0 {
		m.log.Warn("join-request captcha: bot id unresolved, approving without gate",
			logger.Int64("group_id", event.ChatID), logger.Int64("user_id", event.UserID))
		m.approveJoinRequest(ctx, event.ChatID, event.UserID, 0)
		return
	}

	kickSecs := m.captchaKickSecs
	if settings.CaptchaKickSecs != nil {
		kickSecs = *settings.CaptchaKickSecs
	}

	prompt := models.ActionRequest{
		GroupID:     event.UserID, // DM: chat_id for a private chat is the user's own id
		Action:      models.ActionSendMessage,
		Reason:      locale.T(lang, "em.captcha_prompt"),
		ReplyMarkup: joinRequestGateMarkup(event.ChatID, event.UserID, locale.TPlain(lang, "em.captcha_button")),
		BotID:       event.Envelope.BotID,
	}
	m.emit(ctx, prompt.ActionSubject(), prompt)

	if m.redis != nil {
		if err := m.redis.SetJoinRequestPending(ctx, event.ChatID, event.UserID, time.Duration(kickSecs+30)*time.Second); err != nil {
			m.log.Warn("join-request captcha: SetJoinRequestPending failed", logger.Error(err), logger.Int64("group_id", event.ChatID), logger.Int64("user_id", event.UserID))
		}
	}
	if m.scheduler != nil {
		task := models.JoinRequestTimeoutTask{GroupID: event.ChatID, UserID: event.UserID}
		if err := m.scheduler.Schedule(ctx, models.TaskTypeJoinRequestTimeout, task, time.Now().Add(time.Duration(kickSecs)*time.Second)); err != nil {
			m.log.Warn("join-request captcha: schedule timeout failed", logger.Error(err))
		}
	}
}

// verifyJoinRequestCaptcha handles the DM'd verify-button press — approves
// the pending join request once tapped by the same user it was for.
func (m *Manager) verifyJoinRequestCaptcha(ctx context.Context, event models.JoinGateCallbackEvent, lang locale.Lang) string {
	if event.UserID != event.TargetUserID {
		return locale.T(lang, "em.joingate_not_yours")
	}
	if m.redis != nil {
		if err := m.redis.ClearJoinRequestPending(ctx, event.ChatID, event.UserID); err != nil {
			m.log.Warn("join-request captcha: ClearJoinRequestPending failed", logger.Error(err), logger.Int64("group_id", event.ChatID), logger.Int64("user_id", event.UserID))
		}
	}
	if m.pg != nil {
		if err := m.pg.MarkVerified(ctx, event.UserID, "captcha", event.ChatID, nil); err != nil {
			m.log.Warn("join-request captcha: mark verified failed", logger.Error(err))
		} else if m.redis != nil {
			if err := m.redis.ClearVerifiedCache(ctx, event.UserID); err != nil {
				m.log.Warn("join-request captcha: clear verified cache failed", logger.Error(err), logger.Int64("user_id", event.UserID))
			}
		}
	}
	m.approveJoinRequest(ctx, event.ChatID, event.UserID, event.BotID)
	m.emitBehaviorSignal(ctx, event.UserID, event.ChatID, models.SignalCaptchaPassed)
	return locale.T(lang, "em.captcha_verified")
}
