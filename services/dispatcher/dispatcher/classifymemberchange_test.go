package dispatcher

import "testing"

// classifymemberchange_test.go covers plan 074's fix to
// classifyMemberChange: transitions into/out of "creator" status
// (ownership transfer, or the bot first learning of an existing owner)
// were previously matched by no case at all and silently dropped —
// group creators were never even recorded as admins.
func TestClassifyMemberChange_CreatorTransitions(t *testing.T) {
	cases := []struct {
		name             string
		old, new         string
		isBot, isMyChatM bool
		want             string
	}{
		{"ownership transfer to creator", "administrator", "creator", false, false, "promoted"},
		{"join directly as creator (bot learns of existing owner)", "left", "creator", false, false, "promoted"},
		{"kicked-state user somehow reported as creator", "kicked", "creator", false, false, "promoted"},
		{"former creator demoted to administrator", "creator", "administrator", false, false, "promoted"},
		{"creator to creator is not a transition", "creator", "creator", false, false, ""},
		// A bot can never itself be "creator" — no bot_promoted-style
		// branch exists for these cases, but classifyMemberChange doesn't
		// need to special-case isBot here since Telegram would never
		// actually report a bot as creator; documented via this still
		// returning "promoted" (harmless — a bot is never looked up in
		// group_admins by user_id in a way that matters).
		{"regular promotion unaffected", "member", "administrator", false, false, "promoted"},
		{"regular demotion unaffected", "administrator", "member", false, false, "demoted"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := classifyMemberChange(c.old, c.new, c.isBot, c.isMyChatM)
			if got != c.want {
				t.Errorf("classifyMemberChange(%q, %q) = %q, want %q", c.old, c.new, got, c.want)
			}
		})
	}
}
