package cmdhandler

import "testing"

func TestParseSuperAdminIDs(t *testing.T) {
	got := parseSuperAdminIDs(" 123, 456 ,,789")
	want := map[int64]struct{}{123: {}, 456: {}, 789: {}}
	if len(got) != len(want) {
		t.Fatalf("parseSuperAdminIDs = %v, want %v", got, want)
	}
	for id := range want {
		if _, ok := got[id]; !ok {
			t.Errorf("missing id %d in %v", id, got)
		}
	}
	if len(parseSuperAdminIDs("")) != 0 {
		t.Fatal("empty input should parse to an empty set")
	}
}

func TestIsRootSuperAdmin(t *testing.T) {
	h := &Handler{rootSuperAdminIDs: parseSuperAdminIDs("111,222")}
	if !h.isRootSuperAdmin(111) {
		t.Error("111 should be a root super admin")
	}
	if h.isRootSuperAdmin(333) {
		t.Error("333 should not be a root super admin — only DB-granted, which isRootSuperAdmin never checks")
	}
}

func TestFindSuperToggle(t *testing.T) {
	if got := findSuperToggle("cross_group"); got == nil || got.Key != "cross_group" {
		t.Fatalf("findSuperToggle(cross_group) = %v", got)
	}
	if got := findSuperToggle("dry_run"); got == nil || got.Key != "dry_run" {
		t.Fatalf("findSuperToggle(dry_run) = %v", got)
	}
	if got := findSuperToggle("fwd"); got != nil {
		t.Fatalf("findSuperToggle(fwd) = %v, want nil — that's a lockToggles key, not a super-admin one", got)
	}
}

func TestParseSuperPanelCallback(t *testing.T) {
	tests := []struct {
		data       string
		wantGroup  int64
		wantAction string
		wantOK     bool
	}{
		{"sap:-1001234567890:home", -1001234567890, "home", true},
		{"sap:-1001234567890:tg:cross_group", -1001234567890, "tg:cross_group", true},
		{"sap:pick", 0, "", false},  // handled separately, not by parseSuperPanelCallback
		{"sap:close", 0, "", false}, // handled separately too
		{"pnl:home", 0, "", false},
		{"sap:notanumber:home", 0, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.data, func(t *testing.T) {
			gotGroup, gotAction, gotOK := parseSuperPanelCallback(tt.data)
			if gotOK != tt.wantOK {
				t.Fatalf("ok = %v, want %v", gotOK, tt.wantOK)
			}
			if !tt.wantOK {
				return
			}
			if gotGroup != tt.wantGroup || gotAction != tt.wantAction {
				t.Fatalf("parseSuperPanelCallback(%q) = (%d, %q), want (%d, %q)", tt.data, gotGroup, gotAction, tt.wantGroup, tt.wantAction)
			}
		})
	}
}

// TestRewriteMarkupForSuperPanelRoundTripsWithParseSuperPanelCallback pins
// the same contract panelpv.go's own PV round-trip test pins: every
// "pnl:tg:..." callback_data renderToggleSectionPage emits, once rewritten
// for a specific group, must parse back to that same group and toggle key
// — and its "pnl:home" Back button must route to the group picker, not
// /panel's own home (renderToggleSectionPage has no idea this surface
// exists, so it always emits panelRouteHome for Back).
func TestRewriteMarkupForSuperPanelRoundTripsWithParseSuperPanelCallback(t *testing.T) {
	original := marshalKeyboard([][]inlineButton{
		{{Text: "اسپم بین‌گروهی", CallbackData: panelTogglePrefix + "cross_group"}},
		{{Text: "حالت آزمایشی", CallbackData: panelTogglePrefix + "dry_run"}},
		{{Text: "بازگشت", CallbackData: panelRouteHome}},
	})

	const groupID = int64(-1009876543210)
	rewritten := rewriteMarkupForSuperPanel(original, groupID)
	kb := decodePanelMarkup(t, rewritten)

	var sawBackToPicker bool
	var toggleKeys []string
	for _, row := range kb.InlineKeyboard {
		for _, btn := range row {
			switch {
			case btn.CallbackData == superPanelPickRoute:
				sawBackToPicker = true
			default:
				group, action, ok := parseSuperPanelCallback(btn.CallbackData)
				if !ok {
					t.Fatalf("rewritten callback_data %q didn't parse as a sap:<group>:<action> route", btn.CallbackData)
				}
				if group != groupID {
					t.Fatalf("rewritten callback_data %q parsed group = %d, want %d", btn.CallbackData, group, groupID)
				}
				toggleKeys = append(toggleKeys, action)
			}
		}
	}
	if !sawBackToPicker {
		t.Fatalf("expected the Back button rewritten to %q, got %+v", superPanelPickRoute, kb)
	}
	if len(toggleKeys) != 2 || toggleKeys[0] != "tg:cross_group" || toggleKeys[1] != "tg:dry_run" {
		t.Fatalf("unexpected rewritten toggle routes: %v", toggleKeys)
	}
}
