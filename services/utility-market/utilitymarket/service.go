package utilitymarket

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/mrjvadi/antispamV2/shared/commands"
	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/publisher"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
	"github.com/mrjvadi/antispamV2/shared/safeobs"
	"github.com/mrjvadi/antispamV2/shared/tracer"
)

type Service struct {
	js         jetstream.JetStream
	pub        *publisher.Publisher
	store      *redisstore.Store
	settings   *groupsettings.Store
	cfg        sharedcfg.NATSConfig
	log        *logger.Logger
	httpClient *http.Client
}

func New(js jetstream.JetStream, pub *publisher.Publisher, store *redisstore.Store, settings *groupsettings.Store, cfg sharedcfg.NATSConfig, log *logger.Logger) *Service {
	return &Service{js: js, pub: pub, store: store, settings: settings, cfg: cfg, log: log,
		httpClient: &http.Client{Timeout: 8 * time.Second}}
}

func (s *Service) Name() string { return "utility-market" }

func (s *Service) Start(ctx context.Context) error {
	cons, err := s.js.CreateOrUpdateConsumer(ctx, models.StreamName, jetstream.ConsumerConfig{
		Name: "utility-market", Durable: "utility-market",
		FilterSubject: models.SubjectUtility,
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       s.cfg.AckWait,
		MaxDeliver:    s.cfg.MaxDeliver,
		MaxAckPending: s.cfg.MaxAckPending,
	})
	if err != nil {
		return fmt.Errorf("consumer: %w", err)
	}

	// Also listen for market.updated events to invalidate nothing — we just
	// serve from cache which data-fetcher keeps warm.
	s.log.Info("utility-market started")
	cc, err := cons.Consume(func(msg jetstream.Msg) { s.handle(ctx, msg) })
	if err != nil {
		return fmt.Errorf("consume: %w", err)
	}
	defer cc.Stop()
	<-ctx.Done()
	return nil
}

func (s *Service) handle(ctx context.Context, msg jetstream.Msg) {
	start := time.Now()
	defer func() { handleDuration.Observe(time.Since(start).Seconds()) }()

	ctx = tracer.FromNATSHeaders(ctx, msg.Headers())
	ctx, span := tracer.Start(ctx, "handle")
	defer span.End()

	var event models.UtilityEvent
	if err := json.Unmarshal(msg.Data(), &event); err != nil {
		_ = msg.Term()
		return
	}

	// قفل دستورات عمومی: once a group locks this, utility commands
	// (price/weather/rate/gold) become admin-only — open to everyone
	// otherwise, same as before this lock existed.
	lang := locale.DefaultLang
	commandCleanupSecs := groupsettings.DefaultCommandCleanupSecs
	if s.settings != nil {
		if snap, err := s.settings.Get(ctx, event.ChatID); err == nil {
			lang = locale.Lang(snap.Settings.Language)
			commandCleanupSecs = snap.Settings.CommandCleanupSecs
			// Disable command per group (plan 008 §8.7) — utility commands
			// (price/weather/rate/gold) route straight here from dispatcher,
			// bypassing command-handler's own enforcement of the same
			// policy entirely, so it's checked again here.
			if snap.Settings.IsCommandDisabled(event.Command) {
				_ = msg.Ack()
				return
			}
			if snap.Settings.BlockPublicCommands {
				isAdmin, _ := s.settings.IsAdmin(ctx, event.ChatID, event.UserID)
				if !isAdmin {
					_ = msg.Ack()
					return
				}
			}
		}
	}

	var reply string
	// dispatcher resolves every trigger word (any language) to a canonical
	// commands.ID before publishing — event.Command is always one of those,
	// never a raw localized string.
	switch commands.ID(event.Command) {
	case commands.Price:
		reply = s.handlePrice(ctx, lang, strings.ToUpper(strings.TrimSpace(event.Args)))
	case commands.Gold:
		reply = s.handleGold(lang)
	case commands.Rate:
		reply = s.handleRate(ctx, lang, strings.TrimSpace(event.Args))
	case commands.Weather:
		reply = s.handleWeather(ctx, lang, strings.TrimSpace(event.Args))
	default:
		reply = locale.T(lang, "util.unknown_command")
	}

	s.log.Debug("utility handled",
		logger.String("cmd", event.Command),
		safeobs.SafePreview("reply_preview", reply, 40),
	)

	// Publish reply action — Low priority (prog.md §19: nonessential
	// notifications must never queue behind a critical moderation action).
	req := models.ActionRequest{
		GroupID:   event.ChatID,
		MessageID: event.MessageID,
		Action:    models.ActionSendMessage,
		Reason:    reply,
		Priority:  models.PriorityLow,
	}
	if err := s.pub.Publish(ctx, req.ActionSubject(), req); err != nil {
		// Warn, not silent — found via a whole-codebase audit (2026-08-10)
		// that this discarded every publish failure with zero trace, even
		// though "low priority" (Priority: models.PriorityLow) only means
		// this reply may queue behind a moderation action, not that
		// losing it silently is acceptable.
		s.log.Warn("utility reply publish failed", logger.Error(err), logger.String("cmd", event.Command))
		_ = msg.Ack()
		return
	}

	if cleanup, ok := utilityCommandCleanup(event, commandCleanupSecs); ok {
		if err := s.pub.Publish(ctx, cleanup.ActionSubject(), cleanup); err != nil {
			s.log.Warn("utility command cleanup publish failed", logger.Error(err), logger.String("cmd", event.Command))
		}
	}

	_ = msg.Ack()
}

