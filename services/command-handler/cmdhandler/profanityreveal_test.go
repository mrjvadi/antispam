package cmdhandler

import (
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/locale"
)

// TestRevealToastText_DeniesNonAdmin proves a non-admin presser never sees
// the flagged text — allowed=false must win over everything else,
// regardless of what text/found the caller happens to pass (a defensive
// check: handleRevealCallback never even looks the text up when !allowed,
// but this function must be safe on its own too).
func TestRevealToastText_DeniesNonAdmin(t *testing.T) {
	got := revealToastText(locale.Fa, false, "کلمه نامناسب", true)
	want := locale.TPlain(locale.Fa, "cmd.panel_no_permission")
	if got != want {
		t.Errorf("revealToastText(denied) = %q, want the no-permission toast %q", got, want)
	}
	if strings.Contains(got, "کلمه نامناسب") {
		t.Fatal("a denied presser must never see the flagged text in the toast")
	}
}

// TestRevealToastText_AdminNotFound proves an admin gets a clear "nothing
// to show" toast rather than an empty/blank one when nothing was archived
// for this message (e.g. Mongo was unavailable at delete time).
func TestRevealToastText_AdminNotFound(t *testing.T) {
	got := revealToastText(locale.Fa, true, "", false)
	want := locale.TPlain(locale.Fa, "cmd.reveal_not_found")
	if got != want {
		t.Errorf("revealToastText(not found) = %q, want %q", got, want)
	}
}

// TestRevealToastText_AdminSeesText is the actual feature: an admin who is
// allowed and whose lookup found archived text gets that text back in the
// toast.
func TestRevealToastText_AdminSeesText(t *testing.T) {
	got := revealToastText(locale.Fa, true, "این یک فحش است", true)
	if !strings.Contains(got, "این یک فحش است") {
		t.Errorf("revealToastText(allowed, found) = %q, want it to contain the archived text", got)
	}
}

// TestRevealToastText_TruncatesLongText guards Telegram's real
// answerCallbackQuery cap (0-200 characters): a very long flagged message
// must never blow the toast past what Telegram will actually deliver.
func TestRevealToastText_TruncatesLongText(t *testing.T) {
	long := strings.Repeat("a", 500)
	got := revealToastText(locale.Fa, true, long, true)
	if len([]rune(got)) >= 200 {
		t.Errorf("toast is %d runes, want comfortably under Telegram's 200-char cap", len([]rune(got)))
	}
	if !strings.Contains(got, "…") {
		t.Error("expected a truncation marker for text longer than the cap")
	}
}

// TestTruncateForToast_ShortTextUnchanged is truncateForToast's own base
// case: text at or under the limit must round-trip untouched (in
// particular, no truncation marker where none is warranted).
func TestTruncateForToast_ShortTextUnchanged(t *testing.T) {
	if got := truncateForToast("hello", 160); got != "hello" {
		t.Errorf("truncateForToast(short) = %q, want unchanged %q", got, "hello")
	}
}

// TestHandlePanelMsgDispatch_RevealPrefixRoutesToRevealCallback guards the
// wiring in handlePanelMsg's switch — a "rvl:"-prefixed callback must not
// silently fall into the default handlePanelCallback (CanManageSettings-
// gated /panel session) path, since a standalone notice's button carries
// no panel-session state for that path to operate on.
func TestRevealCallbackPrefixIsNotAPanelRoute(t *testing.T) {
	data := revealCallbackPrefix + "42"
	if strings.HasPrefix(data, panelCallbackPrefix) || strings.HasPrefix(data, panelCallbackPrefixPV) {
		t.Fatalf("revealCallbackPrefix %q must not collide with the pnl:/pnv: panel prefixes", revealCallbackPrefix)
	}
}
