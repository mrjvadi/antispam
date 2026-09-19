package commands_test

import (
	"testing"

	"github.com/mrjvadi/antispamV2/shared/commands"
)

func TestResolve(t *testing.T) {
	tests := []struct {
		raw    string
		wantID commands.ID
		wantOK bool
	}{
		{"ban", commands.Ban, true},
		{"بن", commands.Ban, true},
		{"kick", commands.Kick, true},
		{"اخراج", commands.Kick, true},
		{"setforward", commands.SetForward, true},
		// "فوروارد" (and "قفل فوروارد") used to also be SetForward's own
		// Persian triggers, colliding with the generic "قفل <lock name>"
		// grammar (commands.Lock + resolveLockCommand's "فوروارد" lock
		// name) — found live 2026-08-29, see reload_test.go's own
		// "forward lock no longer shadowed by setforward" case for the
		// full story. Removed here: a bare "فوروارد" resolves to nothing
		// now, exactly like every other lock name does on its own with no
		// "قفل" prefix (e.g. "لینک" alone isn't a command either).
		{"فوروارد", "", false},
		{"price", commands.Price, true},
		{"قیمت", commands.Price, true},
		{"SetAutoLock", commands.NightMode, true},
		{"حذف قفل خودکار", commands.RemAutoLock, true},
		{"وضعیت قفل خودکار", commands.AutoLockStatus, true},
		{"حداکثر کاراکتر", commands.SetMaxTextLength, true},
		{"FloodCount", commands.SetFloodMax, true},
		{"BAN", commands.Ban, true}, // case-insensitive
		{"totally-unknown-command", "", false},
		{"", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.raw, func(t *testing.T) {
			id, ok := commands.Resolve(tt.raw)
			if ok != tt.wantOK {
				t.Fatalf("Resolve(%q) ok = %v, want %v", tt.raw, ok, tt.wantOK)
			}
			if ok && id != tt.wantID {
				t.Fatalf("Resolve(%q) = %q, want %q", tt.raw, id, tt.wantID)
			}
		})
	}
}

// TestResolve_PlanO13PhaseA_PersianTriggersAdded covers plan 043 (Plan 013
// Phase A inventory): 7 commands (unban/unmute/unwarn/pin/unpin/rules/
// report) had an English trigger but no Persian one — a real gap the
// inventory surfaced, fixed by adding one fa trigger word each to
// shared/commands/triggers.json.
func TestResolve_PlanO13PhaseA_PersianTriggersAdded(t *testing.T) {
	tests := []struct {
		raw    string
		wantID commands.ID
	}{
		// The original ZWNJ-joined single-word triggers here ("رفع‌بن"
		// etc.) were replaced 2026-08-13 with plain-space multi-word
		// phrases (ZWNJ is genuinely hard to type on most keyboards) —
		// Resolve does exact-string lookup, so it never treated ZWNJ and
		// a plain space as equivalent; this test now checks the actual
		// current trigger data instead of the word it was already
		// replaced by. The multi-word phrases resolve correctly now
		// because of the same day's ResolveText fix — see
		// tests/unit/dispatcher's TestParseCommand for that half.
		{"رفع بن", commands.Unban},
		{"رفع سکوت", commands.Unmute},
		{"رفع اخطار", commands.Unwarn},
		{"پین", commands.Pin},
		{"حذف پین", commands.Unpin},
		{"قوانین", commands.Rules},
		{"گزارش", commands.Report},
	}
	for _, tt := range tests {
		t.Run(tt.raw, func(t *testing.T) {
			id, ok := commands.Resolve(tt.raw)
			if !ok {
				t.Fatalf("Resolve(%q) ok = false, want true", tt.raw)
			}
			if id != tt.wantID {
				t.Fatalf("Resolve(%q) = %q, want %q", tt.raw, id, tt.wantID)
			}
		})
	}
}

