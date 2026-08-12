package eventsmanager

import (
	"time"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
)

// Config holds all tunable parameters for the Events Manager service.
//
// Environment variables:
//
//	EVENTS_CONSUMER            (default: "events-manager")  Durable consumer name
//	EVENTS_ACK_WAIT            (default: 30s)               NATS ack timeout
//	EVENTS_MAX_DELIVER         (default: 5)                 Max redeliver attempts
//	EVENTS_MAX_ACK_PENDING     (default: 500)               Max unacknowledged msgs
//	WELCOME_NEW_MEMBERS        (default: false)             Send welcome message on join
//	KICK_UNKNOWN_BOTS          (default: false)             Auto-kick unwhitelisted bots
//	BOT_WHITELIST_IDS          (default: "")                Comma-separated allowed bot IDs
type Config struct {
	ConsumerName      string
	AckWait           time.Duration
	MaxDeliver        int
	MaxAckPending     int
	WelcomeNewMembers bool
	KickUnknownBots   bool
	BotWhitelistIDs   string
}

func LoadConfig() *Config {
	return &Config{
		ConsumerName:      sharedcfg.Env("EVENTS_CONSUMER", "events-manager"),
		AckWait:           sharedcfg.Duration("EVENTS_ACK_WAIT", 30*time.Second),
		MaxDeliver:        sharedcfg.Int("EVENTS_MAX_DELIVER", 5),
		MaxAckPending:     sharedcfg.Int("EVENTS_MAX_ACK_PENDING", 500),
		WelcomeNewMembers: sharedcfg.Bool("WELCOME_NEW_MEMBERS", false),
		KickUnknownBots:   sharedcfg.Bool("KICK_UNKNOWN_BOTS", false),
		BotWhitelistIDs:   sharedcfg.Env("BOT_WHITELIST_IDS", ""),
	}
}
