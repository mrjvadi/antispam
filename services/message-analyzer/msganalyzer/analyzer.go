package msganalyzer

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/nats-io/nats.go/jetstream"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/mongostore"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/publisher"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
	"github.com/mrjvadi/antispamV2/shared/safeobs"
	"github.com/mrjvadi/antispamV2/shared/tracer"

	"github.com/mrjvadi/antispamV2/services/message-analyzer/msganalyzer/normalizer"
	"github.com/mrjvadi/antispamV2/services/message-analyzer/msganalyzer/rules"
)

var invisibleRe = regexp.MustCompile(`[\x{200B}-\x{200F}\x{FEFF}\x{00AD}]`)

// newRegistry builds the fixed, compile-time set of Rules (prog.md §14/§15)
// every Analyzer runs. longTextThreshold is the only rule-specific system
// constant baked in at construction — every other rule reads its threshold
// from the per-message PipelineContext, since those can be overridden per
// group.
func newRegistry(longTextThreshold int) *rules.Registry {
	return rules.NewRegistry(
		rules.CrossGroupRule{},
		rules.LinkRule{},
		rules.FloodRule{},
		rules.LongTextRule{Threshold: longTextThreshold},
		rules.ForwardedRule{},
		rules.HashtagRule{},
		rules.ProfanityRule{},
		rules.InlineBotRule{},
		rules.DuplicateMessageRule{},
		rules.CyrillicRule{},
		rules.EnglishTextRule{},
		rules.PersianTextRule{},
		rules.ZalgoRule{},
		rules.EmojiRule{},
		rules.MentionRule{},
	)
}

// storeIface decouples Analyzer from *redisstore.Store for testability.
type storeIface interface {
	IsDuplicate(ctx context.Context, groupID, messageID int64, ttl time.Duration) (bool, error)
	IncrFlood(ctx context.Context, groupID, userID int64, window time.Duration) (int64, error)
	RecordCrossGroup(ctx context.Context, userID int64, hash string, groupID int64, ttl time.Duration) (int64, error)
	GetCrossGroupMembers(ctx context.Context, userID int64, hash string) ([]string, error)
	RecordUserGroupHash(ctx context.Context, groupID, userID int64, hash string, ttl time.Duration) (int64, error)
}

type Analyzer struct {
	js        jetstream.JetStream
	pub       *publisher.Publisher
	store     storeIface
	mongo     *mongostore.Store
	pg        *pgstore.Store
	settings  *groupsettings.Store
	registry  *rules.Registry
	cfg       sharedcfg.NATSConfig
	profanity map[string]struct{}
	// reviewConfidenceThreshold (phase 3K): a Violation with Confidence
	// below this is held in the Review Queue instead of driving an
	// automatic action — mirrors nsfw-scanner's nsfwThreshold pattern.
	reviewConfidenceThreshold float64
	// system-default thresholds, used when a group has no per-group override
	crossGroupThreshold int
	crossGroupTTL       time.Duration
	longTextThreshold   int
	maxLinks            int
	maxHashtagsAllowed  int
	floodMax            int
	floodWindow         time.Duration
	dedupTTL            time.Duration
	// duplicateTTL bounds how long a (user, group, hash) triple is
	// remembered for DuplicateMessageRule — long enough to catch a user
	// reposting the same text a few minutes apart, short enough that an
	// old message doesn't count against someone reusing a phrase weeks
	// later.
	duplicateTTL time.Duration
	log          *logger.Logger
}

