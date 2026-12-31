package sybil

import (
	"time"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
)

// Config holds all tunable parameters for the Sybil Detection service.
//
// Environment variables:
//
//	SYBIL_CONSUMER             (default: "sybil-detection")  Durable consumer name
//	SYBIL_ACK_WAIT             (default: 30s)                NATS ack timeout
//	SYBIL_MAX_DELIVER          (default: 5)                  Max redeliver attempts
//	SYBIL_MAX_ACK_PENDING      (default: 500)                Max unacknowledged msgs
//	RAID_THRESHOLD             (default: 10)                 Joins per window before lockdown
//	RAID_WINDOW                (default: 10s)                Sliding window for join counting
//	LOCK_DURATION              (default: 300s)               How long to lock a group after raid
type Config struct {
	ConsumerName  string
	AckWait       time.Duration
	MaxDeliver    int
	MaxAckPending int
	RaidThreshold int
	RaidWindow    time.Duration
	LockDuration  time.Duration
	// SimilarNameThreshold is joins sharing a name base per window before
	// lockdown; zero means the default (5), never "lock on first join".
	SimilarNameThreshold int
}

func LoadConfig() *Config {
	return &Config{
		ConsumerName:         sharedcfg.Env("SYBIL_CONSUMER", "sybil-detection"),
		AckWait:              sharedcfg.Duration("SYBIL_ACK_WAIT", 30*time.Second),
		MaxDeliver:           sharedcfg.Int("SYBIL_MAX_DELIVER", 5),
		MaxAckPending:        sharedcfg.Int("SYBIL_MAX_ACK_PENDING", 500),
		RaidThreshold:        sharedcfg.Int("RAID_THRESHOLD", 10),
		RaidWindow:           sharedcfg.Duration("RAID_WINDOW", 10*time.Second),
		LockDuration:         sharedcfg.Duration("LOCK_DURATION", 300*time.Second),
		SimilarNameThreshold: sharedcfg.Int("SIMILAR_NAME_THRESHOLD", 5),
	}
}
