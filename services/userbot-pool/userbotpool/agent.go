package userbotpool

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/userbotagent"
)

// runAgentLoop is the extensible remote-control surface the user asked for
// explicitly (2026-08-30): "not just for testing — build it like the agent
// structure, so we can send and receive lots of things through it later."
// Every Op below is one case in dispatchAgentOp; adding a new capability
// (a purge action, some other query) later means one more case, never a
// protocol change — see shared/userbotagent's own doc comment.
func (s *Service) runAgentLoop(ctx context.Context, client *Client, slot string) {
	// One persistent watcher across this whole loop, not a fresh one per
	// request — see shared/userbotagent.ListenForCalls' own doc comment
	// for the real, reproduced bug this fixes: re-Watching inside the
	// loop (the old WaitForCall-only design) left a real gap between one
	// request finishing and the next Watch actually being live, during
	// which an incoming Put was silently lost forever. Found live
	// 2026-08-31 via purge delegation's own occasional unexplained
	// timeouts — reproduced directly, fixed here and in orchestratorsvc
	// (the only other caller of this same loop shape).
	watcher, err := userbotagent.ListenForCalls(ctx, s.js, slot)
	if err != nil {
		s.log.Error("userbot-pool agent: could not start listening — agent loop cannot run", logger.Error(err))
		return
	}
	defer watcher.Stop()

	for {
		if ctx.Err() != nil {
			return
		}
		req, err := userbotagent.ReceiveCall(ctx, s.js, slot, watcher)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			s.log.Warn("userbot-pool agent: receive call failed — re-establishing the watch", logger.Error(err))
			time.Sleep(2 * time.Second)
			watcher.Stop()
			watcher, err = userbotagent.ListenForCalls(ctx, s.js, slot)
			if err != nil {
				s.log.Error("userbot-pool agent: could not re-establish the watch — agent loop cannot run", logger.Error(err))
				return
			}
			continue
		}
		resp := s.dispatchAgentOp(ctx, client, req)
		if err := userbotagent.Reply(ctx, s.js, slot, req, resp); err != nil {
			s.log.Warn("userbot-pool agent: reply failed", logger.Error(err))
		}
	}
}

