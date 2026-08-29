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
	"sync"
	"time"
	"unicode"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/nats-io/nats.go/jetstream"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/mongostore"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/publisher"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
	"github.com/mrjvadi/antispamV2/shared/safeobs"
	"github.com/mrjvadi/antispamV2/shared/tracer"

	"github.com/mrjvadi/antispamV2/services/message-analyzer/msganalyzer/normalizer"
	"github.com/mrjvadi/antispamV2/services/message-analyzer/msganalyzer/profanity"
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
		rules.PlainTextRule{},
		rules.NumbersRule{},
		rules.CodeRule{},
		rules.BoldRule{},
		rules.ItalicRule{},
		rules.HyperlinkRule{},
		rules.PhoneRule{},
		rules.EmailRule{},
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
	js       jetstream.JetStream
	pub      *publisher.Publisher
	store    storeIface
	mongo    *mongostore.Store
	pg       *pgstore.Store
	settings *groupsettings.Store
	registry *rules.Registry
	cfg      sharedcfg.NATSConfig
	// profanityByLang holds one word set per embedded language file (see
	// the profanity package's own doc comment for why these are embedded
	// rather than left to an operator-supplied path). profanityMu guards
	// profanityUnions, a lazily-built cache of "english ∪ this group's
	// language" — computed once per language actually seen, not on every
	// message, since a group's Settings.Language rarely changes.
	profanityByLang map[string]map[string]struct{}
	profanityMu     sync.Mutex
	profanityUnions map[string]map[string]struct{}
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
		profanityByLang:           profanity.Load(),
		profanityUnions:           map[string]map[string]struct{}{},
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
	// Optional supplement on top of the embedded "en" list — see
	// profanity.go's own doc comment on why an external file is no longer
	// the only source.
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
	return a.resolveSnapshot(ctx, groupID).Settings
}

