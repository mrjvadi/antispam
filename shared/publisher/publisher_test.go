package publisher

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/natsclient"
)

// TestPreflight_RejectsBeforeTouchingJetStream covers plan 012 §12 Phase B
// item 6 ("publisher subject/size preflight"). Publisher.js is nil in this
// test — if either check below didn't short-circuit before reaching the
// real NATS client, this test would panic on a nil dereference instead of
// returning a clean error, which is itself part of what's being verified.
func TestPreflight_RejectsBeforeTouchingJetStream(t *testing.T) {
	p := New(nil, time.Second, logger.Nop())
	ctx := context.Background()

	t.Run("empty subject rejected", func(t *testing.T) {
		err := p.PublishRaw(ctx, "", []byte("x"))
		if err == nil {
			t.Fatal("got nil error, want empty-subject rejection")
		}
	})

	t.Run("oversized raw payload rejected", func(t *testing.T) {
		oversized := make([]byte, natsclient.MaxMsgSize+1)
		err := p.PublishRaw(ctx, "some.subject", oversized)
		if err == nil {
			t.Fatal("got nil error, want oversized-payload rejection")
		}
		if !strings.Contains(err.Error(), "exceeds MaxMsgSize") {
			t.Errorf("got %q, want a MaxMsgSize-exceeded message", err.Error())
		}
	})

	t.Run("oversized marshaled payload rejected", func(t *testing.T) {
		big := strings.Repeat("x", natsclient.MaxMsgSize+1)
		err := p.Publish(ctx, "some.subject", map[string]string{"pad": big})
		if err == nil {
			t.Fatal("got nil error, want oversized-payload rejection")
		}
	})

	t.Run("payload exactly at the ceiling is not rejected by preflight", func(t *testing.T) {
		// preflight itself must not reject the boundary case — the real
		// NATS client (nil here) is what would be reached next, so this
		// only proves preflight's own comparison is inclusive, not that
		// the whole publish succeeds.
		if err := preflight("some.subject", natsclient.MaxMsgSize); err != nil {
			t.Errorf("preflight rejected a payload exactly at MaxMsgSize: %v", err)
		}
		if err := preflight("some.subject", natsclient.MaxMsgSize+1); err == nil {
			t.Error("preflight accepted a payload one byte over MaxMsgSize")
		}
	})
}
