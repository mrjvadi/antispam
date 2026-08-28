package pgstore

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/logger"
)

// federation_test.go pins the federation public_id generation/collision-
// retry logic added in response to direct user feedback ("شناسه از ۱ نباشه
// بیاد یه UUID ۱۰ کاراکتری" — the id shown by /newfed must not be the bare
// sequential federations.id). generateUniqueFederationPublicID is
// factored out of CreateFederation specifically so this behavior is
// testable without a live Postgres unique constraint — a fake `attempt`
// callback stands in for the real INSERT.

// TestNewFederationPublicID_LengthAndAlphabet pins the format itself: 10
// characters, every one drawn from the documented alphabet (which
// deliberately excludes 0/O/1/l/I).
func TestNewFederationPublicID_LengthAndAlphabet(t *testing.T) {
	for i := 0; i < 200; i++ {
		code, err := newFederationPublicID()
		if err != nil {
			t.Fatalf("newFederationPublicID() error: %v", err)
		}
		if len(code) != federationPublicIDLength {
			t.Fatalf("len(code) = %d, want %d (code %q)", len(code), federationPublicIDLength, code)
		}
		for _, r := range code {
			if !strings.ContainsRune(federationPublicIDAlphabet, r) {
				t.Fatalf("code %q contains character %q outside federationPublicIDAlphabet", code, r)
			}
		}
		for _, ambiguous := range []rune{'0', 'O', '1', 'l', 'I'} {
			if strings.ContainsRune(code, ambiguous) {
				t.Errorf("code %q contains ambiguous character %q, which the alphabet should exclude", code, ambiguous)
			}
		}
	}
}

// TestNewFederationPublicID_NotConstant guards against a degenerate
// generator (e.g. always returning the same code) — extremely unlikely
// to collide by chance across 50 draws from a 56-character alphabet if
// the RNG is actually being used.
func TestNewFederationPublicID_NotConstant(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		code, err := newFederationPublicID()
		if err != nil {
			t.Fatalf("newFederationPublicID() error: %v", err)
		}
		seen[code] = true
	}
	if len(seen) < 45 {
		t.Errorf("got only %d distinct codes out of 50 draws — generator looks degenerate", len(seen))
	}
}

// TestGenerateUniqueFederationPublicID_SucceedsFirstTry is the common
// case: attempt never reports a collision, so exactly one code is
// generated and returned.
func TestGenerateUniqueFederationPublicID_SucceedsFirstTry(t *testing.T) {
	calls := 0
	code, err := generateUniqueFederationPublicID(func(c string) error {
		calls++
		return nil
	})
	if err != nil {
		t.Fatalf("generateUniqueFederationPublicID() error: %v", err)
	}
	if calls != 1 {
		t.Errorf("attempt called %d times, want 1", calls)
	}
	if len(code) != federationPublicIDLength {
		t.Errorf("len(code) = %d, want %d", len(code), federationPublicIDLength)
	}
}

// TestGenerateUniqueFederationPublicID_RetriesOnCollision is the actual
// collision-retry loop: the first two candidate codes are rejected as
// already-taken (errFederationPublicIDCollision, the same sentinel
// isUniqueViolation maps a real Postgres unique_violation to), and the
// loop must retry with a fresh code each time rather than giving up or
// reusing the rejected one.
func TestGenerateUniqueFederationPublicID_RetriesOnCollision(t *testing.T) {
	var seen []string
	attempts := 0
	code, err := generateUniqueFederationPublicID(func(c string) error {
		attempts++
		seen = append(seen, c)
		if attempts <= 2 {
			return errFederationPublicIDCollision
		}
		return nil
	})
	if err != nil {
		t.Fatalf("generateUniqueFederationPublicID() error: %v", err)
	}
	if attempts != 3 {
		t.Fatalf("attempt called %d times, want 3 (2 collisions + 1 success)", attempts)
	}
	if code != seen[2] {
		t.Errorf("returned code %q does not match the third (successful) candidate %q", code, seen[2])
	}
	if seen[0] == seen[1] || seen[1] == seen[2] {
		t.Errorf("retry loop reused a candidate code instead of generating a fresh one: %v", seen)
	}
}

