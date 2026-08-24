package cmdhandler

import "testing"

// TestSplitLockMode_RecognizesModes covers the grammar the reference bot
// documents for 25 of its 30 locks — "قفل لینک اخطار" and friends.
func TestSplitLockMode_RecognizesModes(t *testing.T) {
	cases := []struct{ in, wantRest, wantMode string }{
		{"لینک اخطار", "لینک", "warn"},
		{"لینک سکوت", "لینک", "mute"},
		{"لینک مسدود", "لینک", "ban"},
		{"لینک بن", "لینک", "ban"},
		{"photo warn", "photo", "warn"},
		{"photo mute", "photo", "mute"},
	}
	for _, c := range cases {
		rest, mode := splitLockMode(c.in)
		if rest != c.wantRest || mode != c.wantMode {
			t.Errorf("splitLockMode(%q) = (%q, %q), want (%q, %q)", c.in, rest, mode, c.wantRest, c.wantMode)
		}
	}
}

// TestSplitLockMode_PlainLockIsUnchanged — a lock name with no mode must
// pass through untouched, or every existing "قفل لینک" would break.
func TestSplitLockMode_PlainLockIsUnchanged(t *testing.T) {
	for _, in := range []string{"لینک", "photo", "گروه", ""} {
		rest, mode := splitLockMode(in)
		if rest != in || mode != "" {
			t.Errorf("splitLockMode(%q) = (%q, %q), want it unchanged with no mode", in, rest, mode)
		}
	}
}

// TestSplitLockMode_UnknownTrailingWordIsNotAMode guards against eating a
// word that merely happens to be last — only a registered mode counts.
func TestSplitLockMode_UnknownTrailingWordIsNotAMode(t *testing.T) {
	rest, mode := splitLockMode("لینک چیزنامعتبر")
	if mode != "" || rest != "لینک چیزنامعتبر" {
		t.Errorf("got (%q, %q), want the input unchanged with no mode", rest, mode)
	}
}

// TestEveryLockModeHasAnAction — a mode word registered in the catalog
// with no PolicyAction behind it would silently fall back to a plain
// on/off lock, doing nothing the admin asked for.
func TestEveryLockModeHasAnAction(t *testing.T) {
	for _, mode := range []string{"warn", "mute", "ban", "kick", "delete"} {
		if _, ok := lockModeAction[mode]; !ok {
			t.Errorf("lock mode %q has no PolicyAction mapping", mode)
		}
	}
}

// TestToggleKeyToPolicyKey_TargetsRealToggles is the guard that matters
// most here. A policy key mapped from a toggle key that does not exist
// would be dead config: the mode would be stored and never consulted,
// with no error anywhere — exactly the failure mode that left this whole
// feature unreachable before it was found.
func TestToggleKeyToPolicyKey_TargetsRealToggles(t *testing.T) {
	for key := range toggleKeyToPolicyKey {
		if _, ok := ToggleExists(key); !ok {
			t.Errorf("toggleKeyToPolicyKey maps %q, which is not a real /panel toggle — "+
				"any mode set for it would be stored and never enforced", key)
		}
	}
}
