package locale_test

import (
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/locale"
)

func TestT_KnownLanguageAndKey(t *testing.T) {
	got := locale.T(locale.Fa, "cmd.panel_close")
	if got == "" || got == "cmd.panel_close" {
		t.Fatalf("T(fa, cmd.panel_close) = %q, want a real translation", got)
	}
	if got := locale.T(locale.En, "cmd.panel_close"); got == "" || got == "cmd.panel_close" {
		t.Fatalf("T(en, cmd.panel_close) = %q, want a real translation", got)
	}
}

func TestT_UnknownLanguageFallsBackToDefault(t *testing.T) {
	got := locale.T(locale.Lang("xx"), "cmd.panel_close")
	want := locale.T(locale.DefaultLang, "cmd.panel_close")
	if got != want {
		t.Fatalf("T(unknown lang, ...) = %q, want fallback to default lang %q", got, want)
	}
}

func TestT_MissingKeyReturnsKeyItself(t *testing.T) {
	got := locale.T(locale.Fa, "cmd.totally_made_up_key_for_test")
	if got != "cmd.totally_made_up_key_for_test" {
		t.Fatalf("T with missing key = %q, want the bare key back (never blank/panic)", got)
	}
}

func TestT_FormatsArgs(t *testing.T) {
	got := locale.T(locale.Fa, "cmd.settitle_confirm", "علی")
	if !strings.Contains(got, "علی") {
		t.Fatalf("T with args = %q, want it to contain the formatted arg", got)
	}
}

// Every key present for one language must also be present for the other —
// otherwise a group set to the "missing" language silently degrades to the
// default for that one message, defeating the point of adding a language.
func TestCatalog_LanguagesHaveMatchingKeys(t *testing.T) {
	faOnly := probeKeys(t, locale.Fa)
	enOnly := probeKeys(t, locale.En)

	for k := range faOnly {
		if !enOnly[k] {
			t.Errorf("key %q exists in fa catalog but not en", k)
		}
	}
	for k := range enOnly {
		if !faOnly[k] {
			t.Errorf("key %q exists in en catalog but not fa", k)
		}
	}
}

// probeKeys can't reach the unexported catalog directly, so it re-derives
// the key set from every key this test file itself knows about plus a
// probe against T's "missing key returns itself" behavior — if T(lang,
// key) != key, the key exists in that language's catalog.
func probeKeys(t *testing.T, lang locale.Lang) map[string]bool {
	t.Helper()
	known := []string{
		"cmd.warn_notice", "cmd.info_card", "cmd.no_title",
		"cmd.id_card", "cmd.id_global_ban_no", "cmd.id_global_ban_yes",
		"cmd.id_no_rank", "cmd.id_rank_member", "cmd.id_username_none",
		"cmd.id_rank_owner", "cmd.id_rank_admin", "cmd.id_no_title",
		"cmd.id_rank_gold", "cmd.id_rank_silver", "cmd.id_rank_bronze", "cmd.id_rank_nth",
		"cmd.settitle_confirm", "cmd.settings_confirm",
		"cmd.setup_owner_unknown", "cmd.setup_no_admin_found", "cmd.setup_owner_line",
		"cmd.setup_installed", "cmd.setup_locks_intro",
		"cmd.setup_lock_link", "cmd.setup_lock_file", "cmd.setup_lock_service",
		"cmd.setup_lock_botjoin", "cmd.setup_lock_botadder", "cmd.setup_lock_forward",
		"cmd.setup_lock_pubcmd", "cmd.setup_lock_welcome", "cmd.setup_footer", "cmd.setup_support",
		"cmd.panel_header", "cmd.panel_close", "cmd.panel_no_permission",
		"cmd.panel_updated", "cmd.panel_error",
		"cmd.panel_toggle_anti_spam", "cmd.panel_toggle_nsfw", "cmd.panel_toggle_cross_group",
		"cmd.panel_toggle_fwd", "cmd.panel_toggle_inline", "cmd.panel_toggle_files",
		"cmd.panel_toggle_tgservice", "cmd.panel_toggle_botjoin", "cmd.panel_toggle_botadder",
		"cmd.panel_toggle_pubcmd", "cmd.panel_toggle_welcome",
		"em.welcome_message", "em.bot_adder_warning",
	}
	out := make(map[string]bool, len(known))
	for _, k := range known {
		if locale.T(lang, k) != k {
			out[k] = true
		}
	}
	return out
}
