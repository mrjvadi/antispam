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
	settings         groupsettings.SettingsGetter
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

func New(js jetstream.JetStream, pub *publisher.Publisher, mongo *mongostore.Store, settings groupsettings.SettingsGetter, dl *deadletter.Store, cfg sharedcfg.NATSConfig, log *logger.Logger) *Scanner {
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

// resolveSnapshot fetches the group's snapshot and whether the immunity
// read is known. Unknown (store unwired, lookup failed, or a degraded /
// other-group snapshot — the same unknown state the shared three-state
// gate reports, round-2 fix) must never become "NSFW on + default
// punishment" (fix-court categories 1+6): the caller suppresses
// scanning/action entirely. The whole snapshot is returned so
// takeAction can consult Policies["content.nsfw"] and the gate can
// consult VIPs/Exemptions/Admins.
func (s *Scanner) resolveSnapshot(ctx context.Context, groupID int64) (*groupsettings.Snapshot, bool) {
	if s.settings == nil {
		return nil, false
	}
	snap, err := s.settings.Get(ctx, groupID)
	if err != nil || snap == nil {
		s.log.Warn("groupsettings: get failed — immunity unknown, failing closed", logger.Int64("group_id", groupID), logger.Error(err))
		return nil, false
	}
	if snap.Degraded || (snap.GroupID != 0 && snap.GroupID != groupID) {
		s.log.Warn("groupsettings: degraded/mismatched snapshot — immunity unknown, failing closed",
			logger.Int64("group_id", groupID), logger.Int64("snapshot_group_id", snap.GroupID),
			logger.Bool("degraded", snap.Degraded))
		return snap, false
	}
	return snap, true
}

// mediaGateOutcome is the pure producer gate for one media event: ""
// allows scan+action; anything else suppresses. VIP/exempt/admin/creator
// of this group, dry-run, NSFW disabled, and unknown settings all
// suppress — checked before the inference model is ever called.
func mediaGateOutcome(snap *groupsettings.Snapshot, known bool, userID int64) string {
	// Shared three-state gate first: a degraded/default snapshot (NSFW
	// on by default, immunity lists empty) is unknown, never a basis
	// for scanning or punishment.
	immunity := groupsettings.ProducerImmunityInSnapshot(snap, 0, userID, time.Now())
	switch {
	case !known || immunity.State == groupsettings.ImmunityUnknown:
		return "immunity_unknown"
	case !snap.Settings.NSFWEnabled:
		return "nsfw_disabled"
	case immunity.State == groupsettings.ImmunityImmune:
		return "immune"
	case snap.Settings.DryRunEnabled:
		return "dry_run"
	}
	return ""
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

	snap, known := s.resolveSnapshot(ctx, event.ChatID)
	if outcome := mediaGateOutcome(snap, known, event.UserID); outcome != "" {
		s.log.Info("nsfw media suppressed by producer gate",
			logger.String("outcome", outcome),
			logger.Int64("group_id", event.ChatID),
			logger.Int64("user_id", event.UserID),
		)
		_ = msg.Ack()
		return
	}
	settings := snap.Settings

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
		if err := s.takeAction(ctx, event, resp, settings); err != nil {
			s.log.Warn("NSFW action publish failed — retrying source event", logger.Error(err))
			s.dl.HandleNak(ctx, msg, s.cfg.MaxDeliver, 0, models.SubjectMedia, err)
			return
		}
	} else {
		scansTotal.WithLabelValues(event.MediaType, "clean").Inc()
	}

	_ = msg.Ack()
}

// nsfwDefaultMuteSecs is the punitive action nsfw-scanner has always
// taken (24h mute) when a group hasn't configured a Policies["content.nsfw"]
// mode via /panel — preserved exactly as the no-policy default so a group
// that never touches the new mode picker sees no behavior change at all.
const nsfwDefaultMuteSecs = 86400

// nsfwEnforcementPlan is what takeAction actually decides — pulled out
// as a pure function of Settings (no Publish, no logging) so the
// decision logic itself is unit-testable without a live NATS publisher,
// which this package's own test file has never had a double for.
type nsfwEnforcementPlan struct {
	doDelete          bool
	hasPunitiveAction bool
	action            models.ActionType
	durationSecs      int64
}

// resolveNSFWEnforcementPlan mirrors shared/models.actionsFromPolicy's own
// "delete is independent of action, but don't double-publish a delete-only
// action on top of spec.Delete" guard — nsfw-scanner is a standalone
// service, not part of the Rule Engine, so it can't just call that
// function directly (it takes a TextEvent/Violation shape this package
// has no equivalent of), but the semantics should still match exactly.
func resolveNSFWEnforcementPlan(settings groupsettings.Settings) nsfwEnforcementPlan {
	spec, ok := settings.Policies["content.nsfw"]
	hasPolicy := ok && spec.Enabled

	if !hasPolicy {
		return nsfwEnforcementPlan{doDelete: true, hasPunitiveAction: true, action: models.ActionMute, durationSecs: nsfwDefaultMuteSecs}
	}

	plan := nsfwEnforcementPlan{doDelete: spec.Delete}
	actionType, ok := spec.Action.ToActionType()
	if !ok {
		// PolicyActionOff/PolicyActionNotify or unrecognized — delete only.
		return plan
	}
	if spec.Delete && actionType == models.ActionDelete {
		// Already covered by the delete above — no separate punitive
		// publish, matching actionsFromPolicy's deleteAlreadyCoveredByAction.
		return plan
	}
	plan.hasPunitiveAction = true
	plan.action = actionType
	plan.durationSecs = spec.Duration
	return plan
}

