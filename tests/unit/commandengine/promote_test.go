// promote_test.go exercises moderation.promote end to end. Promote is NOT
// in the old harmfulModerationActions/manualModerationActions maps (see
// promote.yaml's own doc comment), so no protected-target check or
// evidence recording applies — the interesting behavior here is the
// custom-title seam (executor.Deps.TitleFromArgs), which reuses
// cmdhandler's real, unmodified promoteTitleFromArgs (exported for this
// test as cmdhandler.PromoteTitleFromArgs) rather than a fake, so these
// tests exercise the actual reply-vs-no-reply title logic byte-identically
// to the old generic tail.
package commandengine_test

import (
	"context"
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/services/command-handler/cmdhandler"
	"github.com/mrjvadi/antispamV2/shared/commandengine/executor"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// promoteSpy embeds spyDeps (ban_test.go) unmodified and layers on the one
// additional dependency promote alone needs, rather than adding a field to
// the shared spyDeps type itself (ban_test.go is left untouched by this
// migration).
type promoteSpy struct {
	spyDeps
	titleFunc func(models.CommandEvent) string
}

func (s *promoteSpy) deps() executor.Deps {
	d := s.spyDeps.deps()
	d.TitleFromArgs = s.titleFunc
	return d
}

func TestPromotePipeline_ResolvesThroughEngine(t *testing.T) {
	h := initEngineFor(t, "promote")
	action, err := h.Action()
	if err != nil {
		t.Fatalf("h.Action() error = %v", err)
	}
	if action != models.ActionPromote {
		t.Fatalf("promote.yaml execution.action must map to models.ActionPromote, got %v", action)
	}
}

func promoteEvent() models.CommandEvent {
	return models.CommandEvent{
		TextEvent: models.TextEvent{ChatID: -100, UserID: 111, MessageID: 555},
		Command:   "promote",
	}
}

// TestExecute_PromoteReply_TitleIsFullArgsVerbatim: with a reply, the
// entire argument text is the title («ارتقا پشمک شمشیری» in reply to
// someone) — matches promoteTitleFromArgs's reply branch exactly.
func TestExecute_PromoteReply_TitleIsFullArgsVerbatim(t *testing.T) {
	h := initEngineFor(t, "promote")
	event := promoteEvent()
	event.ReplyToID = 999
	event.TargetID = 4242
	event.Args = "پشمک شمشیری"

	spy := &promoteSpy{
		spyDeps: spyDeps{
			resolveTargetFunc: func(ctx context.Context, event models.CommandEvent) (int64, error) {
				return event.TargetID, nil
			},
		},
		titleFunc: cmdhandler.PromoteTitleFromArgs,
	}
	result, err := executor.Execute(context.Background(), spy.deps(), h, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("Execute() = %+v, %v", result, err)
	}
	if len(spy.published) != 1 {
		t.Fatalf("expected exactly 1 published action, got %d", len(spy.published))
	}
	req := spy.published[0]
	if req.Action != models.ActionPromote || req.UserID != 4242 {
		t.Fatalf("unexpected published request: %+v", req)
	}
	if req.CustomTitle != "پشمک شمشیری" {
		t.Fatalf("CustomTitle = %q, want %q", req.CustomTitle, "پشمک شمشیری")
	}
	// Promote is not a harmful action — no evidence, no protected-target
	// check, no reply-target message cleanup.
	if spy.evidenceRecorded {
		t.Fatal("promote must never record moderation evidence — it's not in the old manualModerationActions map")
	}
	for _, r := range spy.bestEffort {
		if r.MessageID == 999 && r.Action == models.ActionDelete {
			t.Fatal("promote must never delete the replied-to message — it's not a harmful action")
		}
	}
}

// TestExecute_PromoteNoReply_TitleIsRemainderAfterTargetStripped: without
// a reply, the leading token names the target and only what follows is
// title («ارتقا @user پشمک شمشیری») — matches promoteTitleFromArgs's
// no-reply branch, which is built on the exact same splitCommandArgs
// SplitArgsRemainder itself wraps.
func TestExecute_PromoteNoReply_TitleIsRemainderAfterTargetStripped(t *testing.T) {
	h := initEngineFor(t, "promote")
	event := promoteEvent()
	event.Args = "123456 پشمک شمشیری"

	spy := &promoteSpy{
		spyDeps: spyDeps{
			resolveTargetFunc: func(ctx context.Context, event models.CommandEvent) (int64, error) {
				return 123456, nil
			},
		},
		titleFunc: cmdhandler.PromoteTitleFromArgs,
	}
	result, err := executor.Execute(context.Background(), spy.deps(), h, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("Execute() = %+v, %v", result, err)
	}
	req := spy.published[0]
	if req.UserID != 123456 {
		t.Fatalf("UserID = %d, want 123456", req.UserID)
	}
	if req.CustomTitle != "پشمک شمشیری" {
		t.Fatalf("CustomTitle = %q, want %q — the leading target token must never leak into the title", req.CustomTitle, "پشمک شمشیری")
	}
	// The generic parser's own "title" argument capture (audit metadata
	// only, see promote.yaml's doc comment) should agree too, for this
	// simple no-duration-token case.
	if got := result.ParsedArgs["title"]; got != "پشمک شمشیری" {
		t.Fatalf("ParsedArgs[title] = %q, want %q", got, "پشمک شمشیری")
	}
	if got := spy.auditWritten[0].Metadata["title"]; got != "پشمک شمشیری" {
		t.Fatalf("audit Metadata[title] = %v, want %q", got, "پشمک شمشیری")
	}
}

// TestExecute_PromoteNoTitle_CustomTitleEmpty: a bare promote with no
// trailing text produces no custom title at all (Telegram keeps whatever
// title the admin already had, or none).
func TestExecute_PromoteNoTitle_CustomTitleEmpty(t *testing.T) {
	h := initEngineFor(t, "promote")
	event := promoteEvent()
	event.ReplyToID = 999
	event.TargetID = 4242

	spy := &promoteSpy{
		spyDeps: spyDeps{
			resolveTargetFunc: func(ctx context.Context, event models.CommandEvent) (int64, error) {
				return event.TargetID, nil
			},
		},
		titleFunc: cmdhandler.PromoteTitleFromArgs,
	}
	result, err := executor.Execute(context.Background(), spy.deps(), h, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("Execute() = %+v, %v", result, err)
	}
	if spy.published[0].CustomTitle != "" {
		t.Fatalf("CustomTitle = %q, want empty", spy.published[0].CustomTitle)
	}
}

// TestExecute_PromoteLongTitle_TruncatedToTelegramLimit confirms the
// executor path still enforces Telegram's 16-rune custom-title cap, since
// that truncation lives inside the reused promoteTitleFromArgs itself.
func TestExecute_PromoteLongTitle_TruncatedToTelegramLimit(t *testing.T) {
	h := initEngineFor(t, "promote")
	event := promoteEvent()
	event.ReplyToID = 999
	event.TargetID = 4242
	event.Args = "this title is definitely longer than sixteen runes"

	spy := &promoteSpy{
		spyDeps: spyDeps{
			resolveTargetFunc: func(ctx context.Context, event models.CommandEvent) (int64, error) {
				return event.TargetID, nil
			},
		},
		titleFunc: cmdhandler.PromoteTitleFromArgs,
	}
	result, err := executor.Execute(context.Background(), spy.deps(), h, event)
	if err != nil || result.Deny != "" {
		t.Fatalf("Execute() = %+v, %v", result, err)
	}
	got := spy.published[0].CustomTitle
	if n := len([]rune(got)); n > 16 {
		t.Fatalf("CustomTitle = %q has %d runes, want at most 16", got, n)
	}
	if !strings.HasPrefix("this title is definitely longer than sixteen runes", got) {
		t.Fatalf("CustomTitle = %q, want a prefix of the original text", got)
	}
}
