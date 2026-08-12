package utilitymarket

import (
	"time"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
)

// Config holds all tunable parameters for the Utility & Market service.
//
// Environment variables:
//
//	UTILITY_CONSUMER           (default: "utility-market")  Durable consumer name
//	UTILITY_ACK_WAIT           (default: 30s)               NATS ack timeout
//	UTILITY_MAX_DELIVER        (default: 5)                 Max redeliver attempts
//	UTILITY_MAX_ACK_PENDING    (default: 500)               Max unacknowledged msgs
type Config struct {
	ConsumerName  string
	AckWait       time.Duration
	MaxDeliver    int
	MaxAckPending int
}

func LoadConfig() *Config {
	return &Config{
		ConsumerName:  sharedcfg.Env("UTILITY_CONSUMER", "utility-market"),
		AckWait:       sharedcfg.Duration("UTILITY_ACK_WAIT", 30*time.Second),
		MaxDeliver:    sharedcfg.Int("UTILITY_MAX_DELIVER", 5),
		MaxAckPending: sharedcfg.Int("UTILITY_MAX_ACK_PENDING", 500),
	}
}
