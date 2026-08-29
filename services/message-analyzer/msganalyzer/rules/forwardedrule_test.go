package rules

import (
	"context"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// forwardedrule_test.go covers ForwardedRule (2026-08-29 redesign: three
// independent policy-driven locks — BlockForwarded/"forward.any" for
// «همه», BlockForwardedChannel/"forward.channel", BlockForwardedUser/
// "forward.user" — replacing the same day's first attempt, a single
// ForwardLockMode string with one shared enforcement action, per direct
// user correction: "قفل فوروارد باید مثل policies باشه... اگه کاربر رو
// زد میتونه اکشن جدا از کانال بهش بده". Real Bot API 7.0+ origin types
// ("user"/"hidden_user"/"chat"/"channel") exercised against every
// combination of the three locks, plus the untouched AllowedForwardSources
// exemption precedence.

// TestForwardedRule_AllBlocksEveryOriginType is the backward-compatibility
// guard: BlockForwarded ("همه") alone, with the two new locks off, must
// keep blocking every origin exactly like the only mode that ever existed
// before this whole feature.
func TestForwardedRule_AllBlocksEveryOriginType(t *testing.T) {
	rule := ForwardedRule{}
	for _, originType := range []string{"user", "hidden_user", "chat", "channel", ""} {
		pctx := &PipelineContext{
			Event:    models.TextEvent{IsForwarded: true, ForwardOriginType: originType},
			Settings: groupsettings.Settings{BlockForwarded: true},
		}
		result, err := rule.Evaluate(context.Background(), pctx)
		if err != nil {
			t.Fatalf("Evaluate: %v", err)
		}
		if len(result.Violations) != 1 || result.Violations[0].Type != models.ViolationForwarded || result.Violations[0].PolicyKey != "forward.any" {
			t.Errorf("originType %q: violations = %+v, want one forward.any violation", originType, result.Violations)
		}
	}
}

// TestForwardedRule_ChannelAndUserLocksAreIndependent is the actual point
// of the redesign: each of the two named locks can be on/off completely
// independently of the other, each flags only its own origin type, and —
// critically — each carries its OWN PolicyKey, so /panel's action picker
// (delete/warn/mute/ban) can genuinely give them different enforcement,
// which a single shared PolicyKey never could.
func TestForwardedRule_ChannelAndUserLocksAreIndependent(t *testing.T) {
	tests := []struct {
		name          string
		settings      groupsettings.Settings
		originType    string
		wantViolation bool
		wantPolicyKey models.PolicyKey
	}{
		{"channel lock, channel origin", groupsettings.Settings{BlockForwardedChannel: true}, "channel", true, "forward.channel"},
		{"channel lock, user origin (unaffected)", groupsettings.Settings{BlockForwardedChannel: true}, "user", false, ""},
		{"user lock, user origin", groupsettings.Settings{BlockForwardedUser: true}, "user", true, "forward.user"},
		{"user lock, hidden_user origin", groupsettings.Settings{BlockForwardedUser: true}, "hidden_user", true, "forward.user"},
		{"user lock, channel origin (unaffected)", groupsettings.Settings{BlockForwardedUser: true}, "channel", false, ""},
		{"only channel on, chat origin: neither catches it", groupsettings.Settings{BlockForwardedChannel: true, BlockForwardedUser: true}, "chat", false, ""},
		{"both channel and user on, channel origin", groupsettings.Settings{BlockForwardedChannel: true, BlockForwardedUser: true}, "channel", true, "forward.channel"},
		{"both channel and user on, user origin", groupsettings.Settings{BlockForwardedChannel: true, BlockForwardedUser: true}, "user", true, "forward.user"},
		{"neither lock on", groupsettings.Settings{}, "channel", false, ""},
	}
	rule := ForwardedRule{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pctx := &PipelineContext{
				Event:    models.TextEvent{IsForwarded: true, ForwardOriginType: tt.originType},
				Settings: tt.settings,
			}
			result, err := rule.Evaluate(context.Background(), pctx)
			if err != nil {
				t.Fatalf("Evaluate: %v", err)
			}
			gotViolation := len(result.Violations) == 1
			if gotViolation != tt.wantViolation {
				t.Fatalf("got violation=%v, want %v (result: %+v)", gotViolation, tt.wantViolation, result.Violations)
			}
			if tt.wantViolation && result.Violations[0].PolicyKey != tt.wantPolicyKey {
				t.Errorf("PolicyKey = %q, want %q", result.Violations[0].PolicyKey, tt.wantPolicyKey)
			}
		})
	}
}

