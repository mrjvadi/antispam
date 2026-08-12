package actionworker

import (
	"fmt"
	"strings"
	"time"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
)

// Config holds all tunable parameters for the Action Worker service.
//
// Environment variables:
//
//	ACTION_CONSUMER            (default: "action-worker")   Durable consumer name
//	ACTION_ACK_WAIT            (default: 30s)               NATS ack timeout
//	ACTION_MAX_DELIVER         (default: 5)                 Max redeliver attempts
//	ACTION_MAX_ACK_PENDING     (default: 2000)              Max unacknowledged msgs
//	ACTION_API_TIMEOUT         (default: 15s)               Per Telegram API call timeout
//	ACTION_STATS_INTERVAL      (default: 5s)                Bot stats report interval
//	BOT_TOKENS                 (required*)                  Comma-separated bot tokens
//	BOT_TOKEN                  (required*)                  Single bot token fallback
//	AUTO_DELETE_SECS           (default: 0)                 Auto-delete bot warn/reply messages after N seconds (0 = disabled)
//
// * At least one of BOT_TOKENS or BOT_TOKEN must be set.
type Config struct {
	ConsumerName   string
	AckWait        time.Duration
	MaxDeliver     int
	MaxAckPending  int
	APITimeout     time.Duration
	StatsInterval  time.Duration
	BotTokens      []string
	AutoDeleteSecs int
}

func LoadConfig() (*Config, error) {
	rawTokens := sharedcfg.Env("BOT_TOKENS", sharedcfg.Env("BOT_TOKEN", ""))
	tokens := parseTokens(rawTokens)

	cfg := &Config{
		ConsumerName:   sharedcfg.Env("ACTION_CONSUMER", "action-worker"),
		AckWait:        sharedcfg.Duration("ACTION_ACK_WAIT", 30*time.Second),
		MaxDeliver:     sharedcfg.Int("ACTION_MAX_DELIVER", 5),
		MaxAckPending:  sharedcfg.Int("ACTION_MAX_ACK_PENDING", 2000),
		APITimeout:     sharedcfg.Duration("ACTION_API_TIMEOUT", 15*time.Second),
		StatsInterval:  sharedcfg.Duration("ACTION_STATS_INTERVAL", 5*time.Second),
		BotTokens:      tokens,
		AutoDeleteSecs: sharedcfg.Int("AUTO_DELETE_SECS", 0),
	}

	if len(cfg.BotTokens) == 0 {
		return nil, fmt.Errorf("BOT_TOKENS or BOT_TOKEN is required")
	}
	if cfg.MaxAckPending < 1 {
		return nil, fmt.Errorf("ACTION_MAX_ACK_PENDING must be >= 1")
	}

	return cfg, nil
}

func parseTokens(raw string) []string {
	var out []string
	for _, t := range strings.Split(raw, ",") {
		if s := strings.TrimSpace(t); s != "" {
			out = append(out, s)
		}
	}
	return out
}
