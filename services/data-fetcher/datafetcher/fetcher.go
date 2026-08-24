package datafetcher

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/publisher"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
)

// Job is a scheduled fetch task.
type Job struct {
	Name     string
	Interval time.Duration
	Fetch    func(ctx context.Context) error
}

type Fetcher struct {
	pub        *publisher.Publisher
	store      *redisstore.Store
	httpClient *http.Client
	symbols    []string
	priceTTL   time.Duration
	log        *logger.Logger
}

func New(pub *publisher.Publisher, store *redisstore.Store, log *logger.Logger) *Fetcher {
	symbolsStr := sharedcfg.Env("MARKET_SYMBOLS", "BTC,ETH,BNB,SOL,XAU")
	symbols := strings.Split(symbolsStr, ",")

	return &Fetcher{
		pub:   pub,
		store: store,
		httpClient: &http.Client{
			Timeout: 10 * time.Second,
		},
		symbols:  symbols,
		priceTTL: sharedcfg.Duration("MARKET_PRICE_TTL", 60*time.Second),
		log:      log,
	}
}

func (f *Fetcher) Name() string { return "data-fetcher" }

func (f *Fetcher) Start(ctx context.Context) error {
	jobs := []Job{
		{
			Name:     "binance-prices",
			Interval: sharedcfg.Duration("BINANCE_INTERVAL", 30*time.Second),
			Fetch:    f.fetchBinancePrices,
		},
		// Gold is supplied by the market symbol list; weather and fiat-rate
		// lookups are request-scoped utility operations with bounded timeouts.
	}

	var wg sync.WaitGroup
	for _, job := range jobs {
		wg.Add(1)
		go func(j Job) {
			defer wg.Done()
			f.runJob(ctx, j)
		}(job)
	}

	f.log.Info("data-fetcher started",
		logger.Strings("symbols", f.symbols),
		logger.Int("jobs", len(jobs)),
	)

	wg.Wait()
	return nil
}

// runJob ticks at interval and runs the fetch function.
func (f *Fetcher) runJob(ctx context.Context, job Job) {
	ticker := time.NewTicker(job.Interval)
	defer ticker.Stop()

	// Run immediately on start
	if err := job.Fetch(ctx); err != nil {
		f.log.Error("initial fetch failed", logger.String("job", job.Name), logger.Error(err))
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := job.Fetch(ctx); err != nil {
				f.log.Error("fetch failed", logger.String("job", job.Name), logger.Error(err))
			}
		}
	}
}

// fetchBinancePrices fetches all configured symbols in one batch API call
// and updates Redis. This is the proactive caching pattern:
// utility-market reads from Redis at <1ms instead of hitting Binance on demand.
func (f *Fetcher) fetchBinancePrices(ctx context.Context) error {
	// Build symbol list for Binance bookTickers endpoint
	binanceSymbols := make([]string, 0, len(f.symbols))
	for _, s := range f.symbols {
		sym := strings.ToUpper(strings.TrimSpace(s))
		if sym == "" {
			continue
		}
		if sym == "XAU" || sym == "USDT" {
			continue // XAU fetched separately
		}
		if !strings.HasSuffix(sym, "USDT") {
			sym = sym + "USDT"
		}
		binanceSymbols = append(binanceSymbols, sym)
	}

	requestURL, err := binanceTickerURL(binanceSymbols)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, "GET", requestURL, nil)
	if err != nil {
		return err
	}

	resp, err := f.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("binance request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("binance status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}

	var tickers []struct {
		Symbol string `json:"symbol"`
		Price  string `json:"price"`
	}
	if err := json.Unmarshal(body, &tickers); err != nil {
		return fmt.Errorf("unmarshal tickers: %w", err)
	}

	// Write to Redis and publish market.updated events
	for _, t := range tickers {
		// Strip USDT suffix for cache key: BTCUSDT → BTC
		sym := strings.TrimSuffix(t.Symbol, "USDT")

		if err := f.store.SetMarketPrice(ctx, sym, t.Price, f.priceTTL); err != nil {
			f.log.Warn("set market price", logger.String("symbol", sym), logger.Error(err))
			continue
		}

		// Publish update event — price alert workers listen here
		_ = f.pub.Publish(ctx, models.SubjectMarket, map[string]string{
			"symbol": sym,
			"price":  t.Price,
		})
	}

	f.log.Debug("prices updated", logger.Int("count", len(tickers)))
	return nil
}

func binanceTickerURL(symbols []string) (string, error) {
	if len(symbols) == 0 {
		return "", fmt.Errorf("no Binance symbols configured")
	}

	encodedSymbols, err := json.Marshal(symbols)
	if err != nil {
		return "", fmt.Errorf("encode Binance symbols: %w", err)
	}

	u := url.URL{
		Scheme: "https",
		Host:   "api.binance.com",
		Path:   "/api/v3/ticker/price",
	}
	query := u.Query()
	query.Set("symbols", string(encodedSymbols))
	u.RawQuery = query.Encode()
	return u.String(), nil
}

// NewWithConfig creates a Fetcher driven by a typed Config.
func NewWithConfig(
	pub *publisher.Publisher,
	store *redisstore.Store,
	cfg Config,
	log *logger.Logger,
) *Fetcher {
	return &Fetcher{
		pub:        pub,
		store:      store,
		httpClient: &http.Client{Timeout: cfg.HTTPTimeout},
		symbols:    cfg.Symbols,
		priceTTL:   cfg.PriceTTL,
		log:        log,
	}
}
