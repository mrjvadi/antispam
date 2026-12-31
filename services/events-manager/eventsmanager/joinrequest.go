package eventsmanager

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/tracer"
)

// joinRequestDecision is decideJoinRequest's verdict. Approve is only
// reachable when every read behind it succeeded and was clear
// (fix-COURT.md category 6, P0-5): a blacklist read error Nak-retries, a
// blacklisted user whose decline is suppressed (immune / dry-run /
// unknown) is HELD — neither declined nor approved, the request stays
// pending in Telegram for an admin, with log + audit outcome — and an
// unreadable emergency state Nak-retries instead of waving the user in.
type joinRequestDecision int

const (
	joinApprove joinRequestDecision = iota
	joinDecline
	joinCaptcha
	joinNakRetry
	joinHold
)

type joinRequestInputs struct {
	governed     bool
	suppression  string // gateOutcome: "" allowed, else immune/dry_run/immunity_unknown
	banned       bool
	blacklistErr bool
	// emergencyReject is the group's configured policy; emergencyKnown
	// says the live emergency state was actually read.
	emergencyReject bool
	emergencyActive bool
	emergencyKnown  bool
	captcha         bool // enabled and not skipped for a verified user
}

// decideJoinRequest is the pure join-request decision; the outcome
// string is recorded verbatim in log/audit. Immune and dry-run users
// skip decline and gate and are approved — but only when they are not
// blacklisted and every read was clear.
func decideJoinRequest(in joinRequestInputs) (joinRequestDecision, string) {
	if in.blacklistErr {
		return joinNakRetry, "blacklist_unknown"
	}
	if in.banned {
		if in.suppression == "" {
			return joinDecline, "decline_blacklist"
		}
		return joinHold, "held_blacklist_" + in.suppression
	}
	if in.governed && in.suppression == "" {
		if in.emergencyReject {
			if !in.emergencyKnown {
				return joinNakRetry, "emergency_unknown"
			}
			if in.emergencyActive {
				return joinDecline, "decline_emergency"
			}
		}
		if in.captcha {
			return joinCaptcha, "captcha_gate"
		}
	}
	return joinApprove, "approve"
}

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

	snap, settingsErr := m.settings.Get(ctx, event.ChatID)
	if settingsErr != nil || snap == nil || snap.Degraded || snap.GroupID != event.ChatID {
		// Unknown immunity/settings (read error, or a degraded/default
		// snapshot whose empty lists and dry-run=false are the failure,
		// not the group's choice): neither decline (punitive) nor
		// approve (admission) may be decided from it — Nak for retry
		// instead of guessing (court category 6).
		m.log.Warn("join request: settings read not clear — retrying, no approve/decline",
			logger.Error(settingsErr), logger.Int64("group_id", event.ChatID), logger.Int64("user_id", event.UserID),
			logger.String("outcome", "settings_unknown"))
		m.auditJoinRequest(ctx, event, "settings_unknown")
		_ = msg.Nak()
		return
	}
	settings := snap.Settings
	lang := locale.Lang(settings.Language)
	governed := snap.Version > 0

	// Producer gate: VIP/exempt/admin/creator and dry-run suppress the
	// blacklist decline, the emergency reject, and the captcha gate.
	suppression := gateOutcome(snap, nil, event.UserID)

	banned, blacklistErr := m.joinBlacklistCheck(ctx, event.UserID)
	if blacklistErr != nil {
		m.log.Warn("join request: blacklist read failed — retrying, no approve",
			logger.Error(blacklistErr), logger.Int64("group_id", event.ChatID), logger.Int64("user_id", event.UserID),
			logger.String("outcome", "blacklist_unknown"))
	}

	in := joinRequestInputs{
		governed:        governed,
		suppression:     suppression,
		banned:          banned,
		blacklistErr:    blacklistErr != nil,
		emergencyReject: settings.EmergencyJoinPolicy == "reject",
	}
	// Emergency/Under-Attack mode: "reject" only has real meaning here —
	// a plain group join (handleJoin/applyEmergencyJoinPolicy) can only
	// mute or kick an already-admitted member, but a join request hasn't
	// admitted anyone yet, so declining it outright is possible
	// (plan 008 §9.4). The live state is read only when it can decide;
	// a failed read is unknown, never "not active".
	if governed && suppression == "" && in.emergencyReject && blacklistErr == nil && !banned {
		if m.redis != nil {
			if active, _, err := m.redis.EmergencyStatus(ctx, event.ChatID); err == nil {
				in.emergencyActive = active
				in.emergencyKnown = true
			} else {
				m.log.Warn("join request: emergency status read failed — retrying, no approve",
					logger.Error(err), logger.Int64("group_id", event.ChatID), logger.Int64("user_id", event.UserID),
					logger.String("outcome", "emergency_unknown"))
			}
		}
	}
	if governed && suppression == "" && settings.CaptchaEnabled &&
		!(settings.SkipVerifiedUsers && m.isGloballyVerified(ctx, event.UserID)) {
		in.captcha = true
	}

	decision, outcome := decideJoinRequest(in)
	switch decision {
	case joinDecline:
		m.log.Info("join request declined",
			logger.Int64("group_id", event.ChatID), logger.Int64("user_id", event.UserID),
			logger.String("outcome", outcome))
		m.declineJoinRequest(ctx, event.ChatID, event.UserID, event.Envelope.BotID)
		_ = msg.Ack()
	case joinCaptcha:
		m.startJoinRequestCaptcha(ctx, event, lang, settings)
		_ = msg.Ack()
	case joinHold:
		// Decline suppressed (immune/dry-run/unknown) for a blacklisted
		// user: fail-closed hold. No decline, no approve — the request
		// stays pending in Telegram for an admin decision, observable
		// in log + audit.
		m.log.Warn("join request held: blacklisted but decline suppressed — no approve, no decline",
			logger.Int64("group_id", event.ChatID), logger.Int64("user_id", event.UserID),
			logger.String("outcome", outcome))
		m.auditJoinRequest(ctx, event, outcome)
		_ = msg.Ack()
	case joinNakRetry:
		m.auditJoinRequest(ctx, event, outcome)
		_ = msg.Nak()
	default: // joinApprove: every read clear, no gate applies
		m.log.Info("join request approved",
			logger.Int64("group_id", event.ChatID), logger.Int64("user_id", event.UserID),
			logger.String("outcome", outcome), logger.String("suppression", suppression))
		m.approveJoinRequest(ctx, event.ChatID, event.UserID, event.Envelope.BotID)
		_ = msg.Ack()
	}
}

