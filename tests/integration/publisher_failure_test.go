package integration_test

import (
	"context"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/stretchr/testify/require"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/natsclient"
	"github.com/mrjvadi/antispamV2/shared/publisher"
)

// TestPublisherReturnsPublishFailure guards the contract used by consumers:
// a failed durable publish must be observable by the handler before it ACKs
// its source message. An invalid subject is rejected synchronously by NATS,
// so this does not depend on a Telegram or downstream service.
func TestPublisherReturnsPublishFailure(t *testing.T) {
	nc, err := nats.Connect(natsURL, nats.Timeout(2*time.Second))
	if err != nil {
		t.Skipf("NATS not available — run: docker compose up nats: %v", err)
	}
	defer nc.Close()

	js, err := natsclient.BootstrapStream(context.Background(), nc)
	if err != nil {
		t.Skipf("NATS JetStream unavailable: %v", err)
	}

	pub := publisher.New(js, 500*time.Millisecond, logger.Nop())
	err = pub.Publish(context.Background(), "invalid subject", map[string]string{"test": "failure"})
	require.Error(t, err, "publisher must expose invalid-subject failure to the consumer")
}
