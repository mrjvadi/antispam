package behavioranalyzer

import (
	"time"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
)

type Config struct {
	ConsumerName  string
	AckWait       time.Duration
	MaxDeliver    int
	MaxAckPending int
}

func LoadConfig() *Config {
	return &Config{
		ConsumerName:  sharedcfg.Env("BEHAVIOR_CONSUMER", "behavior-analyzer"),
		AckWait:       sharedcfg.Duration("BEHAVIOR_ACK_WAIT", 30*time.Second),
		MaxDeliver:    sharedcfg.Int("BEHAVIOR_MAX_DELIVER", 5),
		MaxAckPending: sharedcfg.Int("BEHAVIOR_MAX_ACK_PENDING", 500),
	}
}
