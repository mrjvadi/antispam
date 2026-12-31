package simulator

import (
	"testing"
	"time"
)

// Lease scenarios (owner requirement). Contract status: PROPOSED fake —
// no approved baseprog lease law/contract exists in this repo yet; these
// scenarios pin required behaviour and must be re-run against the real
// contract once baseprog approves it. Roles per scenario: capability
// specialist + tester + telegram specialist + defensive hacker (coordinator
// passes, not independent agents — see court sheet).
func TestAccountLeaseScenarios(t *testing.T) {
	now := time.Unix(1700000000, 0)
	f := NewFakeBaseprogLease("sim-account-1", "sim-account-2")
	f.Now = func() time.Time { return now }
	ckpt := func(name string) {
		evs := f.Events()
		t.Logf("CHECKPOINT lease-%s | roles=%s | events=%v", name, reviewRoles, evs[len(evs)-1:])
		for _, e := range evs {
			if e.Origin == "" {
				t.Errorf("lease event without origin: %+v", e)
			}
		}
	}

	// Normal: antispam takes exclusive lease (no TTL), uses it.
	anti, err := f.Acquire("sim-account-1", "antispam", 0)
	if err != nil {
		t.Fatalf("exclusive acquire: %v", err)
	}
	ckpt("exclusive-granted")
	if err := f.Use(anti); err != nil {
		t.Fatalf("use by holder: %v", err)
	}

	// Abuse/edge: second project tries same account during lease -> denied.
	if _, err := f.Acquire("sim-account-1", "other-project", time.Hour); err != ErrAccountLeased {
		t.Fatalf("second acquire during exclusive lease: got %v, want ErrAccountLeased", err)
	}
	ckpt("second-project-denied")
	// Even antispam itself re-acquiring is denied (no double-hold).
	if _, err := f.Acquire("sim-account-1", "antispam", 0); err != ErrAccountLeased {
		t.Fatalf("re-acquire by same project: got %v", err)
	}
	ckpt("double-hold-denied")
	// Unknown account denied with origin logged.
	if _, err := f.Acquire("sim-account-404", "antispam", 0); err != ErrAccountNotFound {
		t.Fatalf("unknown account: got %v", err)
	}
	ckpt("unknown-account-denied")

	// Fixed-period lease on account 2, expiry mid-work, then reassignment.
	other, err := f.Acquire("sim-account-2", "other-project", time.Hour)
	if err != nil {
		t.Fatalf("fixed-period acquire: %v", err)
	}
	ckpt("fixed-period-granted")
	now = now.Add(2 * time.Hour) // expires mid-work
	if err := f.Use(other); err != ErrLeaseExpired {
		t.Fatalf("use after expiry mid-work: got %v, want ErrLeaseExpired", err)
	}
	ckpt("expired-mid-work")
	// After expiry another project may take it; stale holder is fenced out.
	third, err := f.Acquire("sim-account-2", "third-project", time.Hour)
	if err != nil {
		t.Fatalf("reassign after expiry: %v", err)
	}
	ckpt("reassigned-after-expiry")
	if err := f.Use(other); err != ErrLeaseNotHeld {
		t.Fatalf("stale holder use after reassignment: got %v, want ErrLeaseNotHeld", err)
	}
	ckpt("stale-holder-fenced")
	if err := f.Release(other); err != ErrLeaseNotHeld {
		t.Fatalf("stale holder release: got %v", err)
	}
	ckpt("stale-release-denied")

	// Cancellation: holder releases, account becomes free immediately.
	if err := f.Release(third); err != nil {
		t.Fatalf("release: %v", err)
	}
	ckpt("released")
	if _, err := f.Acquire("sim-account-2", "antispam", 0); err != nil {
		t.Fatalf("acquire after release: %v", err)
	}
	ckpt("acquired-after-release")

	// Exclusive lease never expires by time alone.
	now = now.Add(365 * 24 * time.Hour)
	if err := f.Use(anti); err != nil {
		t.Fatalf("exclusive lease must not time-expire: %v", err)
	}
	if _, err := f.Acquire("sim-account-1", "other-project", 0); err != ErrAccountLeased {
		t.Fatalf("exclusive lease after 1y: got %v", err)
	}
	ckpt("exclusive-never-expires")
	t.Logf("LEASE TOTAL events=%d (all with origin; notification = event log, no real baseprog)", len(f.Events()))
}
