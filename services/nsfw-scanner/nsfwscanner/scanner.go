package nsfwscanner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/deadletter"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/mongostore"
	"github.com/mrjvadi/antispamV2/shared/publisher"
	"github.com/mrjvadi/antispamV2/shared/safeobs"
	"github.com/mrjvadi/antispamV2/shared/tracer"
)

var (
	scansTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "nsfw_scans_total",
		Help: "Total NSFW scans performed",
	}, []string{"type", "result"}) // result: clean / nsfw / error

	scanDuration = promauto.NewHistogram(prometheus.HistogramOpts{
		Name:    "nsfw_scan_duration_seconds",
		Buckets: []float64{0.1, 0.25, 0.5, 1, 2, 5, 10},
	})

	scamProfilesDetected = promauto.NewCounter(prometheus.CounterOpts{
		Name: "nsfw_scam_profiles_total",
		Help: "Profiles flagged as scam/porn",
	})
)

// inferenceRequest is sent to the Python NSFW model service.
type inferenceRequest struct {
	FileID    string `json:"file_id"`
	MediaType string `json:"media_type"`
}

// inferenceResponse is returned by the Python model service.
type inferenceResponse struct {
	NSFW       bool    `json:"nsfw"`
	Confidence float64 `json:"confidence"`
	Categories []struct {
		Label string  `json:"label"`
		Score float64 `json:"score"`
	} `json:"categories"`
	Error string `json:"error,omitempty"`
}

