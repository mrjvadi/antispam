package cmdhandler

import (
	"fmt"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/locale"
)

// titles_test.go pins the rules from 2026-08-22: the root admin's standing
// is automatic and untouchable, and titling an admin is the root's call.

// TestRootAdminTitleIsNotSettable — the root's standing must not depend on
// anyone remembering to set it, and nobody may rewrite it.
func TestRootAdminTitleIsNotSettable(t *testing.T) {
	h := &Handler{rootSuperAdminIDs: map[int64]struct{}{7631742375: {}}}

	if !h.isRootSuperAdmin(7631742375) {
		t.Fatal("the configured root admin is not recognised as root")
	}

	allowed, reason := h.mayTitleTarget(t.Context(), -100123, 5644660642, 7631742375)
	if allowed {
		t.Error("a non-root user was allowed to retitle the root admin")
	}
	if reason != "cmd.settitle_denied_root" {
		t.Errorf("refusal reason = %q, want cmd.settitle_denied_root", reason)
	}
}

// TestRootMayTitleAnyone is the other half: the restriction reserves the
// decision for the root, it does not block them.
func TestRootMayTitleAnyone(t *testing.T) {
	h := &Handler{rootSuperAdminIDs: map[int64]struct{}{7631742375: {}}}
	allowed, reason := h.mayTitleTarget(t.Context(), -100123, 7631742375, 5644660642)
	if !allowed {
		t.Errorf("the root admin was refused (%q); they must be able to title anyone", reason)
	}
}

// TestEveryCasualGreetingExists guards the one thing that would show a user
// a raw key: locale.T returns the key itself when it is missing, so if
// botCasualGreetings ever exceeds the number of lines in the catalog, «ربات»
// answers with the literal text "cmd.bot_casual_7".
func TestEveryCasualGreetingExists(t *testing.T) {
	for _, lang := range []locale.Lang{locale.Fa, locale.En} {
		for i := 1; i <= botCasualGreetings; i++ {
			key := fmt.Sprintf("cmd.bot_casual_%d", i)
			if got := locale.TPlain(lang, key); got == key {
				t.Errorf("%s[%q] is missing — the bot would reply with the key itself", lang, key)
			}
		}
	}
	// And nothing beyond the count, which would be a line nobody ever sees.
	extra := fmt.Sprintf("cmd.bot_casual_%d", botCasualGreetings+1)
	if got := locale.TPlain(locale.Fa, extra); got != extra {
		t.Errorf("%q exists in the catalog but botCasualGreetings is %d, so it is never picked",
			extra, botCasualGreetings)
	}
}

// TestRandomCasualGreetingKeyStaysInRange — the picker must never build a
// key outside the range the catalog actually has.
func TestRandomCasualGreetingKeyStaysInRange(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		k := randomCasualGreetingKey()
		if got := locale.TPlain(locale.Fa, k); got == k {
			t.Fatalf("picker produced %q, which is not in the catalog", k)
		}
		seen[k] = true
	}
	if len(seen) < 2 {
		t.Errorf("200 picks produced %d distinct greeting(s) — the reply is not varying", len(seen))
	}
}
