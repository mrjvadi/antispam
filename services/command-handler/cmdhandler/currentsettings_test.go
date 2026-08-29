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
	settings := groupsettings.Settings{BlockForwarded: true, BlockPhoto: false}
	rows := activeLocksInSection(locale.Fa, settings, lockToggles)

	names := make(map[string]bool)
	for _, r := range rows {
		names[r[0]] = true
	}
	fwdLabel := locale.TPlain(locale.Fa, "cmd.panel_toggle_fwd")
	photoLabel := locale.TPlain(locale.Fa, "cmd.panel_toggle_photo")

	if !names[fwdLabel] {
		t.Errorf("expected active lock %q in rows: %+v", fwdLabel, rows)
	}
	if names[photoLabel] {
		t.Errorf("photo lock is off, must not appear: %+v", rows)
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

func TestRenderCurrentSettingsTable_NoActiveLocksShowsEmptyState(t *testing.T) {
	text := renderCurrentSettingsTable(locale.Fa, nothingActiveSettings())
	if !strings.Contains(text, locale.TPlain(locale.Fa, "cmd.currentsettings_none_active")) {
		t.Errorf("expected the none-active message, got: %q", text)
	}
}

// TestRenderCurrentSettingsTable_UsesARealTable pins the "سرچ کن تو سایت
// پیدا کن این جدول تلگرام رو" finding: Bot API 10.1's Rich Messages
// support a genuine <table>, confirmed live against this project's own
// self-hosted Bot API server — so this output must be a real bordered
// <table> with a header row, not a monospace <pre> approximation.
func TestRenderCurrentSettingsTable_UsesARealTable(t *testing.T) {
	text := renderCurrentSettingsTable(locale.Fa, groupsettings.Settings{BlockForwarded: true})
	if !strings.Contains(text, "<table") || !strings.Contains(text, "</table>") {
		t.Errorf("expected a real <table>, got: %q", text)
	}
	if strings.Contains(text, "<pre>") {
		t.Errorf("must not fall back to the old monospace <pre> approach: %q", text)
	}
	if !strings.Contains(text, "<th>") {
		t.Errorf("expected a header row (<th>), got: %q", text)
	}
}

func TestRenderCurrentSettingsPlainText_NoHTMLTags(t *testing.T) {
	text := renderCurrentSettingsPlainText(locale.Fa, groupsettings.Settings{BlockForwarded: true})
	if strings.Contains(text, "<table") || strings.Contains(text, "<pre>") || strings.Contains(text, "<b>") {
		t.Errorf("plain-text file fallback must not contain HTML tags, got: %q", text)
	}
}

// TestRenderCurrentSettingsTable_GroupsBySection is the actual point of
// the "خیلی شیک" follow-up: a lock from lockToggles (fwd) and a lock
// from textLockToggles (email) must land under two DIFFERENT bold
// section headings, each with its own <table>, not one flat table.
func TestRenderCurrentSettingsTable_GroupsBySection(t *testing.T) {
	settings := groupsettings.Settings{BlockForwarded: true, BlockEmail: true}
	text := renderCurrentSettingsTable(locale.Fa, settings)

	locksHeading := locale.T(locale.Fa, "cmd.currentsettings_section_locks")
	textHeading := locale.T(locale.Fa, "cmd.currentsettings_section_text")
	if !strings.Contains(text, locksHeading) {
		t.Errorf("missing locks section heading %q in: %q", locksHeading, text)
	}
	if !strings.Contains(text, textHeading) {
		t.Errorf("missing text-locks section heading %q in: %q", textHeading, text)
	}
	if got := strings.Count(text, "<table"); got != 2 {
		t.Errorf("expected 2 separate tables (one per active section), got %d: %q", got, text)
	}
}

// TestRenderCurrentSettingsTable_SkipsEmptySections proves a section
// with no active lock at all contributes no heading and no empty table —
// only sections with something to show appear.
func TestRenderCurrentSettingsTable_SkipsEmptySections(t *testing.T) {
	settings := nothingActiveSettings()
	settings.BlockForwarded = true
	text := renderCurrentSettingsTable(locale.Fa, settings)

	textHeading := locale.T(locale.Fa, "cmd.currentsettings_section_text")
	if strings.Contains(text, textHeading) {
		t.Errorf("text-locks section has nothing active and must not appear: %q", text)
	}
	if got := strings.Count(text, "<table"); got != 1 {
		t.Errorf("expected exactly 1 table, got %d: %q", got, text)
	}
}

// TestRenderCurrentSettingsTable_WrapsEachLineGroupInItsOwnParagraph pins
// a real-server finding: confirmed live against this project's own
// self-hosted Bot API that a bare "\n" between chunks of rich-message
// HTML does NOT start a new paragraph block (everything merges into one
// text run) — only explicit <p> boundaries do. The header and each
// section heading must each be individually wrapped.
func TestRenderCurrentSettingsTable_WrapsEachLineGroupInItsOwnParagraph(t *testing.T) {
	settings := groupsettings.Settings{BlockForwarded: true, BlockEmail: true}
	text := renderCurrentSettingsTable(locale.Fa, settings)

	if got := strings.Count(text, "<p>"); got != 3 { // header + 2 active sections
		t.Errorf("expected 3 <p> blocks (header + locks + text), got %d: %q", got, text)
	}
	if got := strings.Count(text, "</p>"); got != 3 {
		t.Errorf("expected 3 closing </p> tags, got %d: %q", got, text)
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