func New(js jetstream.JetStream, pub *publisher.Publisher, store *redisstore.Store, mongo *mongostore.Store, pg *pgstore.Store, settings *groupsettings.Store, cfg sharedcfg.NATSConfig, log *logger.Logger) *Analyzer {
	longTextThreshold := sharedcfg.Int("LONG_TEXT_THRESHOLD", 4000)
	a := &Analyzer{
		js:                        js,
		pub:                       pub,
		store:                     store,
		mongo:                     mongo,
		pg:                        pg,
		settings:                  settings,
		registry:                  newRegistry(longTextThreshold),
		cfg:                       cfg,
		profanity:                 map[string]struct{}{},
		crossGroupThreshold:       sharedcfg.Int("CROSS_GROUP_THRESHOLD", 3),
		crossGroupTTL:             sharedcfg.Duration("CROSS_GROUP_TTL", 120*time.Second),
		longTextThreshold:         longTextThreshold,
		maxLinks:                  sharedcfg.Int("MAX_LINKS_ALLOWED", 3),
		maxHashtagsAllowed:        sharedcfg.Int("MAX_HASHTAGS_ALLOWED", 5),
		floodMax:                  sharedcfg.Int("FLOOD_MAX_MSGS", 10),
		floodWindow:               sharedcfg.Duration("FLOOD_WINDOW", 10*time.Second),
		dedupTTL:                  sharedcfg.Duration("REDIS_DEDUP_TTL", 120*time.Second),
		duplicateTTL:              sharedcfg.Duration("DUPLICATE_MSG_TTL", 10*time.Minute),
		reviewConfidenceThreshold: sharedcfg.Float("REVIEW_CONFIDENCE_THRESHOLD", 0.7),
		log:                       log,
	}
	if path := sharedcfg.Env("PROFANITY_LIST_PATH", ""); path != "" {
		_ = a.loadProfanity(path)
	}
	return a
}

// resolveSettings fetches the group's live settings snapshot. Best-effort:
// a missing store or a lookup failure falls back to permissive system
// defaults (anti-spam and cross-group checks on, no per-group filters set)
// rather than blocking the moderation pipeline.
func (a *Analyzer) resolveSettings(ctx context.Context, groupID int64) groupsettings.Settings {
	if a.settings == nil {
		return groupsettings.Settings{AntiSpamEnabled: true, CrossGroupEnabled: true}
	}
	snap, err := a.settings.Get(ctx, groupID)
	if err != nil {
		a.log.Warn("groupsettings: get failed — using defaults", logger.Int64("group_id", groupID), logger.Error(err))
		return groupsettings.Settings{AntiSpamEnabled: true, CrossGroupEnabled: true}
	}
	return snap.Settings
}

func resolveIntPtr(p *int, def int) int {
	if p != nil {
		return *p
	}
	return def
}

func resolveDurationSecs(p *int, def time.Duration) time.Duration {
	if p != nil {
		return time.Duration(*p) * time.Second
	}
	return def
}

func (a *Analyzer) Name() string { return "message-analyzer" }

func (a *Analyzer) Start(ctx context.Context) error {
	cons, err := a.js.CreateOrUpdateConsumer(ctx, models.StreamName, jetstream.ConsumerConfig{
		Name: "message-analyzer", Durable: "message-analyzer",
		FilterSubject: models.SubjectText,
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       a.cfg.AckWait,
		MaxDeliver:    a.cfg.MaxDeliver,
		MaxAckPending: a.cfg.MaxAckPending,
	})
	if err != nil {
		return fmt.Errorf("consumer: %w", err)
	}

	a.log.Info("message-analyzer started")
	cc, err := cons.Consume(func(msg jetstream.Msg) { a.handle(ctx, msg) })
	if err != nil {
		return fmt.Errorf("consume: %w", err)
	}
	defer cc.Stop()
	<-ctx.Done()
	return nil
}