// publishViolationEvidence replaces this file's two former synchronous
// s.mongo.SaveViolationEvidence calls (takeAction below and handleProfile's
// scam/porn branch) with a best-effort publish to
// models.SubjectViolationEvidenceRecorded — the SAME subject
// message-analyzer's own archiveViolations publishes to (see
// models.ViolationEvidenceRecordedEvent's own doc comment for why one
// shared subject/consumer, hosted in message-analyzer, was chosen over a
// second independent consumer here). Best-effort and non-blocking, matching
// this file's own pre-existing "Mongo is best-effort" contract exactly: a
// publish failure here must never block NSFW/profile enforcement, which
// already runs independently of this call either way. Guarded on s.pub, not
// s.mongo — same reasoning as message-analyzer's own
// publishViolationEvidence: this process's own Mongo configuration is no
// longer this call's concern, only the (message-analyzer) consumer's.
func (s *Scanner) publishViolationEvidence(ctx context.Context, evt models.ViolationEvidenceRecordedEvent) {
	if s.pub == nil {
		return
	}
	if err := s.pub.Publish(ctx, models.SubjectViolationEvidenceRecorded, evt); err != nil {
		s.log.Warn("violation evidence publish failed", logger.Error(err))
	}
}

func (s *Scanner) takeAction(ctx context.Context, event models.MediaEvent, resp *inferenceResponse, settings groupsettings.Settings) error {
	reason := fmt.Sprintf("nsfw %s (%.0f%% confidence)", event.MediaType, resp.Confidence*100)

	nsfwConfidence := resp.Confidence
	s.publishViolationEvidence(ctx, models.ViolationEvidenceRecordedEvent{
		Envelope:      models.NewEventEnvelope("nsfw-scanner", 0, 0),
		GroupID:       event.ChatID,
		UserID:        event.UserID,
		ViolationType: string(models.ViolationNSFW),
		Detail:        fmt.Sprintf("media_type=%s", event.MediaType),
		Confidence:    &nsfwConfidence,
		SourceService: "nsfw-scanner",
		RefMessageID:  event.MessageID,
	})

	confidence := resp.Confidence
	plan := resolveNSFWEnforcementPlan(settings)

	// Delete the message — on by default (nsfw-scanner's own behavior
	// since it existed), skipped only if an admin explicitly configured a
	// policy with Delete:false (the same "delete is independent of
	// action" semantics every other policy-driven lock already has).
	if plan.doDelete {
		del := models.ActionRequest{
			GroupID:    event.ChatID,
			UserID:     event.UserID,
			MessageID:  event.MessageID,
			Action:     models.ActionDelete,
			Reason:     reason,
			RuleName:   "nsfw-scanner",
			Producer:   "nsfw-scanner/media",
			AuthorID:   event.UserID,
			Confidence: &confidence,
		}
		if err := s.pub.Publish(ctx, del.ActionSubject(), del); err != nil {
			return fmt.Errorf("publish nsfw delete: %w", err)
		}
	}

	// Punitive action: the admin's configured mode (warn/mute/kick/ban),
	// or the historical default (mute 24h) when nothing is configured —
	// 2026-08-29 fix, "بعد تمامی قفل ها اکشن رو دارن" (every lock should
	// have the delete/warn/mute/ban action picker): NSFW always ignored
	// Policies entirely before this, unlike every Rule-Engine/structural
	// lock.
	if !plan.hasPunitiveAction {
		s.log.Warn("NSFW content actioned",
			logger.Int64("user_id", event.UserID), logger.Int64("group_id", event.ChatID), logger.Float64("confidence", resp.Confidence))
		return nil
	}

	punitive := models.ActionRequest{
		GroupID:    event.ChatID,
		UserID:     event.UserID,
		MessageID:  event.MessageID,
		Action:     plan.action,
		Reason:     reason,
		Duration:   int(plan.durationSecs),
		RuleName:   "nsfw-scanner",
		Producer:   "nsfw-scanner/media",
		Confidence: &confidence,
	}
	if err := s.pub.Publish(ctx, punitive.ActionSubject(), punitive); err != nil {
		return fmt.Errorf("publish nsfw %s: %w", plan.action, err)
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

		// Correct evidence type: a scam profile is not profanity.
		violationType := models.ViolationType("scam_profile")
		if resp.IsPorn {
			violationType = models.ViolationNSFW
		}
		profileConfidence := resp.Confidence
		s.publishViolationEvidence(ctx, models.ViolationEvidenceRecordedEvent{
			Envelope:      models.NewEventEnvelope("nsfw-scanner", 0, 0),
			UserID:        event.UserID,
			ViolationType: string(violationType),
			Detail:        fmt.Sprintf("%v %v", safeobs.SafeString("username", event.Username).Val, safeobs.SafeString("reason", resp.Reason).Val),
			Confidence:    &profileConfidence,
			SourceService: "nsfw-scanner",
		})

		// Automatic global ban from a profile verdict is OFF (fix-court
		// section 1.3): no ActionGlobalBan is ever built here. The
		// evidence record above is the only output — a suggestion for
		// human review, with the correct violation type. Any future
		// action needs the owner decision (OD-GLOBAL-01) and may only
		// ever act in the origin group behind that group's immunity gate.
		s.log.Warn("scam/porn profile recorded as evidence only — no automatic global ban",
			logger.Int64("user_id", event.UserID))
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
	settings groupsettings.SettingsGetter,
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