// dispatchAgentOp is the sole gate between shared/userbotagent's NATS
// relay and this account's real MTProto session — every request passes
// through agentpolicy.go's three checks, in order, before its own case
// below ever runs: (1) does this op have a policy entry at all — an
// unrecognized op is rejected outright; (2) does the payload pass that
// op's validator — malformed/out-of-policy input never reaches the
// client; (3) has that op's rate limiter got budget left right now. Every
// outcome (allowed, unknown op, invalid payload, rate limited) is logged
// here, in one place, as this account's whole audit trail.
func (s *Service) dispatchAgentOp(ctx context.Context, client *Client, req userbotagent.Request) userbotagent.Response {
	policy, known := agentOpPolicy(req.Op)
	if !known {
		s.log.Warn("userbot-pool agent: rejected — unknown op", logger.String("op", req.Op))
		return errResponse(fmt.Sprintf("op %q is not allowed by policy", req.Op))
	}
	if err := policy.validate(req.Payload); err != nil {
		s.log.Warn("userbot-pool agent: rejected — payload failed policy validation",
			logger.String("op", req.Op), logger.Error(err))
		return errResponse(fmt.Sprintf("payload rejected by policy: %s", err.Error()))
	}
	if !policy.limiter.Allow() {
		s.log.Warn("userbot-pool agent: rejected — rate limit exceeded", logger.String("op", req.Op))
		return errResponse(fmt.Sprintf("op %q is rate-limited — try again shortly", req.Op))
	}
	s.log.Info("userbot-pool agent: handling op", logger.String("op", req.Op))

	switch req.Op {
	case "ping":
		return okResponse(map[string]any{"self_id": client.SelfID(), "status": "alive"})

	case "join_invite":
		var p struct {
			Invite string `json:"invite"`
		}
		if err := json.Unmarshal(req.Payload, &p); err != nil || p.Invite == "" {
			return errResponse(`invalid payload: need {"invite": "..."}`)
		}
		// The join-fallback-record sequence now lives once in service.go's
		// joinAndRegister (shared with the startup path) — this used to be
		// its own independent copy, and having two copies is exactly how
		// only one of them ended up converting the bare channel ID to this
		// project's chat_id convention before persisting it (found live
		// 2026-08-31, see joinAndRegister's own doc comment).
		groupID, title, _, isAdmin, err := s.joinAndRegister(ctx, client, p.Invite)
		if err != nil {
			return errResponse(err.Error())
		}
		return okResponse(map[string]any{"group_id": groupID, "title": title, "is_admin": isAdmin})

	case "join_username":
		var p struct {
			Username string `json:"username"`
		}
		if err := json.Unmarshal(req.Payload, &p); err != nil || p.Username == "" {
			return errResponse(`invalid payload: need {"username": "..."}`)
		}
		groupID, title, _, isAdmin, err := s.joinAndRegisterByUsername(ctx, client, p.Username)
		if err != nil {
			return errResponse(err.Error())
		}
		return okResponse(map[string]any{"group_id": groupID, "title": title, "is_admin": isAdmin})

	case "send_message":
		var p struct {
			ChatID           int64  `json:"chat_id"`
			Text             string `json:"text"`
			ReplyToMessageID int    `json:"reply_to_message_id,omitempty"`
		}
		if err := json.Unmarshal(req.Payload, &p); err != nil || p.ChatID == 0 || p.Text == "" {
			return errResponse(`invalid payload: need {"chat_id": ..., "text": "..."}`)
		}
		channel, err := client.ResolveChannel(ctx, channelIDFromChatID(p.ChatID))
		if err != nil {
			return errResponse(err.Error())
		}
		// reply_to_message_id added 2026-09-04 for cmd/simulate's
		// fleet-immunity battery — every ban/kick/mute/warn trigger word in
		// this codebase resolves its target off a reply-to (handler.go), so
		// a userbot issuing one against another account needs this to name
		// its target at all.
		if err := client.SendMessageReply(ctx, channel, p.Text, p.ReplyToMessageID); err != nil {
			return errResponse(err.Error())
		}
		return okResponse(map[string]any{"sent": true})

	case "read_recent":
		var p struct {
			ChatID int64 `json:"chat_id"`
			Limit  int   `json:"limit"`
		}
		if err := json.Unmarshal(req.Payload, &p); err != nil || p.ChatID == 0 {
			return errResponse(`invalid payload: need {"chat_id": ...}`)
		}
		if p.Limit <= 0 || p.Limit > 100 {
			p.Limit = 20
		}
		channel, err := client.ResolveChannel(ctx, channelIDFromChatID(p.ChatID))
		if err != nil {
			return errResponse(err.Error())
		}
		msgs, err := client.ReadRecent(ctx, channel, p.Limit)
		if err != nil {
			return errResponse(err.Error())
		}
		return okResponse(map[string]any{"messages": msgs})

	case "delete_messages":
		var p struct {
			ChatID     int64 `json:"chat_id"`
			MessageIDs []int `json:"message_ids"`
		}
		if err := json.Unmarshal(req.Payload, &p); err != nil || p.ChatID == 0 || len(p.MessageIDs) == 0 {
			return errResponse(`invalid payload: need {"chat_id": ..., "message_ids": [...]}`)
		}
		channel, err := client.ResolveChannel(ctx, channelIDFromChatID(p.ChatID))
		if err != nil {
			return errResponse(err.Error())
		}
		deleted, err := client.DeleteMessages(ctx, channel, p.MessageIDs)
		if err != nil {
			return errResponse(err.Error())
		}
		return okResponse(map[string]any{"deleted": deleted})

	case "purge_user":
		var p struct {
			ChatID int64 `json:"chat_id"`
			UserID int64 `json:"user_id"`
			Limit  int   `json:"limit"`
		}
		if err := json.Unmarshal(req.Payload, &p); err != nil || p.ChatID == 0 || p.UserID == 0 || p.Limit <= 0 {
			return errResponse(`invalid payload: need {"chat_id": ..., "user_id": ..., "limit": ...}`)
		}
		channel, err := client.ResolveChannel(ctx, channelIDFromChatID(p.ChatID))
		if err != nil {
			return errResponse(err.Error())
		}
		ids, err := client.SearchUserMessageIDs(ctx, channel, p.UserID, p.Limit)
		if err != nil {
			return errResponse(err.Error())
		}
		if len(ids) == 0 {
			return okResponse(map[string]any{"deleted": 0})
		}
		deleted, err := client.DeleteMessages(ctx, channel, ids)
		if err != nil {
			return errResponse(err.Error())
		}
		return okResponse(map[string]any{"deleted": deleted})

	case "ping_reply":
		// 2026-08-31, explicit user correction: "ping رو باید براساس همون
		// سرویس خودش بده نه سرویس api روبات" (the userbot's ping should
		// be its own measurement, not the Bot API's) — action-worker
		// used to hand this account the Bot-API bot's own already-measured
		// text to relay verbatim, which reported a number this account
		// never actually produced. This op measures its own real MTProto
		// send round trip instead, same principle ping.go's own doc
		// comment already states for the Bot-API side: "each leg measured
		// by whichever component is actually in a position to measure it
		// honestly".
		//
		// Same-day follow-up correction: "وقتی ping میزنیم user bot دوتا
		// پیام میده اون پیام دوم باید به صورت edit بده" — the second
		// message must be an edit of the first, not a separate send. Now
		// mirrors action-worker's own ActionPing case exactly: send the
		// ack via SendMessageGetID (capturing its message ID), measure,
		// then EditMessage that same ID with the final text — one visible
		// message that updates in place, not two.
		var p struct {
			ChatID int64 `json:"chat_id"`
		}
		if err := json.Unmarshal(req.Payload, &p); err != nil || p.ChatID == 0 {
			return errResponse(`invalid payload: need {"chat_id": ...}`)
		}
		channel, err := client.ResolveChannel(ctx, channelIDFromChatID(p.ChatID))
		if err != nil {
			return errResponse(err.Error())
		}
		// The group's own configured language (2026-08-31 explicit user
		// request), not always Persian — see resolveLanguage's own doc
		// comment (service.go).
		lang := s.resolveLanguage(ctx, p.ChatID)
		sendStart := time.Now()
		msgID, err := client.SendMessageGetID(ctx, channel, locale.T(lang, "cmd.ping_ack"))
		if err != nil {
			return errResponse(err.Error())
		}
		sendLatencyMS := float64(time.Since(sendStart).Microseconds()) / 1000
		final := locale.T(lang, "cmd.ping_userbot_simple", sendLatencyMS/1000)
		if err := client.EditMessage(ctx, channel, msgID, final); err != nil {
			return errResponse(err.Error())
		}
		return okResponse(map[string]any{"sent": true, "latency_ms": sendLatencyMS})

	case "leave_chat":
		// 2026-09-04, explicit user request ("خودت براش بنویس" — write it
		// yourself when the userbot service doesn't support something): a
		// live forced-join test needs a genuinely fresh join event, which
		// means an account has to actually leave first. See
		// Client.LeaveChannel's own doc comment.
		var p struct {
			ChatID int64 `json:"chat_id"`
		}
		if err := json.Unmarshal(req.Payload, &p); err != nil || p.ChatID == 0 {
			return errResponse(`invalid payload: need {"chat_id": ...}`)
		}
		channel, err := client.ResolveChannel(ctx, channelIDFromChatID(p.ChatID))
		if err != nil {
			return errResponse(err.Error())
		}
		if err := client.LeaveChannel(ctx, channel); err != nil {
			return errResponse(err.Error())
		}
		return okResponse(map[string]any{"left": true})

	case "click_button":
		var p struct {
			ChatID    int64  `json:"chat_id"`
			MessageID int    `json:"message_id"`
			Data      string `json:"data"`
		}
		if err := json.Unmarshal(req.Payload, &p); err != nil || p.ChatID == 0 || p.MessageID == 0 || p.Data == "" {
			return errResponse(`invalid payload: need {"chat_id": ..., "message_id": ..., "data": "..."}`)
		}
		channel, err := client.ResolveChannel(ctx, channelIDFromChatID(p.ChatID))
		if err != nil {
			return errResponse(err.Error())
		}
		alert, err := client.ClickButton(ctx, channel, p.MessageID, p.Data)
		if err != nil {
			return errResponse(err.Error())
		}
		return okResponse(map[string]any{"alert": alert})

	default:
		return errResponse(fmt.Sprintf("unknown op %q", req.Op))
	}
}

