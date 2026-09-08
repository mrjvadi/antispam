package redisstore

import (
	"context"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// realIngressTestRedis mirrors realVisibilityTestRedis's own
// localhost:6379-or-skip-cleanly pattern (see that helper's comment for why
// this is duplicated per-file rather than shared).
func realIngressTestRedis(t *testing.T) *Store {
	t.Helper()
	addr := "localhost:6379"
	client := redis.NewClient(&redis.Options{Addr: addr, DialTimeout: time.Second})
	if err := client.Ping(context.Background()).Err(); err != nil {
		client.Close()
		t.Skipf("Redis not available: %v", err)
	}
	client.Close()
	return New(addr, "", 0, 0, 0)
}

func TestAcquireOrRenewIngress_FreshAcquireThenRenewThenContested(t *testing.T) {
	s := realIngressTestRedis(t)
	ctx := context.Background()
	// Unique per run so repeated executions never collide on a leftover key.
	groupID := time.Now().UnixNano()
	const botA, botB = int64(111), int64(222)

	owned, fresh, token1, err := s.AcquireOrRenewIngress(ctx, groupID, botA, time.Minute)
	if err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	if !owned || !fresh {
		t.Fatalf("first acquire: owned=%v fresh=%v, want owned=true fresh=true", owned, fresh)
	}
	if token1 == 0 {
		t.Error("expected a non-zero fencing token on fresh acquire")
	}

	// Same bot calling again renews rather than re-acquiring: fresh=false,
	// same fencing token.
	owned, fresh, token2, err := s.AcquireOrRenewIngress(ctx, groupID, botA, time.Minute)
	if err != nil {
		t.Fatalf("renew: %v", err)
	}
	if !owned || fresh {
		t.Fatalf("renew: owned=%v fresh=%v, want owned=true fresh=false", owned, fresh)
	}
	if token2 != token1 {
		t.Errorf("renew changed fencing token: got %d, want unchanged %d", token2, token1)
	}

	// A different bot must be rejected while botA's lease is still live.
	owned, fresh, _, err = s.AcquireOrRenewIngress(ctx, groupID, botB, time.Minute)
	if err != nil {
		t.Fatalf("contested acquire: %v", err)
	}
	if owned || fresh {
		t.Fatalf("contested acquire: owned=%v fresh=%v, want owned=false fresh=false", owned, fresh)
	}
}

func TestAcquireOrRenewIngress_ExpiredLeaseIsReacquirableByAnyone(t *testing.T) {
	s := realIngressTestRedis(t)
	ctx := context.Background()
	groupID := time.Now().UnixNano() + 1
	const botA, botB = int64(333), int64(444)

	if _, _, _, err := s.AcquireOrRenewIngress(ctx, groupID, botA, 50*time.Millisecond); err != nil {
		t.Fatalf("initial acquire: %v", err)
	}

	time.Sleep(150 * time.Millisecond) // let the short lease expire

	owned, fresh, token, err := s.AcquireOrRenewIngress(ctx, groupID, botB, time.Minute)
	if err != nil {
		t.Fatalf("re-acquire after expiry: %v", err)
	}
	if !owned || !fresh {
		t.Fatalf("re-acquire after expiry: owned=%v fresh=%v, want owned=true fresh=true", owned, fresh)
	}
	if token == 0 {
		t.Error("expected a fresh fencing token on re-acquire after expiry")
	}
}