// resolveSnapshot is resolveSettings' full-Snapshot sibling — added
// 2026-08-29 alongside isGroupAdmin so handle()/handleMedia() can check a
// sender's real Telegram admin status (Snapshot.Admins) without a second
// groupsettings.Store round-trip. resolveSettings above stays as a thin
// wrapper for the one caller (Analyze) that only ever wanted Settings.
func (a *Analyzer) resolveSnapshot(ctx context.Context, groupID int64) *groupsettings.Snapshot {
	defaults := &groupsettings.Snapshot{Settings: groupsettings.Settings{AntiSpamEnabled: true, CrossGroupEnabled: true}}
	if a.settings == nil {
		return defaults
	}
	snap, err := a.settings.Get(ctx, groupID)
	if err != nil {
		a.log.Warn("groupsettings: get failed — using defaults", logger.Int64("group_id", groupID), logger.Error(err))
		return defaults
	}
	return snap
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
	textConsumer, err := a.js.CreateOrUpdateConsumer(ctx, models.StreamName, jetstream.ConsumerConfig{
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
	textCC, err := textConsumer.Consume(func(msg jetstream.Msg) { a.handle(ctx, msg) })
	if err != nil {
		return fmt.Errorf("consume: %w", err)
	}
	defer textCC.Stop()

	mediaConsumer, err := a.js.CreateOrUpdateConsumer(ctx, models.StreamName, jetstream.ConsumerConfig{
		Name: "message-analyzer-media", Durable: "message-analyzer-media",
		FilterSubject: models.SubjectMediaFilter,
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       a.cfg.AckWait,
		MaxDeliver:    a.cfg.MaxDeliver,
		MaxAckPending: a.cfg.MaxAckPending,
	})
	if err != nil {
		return fmt.Errorf("media consumer: %w", err)
	}
	mediaCC, err := mediaConsumer.Consume(func(msg jetstream.Msg) { a.handleMedia(ctx, msg) })
	if err != nil {
		return fmt.Errorf("consume media: %w", err)
	}
	defer mediaCC.Stop()
	<-ctx.Done()
	return nil
}

func (a *Analyzer) handleMedia(ctx context.Context, msg jetstream.Msg) {
	start := time.Now()
	defer func() { handleDuration.WithLabelValues("media").Observe(time.Since(start).Seconds()) }()

	ctx = tracer.FromNATSHeaders(ctx, msg.Headers())
	ctx, span := tracer.Start(ctx, "analyze-media")
	defer span.End()

	var event models.MediaEvent
	if err := json.Unmarshal(msg.Data(), &event); err != nil {
		_ = msg.Term()
		return
	}
	snap := a.resolveSnapshot(ctx, event.ChatID)
	settings := snap.Settings
	if !settings.AntiSpamEnabled || isExempt(settings, event.UserID) || isVIP(settings, event.UserID) || isGroupAdmin(snap.Admins, event.UserID) || event.FileUniqueID == "" {
		_ = msg.Ack()
		return
	}
	if _, blocked := matchMediaFilter(settings, event.FileUniqueID); !blocked {
		_ = msg.Ack()
		return
	}
	del := models.ActionRequest{GroupID: event.ChatID, MessageID: event.MessageID, Action: models.ActionDelete, Reason: "blocked by media filter"}
	if err := a.pub.Publish(ctx, del.ActionSubject(), del); err != nil {
		a.log.Warn("media filter delete publish failed — retrying source event", logger.Error(err))
		_ = msg.Nak()
		return
	}
	_ = msg.Ack()
}

func (a *Analyzer) handle(ctx context.Context, msg jetstream.Msg) {
	start := time.Now()
	defer func() { handleDuration.WithLabelValues("text").Observe(time.Since(start).Seconds()) }()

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

	snap := a.resolveSnapshot(ctx, event.ChatID)
	settings := snap.Settings
	if !settings.AntiSpamEnabled {
		_ = msg.Ack()
		return
	}

	// Exempt users (Rose's Approvals / DigiAnti's معاف — phase 3G) and
	// real Telegram admins (Snapshot.Admins — 2026-08-29 fix, "قفل فحش
	// روی ادمین ها ... هم کار میکنه": every reference bot treats admins
	// as always exempt from locks, this one never did) are immune to
	// every automated Rule Engine action, including a filter match below
	// (deleting a message is exactly the kind of automated action
	// exemption exists to opt a trusted user out of) — checked before
	// filters now, not after (2026-08-13 fix, see below).
	if isExempt(settings, event.UserID) || isVIP(settings, event.UserID) || isGroupAdmin(snap.Admins, event.UserID) {
		_ = msg.Ack()
		return
	}

	// قفل تبچی — the second enforcement point (events-manager's handleJoin
	// is the other): a confirmed Tabchi speaking in a group that opted in
	// is banned on the spot. Placed after the exempt/VIP gate on purpose —
	// an explicitly trusted user outranks a shared detection verdict — and
	// before any rule evaluation, since nothing about this message's
	// content changes the outcome.
	if TabchiShouldBan(ctx, a.pg, settings, event.UserID) {
		ban := models.ActionRequest{
			GroupID: event.ChatID, UserID: event.UserID, Action: models.ActionBan,
			Reason: "tabchi: confirmed advertising account", RuleName: "tabchi",
		}
		a.publishBestEffort(ctx, ban)
		del := models.ActionRequest{GroupID: event.ChatID, MessageID: event.MessageID, Action: models.ActionDelete, Reason: "tabchi"}
		a.publishBestEffort(ctx, del)
		_ = msg.Ack()
		return
	}

	// Filters (DigiAnti's کلمات فیلتر): a matched blocked word/phrase
	// deletes the message — this used to publish an auto-reply instead
	// (Rose's own, different "filters" concept), corrected 2026-08-13 per
	// direct user feedback: "فیلتر یعنی وقتی اون کلمه توی متن بود حذف یا
	// کاری بکن نه این که بیا اون رو پاسخ بده." See matchFilter's own doc
	// comment for the full story.
	if _, found := matchFilter(settings, event.Text); found {
		del := models.ActionRequest{GroupID: event.ChatID, MessageID: event.MessageID, Action: models.ActionDelete, Reason: "blocked by filter"}
		if err := a.pub.Publish(ctx, del.ActionSubject(), del); err != nil {
			a.log.Warn("filter delete publish failed — retrying source event", logger.Error(err))
			_ = msg.Nak()
			return
		}
		_ = msg.Ack()
		return
	}

	a.emitBehaviorSignal(ctx, models.BehaviorSignalEvent{
		UserID: event.UserID, GroupID: event.ChatID, MessageID: event.MessageID,
		Timestamp: time.Unix(event.Date, 0), SignalType: models.SignalMessageSeen,
	})

	normalized := a.normalize(event.Text)
	// Dispatcher emits a metadata-only TextEvent for non-text forwarded
	// messages so ForwardedRule can enforce the same policy for photos,
	// videos, stickers, files, polls, etc. Do not feed an empty body into
	// hashing/flood/duplicate/cross-group tracking: every such message would
	// otherwise share SHA-256("") and create false spam correlations.
	if normalized == "" && !event.IsForwarded && !event.IsInlineBot {
		_ = msg.Ack()
		return
	}

	var hash, domainSig string
	if normalized != "" {
		// Digit-masking (prog.md §33) folds phone-number/amount-only variants
		// of the same spam campaign onto one fingerprint — applied on top of
		// normalize's existing Unicode/whitespace cleanup, right before hashing.
		masked := maskDigits(normalized)
		hash = fmt.Sprintf("%x", sha256.Sum256([]byte(masked)))
		domains := rules.ExtractDomains(normalized)
		domainSig = domainSignature(domains)

		// Remember what this message looked like, so that if an admin
		// later moderates this user by hand there is something to learn
		// the pattern FROM (prog.md §32.4). Derived features only, short
		// TTL — see recentfeatures.go.
		a.pushRecentFeatures(ctx, event, domains)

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

	// Tabchi (تبچی) detection — pure observation, never an action from
	// here. Runs before the action-building below on purpose: recording
	// evidence must not depend on whether this message also produced an
	// enforceable violation (CrossGroupRule, the strongest Tabchi signal,
	// deliberately produces none at all any more).
	a.recordTabchiEvidence(ctx, event, settings, violations)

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

	actions := models.BuildActionsFromViolations(locale.Lang(settings.Language), event, autoViolations, settings.Policies)

	// Profanity reveal button (see profanityreveal.go's own doc comment):
	// checked against every violation this message produced, not just
	// autoViolations/the strongest one — "what did they actually say" is a
	// question about the message, independent of which specific violation
	// drove the delete.
	if notice, ok := buildProfanityRevealNotice(locale.Lang(settings.Language), event, violations, actions, a.mongo != nil); ok {
		actions = append(actions, notice)
	}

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
			// Found 2026-08-18: a plain log line is the wrong record for a
			// real trial deployment to rely on — not queryable, doesn't
			// survive log rotation, can't be filtered/counted by group or
			// rule. Write the same durable, queryable record a real action
			// gets (audit_log, action-worker's own WriteAuditLog shape),
			// marked via TelegramAPIResult="dry_run" — no schema change,
			// that column is otherwise only ever "ok" or an error string.
			if a.pg != nil {
				if err := a.pg.WriteAuditLog(ctx, pgstore.AuditEntry{
					GroupID:           action.GroupID,
					TargetID:          action.UserID,
					Action:            string(action.Action),
					Reason:            action.Reason,
					RuleName:          action.RuleName,
					RuleVersion:       action.RuleVersion,
					Confidence:        action.Confidence,
					TelegramAPIResult: "dry_run",
					TraceID:           tracer.TraceIDFromContext(ctx),
					Metadata:          map[string]any{"message_id": action.MessageID},
				}); err != nil {
					a.log.Warn("dry run audit log write failed", logger.Error(err))
				}
			}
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
	return Normalize(text)
}

// Normalize is the legacy text-normalization pipeline (strip invisible
// characters, Unicode-normalize, lowercase, collapse whitespace) that
// builds every live message's PipelineContext.Normalized. Exported
// (2026-08-28, command-engine Phase 5) so the read-only replay package
// (msganalyzer/replay) can reproduce byte-for-byte the same text a live
// Rule would have evaluated when re-running a Rule's matcher offline
// against archived message text — a duplicated/divergent reimplementation
// here would silently drift from the live pipeline and make "what if this
// lock had been on" answers wrong in ways nobody would notice.
func Normalize(text string) string {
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
		Profanity:               a.profanityFor(settings.Language),
		DryRun:                  settings.DryRunEnabled,
		ShadowNormalizerVersion: normalizer.Version,
	}
	// Metadata-only events exist to run structural rules (forwarded/inline),
	// not text-frequency rules. Returning here prevents empty content from
	// incrementing flood counters or being recorded as one universal empty
	// duplicate/cross-group fingerprint.
	if normalized == "" {
		return pctx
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

// loadProfanity merges an operator-supplied supplementary word list into
// the embedded "en" set — see profanity.go's own doc comment for why the
// embedded lists are the primary source now, not this file path.
func (a *Analyzer) loadProfanity(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if a.profanityByLang == nil {
		a.profanityByLang = map[string]map[string]struct{}{}
	}
	if a.profanityByLang["en"] == nil {
		a.profanityByLang["en"] = map[string]struct{}{}
	}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		w := strings.TrimSpace(strings.ToLower(sc.Text()))
		if w != "" && !strings.HasPrefix(w, "#") {
			a.profanityByLang["en"][w] = struct{}{}
		}
	}
	return sc.Err()
}

// profanityFor returns the word set to check a message against: English
// (always active) unioned with lang's own list, if this project has one —
// built per direct user request ("سیستم برای کلمات رکیک... بستگی به اون
// زبان که انتخاب شد + انگلیسی عمل کنه", 2026-08-13). Computed once per
// distinct language actually seen and cached — a group's Settings.Language
// essentially never changes between messages, so rebuilding this union on
// every single message would be pure waste.
func (a *Analyzer) profanityFor(lang string) map[string]struct{} {
	if lang == "" {
		lang = "en"
	}
	a.profanityMu.Lock()
	defer a.profanityMu.Unlock()
	if a.profanityUnions == nil {
		a.profanityUnions = map[string]map[string]struct{}{}
	}
	if set, ok := a.profanityUnions[lang]; ok {
		return set
	}
	union := map[string]struct{}{}
	for w := range a.profanityByLang["en"] {
		union[w] = struct{}{}
	}
	if lang != "en" {
		for w := range a.profanityByLang[lang] {
			union[w] = struct{}{}
		}
	}
	a.profanityUnions[lang] = union
	return union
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
	// Exempt users (Rose's Approvals / DigiAnti's معاف — phase 3G) are
	// immune to every automated Rule Engine action, including a filter
	// match below; short-circuit before any rule runs, same shape as the
	// normalized=="" early return below. Checked before filters now, not
	// after (2026-08-13 fix, see handle()'s own matching comment).
	if isExempt(settings, event.UserID) || isVIP(settings, event.UserID) {
		return &AnalysisResult{}, nil
	}

	// Filters (DigiAnti's کلمات فیلتر) — a matched blocked word/phrase
	// deletes the message, corrected 2026-08-13 from the original
	// auto-reply design (see matchFilter's own doc comment).
	if _, found := matchFilter(settings, event.Text); found {
		del := models.ActionRequest{GroupID: event.ChatID, MessageID: event.MessageID, Action: models.ActionDelete, Reason: "blocked by filter"}
		return &AnalysisResult{Actions: []models.ActionRequest{del}}, nil
	}

	normalized := a.normalize(event.Text)
	if normalized == "" && !event.IsForwarded && !event.IsInlineBot {
		return &AnalysisResult{}, nil
	}

	var hash, domainSig string
	if normalized != "" {
		masked := maskDigits(normalized)
		h := sha256.Sum256([]byte(masked))
		hash = fmt.Sprintf("%x", h)
		domainSig = domainSignature(rules.ExtractDomains(normalized))
	}

	pctx := a.buildPipelineContext(ctx, event, normalized, hash, domainSig, settings)
	res := a.registry.Run(ctx, pctx)

	result := &AnalysisResult{Hash: hash, Violations: res.Violations, DryRun: pctx.DryRun}
	result.Actions = models.BuildActionsFromViolations(locale.Lang(settings.Language), event, result.Violations, settings.Policies)
	return result, nil
}

// NewWithStore creates an Analyzer with a custom store — used by unit tests.
func NewWithStore(store storeIface) *Analyzer {
	const longTextThreshold = 4000
	return &Analyzer{
		store:                     store,
		registry:                  newRegistry(longTextThreshold),
		profanityByLang:           profanity.Load(),
		profanityUnions:           map[string]map[string]struct{}{},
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
		profanityByLang:           profanity.Load(),
		profanityUnions:           map[string]map[string]struct{}{},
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
