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
		rest, mode, secs := splitLockMode(c.in)
		if rest != c.wantRest || mode != c.wantMode || secs != 0 {
			t.Errorf("splitLockMode(%q) = (%q, %q, %d), want (%q, %q, 0)", c.in, rest, mode, secs, c.wantRest, c.wantMode)
		}
	}
}

// TestSplitLockMode_PlainLockIsUnchanged — a lock name with no mode must
// pass through untouched, or every existing "قفل لینک" would break.
func TestSplitLockMode_PlainLockIsUnchanged(t *testing.T) {
	for _, in := range []string{"لینک", "photo", "گروه", ""} {
		rest, mode, secs := splitLockMode(in)
		if rest != in || mode != "" || secs != 0 {
			t.Errorf("splitLockMode(%q) = (%q, %q, %d), want it unchanged with no mode", in, rest, mode, secs)
		}
	}
}

// TestSplitLockMode_UnknownTrailingWordIsNotAMode guards against eating a
// word that merely happens to be last — only a registered mode counts.
func TestSplitLockMode_UnknownTrailingWordIsNotAMode(t *testing.T) {
	rest, mode, secs := splitLockMode("لینک چیزنامعتبر")
	if mode != "" || rest != "لینک چیزنامعتبر" || secs != 0 {
		t.Errorf("got (%q, %q, %d), want the input unchanged with no mode", rest, mode, secs)
	}
}

// TestSplitLockMode_MuteWithCustomDuration covers plan 090's Strict Mode
// gap: "قفل لینک سکوت 30" must carry a 30-minute duration through, exactly
// DigiAnti's own documented "silence 30" example. Only the mute mode
// accepts a trailing duration — "قفل لینک اخطار 30"/"قفل لینک مسدود 30"
// have no meaningful duration, so the trailing number must NOT be silently
// swallowed there; it makes the whole phrase unrecognized instead (matching
// how any other unrecognized trailing word behaves).
func TestSplitLockMode_MuteWithCustomDuration(t *testing.T) {
	rest, mode, secs := splitLockMode("لینک سکوت 30")
	if rest != "لینک" || mode != "mute" || secs != 1800 {
		t.Errorf("splitLockMode(%q) = (%q, %q, %d), want (%q, %q, %d)", "لینک سکوت 30", rest, mode, secs, "لینک", "mute", 1800)
	}

	rest, mode, secs = splitLockMode("photo mute 45")
	if rest != "photo" || mode != "mute" || secs != 2700 {
		t.Errorf("splitLockMode(%q) = (%q, %q, %d), want (%q, %q, %d)", "photo mute 45", rest, mode, secs, "photo", "mute", 2700)
	}

	// No duration given at all — must behave exactly as before this
	// feature existed (default duration applied downstream, not here).
	if _, _, secs := splitLockMode("لینک سکوت"); secs != 0 {
		t.Errorf("splitLockMode(%q) duration = %d, want 0 (no explicit duration given)", "لینک سکوت", secs)
	}

	// warn/ban have no meaningful duration — a trailing number after them
	// is not silently consumed as one.
	if _, mode, secs := splitLockMode("لینک اخطار 30"); mode != "" || secs != 0 {
		t.Errorf("splitLockMode(%q) = (mode=%q, secs=%d), want unrecognized (warn has no duration)", "لینک اخطار 30", mode, secs)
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