func (a *Analyzer) handle(ctx context.Context, msg jetstream.Msg) {
	ctx = tracer.FromNATSHeaders(ctx, msg.Headers())
	ctx, span := tracer.Start(ctx, "analyze")
	defer span.End()

	var event models.TextEvent
	if err := json.Unmarshal(msg.Data(), &event); err != nil {
		_ = msg.Term()
		return
	}

	// Dedup
	if dup, _ := a.store.IsDuplicate(ctx, event.ChatID, event.MessageID, a.dedupTTL); dup {
		_ = msg.Ack()
		return
	}

	settings := a.resolveSettings(ctx, event.ChatID)
	if !settings.AntiSpamEnabled {
		_ = msg.Ack()
		return
	}

	// Filters (phase 3I): an auto-reply isn't a punitive action, so this
	// fires independent of exemption status and short-circuits the Rule
	// Engine entirely.
	if content, found := matchFilter(settings, event.Text); found {
		reply := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: content}
		if err := a.pub.Publish(ctx, reply.ActionSubject(), reply); err != nil {
			a.log.Warn("filter reply publish failed — retrying source event", logger.Error(err))
			_ = msg.Nak()
			return
		}
		_ = msg.Ack()
		return
	}

	// Exempt users (Rose's Approvals / DigiAnti's معاف — phase 3G) are
	// immune to every automated Rule Engine action.
	if isExempt(settings, event.UserID) {
		_ = msg.Ack()
		return
	}

	a.emitBehaviorSignal(ctx, models.BehaviorSignalEvent{
		UserID: event.UserID, GroupID: event.ChatID, MessageID: event.MessageID,
		Timestamp: time.Unix(event.Date, 0), SignalType: models.SignalMessageSeen,
	})

	normalized := a.normalize(event.Text)
	// Digit-masking (prog.md §33) folds phone-number/amount-only variants
	// of the same spam campaign onto one fingerprint — applied on top of
	// normalize's existing Unicode/whitespace cleanup, right before hashing.
	masked := maskDigits(normalized)
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(masked)))
	domainSig := domainSignature(rules.ExtractDomains(normalized))

	// Plan 009 Phase B — shadow-only comparison against the new
	// normalizer.TextViews pipeline. Metric only; the Rule Engine and
	// cross-group duplicate detection below still consume the legacy
	// hash/normalized values exclusively. See metrics.go's own doc
	// comment for the cardinality reasoning.
	shadowHash := fmt.Sprintf("%x", sha256.Sum256([]byte(normalizer.Build(event.Text).DigitMasked)))
	observeShadowFingerprint(shadowHash == hash)

	// Publish hashed event for cross-spam engine — SimHash and the domain
	// signature are additional fingerprint dimensions (prog.md §33), not a
	// replacement for the exact hash above.
	if err := a.pub.Publish(ctx, models.SubjectHashed, models.HashedEvent{
		UserID: event.UserID, GroupID: event.ChatID,
		MessageID:       event.MessageID,
		Hash:            hash,
		Date:            event.Date,
		SimHash:         simHashHex(masked),
		DomainSignature: domainSig,
	}); err != nil {
		a.log.Warn("hashed event publish failed — retrying source event", logger.Error(err))
		_ = msg.Nak()
		return
	}

	pctx := a.buildPipelineContext(ctx, event, normalized, hash, domainSig, settings)
	result := a.registry.Run(ctx, pctx)
	violations := result.Violations

	a.archiveViolations(ctx, event, hash, violations, pctx.ShadowNormalizerVersion)

	for _, v := range violations {
		a.emitBehaviorSignal(ctx, models.BehaviorSignalEvent{
			UserID: event.UserID, GroupID: event.ChatID, MessageID: event.MessageID,
			Timestamp: time.Unix(event.Date, 0), SignalType: behaviorSignalForViolation(v.Type),
			Weight: float64(v.Severity), RuleName: v.Rule, RuleVersion: v.RuleVersion,
			Confidence: v.Confidence, TextHash: hash,
		})
	}

	// Quarantine / Review Queue (phase 3K, prog.md §45): a violation whose
	// rule scored it below reviewConfidenceThreshold is held for admin
	// approval instead of driving an automatic action. Unscored violations
	// (Confidence == nil, i.e. every rule that predates this field) are
	// unaffected — this only changes behavior for the specific rules that
	// opted into scoring themselves.
	autoViolations, reviewViolations := PartitionByConfidence(violations, a.reviewConfidenceThreshold)
	if len(reviewViolations) > 0 {
		a.enqueueReview(ctx, event, reviewViolations)
	}

	actions := models.BuildActionsFromViolations(event, autoViolations, settings.Policies)
	if pctx.DryRun {
		// Simulation (prog.md §42): every Rule already ran normally above —
		// only the side effect changes. No Telegram action executes; what
		// would have happened is logged instead, scoped per group so a
		// dry-run in one group never affects another.
		for _, action := range actions {
			a.log.Info("dry run — action suppressed",
				logger.Int64("group_id", event.ChatID),
				logger.Int64("user_id", event.UserID),
				logger.Int64("message_id", event.MessageID),
				logger.String("action", string(action.Action)),
				safeobs.SafeString("reason", action.Reason),
			)
		}
	} else {
		for _, action := range actions {
			if err := a.pub.Publish(ctx, action.ActionSubject(), action); err != nil {
				a.log.Warn("action publish failed — retrying source event", logger.Error(err), logger.String("action", string(action.Action)))
				_ = msg.Nak()
				return
			}
		}
	}

	if err := msg.Ack(); err != nil && !errors.Is(err, jetstream.ErrMsgAlreadyAckd) {
		a.log.Warn("ack failed", logger.Error(err))
	}
}

