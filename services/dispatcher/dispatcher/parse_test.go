package dispatcher

import "testing"

func TestParseCommandAcceptsRealWorldLocalizedPhrases(t *testing.T) {
	tests := []struct {
		name     string
		text     string
		wantCmd  string
		wantArgs string
	}{
		{name: "plain group lock", text: "قفل گروه", wantCmd: "lock", wantArgs: "گروه"},
		{name: "slash group lock", text: "/قفل گروه", wantCmd: "lock", wantArgs: "گروه"},
		{name: "named lock", text: "قفل اینلاین", wantCmd: "lock", wantArgs: "اینلاین"},
		{name: "named unlock", text: "باز کردن اینلاین", wantCmd: "unlock", wantArgs: "اینلاین"},
		{name: "group unlock", text: "باز کردن گروه", wantCmd: "unlock", wantArgs: "گروه"},
		{name: "Persian ZWNJ", text: "/پاک‌کردن‌اخطارها", wantCmd: "clearwarns"},
		{name: "Arabic keyboard forms", text: "/تنظيم قوانين متن تازه", wantCmd: "setrules", wantArgs: "متن تازه"},
		{name: "bot mention", text: "/ban@my_bot 123", wantCmd: "ban", wantArgs: "123"},
		{name: "custom alias candidate", text: "/بزن 123", wantCmd: "بزن", wantArgs: "123"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotCmd, gotArgs := parseCommand(tt.text)
			if gotCmd != tt.wantCmd || gotArgs != tt.wantArgs {
				t.Fatalf("parseCommand(%q) = (%q, %q), want (%q, %q)",
					tt.text, gotCmd, gotArgs, tt.wantCmd, tt.wantArgs)
			}
		})
	}
}

func TestParseCommandRejectsLegacyInlineOnOffPhrase(t *testing.T) {
	if cmd, args := parseCommand("اینلاین خاموش"); cmd != "" || args != "" {
		t.Fatalf("legacy inline on/off phrase parsed as command: (%q, %q)", cmd, args)
	}
}

func TestParseCommandFiltersAliasesByGroupLanguage(t *testing.T) {
	if cmd, _ := parseCommandForLanguages("بن", "en", "tr"); cmd != "" {
		t.Fatalf("Persian command accepted in Turkish group: %q", cmd)
	}
	if cmd, _ := parseCommandForLanguages("ban", "en", "tr"); cmd != "ban" {
		t.Fatalf("English fallback command = %q, want ban", cmd)
	}
	if cmd, args := parseCommandForLanguages("قفل اینلاین", "en", "fa"); cmd != "lock" || args != "اینلاین" {
		t.Fatalf("Persian group command = (%q, %q), want (lock, اینلاین)", cmd, args)
	}
}

func TestNormalizeCommandLanguageUsesBaseTag(t *testing.T) {
	for input, want := range map[string]string{"tr-TR": "tr", "fa_IR": "fa", " EN ": "en", "": ""} {
		if got := normalizeCommandLanguage(input); got != want {
			t.Errorf("normalizeCommandLanguage(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestIsCommandCandidateAvoidsSettingsLookupForOrdinaryText(t *testing.T) {
	for _, text := range []string{"سلام دوستان", "اینلاین خاموش", "یک پیام معمولی"} {
		if isCommandCandidate(text) {
			t.Errorf("isCommandCandidate(%q) = true, want false", text)
		}
	}
	for _, text := range []string{"بن", "قفل اینلاین", "/custom"} {
		if !isCommandCandidate(text) {
			t.Errorf("isCommandCandidate(%q) = false, want true", text)
		}
	}
}

func TestParseCommandDoesNotTreatOrdinaryTextAsCommand(t *testing.T) {
	if cmd, args := parseCommand("این یک پیام عادی است"); cmd != "" || args != "" {
		t.Fatalf("ordinary text parsed as command: (%q, %q)", cmd, args)
	}
}

// TestSplitFirstToken pins the tokenizer routeText's unprefixed
// custom-alias fallback relies on (see routeText's own doc comment on the
// live bug this closed 2026-09-05: a bare, unprefixed «/setcommandword»
// alias like «تست‌پینگ» silently never fired — only its "/"-prefixed form
// did — because isCommandCandidate has no way to know about a per-group
// alias and used to gate this whole path out before it ever reached
// commands.ResolveForGroupLanguages). The redis-backed resolution itself
// can't be unit-tested from this package (no fake *redisstore.Store — see
// blacklist_test.go's own documented boundary); it was verified live
// against the real fleet instead.
func TestSplitFirstToken(t *testing.T) {
	tests := []struct {
		text      string
		wantFirst string
		wantRest  string
	}{
		{"تست‌پینگ", "تست‌پینگ", ""},
		{"تست‌پینگ 123", "تست‌پینگ", "123"},
		{"تست‌پینگ   دلیل هم اینجاست", "تست‌پینگ", "دلیل هم اینجاست"},
		{"", "", ""},
	}
	for _, tt := range tests {
		first, rest := splitFirstToken(tt.text)
		if first != tt.wantFirst || rest != tt.wantRest {
			t.Errorf("splitFirstToken(%q) = (%q, %q), want (%q, %q)", tt.text, first, rest, tt.wantFirst, tt.wantRest)
		}
	}
}
