package cmdhandler

import (
	"os"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/locale"
)

func TestIsPanelPVRequest(t *testing.T) {
	yes := []string{"pv", "PV", " pv ", "پی وی", "پی‌وی", "پیوی"}
	for _, args := range yes {
		if !isPanelPVRequest(args) {
			t.Errorf("isPanelPVRequest(%q) = false, want true", args)
		}
	}
	no := []string{"", "on", "off", "locks", "1h"}
	for _, args := range no {
		if isPanelPVRequest(args) {
			t.Errorf("isPanelPVRequest(%q) = true, want false", args)
		}
	}
}

// TestPreferAdminLanguage covers plan 048 (Plan 013 Phase C, sub-step 5):
// preferAdminLanguage's own additive-only contract — the exact regression
// guard for the risk identified while designing it (silently changing the
// no-signal fallback would be a real behavior change with no opt-in).
func TestPreferAdminLanguage_UsesKnownLanguageCode(t *testing.T) {
	got := preferAdminLanguage("en", locale.Fa)
	if got != locale.En {
		t.Errorf("got %q, want en (known language_code overrides fallback)", got)
	}
}

func TestPreferAdminLanguage_NormalizesFullBCP47Tag(t *testing.T) {
	got := preferAdminLanguage("en-US", locale.Fa)
	if got != locale.En {
		t.Errorf("got %q, want en (normalized from en-US)", got)
	}
}

func TestPreferAdminLanguage_EmptyLanguageCodeReturnsFallbackUnchanged(t *testing.T) {
	// The actual regression guard: an admin with no language_code (or one
	// this instance can't recognize) must see EXACTLY today's pre-existing
	// behavior at each call site, never a silently different default.
	got := preferAdminLanguage("", locale.Fa)
	if got != locale.Fa {
		t.Errorf("got %q, want fa unchanged (empty language_code must not override the caller's own fallback)", got)
	}
}

func TestPreferAdminLanguage_UnrecognizedLanguageCodeReturnsFallbackUnchanged(t *testing.T) {
	got := preferAdminLanguage("xx-YY", locale.Fa)
	if got != locale.Fa {
		t.Errorf("got %q, want fa unchanged (unrecognized language_code must not override the caller's own fallback)", got)
	}
}

func TestResolveBotIDFromLabel(t *testing.T) {
	t.Setenv("BOT_TOKEN_BOT1", "123456789:AAExampleTokenSecretPart")
	t.Setenv("BOT_TOKEN_BOT2", "not-a-valid-token")
	os.Unsetenv("BOT_TOKEN_BOT3")

	if id, ok := resolveBotIDFromLabel("bot1"); !ok || id != 123456789 {
		t.Fatalf("resolveBotIDFromLabel(bot1) = (%d, %v), want (123456789, true)", id, ok)
	}
	// Lowercase label must resolve the same env var (BOT_TOKEN_<LABEL> is
	// looked up uppercased).
	if id, ok := resolveBotIDFromLabel("BOT1"); !ok || id != 123456789 {
		t.Fatalf("resolveBotIDFromLabel(BOT1) = (%d, %v), want (123456789, true)", id, ok)
	}
	if _, ok := resolveBotIDFromLabel("bot2"); ok {
		t.Fatal("resolveBotIDFromLabel(bot2) should fail: token has no numeric prefix")
	}
	if _, ok := resolveBotIDFromLabel("bot3"); ok {
		t.Fatal("resolveBotIDFromLabel(bot3) should fail: no token configured")
	}
	if _, ok := resolveBotIDFromLabel(""); ok {
		t.Fatal("resolveBotIDFromLabel(\"\") should fail")
	}
}

func TestParsePVCallback(t *testing.T) {
	tests := []struct {
		data      string
		wantGroup int64
		wantRoute string
		wantOK    bool
	}{
		{"pnv:-1001234567890:home", -1001234567890, "pnl:home", true},
		{"pnv:-1001234567890:locks:2", -1001234567890, "pnl:locks:2", true},
		{"pnv:-1001234567890:close", -1001234567890, "pnl:close", true},
		{"pnv:-1001234567890:tg:fwd", -1001234567890, "pnl:tg:fwd", true},
		{"pnv:pick", 0, "", false}, // handled separately, not by parsePVCallback
		{"pnl:home", 0, "", false},
		{"pnv:notanumber:home", 0, "", false},
		{"pnv:home", 0, "", false}, // missing the ":<route>" part entirely
	}
	for _, tt := range tests {
		t.Run(tt.data, func(t *testing.T) {
			gotGroup, gotRoute, gotOK := parsePVCallback(tt.data)
			if gotOK != tt.wantOK {
				t.Fatalf("ok = %v, want %v", gotOK, tt.wantOK)
			}
			if !tt.wantOK {
				return
			}
			if gotGroup != tt.wantGroup || gotRoute != tt.wantRoute {
				t.Fatalf("parsePVCallback(%q) = (%d, %q), want (%d, %q)", tt.data, gotGroup, gotRoute, tt.wantGroup, tt.wantRoute)
			}
		})
	}
}

// TestRewriteMarkupForPVRoundTripsWithParsePVCallback pins the exact
// contract panelpv.go depends on: every "pnl:" callback_data a render*
// function emits, once rewritten for a specific group, must parse back to
// that same group and the original plain "pnl:" route — this is what lets
// renderPanelRoute stay completely unaware PV panels exist.
func TestRewriteMarkupForPVRoundTripsWithParsePVCallback(t *testing.T) {
	original := marshalKeyboard([][]inlineButton{
		{{Text: "قفل‌ها", CallbackData: panelRouteLocks}, {Text: "تنظیمات", CallbackData: panelRouteAdv}},
		{{Text: "بستن", CallbackData: panelRouteClose}},
	})

	const groupID = int64(-1009876543210)
	rewritten := rewriteMarkupForPV(original, groupID)

	kb := decodePanelMarkup(t, rewritten)
	var seen []string
	for _, row := range kb.InlineKeyboard {
		for _, btn := range row {
			seen = append(seen, btn.CallbackData)
			gotGroup, gotRoute, ok := parsePVCallback(btn.CallbackData)
			if !ok {
				t.Fatalf("rewritten callback_data %q didn't parse as a pnv: route", btn.CallbackData)
			}
			if gotGroup != groupID {
				t.Fatalf("rewritten callback_data %q parsed group = %d, want %d", btn.CallbackData, gotGroup, groupID)
			}
			if gotRoute != panelRouteLocks && gotRoute != panelRouteAdv && gotRoute != panelRouteClose {
				t.Fatalf("rewritten callback_data %q parsed route = %q, unexpected", btn.CallbackData, gotRoute)
			}
		}
	}
	if len(seen) != 3 {
		t.Fatalf("expected 3 rewritten buttons, got %v", seen)
	}
}

func TestAddPVBackToListButtonAppendsRow(t *testing.T) {
	base := marshalKeyboard([][]inlineButton{{{Text: "x", CallbackData: "pnv:-100:home"}}})
	withBack := addPVBackToListButton(base, locale.DefaultLang)

	kb := decodePanelMarkup(t, withBack)
	found := false
	for _, row := range kb.InlineKeyboard {
		for _, btn := range row {
			if btn.CallbackData == pnvPickRoute {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("expected a %q button after addPVBackToListButton, got %+v", pnvPickRoute, kb)
	}
	if len(kb.InlineKeyboard) != 2 {
		t.Fatalf("expected the back-to-list row to be appended (2 rows total), got %d", len(kb.InlineKeyboard))
	}
}
