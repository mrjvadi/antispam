package datafetcher

import (
	"fmt"
	"strings"
	"time"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
)

// Config holds all tunable parameters for the Data Fetcher service.
//
// Environment variables:
//
//	MARKET_SYMBOLS             (default: "BTC,ETH,BNB,SOL,XAU")  Comma-separated symbols
//	BINANCE_INTERVAL           (default: 30s)                     Fetch interval
//	MARKET_PRICE_TTL           (default: 60s)                     Redis key TTL
//	DATA_FETCHER_HTTP_TIMEOUT  (default: 10s)                     Per-request HTTP timeout
//	DATA_FETCHER_WORKERS       (default: 4)                       Concurrent fetch workers
type Config struct {
	Symbols         []string
	BinanceInterval time.Duration
	PriceTTL        time.Duration
	HTTPTimeout     time.Duration
	Workers         int
}

func LoadConfig() (*Config, error) {
	rawSymbols := sharedcfg.Env("MARKET_SYMBOLS", "BTC,ETH,BNB,SOL,XAU")
	symbols := parseSymbols(rawSymbols)

	cfg := &Config{
		Symbols:         symbols,
		BinanceInterval: sharedcfg.Duration("BINANCE_INTERVAL", 30*time.Second),
		PriceTTL:        sharedcfg.Duration("MARKET_PRICE_TTL", 60*time.Second),
		HTTPTimeout:     sharedcfg.Duration("DATA_FETCHER_HTTP_TIMEOUT", 10*time.Second),
		Workers:         sharedcfg.Int("DATA_FETCHER_WORKERS", 4),
	}

	if len(cfg.Symbols) == 0 {
		return nil, fmt.Errorf("MARKET_SYMBOLS must not be empty")
	}
	if cfg.BinanceInterval < 5*time.Second {
		return nil, fmt.Errorf("BINANCE_INTERVAL must be >= 5s to avoid rate limits")
	}
	if cfg.Workers < 1 {
		return nil, fmt.Errorf("DATA_FETCHER_WORKERS must be >= 1, got %d", cfg.Workers)
	}

	return cfg, nil
}

func parseSymbols(raw string) []string {
	var out []string
	for _, s := range strings.Split(raw, ",") {
		if t := strings.TrimSpace(strings.ToUpper(s)); t != "" {
			out = append(out, t)
		}
	}
	return out
}
