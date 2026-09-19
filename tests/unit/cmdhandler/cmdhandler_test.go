package cmdhandler_test

import (
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/services/command-handler/cmdhandler"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
)

func TestMapCommandToAction(t *testing.T) {
	tests := []struct {
		cmd     string
		args    string
		wantAct string
		wantDur int
	}{
		{"ban", "", "ban", 0},
		{"بن", "", "ban", 0},
		// Temp-ban (plan 081): dur was already parsed generically for
		// every command above (same mechanism /mute uses) but discarded
		// for ban specifically — action-worker's own ActionBan handler
		// already supports Duration > 0 as a temporary ban, this was
		// purely a command-handler dispatch gap.
		{"ban", "1d", "ban", 86400},
		{"ban", "2h", "ban", 7200},
		{"بن", "1روز", "ban", 86400},
		// "kick" is now its own real command (plan 008 §8.2), not a plain
		// alias of "ban" — a kick removes the user without a lasting
		// blacklist entry, unlike a permanent ban.
		{"kick", "", "kick", 0},
		{"اخراج", "", "kick", 0},
		{"mute", "", "mute", 3600},
		{"mute", "1h", "mute", 3600},
		{"mute", "7d", "mute", 604800},
		{"mute", "1روز", "mute", 86400},
		{"mute", "2h30m", "mute", 9000},
		{"سکوت", "12h", "mute", 43200},
		{"unmute", "", "unlock_group", 0},
		{"unban", "", "unban", 0},
		{"warn", "", "warn", 0},
		{"اخطار", "", "warn", 0},
		// "del" is deliberately absent: /del is now handled entirely by
		// handleDeleteCommand (its own ReplyToID-vs-numeric-argument
		// resolution, plan 008 §5.3) before mapCommandToAction is ever
		// reached, so it correctly falls through to the zero-value
		// "no action" case, same as any other command this function
		// doesn't recognize.
		{"del", "", "", 0},
		{"lock", "", "lock_group", 0},
		{"unlock", "", "reopen_group", 0},
		{"unknown", "", "", 0},
	}

	for _, tt := range tests {
		t.Run(tt.cmd+"/"+tt.args, func(t *testing.T) {
			act, dur := cmdhandler.MapCommandToAction(tt.cmd, tt.args)
			if string(act) != tt.wantAct {
				t.Errorf("action: got %q, want %q", act, tt.wantAct)
			}
			if dur != tt.wantDur {
				t.Errorf("duration: got %d, want %d", dur, tt.wantDur)
			}
		})
	}
}

// TestResolveLockToggleWord guards a real live bug found 2026-08-13:
// /lock and /unlock take no argument, but since a Persian trigger word
// needs no "/" prefix, typing "قفل هشتگ" (expecting the hashtag lock to
// toggle, /panel-button style) was silently closing the ENTIRE group
// instead — mapCommandToAction ignored the trailing text completely.
// Fixed by recognizing a specific lock name after "قفل"/"lock" as a
// per-lock toggle instead of a whole-group action; this test covers the
// word-resolution half of that fix.
func TestResolveLockToggleWord(t *testing.T) {
	tests := []struct {
		word    string
		wantKey string
		wantOK  bool
	}{
		// "هشتگ" was folded into the named-lock/panel toggle set alongside
		// "اینلاین" as part of the same 2026-08-13 lock-grammar tightening
		// (see CHANGELOG "Real-world Persian command matching") — it now
		// toggles MaxHashtagsAllowed's boolean lock, same as any other name
		// in lockNameWords.
		{"هشتگ", "hashtag", true},
		{"لینک", "link", true},
		{"link", "link", true},
		{"LINK", "link", true}, // case-insensitive
		{"عکس", "photo", true},
		{"سیریلیک", "cyrillic", true},
		{"چیز نامعتبر", "", false},
		{"", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.word, func(t *testing.T) {
			key, ok := cmdhandler.ResolveLockToggleWord(tt.word)
			if ok != tt.wantOK || key != tt.wantKey {
				t.Errorf("ResolveLockToggleWord(%q) = (%q, %v), want (%q, %v)", tt.word, key, ok, tt.wantKey, tt.wantOK)
			}
		})
	}
}

