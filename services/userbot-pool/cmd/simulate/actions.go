package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/mrjvadi/antispamV2/shared/userbotagent"
)

// actions.go: thin wrappers around shared/userbotagent.Call for the ops
// this harness drives — the same wire protocol agentctl uses, just called
// from Go instead of a shell one-liner, so results can be parsed and
// checked programmatically instead of eyeballed.

const agentCallTimeout = 30 * time.Second

// recentMessage mirrors services/userbot-pool/userbotpool.RecentMessage's
// JSON shape without importing that package — this harness only ever
// speaks to userbot-pool over NATS (shared/userbotagent), the same
// black-box interface every other caller uses, never a direct import.
type recentMessage struct {
	ID     int    `json:"id"`
	FromID int64  `json:"from_id,omitempty"`
	Text   string `json:"text"`
	Date   int    `json:"date"`
}

func (h *harness) sendMessage(ctx context.Context, slot, text string) error {
	_, err := userbotagent.Call(ctx, h.inf.JS, slot, "send_message", map[string]any{
		"chat_id": h.groupID,
		"text":    text,
	}, agentCallTimeout)
	return err
}

// sendMessageReply is sendMessage plus a reply_to_message_id — every real
// ban/kick/mute/warn trigger word in this codebase resolves its target off
// a reply-to (handler.go), so the fleet-immunity battery (immunity.go) uses
// this, not sendMessage, to actually name the actor as the target.
func (h *harness) sendMessageReply(ctx context.Context, slot, text string, replyToMessageID int) error {
	_, err := userbotagent.Call(ctx, h.inf.JS, slot, "send_message", map[string]any{
		"chat_id":             h.groupID,
		"text":                text,
		"reply_to_message_id": replyToMessageID,
	}, agentCallTimeout)
	return err
}

func (h *harness) readRecent(ctx context.Context, slot string, limit int) ([]recentMessage, error) {
	raw, err := userbotagent.Call(ctx, h.inf.JS, slot, "read_recent", map[string]any{
		"chat_id": h.groupID,
		"limit":   limit,
	}, agentCallTimeout)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Messages []recentMessage `json:"messages"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("decode read_recent: %w", err)
	}
	return resp.Messages, nil
}

// deleteMessages retries once on a rate-limit refusal — found live
// (2026-09-04): agentpolicy.go caps "delete_messages" at burst 3/10s,
// deliberately tight (real admins never rapid-fire bulk deletes), but this
// harness's own per-case cleanup plus the whole-phase diff cleanup
// (cleanupSince) easily exceeds that within one lock battery. One retry
// after waiting out the limiter's own refill interval is enough — this is
// cleanup, not the thing under test, so a few extra seconds here is a
// non-issue.
func (h *harness) deleteMessages(ctx context.Context, slot string, ids []int) error {
	if len(ids) == 0 {
		return nil
	}
	// delete_messages is gated (agentgate.go): explicit caller identity
	// required, and immune/unknown authors are held back by the agent.
	identity := userbotagent.Identity{
		Caller:     "userbot-pool/simulate",
		Reason:     "simulator cleanup of its own test messages",
		DecisionID: fmt.Sprintf("simulate:%d:%d", h.groupID, time.Now().UnixNano()),
	}
	payload := map[string]any{
		"chat_id":     h.groupID,
		"message_ids": ids,
	}
	_, err := userbotagent.CallAs(ctx, h.inf.JS, slot, "delete_messages", payload, identity, agentCallTimeout)
	if err != nil && strings.Contains(err.Error(), "rate-limited") {
		sleepCtx(ctx, 11*time.Second)
		_, err = userbotagent.CallAs(ctx, h.inf.JS, slot, "delete_messages", payload, identity, agentCallTimeout)
	}
	return err
}

func (h *harness) leaveChat(ctx context.Context, slot string) error {
	_, err := userbotagent.Call(ctx, h.inf.JS, slot, "leave_chat", map[string]any{
		"chat_id": h.groupID,
	}, agentCallTimeout)
	return err
}

func (h *harness) joinInvite(ctx context.Context, slot, invite string) error {
	_, err := userbotagent.Call(ctx, h.inf.JS, slot, "join_invite", map[string]any{
		"invite": invite,
	}, agentCallTimeout)
	return err
}

// findByText returns the id of the first message (searching newest-first,
// as read_recent already orders them) whose text exactly matches marker —
// every test message this harness sends carries a unique marker string for
// exactly this reason, so a test never has to guess which id is "the one
// it just sent" versus unrelated chat history.
func findByText(msgs []recentMessage, marker string) (id int, found bool) {
	for _, m := range msgs {
		if m.Text == marker {
			return m.ID, true
		}
	}
	return 0, false
}

// snapshotMessageIDs is the "before" half of a diff-based cleanup — see
// cleanupSince's own doc comment for why this exists at all.
func (h *harness) snapshotMessageIDs(ctx context.Context, slot string, limit int) (map[int]bool, error) {
	msgs, err := h.readRecent(ctx, slot, limit)
	if err != nil {
		return nil, err
	}
	ids := make(map[int]bool, len(msgs))
	for _, m := range msgs {
		ids[m.ID] = true
	}
	return ids, nil
}

// cleanupSince deletes every message now present that was NOT in `before`
// — a whole-phase safety net, not a replacement for each case's own
// immediate cleanup of the specific messages it knows about. Found live
// (2026-09-04): the قفل/باز command messages themselves, the bot's own
// "deleted for inappropriate word" confirmation notices, and even a
// promotion-announcement side effect of grantCommanderManageLocks calling
// groupsettings.AddAdmin directly all accumulated in the chat across a
// single lock-battery run, none of them individually tracked by any one
// test case. Diffing against a before-snapshot catches all of it
// regardless of source, at the cost of only cleaning up once the whole
// wrapped phase finishes rather than immediately per message — acceptable
// here because nothing this battery leaves behind is itself offensive
// content (the actual profanity marker is still deleted immediately by
// its own case; only non-offensive echoes/notices ever survive to this
// net).
func (h *harness) cleanupSince(ctx context.Context, slot string, before map[int]bool, limit int) error {
	after, err := h.readRecent(ctx, slot, limit)
	if err != nil {
		return err
	}
	var toDelete []int
	for _, m := range after {
		if !before[m.ID] {
			toDelete = append(toDelete, m.ID)
		}
	}
	return h.deleteMessages(ctx, slot, toDelete)
}