// A canonical ID must resolve to itself — dispatcher publishes IDs, and
// downstream consumers (or re-entrant helpers like command-handler's
// requiredPermission) must be able to run the same value through Resolve
// again without special-casing "already resolved" input.
func TestResolveRoundTripsCanonicalID(t *testing.T) {
	for _, id := range []commands.ID{commands.Ban, commands.Setup, commands.SetTitle, commands.Price} {
		got, ok := commands.Resolve(string(id))
		if !ok || got != id {
			t.Fatalf("Resolve(%q) = (%q, %v), want (%q, true)", id, got, ok, id)
		}
	}
}

func TestGetRoute(t *testing.T) {
	if spec, ok := commands.Get(commands.Ban); !ok || spec.Route != commands.RouteCommand {
		t.Fatalf("Ban should route to RouteCommand, got %+v (ok=%v)", spec, ok)
	}
	if spec, ok := commands.Get(commands.Price); !ok || spec.Route != commands.RouteUtility {
		t.Fatalf("Price should route to RouteUtility, got %+v (ok=%v)", spec, ok)
	}
}

// TestTargetShape locks in plan 008 §5.2/§5.3's fix: /lock and /unlock are
// group-scoped (must never try to resolve a target user), and /del, /pin,
// /unpin, /report act on a specific message (ReplyToID), never a target
// user or the command's own message id. A regression here is exactly the
// bug class that made "/lock" with no argument silently no-op forever.
func TestTargetShape(t *testing.T) {
	tests := []struct {
		id   commands.ID
		want commands.TargetShape
	}{
		{commands.Lock, commands.TargetNone},
		{commands.Unlock, commands.TargetNone},
		{commands.Rules, commands.TargetNone},
		{commands.Delete, commands.TargetMessage},
		{commands.Pin, commands.TargetMessage},
		{commands.Unpin, commands.TargetMessage},
		{commands.Report, commands.TargetMessage},
		// Ban is the default/zero-value case — never explicitly set in the
		// registry, so this also guards TargetUser staying the zero value
		// (any future command added without a Target: line must keep
		// today's resolveTarget behavior, not silently become group-scoped).
		{commands.Ban, commands.TargetUser},
		{commands.Warn, commands.TargetUser},
		{commands.Unwarn, commands.TargetUser},
	}
	for _, tt := range tests {
		t.Run(string(tt.id), func(t *testing.T) {
			spec, ok := commands.Get(tt.id)
			if !ok {
				t.Fatalf("Get(%q) not found", tt.id)
			}
			if spec.Target != tt.want {
				t.Fatalf("Get(%q).Target = %v, want %v", tt.id, spec.Target, tt.want)
			}
		})
	}
}

// TestPinUnpinRequireRealPermission guards against permNone's documented
// fallback-to-PermBan default silently applying to Pin/Unpin: both must
// require the real, named PermPin capability (groupsettings.CanPin), not
// an admin's more general ban permission.
func TestPinUnpinRequireRealPermission(t *testing.T) {
	for _, id := range []commands.ID{commands.Pin, commands.Unpin} {
		spec, ok := commands.Get(id)
		if !ok {
			t.Fatalf("Get(%q) not found", id)
		}
		if spec.Perm == 0 {
			t.Fatalf("%q.Perm is unset (0) — falls back to PermBan via requiredPermission, not a named pin capability", id)
		}
	}
}

// TestRulesReportArePublic guards the other half of the same fix: Rules and
// Report are intentionally permNone (public/read commands, bypassed
// entirely before command-handler's generic admin gate — see handler.go),
// not "unset and therefore PermBan" like Pin/Unpin used to be.
func TestRulesReportArePublic(t *testing.T) {
	for _, id := range []commands.ID{commands.Rules, commands.Report} {
		spec, ok := commands.Get(id)
		if !ok {
			t.Fatalf("Get(%q) not found", id)
		}
		if spec.Perm != 0 {
			t.Fatalf("%q.Perm = %d, want 0 (permNone) — must stay a public command", id, spec.Perm)
		}
	}
}
