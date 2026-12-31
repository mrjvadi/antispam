package cmdhandler

import (
	"context"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/publisher"
)

// TestPublishBestEffort_NeverPanicsOnFailure covers the fix for a
// whole-codebase audit finding (2026-08-10, plan 077): every one of
// ~54 `_ = h.pub.Publish(...)` call sites in this package silently
// discarded a real publish failure with zero log trace. publishBestEffort
// replaces every one of them — this proves it degrades gracefully
// (never panics, never blocks) when the underlying publish genuinely
// fails, using publisher.Publish's own deterministic "empty subject"
// preflight rejection (shared/publisher/publisher.go's preflight) so the
// failure path is exercised without needing a real NATS connection.
func TestPublishBestEffort_NeverPanicsOnFailure(t *testing.T) {
	// js: nil is safe here — preflight rejects an empty subject before
	// publisher.Publish ever touches the JetStream client.
	pub := publisher.New(nil, time.Second, logger.Nop())
	h := &Handler{pub: pub, log: logger.Nop()}

	req := models.ActionRequest{GroupID: -100, UserID: 1, Action: models.ActionBan}
	h.publishBestEffort(context.Background(), "", req) // empty subject -> guaranteed preflight failure

	// Reaching this line at all is the proof: a panic would fail the test
	// before it gets here.
}

// TestPublishBestEffort_NonActionRequestValueAlsoDegradesGracefully
// covers the type-switch's fallback branch (a reply/confirm/cleanup
// models.ActionRequest is the common case, but publishBestEffort takes
// `any` — proving a non-ActionRequest value doesn't hit an unexpected
// type-assertion panic).
func TestPublishBestEffort_NonActionRequestValueAlsoDegradesGracefully(t *testing.T) {
	pub := publisher.New(nil, time.Second, logger.Nop())
	h := &Handler{pub: pub, log: logger.Nop()}

	h.publishBestEffort(context.Background(), "", struct{ Foo string }{"bar"})
}

func TestReplyToCommandInvocation(t *testing.T) {
	ctx := withCommandInvocation(context.Background(), -100, 42)

	for _, action := range []models.ActionType{models.ActionSendMessage, models.ActionSendPhoto} {
		req := replyToCommandInvocation(ctx, models.ActionRequest{GroupID: -100, Action: action})
		if req.ReplyToMessageID != 42 {
			t.Errorf("%s ReplyToMessageID = %d, want 42", action, req.ReplyToMessageID)
		}
	}
}

func TestReplyToCommandInvocationPreservesExplicitAndCrossChatTargets(t *testing.T) {
	ctx := withCommandInvocation(context.Background(), -100, 42)

	explicit := replyToCommandInvocation(ctx, models.ActionRequest{
		GroupID: -100, Action: models.ActionSendMessage, ReplyToMessageID: 7,
	})
	if explicit.ReplyToMessageID != 7 {
		t.Errorf("explicit reply target = %d, want 7", explicit.ReplyToMessageID)
	}

	crossChat := replyToCommandInvocation(ctx, models.ActionRequest{GroupID: -200, Action: models.ActionSendMessage})
	if crossChat.ReplyToMessageID != 0 {
		t.Errorf("cross-chat reply target = %d, want 0", crossChat.ReplyToMessageID)
	}

	moderation := replyToCommandInvocation(ctx, models.ActionRequest{GroupID: -100, Action: models.ActionBan})
	if moderation.ReplyToMessageID != 0 {
		t.Errorf("moderation reply target = %d, want 0", moderation.ReplyToMessageID)
	}
}

// Round-2 inspector fix: publishBestEffort stamps the exact named
// service-delete producer per reason — "panel closed" is panel
// cleanup, not the misleading command-cleanup stamp it carried before.
func TestPublishBestEffort_ExactServiceDeleteProducer(t *testing.T) {
	cases := []struct {
		reason string
		want   string
	}{
		{"command message cleanup", models.ProducerServiceCommandCleanup},
		{"disabled command invocation", models.ProducerServiceCommandCleanup},
		{"panel closed", models.ProducerServicePanelCleanup},
		{"spam", ""}, // punitive delete: never laundered into service cleanup
	}
	for _, c := range cases {
		var got models.ActionRequest
		h := &Handler{log: logger.Nop(), publishAction: func(_ context.Context, _ string, req models.ActionRequest) error {
			got = req
			return nil
		}}
		h.publishBestEffort(context.Background(), "actions", models.ActionRequest{
			GroupID: -100, UserID: 42, MessageID: 9,
			Action: models.ActionDelete, Reason: c.reason, DeleteAfterSeconds: 5,
		})
		if got.Producer != c.want {
			t.Errorf("reason %q: producer = %q, want %q", c.reason, got.Producer, c.want)
		}
		if c.want != "" && !got.IsNamedServiceDelete() {
			t.Errorf("reason %q: stamped delete is not a named service delete", c.reason)
		}
	}
}