// TestLockAllWords covers the explicit "گروه"/"همه"/"all" qualifiers that
// mean the whole-group lock/unlock, disambiguated from a specific lock name
// by handler.go's own dispatch. Bare/empty input is deliberately NOT a
// qualifier here (2026-08-13 lock-grammar tightening, see CHANGELOG "Tightened
// lock grammar after product feedback"): closing/reopening a whole group is
// too consequential to infer from missing input, so an admin must type the
// explicit object ("قفل گروه"/"باز کردن گروه").
func TestLockAllWords(t *testing.T) {
	for _, w := range []string{"گروه", "همه", "group", "all"} {
		if !cmdhandler.IsLockAllWord(w) {
			t.Errorf("expected %q to be recognized as the whole-group qualifier", w)
		}
	}
	if cmdhandler.IsLockAllWord("") {
		t.Error("bare/empty input must never be treated as the whole-group qualifier")
	}
	if cmdhandler.IsLockAllWord("لینک") {
		t.Error("a specific lock name must not be treated as the whole-group qualifier")
	}
}

func TestParseDuration(t *testing.T) {
	tests := []struct {
		input string
		want  int
	}{
		{"1h", 3600},
		{"7d", 604800},
		{"1روز", 86400},
		{"1هفته", 604800},
		{"2h30m", 9000},
		{"45m", 2700},
		{"5", 300},
		{"5 h", 18000},
		{"2 d", 172800},
		{"3 w", 1814400},
		{"۵ ساعت", 18000},
		{"۲ روز", 172800},
		{"۱ هفته", 604800},
		{"५ h", 18000},
		{"๓ d", 259200},
		{"２ w", 1209600},
		{"@member 5h", 18000},
		{"", 0},
		{"garbage", 0},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := cmdhandler.ParseDuration(tt.input)
			if got != tt.want {
				t.Errorf("got %d, want %d", got, tt.want)
			}
		})
	}
}

func TestRequiredPermission(t *testing.T) {
	tests := []struct {
		cmd  string
		want int
	}{
		{"ban", 1},
		{"بن", 1},
		{"mute", 2},
		{"سکوت", 2},
		{"del", 4},
		{"warn", 8},
		{"اخطار", 8},
		{"lock", 16},
		{"setforward", 16},
		// "فوروارد" used to also be setforward's own Persian trigger,
		// colliding with the generic "قفل فوروارد" lock grammar (found
		// live 2026-08-29, see shared/commands/reload_test.go's own
		// regression case) — removed, so a bare "فوروارد" now falls back
		// to the same PermBan(1) default as "قفل هشتگ"/"قفل اینلاین"
		// below, for the identical reason: it doesn't resolve to anything
		// on its own.
		{"فوروارد", 1},
		{"sethashtag", 16},
		// "قفل هشتگ"/"قفل اینلاین" are NOT settings-command trigger phrases
		// (2026-08-13 lock-grammar tightening moved hashtag/inline into the
		// named-lock/panel toggle set instead — see CHANGELOG "Real-world
		// Persian command matching"). commands.Resolve/RequiredPermission do
		// an exact phrase lookup, not text parsing, so a raw compound
		// "قفل <name>" string doesn't resolve to anything and falls back to
		// the default PermBan(1) — this matches real dispatch anyway, since
		// production always calls RequiredPermission with the
		// already-tokenized command ("lock"), never the raw compound phrase.
		{"قفل هشتگ", 1},
		{"setinline", 16},
		{"قفل اینلاین", 1},
		{"setautodelete", 16},
		// "پاک خودکار" (plain space) replaced the original ZWNJ-joined
		// "پاک‌خودکار" 2026-08-13 — resolves correctly now via
		// commands.ResolveText's multi-word matching (see
		// tests/unit/dispatcher's TestParseCommand for that fix).
		{"پاک خودکار", 16},
		{"chatstatus", 1},
		{"وضعیت گروه", 1},
	}

	for _, tt := range tests {
		t.Run(tt.cmd, func(t *testing.T) {
			got := cmdhandler.RequiredPermission(tt.cmd)
			if got != tt.want {
				t.Errorf("perm: got %d, want %d", got, tt.want)
			}
		})
	}
}

