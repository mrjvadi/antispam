package redact

import (
	"strings"
	"testing"
)

func TestNormalizeInvisible_StripsZeroWidthAndBOM(t *testing.T) {
	// \u escapes, not literal invisible characters, so the test source
	// itself stays unambiguous (a literal BOM/zero-width character
	// embedded in a Go source string is fragile to editors/tools silently
	// mangling it, and a literal BOM is rejected by the Go parser outright
	// when it appears mid-file).
	in := "spam\u200bword\u200cwith\u200djunk\ufeffhere\u00ad."
	got := NormalizeInvisible(in)
	if strings.ContainsAny(got, "\u200b\u200c\u200d\ufeff\u00ad") {
		t.Errorf("NormalizeInvisible left an invisible char in %q", got)
	}
	if got != "spamwordwithjunkhere." {
		t.Errorf("NormalizeInvisible = %q, want %q", got, "spamwordwithjunkhere.")
	}
}

func TestTelegramInvites_Redacted(t *testing.T) {
	cases := []string{
		"join us at https://t.me/joinchat/AbCdEf123",
		"t.me/+AbCdEf123",
		"https://telegram.me/joinchat/xyz",
	}
	for _, c := range cases {
		got := TelegramInvites(c)
		if !strings.Contains(got, "<TG_INVITE>") {
			t.Errorf("TelegramInvites(%q) = %q, want it to contain <TG_INVITE>", c, got)
		}
	}
}

func TestURLs_RedactedWithSchemeOnly(t *testing.T) {
	got := URLs("check https://evil.example.com/path?x=1 now")
	if !strings.Contains(got, "<URL:https>") {
		t.Errorf("URLs output = %q, want it to contain <URL:https>", got)
	}
	if strings.Contains(got, "evil.example.com") {
		t.Errorf("URLs output = %q, must not contain the original domain", got)
	}
}

func TestURLs_SchemelessDomainNotMatched(t *testing.T) {
	// Documented limitation: bare domains with no scheme are not detected
	// — this proves the limitation is real, not accidental.
	in := "visit example.com for info"
	if got := URLs(in); got != in {
		t.Errorf("URLs modified a schemeless domain mention: %q -> %q", in, got)
	}
}

func TestContacts_EmailRedacted(t *testing.T) {
	got := Contacts("contact me at foo.bar@example.com please")
	if !strings.Contains(got, "<EMAIL>") {
		t.Errorf("Contacts output = %q, want <EMAIL>", got)
	}
	if strings.Contains(got, "foo.bar@example.com") {
		t.Errorf("Contacts output = %q, must not contain the original email", got)
	}
}

func TestContacts_CardLikeRedacted(t *testing.T) {
	got := Contacts("card: 4111 1111 1111 1111 exp 12/26")
	if !strings.Contains(got, "<CARD>") {
		t.Errorf("Contacts output = %q, want <CARD>", got)
	}
}

func TestContacts_PhoneRedacted(t *testing.T) {
	got := Contacts("call me at +1-555-123-4567 tonight")
	if !strings.Contains(got, "<PHONE>") {
		t.Errorf("Contacts output = %q, want <PHONE>", got)
	}
}

func TestUsernames_Redacted(t *testing.T) {
	got := Usernames("ping @admin_user2 about this")
	if !strings.Contains(got, "<USERNAME>") {
		t.Errorf("Usernames output = %q, want <USERNAME>", got)
	}
	if strings.Contains(got, "@admin_user2") {
		t.Errorf("Usernames output = %q, must not contain the original handle", got)
	}
}

func TestLongNumbers_Redacted(t *testing.T) {
	got := LongNumbers("tracking id 8839201773 arrived")
	if !strings.Contains(got, "<NUMBER>") {
		t.Errorf("LongNumbers output = %q, want <NUMBER>", got)
	}
}

func TestLongNumbers_ShortNumbersUntouched(t *testing.T) {
	in := "i have 3 apples and 42 oranges"
	if got := LongNumbers(in); got != in {
		t.Errorf("LongNumbers modified short numbers: %q -> %q", in, got)
	}
}

func TestAll_EmailNotDoubleMangledByUsernameRule(t *testing.T) {
	// Regression guard for the specific ordering bug this package's own
	// doc comments warn about: if Usernames ran before Contacts, an
	// email's "@domain" segment could be partially consumed as a
	// "username" first, leaving a mangled fragment.
	got := All("reach me at person@example.com thanks")
	if !strings.Contains(got, "<EMAIL>") {
		t.Errorf("All(...) = %q, want a clean <EMAIL> tag, not a mangled username fragment", got)
	}
	if strings.Contains(got, "<USERNAME>") {
		t.Errorf("All(...) = %q, an email must never also produce a <USERNAME> tag", got)
	}
}

func TestAll_InviteNotDoubleMangledByURLRule(t *testing.T) {
	got := All("join https://t.me/joinchat/AbCdEf123 now")
	if !strings.Contains(got, "<TG_INVITE>") {
		t.Errorf("All(...) = %q, want <TG_INVITE>", got)
	}
	if strings.Contains(got, "<URL:") {
		t.Errorf("All(...) = %q, an invite link must never also produce a generic <URL:...> tag", got)
	}
}

func TestAll_PersianContentPassesThroughUnredacted(t *testing.T) {
	in := "سلام دوستان، امیدوارم روز خوبی داشته باشید"
	if got := All(in); got != in {
		t.Errorf("All(...) modified plain Persian text with no PII: %q -> %q", in, got)
	}
}

func TestAll_InvisibleCharacterCannotHidePattern(t *testing.T) {
	// A zero-width character injected mid-invite-link must not let the
	// link slip past redaction.
	in := "https://t.me/join​chat/AbCdEf123"
	got := All(in)
	if !strings.Contains(got, "<TG_INVITE>") {
		t.Errorf("All(...) = %q, zero-width-obfuscated invite link was not redacted", got)
	}
}

func TestTruncate_RuneSafe(t *testing.T) {
	// A 2-byte-per-rune fixture, matching this project's established
	// telegramfmt boundary-testing convention.
	in := strings.Repeat("é", 10)
	got := Truncate(in, 5)
	if got != strings.Repeat("é", 5) {
		t.Errorf("Truncate(%q, 5) = %q, want 5 runes", in, got)
	}
}

func TestTruncate_NoOpWhenUnderLimit(t *testing.T) {
	if got := Truncate("short", 100); got != "short" {
		t.Errorf("Truncate under limit changed the string: %q", got)
	}
}

func TestTruncate_ZeroOrNegativeMeansNoBound(t *testing.T) {
	in := "some text"
	if got := Truncate(in, 0); got != in {
		t.Errorf("Truncate(_, 0) = %q, want unchanged %q", got, in)
	}
	if got := Truncate(in, -1); got != in {
		t.Errorf("Truncate(_, -1) = %q, want unchanged %q", got, in)
	}
}