// TestGenerateUniqueFederationPublicID_GivesUpAfterMaxAttempts proves the
// loop is bounded — a persistently colliding attempt callback (e.g. a
// broken RNG) must not spin forever.
func TestGenerateUniqueFederationPublicID_GivesUpAfterMaxAttempts(t *testing.T) {
	attempts := 0
	_, err := generateUniqueFederationPublicID(func(c string) error {
		attempts++
		return errFederationPublicIDCollision
	})
	if err == nil {
		t.Fatal("expected an error after exhausting all attempts, got nil")
	}
	if attempts != federationPublicIDMaxAttempts {
		t.Errorf("attempt called %d times, want exactly %d (federationPublicIDMaxAttempts)", attempts, federationPublicIDMaxAttempts)
	}
}

// TestGenerateUniqueFederationPublicID_NonCollisionErrorStopsImmediately
// makes sure a real error (e.g. a dropped DB connection) is NOT treated
// as a retryable collision — it must propagate immediately, unretried.
func TestGenerateUniqueFederationPublicID_NonCollisionErrorStopsImmediately(t *testing.T) {
	wantErr := errors.New("boom: connection reset")
	attempts := 0
	_, err := generateUniqueFederationPublicID(func(c string) error {
		attempts++
		return wantErr
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want it to wrap %v", err, wantErr)
	}
	if attempts != 1 {
		t.Errorf("attempt called %d times, want 1 (a non-collision error must not be retried)", attempts)
	}
}

// TestGetFederationByPublicID_NoLivePostgresDoesNotPanic covers
// GetFederationByPublicID's lookup behavior the same way this codebase's
// own services/command-handler/cmdhandler/globaladmin_test.go covers
// pgstore calls without a live database: pgstore.New never dials
// (sql.Open is lazy), so this exercises the real query path and proves it
// surfaces an ordinary connection error rather than panicking — the
// nil/found-vs-not-found branch itself (sql.ErrNoRows -> nil, nil) is
// exact same shape as GetFederation's own pre-existing, already-covered-
// by-production-use pattern, and a real "found" case needs a live
// Postgres this project's tests/integration convention skips when
// unreachable rather than faking.
func TestGetFederationByPublicID_NoLivePostgresDoesNotPanic(t *testing.T) {
	// Pin the DSN to a port nothing listens on, deterministically, rather
	// than relying on whatever Postgres (if any) happens to be reachable
	// on this machine's default localhost:5432 — some dev/CI hosts do run
	// one, which would make this test's outcome depend on ambient
	// environment instead of the code under test.
	t.Setenv("POSTGRES_HOST", "127.0.0.1")
	t.Setenv("POSTGRES_PORT", "1") // reserved port, nothing binds here

	s, err := New(logger.Nop())
	if err != nil {
		t.Fatalf("pgstore.New must not fail without dialing: %v", err)
	}
	defer s.Close()

	fed, err := s.GetFederationByPublicID(context.Background(), "fK7dQ9xR2m")
	if err == nil {
		t.Fatal("expected a connection error against an unreachable database, got nil")
	}
	if fed != nil {
		t.Errorf("fed = %+v, want nil on error", fed)
	}
}

// TestIsUniqueViolation_NonPqErrorIsFalse guards the type-assertion path:
// an arbitrary error (not a *pq.Error) must never be mistaken for a
// unique-constraint violation.
func TestIsUniqueViolation_NonPqErrorIsFalse(t *testing.T) {
	if isUniqueViolation(errors.New("some other failure")) {
		t.Error("isUniqueViolation(plain error) = true, want false")
	}
	if isUniqueViolation(nil) {
		t.Error("isUniqueViolation(nil) = true, want false")
	}
}