// joinBlacklistCheck is isBlacklisted with an unwired-store guard: no
// Postgres (and no cached answer) is unknown, never "not blacklisted" —
// and never a nil-store panic on the approve path.
func (m *Manager) joinBlacklistCheck(ctx context.Context, userID int64) (bool, error) {
	if m.pg == nil {
		if m.redis != nil {
			if cached, found, err := m.redis.GetBlacklistCache(ctx, userID); err == nil && found {
				return cached, nil
			}
		}
		return false, errors.New("blacklist store unavailable")
	}
	return m.isBlacklisted(ctx, userID)
}

// auditJoinRequest records a held/retried join-request disposition.
// The log line at the call site is always written; the audit row is
// written when Postgres is wired and its failure is logged, never
// swallowed.
func (m *Manager) auditJoinRequest(ctx context.Context, event models.ChatJoinRequestEvent, outcome string) {
	if m.pg == nil {
		return
	}
	if err := m.pg.WriteAuditLog(ctx, pgstore.AuditEntry{
		GroupID:           event.ChatID,
		TargetID:          event.UserID,
		Action:            string(models.ActionDeclineJoinRequest),
		Reason:            "join request " + outcome,
		RuleName:          "join_request",
		TelegramAPIResult: outcome,
		Metadata:          map[string]any{"producer": "events-manager/join-request", "outcome": outcome},
	}); err != nil {
		m.log.Warn("join request audit write failed", logger.Error(err),
			logger.Int64("group_id", event.ChatID), logger.Int64("user_id", event.UserID),
			logger.String("outcome", outcome))
	}
}

func (m *Manager) approveJoinRequest(ctx context.Context, groupID, userID, botID int64) {
	req := models.ActionRequest{GroupID: groupID, UserID: userID, Action: models.ActionApproveJoinRequest, BotID: botID, RuleName: "join_request", Producer: "events-manager/join-request"}
	m.emit(ctx, req.ActionSubject(), req)
}

func (m *Manager) declineJoinRequest(ctx context.Context, groupID, userID, botID int64) {
	req := models.ActionRequest{GroupID: groupID, UserID: userID, Action: models.ActionDeclineJoinRequest, BotID: botID, RuleName: "join_request", Producer: "events-manager/join-request"}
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
// resolved, DM'ing reliably isn't possible; the request is HELD
// (fail-closed, log + audit) for an admin decision instead of being
// approved past the gate (court category 6).
// Only the "button" mode is offered here (not digits/math/multi_choice/
// image/poll) — a deliberately narrower scope than the in-group captcha,
// flagged as a follow-up, not silently matched to full parity.
func (m *Manager) startJoinRequestCaptcha(ctx context.Context, event models.ChatJoinRequestEvent, lang locale.Lang, settings groupsettings.Settings) {
	if event.Envelope.BotID == 0 {
		m.log.Warn("join-request captcha: bot id unresolved — holding request, no approve past the gate",
			logger.Int64("group_id", event.ChatID), logger.Int64("user_id", event.UserID),
			logger.String("outcome", "held_captcha_bot_unknown"))
		m.auditJoinRequest(ctx, event, "held_captcha_bot_unknown")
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
	// Only a live pending gate may approve: a stale button after timeout
	// or decline must not approve a later request or mint verification.
	if m.redis == nil {
		return locale.T(lang, "em.joingate_error")
	}
	if pending, err := m.redis.IsJoinRequestPending(ctx, event.ChatID, event.UserID); err != nil || !pending {
		m.log.Info("join-request verify without pending gate — no approve",
			logger.Int64("group_id", event.ChatID), logger.Int64("user_id", event.UserID))
		return locale.T(lang, "em.joingate_error")
	}
	if err := m.redis.ClearJoinRequestPending(ctx, event.ChatID, event.UserID); err != nil {
		m.log.Warn("join-request captcha: ClearJoinRequestPending failed", logger.Error(err), logger.Int64("group_id", event.ChatID), logger.Int64("user_id", event.UserID))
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