func utilityCommandCleanup(event models.UtilityEvent, configuredSeconds int) (models.ActionRequest, bool) {
	if configuredSeconds <= 0 {
		return models.ActionRequest{}, false
	}
	return models.ActionRequest{
		GroupID:   event.ChatID,
		UserID:    event.UserID,
		AuthorID:  event.UserID,
		MessageID: event.MessageID,
		Action:    models.ActionDelete,
		Reason:    "command message cleanup",
		// Exact named service-delete producer: without it the final
		// gate rejects this cleanup as missing_producer (round-2 fix).
		Producer:           models.ProducerServiceCommandCleanup,
		DeleteAfterSeconds: configuredSeconds,
	}, true
}

// handlePrice reads from Redis proactive cache — zero external API calls.
// Data fetcher keeps this warm every 30s.
func (s *Service) handlePrice(ctx context.Context, lang locale.Lang, symbol string) string {
	if symbol == "" {
		return locale.T(lang, "util.price_usage")
	}

	price, err := s.store.GetMarketPrice(ctx, symbol)
	if err != nil {
		s.log.Warn("price not in cache", logger.String("symbol", symbol))
		return locale.T(lang, "util.price_unavailable", symbol)
	}

	return locale.T(lang, "util.price_result", symbol, price)
}

// handleGold is explicitly unavailable (fix-COURT.md category 11):
// no producer writes an XAU price into the market cache —
// data-fetcher skips XAU ("fetched separately") and that separate
// fetch was never built, so reading the cache here could only ever
// answer "try again shortly" forever. The command stays routed so
// users get an honest unavailable reply instead of silence, and it
// must not be re-pointed at a price source until a real producer
// exists (baseprog currency is the court's named destination).
func (s *Service) handleGold(lang locale.Lang) string {
	return locale.T(lang, "util.gold_unavailable")
}

// handleRate fetches a bounded, public USD exchange-rate snapshot. It is kept
// behind the utility service timeout so a slow upstream never blocks message
// moderation; callers receive a clear error message and the NATS event is
// still acknowledged.
func (s *Service) handleRate(ctx context.Context, lang locale.Lang, base string) string {
	if base == "" {
		base = "EUR"
	}
	base = strings.ToUpper(base)
	endpoint := "https://open.er-api.com/v6/latest/USD"
	reqCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return locale.T(lang, "util.rate_unavailable")
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return locale.T(lang, "util.rate_unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return locale.T(lang, "util.rate_unavailable")
	}
	var payload struct {
		Rates map[string]float64 `json:"rates"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
		return locale.T(lang, "util.rate_unavailable")
	}
	rate, ok := payload.Rates[base]
	if !ok {
		return locale.T(lang, "util.rate_currency_not_found", base)
	}
	return locale.T(lang, "util.rate_result", rate, base)
}

func (s *Service) handleWeather(ctx context.Context, lang locale.Lang, city string) string {
	if city == "" {
		city = "Tehran"
	}
	endpoint := "https://wttr.in/" + url.PathEscape(city) + "?format=3"
	reqCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return locale.T(lang, "util.weather_unavailable")
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return locale.T(lang, "util.weather_unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return locale.T(lang, "util.weather_unavailable")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512))
	if err != nil || strings.TrimSpace(string(body)) == "" {
		return locale.T(lang, "util.weather_unavailable")
	}
	return strings.TrimSpace(string(body))
}