func okResponse(payload any) userbotagent.Response {
	data, _ := json.Marshal(payload)
	return userbotagent.Response{OK: true, Payload: data}
}

func errResponse(msg string) userbotagent.Response {
	return userbotagent.Response{OK: false, Error: msg}
}

// channelIDFromChatID converts a Bot-API-style chat_id (-100xxxxxxxxxx —
// the numbers Telegram's Bot API and this project's own GroupID everywhere
// else use) into the bare MTProto channel ID gotd/td's tg types expect.
// Undocumented by Telegram but stable across every known client: the two
// differ only by that leading sign and "100".
func channelIDFromChatID(chatID int64) int64 {
	if chatID >= 0 {
		return chatID
	}
	s := strings.TrimPrefix(strconv.FormatInt(-chatID, 10), "100")
	id, _ := strconv.ParseInt(s, 10, 64)
	return id
}

// chatIDFromChannelID is channelIDFromChatID's inverse: the bare MTProto
// channel ID JoinByInvite/ResolveInvite hand back, turned into the
// -100xxxxxxxxxx Bot-API-style id this project's GroupID means everywhere
// else. Exact string-concat mirror of channelIDFromChatID's own
// TrimPrefix, not the arithmetic -1000000000000-id formula some other
// Telegram libraries use, so the two stay inverses of each other by
// construction rather than by coincidence for the id ranges seen so far.
func chatIDFromChannelID(channelID int64) int64 {
	id, _ := strconv.ParseInt("100"+strconv.FormatInt(channelID, 10), 10, 64)
	return -id
}
