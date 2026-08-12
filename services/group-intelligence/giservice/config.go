// Package giservice is Plan 011 §18 Phase C item 1's new service:
// services/group-intelligence, a durable JetStream consumer on
// v1.tg.message.observed that records each observed event into
// shared/redisstore's Group Intelligence primitives (plan 011 §8, plans
// 053/056/060), and a read-only local-profile assembly (§18 Phase C item
// 4) built entirely from what those primitives already store — no
// DeepSeek/OpenRouter call anywhere in this package, per Phase C's own
// explicit "local-only" scope. See plans/060-groupintel-service-scaffold.md
// for this service's own child plan (Steps/Scope boundaries/Verify).
//
// Named giservice, not groupintel or groupintelligence, specifically to
// avoid colliding with shared/groupintel's own package name — a caller
// importing both (this package does, for ExtractHourOfWeek) would
// otherwise need an import alias at every call site for no benefit.
package giservice

import (
	"fmt"
	"time"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
)

// Config holds every tunable this service needs. All Redis-side TTL/cap
// values map 1:1 onto redisstore.GIObserveEventInput's own fields of the
// same name (plan 011 §8.3's own design already made those caller-
// supplied, not baked into the script) — Plan 011 §18 Phase C item 5 asks
// specifically for these plus the HMAC key to be validated at startup,
// fail-fast, rather than surfacing as a confusing per-event Redis error
// later.
//
// Environment variables:
//
//	GROUPINTEL_HMAC_KEY               (required, no default)      HMAC-SHA256 key for uid_hash — never hardcoded, never logged
//	GROUPINTEL_CONSUMER                (default: "group-intelligence")  Logged consumer name (the actual JetStream Durable is the literal "group-intelligence", matching every other consumer's hardcoded-durable convention in this codebase — see sybil-detection's own detector.go)
//	GROUPINTEL_ACK_WAIT                (default: 30s)              NATS ack timeout
//	GROUPINTEL_MAX_DELIVER             (default: 5)                Max redeliver attempts
//	GROUPINTEL_MAX_ACK_PENDING         (default: 500)              Max unacknowledged msgs
//	GROUPINTEL_WINDOW_BUCKET_SIZE      (default: 10m)              Fixed-size time-bucket granularity — see windowBucket's own doc comment for why a fixed bucket was chosen over a more sophisticated scheme
//	GROUPINTEL_DEDUP_TTL               (default: 24h)              >= the JetStream redelivery/replay horizon this consumer could plausibly see
//	GROUPINTEL_ACTIVE_TTL              (default: 10m)              §8.2's own literal "10 minutes" — gi:active membership TTL
//	GROUPINTEL_BUCKET_TTL              (default: 24h)              Bounds gi:bucket/gi:contributors/gi:hourbucket
//	GROUPINTEL_USERCAP_TTL             (default: 24h)              Bounds gi:usercap
//	GROUPINTEL_PER_USER_CAP            (default: 50)               Max accepted contributions per user per window
//	GROUPINTEL_VISIBILITY_STALE_AFTER  (default: 24h)              How old a bot-visibility-facts snapshot may be before LocalProfile treats coverage as unknown (botregistry.GetVisibilityCoverage's own staleAfter parameter — no project-wide default exists yet, since plan 051 shipped GetVisibilityCoverage with zero call sites; this service is its first caller)
type Config struct {
	ConsumerName  string
	AckWait       time.Duration
	MaxDeliver    int
	MaxAckPending int

	HMACKey []byte

	WindowBucketSize time.Duration

	DedupTTL   time.Duration
	ActiveTTL  time.Duration
	BucketTTL  time.Duration
	UsercapTTL time.Duration
	PerUserCap int64

	VisibilityStaleAfter time.Duration
}