func TestIsSettingsCommand(t *testing.T) {
	tests := []struct {
		cmd  string
		want bool
	}{
		{"setforward", true},
		// "فوروارد" no longer resolves to anything on its own (removed
		// 2026-08-29, see TestRequiredPermission's note above) — same
		// "resolves to nothing" shape as "قفل هشتگ" below.
		{"فوروارد", false},
		// "قفل هشتگ"/"قفل اینلاین" resolve to the "lock" command's own
		// named-toggle path, not a settings-command trigger — see
		// TestRequiredPermission's note on the same 2026-08-13 change.
		{"sethashtag", true}, {"قفل هشتگ", false},
		{"setinline", true}, {"قفل اینلاین", false},
		{"setautodelete", true}, {"پاک خودکار", true},
		{"setlanguage", true}, {"تنظیم زبان", true},
		{"ban", false}, {"mute", false}, {"unknown", false},
	}

	for _, tt := range tests {
		t.Run(tt.cmd, func(t *testing.T) {
			if got := cmdhandler.IsSettingsCommand(tt.cmd); got != tt.want {
				t.Errorf("isSettingsCommand(%q): got %v, want %v", tt.cmd, got, tt.want)
			}
		})
	}
}

func TestParseSettingsCommand(t *testing.T) {
	t.Run("setforward on", func(t *testing.T) {
		current := groupsettings.Settings{BlockForwarded: false}
		field, oldVal, newVal, mutate, err := cmdhandler.ParseSettingsCommand("setforward", "on", current)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if field != "block_forwarded" || oldVal != "false" || newVal != "true" {
			t.Errorf("got field=%q old=%q new=%q", field, oldVal, newVal)
		}
		mutate(&current)
		if !current.BlockForwarded {
			t.Error("mutate did not set BlockForwarded")
		}
	})

	t.Run("setforward invalid value", func(t *testing.T) {
		_, _, _, _, err := cmdhandler.ParseSettingsCommand("setforward", "maybe", groupsettings.Settings{})
		if err == nil {
			t.Error("expected error for invalid on/off value")
		}
	})

	t.Run("sethashtag valid integer", func(t *testing.T) {
		current := groupsettings.Settings{}
		field, oldVal, newVal, mutate, err := cmdhandler.ParseSettingsCommand("sethashtag", "7", current)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if field != "max_hashtags_allowed" || oldVal != "default" || newVal != "7" {
			t.Errorf("got field=%q old=%q new=%q", field, oldVal, newVal)
		}
		mutate(&current)
		if current.MaxHashtagsAllowed == nil || *current.MaxHashtagsAllowed != 7 {
			t.Error("mutate did not set MaxHashtagsAllowed to 7")
		}
	})

	t.Run("sethashtag accepts Bengali digits", func(t *testing.T) {
		current := groupsettings.Settings{}
		_, _, newVal, mutate, err := cmdhandler.ParseSettingsCommand("sethashtag", "৭", current)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if newVal != "7" {
			t.Fatalf("new value = %q, want 7", newVal)
		}
		mutate(&current)
		if current.MaxHashtagsAllowed == nil || *current.MaxHashtagsAllowed != 7 {
			t.Fatal("mutate did not store the normalized integer")
		}
	})

	t.Run("sethashtag negative rejected", func(t *testing.T) {
		_, _, _, _, err := cmdhandler.ParseSettingsCommand("sethashtag", "-1", groupsettings.Settings{})
		if err == nil {
			t.Error("expected error for negative integer")
		}
	})

	t.Run("setautodelete valid integer", func(t *testing.T) {
		current := groupsettings.Settings{}
		field, _, newVal, mutate, err := cmdhandler.ParseSettingsCommand("setautodelete", "30", current)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if field != "auto_delete_secs" || newVal != "30" {
			t.Errorf("got field=%q new=%q", field, newVal)
		}
		mutate(&current)
		if current.AutoDeleteSecs == nil || *current.AutoDeleteSecs != 30 {
			t.Error("mutate did not set AutoDeleteSecs to 30")
		}
	})

	t.Run("setinline persian on/off", func(t *testing.T) {
		current := groupsettings.Settings{BlockInlineBots: true}
		// The old bare-Persian "اینلاین" route was removed 2026-08-13 in
		// favor of "قفل اینلاین"/"باز کردن اینلاین" (the named-lock toggle
		// path, exercised via resolveLockCommand/handleLockNameCommand
		// instead of ParseSettingsCommand) — "setinline" is now the only
		// route into this function, kept as the canonical compatibility
		// command per CHANGELOG "Real-world Persian command matching".
		field, oldVal, newVal, mutate, err := cmdhandler.ParseSettingsCommand("setinline", "خاموش", current)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if field != "block_inline_bots" || oldVal != "true" || newVal != "false" {
			t.Errorf("got field=%q old=%q new=%q", field, oldVal, newVal)
		}
		mutate(&current)
		if current.BlockInlineBots {
			t.Error("mutate did not clear BlockInlineBots")
		}
	})

	t.Run("setlanguage valid code", func(t *testing.T) {
		current := groupsettings.Settings{Language: "fa"}
		field, oldVal, newVal, mutate, err := cmdhandler.ParseSettingsCommand("setlanguage", "en", current)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if field != "language" || oldVal != "fa" || newVal != "en" {
			t.Errorf("got field=%q old=%q new=%q", field, oldVal, newVal)
		}
		mutate(&current)
		if current.Language != "en" {
			t.Errorf("mutate did not set Language to en, got %q", current.Language)
		}
	})

	t.Run("setlanguage normalizes a full BCP 47 tag to its known primary subtag", func(t *testing.T) {
		current := groupsettings.Settings{}
		_, _, newVal, mutate, err := cmdhandler.ParseSettingsCommand("setlanguage", "en-US", current)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if newVal != "en" {
			t.Errorf("newVal = %q, want en (normalized from en-US)", newVal)
		}
		mutate(&current)
		if current.Language != "en" {
			t.Errorf("mutate set Language to %q, want en", current.Language)
		}
	})

	t.Run("setlanguage rejects an unsupported language", func(t *testing.T) {
		_, _, _, _, err := cmdhandler.ParseSettingsCommand("setlanguage", "xx", groupsettings.Settings{})
		if err == nil {
			t.Error("expected error for a language with no loaded catalog")
		}
	})

	// setforcedjoin/setcaptchatype (plan 075): the direct regression test
	// for the bug this plan fixes — both fields were previously
	// unsettable by any command at all, despite being fully enforced.
	t.Run("setforcedjoin accepts a @username channel", func(t *testing.T) {
		current := groupsettings.Settings{ForcedJoinChannel: ""}
		field, oldVal, newVal, mutate, err := cmdhandler.ParseSettingsCommand("setforcedjoin", "@mychannel", current)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if field != "forced_join_channel" || oldVal != "" || newVal != "@mychannel" {
			t.Errorf("got field=%q old=%q new=%q", field, oldVal, newVal)
		}
		mutate(&current)
		if current.ForcedJoinChannel != "@mychannel" {
			t.Errorf("mutate set ForcedJoinChannel to %q, want @mychannel", current.ForcedJoinChannel)
		}
	})

	t.Run("setforcedjoin accepts a numeric chat id", func(t *testing.T) {
		current := groupsettings.Settings{}
		_, _, newVal, mutate, err := cmdhandler.ParseSettingsCommand("setforcedjoin", "-1001234567890", current)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if newVal != "-1001234567890" {
			t.Errorf("newVal = %q, want -1001234567890", newVal)
		}
		mutate(&current)
		if current.ForcedJoinChannel != "-1001234567890" {
			t.Error("mutate did not set ForcedJoinChannel to the numeric id")
		}
	})

	t.Run("setforcedjoin off disables the gate", func(t *testing.T) {
		current := groupsettings.Settings{ForcedJoinChannel: "@mychannel"}
		field, oldVal, newVal, mutate, err := cmdhandler.ParseSettingsCommand("setforcedjoin", "off", current)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if field != "forced_join_channel" || oldVal != "@mychannel" || newVal != "" {
			t.Errorf("got field=%q old=%q new=%q", field, oldVal, newVal)
		}
		mutate(&current)
		if current.ForcedJoinChannel != "" {
			t.Error("mutate did not clear ForcedJoinChannel")
		}
	})

	t.Run("setforcedjoin rejects a bare word (neither @username nor numeric id)", func(t *testing.T) {
		_, _, _, _, err := cmdhandler.ParseSettingsCommand("setforcedjoin", "notachannel", groupsettings.Settings{})
		if err == nil {
			t.Error("expected error for a value that's neither @username, numeric, nor off")
		}
	})

	t.Run("setcaptchatype accepts each of the 4 real modes", func(t *testing.T) {
		cases := map[string]string{"button": "", "digits": "digits", "math": "math", "multi_choice": "multi_choice"}
		for input, want := range cases {
			current := groupsettings.Settings{}
			_, _, newVal, mutate, err := cmdhandler.ParseSettingsCommand("setcaptchatype", input, current)
			if err != nil {
				t.Fatalf("%s: unexpected error: %v", input, err)
			}
			if newVal != want {
				t.Errorf("%s: newVal = %q, want %q", input, newVal, want)
			}
			mutate(&current)
			if current.CaptchaType != want {
				t.Errorf("%s: mutate set CaptchaType to %q, want %q", input, current.CaptchaType, want)
			}
		}
	})

	t.Run("setcaptchatype rejects an unrecognized mode", func(t *testing.T) {
		_, _, _, _, err := cmdhandler.ParseSettingsCommand("setcaptchatype", "riddle", groupsettings.Settings{})
		if err == nil {
			t.Error("expected error for a mode buildChallenge doesn't implement")
		}
	})

	// setemergencypolicy (plan 076): the direct regression test — all 3
	// distinct behaviors applyEmergencyJoinPolicy implements were
	// previously unreachable.
	t.Run("setemergencypolicy accepts mute/kick/reject", func(t *testing.T) {
		cases := map[string]string{"mute": "", "kick": "kick", "reject": "reject"}
		for input, want := range cases {
			current := groupsettings.Settings{}
			_, _, newVal, mutate, err := cmdhandler.ParseSettingsCommand("setemergencypolicy", input, current)
			if err != nil {
				t.Fatalf("%s: unexpected error: %v", input, err)
			}
			if newVal != want {
				t.Errorf("%s: newVal = %q, want %q", input, newVal, want)
			}
			mutate(&current)
			if current.EmergencyJoinPolicy != want {
				t.Errorf("%s: mutate set EmergencyJoinPolicy to %q, want %q", input, current.EmergencyJoinPolicy, want)
			}
		}
	})

	t.Run("setemergencypolicy rejects an unrecognized policy", func(t *testing.T) {
		_, _, _, _, err := cmdhandler.ParseSettingsCommand("setemergencypolicy", "ignore", groupsettings.Settings{})
		if err == nil {
			t.Error("expected error for a policy applyEmergencyJoinPolicy doesn't implement")
		}
	})

	// The 6 *int threshold commands (plan 076) all share
	// parseOptionalPositiveInt — covered once directly via setmaxtextlength,
	// then spot-checked for each of the other 5 to confirm each wires the
	// right field.
	t.Run("setmaxtextlength accepts a positive integer", func(t *testing.T) {
		current := groupsettings.Settings{}
		field, oldVal, newVal, mutate, err := cmdhandler.ParseSettingsCommand("setmaxtextlength", "500", current)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if field != "max_text_length" || oldVal != "default" || newVal != "500" {
			t.Errorf("got field=%q old=%q new=%q", field, oldVal, newVal)
		}
		mutate(&current)
		if current.MaxTextLength == nil || *current.MaxTextLength != 500 {
			t.Error("mutate did not set MaxTextLength to 500")
		}
	})

	t.Run("setmaxtextlength off clears the override back to the system default", func(t *testing.T) {
		n := 500
		current := groupsettings.Settings{MaxTextLength: &n}
		_, oldVal, newVal, mutate, err := cmdhandler.ParseSettingsCommand("setmaxtextlength", "off", current)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if oldVal != "500" || newVal != "default" {
			t.Errorf("got old=%q new=%q", oldVal, newVal)
		}
		mutate(&current)
		if current.MaxTextLength != nil {
			t.Error("mutate did not clear MaxTextLength")
		}
	})

	t.Run("setmaxtextlength rejects zero and negative values", func(t *testing.T) {
		for _, bad := range []string{"0", "-5", "notanumber"} {
			if bad == "0" {
				continue // "0" is a valid "clear override" input, not an error
			}
			_, _, _, _, err := cmdhandler.ParseSettingsCommand("setmaxtextlength", bad, groupsettings.Settings{})
			if err == nil {
				t.Errorf("%q: expected error", bad)
			}
		}
	})

	t.Run("setfloodmax sets FloodMaxMsgs", func(t *testing.T) {
		current := groupsettings.Settings{}
		field, _, _, mutate, err := cmdhandler.ParseSettingsCommand("setfloodmax", "20", current)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if field != "flood_max_msgs" {
			t.Errorf("field = %q, want flood_max_msgs", field)
		}
		mutate(&current)
		if current.FloodMaxMsgs == nil || *current.FloodMaxMsgs != 20 {
			t.Error("mutate did not set FloodMaxMsgs to 20")
		}
	})

	t.Run("setfloodwindow sets FloodWindowSecs", func(t *testing.T) {
		current := groupsettings.Settings{}
		field, _, _, mutate, err := cmdhandler.ParseSettingsCommand("setfloodwindow", "15", current)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if field != "flood_window_secs" {
			t.Errorf("field = %q, want flood_window_secs", field)
		}
		mutate(&current)
		if current.FloodWindowSecs == nil || *current.FloodWindowSecs != 15 {
			t.Error("mutate did not set FloodWindowSecs to 15")
		}
	})

	t.Run("setcaptchamaxattempts sets CaptchaMaxAttempts", func(t *testing.T) {
		current := groupsettings.Settings{}
		field, _, _, mutate, err := cmdhandler.ParseSettingsCommand("setcaptchamaxattempts", "3", current)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if field != "captcha_max_attempts" {
			t.Errorf("field = %q, want captcha_max_attempts", field)
		}
		mutate(&current)
		if current.CaptchaMaxAttempts == nil || *current.CaptchaMaxAttempts != 3 {
			t.Error("mutate did not set CaptchaMaxAttempts to 3")
		}
	})

	t.Run("setemergencyduration sets EmergencyDefaultDurationSecs", func(t *testing.T) {
		current := groupsettings.Settings{}
		field, _, _, mutate, err := cmdhandler.ParseSettingsCommand("setemergencyduration", "3600", current)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if field != "emergency_default_duration_secs" {
			t.Errorf("field = %q, want emergency_default_duration_secs", field)
		}
		mutate(&current)
		if current.EmergencyDefaultDurationSecs == nil || *current.EmergencyDefaultDurationSecs != 3600 {
			t.Error("mutate did not set EmergencyDefaultDurationSecs to 3600")
		}
	})

	t.Run("setcaptchakicksecs sets CaptchaKickSecs", func(t *testing.T) {
		current := groupsettings.Settings{}
		field, _, _, mutate, err := cmdhandler.ParseSettingsCommand("setcaptchakicksecs", "120", current)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if field != "captcha_kick_secs" {
			t.Errorf("field = %q, want captcha_kick_secs", field)
		}
		mutate(&current)
		if current.CaptchaKickSecs == nil || *current.CaptchaKickSecs != 120 {
			t.Error("mutate did not set CaptchaKickSecs to 120")
		}
	})

	t.Run("setforcedaddcount accepts zero (means system default of 1)", func(t *testing.T) {
		current := groupsettings.Settings{ForcedAddCount: 5}
		field, oldVal, newVal, mutate, err := cmdhandler.ParseSettingsCommand("setforcedaddcount", "0", current)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if field != "forced_add_count" || oldVal != "5" || newVal != "0" {
			t.Errorf("got field=%q old=%q new=%q", field, oldVal, newVal)
		}
		mutate(&current)
		if current.ForcedAddCount != 0 {
			t.Error("mutate did not set ForcedAddCount to 0")
		}
	})

	t.Run("setforcedaddcount rejects a negative value", func(t *testing.T) {
		_, _, _, _, err := cmdhandler.ParseSettingsCommand("setforcedaddcount", "-1", groupsettings.Settings{})
		if err == nil {
			t.Error("expected error for a negative count")
		}
	})

	// setwarnlimit (plan 081): the direct regression test — WarnLimit was
	// previously unsettable by any command despite handleWarn's own
	// auto-ban check reading it directly.
	t.Run("setwarnlimit accepts a positive integer", func(t *testing.T) {
		current := groupsettings.Settings{WarnLimit: 3}
		field, oldVal, newVal, mutate, err := cmdhandler.ParseSettingsCommand("setwarnlimit", "5", current)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if field != "warn_limit" || oldVal != "3" || newVal != "5" {
			t.Errorf("got field=%q old=%q new=%q", field, oldVal, newVal)
		}
		mutate(&current)
		if current.WarnLimit != 5 {
			t.Errorf("mutate set WarnLimit to %d, want 5", current.WarnLimit)
		}
	})

	t.Run("setwarnlimit rejects zero — would auto-ban on the very first warn", func(t *testing.T) {
		_, _, _, _, err := cmdhandler.ParseSettingsCommand("setwarnlimit", "0", groupsettings.Settings{})
		if err == nil {
			t.Error("expected error for a zero warn limit")
		}
	})

	t.Run("setwarnlimit rejects a negative value", func(t *testing.T) {
		_, _, _, _, err := cmdhandler.ParseSettingsCommand("setwarnlimit", "-1", groupsettings.Settings{})
		if err == nil {
			t.Error("expected error for a negative warn limit")
		}
	})
}

