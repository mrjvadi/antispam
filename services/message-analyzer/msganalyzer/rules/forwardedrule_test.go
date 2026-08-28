package rules

import (
	"context"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// forwardedrule_test.go covers ForwardedRule/forwardLockModeMatches
// (2026-08-29, "قفل فوروارد" mode picker) — real Bot API 7.0+ origin
// types ("user"/"hidden_user"/"chat"/"channel") against every
// groupsettings.Settings.ForwardLockMode value, plus the untouched
// AllowedForwardSources exemption precedence.

// TestForwardLockModeMatches_EveryModeAgainstEveryOriginType is the
// decision table this whole feature rests on: which (mode, originType)
// pairs count as a violation. Table-driven so the empty/"all" default —
// "must match every origin type exactly like today's unconditional
// block" — is checked by the same mechanism as every narrow mode.
func TestForwardLockModeMatches_EveryModeAgainstEveryOriginType(t *testing.T) {
	originTypes := []string{"user", "hidden_user", "chat", "channel", ""}

	tests := []struct {
		mode string
		want map[string]bool
	}{
		{
			mode: "",
			want: map[string]bool{"user": true, "hidden_user": true, "chat": true, "channel": true, "": true},
		},
		{
			mode: "all",
			want: map[string]bool{"user": true, "hidden_user": true, "chat": true, "channel": true, "": true},
		},
		{
			mode: "channel",
			want: map[string]bool{"user": false, "hidden_user": false, "chat": false, "channel": true, "": false},
		},
		{
			mode: "user",
			// hidden_user counts as "user" too — a forward-privacy user is
			// still a real person forwarding, just anonymous to the sender.
			want: map[string]bool{"user": true, "hidden_user": true, "chat": false, "channel": false, "": false},
		},
	}

	for _, tt := range tests {
		for _, originType := range originTypes {
			got := forwardLockModeMatches(tt.mode, originType)
			want := tt.want[originType]
			if got != want {
				t.Errorf("forwardLockModeMatches(%q, %q) = %v, want %v", tt.mode, originType, got, want)
			}
		}
	}
}

// TestForwardedRule_DefaultModeBlocksEveryOriginType is the critical
// backward-compatibility guard: a group that had BlockForwarded on before
// ForwardLockMode existed has an empty ForwardLockMode on its stored
// document (a Go zero-value string, same as a document that never wrote
// the key at all) — it must keep blocking every forward exactly as
// before, never silently narrow to a mode nobody chose.
func TestForwardedRule_DefaultModeBlocksEveryOriginType(t *testing.T) {
	rule := ForwardedRule{}
	for _, originType := range []string{"user", "hidden_user", "chat", "channel", ""} {
		pctx := &PipelineContext{
			Event:    models.TextEvent{IsForwarded: true, ForwardOriginType: originType},
			Settings: groupsettings.Settings{BlockForwarded: true}, // ForwardLockMode left unset
		}
		result, err := rule.Evaluate(context.Background(), pctx)
		if err != nil {
			t.Fatalf("Evaluate: %v", err)
		}
		if len(result.Violations) != 1 || result.Violations[0].Type != models.ViolationForwarded {
			t.Errorf("originType %q: violations = %+v, want one forwarded violation (default mode blocks everything)", originType, result.Violations)
		}
	}
}

// TestForwardedRule_NarrowModeOnlyFlagsItsOwnOriginType exercises the real
// enforcement path (not just the pure predicate) for the two named narrow
// modes against every origin type.
func TestForwardedRule_NarrowModeOnlyFlagsItsOwnOriginType(t *testing.T) {
	tests := []struct {
		mode          string
		originType    string
		wantViolation bool
	}{
		{"channel", "channel", true},
		{"channel", "user", false},
		{"channel", "hidden_user", false},
		{"channel", "chat", false},
		{"user", "user", true},
		{"user", "hidden_user", true},
		{"user", "channel", false},
		{"user", "chat", false},
	}
	rule := ForwardedRule{}
	for _, tt := range tests {
		pctx := &PipelineContext{
			Event:    models.TextEvent{IsForwarded: true, ForwardOriginType: tt.originType},
			Settings: groupsettings.Settings{BlockForwarded: true, ForwardLockMode: tt.mode},
		}
		result, err := rule.Evaluate(context.Background(), pctx)
		if err != nil {
			t.Fatalf("Evaluate: %v", err)
		}
		gotViolation := len(result.Violations) == 1
		if gotViolation != tt.wantViolation {
			t.Errorf("mode %q, originType %q: got violation=%v, want %v", tt.mode, tt.originType, gotViolation, tt.wantViolation)
		}
	}
}

// TestForwardedRule_AllowedForwardSourcesExemptionUnaffectedByMode proves
// requirement #6: an allowlisted channel/user stays exempt from the
// forward lock regardless of ForwardLockMode — the allowlist check runs
// BEFORE ForwardLockMode is ever consulted, exactly like it did before
// this field existed.
func TestForwardedRule_AllowedForwardSourcesExemptionUnaffectedByMode(t *testing.T) {
	rule := ForwardedRule{}
	for _, mode := range []string{"", "all", "channel", "user"} {
		pctx := &PipelineContext{
			Event: models.TextEvent{IsForwarded: true, ForwardSource: "@ournews", ForwardOriginType: "channel"},
			Settings: groupsettings.Settings{
				BlockForwarded:        true,
				ForwardLockMode:       mode,
				AllowedForwardSources: []string{"@ournews"},
			},
		}
		result, err := rule.Evaluate(context.Background(), pctx)
		if err != nil {
			t.Fatalf("Evaluate: %v", err)
		}
		if len(result.Violations) != 0 {
			t.Errorf("mode %q: allowlisted source flagged a violation: %+v, want exempt", mode, result.Violations)
		}
	}
}

// TestForwardedRule_NonForwardedMessageNeverFlagged is a plain sanity
// check that this feature didn't loosen the IsForwarded gate itself.
func TestForwardedRule_NonForwardedMessageNeverFlagged(t *testing.T) {
	rule := ForwardedRule{}
	pctx := &PipelineContext{
		Event:    models.TextEvent{IsForwarded: false, ForwardOriginType: "channel"},
		Settings: groupsettings.Settings{BlockForwarded: true, ForwardLockMode: "channel"},
	}
	result, err := rule.Evaluate(context.Background(), pctx)
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if len(result.Violations) != 0 {
		t.Errorf("violations = %+v, want none for a non-forwarded message", result.Violations)
	}
}