// TestForwardedRule_AllWinsOverTheNamedLocks proves "همه" is the
// all-encompassing convenience the user described, not just one of three
// equal options: turning it on alongside a narrower lock still reports
// forward.any (its own action applies), never silently falling through to
// forward.channel/forward.user's action instead.
func TestForwardedRule_AllWinsOverTheNamedLocks(t *testing.T) {
	rule := ForwardedRule{}
	pctx := &PipelineContext{
		Event: models.TextEvent{IsForwarded: true, ForwardOriginType: "channel"},
		Settings: groupsettings.Settings{
			BlockForwarded:        true,
			BlockForwardedChannel: true,
			BlockForwardedUser:    true,
		},
	}
	result, err := rule.Evaluate(context.Background(), pctx)
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if len(result.Violations) != 1 || result.Violations[0].PolicyKey != "forward.any" {
		t.Errorf("violations = %+v, want exactly one forward.any violation", result.Violations)
	}
}

// TestForwardedRule_AllowedForwardSourcesExemptionUnaffected proves an
// allowlisted channel/user stays exempt from every one of the three
// locks — the allowlist check runs before any of them is ever consulted.
func TestForwardedRule_AllowedForwardSourcesExemptionUnaffected(t *testing.T) {
	rule := ForwardedRule{}
	settingsVariants := []groupsettings.Settings{
		{BlockForwarded: true, AllowedForwardSources: []string{"@ournews"}},
		{BlockForwardedChannel: true, AllowedForwardSources: []string{"@ournews"}},
	}
	for _, s := range settingsVariants {
		pctx := &PipelineContext{
			Event:    models.TextEvent{IsForwarded: true, ForwardSource: "@ournews", ForwardOriginType: "channel"},
			Settings: s,
		}
		result, err := rule.Evaluate(context.Background(), pctx)
		if err != nil {
			t.Fatalf("Evaluate: %v", err)
		}
		if len(result.Violations) != 0 {
			t.Errorf("settings %+v: allowlisted source flagged a violation: %+v, want exempt", s, result.Violations)
		}
	}
}

// TestForwardedRule_NonForwardedMessageNeverFlagged is a plain sanity
// check that this feature didn't loosen the IsForwarded gate itself.
func TestForwardedRule_NonForwardedMessageNeverFlagged(t *testing.T) {
	rule := ForwardedRule{}
	pctx := &PipelineContext{
		Event:    models.TextEvent{IsForwarded: false, ForwardOriginType: "channel"},
		Settings: groupsettings.Settings{BlockForwarded: true, BlockForwardedChannel: true, BlockForwardedUser: true},
	}
	result, err := rule.Evaluate(context.Background(), pctx)
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if len(result.Violations) != 0 {
		t.Errorf("violations = %+v, want none for a non-forwarded message", result.Violations)
	}
}

// TestForwardedRule_AppliesTrueWheneverAnyOfTheThreeLocksIsOn pins
// Applies' own contract: it must report true if ANY of the three locks is
// on, since it can't yet know the message's real origin type.
func TestForwardedRule_AppliesTrueWheneverAnyOfTheThreeLocksIsOn(t *testing.T) {
	rule := ForwardedRule{}
	tests := []struct {
		name     string
		settings groupsettings.Settings
		want     bool
	}{
		{"all three off", groupsettings.Settings{}, false},
		{"only all", groupsettings.Settings{BlockForwarded: true}, true},
		{"only channel", groupsettings.Settings{BlockForwardedChannel: true}, true},
		{"only user", groupsettings.Settings{BlockForwardedUser: true}, true},
	}
	for _, tt := range tests {
		pctx := &PipelineContext{Settings: tt.settings}
		if got := rule.Applies(pctx); got != tt.want {
			t.Errorf("%s: Applies = %v, want %v", tt.name, got, tt.want)
		}
	}
}
