// Package userbotagent is a generic, extensible request/reply channel into
// a running services/userbot-pool account (Plan 090, 2026-08-30 explicit
// user request: "not just for testing — build it like the agent structure,
// so later we can send/receive lots of things through it"). One JetStream
// KV bucket carries both directions, mirroring shared/userbotlogin's
// Watch+delete idiom but generalized: a request names an Op and carries an
// arbitrary JSON Payload, a response carries OK/Error plus its own
// arbitrary JSON Payload — a new capability (a purge action, a new query,
// whatever comes up later) is one more case in
// services/userbot-pool/userbotpool/agent.go's dispatch table, never a
// protocol change.
package userbotagent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/nats-io/nats.go/jetstream"
)

// Bucket is the JetStream KV bucket both sides bind to.
const Bucket = "userbot-agent-relay"

// ID correlates a Request with its Response — found live (2026-08-31): a
// slot's mailbox has exactly one req/resp key pair, so when two callers
// hit the same slot close together (a real scenario the moment anything
// besides a single manual tester uses this relay — e.g.
// cmdhandler/purge.go's own delegatePurgeToUserbot firing automatically
// the instant a userbot-sent message it triggers gets processed), the
// SECOND caller's Watch can receive the FIRST caller's response: NATS KV
// delivers every update to every active watcher of a key, with no notion
// of "this one's not for you". Without ID, a caller had no way to tell an
// answer to someone else's question apart from its own — this closes
// that gap; every Watch loop below skips any response whose ID doesn't
// match the one it itself generated.
// Identity is the explicit caller identity every punitive op
// (delete_messages, purge_user) and the author-resolution op
// (message_authors) must carry (fix-INSPECTOR.md P0-1, LAW-ANTISPAM-
// USERBOT-03): which producer decided this, which human actor stands
// behind it (0 only for a named system scheduler), why, and under which
// decision id. It travels in the envelope, not the op payload, so the
// agent's final gate can check it before any op-specific parsing — a
// request with no identity, or a caller outside the agent's closed
// allowlist for that op, is refused and recorded, and deletes nothing.
// Identity is a recorded claim inside the trusted bus, not a
// cryptographic credential; bus-level authentication remains the NATS
// deployment's job.
type Identity struct {
	Caller     string `json:"caller,omitempty"`
	ActorID    int64  `json:"actor_id,omitempty"`
	Reason     string `json:"reason,omitempty"`
	DecisionID string `json:"decision_id,omitempty"`
}

type Request struct {
	ID       string          `json:"id"`
	Op       string          `json:"op"`
	Identity Identity        `json:"identity,omitempty"`
	Payload  json.RawMessage `json:"payload,omitempty"`
}