// archiveViolations writes the flagged message and its evidence to Mongo.
// Clean messages (no violations) are never archived. Mongo is best-effort —
// a write failure here must never block the moderation pipeline.
func (a *Analyzer) archiveViolations(ctx context.Context, event models.TextEvent, hash string, violations []models.Violation, normalizerVersion string) {
	if a.mongo == nil || len(violations) == 0 {
		return
	}

	if err := a.mongo.ArchiveMessage(ctx, mongostore.MessageArchiveDoc{
		GroupID:        event.ChatID,
		UserID:         event.UserID,
		MessageID:      event.MessageID,
		Text:           event.Text,
		NormalizedHash: hash,
		Entities:       event.Entities,
	}); err != nil {
		a.log.Warn("mongo archive message failed", logger.Error(err))
	}

	for _, v := range violations {
		if err := a.mongo.SaveViolationEvidence(ctx, mongostore.ViolationEvidenceDoc{
			GroupID:           event.ChatID,
			UserID:            event.UserID,
			ViolationType:     string(v.Type),
			Severity:          v.Severity,
			Detail:            v.Detail,
			Confidence:        v.Confidence,
			SourceService:     "message-analyzer",
			RefMessageID:      event.MessageID,
			NormalizerVersion: normalizerVersion,
		}); err != nil {
			a.log.Warn("mongo save violation evidence failed", logger.Error(err))
		}
	}
}

func (a *Analyzer) normalize(text string) string {
	text = invisibleRe.ReplaceAllString(text, "")
	text = normalizeUnicode(text)
	text = strings.ToLower(text)
	var sb strings.Builder
	prevSpace := false
	for _, r := range text {
		if unicode.IsSpace(r) {
			if !prevSpace {
				sb.WriteRune(' ')
			}
			prevSpace = true
		} else {
			sb.WriteRune(r)
			prevSpace = false
		}
	}
	return strings.TrimSpace(sb.String())
}

