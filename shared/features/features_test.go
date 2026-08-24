package features

import "testing"

// TestCatalog_NoDuplicateIDs — ids are persisted, so two features
// sharing one would make a single switch silently control both.
func TestCatalog_NoDuplicateIDs(t *testing.T) {
	seen := map[ID]bool{}
	for _, f := range Catalog {
		if seen[f.ID] {
			t.Errorf("duplicate feature id %q", f.ID)
		}
		seen[f.ID] = true
	}
}

// TestCatalog_NoSharedCommandsOrToggles — a command or toggle owned by
// two features would make its availability depend on which one the
// reverse index happened to record last.
func TestCatalog_NoSharedCommandsOrToggles(t *testing.T) {
	cmds, toggles, routes := map[string]ID{}, map[string]ID{}, map[string]ID{}
	for _, f := range Catalog {
		for _, c := range f.Commands {
			if prev, dup := cmds[c]; dup {
				t.Errorf("command %q claimed by both %q and %q", c, prev, f.ID)
			}
			cmds[c] = f.ID
		}
		for _, tg := range f.Toggles {
			if prev, dup := toggles[tg]; dup {
				t.Errorf("toggle %q claimed by both %q and %q", tg, prev, f.ID)
			}
			toggles[tg] = f.ID
		}
		for _, r := range f.Routes {
			if prev, dup := routes[r]; dup {
				t.Errorf("route %q claimed by both %q and %q", r, prev, f.ID)
			}
			routes[r] = f.ID
		}
	}
}

// TestCoreModerationIsNotSwitchable is the safety invariant: the actions
// that make this a moderation bot at all must have no kill switch, so no
// button press can leave a group defenceless or lock its owner out of
// /setup and /panel.
func TestCoreModerationIsNotSwitchable(t *testing.T) {
	for _, cmd := range []string{
		"ban", "unban", "mute", "unmute", "kick", "warn", "unwarn",
		"del", "purge", "lock", "unlock", "pin", "unpin",
		"setup", "panel", "superpanel", "help", "promote", "demote",
	} {
		if owner, owned := FeatureForCommand(cmd); owned {
			t.Errorf("core command %q is switchable via feature %q — it must never be", cmd, owner)
		}
	}
}

// TestFeatureForX_UnknownIsUnowned pins the "unclaimed means always
// available" rule every gate relies on.
func TestFeatureForX_UnknownIsUnowned(t *testing.T) {
	if _, ok := FeatureForCommand("no_such_command"); ok {
		t.Error("an unknown command must be unowned (always available)")
	}
	if _, ok := FeatureForToggle("no_such_toggle"); ok {
		t.Error("an unknown toggle must be unowned")
	}
	if _, ok := FeatureForRoute("pnl:nonexistent"); ok {
		t.Error("an unknown route must be unowned")
	}
}

// TestValid rejects ids that are not real features, so a stale button or
// hand-typed value cannot persist a switch for something nonexistent.
func TestValid(t *testing.T) {
	if !Valid(Tabchi) {
		t.Error("Tabchi should be a valid feature id")
	}
	if Valid(ID("made_up")) {
		t.Error("a nonexistent id must not validate")
	}
}

// TestNilStore_FailsOpen: a Store with no Mongo (unit tests, or a
// service built without one) must report everything enabled rather than
// silently disabling the whole bot.
func TestNilStore_FailsOpen(t *testing.T) {
	var s *Store
	if !s.IsEnabled(t.Context(), Tabchi) {
		t.Error("a nil Store must fail open")
	}
	if !s.CommandEnabled(t.Context(), "lottery") {
		t.Error("a nil Store must allow every command")
	}
	if !s.ToggleEnabled(t.Context(), "tabchi") {
		t.Error("a nil Store must allow every toggle")
	}
	if !s.RouteEnabled(t.Context(), "pnl:rq") {
		t.Error("a nil Store must allow every route")
	}
}