type Response struct {
	ID      string          `json:"id"`
	OK      bool            `json:"ok"`
	Error   string          `json:"error,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

// newRequestID is a short random correlation id — collision odds (16 hex
// chars = 64 bits of randomness) are astronomically below "two genuinely
// concurrent calls on the same slot", the only scenario this needs to
// distinguish.
func newRequestID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func bind(ctx context.Context, js jetstream.JetStream) (jetstream.KeyValue, error) {
	return js.CreateOrUpdateKeyValue(ctx, jetstream.KeyValueConfig{
		Bucket:      Bucket,
		Description: "generic caller <-> services/userbot-pool op relay (Plan 090)",
		History:     1,
		TTL:         5 * time.Minute, // a request nobody ever picks up (service down) must not linger
	})
}

// "." not ":" — a NATS JetStream KV key may only contain [-/_=.a-zA-Z0-9];
// found live the same way shared/userbotlogin's own key did.
func reqKey(slot string) string  { return "req." + slot }
func respKey(slot string) string { return "resp." + slot }

// Call is the caller side (e.g. cmd/agentctl): publish op/payload for slot
// and block until services/userbot-pool answers or timeout elapses. It
// carries no caller identity, so it can only ever run non-punitive ops —
// the agent refuses delete_messages/purge_user/message_authors without
// one. Punitive callers must use CallAs.
func Call(ctx context.Context, js jetstream.JetStream, slot, op string, payload any, timeout time.Duration) (json.RawMessage, error) {
	return CallAs(ctx, js, slot, op, payload, Identity{}, timeout)
}

// CallAs is Call with an explicit caller Identity stamped on the request
// envelope — required for every punitive/author-resolution op (see
// Identity's own doc comment).
func CallAs(ctx context.Context, js jetstream.JetStream, slot, op string, payload any, identity Identity, timeout time.Duration) (json.RawMessage, error) {
	kv, err := bind(ctx, js)
	if err != nil {
		return nil, fmt.Errorf("userbotagent: bind kv bucket: %w", err)
	}

	rawPayload, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("userbotagent: marshal payload: %w", err)
	}
	id := newRequestID()
	reqBytes, err := json.Marshal(Request{ID: id, Op: op, Identity: identity, Payload: rawPayload})
	if err != nil {
		return nil, fmt.Errorf("userbotagent: marshal request: %w", err)
	}

	rKey := respKey(slot)
	_ = kv.Delete(ctx, rKey) // clear any stale reply from a previous, abandoned call

	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// Watch before Put — otherwise a fast reply could land before this
	// call ever starts listening for it. UpdatesOnly() matters here for the
	// same reason shared/userbotlogin.WaitForReply needs it (see that
	// function's own comment on the live bug this closes): a plain Watch
	// still replays the key's last value on subscribe even right after a
	// Delete, so without this a stale response from an earlier, abandoned
	// call could be mistaken for the answer to this one.
	watcher, err := kv.Watch(waitCtx, rKey, jetstream.UpdatesOnly())
	if err != nil {
		return nil, fmt.Errorf("userbotagent: watch response: %w", err)
	}
	defer watcher.Stop()

	if _, err := kv.Put(ctx, reqKey(slot), reqBytes); err != nil {
		return nil, fmt.Errorf("userbotagent: put request: %w", err)
	}

	for {
		select {
		case <-waitCtx.Done():
			return nil, fmt.Errorf("userbotagent: timed out waiting for a response to op %q on slot %q", op, slot)
		case entry, ok := <-watcher.Updates():
			if !ok {
				return nil, fmt.Errorf("userbotagent: watch closed waiting for a response on %q", rKey)
			}
			if entry == nil || entry.Operation() != jetstream.KeyValuePut {
				continue // the initial "no value yet" delivery, or a delete — keep waiting
			}
			var resp Response
			if err := json.Unmarshal(entry.Value(), &resp); err != nil {
				return nil, fmt.Errorf("userbotagent: decode response: %w", err)
			}
			if resp.ID != id {
				// Someone else's answer, delivered to us only because
				// KV Watch has no notion of "this update isn't for you" —
				// leave it for its actual caller to consume and keep
				// waiting for ours.
				continue
			}
			_ = kv.Delete(ctx, rKey)
			if !resp.OK {
				return nil, fmt.Errorf("userbotagent: op %q failed: %s", op, resp.Error)
			}
			return resp.Payload, nil
		}
	}
}

// ListenForCalls opens a long-lived watch on slot's request key — call
// this ONCE per agent lifetime (e.g. once before runAgentLoop's for-loop
// starts), then pass the returned watcher into ReceiveCall on every
// iteration. Callers must call watcher.Stop() when done (e.g. via defer
// right after this returns).
//
// This replaces a previous design where WaitForCall alone re-created a
// fresh Watch on every single call, inside the caller's own for-loop.
// Found live 2026-08-31 (purge delegation's own occasional, unexplained
// "timed out waiting for a response" failures — reproduced directly:
// agentctl calls made with a pause between them always succeeded,
// back-to-back calls sometimes silently vanished): between one
// WaitForCall call's `defer watcher.Stop()` firing (on return) and the
// NEXT loop iteration's `kv.Watch(...)` actually being established
// server-side, there is a real window with no active watcher at all. A
// Put landing in that exact window is invisible to UpdatesOnly() forever
// — it is not "recent" to a watch that starts moments later, and no
// watcher was live to catch it in real time — so the request is silently
// lost, and the caller's Call() times out with no trace of ever reaching
// the agent's own logs. One persistent watcher across the whole loop has
// no such gap.
func ListenForCalls(ctx context.Context, js jetstream.JetStream, slot string) (jetstream.KeyWatcher, error) {
	kv, err := bind(ctx, js)
	if err != nil {
		return nil, fmt.Errorf("userbotagent: bind kv bucket: %w", err)
	}
	key := reqKey(slot)
	_ = kv.Delete(ctx, key) // defense in depth only — UpdatesOnly() below is the real guard

	watcher, err := kv.Watch(ctx, key, jetstream.UpdatesOnly())
	if err != nil {
		return nil, fmt.Errorf("userbotagent: watch request: %w", err)
	}
	return watcher, nil
}

// ReceiveCall blocks for the next request delivered to watcher (from
// ListenForCalls) — meant to be called in a loop, reusing the SAME
// watcher every iteration; see ListenForCalls' own doc comment for why a
// fresh watcher per call is the bug this fixes.
func ReceiveCall(ctx context.Context, js jetstream.JetStream, slot string, watcher jetstream.KeyWatcher) (Request, error) {
	kv, err := bind(ctx, js)
	if err != nil {
		return Request{}, fmt.Errorf("userbotagent: bind kv bucket: %w", err)
	}
	key := reqKey(slot)

	for {
		select {
		case <-ctx.Done():
			return Request{}, ctx.Err()
		case entry, ok := <-watcher.Updates():
			if !ok {
				return Request{}, fmt.Errorf("userbotagent: watch closed waiting for a request on %q", key)
			}
			if entry == nil || entry.Operation() != jetstream.KeyValuePut {
				continue
			}
			var req Request
			if err := json.Unmarshal(entry.Value(), &req); err != nil {
				continue // malformed request from a caller bug — skip it, keep serving
			}
			_ = kv.Delete(ctx, key)
			return req, nil
		}
	}
}

// WaitForCall is ListenForCalls+ReceiveCall combined into one call,
// re-establishing its own Watch every time — kept only for a caller that
// genuinely calls this once, not in a tight per-request loop (none exist
// in this codebase today; every real agent loop should use
// ListenForCalls+ReceiveCall instead, precisely to avoid the gap
// ListenForCalls' own doc comment describes). Deprecated for loop use.
func WaitForCall(ctx context.Context, js jetstream.JetStream, slot string) (Request, error) {
	watcher, err := ListenForCalls(ctx, js, slot)
	if err != nil {
		return Request{}, err
	}
	defer watcher.Stop()
	return ReceiveCall(ctx, js, slot, watcher)
}

// Reply is the services/userbot-pool side: answer req (as returned by
// WaitForCall) with resp — resp.ID is always overwritten with req.ID
// before sending, so a caller can never forget to stamp it (and a caller
// that got it wrong could otherwise strand the real caller waiting
// forever while stealing someone else's answer).
func Reply(ctx context.Context, js jetstream.JetStream, slot string, req Request, resp Response) error {
	resp.ID = req.ID
	kv, err := bind(ctx, js)
	if err != nil {
		return fmt.Errorf("userbotagent: bind kv bucket: %w", err)
	}
	data, err := json.Marshal(resp)
	if err != nil {
		return fmt.Errorf("userbotagent: marshal response: %w", err)
	}
	if _, err := kv.Put(ctx, respKey(slot), data); err != nil {
		return fmt.Errorf("userbotagent: put response: %w", err)
	}
	return nil
}