// buildPipelineContext assembles a rules.PipelineContext for one message:
// resolves per-group-or-system-default thresholds, then fetches the two
// I/O-dependent facts (flood counter, cross-group membership) exactly once
// so every Rule's Evaluate stays pure. Cross-group tracking is skipped
// entirely (zero-value facts) when the group has it disabled — it costs a
// Redis SADD the group opted out of, not just a rule no-op.
func (a *Analyzer) buildPipelineContext(ctx context.Context, event models.TextEvent, normalized, hash, domainSig string, settings groupsettings.Settings) *rules.PipelineContext {
	pctx := &rules.PipelineContext{
		Event:                   event,
		Normalized:              normalized,
		Hash:                    hash,
		Settings:                settings,
		MaxLinks:                resolveIntPtr(settings.MaxLinksAllowed, a.maxLinks),
		MaxHashtags:             resolveIntPtr(settings.MaxHashtagsAllowed, a.maxHashtagsAllowed),
		FloodMax:                resolveIntPtr(settings.FloodMaxMsgs, a.floodMax),
		CrossGroupThreshold:     a.crossGroupThreshold,
		MaxTextLength:           resolveIntPtr(settings.MaxTextLength, 0),
		Profanity:               a.profanity,
		DryRun:                  settings.DryRunEnabled,
		ShadowNormalizerVersion: normalizer.Version,
	}

	if settings.BlockDuplicateMsg {
		if count, err := a.store.RecordUserGroupHash(ctx, event.ChatID, event.UserID, hash, a.duplicateTTL); err == nil {
			pctx.DuplicateCount = count
		}
	}

	floodWindow := resolveDurationSecs(settings.FloodWindowSecs, a.floodWindow)
	if count, err := a.store.IncrFlood(ctx, event.ChatID, event.UserID, floodWindow); err == nil {
		pctx.FloodCount = count
	}

	if settings.CrossGroupEnabled {
		if count, err := a.store.RecordCrossGroup(ctx, event.UserID, hash, event.ChatID, a.crossGroupTTL); err == nil {
			pctx.CrossGroupCount = count
			if count > int64(a.crossGroupThreshold) {
				pctx.CrossGroupGroups, _ = a.store.GetCrossGroupMembers(ctx, event.UserID, hash)
			}
		}

		// Domain-signature cross-group check (prog.md §33): the same
		// advertised domain(s) reposted with different wording across
		// groups the user is in — the text hash above would miss this
		// entirely. Merged into the same CrossGroupCount/Groups facts
		// CrossGroupRule already reads, taking whichever signal is
		// stronger rather than adding a second Rule/field.
		if domainSig != "" {
			if count, err := a.store.RecordCrossGroup(ctx, event.UserID, domainSig, event.ChatID, a.crossGroupTTL); err == nil {
				if count > pctx.CrossGroupCount {
					pctx.CrossGroupCount = count
				}
				if count > int64(a.crossGroupThreshold) {
					groups, _ := a.store.GetCrossGroupMembers(ctx, event.UserID, domainSig)
					pctx.CrossGroupGroups = mergeUnique(pctx.CrossGroupGroups, groups)
				}
			}
		}
	}

	return pctx
}

// mergeUnique appends b's elements onto a, skipping any already present.
func mergeUnique(a, b []string) []string {
	seen := make(map[string]struct{}, len(a))
	for _, v := range a {
		seen[v] = struct{}{}
	}
	for _, v := range b {
		if _, ok := seen[v]; !ok {
			a = append(a, v)
			seen[v] = struct{}{}
		}
	}
	return a
}

func (a *Analyzer) loadProfanity(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		w := strings.TrimSpace(strings.ToLower(sc.Text()))
		if w != "" && !strings.HasPrefix(w, "#") {
			a.profanity[w] = struct{}{}
		}
	}
	return sc.Err()
}

