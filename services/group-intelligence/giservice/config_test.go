package giservice

import (
	"testing"
	"time"
)

func validConfig() *Config {
	return &Config{
		ConsumerName:         "group-intelligence",
		AckWait:              30 * time.Second,
		MaxDeliver:           5,
		MaxAckPending:        500,
		HMACKey:              []byte("test-hmac-key-do-not-use-in-prod"),
		WindowBucketSize:     10 * time.Minute,
		DedupTTL:             24 * time.Hour,
		ActiveTTL:            10 * time.Minute,
		BucketTTL:            24 * time.Hour,
		UsercapTTL:           24 * time.Hour,
		PerUserCap:           50,
		VisibilityStaleAfter: 24 * time.Hour,
	}
}

func TestConfig_Validate_AcceptsAWellFormedConfig(t *testing.T) {
	if err := validConfig().Validate(); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}
}

// TestConfig_Validate_RejectsEachMissingRequiredField is §18 Phase C item
// 5's own requirement: a missing/malformed required env var must fail fast
// at startup with a clear error, not surface as a confusing runtime
// failure later (e.g. every single event silently failing deep inside
// GIObserveEventInput.validate()).
func TestConfig_Validate_RejectsEachMissingRequiredField(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Config)
	}{
		{"missing hmac key", func(c *Config) { c.HMACKey = nil }},
		{"empty hmac key", func(c *Config) { c.HMACKey = []byte{} }},
		{"zero ack wait", func(c *Config) { c.AckWait = 0 }},
		{"negative ack wait", func(c *Config) { c.AckWait = -time.Second }},
		{"zero max deliver", func(c *Config) { c.MaxDeliver = 0 }},
		{"zero max ack pending", func(c *Config) { c.MaxAckPending = 0 }},
		{"zero window bucket size", func(c *Config) { c.WindowBucketSize = 0 }},
		{"zero dedup ttl", func(c *Config) { c.DedupTTL = 0 }},
		{"zero active ttl", func(c *Config) { c.ActiveTTL = 0 }},
		{"zero bucket ttl", func(c *Config) { c.BucketTTL = 0 }},
		{"zero usercap ttl", func(c *Config) { c.UsercapTTL = 0 }},
		{"zero per-user cap", func(c *Config) { c.PerUserCap = 0 }},
		{"negative per-user cap", func(c *Config) { c.PerUserCap = -1 }},
		{"zero visibility stale after", func(c *Config) { c.VisibilityStaleAfter = 0 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := validConfig()
			tc.mutate(cfg)
			if err := cfg.Validate(); err == nil {
				t.Errorf("Validate() = nil, want an error for %s", tc.name)
			}
		})
	}
}

func TestLoadConfig_FailsFastWithoutHMACKey(t *testing.T) {
	t.Setenv("GROUPINTEL_HMAC_KEY", "")
	if _, err := LoadConfig(); err == nil {
		t.Fatal("LoadConfig() = nil error, want an error when GROUPINTEL_HMAC_KEY is unset")
	}
}

func TestLoadConfig_SucceedsWithHMACKeySet(t *testing.T) {
	t.Setenv("GROUPINTEL_HMAC_KEY", "a-real-secret-value")
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig() = %v, want nil", err)
	}
	if string(cfg.HMACKey) != "a-real-secret-value" {
		t.Errorf("cfg.HMACKey = %q, want the configured value", cfg.HMACKey)
	}
	// Every other field should have fallen back to its documented default.
	if cfg.WindowBucketSize != 10*time.Minute {
		t.Errorf("cfg.WindowBucketSize = %v, want 10m default", cfg.WindowBucketSize)
	}
	if cfg.ActiveTTL != 10*time.Minute {
		t.Errorf("cfg.ActiveTTL = %v, want 10m default (matches §8.2's own literal)", cfg.ActiveTTL)
	}
	if cfg.PerUserCap != 50 {
		t.Errorf("cfg.PerUserCap = %d, want 50 default", cfg.PerUserCap)
	}
}
