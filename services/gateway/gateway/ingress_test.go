package gateway

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
)

// fakeIngressRegistry is an in-memory stand-in for the real Redis-backed
// registry, recording every call so tests can assert allowIngress never
// skips it — the entire point of removing the old in-process TTL cache
// (see ingress.go's allowIngress doc comment) is that every gateway
// instance always asks the shared registry directly instead of trusting a
// locally memoized answer.
type fakeIngressRegistry struct {
	calls int
	owned bool
	err   error
}

func (f *fakeIngressRegistry) AcquireOrRenewIngress(ctx context.Context, groupID, botID int64, leaseTTL time.Duration) (bool, error) {
	f.calls++
	if f.err != nil {
		return false, f.err
	}
	return f.owned, nil
}

func TestAllowIngress_NilRegistryAlwaysAllows(t *testing.T) {
	if !allowIngress(context.Background(), nil, 1, time.Second, 42, false, true, logger.Nop()) {
		t.Fatal("expected nil registry (single-bot/dev mode) to always allow")
	}
}

func TestAllowIngress_BypassOrUnresolvedGroupSkipsRegistry(t *testing.T) {
	reg := &fakeIngressRegistry{owned: false}

	if !allowIngress(context.Background(), reg, 1, time.Second, 42, true, true, logger.Nop()) {
		t.Fatal("expected bypass=true to allow without consulting the registry")
	}
	if !allowIngress(context.Background(), reg, 1, time.Second, 0, false, false, logger.Nop()) {
		t.Fatal("expected probeOK=false to allow without consulting the registry")
	}
	if reg.calls != 0 {
		t.Fatalf("expected registry to be skipped on bypass/unresolved-group paths, got %d calls", reg.calls)
	}
}

// TestAllowIngress_AlwaysConsultsRegistry proves every eligible update is
// checked against the real (fake, here) lease-owning registry — nothing
// short-circuits repeated calls for the same group the way the old
// in-process ownershipCache used to for up to GATEWAY_INGRESS_CACHE_TTL.
func TestAllowIngress_AlwaysConsultsRegistry(t *testing.T) {
	reg := &fakeIngressRegistry{owned: true}

	const n = 5
	for i := 0; i < n; i++ {
		if !allowIngress(context.Background(), reg, 1, time.Second, 42, false, true, logger.Nop()) {
			t.Fatalf("call %d: expected owned=true to allow", i)
		}
	}
	if reg.calls != n {
		t.Fatalf("expected the registry to be consulted on every call (no caching), got %d calls for %d updates", reg.calls, n)
	}

	reg.owned = false
	if allowIngress(context.Background(), reg, 1, time.Second, 42, false, true, logger.Nop()) {
		t.Fatal("expected owned=false to drop the update")
	}
	if reg.calls != n+1 {
		t.Fatalf("expected the flipped ownership answer to be picked up immediately (no stale cached true), got %d calls", reg.calls)
	}
}

func TestAllowIngress_RegistryErrorFailsOpen(t *testing.T) {
	reg := &fakeIngressRegistry{err: errors.New("redis unavailable")}
	if !allowIngress(context.Background(), reg, 1, time.Second, 42, false, true, logger.Nop()) {
		t.Fatal("expected a registry error to fail open (allow through) rather than blackhole the group")
	}
}
