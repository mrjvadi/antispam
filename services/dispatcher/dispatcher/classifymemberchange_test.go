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
			got := classifyMemberChange(c.old, c.new, c.isBot, c.isMyChatM, false)
			if got != c.want {
				t.Errorf("classifyMemberChange(%q, %q) = %q, want %q", c.old, c.new, got, c.want)
			}
		})
	}
}

// TestClassifyMemberChange_MuteVsJoinDisambiguation pins the exact bug found
// 2026-08-28: Telegram reports the identical (old_status, new_status) pair
// — "left"/"kicked" → "restricted" — both when a genuine new member lands
// directly in restricted status (a group with restrictive default
// permissions, or a join-request flow) and when action-worker mutes a user
// Telegram currently doesn't consider a member (e.g. banned earlier, then
// unbanned but not yet rejoined). Live repro: reply-muting such a user
// ("سکوت") fired the group's welcome message, because the resulting
// left→restricted transition matched the "join" case before the later
// "restricted" case ever got a chance.
//
// selfInflictedRestrict is the caller-supplied signal (routeChatMember,
// backed by shared/redisstore.MarkSelfInflictedRestrict/
// ConsumeSelfInflictedRestrictMarker) that disambiguates the two: true only
// when action-worker left a marker moments before this exact mute.
func TestClassifyMemberChange_MuteVsJoinDisambiguation(t *testing.T) {
	cases := []struct {
		name                  string
		old, new              string
		selfInflictedRestrict bool
		want                  string
	}{
		{
			name:                  "self-inflicted mute of a left user must NOT classify as join",
			old:                   "left",
			new:                   "restricted",
			selfInflictedRestrict: true,
			want:                  "restricted",
		},
		{
			name:                  "self-inflicted mute of a kicked-then-unbanned user must NOT classify as join",
			old:                   "kicked",
			new:                   "restricted",
			selfInflictedRestrict: true,
			want:                  "restricted",
		},
		{
			name:                  "genuine new member landing directly in restricted status is still a join",
			old:                   "left",
			new:                   "restricted",
			selfInflictedRestrict: false,
			want:                  "join",
		},
		{
			name:                  "genuine new member from kicked-record (rejoin) landing restricted is still a join",
			old:                   "kicked",
			new:                   "restricted",
			selfInflictedRestrict: false,
			want:                  "join",
		},
		{
			name:                  "an unrelated member already in the group being restricted is unaffected by the flag",
			old:                   "member",
			new:                   "restricted",
			selfInflictedRestrict: true, // marker present but this transition isn't the ambiguous one
			want:                  "restricted",
		},
		{
			name:                  "a plain left->member join is unaffected by the flag",
			old:                   "left",
			new:                   "member",
			selfInflictedRestrict: true, // marker present but new status isn't "restricted"
			want:                  "join",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := classifyMemberChange(c.old, c.new, false, false, c.selfInflictedRestrict)
			if got != c.want {
				t.Errorf("classifyMemberChange(%q, %q, selfInflictedRestrict=%v) = %q, want %q",
					c.old, c.new, c.selfInflictedRestrict, got, c.want)
			}
		})
	}
}
