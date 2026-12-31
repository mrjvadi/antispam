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
	"sync/atomic"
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
		rules.ShortTextRule{},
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
	js    jetstream.JetStream
	pub   *publisher.Publisher
	store storeIface
	mongo *mongostore.Store
	pg    *pgstore.Store
	// settings is groupsettings.SettingsGetter rather than the concrete
	// *Store — every caller today (services/message-analyzer/cmd/main.go,
	// work.go) hands this the real *groupsettings.Store; the interface
	// exists so a test can inject a fake with no real Mongo/Redis behind
	// it. (Plan 091 phase 3 item 2 briefly wrapped this in an in-process
	// *groupsettings.LocalCache decorator; removed 2026-09-07 as redundant
	// with the Redis cache-aside already inside Store.Get itself — see
	// SettingsGetter's own doc comment in shared/groupsettings/store.go.)
	settings groupsettings.SettingsGetter
	// settingsRequired distinguishes the live constructors (New/
	// NewWithConfig: a missing or failing settings read is the unknown
	// immunity state and must fail closed) from NewWithStore's explicit
	// test harness (no settings store by design; defaults apply).
	settingsRequired bool
	registry         *rules.Registry
	cfg              sharedcfg.NATSConfig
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
	// userbotIDs caches every services/userbot-pool account's Telegram user
	// id (pgstore.ListUserbotAccountIDs, bots rows with mode='userbot') —
	// this project's own MTProto infrastructure, never a real spammer, so
	// it must be immune to every automated Rule Engine action fleet-wide
	// (2026-08-31, "نه بن بشن نه چیزی"). Refreshed periodically by
	// refreshUserbotAccounts (started from Start()) rather than queried per
	// message: this runs on every single text/media event the whole fleet
	// processes, so a Postgres round trip here is not acceptable. An
	// atomic.Pointer (not a mutex, unlike profanityMu above) since this is
	// a pure read-mostly swap — one background writer, many concurrent
	// readers on the hot per-message path — with no lazy per-key
	// compute-on-miss step the way profanityUnions has.
	//
	// isUserbotAccount itself (the hot-path reader below) stays a pure
	// local read with zero Redis calls — deliberately, see
	// refreshUserbotAccounts' own doc comment for why this is a soft
	// cross-instance-state case (every replica already converges to an
	// identical set from the same Postgres source of truth) handled by
	// syncing the periodic *refresh*, not the per-message *read*.
	userbotIDs atomic.Pointer[map[int64]struct{}]
	// redisCache is the same *redisstore.Store handed to New() as `store`
	// (storeIface only exposes a handful of dedup/flood/cross-group
	// methods; this concrete field exists so refreshUserbotAccounts can
	// reach the userbot-accounts cache-aside helpers — see
	// shared/redisstore/userbotaccountscache.go — without widening
	// storeIface or its test doubles). Nil is a safe, handled fallback
	// (NewWithStore/NewWithConfig's test paths, or a caller built without
	// Redis): refreshUserbotAccounts just queries Postgres directly, same
	// as before this cache existed.
	redisCache *redisstore.Store
	// violationEvidenceBatch* are the batch consumer's
	// (violationevidencebatch.go) thresholds/knobs — same shape and same
	// reasoning as dispatcher's groupMemberBatch* fields (see
	// services/dispatcher/dispatcher/dispatcher.go's own doc comments),
	// just for violation-evidence Mongo writes instead of group-member
	// Postgres writes. Defaults are deliberately smaller/slower than the
	// group-member consumer's 200/300ms: a violation only exists for
	// messages the Rule Engine actually flagged, a small minority of all
	// traffic, so a much smaller batch size (50) comfortably drains under
	// normal load, and a longer max-wait (2s) is fine because nothing reads
	// violation_evidence live (see archiveViolations' own doc comment) — a
	// couple of extra seconds of staleness for a write-only audit trail
	// costs nothing.
	violationEvidenceBatchSize          int
	violationEvidenceBatchMaxWait       time.Duration
	violationEvidenceBatchAckWait       time.Duration
	violationEvidenceBatchMaxAckPending int
}

