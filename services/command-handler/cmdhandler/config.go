package cmdhandler

import (
	"time"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
)

// Config holds all tunable parameters for the Command Handler service.
//
// Environment variables:
//
//	CMD_CONSUMER               (default: "command-handler")  Durable consumer name
//	CMD_ACK_WAIT               (default: 30s)                NATS ack timeout
//	CMD_MAX_DELIVER            (default: 5)                  Max redeliver attempts
//	CMD_MAX_ACK_PENDING        (default: 500)                Max unacknowledged msgs
//	CMD_DEFAULT_WARN_LIMIT     (default: 3)                  Warns before auto-ban
//	REDIS_DEDUP_TTL            (default: 120s)               Dedup key TTL
type Config struct {
	ConsumerName     string
	AckWait          time.Duration
	MaxDeliver       int
	MaxAckPending    int
	DefaultWarnLimit int
	DedupTTL         time.Duration
}

func LoadConfig() *Config {
	return &Config{
		ConsumerName:     sharedcfg.Env("CMD_CONSUMER", "command-handler"),
		AckWait:          sharedcfg.Duration("CMD_ACK_WAIT", 30*time.Second),
		MaxDeliver:       sharedcfg.Int("CMD_MAX_DELIVER", 5),
		MaxAckPending:    sharedcfg.Int("CMD_MAX_ACK_PENDING", 500),
		DefaultWarnLimit: sharedcfg.Int("CMD_DEFAULT_WARN_LIMIT", 3),
		DedupTTL:         sharedcfg.Duration("REDIS_DEDUP_TTL", 120*time.Second),
	}
}