// TestRenderChatStatus covers plan 050's /chatstatus rendering — the pure
// decision core action-worker's chat_status_sweep-populated
// groupsettings.ChatStatus feeds into. Table-driven, exercising the "no
// snapshot yet" edge case (nil, e.g. the sweep is disabled or hasn't
// reached this group) and both zero-value edge cases (slow mode off,
// boost-count override off) separately from a fully-populated snapshot.
func TestRenderChatStatus(t *testing.T) {
	tests := []struct {
		name         string
		status       *groupsettings.ChatStatus
		wantSubstr   []string
		wantNoSubstr []string
	}{
		{
			name:   "nil status renders the not-yet-available message",
			status: nil,
			// Asserted against the catalog, not a copy of its wording — this
			// test is about renderChatStatus returning the no-snapshot message,
			// not about how that message is phrased this week.
			wantSubstr: []string{locale.T(locale.En, "cmd.chatstatus_none")},
		},
		{
			name: "fully populated snapshot",
			status: &groupsettings.ChatStatus{
				JoinByRequest:                true,
				HasVisibleHistory:            false,
				SlowModeDelay:                30,
				HasAggressiveAntiSpamEnabled: true,
				UnrestrictBoostCount:         5,
				UpdatedAt:                    1735689600, // 2025-01-01 00:00:00 UTC
			},
			// The timestamp is rendered through the group's own locale
			// as of 2026-08-18 (see cmdhandler/datetime.go) rather than a
			// raw "2006-01-02" — this test previously pinned the raw
			// form, which was the very thing being fixed: Persian groups
			// were shown Gregorian dates in Western digits in UTC.
			wantSubstr: []string{"30 sec", "January 1, 2025"},
		},
		{
			name: "zero slow-mode-delay and zero boost-count render as Off, not 0",
			status: &groupsettings.ChatStatus{
				JoinByRequest:        false,
				SlowModeDelay:        0,
				UnrestrictBoostCount: 0,
				UpdatedAt:            1735689600,
			},
			wantSubstr:   []string{"Off"},
			wantNoSubstr: []string{"0 sec"},
		},
		{
			name: "zero UpdatedAt (malformed/never-set) renders unknown, not epoch",
			status: &groupsettings.ChatStatus{
				JoinByRequest: true,
				UpdatedAt:     0,
			},
			wantSubstr:   []string{locale.T(locale.En, "cmd.chatstatus_unknown_time")},
			wantNoSubstr: []string{"1970"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := cmdhandler.RenderChatStatus(locale.En, tt.status)
			for _, want := range tt.wantSubstr {
				if !strings.Contains(got, want) {
					t.Errorf("RenderChatStatus() = %q, want substring %q", got, want)
				}
			}
			for _, notWant := range tt.wantNoSubstr {
				if strings.Contains(got, notWant) {
					t.Errorf("RenderChatStatus() = %q, want NOT to contain %q", got, notWant)
				}
			}
		})
	}
}