// isUserbotAccount reports whether userID is one of this fleet's own
// services/userbot-pool accounts (see userbotIDs' own doc comment) — the
// same Rule-Engine immunity tier as isExempt/isVIP/isGroupAdmin, checked
// alongside them at every call site. A nil cache (never refreshed yet —
// e.g. NewWithStore's test-only construction, which has no pg store at
// all) safely reports false rather than panicking.
func (a *Analyzer) isUserbotAccount(userID int64) bool {
	m := a.userbotIDs.Load()
	if m == nil {
		return false
	}
	_, ok := (*m)[userID]
	return ok
}

// refreshUserbotAccounts reloads userbotIDs and swaps it in atomically.
// Best-effort throughout: any failure logs (where a.log is available) and
// leaves the previous cache in place rather than clearing it — losing the
// immunity list on a transient hiccup would be far worse than serving one
// slightly-stale copy.
//
// Prefers the shared Redis cache (shared/redisstore/userbotaccountscache.go)
// over a direct Postgres query — NOT for the per-message hot path (see
// userbotIDs' own doc comment: isUserbotAccount never touches Redis), but
// so that across this fleet's replicas, only the one whose local refresh
// happens to land on an expired/missing Redis key actually queries
// Postgres; every other replica's own independent-schedule tick then
// adopts that same published snapshot via a cheap Redis read instead of
// running its own separate Postgres query. This converges every replica
// on one identical snapshot per cache window instead of N
// independently-timed (if usually similar) ones, and cuts Postgres load
// roughly by a factor of the fleet size in the process.
func (a *Analyzer) refreshUserbotAccounts(ctx context.Context) {
	if a.redisCache != nil {
		if ids, found, err := a.redisCache.GetUserbotAccountsCache(ctx); err == nil && found {
			a.storeUserbotIDs(ids)
			return
		}
	}
	if a.pg == nil {
		return
	}
	ids, err := a.pg.ListUserbotAccountIDs(ctx)
	if err != nil {
		if a.log != nil {
			a.log.Warn("userbot account refresh failed — keeping previous cache", logger.Error(err))
		}
		return
	}
	a.storeUserbotIDs(ids)
	if a.redisCache != nil {
		if err := a.redisCache.SetUserbotAccountsCache(ctx, ids, userbotAccountsCacheTTL); err != nil && a.log != nil {
			a.log.Debug("userbot accounts cache: write-through failed", logger.Error(err))
		}
	}
}

// storeUserbotIDs builds the lookup set and swaps it into userbotIDs —
// shared by both of refreshUserbotAccounts' sources (a Redis hit, or a
// fresh Postgres fetch).
func (a *Analyzer) storeUserbotIDs(ids []int64) {
	set := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		set[id] = struct{}{}
	}
	a.userbotIDs.Store(&set)
}

// userbotRefreshInterval is how often refreshUserbotAccounts re-polls
// (Redis first, Postgres on a miss) from Start()'s background loop —
// frequent enough that a newly provisioned userbot account
// (services/userbot-pool/userbotpool/service.go's own UpsertBotRegistry
// call) gains immunity within a minute of registering, without adding a
// per-message database round trip.
const userbotRefreshInterval = 60 * time.Second

// userbotAccountsCacheTTL is deliberately longer than userbotRefreshInterval
// itself: replicas' own refresh tickers are not synchronized with each
// other, so a value written by whichever replica's tick happened to miss
// the cache must still be there when every other replica's own,
// differently-offset tick comes around up to one full
// userbotRefreshInterval later. Doubling the interval comfortably covers
// that worst-case offset without the cache going stale enough to matter —
// this is a read-mostly reflection of Postgres that changes on the order
// of weeks/months (an operator provisioning or retiring a userbot
// account), not something that needs sub-minute precision.
const userbotAccountsCacheTTL = 2 * userbotRefreshInterval

