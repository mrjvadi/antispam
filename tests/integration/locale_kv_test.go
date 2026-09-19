package integration_test

import (
	"context"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/stretchr/testify/require"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/natsclient"
)

// TestLocaleCatalogPublishAndWatch exercises the real distribution path
// (shared/locale/kv.go): locale-service calls PublishCatalog, every other
// service calls Watch. Needs real JetStream — a KV bucket has no useful
// fake, and this is exactly the wiring most likely to silently break (a
// typo in the bucket/key name, a KV API version mismatch) without ever
// failing a build.
func TestLocaleCatalogPublishAndWatch(t *testing.T) {
	nc, err := nats.Connect(natsURL, nats.Timeout(2*time.Second))
	if err != nil {
		t.Skipf("NATS not available — run: docker compose up nats: %v", err)
	}
	defer nc.Close()

	ctx := t.Context()

	js, err := natsclient.BootstrapStream(ctx, nc)
	if err != nil {
		t.Skipf("NATS JetStream unavailable: %v", err)
	}
	// Start from a clean bucket so a previous test run's leftover value
	// can't make this test pass for the wrong reason.
	_ = js.DeleteKeyValue(ctx, locale.CatalogKVBucket)

	watchCtx, watchCancel := context.WithCancel(ctx)
	defer watchCancel()
	locale.Watch(watchCtx, js, logger.Nop())

	// Watch runs in its own goroutine and binds the bucket asynchronously;
	// give it a moment before the first publish so this test isn't racing
	// bucket creation on a slow CI runner.
	time.Sleep(200 * time.Millisecond)

	err = locale.PublishCatalog(ctx, js, map[locale.Lang]map[string]string{
		locale.Fa: {"cmd.panel_close": "KV-PUBLISHED"},
	})
	require.NoError(t, err, "PublishCatalog must succeed against a live JetStream")

	applied := false
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if locale.T(locale.Fa, "cmd.panel_close") == "KV-PUBLISHED" {
			applied = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !applied {
		t.Fatalf("watcher never applied the published catalog within 5s")
	}

	// A key the published payload never mentioned must still fall back to
	// the embedded default — PublishCatalog/Watch layer onto the baseline,
	// they never truncate it down to only what was just sent.
	if got := locale.T(locale.Fa, "cmd.panel_no_permission"); got == "" || got == "cmd.panel_no_permission" {
		t.Fatalf("a key absent from the published payload lost its embedded default: got %q", got)
	}

	_ = js.DeleteKeyValue(ctx, locale.CatalogKVBucket)
}
