package dispatcher

import (
	"time"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
)

// Config holds all tunable parameters for the Dispatcher service.
//
// Environment variables:
//
//	DISPATCHER_CONSUMER        (default: "dispatcher")     Durable consumer name
//	DISPATCHER_ACK_WAIT        (default: 30s)              NATS ack timeout
//	DISPATCHER_MAX_DELIVER     (default: 5)                Max redeliver attempts
//	DISPATCHER_MAX_ACK_PENDING (default: 2000)             Max unacknowledged msgs
type Config struct {
	ConsumerName  string
	AckWait       time.Duration
	MaxDeliver    int
	MaxAckPending int
}

func LoadConfig() *Config {
	return &Config{
		ConsumerName:  sharedcfg.Env("DISPATCHER_CONSUMER", "dispatcher"),
		AckWait:       sharedcfg.Duration("DISPATCHER_ACK_WAIT", 30*time.Second),
		MaxDeliver:    sharedcfg.Int("DISPATCHER_MAX_DELIVER", 5),
		MaxAckPending: sharedcfg.Int("DISPATCHER_MAX_ACK_PENDING", 2000),
	}
}