func New(js jetstream.JetStream, pub *publisher.Publisher, store *redisstore.Store, mongo *mongostore.Store, pg *pgstore.Store, settings groupsettings.SettingsGetter, cfg sharedcfg.NATSConfig, log *logger.Logger) *Analyzer {
	longTextThreshold := sharedcfg.Int("LONG_TEXT_THRESHOLD", 4000)

	// violationEvidenceBatchMaxAckPending is clamped to at least
	// violationEvidenceBatchSize — same JetStream constraint dispatcher's
	// groupMemberBatchMaxAckPending guards against (see its own doc
	// comment): a value smaller than the batch size would silently shrink
	// every Fetch below what violationEvidenceBatchSize asks for.
	violationEvidenceBatchSize := sharedcfg.Int("VIOLATION_EVIDENCE_BATCH_SIZE", 50)
	if violationEvidenceBatchSize < 1 {
		violationEvidenceBatchSize = 1
	}
	violationEvidenceBatchMaxAckPending := sharedcfg.Int("VIOLATION_EVIDENCE_BATCH_MAX_ACK_PENDING", 500)
	if violationEvidenceBatchMaxAckPending < violationEvidenceBatchSize {
		violationEvidenceBatchMaxAckPending = violationEvidenceBatchSize
	}

	a := &Analyzer{
		js:                                  js,
		pub:                                 pub,
		store:                               store,
		redisCache:                          store,
		mongo:                               mongo,
		pg:                                  pg,
		settings:                            settings,
		settingsRequired:                    true,
		registry:                            newRegistry(longTextThreshold),
		cfg:                                 cfg,
		profanityByLang:                     profanity.Load(),
		profanityUnions:                     map[string]map[string]struct{}{},
		crossGroupThreshold:                 sharedcfg.Int("CROSS_GROUP_THRESHOLD", 3),
		crossGroupTTL:                       sharedcfg.Duration("CROSS_GROUP_TTL", 120*time.Second),
		longTextThreshold:                   longTextThreshold,
		maxLinks:                            sharedcfg.Int("MAX_LINKS_ALLOWED", 3),
		maxHashtagsAllowed:                  sharedcfg.Int("MAX_HASHTAGS_ALLOWED", 5),
		floodMax:                            sharedcfg.Int("FLOOD_MAX_MSGS", 10),
		floodWindow:                         sharedcfg.Duration("FLOOD_WINDOW", 10*time.Second),
		dedupTTL:                            sharedcfg.Duration("REDIS_DEDUP_TTL", 120*time.Second),
		duplicateTTL:                        sharedcfg.Duration("DUPLICATE_MSG_TTL", 10*time.Minute),
		reviewConfidenceThreshold:           sharedcfg.Float("REVIEW_CONFIDENCE_THRESHOLD", 0.7),
		violationEvidenceBatchSize:          violationEvidenceBatchSize,
		violationEvidenceBatchMaxWait:       sharedcfg.Duration("VIOLATION_EVIDENCE_BATCH_MAX_WAIT", 2*time.Second),
		violationEvidenceBatchAckWait:       sharedcfg.Duration("VIOLATION_EVIDENCE_BATCH_ACK_WAIT", 60*time.Second),
		violationEvidenceBatchMaxAckPending: violationEvidenceBatchMaxAckPending,
		log:                                 log,
	}
	// Optional supplement on top of the embedded "en" list — see
	// profanity.go's own doc comment on why an external file is no longer
	// the only source.
	if path := sharedcfg.Env("PROFANITY_LIST_PATH", ""); path != "" {
		_ = a.loadProfanity(path)
	}
	// Seed userbotIDs synchronously so the very first messages handled
	// after startup already have the immunity list, rather than waiting up
	// to userbotRefreshInterval for Start()'s background loop to populate
	// it. Best-effort like every other refresh — see the function's own
	// doc comment.
	a.refreshUserbotAccounts(context.Background())
	return a
}

