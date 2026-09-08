package rules

import (
	"context"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/models"
)

// shorttextrule_test.go covers ShortTextRule (حداقل طول متن, 2026-09-03) —
// the mirror image of LongTextRule that this project never had. The two
// properties worth pinning are the ones that make it safe to ship onto a
// live fleet: it is completely inert until a group sets a positive
// MinTextLength, and it never treats a media/metadata-only message (empty
// Normalized) as "too short".

func TestShortTextRule_InertUntilAGroupSetsAMinimum(t *testing.T) {
	rule := ShortTextRule{}

	t.Run("no minimum configured: never applies", func(t *testing.T) {
		pctx := &PipelineContext{Normalized: "ok", MinTextLength: 0}
		if rule.Applies(pctx) {
			t.Fatal("Applies should be false when MinTextLength is unset — this rule ships off for every group")
		}
	})

	t.Run("negative minimum is treated as unset", func(t *testing.T) {
		pctx := &PipelineContext{Normalized: "ok", MinTextLength: -5}
		if rule.Applies(pctx) {
			t.Fatal("Applies should be false for a non-positive MinTextLength")
		}
	})

	t.Run("empty text (media/metadata-only event) never applies", func(t *testing.T) {
		pctx := &PipelineContext{Normalized: "", MinTextLength: 10}
		if rule.Applies(pctx) {
			t.Fatal("Applies should be false for an empty message — a photo is not a short message")
		}
	})

	t.Run("minimum configured and real text present: applies", func(t *testing.T) {
		pctx := &PipelineContext{Normalized: "ok", MinTextLength: 10}
		if !rule.Applies(pctx) {
			t.Fatal("Applies should be true once a group sets a positive minimum")
		}
	})
}

func TestShortTextRule_FlagsOnlyBelowTheLimit(t *testing.T) {
	rule := ShortTextRule{}

	t.Run("below the limit: flags", func(t *testing.T) {
		pctx := &PipelineContext{Normalized: "ok", MinTextLength: 10}
		result, err := rule.Evaluate(context.Background(), pctx)
		if err != nil {
			t.Fatalf("Evaluate: %v", err)
		}
		if len(result.Violations) != 1 || result.Violations[0].Type != models.ViolationShortText {
			t.Fatalf("violations = %+v, want one short_text violation", result.Violations)
		}
		if result.Violations[0].PolicyKey != "content.short_text" {
			t.Errorf("policy key = %q, want content.short_text — a mode set for this lock is looked up by it",
				result.Violations[0].PolicyKey)
		}
	})

	t.Run("exactly at the limit: does not flag", func(t *testing.T) {
		pctx := &PipelineContext{Normalized: "0123456789", MinTextLength: 10}
		result, err := rule.Evaluate(context.Background(), pctx)
		if err != nil {
			t.Fatalf("Evaluate: %v", err)
		}
		if len(result.Violations) != 0 {
			t.Errorf("violations = %+v, want none — the limit itself is allowed", result.Violations)
		}
	})

	t.Run("counts runes, not bytes", func(t *testing.T) {
		// Five Persian characters are 10 bytes; a byte-length check would
		// wrongly pass this at a minimum of 6.
		pctx := &PipelineContext{Normalized: "سلامم", MinTextLength: 6}
		result, err := rule.Evaluate(context.Background(), pctx)
		if err != nil {
			t.Fatalf("Evaluate: %v", err)
		}
		if len(result.Violations) != 1 {
			t.Errorf("violations = %+v, want one — 5 runes is below a minimum of 6", result.Violations)
		}
	})
}
