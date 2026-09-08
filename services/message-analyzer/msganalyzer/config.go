package msganalyzer

import (
	"time"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
)

// Config holds all tunable parameters for the Message Analyzer service.
//
// Environment variables:
//
//	ANALYZER_CONSUMER          (default: "message-analyzer")  Durable consumer name
//	ANALYZER_ACK_WAIT          (default: 30s)                 NATS ack timeout
//	ANALYZER_MAX_DELIVER       (default: 5)                   Max redeliver attempts
//	ANALYZER_MAX_ACK_PENDING   (default: 1000)                Max unacknowledged msgs
//	REDIS_DEDUP_TTL            (default: 120s)                Dedup key TTL
//	CROSS_GROUP_THRESHOLD      (default: 3)                   Groups before global ban
//	CROSS_GROUP_TTL            (default: 120s)                Cross-group window
//	LONG_TEXT_THRESHOLD        (default: 4000)                Rune count before flag
//	MAX_LINKS_ALLOWED          (default: 3)                   Links before link-spam
//	FLOOD_MAX_MSGS             (default: 10)                  Messages per window
//	FLOOD_WINDOW               (default: 10s)                 Flood detection window
//	PROFANITY_LIST_PATH        (default: "")                  Path to word list file
//	MAX_HASHTAGS_ALLOWED       (default: 5)                   System-default hashtags before hashtag-spam, when a group has no override
//	MSGANALYZER_TEXT_WORKER_COUNT   (default: 1)              Worker-pool size for the text (textCC) Consume() callback — plan 091 Phase 2
//	MSGANALYZER_MEDIA_WORKER_COUNT  (default: 1)              Worker-pool size for the media (mediaCC) Consume() callback — plan 091 Phase 2
//
// BlockForwarded and BlockInlineBots have no system-default env var: they are
// pure per-group settings (see shared/groupsettings), defaulting to off.
//
// MSGANALYZER_TEXT_WORKER_COUNT/MSGANALYZER_MEDIA_WORKER_COUNT are read
// directly via sharedcfg.Int inside Start() (see msgWorkerPool), not held on
// this Config struct — Start() is the only place that needs them, matching
// how LONG_TEXT_THRESHOLD is already read directly inside New() rather than
// exclusively through Config/NewWithConfig.
type Config struct {
	// NATS
	ConsumerName  string
	AckWait       time.Duration
	MaxDeliver    int
	MaxAckPending int
	// Redis
	DedupTTL time.Duration
	// Detection thresholds (system defaults, used absent a per-group override)
	CrossGroupThreshold int
	CrossGroupTTL       time.Duration
	LongTextThreshold   int
	MaxLinksAllowed     int
	MaxHashtagsAllowed  int
	FloodMaxMsgs        int
	FloodWindow         time.Duration
	// Profanity
	ProfanityListPath string
}

func LoadConfig() *Config {
	return &Config{
		ConsumerName:        sharedcfg.Env("ANALYZER_CONSUMER", "message-analyzer"),
		AckWait:             sharedcfg.Duration("ANALYZER_ACK_WAIT", 30*time.Second),
		MaxDeliver:          sharedcfg.Int("ANALYZER_MAX_DELIVER", 5),
		MaxAckPending:       sharedcfg.Int("ANALYZER_MAX_ACK_PENDING", 1000),
		DedupTTL:            sharedcfg.Duration("REDIS_DEDUP_TTL", 120*time.Second),
		CrossGroupThreshold: sharedcfg.Int("CROSS_GROUP_THRESHOLD", 3),
		CrossGroupTTL:       sharedcfg.Duration("CROSS_GROUP_TTL", 120*time.Second),
		LongTextThreshold:   sharedcfg.Int("LONG_TEXT_THRESHOLD", 4000),
		MaxLinksAllowed:     sharedcfg.Int("MAX_LINKS_ALLOWED", 3),
		MaxHashtagsAllowed:  sharedcfg.Int("MAX_HASHTAGS_ALLOWED", 5),
		FloodMaxMsgs:        sharedcfg.Int("FLOOD_MAX_MSGS", 10),
		FloodWindow:         sharedcfg.Duration("FLOOD_WINDOW", 10*time.Second),
		ProfanityListPath:   sharedcfg.Env("PROFANITY_LIST_PATH", ""),
	}
}