// resolveSettings fetches the group's live settings. On an unknown read
// (see resolveSnapshot) AntiSpamEnabled is false: a default snapshot
// without the immunity lists must never drive a punitive action
// (fix-court categories 1+6).
func (a *Analyzer) resolveSettings(ctx context.Context, groupID int64) groupsettings.Settings {
	snap, known := a.resolveSnapshot(ctx, groupID)
	if !known {
		// Unknown read (incl. degraded): AntiSpamEnabled stays false so
		// a default snapshot never drives a punitive action.
		return groupsettings.Settings{}
	}
	return snap.Settings
}

// resolveSnapshot returns the group's snapshot and whether the immunity
// read is known. Unknown (known == false) means the settings store is
// unwired in a live constructor, the lookup failed, or the snapshot is
// degraded / stamped for another group — the same unknown state the
// shared three-state gate (ProducerImmunityInSnapshot) reports, so the
// flag and the gate cannot disagree (round-2 fix: a degraded snapshot
// previously returned known == true). Callers must not build any
// punitive action on an unknown read. Only NewWithStore's test harness
// (settings nil, settingsRequired false) gets known defaults.
func (a *Analyzer) resolveSnapshot(ctx context.Context, groupID int64) (*groupsettings.Snapshot, bool) {
	if a.settings == nil {
		if a.settingsRequired {
			return &groupsettings.Snapshot{}, false
		}
		return &groupsettings.Snapshot{Settings: groupsettings.Settings{AntiSpamEnabled: true, CrossGroupEnabled: true}}, true
	}
	snap, err := a.settings.Get(ctx, groupID)
	if err != nil || snap == nil {
		a.log.Warn("groupsettings: get failed — immunity unknown, failing closed", logger.Int64("group_id", groupID), logger.Error(err))
		return &groupsettings.Snapshot{}, false
	}
	if snap.Degraded || (snap.GroupID != 0 && snap.GroupID != groupID) {
		a.log.Warn("groupsettings: degraded/mismatched snapshot — immunity unknown, failing closed",
			logger.Int64("group_id", groupID), logger.Int64("snapshot_group_id", snap.GroupID),
			logger.Bool("degraded", snap.Degraded))
		return snap, false
	}
	return snap, true
}

