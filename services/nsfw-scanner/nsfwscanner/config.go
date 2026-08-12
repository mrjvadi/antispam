package nsfwscanner

import (
	"fmt"
	"time"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
)

// Config holds all tunable parameters for the NSFW Scanner service.
//
// Environment variables:
//
//	NSFW_MEDIA_CONSUMER        (default: "nsfw-media-consumer")    Media consumer name
//	NSFW_PROFILE_CONSUMER      (default: "nsfw-profile-consumer")  Profile consumer name
//	NSFW_ACK_WAIT              (default: 30s)                      NATS ack timeout
//	NSFW_MAX_DELIVER           (default: 3)                        Max redeliver (heavy GPU)
//	NSFW_MAX_ACK_PENDING       (default: 50)                       Low: GPU is bottleneck
//	NSFW_INFERENCE_URL         (required)                          HTTP endpoint for image model
//	NSFW_PROFILE_URL           (required)                          HTTP endpoint for text model
//	NSFW_INFERENCE_TIMEOUT     (default: 10s)                      Per-request inference timeout
//	NSFW_MUTE_SECONDS          (default: 86400)                    Mute duration after NSFW (24h)
//	BOT_TOKEN                  (required)                          For downloading files from Telegram
type Config struct {
	// NATS
	MediaConsumerName   string
	ProfileConsumerName string
	AckWait             time.Duration
	MaxDeliver          int
	MaxAckPending       int
	// Inference
	InferenceURL     string
	ProfileURL       string
	InferenceTimeout time.Duration
	// Actions
	MuteSeconds int
	BotToken    string
}

func LoadConfig() (*Config, error) {
	cfg := &Config{
		MediaConsumerName:   sharedcfg.Env("NSFW_MEDIA_CONSUMER", "nsfw-media-consumer"),
		ProfileConsumerName: sharedcfg.Env("NSFW_PROFILE_CONSUMER", "nsfw-profile-consumer"),
		AckWait:             sharedcfg.Duration("NSFW_ACK_WAIT", 30*time.Second),
		MaxDeliver:          sharedcfg.Int("NSFW_MAX_DELIVER", 3),
		MaxAckPending:       sharedcfg.Int("NSFW_MAX_ACK_PENDING", 50),
		InferenceURL:        sharedcfg.Env("NSFW_INFERENCE_URL", ""),
		ProfileURL:          sharedcfg.Env("NSFW_PROFILE_URL", ""),
		InferenceTimeout:    sharedcfg.Duration("NSFW_INFERENCE_TIMEOUT", 10*time.Second),
		MuteSeconds:         sharedcfg.Int("NSFW_MUTE_SECONDS", 86400),
		BotToken:            sharedcfg.Env("BOT_TOKEN", ""),
	}

	if cfg.InferenceURL == "" {
		return nil, fmt.Errorf("NSFW_INFERENCE_URL is required")
	}
	if cfg.ProfileURL == "" {
		return nil, fmt.Errorf("NSFW_PROFILE_URL is required")
	}
	if cfg.BotToken == "" {
		return nil, fmt.Errorf("BOT_TOKEN is required")
	}
	if cfg.MuteSeconds < 60 {
		return nil, fmt.Errorf("NSFW_MUTE_SECONDS must be >= 60, got %d", cfg.MuteSeconds)
	}

	return cfg, nil
}