// LoadConfig reads every tunable from the environment and validates the
// result before returning — a caller (cmd/main.go) that gets a non-nil
// error is expected to log.Fatal immediately, per §18 Phase C item 5's own
// "fail fast... rather than a confusing runtime failure later" framing.
// This is deliberately the ONLY place this rule applies: once the service
// is running, every per-event Redis error (including, hypothetically, a
// still-missing key defensively re-checked — see observe()'s own comment)
// is log-and-continue, never fatal — Group Intelligence stays noncritical
// (§8.4) after startup, even though its OWN startup config is not
// optional. See plans/060-groupintel-service-scaffold.md's "Scope
// boundaries" for the full reasoning behind this split.
func LoadConfig() (*Config, error) {
	cfg := &Config{
		ConsumerName:         sharedcfg.Env("GROUPINTEL_CONSUMER", "group-intelligence"),
		AckWait:              sharedcfg.Duration("GROUPINTEL_ACK_WAIT", 30*time.Second),
		MaxDeliver:           sharedcfg.Int("GROUPINTEL_MAX_DELIVER", 5),
		MaxAckPending:        sharedcfg.Int("GROUPINTEL_MAX_ACK_PENDING", 500),
		WindowBucketSize:     sharedcfg.Duration("GROUPINTEL_WINDOW_BUCKET_SIZE", 10*time.Minute),
		DedupTTL:             sharedcfg.Duration("GROUPINTEL_DEDUP_TTL", 24*time.Hour),
		ActiveTTL:            sharedcfg.Duration("GROUPINTEL_ACTIVE_TTL", 10*time.Minute),
		BucketTTL:            sharedcfg.Duration("GROUPINTEL_BUCKET_TTL", 24*time.Hour),
		UsercapTTL:           sharedcfg.Duration("GROUPINTEL_USERCAP_TTL", 24*time.Hour),
		PerUserCap:           int64(sharedcfg.Int("GROUPINTEL_PER_USER_CAP", 50)),
		VisibilityStaleAfter: sharedcfg.Duration("GROUPINTEL_VISIBILITY_STALE_AFTER", 24*time.Hour),
	}
	cfg.HMACKey = []byte(sharedcfg.Env("GROUPINTEL_HMAC_KEY", ""))

	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// Validate rejects a malformed or incomplete Config before the service
// starts consuming anything — §18 Phase C item 5's own requirement.
func (c *Config) Validate() error {
	if len(c.HMACKey) == 0 {
		return fmt.Errorf("GROUPINTEL_HMAC_KEY is required (uid_hash cannot be computed without it — see plan 011 §8.1)")
	}
	if c.AckWait <= 0 {
		return fmt.Errorf("GROUPINTEL_ACK_WAIT must be positive")
	}
	if c.MaxDeliver <= 0 {
		return fmt.Errorf("GROUPINTEL_MAX_DELIVER must be positive")
	}
	if c.MaxAckPending <= 0 {
		return fmt.Errorf("GROUPINTEL_MAX_ACK_PENDING must be positive")
	}
	if c.WindowBucketSize <= 0 {
		return fmt.Errorf("GROUPINTEL_WINDOW_BUCKET_SIZE must be positive")
	}
	if c.DedupTTL <= 0 {
		return fmt.Errorf("GROUPINTEL_DEDUP_TTL must be positive")
	}
	if c.ActiveTTL <= 0 {
		return fmt.Errorf("GROUPINTEL_ACTIVE_TTL must be positive")
	}
	if c.BucketTTL <= 0 {
		return fmt.Errorf("GROUPINTEL_BUCKET_TTL must be positive")
	}
	if c.UsercapTTL <= 0 {
		return fmt.Errorf("GROUPINTEL_USERCAP_TTL must be positive")
	}
	if c.PerUserCap <= 0 {
		return fmt.Errorf("GROUPINTEL_PER_USER_CAP must be positive")
	}
	if c.VisibilityStaleAfter <= 0 {
		return fmt.Errorf("GROUPINTEL_VISIBILITY_STALE_AFTER must be positive")
	}
	return nil
}
