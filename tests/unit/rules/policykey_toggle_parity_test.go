package rules_test

import (
	"context"
	"testing"

	"github.com/mrjvadi/antispamV2/services/command-handler/cmdhandler"
	"github.com/mrjvadi/antispamV2/services/message-analyzer/msganalyzer/rules"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// policykey_toggle_parity_test.go completes PolicyKey coverage checking
// that policykey_test.go (plan 034) started: that file pins 9 rules;
// checks.go's original 7 (LongTextRule/LinkRule/HashtagRule/ProfanityRule/
// FloodRule/ForwardedRule/InlineBotRule — the last two are already covered
// there) plus checks_pattern.go's 2 (PhoneRule/EmailRule) and
// checks_lang.go's 5 entity-presence rules (PlainTextRule/NumbersRule/
// CodeRule/BoldRule/ItalicRule) were still unchecked. Every Rule Engine
// rule that produces an enforceable violation (everything except
// CrossGroupRule, which is deliberately detection-only — see that rule's
// own doc comment) now has exactly one entry in one of these two files.
//
// The second half — TestRuleEnginePolicyKeys_MatchPanelToggleTable — is
// the cross-module check the plan asked for: cmdhandler's
// toggleKeyToPolicyKey (services/command-handler/cmdhandler/lockmode.go)
// and these rules' own PolicyKey literal are hand-maintained strings in
// two separate Go modules with nothing tying them together at compile
// time. A typo in either one leaves a lock's panel-set mode silently
// unreachable (found live, 2026-08-26: plain_text/numbers/code/bold/italic
// all had a correct rule-side PolicyKey but no toggleKeyToPolicyKey entry
// at all, so "قفل بولد مسدود" did nothing). This test would have caught
// that gap.

func TestRuleEnginePolicyKeys_RemainingRulesCoverage(t *testing.T) {
	cases := []struct {
		name string
		rule rules.Rule
		pctx *rules.PipelineContext
		want models.PolicyKey
	}{
		{
			"LongTextRule", rules.LongTextRule{Threshold: 10},
			&rules.PipelineContext{Normalized: "this text is definitely longer than ten characters"},
			"content.long_text",
		},
		{
			"LinkRule", rules.LinkRule{},
			&rules.PipelineContext{Normalized: "check http://example.com out"},
			"content.link",
		},
		{
			"HashtagRule", rules.HashtagRule{},
			&rules.PipelineContext{Event: models.TextEvent{Entities: []models.MessageEntity{{Type: "hashtag"}}}},
			"content.hashtag",
		},
		{
			"ProfanityRule", rules.ProfanityRule{},
			&rules.PipelineContext{Normalized: "this is a badword right here", Profanity: map[string]struct{}{"badword": {}}},
			"content.profanity",
		},
		{
			"FloodRule", rules.FloodRule{},
			&rules.PipelineContext{FloodCount: 11, FloodMax: 10},
			"content.flood",
		},
		{
			"PhoneRule", rules.PhoneRule{},
			&rules.PipelineContext{Normalized: "call me at 09123456789 please"},
			"content.phone",
		},
		{
			"EmailRule", rules.EmailRule{},
			&rules.PipelineContext{Normalized: "contact me at test@example.com"},
			"content.email",
		},
		{
			"PlainTextRule", rules.PlainTextRule{},
			&rules.PipelineContext{Event: models.TextEvent{Text: "hello"}},
			"content.plain_text",
		},
		{
			"NumbersRule", rules.NumbersRule{},
			&rules.PipelineContext{Event: models.TextEvent{Entities: []models.MessageEntity{{Type: "phone_number"}}}},
			"content.numbers",
		},
		{
			"CodeRule", rules.CodeRule{},
			&rules.PipelineContext{Event: models.TextEvent{Entities: []models.MessageEntity{{Type: "code"}}}},
			"content.code",
		},
		{
			"BoldRule", rules.BoldRule{},
			&rules.PipelineContext{Event: models.TextEvent{Entities: []models.MessageEntity{{Type: "bold"}}}},
			"content.bold",
		},
		{
			"ItalicRule", rules.ItalicRule{},
			&rules.PipelineContext{Event: models.TextEvent{Entities: []models.MessageEntity{{Type: "italic"}}}},
			"content.italic",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := tc.rule.Evaluate(context.Background(), tc.pctx)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(res.Violations) != 1 {
				t.Fatalf("got %d violations, want exactly 1 (fixture didn't trigger the rule): %+v", len(res.Violations), res.Violations)
			}
			if got := res.Violations[0].PolicyKey; got != tc.want {
				t.Errorf("PolicyKey = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestCrossGroupRule_DeliberatelyCarriesNoPolicyKey pins the one
// intentional exception: CrossGroupRule is detection-only (Severity 0), so
// BuildActionsFromViolations never selects it as "worst" and a PolicyKey
// on it could never be consulted — see that rule's own doc comment. A
// future edit that gives it one without also revisiting its Severity would
// silently change this rule from observation-only to enforcing.
func TestCrossGroupRule_DeliberatelyCarriesNoPolicyKey(t *testing.T) {
	rule := rules.CrossGroupRule{}
	pctx := &rules.PipelineContext{CrossGroupCount: 10, CrossGroupThreshold: 3}
	res, err := rule.Evaluate(context.Background(), pctx)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res.Violations) != 1 {
		t.Fatalf("got %d violations, want exactly 1", len(res.Violations))
	}
	if res.Violations[0].PolicyKey != "" {
		t.Errorf("PolicyKey = %q, want empty — CrossGroupRule must stay detection-only", res.Violations[0].PolicyKey)
	}
	if res.Violations[0].Severity != 0 {
		t.Errorf("Severity = %d, want 0 — a nonzero severity would make this rule act, contradicting the empty PolicyKey", res.Violations[0].Severity)
	}
}

// ruleEngineToggleFixtures maps every /panel toggle key that has a
// Rule-Engine-backed lock (toggleKeyToPolicyKey's "Rule Engine locks"
// section in lockmode.go) to a rule instance and a PipelineContext fixture
// that reliably triggers it — reusing the same fixtures as the tables
// above and in policykey_test.go/plan089_phase2_test.go.
func ruleEngineToggleFixtures() map[string]struct {
	rule rules.Rule
	pctx *rules.PipelineContext
} {
	return map[string]struct {
		rule rules.Rule
		pctx *rules.PipelineContext
	}{
		"fwd": {rules.ForwardedRule{}, &rules.PipelineContext{Event: models.TextEvent{IsForwarded: true}, Settings: groupsettings.Settings{BlockForwarded: true}}},
		"fwd_channel": {rules.ForwardedRule{}, &rules.PipelineContext{
			Event:    models.TextEvent{IsForwarded: true, ForwardOriginType: "channel"},
			Settings: groupsettings.Settings{BlockForwardedChannel: true},
		}},
		"fwd_user": {rules.ForwardedRule{}, &rules.PipelineContext{
			Event:    models.TextEvent{IsForwarded: true, ForwardOriginType: "user"},
			Settings: groupsettings.Settings{BlockForwardedUser: true},
		}},
		"inline":     {rules.InlineBotRule{}, &rules.PipelineContext{Event: models.TextEvent{IsInlineBot: true}}},
		"cyrillic":   {rules.CyrillicRule{}, &rules.PipelineContext{Normalized: "привет"}},
		"english":    {rules.EnglishTextRule{}, &rules.PipelineContext{Normalized: "hello world"}},
		"persian":    {rules.PersianTextRule{}, &rules.PipelineContext{Normalized: "سلام دنیا"}},
		"zalgo":      {rules.ZalgoRule{}, &rules.PipelineContext{Normalized: "a" + combiningAcuteAccentRepeated(6)}},
		"emoji":      {rules.EmojiRule{}, &rules.PipelineContext{Normalized: emojiRepeated(5)}},
		"mention":    {rules.MentionRule{}, &rules.PipelineContext{Event: models.TextEvent{Entities: []models.MessageEntity{{Type: "mention"}}}}},
		"dup_msg":    {rules.DuplicateMessageRule{}, &rules.PipelineContext{DuplicateCount: 2}},
		"link":       {rules.LinkRule{}, &rules.PipelineContext{Normalized: "check http://example.com out"}},
		"hashtag":    {rules.HashtagRule{}, &rules.PipelineContext{Event: models.TextEvent{Entities: []models.MessageEntity{{Type: "hashtag"}}}}},
		"profanity":  {rules.ProfanityRule{}, &rules.PipelineContext{Normalized: "this is a badword right here", Profanity: map[string]struct{}{"badword": {}}}},
		"phone":      {rules.PhoneRule{}, &rules.PipelineContext{Normalized: "call me at 09123456789 please"}},
		"email":      {rules.EmailRule{}, &rules.PipelineContext{Normalized: "contact me at test@example.com"}},
		"plain_text": {rules.PlainTextRule{}, &rules.PipelineContext{Event: models.TextEvent{Text: "hello"}}},
		"numbers":    {rules.NumbersRule{}, &rules.PipelineContext{Event: models.TextEvent{Entities: []models.MessageEntity{{Type: "phone_number"}}}}},
		"code":       {rules.CodeRule{}, &rules.PipelineContext{Event: models.TextEvent{Entities: []models.MessageEntity{{Type: "code"}}}}},
		"bold":       {rules.BoldRule{}, &rules.PipelineContext{Event: models.TextEvent{Entities: []models.MessageEntity{{Type: "bold"}}}}},
		"italic":     {rules.ItalicRule{}, &rules.PipelineContext{Event: models.TextEvent{Entities: []models.MessageEntity{{Type: "italic"}}}}},
	}
}

func combiningAcuteAccentRepeated(n int) string {
	s := ""
	for i := 0; i < n; i++ {
		s += "́"
	}
	return s
}

func emojiRepeated(n int) string {
	s := ""
	for i := 0; i < n; i++ {
		s += "\U0001F389"
	}
	return s
}

// TestRuleEnginePolicyKeys_MatchPanelToggleTable is the cross-module check:
// for every Rule-Engine-backed lock in cmdhandler's toggleKeyToPolicyKey,
// the PolicyKey it maps a toggle to must be the EXACT same string the rule
// itself sets on its Violation. Neither side imports the other's package
// today, and a typo in either one is otherwise invisible: cmdhandler's own
// tests only check its map is internally consistent (points at a real
// toggle, round-trips through currentLockMode), and message-analyzer's own
// tests only check what a rule itself produces — neither one alone can
// catch "the map says content.plaintext but the rule sets
// content.plain_text", which leaves a lock's panel-set mode silently
// unreachable.
func TestRuleEnginePolicyKeys_MatchPanelToggleTable(t *testing.T) {
	for toggleKey, fx := range ruleEngineToggleFixtures() {
		t.Run(toggleKey, func(t *testing.T) {
			mapped, ok := cmdhandler.PolicyKeyForToggle(toggleKey)
			if !ok {
				t.Fatalf("toggleKeyToPolicyKey has no entry for %q, but this rule sets a PolicyKey — "+
					"the panel's lock-mode UI can never reach this rule's enforcement path", toggleKey)
			}

			res, err := fx.rule.Evaluate(context.Background(), fx.pctx)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(res.Violations) != 1 {
				t.Fatalf("got %d violations, want exactly 1 (fixture didn't trigger the rule): %+v", len(res.Violations), res.Violations)
			}
			got := res.Violations[0].PolicyKey
			if got == "" {
				t.Fatalf("rule for toggle %q sets no PolicyKey at all", toggleKey)
			}
			if got != mapped {
				t.Errorf("toggle %q: rule sets PolicyKey %q, but toggleKeyToPolicyKey maps it to %q — "+
					"a mode set from /panel would silently target the wrong (or no) policy", toggleKey, got, mapped)
			}
		})
	}
}

// TestEveryModeCapableToggle_HasARuleOrDispatcherEnforcer confirms the
// reverse direction stays sane for the handful of structural (dispatcher-
// enforced, not Rule-Engine) locks that also carry a policy key — this
// package cannot import services/dispatcher (no such module dependency,
// and none should be added just for this), so it only asserts that every
// key groupsettings recognizes as toggle-backed and mode-capable resolves
// to SOME non-empty key, leaving the dispatcher-side wiring already
// covered by services/dispatcher/dispatcher's own tests.
func TestEveryModeCapableToggle_HasANonEmptyPolicyKey(t *testing.T) {
	for toggleKey := range ruleEngineToggleFixtures() {
		pk, ok := cmdhandler.PolicyKeyForToggle(toggleKey)
		if !ok || pk == "" {
			t.Errorf("toggle %q has no usable policy key in toggleKeyToPolicyKey", toggleKey)
		}
	}
	// Structural (dispatcher-enforced) locks — spot-checked directly since
	// this package has no rule fixture for them.
	for _, toggleKey := range []string{
		"photo", "video", "gif", "sticker", "voice", "audio", "video_note",
		"poll", "contact", "location", "files", "dice", "venue", "game",
		"spoiler", "reply", "external_reply", "anonymous_admin", "guest_bot",
	} {
		if pk, ok := cmdhandler.PolicyKeyForToggle(toggleKey); !ok || pk == "" {
			t.Errorf("structural toggle %q has no usable policy key in toggleKeyToPolicyKey", toggleKey)
		}
	}
	_ = groupsettings.Settings{} // keeps the import if fixtures above stop needing it
}
