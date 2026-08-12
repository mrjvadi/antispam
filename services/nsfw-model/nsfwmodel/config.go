package nsfwmodel

import (
	"fmt"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
)

// Config holds all tunable parameters for the NSFW Model HTTP service.
//
// Environment variables:
//
//	NSFW_HTTP_PORT             (default: "8001")      HTTP server port
//	BOT_TOKEN                  (required)             For downloading files from Telegram
//	ONNX_ENDPOINT              (default: "")          Triton/KServe endpoint (empty = heuristic only)
//	NSFW_THRESHOLD             (default: 0.85)        Image NSFW confidence threshold
//	PROFILE_THRESHOLD          (default: 0.80)        Profile text scam/porn threshold
//	MAX_FILE_MB                (default: 20)          Max file size to download from Telegram
//	NSFW_CACHE_TTL_SECONDS     (default: 300)         Result cache TTL in seconds
type Config struct {
	HTTPPort         string
	BotToken         string
	OnnxEndpoint     string
	NSFWThreshold    float64
	ProfileThreshold float64
	MaxFileMB        int
	CacheTTLSeconds  int
}

func LoadConfig() (*Config, error) {
	cfg := &Config{
		HTTPPort:         sharedcfg.Env("NSFW_HTTP_PORT", "8001"),
		BotToken:         sharedcfg.Env("BOT_TOKEN", ""),
		OnnxEndpoint:     sharedcfg.Env("ONNX_ENDPOINT", ""),
		NSFWThreshold:    sharedcfg.Float("NSFW_THRESHOLD", 0.85),
		ProfileThreshold: sharedcfg.Float("PROFILE_THRESHOLD", 0.80),
		MaxFileMB:        sharedcfg.Int("MAX_FILE_MB", 20),
		CacheTTLSeconds:  sharedcfg.Int("NSFW_CACHE_TTL_SECONDS", 300),
	}

	if cfg.BotToken == "" {
		return nil, fmt.Errorf("BOT_TOKEN is required")
	}
	if cfg.NSFWThreshold <= 0 || cfg.NSFWThreshold > 1 {
		return nil, fmt.Errorf("NSFW_THRESHOLD must be (0,1], got %.2f", cfg.NSFWThreshold)
	}
	if cfg.ProfileThreshold <= 0 || cfg.ProfileThreshold > 1 {
		return nil, fmt.Errorf("PROFILE_THRESHOLD must be (0,1], got %.2f", cfg.ProfileThreshold)
	}
	if cfg.MaxFileMB < 1 || cfg.MaxFileMB > 50 {
		return nil, fmt.Errorf("MAX_FILE_MB must be 1-50, got %d", cfg.MaxFileMB)
	}

	return cfg, nil
}