// suppressDryRun audit-records one would-be punitive action in a dry-run
// group instead of publishing it — same audit shape as the Rule Engine
// dry-run branch in handle().
func (a *Analyzer) suppressDryRun(ctx context.Context, action models.ActionRequest) {
	a.log.Info("dry run — action suppressed",
		logger.Int64("group_id", action.GroupID),
		logger.Int64("user_id", action.UserID),
		logger.Int64("message_id", action.MessageID),
		logger.String("action", string(action.Action)),
	)
	if a.pg != nil {
		if err := a.pg.WriteAuditLog(ctx, pgstore.AuditEntry{
			GroupID:           action.GroupID,
			TargetID:          action.UserID,
			Action:            string(action.Action),
			Reason:            action.Reason,
			RuleName:          action.RuleName,
			TelegramAPIResult: "dry_run",
			TraceID:           tracer.TraceIDFromContext(ctx),
			Metadata:          map[string]any{"message_id": action.MessageID, "producer": "message-analyzer"},
		}); err != nil {
			a.log.Warn("dry run audit log write failed", logger.Error(err))
		}
	}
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

	// Bounded worker pools per Consume() callback (plan 091, Phase 2): each
	// pool's N goroutines run the exact existing a.handle/a.handleMedia body
	// off a small buffered channel instead of the Consume callback running
	// it inline. Both default to 1, which is behaviorally identical to the
	// pre-pool code (one goroutine, one message at a time) — see
	// msgWorkerPool's own doc comment and plan 091's Migration Plan for why
	// this ships as a no-op until an operator deliberately raises either.
	textWorkerCount := sharedcfg.Int("MSGANALYZER_TEXT_WORKER_COUNT", 1)
	textPool := newMsgWorkerPool("text", textWorkerCount, func(msg jetstream.Msg) { a.handle(ctx, msg) }, a.log)
	defer textPool.close()

	textCC, err := textConsumer.Consume(func(msg jetstream.Msg) { textPool.submit(msg) })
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

	mediaWorkerCount := sharedcfg.Int("MSGANALYZER_MEDIA_WORKER_COUNT", 1)
	mediaPool := newMsgWorkerPool("media", mediaWorkerCount, func(msg jetstream.Msg) { a.handleMedia(ctx, msg) }, a.log)
	defer mediaPool.close()

	mediaCC, err := mediaConsumer.Consume(func(msg jetstream.Msg) { mediaPool.submit(msg) })
	if err != nil {
		return fmt.Errorf("consume media: %w", err)
	}
	defer mediaCC.Stop()

	// Third, independent JetStream consumer (Lever 2 batching, Bucket C
	// item 1) — same "one Consume/Fetch loop per data path" shape as the
	// text/media pair above and as dispatcher's own raw-update/
	// group-member-batch pair. Runs in its own goroutine so a slow or
	// stalled Mongo batch write never blocks text/media analysis, and vice
	// versa.
	violationEvidenceBatchDone := make(chan struct{})
	go func() {
		defer close(violationEvidenceBatchDone)
		a.runViolationEvidenceBatchConsumer(ctx)
	}()

	// Periodic userbot-account refresh (see userbotIDs' own doc comment) —
	// keeps the fleet-wide userbot immunity list current (new accounts
	// registering, retired ones removed) without a per-message Postgres
	// round trip. New() already seeded it once synchronously at startup;
	// this loop is what keeps it from ever going stale for a long-running
	// process.
	go func() {
		ticker := time.NewTicker(userbotRefreshInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				a.refreshUserbotAccounts(ctx)
			}
		}
	}()

	<-ctx.Done()
	// Wait for the batch consumer's own loop to notice ctx.Done() (bounded
	// by violationEvidenceBatchMaxWait between checks) and finish any
	// in-flight Ack/Nak calls before returning — same reasoning as
	// dispatcher's own <-groupMemberBatchDone wait.
	<-violationEvidenceBatchDone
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
	snap, known := a.resolveSnapshot(ctx, event.ChatID)
	settings := snap.Settings
	if !known || !settings.AntiSpamEnabled || snapshotImmune(snap, event.UserID) || a.isUserbotAccount(event.UserID) || event.FileUniqueID == "" {
		_ = msg.Ack()
		return
	}
	if _, blocked := matchMediaFilter(settings, event.FileUniqueID); !blocked {
		_ = msg.Ack()
		return
	}
	del := models.ActionRequest{GroupID: event.ChatID, UserID: event.UserID, MessageID: event.MessageID, Action: models.ActionDelete, Reason: "blocked by media filter", RuleName: "media_filter", Producer: "message-analyzer/media-filter", AuthorID: event.UserID}
	if settings.DryRunEnabled {
		a.suppressDryRun(ctx, del)
		_ = msg.Ack()
		return
	}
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

	snap, known := a.resolveSnapshot(ctx, event.ChatID)
	settings := snap.Settings
	if !known || !settings.AntiSpamEnabled {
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
	if snapshotImmune(snap, event.UserID) || a.isUserbotAccount(event.UserID) {
		_ = msg.Ack()
		return
	}

	// قفل تبچی — the second enforcement point (events-manager's handleJoin
	// is the other): a confirmed Tabchi speaking in a group that opted in
	// is banned on the spot. Placed after the exempt/VIP gate on purpose —
	// an explicitly trusted user outranks a shared detection verdict — and
	// before any rule evaluation, since nothing about this message's
	// content changes the outcome.
	tabchiCache, _ := a.store.(tabchiStatusCache)
	if TabchiShouldBan(ctx, a.pg, tabchiCache, settings, event.UserID) {
		ban := models.ActionRequest{
			GroupID: event.ChatID, UserID: event.UserID, MessageID: event.MessageID, Action: models.ActionBan,
			Reason: "tabchi: confirmed advertising account", RuleName: "tabchi", Producer: "message-analyzer/tabchi",
		}
		del := models.ActionRequest{GroupID: event.ChatID, UserID: event.UserID, MessageID: event.MessageID, Action: models.ActionDelete, Reason: "tabchi", RuleName: "tabchi", Producer: "message-analyzer/tabchi", AuthorID: event.UserID}
		if settings.DryRunEnabled {
			a.suppressDryRun(ctx, ban)
			a.suppressDryRun(ctx, del)
		} else {
			a.publishBestEffort(ctx, ban)
			a.publishBestEffort(ctx, del)
		}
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
		del := models.ActionRequest{GroupID: event.ChatID, UserID: event.UserID, MessageID: event.MessageID, Action: models.ActionDelete, Reason: "blocked by filter", RuleName: "filter", Producer: "message-analyzer/filter", AuthorID: event.UserID}
		if settings.DryRunEnabled {
			a.suppressDryRun(ctx, del)
			_ = msg.Ack()
			return
		}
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

	// Dry-run side effects (court category 6): archive, behavior signals,
	// tabchi evidence and the review queue are suppressed in a dry-run
	// group so a trial record can never become the basis of a later real
	// action. Rule evaluation and the dry-run audit below still run.
	if !settings.DryRunEnabled {
		a.archiveViolations(ctx, event, hash, violations, pctx.ShadowNormalizerVersion)
	}

	for _, v := range violations {
		if settings.DryRunEnabled {
			break
		}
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
	if !settings.DryRunEnabled {
		a.recordTabchiEvidence(ctx, event, settings, violations)
	}

	// Quarantine / Review Queue (phase 3K, prog.md §45): a violation whose
	// rule scored it below reviewConfidenceThreshold is held for admin
	// approval instead of driving an automatic action. Unscored violations
	// (Confidence == nil, i.e. every rule that predates this field) are
	// unaffected — this only changes behavior for the specific rules that
	// opted into scoring themselves.
	autoViolations, reviewViolations := PartitionByConfidence(violations, a.reviewConfidenceThreshold)
	if len(reviewViolations) > 0 && !settings.DryRunEnabled {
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

	for i := range actions {
		if actions[i].Producer == "" {
			actions[i].Producer = "message-analyzer/rule"
		}
		if actions[i].Action == models.ActionDelete && actions[i].AuthorID == 0 {
			actions[i].AuthorID = event.UserID
		}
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

// archiveViolations writes the flagged message to Mongo and publishes its
// evidence for the batch consumer to persist. Clean messages (no
// violations) are never archived.
//
// Lever 2 batching (Bucket C, this task): ArchiveMessage below is
// deliberately UNCHANGED — still a synchronous, inline a.mongo call, still
// best-effort (a write failure here must never block the moderation
// pipeline) — because it has a real read path (GetArchivedMessageText,
// behind command-handler's profanity-reveal button) that needs
// near-immediate durability. Only the SaveViolationEvidence half below was
// decoupled: a repo-wide audit confirmed violation_evidence has no read
// path anywhere (Review Queue reads Postgres, not Mongo), so it is
// genuinely write-only telemetry, safe to batch. See
// models.ViolationEvidenceRecordedEvent's own doc comment and this
// package's violationevidencebatch.go consumer for the full mechanism.
func (a *Analyzer) archiveViolations(ctx context.Context, event models.TextEvent, hash string, violations []models.Violation, normalizerVersion string) {
	if len(violations) == 0 {
		return
	}

	if a.mongo != nil {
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
	}

	for _, v := range violations {
		a.publishViolationEvidence(ctx, models.ViolationEvidenceRecordedEvent{
			Envelope:          models.NewEventEnvelope("message-analyzer", event.UpdateID, 0),
			GroupID:           event.ChatID,
			UserID:            event.UserID,
			ViolationType:     string(v.Type),
			Severity:          v.Severity,
			Detail:            v.Detail,
			Confidence:        v.Confidence,
			SourceService:     "message-analyzer",
			RefMessageID:      event.MessageID,
			NormalizerVersion: normalizerVersion,
		})
	}
}

// publishViolationEvidence replaces the old synchronous
// a.mongo.SaveViolationEvidence call archiveViolations used to make inline
// — see that function's own doc comment. Best-effort and non-blocking,
// matching this whole pipeline's pre-existing "Mongo is best-effort"
// contract exactly: a publish failure here must never block moderation.
// Guarded on a.pub, not a.mongo — publishing does not itself need Mongo to
// be configured on THIS process; the batch consumer that eventually writes
// the event is what needs Mongo, and that is its own, independent concern
// (see violationevidencebatch.go).
func (a *Analyzer) publishViolationEvidence(ctx context.Context, evt models.ViolationEvidenceRecordedEvent) {
	if a.pub == nil {
		return
	}
	if err := a.pub.Publish(ctx, models.SubjectViolationEvidenceRecorded, evt); err != nil {
		a.log.Warn("violation evidence publish failed", logger.Error(err))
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
		MinTextLength:           resolveIntPtr(settings.MinTextLength, 0),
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

// Analyze runs the Rule Engine on a TextEvent through the same gates as
// the live handle() path: unknown settings read, anti-spam off, and
// VIP/exempt/admin immunity all produce no violations and no actions.
// It never publishes; DryRun only reports the flag (the live path is
// what suppresses the publish).
func (a *Analyzer) Analyze(ctx context.Context, event models.TextEvent) (*AnalysisResult, error) {
	snap, known := a.resolveSnapshot(ctx, event.ChatID)
	if !known {
		return &AnalysisResult{}, nil
	}
	return a.AnalyzeWithSnapshot(ctx, event, snap)
}

// AnalyzeWithSettings is Analyze with an explicit Settings value.
// LIMITATION, explicit: Settings alone carries no admin roster, so this
// entry point cannot apply admin/creator immunity — it applies
// VIP/exempt, anti-spam-off and the filter exactly like the live path.
// Anything that needs the full gate must use Analyze/AnalyzeWithSnapshot.
func (a *Analyzer) AnalyzeWithSettings(ctx context.Context, event models.TextEvent, settings groupsettings.Settings) (*AnalysisResult, error) {
	return a.AnalyzeWithSnapshot(ctx, event, &groupsettings.Snapshot{Settings: settings})
}

// AnalyzeWithSnapshot is the shared analysis core behind Analyze and
// AnalyzeWithSettings, gated identically to handle().
func (a *Analyzer) AnalyzeWithSnapshot(ctx context.Context, event models.TextEvent, snap *groupsettings.Snapshot) (*AnalysisResult, error) {
	if snap == nil {
		return &AnalysisResult{}, nil
	}
	settings := snap.Settings
	if !settings.AntiSpamEnabled {
		return &AnalysisResult{DryRun: settings.DryRunEnabled}, nil
	}
	if snapshotImmune(snap, event.UserID) || a.isUserbotAccount(event.UserID) {
		return &AnalysisResult{DryRun: settings.DryRunEnabled}, nil
	}

	// Filters (DigiAnti's کلمات فیلتر) — a matched blocked word/phrase
	// deletes the message, corrected 2026-08-13 from the original
	// auto-reply design (see matchFilter's own doc comment).
	if _, found := matchFilter(settings, event.Text); found {
		del := models.ActionRequest{GroupID: event.ChatID, UserID: event.UserID, MessageID: event.MessageID, Action: models.ActionDelete, Reason: "blocked by filter", RuleName: "filter", Producer: "message-analyzer/filter", AuthorID: event.UserID}
		return &AnalysisResult{Actions: []models.ActionRequest{del}, DryRun: settings.DryRunEnabled}, nil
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
	settings groupsettings.SettingsGetter,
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
		settingsRequired:          true,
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