// normalizeUnicode applies basic Unicode normalization without external deps.
// Folds compatibility characters and removes variation selectors.
func normalizeUnicode(s string) string {
	// Remove Unicode variation selectors (U+FE00–U+FE0F, U+E0100–U+E01EF)
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r >= 0xFE00 && r <= 0xFE0F {
			continue
		}
		if r >= 0xE0100 && r <= 0xE01EF {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// ── Public API for testing ────────────────────────────────────────────────────

// AnalysisResult holds the output of a single message analysis pass.
type AnalysisResult struct {
	Hash       string
	Violations []models.Violation
	Actions    []models.ActionRequest
	// DryRun mirrors PipelineContext.DryRun (prog.md §42) — Analyze itself
	// never publishes regardless, so this is only for tests/callers that
	// want to confirm the flag actually propagated from Settings.
	DryRun bool
}

// Analyze runs the Rule Engine on a TextEvent through the same
// PipelineContext/Registry path handle() uses. Used by unit tests.
func (a *Analyzer) Analyze(ctx context.Context, event models.TextEvent) (*AnalysisResult, error) {
	return a.AnalyzeWithSettings(ctx, event, a.resolveSettings(ctx, event.ChatID))
}

// AnalyzeWithSettings is Analyze with settings resolution replaced by an
// explicit value — lets tests exercise settings-dependent behavior (e.g.
// DryRunEnabled) without a real groupsettings.Store, the same way
// NewWithStore lets them replace the Redis-backed store.
func (a *Analyzer) AnalyzeWithSettings(ctx context.Context, event models.TextEvent, settings groupsettings.Settings) (*AnalysisResult, error) {
	// Filters (phase 3I) fire independent of exemption/spam status — an
	// auto-reply isn't a punitive action — and short-circuit the Rule
	// Engine entirely, same as exemption below.
	if content, found := matchFilter(settings, event.Text); found {
		reply := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: content}
		return &AnalysisResult{Actions: []models.ActionRequest{reply}}, nil
	}

	// Exempt users (Rose's Approvals / DigiAnti's معاف — phase 3G) are
	// immune to every automated Rule Engine action; short-circuit before
	// any rule runs, same shape as the normalized=="" early return below.
	if isExempt(settings, event.UserID) {
		return &AnalysisResult{}, nil
	}

	normalized := a.normalize(event.Text)
	if normalized == "" {
		return &AnalysisResult{}, nil
	}

	masked := maskDigits(normalized)
	h := sha256.Sum256([]byte(masked))
	hash := fmt.Sprintf("%x", h)
	domainSig := domainSignature(rules.ExtractDomains(normalized))

	pctx := a.buildPipelineContext(ctx, event, normalized, hash, domainSig, settings)
	res := a.registry.Run(ctx, pctx)

	result := &AnalysisResult{Hash: hash, Violations: res.Violations, DryRun: pctx.DryRun}
	result.Actions = models.BuildActionsFromViolations(event, result.Violations, settings.Policies)
	return result, nil
}

// NewWithStore creates an Analyzer with a custom store — used by unit tests.
func NewWithStore(store storeIface) *Analyzer {
	const longTextThreshold = 4000
	return &Analyzer{
		store:                     store,
		registry:                  newRegistry(longTextThreshold),
		profanity:                 map[string]struct{}{},
		crossGroupThreshold:       3,
		crossGroupTTL:             120 * time.Second,
		longTextThreshold:         longTextThreshold,
		maxLinks:                  3,
		floodMax:                  10,
		floodWindow:               10 * time.Second,
		dedupTTL:                  120 * time.Second,
		duplicateTTL:              10 * time.Minute,
		maxHashtagsAllowed:        5,
		reviewConfidenceThreshold: 0.7,
	}
}

// NewWithConfig creates an Analyzer driven by a typed Config.
func NewWithConfig(
	js jetstream.JetStream,
	pub *publisher.Publisher,
	store storeIface,
	mongo *mongostore.Store,
	pg *pgstore.Store,
	settings *groupsettings.Store,
	cfg sharedcfg.NATSConfig,
	acfg Config,
	log *logger.Logger,
) *Analyzer {
	a := &Analyzer{
		js:                        js,
		pub:                       pub,
		store:                     store,
		mongo:                     mongo,
		pg:                        pg,
		settings:                  settings,
		registry:                  newRegistry(acfg.LongTextThreshold),
		cfg:                       cfg,
		profanity:                 map[string]struct{}{},
		crossGroupThreshold:       acfg.CrossGroupThreshold,
		crossGroupTTL:             acfg.CrossGroupTTL,
		longTextThreshold:         acfg.LongTextThreshold,
		maxLinks:                  acfg.MaxLinksAllowed,
		maxHashtagsAllowed:        acfg.MaxHashtagsAllowed,
		floodMax:                  acfg.FloodMaxMsgs,
		floodWindow:               acfg.FloodWindow,
		dedupTTL:                  acfg.DedupTTL,
		duplicateTTL:              10 * time.Minute,
		reviewConfidenceThreshold: 0.7,
		log:                       log,
	}
	if acfg.ProfanityListPath != "" {
		_ = a.loadProfanity(acfg.ProfanityListPath)
	}
	return a
}
