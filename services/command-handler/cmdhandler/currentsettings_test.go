package cmdhandler

import (
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/enumwords"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// currentsettings_test.go covers "تنظیمات" (2026-08-29, explicit user
// correction: "دستورات تنظیمات رو میزنی باید متن باشه نه فایل جیسون...
// یعنی فقط اون چیزی که الان فعال هست رو میای میزنی") — a human-readable,
// plain-text table of only the currently-active locks, distinct from
// /backup's machine-restorable JSON blob.

func TestActiveLocksInSection_OnlyListsEnabledLocks(t *testing.T) {
	// botadder/botjoin, not فوروارد/عکس — both moved out of lockToggles
	// into their own sub-pages (forwardLockToggles/mediaLockToggles,
	// 2026-08-29) and would never appear here regardless of value; see
	// lockToggles' own doc comment in panel.go. Profanity defaults to on
	// (nil BlockProfanity), so it's turned off here to isolate botadder
	// as the test's only intended active lock.
	off := false
	settings := groupsettings.Settings{BlockBotAdder: true, BlockUnknownBots: false, BlockProfanity: &off}
	rows := activeLocksInSection(locale.Fa, settings, lockToggles)

	names := make(map[string]bool)
	for _, r := range rows {
		names[r[0]] = true
	}
	botadderLabel := locale.TPlain(locale.Fa, "cmd.panel_toggle_botadder")
	botjoinLabel := locale.TPlain(locale.Fa, "cmd.panel_toggle_botjoin")

	if !names[botadderLabel] {
		t.Errorf("expected active lock %q in rows: %+v", botadderLabel, rows)
	}
	if names[botjoinLabel] {
		t.Errorf("botjoin lock is off, must not appear: %+v", rows)
	}
}

// TestActiveLocksInSection_CarriesTheRealConfiguredAction proves each
// row's action column reflects the actual PolicySpec, not a hardcoded
// "delete" — the whole point of surfacing this alongside the lock name.
// email lives in textLockToggles, not lockToggles.
func TestActiveLocksInSection_CarriesTheRealConfiguredAction(t *testing.T) {
	settings := groupsettings.Settings{
		BlockEmail: true,
		Policies: map[models.PolicyKey]models.PolicySpec{
			"content.email": {Enabled: true, Action: models.PolicyActionWarn, Delete: true},
		},
	}
	rows := activeLocksInSection(locale.Fa, settings, textLockToggles)
	wantAction, ok := enumwords.DisplayWord("lock_mode", "fa", "warn")
	if !ok {
		t.Fatal("lock_mode.warn has no fa display word — enums.json drifted")
	}

	found := false
	for _, r := range rows {
		if r[0] == locale.TPlain(locale.Fa, "cmd.panel_toggle_email") {
			found = true
			if r[2] != wantAction {
				t.Errorf("email action = %q, want %q", r[2], wantAction)
			}
			if r[1] != actionEmoji("warn") {
				t.Errorf("email action emoji = %q, want %q", r[1], actionEmoji("warn"))
			}
		}
	}
	if !found {
		t.Fatal("email lock row not found")
	}
}

// nothingActiveSettings is a zero-value Settings with the one field that
// defaults to ON overridden — BlockProfanity is *bool, nil meaning
// enabled (see ProfanityEnabled's own doc comment), so a bare
// groupsettings.Settings{} is NOT actually "nothing active".
func nothingActiveSettings() groupsettings.Settings {
	off := false
	return groupsettings.Settings{BlockProfanity: &off}
}

func TestRenderCurrentSettingsHTML_NoActiveLocksShowsEmptyState(t *testing.T) {
	text := renderCurrentSettingsHTML(locale.Fa, nothingActiveSettings())
	if strings.Contains(text, "<br") {
		t.Errorf("cmd.currentsettings_none_active's <br> must be converted to a real newline, got: %q", text)
	}
	if !strings.Contains(text, "هیچ قفلی") {
		t.Errorf("expected the none-active message, got: %q", text)
	}
}

// TestRenderCurrentSettingsHTML_IsPlainSendMessageSafe pins the
// 2026-09-06 finding that reverted the earlier "Bot API 10.1 Rich
// Messages"/<table> approach this file's own top comment describes: that
// method (sendRichMessage) delivered a message with NO real content when
// read back over genuine MTProto — every admin running /currentsettings
// got a silently blank message. The output must now be plain,
// sendMessage-safe HTML: no <table>/<p> (neither tag is real content in
// standard Telegram HTML parse mode), just the small set of tags that
// mode actually supports (<b> for headings).
func TestRenderCurrentSettingsHTML_IsPlainSendMessageSafe(t *testing.T) {
	text := renderCurrentSettingsHTML(locale.Fa, groupsettings.Settings{BlockForwarded: true})
	if strings.Contains(text, "<table") || strings.Contains(text, "</table>") || strings.Contains(text, "<th>") || strings.Contains(text, "<p>") {
		t.Errorf("must not contain <table>/<th>/<p> — none of those render in plain sendMessage HTML: %q", text)
	}
	if !strings.Contains(text, "<b>") {
		t.Errorf("expected a bold heading (<b>), got: %q", text)
	}
	fwdLabel := locale.TPlain(locale.Fa, "cmd.panel_toggle_fwd")
	if !strings.Contains(text, fwdLabel) {
		t.Errorf("expected the active lock's own label %q in: %q", fwdLabel, text)
	}
}

func TestRenderCurrentSettingsPlainText_NoHTMLTags(t *testing.T) {
	text := renderCurrentSettingsPlainText(locale.Fa, groupsettings.Settings{BlockForwarded: true})
	if strings.Contains(text, "<table") || strings.Contains(text, "<pre>") || strings.Contains(text, "<b>") {
		t.Errorf("plain-text file fallback must not contain HTML tags, got: %q", text)
	}
}

// TestRenderCurrentSettingsHTML_GroupsBySection is the actual point of
// the "خیلی شیک" follow-up: a lock from lockToggles (fwd) and a lock
// from textLockToggles (email) must land under two DIFFERENT section
// headings, each listing only its own lock.
func TestRenderCurrentSettingsHTML_GroupsBySection(t *testing.T) {
	// Based on nothingActiveSettings(), not a bare Settings{} literal —
	// BlockProfanity's own nil-means-enabled default would otherwise add
	// an unintended third active section here.
	settings := nothingActiveSettings()
	settings.BlockForwarded = true
	settings.BlockEmail = true
	text := renderCurrentSettingsHTML(locale.Fa, settings)

	fwdLabel := locale.TPlain(locale.Fa, "cmd.panel_toggle_fwd")
	emailLabel := locale.TPlain(locale.Fa, "cmd.panel_toggle_email")
	if !strings.Contains(text, fwdLabel) {
		t.Errorf("missing forward lock's own label %q in: %q", fwdLabel, text)
	}
	if !strings.Contains(text, emailLabel) {
		t.Errorf("missing email lock's own label %q in: %q", emailLabel, text)
	}
}

// TestRenderCurrentSettingsHTML_SkipsEmptySections proves a section with
// no active lock at all contributes no heading — only sections with
// something to show appear.
func TestRenderCurrentSettingsHTML_SkipsEmptySections(t *testing.T) {
	settings := nothingActiveSettings()
	settings.BlockForwarded = true
	text := renderCurrentSettingsHTML(locale.Fa, settings)

	textHeading := locale.T(locale.Fa, "cmd.currentsettings_section_text")
	if strings.Contains(text, textHeading) {
		t.Errorf("text-locks section has nothing active and must not appear: %q", text)
	}
	fwdLabel := locale.TPlain(locale.Fa, "cmd.panel_toggle_fwd")
	if !strings.Contains(text, fwdLabel) {
		t.Errorf("expected the one active lock's own label %q in: %q", fwdLabel, text)
	}
}

// TestStripHTML_ConvertsBRToNewlineBeforeStrippingTags proves the
// plain-text fallback keeps its intended line breaks — a naive
// tag-strip would delete "<br>" outright and glue two lines together.
func TestStripHTML_ConvertsBRToNewlineBeforeStrippingTags(t *testing.T) {
	got := stripHTML("line one<br>line two<br/>line three<br />line four")
	want := "line one\nline two\nline three\nline four"
	if got != want {
		t.Errorf("stripHTML = %q, want %q", got, want)
	}
}

func TestActionEmoji_KnownAndUnknownModes(t *testing.T) {
	for _, mode := range []string{"delete", "warn", "mute", "ban", "kick"} {
		if got := actionEmoji(mode); got == "" || got == "•" {
			t.Errorf("actionEmoji(%q) = %q, want a real indicator", mode, got)
		}
	}
	if got := actionEmoji("something-unrecognized"); got != "•" {
		t.Errorf("actionEmoji(unknown) = %q, want the fallback bullet", got)
	}
}