// profileCheckRequest is sent for bio/name text classification.
type profileCheckRequest struct {
	UserID    int64  `json:"user_id"`
	Username  string `json:"username"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Bio       string `json:"bio"`
}

type profileCheckResponse struct {
	IsScam     bool    `json:"is_scam"`
	IsPorn     bool    `json:"is_porn"`
	Confidence float64 `json:"confidence"`
	Reason     string  `json:"reason"`
}

// scamKeywords — fast pre-filter before hitting the model (saves GPU time)
var scamKeywords = []string{
	"investment", "crypto profit", "forex", "binary option",
	"سرمایه گذاری", "سود تضمینی", "درآمد دلاری", "پانل",
	"18+", "nude", "onlyfans", "xxx",
}

type Scanner struct {
	js               jetstream.JetStream
	pub              *publisher.Publisher
	mongo            *mongostore.Store
	settings         *groupsettings.Store
	dl               *deadletter.Store
	cfg              sharedcfg.NATSConfig
	httpClient       *http.Client
	inferenceURL     string
	profileURL       string
	inferenceTimeout time.Duration
	nsfwThreshold    float64 // confidence above this → flag
	botToken         string
	log              *logger.Logger
}

func New(js jetstream.JetStream, pub *publisher.Publisher, mongo *mongostore.Store, settings *groupsettings.Store, dl *deadletter.Store, cfg sharedcfg.NATSConfig, log *logger.Logger) *Scanner {
	return &Scanner{
		js:               js,
		pub:              pub,
		mongo:            mongo,
		settings:         settings,
		dl:               dl,
		cfg:              cfg,
		inferenceURL:     sharedcfg.Env("NSFW_INFERENCE_URL", "http://nsfw-model:8000/predict"),
		profileURL:       sharedcfg.Env("NSFW_PROFILE_URL", "http://nsfw-model:8000/profile"),
		inferenceTimeout: sharedcfg.Duration("NSFW_INFERENCE_TIMEOUT", 10*time.Second),
		nsfwThreshold:    0.85,
		botToken:         sharedcfg.Env("BOT_TOKEN", ""),
		httpClient:       &http.Client{Timeout: 12 * time.Second},
		log:              log,
	}
}

// nsfwEnabled reports whether NSFW media scanning is on for a group,
// defaulting to enabled when the settings store is unavailable or the
// lookup fails (best-effort — Mongo/Redis issues must never block scanning).
func (s *Scanner) nsfwEnabled(ctx context.Context, groupID int64) bool {
	if s.settings == nil {
		return true
	}
	snap, err := s.settings.Get(ctx, groupID)
	if err != nil {
		s.log.Warn("groupsettings: get failed — defaulting to enabled", logger.Int64("group_id", groupID), logger.Error(err))
		return true
	}
	return snap.Settings.NSFWEnabled
}

func (s *Scanner) Name() string { return "nsfw-scanner" }

func (s *Scanner) Start(ctx context.Context) error {
	errCh := make(chan error, 2)

	go func() {
		errCh <- s.consume(ctx, "nsfw-media-consumer", models.SubjectMedia, s.handleMedia)
	}()
	go func() {
		errCh <- s.consume(ctx, "nsfw-profile-consumer", models.SubjectProfile, s.handleProfile)
	}()

	select {
	case <-ctx.Done():
		return nil
	case err := <-errCh:
		return err
	}
}

func (s *Scanner) consume(ctx context.Context, name, subject string, handler func(context.Context, jetstream.Msg)) error {
	cons, err := s.js.CreateOrUpdateConsumer(ctx, models.StreamName, jetstream.ConsumerConfig{
		Name: name, Durable: name,
		FilterSubject: subject,
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       s.cfg.AckWait,
		MaxDeliver:    s.cfg.MaxDeliver,
		MaxAckPending: s.cfg.MaxAckPending,
	})
	if err != nil {
		return fmt.Errorf("consumer %s: %w", name, err)
	}
	s.log.Info("nsfw consumer started", logger.String("subject", subject))
	cc, err := cons.Consume(func(msg jetstream.Msg) { handler(ctx, msg) })
	if err != nil {
		return fmt.Errorf("consume %s: %w", name, err)
	}
	defer cc.Stop()
	<-ctx.Done()
	return nil
}

// ── Media handler ─────────────────────────────────────────────────────────────

func (s *Scanner) handleMedia(ctx context.Context, msg jetstream.Msg) {
	ctx = tracer.FromNATSHeaders(ctx, msg.Headers())
	ctx, span := tracer.Start(ctx, "scan.media")
	defer span.End()

	var event models.MediaEvent
	if err := json.Unmarshal(msg.Data(), &event); err != nil {
		_ = msg.Term()
		return
	}

	// Only scan visual content
	if event.MediaType != "photo" && event.MediaType != "video" &&
		event.MediaType != "sticker" && event.MediaType != "gif" {
		_ = msg.Ack()
		return
	}

	if event.FileID == "" {
		_ = msg.Ack()
		return
	}

	if !s.nsfwEnabled(ctx, event.ChatID) {
		_ = msg.Ack()
		return
	}

	start := time.Now()
	resp, err := s.callInference(ctx, event.FileID, event.MediaType)
	scanDuration.Observe(time.Since(start).Seconds())

	if err != nil {
		s.log.Warn("inference call failed",
			logger.Error(err),
			logger.String("file_id", event.FileID),
		)
		scansTotal.WithLabelValues(event.MediaType, "error").Inc()
		// Nak — retry up to MaxDeliver times, then dead-letter
		s.dl.HandleNak(ctx, msg, s.cfg.MaxDeliver, 0, models.SubjectMedia, err)
		return
	}

	s.log.Debug("media scanned",
		logger.String("file_id", event.FileID),
		logger.Bool("nsfw", resp.NSFW),
		logger.Float64("confidence", resp.Confidence),
	)

	if resp.NSFW && resp.Confidence >= s.nsfwThreshold {
		scansTotal.WithLabelValues(event.MediaType, "nsfw").Inc()
		if err := s.takeAction(ctx, event, resp); err != nil {
			s.log.Warn("NSFW action publish failed — retrying source event", logger.Error(err))
			s.dl.HandleNak(ctx, msg, s.cfg.MaxDeliver, 0, models.SubjectMedia, err)
			return
		}
	} else {
		scansTotal.WithLabelValues(event.MediaType, "clean").Inc()
	}

	_ = msg.Ack()
}

func (s *Scanner) takeAction(ctx context.Context, event models.MediaEvent, resp *inferenceResponse) error {
	reason := fmt.Sprintf("nsfw %s (%.0f%% confidence)", event.MediaType, resp.Confidence*100)

	if s.mongo != nil {
		confidence := resp.Confidence
		if err := s.mongo.SaveViolationEvidence(ctx, mongostore.ViolationEvidenceDoc{
			GroupID:       event.ChatID,
			UserID:        event.UserID,
			ViolationType: string(models.ViolationNSFW),
			Detail:        fmt.Sprintf("media_type=%s", event.MediaType),
			Confidence:    &confidence,
			SourceService: "nsfw-scanner",
			RefMessageID:  event.MessageID,
		}); err != nil {
			s.log.Warn("mongo save violation evidence failed", logger.Error(err))
		}
	}

	confidence := resp.Confidence

	// Delete the message
	del := models.ActionRequest{
		GroupID:    event.ChatID,
		UserID:     event.UserID,
		MessageID:  event.MessageID,
		Action:     models.ActionDelete,
		Reason:     reason,
		RuleName:   "nsfw-scanner",
		Confidence: &confidence,
	}
	if err := s.pub.Publish(ctx, del.ActionSubject(), del); err != nil {
		return fmt.Errorf("publish nsfw delete: %w", err)
	}

	// Mute for 24h
	mute := models.ActionRequest{
		GroupID:    event.ChatID,
		UserID:     event.UserID,
		MessageID:  event.MessageID,
		Action:     models.ActionMute,
		Reason:     reason,
		Duration:   86400,
		RuleName:   "nsfw-scanner",
		Confidence: &confidence,
	}
	if err := s.pub.Publish(ctx, mute.ActionSubject(), mute); err != nil {
		return fmt.Errorf("publish nsfw mute: %w", err)
	}

	s.log.Warn("NSFW content actioned",
		logger.Int64("user_id", event.UserID),
		logger.Int64("group_id", event.ChatID),
		logger.Float64("confidence", resp.Confidence),
	)
	return nil
}

// ── Profile handler ───────────────────────────────────────────────────────────

func (s *Scanner) handleProfile(ctx context.Context, msg jetstream.Msg) {
	ctx = tracer.FromNATSHeaders(ctx, msg.Headers())
	ctx, span := tracer.Start(ctx, "scan.profile")
	defer span.End()

	var event models.ProfileScanEvent
	if err := json.Unmarshal(msg.Data(), &event); err != nil {
		_ = msg.Term()
		return
	}

	// Fast pre-filter: check bio/name for scam keywords before hitting model
	combined := strings.ToLower(event.FirstName + " " + event.LastName + " " + event.Bio)
	if !containsAny(combined, scamKeywords) {
		_ = msg.Ack()
		return
	}

	// Keyword matched — call classifier
	resp, err := s.callProfileCheck(ctx, event)
	if err != nil {
		s.log.Warn("profile check failed", logger.Error(err), logger.Int64("user_id", event.UserID))
		s.dl.HandleNak(ctx, msg, s.cfg.MaxDeliver, 0, models.SubjectProfile, err)
		return
	}

	if resp.IsScam || resp.IsPorn {
		scamProfilesDetected.Inc()
		s.log.Warn("scam/porn profile detected",
			logger.Int64("user_id", event.UserID),
			safeobs.SafeString("username", event.Username),
			safeobs.SafeString("reason", resp.Reason),
			logger.Float64("confidence", resp.Confidence),
		)

		if s.mongo != nil {
			violationType := models.ViolationProfanity
			if resp.IsPorn {
				violationType = models.ViolationNSFW
			}
			confidence := resp.Confidence
			if err := s.mongo.SaveViolationEvidence(ctx, mongostore.ViolationEvidenceDoc{
				UserID:        event.UserID,
				ViolationType: string(violationType),
				Detail:        fmt.Sprintf("%v %v", safeobs.SafeString("username", event.Username).Val, safeobs.SafeString("reason", resp.Reason).Val),
				Confidence:    &confidence,
				SourceService: "nsfw-scanner",
			}); err != nil {
				s.log.Warn("mongo save violation evidence failed", logger.Error(err))
			}
		}

		// Global ban event — will be fanned out to all groups
		// (action-worker handles fan-out via PostgreSQL group list). No
		// group_id applies here, so GroupID stays 0 — executeGlobalBan
		// ignores req.GroupID and re-derives every group from Postgres.
		// ActionSubject() classifies GlobalBan as critical regardless.
		profileConfidence := resp.Confidence
		globalBan := models.ActionRequest{
			UserID:     event.UserID,
			Action:     models.ActionGlobalBan,
			Reason:     fmt.Sprintf("scam profile: %s (%.0f%%)", resp.Reason, resp.Confidence*100),
			Global:     true,
			RuleName:   "nsfw-scanner",
			Confidence: &profileConfidence,
		}
		if err := s.pub.Publish(ctx, globalBan.ActionSubject(), globalBan); err != nil {
			s.log.Error("publish global ban failed", logger.Error(err))
			s.dl.HandleNak(ctx, msg, s.cfg.MaxDeliver, 0, models.SubjectProfile, err)
			return
		}
	}

	_ = msg.Ack()
}

// ── HTTP calls to Python model service ────────────────────────────────────────

func (s *Scanner) callInference(ctx context.Context, fileID, mediaType string) (*inferenceResponse, error) {
	reqBody := inferenceRequest{
		FileID:    fileID,
		MediaType: mediaType,
	}

	b, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, "POST", s.inferenceURL, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	httpResp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http: %w", err)
	}
	defer httpResp.Body.Close()

	if httpResp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("inference service returned %d", httpResp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(httpResp.Body, 64*1024))
	if err != nil {
		return nil, err
	}

	var resp inferenceResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("unmarshal response: %w", err)
	}

	if resp.Error != "" {
		return nil, fmt.Errorf("model error: %s", resp.Error)
	}

	return &resp, nil
}

func (s *Scanner) callProfileCheck(ctx context.Context, event models.ProfileScanEvent) (*profileCheckResponse, error) {
	reqBody := profileCheckRequest{
		UserID:    event.UserID,
		Username:  event.Username,
		FirstName: event.FirstName,
		LastName:  event.LastName,
		Bio:       event.Bio,
	}

	b, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, "POST", s.profileURL, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	httpResp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http: %w", err)
	}
	defer httpResp.Body.Close()

	if httpResp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("profile service returned %d", httpResp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(httpResp.Body, 16*1024))
	if err != nil {
		return nil, err
	}

	var resp profileCheckResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// ── Helpers ───────────────────────────────────────────────────────────────────

func containsAny(text string, keywords []string) bool {
	for _, kw := range keywords {
		if strings.Contains(text, kw) {
			return true
		}
	}
	return false
}

// NewWithConfig creates a Scanner driven by a typed Config.
func NewWithConfig(
	js jetstream.JetStream,
	pub *publisher.Publisher,
	mongo *mongostore.Store,
	settings *groupsettings.Store,
	dl *deadletter.Store,
	cfg sharedcfg.NATSConfig,
	acfg Config,
	log *logger.Logger,
) *Scanner {
	return &Scanner{
		js:               js,
		pub:              pub,
		mongo:            mongo,
		settings:         settings,
		dl:               dl,
		cfg:              cfg,
		inferenceURL:     acfg.InferenceURL,
		profileURL:       acfg.ProfileURL,
		inferenceTimeout: acfg.InferenceTimeout,
		nsfwThreshold:    0.85,
		botToken:         acfg.BotToken,
		httpClient:       &http.Client{Timeout: acfg.InferenceTimeout + 2*time.Second},
		log:              log,
	}
}
