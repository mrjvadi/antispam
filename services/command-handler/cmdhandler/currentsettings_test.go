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

func TestActiveLocksWithModes_OnlyListsEnabledLocks(t *testing.T) {
	settings := groupsettings.Settings{BlockForwarded: true, BlockPhoto: false, BlockEmail: true}
	rows := activeLocksWithModes(locale.Fa, settings)

	names := make(map[string]bool)
	for _, r := range rows {
		names[r[0]] = true
	}
	fwdLabel := locale.TPlain(locale.Fa, "cmd.panel_toggle_fwd")
	emailLabel := locale.TPlain(locale.Fa, "cmd.panel_toggle_email")
	photoLabel := locale.TPlain(locale.Fa, "cmd.panel_toggle_photo")

	if !names[fwdLabel] {
		t.Errorf("expected active lock %q in rows: %+v", fwdLabel, rows)
	}
	if !names[emailLabel] {
		t.Errorf("expected active lock %q in rows: %+v", emailLabel, rows)
	}
	if names[photoLabel] {
		t.Errorf("photo lock is off, must not appear: %+v", rows)
	}
}

// TestActiveLocksWithModes_CarriesTheRealConfiguredAction proves each row's
// action column reflects the actual PolicySpec, not a hardcoded "delete" —
// the whole point of surfacing this alongside the lock name.
func TestActiveLocksWithModes_CarriesTheRealConfiguredAction(t *testing.T) {
	settings := groupsettings.Settings{
		BlockEmail: true,
		Policies: map[models.PolicyKey]models.PolicySpec{
			"content.email": {Enabled: true, Action: models.PolicyActionWarn, Delete: true},
		},
	}
	rows := activeLocksWithModes(locale.Fa, settings)
	wantAction, ok := enumwords.DisplayWord("lock_mode", "fa", "warn")
	if !ok {
		t.Fatal("lock_mode.warn has no fa display word — enums.json drifted")
	}

	found := false
	for _, r := range rows {
		if r[0] == locale.TPlain(locale.Fa, "cmd.panel_toggle_email") {
			found = true
			if r[1] != wantAction {
				t.Errorf("email action = %q, want %q", r[1], wantAction)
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

func TestRenderCurrentSettingsTable_WrapsInPreBlock(t *testing.T) {
	text := renderCurrentSettingsTable(locale.Fa, groupsettings.Settings{BlockForwarded: true})
	if !strings.Contains(text, "<pre>") || !strings.Contains(text, "</pre>") {
		t.Errorf("expected a <pre> block for the table, got: %q", text)
	}
}

func TestRenderCurrentSettingsPlainText_NoHTMLTags(t *testing.T) {
	text := renderCurrentSettingsPlainText(locale.Fa, groupsettings.Settings{BlockForwarded: true})
	if strings.Contains(text, "<pre>") || strings.Contains(text, "<b>") {
		t.Errorf("plain-text file fallback must not contain HTML tags, got: %q", text)
	}
}
