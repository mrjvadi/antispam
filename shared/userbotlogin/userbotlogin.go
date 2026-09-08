// Package userbotlogin relays a userbot's interactive MTProto login
// (phone -> code -> optional 2FA password) across process boundaries: the
// long-running services/userbot-pool process asks a question by
// publishing an ordinary DM (models.ActionRequest, same action-queue path
// as any other bot reply) to the fleet's super admins, then blocks on a
// JetStream KV key for the admin's answer — which arrives once command-
// handler's own /userbotlogin command relays it here (see that command's
// own file for the admin-facing half of this exchange).
//
// A KV bucket rather than a plain NATS subject request/reply: userbot-pool
// isn't necessarily subscribed at the exact moment the admin replies (a
// slow admin, a service restart mid-wait) — KV's Watch delivers whatever
// the CURRENT value is immediately on subscribe, so a late-starting wait
// still picks up an already-answered reply instead of missing it.
package userbotlogin

import (
	"context"
	"fmt"
	"time"

	"github.com/nats-io/nats.go/jetstream"
)

// Bucket is the JetStream KV bucket both services bind to.
const Bucket = "userbot-login-relay"

func bind(ctx context.Context, js jetstream.JetStream) (jetstream.KeyValue, error) {
	return js.CreateOrUpdateKeyValue(ctx, jetstream.KeyValueConfig{
		Bucket:      Bucket,
		Description: "services/userbot-pool <-> command-handler interactive login relay (Plan 090)",
		History:     1,
		TTL:         30 * time.Minute, // a login attempt abandoned mid-way must not linger forever
	})
}

// "." not ":" — found live on the first real login attempt: JetStream KV
// keys are restricted to [-/_=.a-zA-Z0-9], and a ":" fails Put with the
// unhelpfully generic "nats: invalid key".
func replyKey(slot string) string { return "reply." + slot }

// PublishReply is called by command-handler's /userbotlogin handler once
// a super admin has answered the currently-pending question for slot.
func PublishReply(ctx context.Context, js jetstream.JetStream, slot, text string) error {
	kv, err := bind(ctx, js)
	if err != nil {
		return fmt.Errorf("userbotlogin: bind kv bucket: %w", err)
	}
	if _, err := kv.Put(ctx, replyKey(slot), []byte(text)); err != nil {
		return fmt.Errorf("userbotlogin: put reply: %w", err)
	}
	return nil
}

// WaitForReply blocks until a reply for slot arrives (or ctx/timeout
// expires), consuming (deleting) it before returning so a second wait for
// the NEXT step never re-reads the same answer. Callers must have already
// pushed the question to the admin (via a DM, see the userbotpool package)
// before calling this.
func WaitForReply(ctx context.Context, js jetstream.JetStream, slot string, timeout time.Duration) (string, error) {
	kv, err := bind(ctx, js)
	if err != nil {
		return "", fmt.Errorf("userbotlogin: bind kv bucket: %w", err)
	}
	key := replyKey(slot)
	// Real production bug, found live (2026-08-30): Delete()-before-Watch()
	// was NOT enough — a plain Watch still delivers the key's last value as
	// its first update regardless of a Delete just before it (the Delete
	// and the Watch's initial-state read are not atomic against each
	// other), so a stale answer from hours earlier kept getting replayed
	// as if it were the reply to a brand new question on every service
	// restart — a leftover phone number satisfied Phone() instantly, then
	// Code()'s own fresh ask() got answered by whatever the admin sent
	// next (which was actually meant to resend the phone), failing with
	// PHONE_CODE_INVALID every time. jetstream.UpdatesOnly() is the real
	// fix: it structurally guarantees the watcher only ever sees Puts that
	// happen AFTER Watch was called, never a pre-existing value — the
	// Delete below is now just defense in depth, not the actual guard.
	_ = kv.Delete(ctx, key)

	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	watcher, err := kv.Watch(waitCtx, key, jetstream.UpdatesOnly())
	if err != nil {
		return "", fmt.Errorf("userbotlogin: watch: %w", err)
	}
	defer watcher.Stop()

	for {
		select {
		case <-waitCtx.Done():
			return "", fmt.Errorf("userbotlogin: timed out waiting for a reply on %q", key)
		case entry, ok := <-watcher.Updates():
			if !ok {
				return "", fmt.Errorf("userbotlogin: watch closed waiting for a reply on %q", key)
			}
			if entry == nil || entry.Operation() != jetstream.KeyValuePut {
				continue // the initial "no value yet" delivery, or a delete — keep waiting
			}
			text := string(entry.Value())
			_ = kv.Delete(ctx, key)
			return text, nil
		}
	}
}
