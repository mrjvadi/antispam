package actionworker

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/mrjvadi/antispamV2/shared/botregistry"
	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/deadletter"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/publisher"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
	"github.com/mrjvadi/antispamV2/shared/scheduler"
	"github.com/mrjvadi/antispamV2/shared/tracer"
	"github.com/mrjvadi/antispamV2/shared/userbotagent"
)

// Durable scheduled task types (prog.md §22) this worker knows how to run.
const (
	taskTypeDeleteMessage = "delete_message"
	taskTypeReopenGroup   = "reopen_group"
	// taskTypeRevertSetting backs prog.md §47's Temporary Rules/Permissions
	// (e.g. "lock links for 30 minutes"): a caller schedules a revert to
	// the group's settings as they were before a temporary change,
	// instead of applying that change permanently. Registered here (not a
	// new mechanism — this worker already owns the durable scheduler and
	// already holds a groupsettings.Store reference for auto-delete
	// resolution) even though, unlike this worker's other task types, it
	// needs no Telegram client at all.
	taskTypeRevertSetting = "revert_setting"
)

type deleteMessageTask struct {
	BotID     int64 `json:"bot_id"`
	ChatID    int64 `json:"chat_id"`
	MessageID int64 `json:"message_id"`
}

type reopenGroupTask struct {
	ChatID int64  `json:"chat_id"`
	Reason string `json:"reason"`
}

// revertSettingTask carries a full previous Settings snapshot rather than
// one field's old value — simpler than per-field reflection, at the cost
// that any other settings change made between scheduling and firing gets
// overwritten too. Acceptable for a first cut of temporary rules; a
// narrower per-field revert can replace this if that trade-off proves
// wrong in practice.
type revertSettingTask struct {
	GroupID  int64                  `json:"group_id"`
	Previous groupsettings.Settings `json:"previous"`
}

type Worker struct {
	js jetstream.JetStream
	// pub is used only for behavior-signal emission (plan 008 §7.3) — this
	// worker's own Telegram execution never goes through NATS. nil-safe
	// (emitBehaviorSignal no-ops) so tests constructing a bare Worker{}
	// don't need updating.
	pub       *publisher.Publisher
	store     *redisstore.Store
	pg        *pgstore.Store
	settings  *groupsettings.Store
	registry  *botregistry.Store
	dl        *deadletter.Store
	scheduler *scheduler.Store
	cfg       sharedcfg.NATSConfig
	// bots maps bot_id → telegram client
	bots   map[int64]*telegramClient
	botsMu sync.RWMutex
	// pending tracks in-flight count per bot — reported to the Bot Registry
	// as one of the Health Score factors (prog.md §8). This is only ever
	// THIS instance's own share of a bot's in-flight actions: under
	// horizontal scaling several action-worker instances can hold the same
	// bot's token at once, each with its own pending map, so the true
	// fleet-wide count is the sum across instances — see reportHealth's own
	// doc comment and instanceID below for how that sum is now kept
	// correct instead of one instance's report clobbering another's.
	pending map[int64]*atomic.Int64
	// instanceID identifies this specific process to the Bot Registry
	// (shared/redisstore keys each instance's health contribution by
	// (botID, instanceID), see reportBotHealthScript's doc comment for the
	// bug this fixes) — generated once per process start, never persisted,
	// never expected to be stable across a restart: every Redis record
	// keyed by it carries its own short TTL and ages out on its own.
	instanceID     string
	idempotencyTTL time.Duration
	// aggregationWindow is how long the Action Aggregator (prog.md §18)
	// buffers requests for the same decision before coalescing and
	// executing once. 0 disables aggregation (each request executes
	// immediately, as before).
	aggregationWindow time.Duration
	// adminReconcileEnabled/adminReconcileInterval back plan 037's admin
	// reconciliation sweep — disabled by default, see New().
	adminReconcileEnabled  bool
	adminReconcileInterval time.Duration
	// chatStatusSweepEnabled/chatStatusSweepInterval back plan 050's
	// ChatFullInfo group-status sweep (Plan 017 Phase B, sub-step 2) —
	// disabled by default, same reasoning and same shape as
	// adminReconcileEnabled/adminReconcileInterval above.
	chatStatusSweepEnabled  bool
	chatStatusSweepInterval time.Duration
	// Each sweep's round-robin position into pg.GetAllGroupIDs used to live
	// here as in-process int fields (reconcileCursor/chatStatusCursor). That
	// was a real bug under horizontal scaling (found 2026-09-07): the
	// per-task dedup key (adminReconcileDedupKey/chatStatusSweepDedupKey)
	// already guarantees at most one instance's tick executes a given run,
	// but WHICH instance wins a given tick isn't fixed, and each instance
	// had its own, independently-progressing counter — an instance that
	// rarely won ticks sat stuck near cursor 0 forever while another raced
	// ahead, so fleet-wide sweep coverage was uneven instead of a clean
	// rotation. The position itself now lives in Redis
	// (redisstore.Store.GetAndAdvanceCursor, see adminreconcile.go/
	// chatstatussweep.go's own call sites) so every tick advances the one
	// shared position regardless of which instance wins it.
	// messageLifecycleReceiptsEnabled backs plan 015 Phase D items 4-5's
	// first live-wiring step (plans 057-063 built the pure policy/storage
	// layer with zero call sites; this is the first real one) — disabled
	// by default, same reasoning and same shape as adminReconcileEnabled/
	// chatStatusSweepEnabled above. messageCleanupDeadlineAfter bounds how
	// long past a message's own DeleteAfterSeconds a future cleanup-job
	// consumer (not built yet — see recordMessageReceipt's own doc
	// comment) is allowed to keep retrying before the job expires.
	messageLifecycleReceiptsEnabled bool
	messageCleanupDeadlineAfter     time.Duration
	// messageCleanupMetricsSweepEnabled/Interval back plan 015 Phase E's
	// shadow cleanup planner (child plan 070) — disabled by default, same
	// reasoning and same shape as chatStatusSweepEnabled/Interval above.
	// Purely a read (see messagecleanupmetrics.go), but still a new
	// periodic Postgres query across every group's jobs, so it gets the
	// same explicit-opt-in treatment as every other autonomous sweep.
	messageCleanupMetricsSweepEnabled  bool
	messageCleanupMetricsSweepInterval time.Duration
	// messageReceiptBatch* are the batch consumer's
	// (messagereceiptbatch.go) thresholds/knobs — same shape and same
	// reasoning as dispatcher's groupMemberBatch* fields (see
	// services/dispatcher/dispatcher/dispatcher.go's own doc comments),
	// just for message-receipt Postgres writes instead of group-member
	// ones. Defaults are deliberately smaller/slower than the group-member
	// consumer's 200/300ms: a receipt only exists for a bot-authored send
	// carrying an auto-delete lifetime (warn/welcome messages etc.), a
	// smaller slice of traffic than every raw update, so a smaller batch
	// size (50) drains comfortably, and a longer max-wait (2s) is
	// acceptable given message_cleanup_jobs has no live consumer today
	// (see recordMessageReceipt's own doc comment for the full
	// staleness/gap analysis).
	messageReceiptBatchSize          int
	messageReceiptBatchMaxWait       time.Duration
	messageReceiptBatchAckWait       time.Duration
	messageReceiptBatchMaxAckPending int
	log                              *logger.Logger
	// Test hooks for the final gate / terminal recorder (gate.go). Nil in
	// production: immunity reads groupsettings, audit writes Postgres,
	// pause checks read Redis/Postgres, warn counting writes Postgres.
	immunityCheck     func(ctx context.Context, groupID, userID int64) (groupsettings.ImmunityResult, error)
	dryRunCheck       func(ctx context.Context, groupID int64) (bool, error)
	auditWrite        func(ctx context.Context, e pgstore.AuditEntry) error
	groupPausedCheck  func(ctx context.Context, groupID int64) (bool, error)
	globalPausedCheck func(ctx context.Context) bool
	addWarnHook       func(ctx context.Context, groupID, userID int64, reason string) (int64, error)
	globalGroupIDs    func(ctx context.Context) ([]int64, error)
	blacklistAdd      func(ctx context.Context, userID int64, reason string) error
	publishAction     func(ctx context.Context, req models.ActionRequest) error
	captchaPending    func(ctx context.Context, groupID, userID int64) (bool, error)
	joinPending       func(ctx context.Context, groupID, userID int64) (bool, error)
}

func New(
	js jetstream.JetStream,
	pub *publisher.Publisher,
	store *redisstore.Store,
	pg *pgstore.Store,
	settings *groupsettings.Store,
	registry *botregistry.Store,
	dl *deadletter.Store,
	sched *scheduler.Store,
	cfg sharedcfg.NATSConfig,
	log *logger.Logger,
) *Worker {
	// Parse bot tokens from env: BOT_TOKENS=token1,token2,...
	rawTokens := sharedcfg.Env("BOT_TOKENS", sharedcfg.Env("BOT_TOKEN", ""))
	tokens := splitCSV(rawTokens)

	bots := make(map[int64]*telegramClient, len(tokens))
	pending := make(map[int64]*atomic.Int64, len(tokens))

	for _, tok := range tokens {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			continue
		}
		client := newTelegramClient(tok, log)
		id := client.botID()
		if id == 0 {
			log.Warn("could not resolve bot ID for token — skipping", logger.String("token_prefix", tok[:min(8, len(tok))]+"..."))
			continue
		}
		bots[id] = client
		pending[id] = &atomic.Int64{}
		log.Info("bot registered", logger.Int64("bot_id", id))
	}

	if len(bots) == 0 {
		log.Fatal("no valid BOT_TOKENS configured")
	}

	// messageReceiptBatchMaxAckPending is clamped to at least
	// messageReceiptBatchSize — same JetStream constraint dispatcher's
	// groupMemberBatchMaxAckPending guards against (see its own doc
	// comment).
	messageReceiptBatchSize := sharedcfg.Int("MESSAGE_RECEIPT_BATCH_SIZE", 50)
	if messageReceiptBatchSize < 1 {
		messageReceiptBatchSize = 1
	}
	messageReceiptBatchMaxAckPending := sharedcfg.Int("MESSAGE_RECEIPT_BATCH_MAX_ACK_PENDING", 500)
	if messageReceiptBatchMaxAckPending < messageReceiptBatchSize {
		messageReceiptBatchMaxAckPending = messageReceiptBatchSize
	}

	return &Worker{
		js:                js,
		pub:               pub,
		store:             store,
		pg:                pg,
		settings:          settings,
		registry:          registry,
		dl:                dl,
		scheduler:         sched,
		cfg:               cfg,
		bots:              bots,
		pending:           pending,
		instanceID:        newInstanceID(),
		idempotencyTTL:    sharedcfg.Duration("ACTION_IDEMPOTENCY_TTL", 5*time.Minute),
		aggregationWindow: sharedcfg.Duration("ACTION_AGGREGATION_WINDOW", 300*time.Millisecond),
		// Disabled by default (plan 037): a real fleet-wide autonomous
		// group_admins mutation needs deliberate opt-in, matching plan
		// 028's precedent for any behavior change of this kind.
		adminReconcileEnabled:  sharedcfg.Bool("ADMIN_RECONCILE_ENABLED", false),
		adminReconcileInterval: sharedcfg.Duration("ADMIN_RECONCILE_INTERVAL", 60*time.Second),
		// Disabled by default (plan 050), matching plan 037's own precedent:
		// a periodic getChat call per group is a real, fleet-wide autonomous
		// behavior (new outbound Telegram calls + new writes to every
		// group's settings document) that needs deliberate opt-in, not a
		// silent default flip.
		chatStatusSweepEnabled:  sharedcfg.Bool("CHAT_STATUS_SWEEP_ENABLED", false),
		chatStatusSweepInterval: sharedcfg.Duration("CHAT_STATUS_SWEEP_INTERVAL", 60*time.Second),
		// Disabled by default (plan 015 Phase D), same reasoning as every
		// other autonomous behavior change above: this is the first real
		// write path for plans 057-063's message-lifecycle schema — a new
		// Postgres write on every successful ActionSendMessage/
		// ActionSendPhoto — and needs deliberate opt-in, not a silent
		// default flip. Existing ActionWarn auto-delete behavior is
		// completely unaffected either way (see recordMessageReceipt's own
		// doc comment).
		messageLifecycleReceiptsEnabled: sharedcfg.Bool("MESSAGE_LIFECYCLE_RECEIPTS_ENABLED", false),
		messageCleanupDeadlineAfter:     sharedcfg.Duration("MESSAGE_CLEANUP_DEADLINE_AFTER", 24*time.Hour),
		// Disabled by default (plan 015 Phase E), same reasoning as every
		// other autonomous sweep above.
		messageCleanupMetricsSweepEnabled:  sharedcfg.Bool("MESSAGE_CLEANUP_METRICS_SWEEP_ENABLED", false),
		messageCleanupMetricsSweepInterval: sharedcfg.Duration("MESSAGE_CLEANUP_METRICS_SWEEP_INTERVAL", 60*time.Second),
		messageReceiptBatchSize:            messageReceiptBatchSize,
		messageReceiptBatchMaxWait:         sharedcfg.Duration("MESSAGE_RECEIPT_BATCH_MAX_WAIT", 2*time.Second),
		messageReceiptBatchAckWait:         sharedcfg.Duration("MESSAGE_RECEIPT_BATCH_ACK_WAIT", 60*time.Second),
		messageReceiptBatchMaxAckPending:   messageReceiptBatchMaxAckPending,
		log:                                log,
	}
}

// newInstanceID returns an identifier distinct enough to tell this
// action-worker process's own Bot Registry health reports apart from
// another instance's — see the Worker.instanceID field's own doc comment
// for why that distinction matters. Hostname alone would already be
// unique for the common case (each container gets its own hostname), but
// a random suffix is added so two instances can never collide even when
// hostnames are shared or overridden (e.g. running two instances on one
// bare host outside a container). Not required to be stable across a
// restart — every Redis record keyed by it carries its own short TTL — so
// there is no need to persist or derive it from anything more durable.
func newInstanceID() string {
	host, _ := os.Hostname()
	if host == "" {
		host = "unknown"
	}
	var suffix [4]byte
	_, _ = rand.Read(suffix[:])
	return fmt.Sprintf("%s-%x", host, suffix)
}

func (w *Worker) Name() string { return "action-worker" }

// priorityConsumers defines the Priority Action Queue's three independent
// consumers (prog.md §19): critical gets more in-flight headroom so a burst
// of bans/deletes never has to wait on normal/low traffic; low gets a
// relaxed AckWait and a small cap so it can never starve the other two of
// consumer resources.
func (w *Worker) priorityConsumers() []struct {
	name          string
	filterSubject string
	ackWait       time.Duration
	maxAckPending int
} {
	return []struct {
		name          string
		filterSubject string
		ackWait       time.Duration
		maxAckPending int
	}{
		{"action-worker-critical", "action.queue.critical.>", w.cfg.AckWait, w.cfg.MaxAckPending * 2},
		{"action-worker-normal", "action.queue.normal.>", w.cfg.AckWait, w.cfg.MaxAckPending},
		{"action-worker-low", "action.queue.low.>", w.cfg.AckWait * 2, max(w.cfg.MaxAckPending/4, 10)},
	}
}

func (w *Worker) Start(ctx context.Context) error {
	var stops []func()
	for _, c := range w.priorityConsumers() {
		cons, err := w.js.CreateOrUpdateConsumer(ctx, models.StreamName, jetstream.ConsumerConfig{
			Name: c.name, Durable: c.name,
			FilterSubject: c.filterSubject,
			AckPolicy:     jetstream.AckExplicitPolicy,
			AckWait:       c.ackWait,
			MaxDeliver:    w.cfg.MaxDeliver,
			MaxAckPending: c.maxAckPending,
		})
		if err != nil {
			return fmt.Errorf("consumer %s: %w", c.name, err)
		}
		cc, err := cons.Consume(func(msg jetstream.Msg) {
			w.handle(ctx, msg)
		})
		if err != nil {
			return fmt.Errorf("consume %s: %w", c.name, err)
		}
		stops = append(stops, cc.Stop)
	}
	defer func() {
		for _, stop := range stops {
			stop()
		}
	}()

	// Start health reporter — updates the Bot Registry every 5s
	go w.reportHealth(ctx)

	// Independent JetStream consumer (Lever 2 batching, Bucket C item 3) —
	// same "one Consume/Fetch loop per data path" shape as dispatcher's own
	// raw-update/group-member-batch pair. Runs in its own goroutine so a
	// slow or stalled Postgres batch write never blocks action execution.
	messageReceiptBatchDone := make(chan struct{})
	go func() {
		defer close(messageReceiptBatchDone)
		w.runMessageReceiptBatchConsumer(ctx)
	}()
	defer func() { <-messageReceiptBatchDone }()

	// Register and run the durable scheduler (prog.md §22) — this worker
	// holds the Telegram clients every registered handler needs.
	if w.scheduler != nil {
		w.scheduler.Register(taskTypeDeleteMessage, w.handleDeleteMessageTask)
		w.scheduler.Register(taskTypeReopenGroup, w.handleReopenGroupTask)
		w.scheduler.Register(taskTypeRevertSetting, w.handleRevertSettingTask)
		w.scheduler.Register(models.TaskTypeCaptchaTimeout, w.handleCaptchaTimeoutTask)
		w.scheduler.Register(models.TaskTypePanelTimeout, w.handlePanelTimeoutTask)
		w.scheduler.Register(models.TaskTypeJoinRequestTimeout, w.handleJoinRequestTimeoutTask)
		w.scheduler.Register(models.TaskTypeEmergencyExpire, w.handleEmergencyExpireTask)
		w.scheduler.Register(models.TaskTypeScheduledPost, w.handleScheduledPostTask)
		w.scheduler.Register(models.TaskTypeNightModeCheck, w.handleNightModeCheckTask)
		// Registered unconditionally, same as TaskTypeNightModeCheck/
		// TaskTypeScheduledPost above — this task is inert for any group
		// that never configures a slot (GroupCleanupHours empty), so it
		// needs no fleet-wide ENV kill switch the way an autonomous sweep
		// touching every group (adminReconcileEnabled) would.
		w.scheduler.Register(models.TaskTypeGroupCleanup, w.handleGroupCleanupTask)
		w.scheduler.Register(models.TaskTypeLotteryDraw, w.handleLotteryDrawTask)
		w.scheduler.Register(models.TaskTypeVIPExpire, w.handleVIPExpireTask)
		if w.adminReconcileEnabled && w.pg != nil && w.settings != nil && w.registry != nil {
			w.scheduler.Register(taskTypeAdminReconcile, w.handleAdminReconcileTask)
			if err := w.scheduler.Schedule(ctx, taskTypeAdminReconcile, nil, time.Now().Add(w.adminReconcileInterval), scheduler.WithDedupKey(adminReconcileDedupKey)); err != nil {
				w.log.Warn("failed to schedule initial admin reconcile sweep", logger.Error(err))
			}
		}
		if w.chatStatusSweepEnabled && w.pg != nil && w.settings != nil && w.registry != nil {
			w.scheduler.Register(taskTypeChatStatusSweep, w.handleChatStatusSweepTask)
			if err := w.scheduler.Schedule(ctx, taskTypeChatStatusSweep, nil, time.Now().Add(w.chatStatusSweepInterval), scheduler.WithDedupKey(chatStatusSweepDedupKey)); err != nil {
				w.log.Warn("failed to schedule initial chat status sweep", logger.Error(err))
			}
		}
		if w.messageCleanupMetricsSweepEnabled && w.pg != nil {
			w.scheduler.Register(taskTypeMessageCleanupMetricsSweep, w.handleMessageCleanupMetricsSweepTask)
			if err := w.scheduler.Schedule(ctx, taskTypeMessageCleanupMetricsSweep, nil, time.Now().Add(w.messageCleanupMetricsSweepInterval), scheduler.WithDedupKey(messageCleanupMetricsSweepDedupKey)); err != nil {
				w.log.Warn("failed to schedule initial message cleanup metrics sweep", logger.Error(err))
			}
		}
		go w.scheduler.Run(ctx)
	}

	w.log.Info("action-worker started",
		logger.Int("bots", len(w.bots)),
	)

	<-ctx.Done()
	return nil
}

// IdempotencyKeyFor exposes idempotencyKeyFor for tests.
func IdempotencyKeyFor(req models.ActionRequest) string {
	return idempotencyKeyFor(req)
}

// idempotencyKeyFor derives the dedup claim key (prog.md §32, fix-COURT.md
// category 5). The base key is the historical group+message/user+action
// shape; every meaningful discriminator the producer stamped is appended
// so a genuinely new decision is not eaten as a duplicate inside the TTL:
// DecisionID (a re-ban after an unban is a new decision), Producer,
// ActorID, AuthorID and Duration (a mute of a different length is a
// different action). A redelivery of the same decision repeats all of
// them and still dedups. An explicit producer key is namespaced by
// producer+group+action when a Producer is stamped, so one producer's key
// cannot collide with another group's; a bare legacy key is kept verbatim
// for compatibility with already-published requests.
func idempotencyKeyFor(req models.ActionRequest) string {
	if req.IdempotencyKey != "" {
		if req.Producer != "" {
			return fmt.Sprintf("%s:%d:%s:%s", req.Producer, req.GroupID, req.Action, req.IdempotencyKey)
		}
		return req.IdempotencyKey
	}
	var base string
	switch {
	case req.Global:
		base = fmt.Sprintf("global:%d:%s", req.UserID, req.Action)
	case req.MessageID != 0:
		base = fmt.Sprintf("%d:%d:%s", req.GroupID, req.MessageID, req.Action)
	default:
		base = fmt.Sprintf("%d:%d:%s", req.GroupID, req.UserID, req.Action)
	}
	if req.DecisionID != "" {
		base += ":dec:" + req.DecisionID
	}
	if req.Producer != "" {
		base += ":prod:" + req.Producer
	}
	if req.ActorID != 0 {
		base += fmt.Sprintf(":actor:%d", req.ActorID)
	}
	if req.AuthorID != 0 && req.AuthorID != req.UserID {
		base += fmt.Sprintf(":author:%d", req.AuthorID)
	}
	if req.Duration != 0 {
		base += fmt.Sprintf(":dur:%d", req.Duration)
	}
	return base
}

// releaseCounterpartClaim frees the dedup claim of the action an
// unban/unlock just undid, so a legacy request without a DecisionID can
// ban/mute the same user again inside the TTL instead of being silently
// eaten as a duplicate (fix-COURT.md D-07). Best-effort and logged.
func (w *Worker) releaseCounterpartClaim(ctx context.Context, req models.ActionRequest) {
	if w.store == nil {
		return
	}
	var counterpart models.ActionType
	switch req.Action {
	case models.ActionUnban:
		counterpart = models.ActionBan
	case models.ActionUnlock:
		counterpart = models.ActionMute
	default:
		return
	}
	probe := req
	probe.Action = counterpart
	probe.IdempotencyKey = ""
	probe.DecisionID = ""
	probe.Duration = 0
	for _, key := range []string{
		idempotencyKeyFor(probe),
		fmt.Sprintf("%d:%d:%s", req.GroupID, req.UserID, counterpart),
	} {
		if err := w.store.ReleaseActionIdempotency(ctx, key); err != nil && w.log != nil {
			w.log.Warn("release counterpart idempotency claim failed",
				logger.Error(err), logger.String("idempotency_key", key))
		}
	}
}

// isBotMessageAction identifies actions whose visible side effect is a new
// bot-authored message. They use the short content-dedup window below instead
// of the generic action idempotency key: plain sends otherwise all collapse to
// group:0:send_message, even when their texts are unrelated.
func isBotMessageAction(action models.ActionType) bool {
	return action == models.ActionSendMessage || action == models.ActionSendPhoto || action == models.ActionSendDocument || action == models.ActionSendRichMessage || action == models.ActionWarn
}

// botMessageFingerprint deliberately hashes all user-visible and routing
// inputs. The digest is safe to use as a Redis key without retaining private
// message content, and changing the text/keyboard/recipient makes a new send.
func botMessageFingerprint(req models.ActionRequest, renderedText string) string {
	// req.DocumentFilename is included (ActionSendDocument only — empty
	// for every other action) rather than the raw DocumentContent bytes:
	// two backups taken after a genuine settings change already get
	// different filenames (the embedded snapshot version differs — see
	// backup.go), so this is enough to stop two distinct exports from
	// colliding into the same fingerprint without hashing the whole
	// (up to MaxDocumentContentBytes) payload on every send.
	raw := fmt.Sprintf("%d\x00%d\x00%s\x00%s\x00%s\x00%s\x00%s\x00%d\x00%d\x00%d",
		req.GroupID, req.UserID, req.Action, renderedText, req.PhotoFileID, req.DocumentFilename, req.ReplyMarkup,
		req.ReplyToMessageID, req.ReceiverUserID, req.BotID)
	sum := sha256.Sum256([]byte(raw))
	return fmt.Sprintf("%x", sum[:])
}

// claimBotMessage returns duplicate=true only when the same rendered output
// has already been sent/claimed inside the group's database cooldown. Redis failures
// fail open so moderation notices are not lost because the dedup cache is down.
func (w *Worker) claimBotMessage(ctx context.Context, req models.ActionRequest, renderedText string) (fingerprint string, duplicate bool) {
	if w.store == nil || req.InteractivePanel {
		return "", false
	}
	dedupTTL := w.botMessageDedupTTL(ctx, req.GroupID)
	if dedupTTL <= 0 {
		return "", false
	}
	fingerprint = botMessageFingerprint(req, renderedText)
	claimed, err := w.store.TryClaimBotMessage(ctx, fingerprint, dedupTTL)
	if err != nil {
		w.log.Warn("bot-message dedup unavailable — sending normally", logger.Error(err), logger.Int64("group_id", req.GroupID))
		return "", false
	}
	return fingerprint, !claimed
}

func (w *Worker) botMessageDedupTTL(ctx context.Context, groupID int64) time.Duration {
	seconds := groupsettings.DefaultBotMessageDedupSecs
	if w.settings != nil {
		if snap, err := w.settings.Get(ctx, groupID); err == nil {
			seconds = snap.Settings.BotMessageDedupSecs
		} else {
			w.log.Warn("groupsettings: dedup read failed — using database default", logger.Error(err), logger.Int64("group_id", groupID))
		}
	}
	return time.Duration(seconds) * time.Second
}

func (w *Worker) releaseBotMessageClaim(ctx context.Context, fingerprint string) {
	if fingerprint == "" || w.store == nil {
		return
	}
	if err := w.store.ReleaseBotMessageClaim(ctx, fingerprint); err != nil {
		w.log.Warn("release bot-message dedup claim failed", logger.Error(err))
	}
}

// capabilityFor maps an action to the Telegram admin right a candidate bot
// must hold to execute it (prog.md §9 — selection must verify the bot has
// the required capability, not just group membership).
func capabilityFor(action models.ActionType) botregistry.Capability {
	switch action {
	case models.ActionEditMessage:
		// No tracked capability bit — eligibility for this action is
		// "is the exact bot named by ActionRequest.BotID", enforced in
		// candidateBotsFor, not a Telegram admin right.
		return botregistry.CapNone
	case models.ActionDelete, models.ActionPurge:
		return botregistry.CapDelete
	case models.ActionBan, models.ActionKick, models.ActionUnban, models.ActionGlobalBan:
		return botregistry.CapBan
	case models.ActionMute, models.ActionUnlock, models.ActionLockGroup, models.ActionReopenGroup:
		return botregistry.CapRestrict
	case models.ActionApproveJoinRequest, models.ActionDeclineJoinRequest:
		// No tracked capability bit for "can invite users" — approving/
		// declining a join request needs that specific admin right, which
		// isn't one of botregistry's tracked bits; any bot recorded as a
		// group member is treated as eligible, same as Warn/unpin below.
		return botregistry.CapNone
	default:
		// Warn (send message), unpin: no tracked capability bit maps
		// cleanly — any bot recorded as a group member is eligible.
		return botregistry.CapNone
	}
}

// nakOrDeadLetter routes a retryable failure through the dead-letter
// store (which Terms with a record at MaxDeliver), tolerating a missing
// store in tests by Nak-ing directly.
func (w *Worker) nakOrDeadLetter(ctx context.Context, msg jetstream.Msg, delay time.Duration, subj string, cause error) {
	if w.dl != nil {
		w.dl.HandleNak(ctx, msg, w.cfg.MaxDeliver, delay, subj, cause)
		return
	}
	_ = msg.NakWithDelay(delay)
}

func (w *Worker) groupPaused(ctx context.Context, groupID int64) (bool, error) {
	if w.groupPausedCheck != nil {
		return w.groupPausedCheck(ctx, groupID)
	}
	if w.store == nil {
		return false, nil
	}
	return w.store.IsGroupPaused(ctx, groupID)
}

func (w *Worker) globalPaused(ctx context.Context) bool {
	if w.globalPausedCheck != nil {
		return w.globalPausedCheck(ctx)
	}
	if w.pg == nil && w.store == nil {
		return false
	}
	return w.globalAutomationPaused(ctx)
}

func (w *Worker) handle(ctx context.Context, msg jetstream.Msg) {
	ctx = tracer.FromNATSHeaders(ctx, msg.Headers())
	ctx, span := tracer.Start(ctx, "handle")
	defer span.End()

	var req models.ActionRequest
	if err := json.Unmarshal(msg.Data(), &req); err != nil {
		w.log.Error("unmarshal action request", logger.Error(err))
		_ = msg.Term()
		return
	}

	subj := req.ActionSubject()
	w.logActionStart(req)

	// Action Aggregation (prog.md §18): buffer this request under a key
	// shared by every rule/service opining on the same message/user, so
	// e.g. message-analyzer's Delete+Warn and nsfw-scanner's Delete+Mute on
	// the same message coalesce into one Delete + the stronger of the two
	// punitive actions, instead of both executing independently. Disabled
	// (aggregationWindow == 0) falls straight through to normal handling.
	// Independent sends are never moderation opinions about one underlying
	// message. Aggregating them by group:0 used to merge unrelated replies and
	// was itself a major source of missing/garbled bot output. The merged
	// action re-enters the same pause/immunity/claim/audit chain in
	// executeAggregated — aggregation bypasses nothing (fix-COURT.md D-02).
	independentSend := req.Action == models.ActionSendMessage || req.Action == models.ActionSendPhoto || req.Action == models.ActionSendDocument || req.Action == models.ActionSendRichMessage
	if w.store != nil && w.aggregationWindow > 0 && !req.SkipAggregation && !independentSend {
		if handled := w.aggregate(ctx, msg, req); handled {
			return
		}
	}

	// Per-group pause check (429 backoff). A paused group retries later;
	// this is not a terminal disposition, so no audit row per retry.
	if paused, err := w.groupPaused(ctx, req.GroupID); err != nil {
		w.log.Warn("group pause check failed — proceeding", logger.Error(err), logger.Int64("group_id", req.GroupID))
	} else if paused {
		w.logActionEnd(req, "group_pause_retry", nil)
		w.nakOrDeadLetter(ctx, msg, 10*time.Second, subj, nil)
		return
	}

	// Fleet-wide automation pause (/globalpause, root-tier only): gates
	// only AUTOMATED actions (no human actor), never a manual command or
	// fan-out carrying its ActorID. Dropped with a recorded pause_drop
	// disposition, not a silent Ack.
	if isAutomatedRequest(req) && w.globalPaused(ctx) {
		if err := w.recordTerminal(ctx, req, 0, nil, "pause_drop", "pause_drop", nil, true); err != nil {
			w.nakOrDeadLetter(ctx, msg, 0, subj, err)
			return
		}
		_ = msg.Ack()
		return
	}

	// Final immunity gate (fix-COURT.md §1): immune or unknown target
	// means no Telegram call, with the refusal recorded. Manual requests
	// are gated too; only a named service delete is exempt.
	if gate := w.checkImmunityGate(ctx, req); gate.blocked {
		extra := map[string]any{"immunity_reason": gate.result.Reason, "immunity_state": gate.result.State.String()}
		if gate.err != nil {
			extra["gate_error"] = gate.err.Error()
		}
		if err := w.recordTerminal(ctx, req, 0, nil, gate.outcome, gate.outcome, extra, true); err != nil {
			w.nakOrDeadLetter(ctx, msg, 0, subj, err)
			return
		}
		_ = msg.Ack()
		return
	}

	candidates, err := w.candidateBotsFor(ctx, req)
	if err != nil {
		w.log.Error("candidate bot lookup failed", logger.Error(err), logger.Int64("group_id", req.GroupID))
		w.logActionEnd(req, "retry", err)
		w.nakOrDeadLetter(ctx, msg, 0, subj, err)
		return
	}
	if len(candidates) == 0 {
		w.log.Warn("no eligible action bot for group — retrying later",
			logger.Int64("group_id", req.GroupID), logger.String("action", string(req.Action)))
		w.logActionEnd(req, "retry", errors.New("no eligible action bot"))
		w.nakOrDeadLetter(ctx, msg, 15*time.Second, subj, errors.New("no eligible action bot"))
		return
	}

	// Action-execution idempotency (prog.md §32): a redelivered/duplicate
	// ActionRequest for the same decision becomes a recorded duplicate
	// instead of a second Telegram call. Claimed after the pause/gate/
	// candidate checks so a Nak'd retry is never shadowed by its own
	// earlier claim; any Nak below must release the claim first. A claim
	// store error on a punitive action fails closed (retry), never
	// fail-open into a possible double punishment.
	var idempotencyKey string
	if w.store != nil && !isBotMessageAction(req.Action) {
		idempotencyKey = idempotencyKeyFor(req)
		claimed, err := w.store.TryClaimActionIdempotency(ctx, idempotencyKey, w.idempotencyTTL)
		if err != nil {
			w.log.Warn("action idempotency claim failed", logger.Error(err),
				logger.String("idempotency_key", idempotencyKey))
			if isPunitiveRequest(req) {
				w.logActionEnd(req, "retry", err)
				w.nakOrDeadLetter(ctx, msg, 0, subj, err)
				return
			}
		} else if !claimed {
			if err := w.recordTerminal(ctx, req, 0, nil, "duplicate", "duplicate",
				map[string]any{"idempotency_key": idempotencyKey}, true); err != nil {
				w.nakOrDeadLetter(ctx, msg, 0, subj, err)
				return
			}
			_ = msg.Ack()
			return
		}
	}
	releaseIdempotency := func() {
		if idempotencyKey != "" {
			if err := w.store.ReleaseActionIdempotency(ctx, idempotencyKey); err != nil {
				w.log.Warn("release action idempotency failed", logger.Error(err), logger.String("idempotency_key", idempotencyKey))
			}
		}
	}

	for _, botID := range candidates {
		w.botsMu.RLock()
		client, ok := w.bots[botID]
		w.botsMu.RUnlock()
		if !ok {
			continue // this worker instance doesn't hold that bot's token
		}

		w.pending[botID].Add(1)
		pendingActions.Inc()
		var sentRef TelegramMessageRef
		err := w.execute(ctx, client, req, &sentRef)
		w.pending[botID].Add(-1)
		pendingActions.Dec()

		if err == nil {
			actionsExecuted.WithLabelValues(string(req.Action), "ok").Inc()
			if ferr := w.finish(ctx, msg, req, botID, client, "ok", sentRef); ferr != nil {
				// Audit could not be written: no fake success, no Ack.
				// Retry re-executes (already-applied) and re-records.
				releaseIdempotency()
				w.nakOrDeadLetter(ctx, msg, 0, subj, ferr)
				return
			}
			// Anti-Betrayal counted only after the ban/mute executed and
			// was recorded — see checkAntiBetrayal's own doc comment.
			if aerr := w.checkAntiBetrayal(ctx, req); aerr != nil {
				w.log.Error("anti-betrayal check failed", logger.Error(aerr),
					logger.Int64("group_id", req.GroupID), logger.Int64("actor_id", req.ActorID))
			}
			w.releaseCounterpartClaim(ctx, req)
			return
		}

		var tgErr *telegramError
		isTgErr := errors.As(err, &tgErr)
		class := ClassifyTelegramError(err)

		switch class {
		case ErrClassRateLimited:
			pause := time.Duration(tgErr.RetryAfter+5) * time.Second
			w.log.Warn("Telegram 429 — pausing group",
				logger.Int64("group_id", req.GroupID), logger.Duration("pause", pause))
			if w.store != nil {
				if err := w.store.PauseGroup(ctx, req.GroupID, pause); err != nil {
					w.log.Warn("PauseGroup failed", logger.Error(err), logger.Int64("group_id", req.GroupID))
				}
			}
			w.reportFlood(ctx, botID, tgErr.RetryAfter)
			rateLimitHits.Inc()
			w.logActionEnd(req, "retry", err)
			releaseIdempotency()
			w.nakOrDeadLetter(ctx, msg, pause, subj, err)
			return

		case ErrClassAlreadyApplied:
			w.log.Info("action already applied — treating as success",
				logger.String("action", string(req.Action)), logger.Int64("group_id", req.GroupID), logger.Error(err))
			actionsExecuted.WithLabelValues(string(req.Action), "already_applied").Inc()
			if ferr := w.finish(ctx, msg, req, botID, client, "already_applied", TelegramMessageRef{}); ferr != nil {
				releaseIdempotency()
				w.nakOrDeadLetter(ctx, msg, 0, subj, ferr)
				return
			}
			w.releaseCounterpartClaim(ctx, req)
			return

		case ErrClassPermanent:
			actionsExecuted.WithLabelValues(string(req.Action), "permanent").Inc()
			if rerr := w.recordTerminal(ctx, req, botID, client, "failed", "permanent",
				map[string]any{"error": err.Error()}, true); rerr != nil {
				releaseIdempotency()
				w.nakOrDeadLetter(ctx, msg, 0, subj, rerr)
				return
			}
			if w.dl != nil {
				w.dl.Record(ctx, subj, msg.Data(), err)
			}
			_ = msg.Term()
			return

		case ErrClassPermission:
			w.log.Info("bot lacks permission for this action — trying next candidate",
				logger.Int64("bot_id", botID), logger.Int64("group_id", req.GroupID), logger.String("action", string(req.Action)))
			continue // next candidate

		default: // ErrClassRetryable
			w.log.Info("action failed on candidate — trying next",
				logger.Int64("bot_id", botID), logger.Int64("group_id", req.GroupID), logger.String("action", string(req.Action)), logger.Bool("is_telegram_error", isTgErr), logger.Error(err))
			continue // next candidate
		}
	}

	// Every candidate failed with a retryable/permission error.
	actionsExecuted.WithLabelValues(string(req.Action), "error").Inc()
	w.logActionEnd(req, "retry", errors.New("all candidate bots failed"))
	releaseIdempotency()
	w.nakOrDeadLetter(ctx, msg, 0, subj, errors.New("all candidate bots failed"))
}

// candidateBotsFor returns eligible Action Bots for a request, falling back
// to any configured bot (old balancer-less behavior) when the Bot Registry
// isn't wired — keeps this worker usable in tests/dev without live infra.
func (w *Worker) candidateBotsFor(ctx context.Context, req models.ActionRequest) ([]int64, error) {
	if req.BotID != 0 {
		// Pinned to one exact bot (e.g. ActionEditMessage/ActionAnswerCallback
		// on a /panel message) — Telegram only accepts these from the bot
		// that owns the message/callback, so registry-based candidate
		// selection doesn't apply here at all.
		return []int64{req.BotID}, nil
	}
	if w.registry == nil {
		w.botsMu.RLock()
		defer w.botsMu.RUnlock()
		ids := make([]int64, 0, len(w.bots))
		for id := range w.bots {
			ids = append(ids, id)
		}
		return ids, nil
	}
	return w.registry.CandidateActionBots(ctx, req.GroupID, capabilityFor(req.Action))
}

// finish records a successful/already-applied disposition and Acks — the
// shared tail of both paths. The audit row (with ActorID/Producer/
// DecisionID) is written first; its failure is returned and the caller
// Naks for retry/dead-letter instead of Acking a fake success. Only after
// the audit lands do the confirmation text and the default notification
// go out, so a failed action never produces a false "banned" message.
func (w *Worker) finish(ctx context.Context, msg jetstream.Msg, req models.ActionRequest, botID int64, client *telegramClient, telegramResult string, sentRef TelegramMessageRef) error {
	outcome := outcomeFromTelegramResult(telegramResult)
	extra := map[string]any{}
	if sentRef.MessageID != 0 {
		extra["sent_message_id"] = sentRef.MessageID
	}
	if err := w.recordTerminal(ctx, req, botID, client, outcome, telegramResult, extra, false); err != nil {
		return err
	}
	// Confirmation strictly after execution and after the audit record.
	if client != nil {
		w.sendConfirmText(ctx, client, req)
	}
	w.notifyDefault(ctx, client, req, outcome)
	w.emitBehaviorSignal(ctx, req)
	if w.messageLifecycleReceiptsEnabled {
		w.recordMessageReceipt(ctx, req, sentRef)
	}
	if err := msg.Ack(); err != nil && !errors.Is(err, jetstream.ErrMsgAlreadyAckd) {
		w.log.Warn("ack failed", logger.Error(err))
	}
	return nil
}

// sentRef, when non-nil, is populated with the sent message's
// TelegramMessageRef by the two action types that produce one
// (ActionSendMessage/ActionSendPhoto) — plan 015 §8 item 4. An optional
// out-pointer rather than a second return value everywhere: every other
// action type in this switch has nothing to report here, and threading a
// second return value through all ~18 of those branches for the 2 that
// actually need it would be a much larger, purely mechanical diff than
// the value case; callers that don't need the ref (candidateBotsFor's
// other two call sites) simply pass nil.
// restorePermissionsFor returns the group's own captured default
// ChatPermissions (chatstatussweep.go's snapshot) for use when unmuting a
// user or reopening a locked group — nil when w.settings isn't wired
// (tests) or the sweep hasn't captured this group yet, which both callers
// treat as "fall back to the old all-true behavior," never an error.
func (w *Worker) restorePermissionsFor(ctx context.Context, groupID int64) *groupsettings.ChatPermissionsSnapshot {
	if w.settings == nil {
		return nil
	}
	snap, err := w.settings.Get(ctx, groupID)
	if err != nil || snap.Settings.ChatStatus == nil {
		return nil
	}
	return snap.Settings.ChatStatus.Permissions
}

// setPermissionFlag writes value onto the one field of snap named by flag —
// the exact JSON tag names groupsettings.ChatPermissionsSnapshot already
// uses (and permFlagLines/renderGroupPermissionsEditScreen in command-
// handler already render), so the panel button and this dispatcher can
// never disagree on what a flag name means. Reports false for an
// unrecognized flag rather than silently doing nothing.
func setPermissionFlag(snap *groupsettings.ChatPermissionsSnapshot, flag string, value bool) bool {
	switch flag {
	case "can_send_messages":
		snap.CanSendMessages = value
	case "can_send_audios":
		snap.CanSendAudios = value
	case "can_send_documents":
		snap.CanSendDocuments = value
	case "can_send_photos":
		snap.CanSendPhotos = value
	case "can_send_videos":
		snap.CanSendVideos = value
	case "can_send_video_notes":
		snap.CanSendVideoNotes = value
	case "can_send_voice_notes":
		snap.CanSendVoiceNotes = value
	case "can_send_polls":
		snap.CanSendPolls = value
	case "can_send_other_messages":
		snap.CanSendOtherMessages = value
	case "can_add_web_page_previews":
		snap.CanAddWebPagePreviews = value
	case "can_change_info":
		snap.CanChangeInfo = value
	case "can_invite_users":
		snap.CanInviteUsers = value
	case "can_pin_messages":
		snap.CanPinMessages = value
	case "can_manage_topics":
		snap.CanManageTopics = value
	case "can_react_to_messages":
		snap.CanReactToMessages = value
	default:
		return false
	}
	return true
}

func (w *Worker) execute(ctx context.Context, client *telegramClient, req models.ActionRequest, sentRef *TelegramMessageRef) error {
	if w.log != nil {
		w.log.Info("executing action", w.actionLogFields(req)...)
	}

	switch req.Action {
	case models.ActionDelete:
		if req.DeleteAfterSeconds > 0 {
			w.scheduleMessageDelete(ctx, client, req.GroupID, req.MessageID, req.DeleteAfterSeconds)
			return nil
		}
		return client.deleteMessage(ctx, req.GroupID, req.MessageID)

	case models.ActionPurge:
		return client.purgeMessages(ctx, req.GroupID, req.MessageIDs)

	case models.ActionBan:
		// plan 018 §Phase A native-first time contract: validate before
		// ever building an until_date, rather than silently letting an
		// out-of-Telegram's-forever-window value (1-29s) become an
		// unintended permanent ban. A validation failure here is a
		// producer bug that will never become valid on retry — same
		// "permanent failure, not retryable" classification the plan's
		// own action-execution state machine reserves for deterministic
		// errors (shared/pgstore/actionexecutions.go's ActionExecPermanentFailed).
		if err := models.ValidateDuration(req.Duration); err != nil {
			// Permanent, recorded failure — never a fake ok with a
			// confirmation text for a ban that never happened (D-11).
			w.log.Warn("ban: invalid duration — permanent failure", logger.Error(err), logger.Int64("group_id", req.GroupID), logger.Int64("user_id", req.UserID))
			return permanentErrorf("ban: %w", err)
		}
		var untilDate int64
		if req.Duration > 0 {
			untilDate = time.Now().Add(time.Duration(req.Duration) * time.Second).Unix()
		}
		if err := client.banUser(ctx, req.GroupID, req.UserID, untilDate, w.resolveBanRevokeMessages(ctx, req.GroupID)); err != nil {
			return err
		}
		w.clearMuteTracking(ctx, req.GroupID, req.UserID)
		return nil

	case models.ActionKick:
		if err := client.kickUser(ctx, req.GroupID, req.UserID); err != nil {
			return err
		}
		w.clearMuteTracking(ctx, req.GroupID, req.UserID)
		return nil

	case models.ActionUnban:
		return client.unbanUser(ctx, req.GroupID, req.UserID)

	case models.ActionMute:
		if err := models.ValidateDuration(req.Duration); err != nil {
			w.log.Warn("mute: invalid duration — permanent failure", logger.Error(err), logger.Int64("group_id", req.GroupID), logger.Int64("user_id", req.UserID))
			return permanentErrorf("mute: %w", err)
		}
		// Mirrors ActionBan's own untilDate handling immediately above:
		// req.Duration == 0 is the explicit "permanent" sentinel
		// (models.ValidateDuration's own doc comment), so until must stay
		// 0 — never time.Now().Unix() — or restrictUser's `if untilDate >
		// 0` guard would send Telegram a real (non-zero) until_date of
		// "right now" instead of omitting the field, relying on an
		// incidental Telegram edge case (values within 30s of now also
		// read as forever) instead of the explicit, documented sentinel
		// every other permanent action in this file uses.
		var until int64
		if req.Duration > 0 {
			until = time.Now().Add(time.Duration(req.Duration) * time.Second).Unix()
		}
		var muteProfile *groupsettings.ChatPermissionsSnapshot
		if req.AllowInviteWhileMuted {
			muteProfile = &groupsettings.ChatPermissionsSnapshot{CanInviteUsers: true}
		}
		// Mark this restriction as self-inflicted BEFORE calling Telegram —
		// see shared/redisstore.MarkSelfInflictedRestrict's doc comment.
		// Written ahead of the call, not after, so it's already in Redis well
		// before Telegram's own chat_member update can round-trip back
		// through the gateway to dispatcher, even if that update arrives
		// unusually fast. Best-effort: a marker write failure must never
		// block the mute itself, it only means dispatcher falls back to
		// treating the resulting transition as a genuine join (today's
		// pre-fix behavior) if the target happened to be left/kicked.
		w.markSelfInflictedRestrict(ctx, req.GroupID, req.UserID)
		if err := client.restrictUser(ctx, req.GroupID, req.UserID, until, false, muteProfile); err != nil {
			return err
		}
		w.recordMuteTracking(ctx, req)
		return nil

	case models.ActionUnlock:
		if err := client.restrictUser(ctx, req.GroupID, req.UserID, 0, true, w.restorePermissionsFor(ctx, req.GroupID)); err != nil {
			return err
		}
		w.clearMuteTracking(ctx, req.GroupID, req.UserID)
		return nil

	case models.ActionWarn:
		automatedWarn := req.RuleName != "" || (req.ActorID == 0 && req.Producer != "" &&
			!strings.HasPrefix(req.Producer, "command-handler") &&
			!strings.HasPrefix(req.Producer, "commandengine"))
		if automatedWarn {
			// Automated (Rule Engine / structural lock) warn. req.Reason is
			// the INTERNAL explanation — "<violation type>: <detail>", e.g.
			// "link_spam: rubika.ir" — built for the audit log, and echoing
			// it here published the rule's internals straight into the
			// group. Seen live 2026-08-21: "⚠️ link_spam: rubika.ir",
			// "⚠️ forwarded: forwarded message", and once "⚠️ link_spam:"
			// with an empty detail.
			//
			// The user-facing text for an automated action is
			// models.appendAutoNotice's job, and it already publishes one
			// (ephemeral, so only the offender sees it). This send was
			// duplicate output on top of leaking internals, so it goes
			// away entirely rather than being reworded. sendWarnMessage
			// does no warn bookkeeping — it only sends — so nothing else
			// is lost.
			//
			// An admin's own /warn leaves RuleName empty and still shows
			// the reason that admin typed, as does the welcome message
			// that reuses this action.
			return w.applyAutomatedWarn(ctx, client, req)
		}
		return w.sendWarnMessage(ctx, client, req, locale.PlainEmoji("warn", "⚠️")+" "+req.Reason)

	case models.ActionLockGroup:
		return client.setChatPermissions(ctx, req.GroupID, false, nil)

	case models.ActionReopenGroup:
		return client.setChatPermissions(ctx, req.GroupID, true, w.restorePermissionsFor(ctx, req.GroupID))

	case models.ActionSetChatPermission:
		// Seed from the group's own last-captured snapshot (same lookup
		// ActionReopenGroup already uses) so flipping one flag never resets
		// the other 15 to Telegram's/allChatPermissionsJSON's defaults. A
		// group with no captured snapshot yet (sweep hasn't run) starts
		// from the zero-value snapshot (everything false) rather than
		// silently no-op'ing — command-handler's panel already refuses to
		// offer this action until a snapshot exists (see
		// renderGroupPermissionsEditScreen), so reaching here with no
		// snapshot would only happen from a stale/replayed request.
		updated := groupsettings.ChatPermissionsSnapshot{}
		if snap := w.restorePermissionsFor(ctx, req.GroupID); snap != nil {
			updated = *snap
		}
		if !setPermissionFlag(&updated, req.PermissionFlag, req.PermissionValue) {
			return permanentErrorf("set_chat_permission: unknown permission flag %q", req.PermissionFlag)
		}
		return client.setChatPermissions(ctx, req.GroupID, false, &updated)

	case models.ActionPromote:
		if err := client.promoteUser(ctx, req.GroupID, req.UserID, true); err != nil {
			return err
		}
		if req.CustomTitle != "" {
			// Best-effort: the promotion itself is the action, and it has
			// already succeeded. Telegram rejects a title over 16 chars or
			// containing emoji, and a promoted admin with no title is a far
			// better outcome than an admin who was never promoted because
			// their title was invalid. setCustomTitleWithRetry additionally
			// absorbs a real, live-confirmed Telegram quirk (2026-09-02, via
			// /joinallbots): promoteChatMember can return success before
			// Telegram's own admin list has actually propagated, so the
			// very next call rejects with "user is not an administrator"
			// even though the promotion did succeed.
			if err := w.setCustomTitleWithRetry(ctx, client, req.GroupID, req.UserID, req.CustomTitle); err != nil {
				w.log.Warn("promote: custom title rejected — user is promoted without one",
					logger.Error(err), logger.Int64("group_id", req.GroupID),
					logger.Int64("user_id", req.UserID), logger.String("title", req.CustomTitle))
			}
		}
		return nil

	case models.ActionDemote:
		return client.promoteUser(ctx, req.GroupID, req.UserID, false)

	case models.ActionPin:
		return client.pinMessage(ctx, req.GroupID, req.MessageID, false)

	case models.ActionUnpin:
		if req.MessageID != 0 {
			return client.unpinMessage(ctx, req.GroupID, req.MessageID)
		}
		return client.unpinAllMessages(ctx, req.GroupID)

	case models.ActionSetGroupTitle:
		return client.setChatTitle(ctx, req.GroupID, req.Reason)

	case models.ActionGlobalBan:
		return w.executeGlobalBan(ctx, req)

	case models.ActionSendPhoto:
		fingerprint, duplicate := w.claimBotMessage(ctx, req, req.Reason)
		if duplicate {
			return nil
		}
		msgID, err := client.sendPhotoResult(ctx, req.GroupID, req.PhotoFileID, req.Reason, req.ReplyMarkup, req.ReplyToMessageID)
		if err != nil {
			w.releaseBotMessageClaim(ctx, fingerprint)
			return err
		}
		if msgID == 0 {
			w.releaseBotMessageClaim(ctx, fingerprint)
			return errSendReturnedNoMessageID("sendPhoto")
		}
		if sentRef != nil {
			*sentRef = TelegramMessageRef{ChatID: req.GroupID, MessageID: msgID, SenderBotID: client.botID(), SentAt: time.Now()}
		}
		if secs := w.deleteAfterSeconds(ctx, req); secs > 0 {
			w.scheduleMessageDelete(ctx, client, req.GroupID, msgID, secs)
		}
		return nil

	case models.ActionSendRichMessage:
		fingerprint, duplicate := w.claimBotMessage(ctx, req, req.Reason)
		if duplicate {
			return nil
		}
		msgID, err := client.sendRichMessageResult(ctx, req.GroupID, req.Reason, req.ReplyMarkup)
		if err != nil {
			w.releaseBotMessageClaim(ctx, fingerprint)
			return err
		}
		if msgID == 0 {
			w.releaseBotMessageClaim(ctx, fingerprint)
			return errSendReturnedNoMessageID("sendRichMessage")
		}
		if sentRef != nil {
			*sentRef = TelegramMessageRef{ChatID: req.GroupID, MessageID: msgID, SenderBotID: client.botID(), SentAt: time.Now()}
		}
		if secs := w.deleteAfterSeconds(ctx, req); secs > 0 {
			w.scheduleMessageDelete(ctx, client, req.GroupID, msgID, secs)
		}
		return nil

	case models.ActionSendDocument:
		fingerprint, duplicate := w.claimBotMessage(ctx, req, req.Reason)
		if duplicate {
			return nil
		}
		msgID, err := client.sendDocumentUpload(ctx, req.GroupID, req.DocumentFilename, req.DocumentContent, req.Reason)
		if err != nil {
			w.releaseBotMessageClaim(ctx, fingerprint)
			return err
		}
		if msgID == 0 {
			w.releaseBotMessageClaim(ctx, fingerprint)
			return errSendReturnedNoMessageID("sendDocument")
		}
		if sentRef != nil {
			*sentRef = TelegramMessageRef{ChatID: req.GroupID, MessageID: msgID, SenderBotID: client.botID(), SentAt: time.Now()}
		}
		if secs := w.deleteAfterSeconds(ctx, req); secs > 0 {
			w.scheduleMessageDelete(ctx, client, req.GroupID, msgID, secs)
		}
		return nil

	case models.ActionPing:
		// /ping (super-admin diagnostic, 2026-08-16): command-handler
		// already measured ReceiveLatencyMS (time from the Telegram
		// message's own timestamp to command-handler receiving it) and
		// ProcessingLatencyMS (command-handler's own handling time) before
		// publishing this request — only this component can measure the
		// third leg, the actual sendMessage round trip, since it's the one
		// making the call. Deliberately bypasses claimBotMessage/dedup
		// below: every /ping is a fresh, deliberate diagnostic request, not
		// interchangeable bot-authored content that should ever be
		// suppressed as a duplicate.
		// lang resolved before the ack send (not after, as this used to
		// be) so the ack itself — previously a hardcoded "🏓 …" literal,
		// a plan.md §53 violation ("all user-facing text must come from
		// localization resources") caught in the 2026-08-30 message/UI
		// redesign — goes through cmd.ping_ack like every other reply.
		lang := locale.DefaultLang
		if w.settings != nil {
			if snap, err := w.settings.Get(ctx, req.GroupID); err == nil && snap.Settings.Language != "" {
				lang = locale.Lang(snap.Settings.Language)
			}
		}
		sendStart := time.Now()
		msgID, err := client.sendMessageResult(ctx, req.GroupID, locale.T(lang, "cmd.ping_ack"))
		sendLatency := time.Since(sendStart)
		if err != nil {
			return err
		}
		if msgID == 0 {
			return errSendReturnedNoMessageID("ping")
		}
		// Milliseconds, with decimals. Seconds hid every leg but the first:
		// receive is tens of milliseconds and processing is a fraction of
		// one, so a single "%.3f seconds" format could not show both.
		receiveMS := float64(req.ReceiveLatencyUS) / 1000
		queueMS := float64(req.QueueLatencyUS) / 1000
		processMS := float64(req.ProcessingLatencyUS) / 1000
		sendMS := float64(sendLatency.Microseconds()) / 1000
		// Two forms. The short one answers "is it alive and how quick" and
		// is what everyone from a group's owner downwards sees. The full
		// breakdown is an operator's diagnostic — it exists to say WHICH
		// hop is slow — so it is shown only to the bot's root admin.
		//
		// The Telegram leg appears only in the detailed form, and marked
		// approximate: it is derived from Telegram's whole-second timestamp
		// and this host's clock, so it carries up to a second of
		// quantisation plus any clock skew. The other three are measured
		// end to end on this host and are exact — which is also why the
		// short form's single figure is built from those three and not
		// from the Telegram leg.
		totalMS := queueMS + processMS + sendMS
		final := locale.T(lang, "cmd.ping_simple", totalMS/1000)
		if req.PingDetailed {
			final = locale.T(lang, "cmd.ping_result",
				queueMS, processMS, sendMS, totalMS, receiveMS)
		}
		editErr := client.editMessageText(ctx, req.GroupID, msgID, final, "")
		if editErr == nil && req.PingDetailed {
			w.relayPingToUserbot(ctx, req.GroupID)
		}
		return editErr

	case models.ActionSendMessage:
		fingerprint, duplicate := w.claimBotMessage(ctx, req, req.Reason)
		if duplicate {
			return nil
		}
		// Always routed through sendMessageWithOptions now (plan 015 Phase
		// C, "send result parity") — it already returns the sent message's
		// id via callResult and already threads ReplyToMessageID through
		// the modern reply_parameters object, so the Ephemeral/plain split
		// that used to exist here (plan 018 §Phase D) collapses to one
		// path: SendOptions' own applyTo already omits every
		// ephemeral-only field when unset, so a non-ephemeral send takes
		// the exact same wire shape it always did except for one genuine
		// fix (see below).
		//
		// Real bug fixed here, found while doing this migration: the
		// eliminated sendMessageWithMarkup used the legacy flat
		// reply_to_message_id parameter, deprecated by Telegram in favor
		// of reply_parameters since Bot API 7.0 (this project targets
		// 10.2) — verified against 2 independent sources (python-telegram-
		// bot's own changelog and its API-7.0 migration PR), since
		// core.telegram.org is DNS-filtered here. /report is this
		// project's only producer that sets ReplyToMessageID; its replies
		// now use the same modern mechanism sendMessageWithOptions already
		// used correctly for the ephemeral path.
		msgID, err := client.sendMessageWithOptions(ctx, req.GroupID, req.Reason, SendOptions{
			ReplyMarkup:      req.ReplyMarkup,
			ReplyToMessageID: req.ReplyToMessageID,
			ReceiverUserID:   req.ReceiverUserID,
			CallbackQueryID:  req.CallbackQueryID,
		})
		if err != nil {
			w.releaseBotMessageClaim(ctx, fingerprint)
			return err
		}
		if msgID == 0 {
			w.releaseBotMessageClaim(ctx, fingerprint)
			return errSendReturnedNoMessageID("sendMessage")
		}
		if req.Ephemeral {
			// msgID here is an ephemeral_message_id, a different id space
			// from message_id (see unmarshalSentIDs). It must not reach
			// sentRef: sentRef feeds recordMessageReceipt, whose whole job
			// is to schedule a later deleteMessage(chat_id, message_id) —
			// which would delete whichever ordinary message happens to
			// hold that number. An ephemeral message needs no cleanup
			// anyway; only its recipient ever saw it.
			return nil
		}
		if sentRef != nil {
			*sentRef = TelegramMessageRef{ChatID: req.GroupID, MessageID: msgID, SenderBotID: client.botID(), SentAt: time.Now()}
		}
		if req.InteractivePanel {
			w.startPanelIdleLifecycle(ctx, client, req.GroupID, msgID)
		} else {
			if secs := w.deleteAfterSeconds(ctx, req); secs > 0 {
				w.scheduleMessageDelete(ctx, client, req.GroupID, msgID, secs)
			}
		}
		return nil

	case models.ActionEditMessage:
		return client.editMessageText(ctx, req.GroupID, req.MessageID, req.Reason, req.ReplyMarkup)

	case models.ActionAnswerCallback:
		return client.answerCallbackQuery(ctx, req.CallbackQueryID, req.Reason)

	case models.ActionApproveJoinRequest:
		return client.approveJoinRequest(ctx, req.GroupID, req.UserID)

	case models.ActionDeclineJoinRequest:
		return client.declineJoinRequest(ctx, req.GroupID, req.UserID)

	default:
		w.log.Warn("unknown action", logger.String("action", string(req.Action)))
		return permanentErrorf("unknown action type %q", req.Action)
	}
}

// customTitleRetryDelay/customTitleMaxRetries back setCustomTitleWithRetry —
// found live 2026-09-02 (via /joinallbots's own promote-then-tag flow):
// promoteChatMember can return success before Telegram's own admin list has
// actually propagated internally, so the very next setChatAdministratorCustomTitle
// call rejects with "user is not an administrator" even though the promotion
// genuinely succeeded moments earlier. A few hundred milliseconds is enough
// margin in practice; capped at 3 attempts so a genuinely different failure
// (or a persistently slow Telegram) doesn't hang this action indefinitely.
const customTitleMaxRetries = 3

// customTitleRetryDelay is a var, not a const, solely so tests can shrink it
// (promotecustomtitle_test.go) instead of paying the real production delay
// on every retry-path test run.
var customTitleRetryDelay = 700 * time.Millisecond

// setCustomTitleWithRetry calls setChatAdministratorCustomTitle, retrying
// only the specific "not an administrator yet" propagation-lag error above —
// a genuinely invalid title (over 16 chars, contains emoji) fails identically
// on every attempt, so retrying that would just waste time before the same
// best-effort "log and move on" the caller already does either way.
func (w *Worker) setCustomTitleWithRetry(ctx context.Context, client *telegramClient, groupID, userID int64, title string) error {
	var lastErr error
	for attempt := range customTitleMaxRetries {
		if attempt > 0 {
			select {
			case <-time.After(customTitleRetryDelay):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		err := client.setChatAdministratorCustomTitle(ctx, groupID, userID, title)
		if err == nil {
			return nil
		}
		lastErr = err
		var tgErr *telegramError
		if !errors.As(err, &tgErr) || !strings.Contains(strings.ToLower(tgErr.Description), "not an administrator") {
			return err // a different failure — retrying won't help, don't waste time
		}
	}
	return lastErr
}

// relayPingToUserbot is ActionPing's optional fourth leg (2026-08-31,
// explicit user request: "دستور ping اگه از طرف ادمین ربات بود اگه
// userbot داخل اون گروه هم بود باید مثل همون جواب api bot بیاد جواب بده" —
// if /ping came from the bot's [root] admin and a userbot is also in that
// group, the userbot should reply too, the same way the Bot-API bot's
// reply does). Best-effort and silent on failure: a real MTProto account
// not answering is worth a log line for an operator, never a reason to
// fail the /ping the Bot API already answered successfully.
//
// Deliberately does not pass this leg's own already-measured text through
// — a same-day follow-up correction from the user: "ping رو باید براساس
// همون سرویس خودش بده نه سرویس api روبات" (the userbot's ping must be its
// own measurement, not the Bot API's). userbot-pool's own "ping_reply" op
// measures its own real MTProto send round trip and composes its own
// reply text — this call only tells it which group to do that in.
//
// 2026-09-01 explicit user follow-up: "اول اینکه وقتی پینگ میزنم هر
// یوزرباتی که تو اون گروهه باید جواب بده" — every userbot account that is
// actually a member of THIS group should reply, not just one resolved by
// type. FindUserbotSlotsInGroup replaces the old
// "presence check + resolveHelperSlot" pair below: it answers both
// questions (is any userbot present, and if so which ones) in the one
// query, and an empty result is already exactly the old "no userbot
// present, do nothing" case — no separate presence check needed. Each
// slot is relayed to independently and best-effort: one account's
// failure (e.g. it fell out of the group, or is offline) must not stop
// the others from being tried, matching this function's own pre-existing
// silent-failure-per-account posture.
//
// 2026-09-02 real-incident fix ("چرا سرعت کم شده"): this call's own return
// value was never used for anything (each userbot posts its ping reply as
// a side effect via MTProto — the caller has nothing to build from the
// response), yet the original loop still awaited every userbotagent.Call
// synchronously, one slot after another, each with its own 15s timeout.
// This function runs INSIDE w.handle — one of action-worker's limited
// concurrent JetStream processing slots (MaxAckPending) — so a single
// stale/offline registration (a leftover DB row for an account that no
// longer runs, or one that fell out of the group) blocked that whole
// slot for up to 15s per broken account on every /ping in that group,
// measurably degrading the queue's overall throughput. Firing each call
// in its own goroutine instead makes this function return immediately —
// the fire-and-forget semantics this always had, just no longer paid for
// synchronously.
func (w *Worker) relayPingToUserbot(ctx context.Context, groupID int64) {
	if w.pg == nil || w.js == nil {
		return
	}
	slots, err := w.pg.FindUserbotSlotsInGroup(ctx, groupID)
	if err != nil {
		w.log.Warn("ping: userbot presence lookup failed", logger.Int64("group_id", groupID), logger.Error(err))
		return
	}
	payload := map[string]any{"chat_id": groupID}
	for _, slot := range slots {
		go func() {
			if _, err := userbotagent.Call(ctx, w.js, slot, "ping_reply", payload, 15*time.Second); err != nil {
				w.log.Warn("ping: userbot relay failed", logger.Int64("group_id", groupID), logger.String("slot", slot), logger.Error(err))
			}
		}()
	}
}

// NewWithConfig creates a Worker driven by a typed Config.
func NewWithConfig(
	js jetstream.JetStream,
	pub *publisher.Publisher,
	store *redisstore.Store,
	pg *pgstore.Store,
	settings *groupsettings.Store,
	registry *botregistry.Store,
	dl *deadletter.Store,
	sched *scheduler.Store,
	cfg sharedcfg.NATSConfig,
	acfg Config,
	log *logger.Logger,
) *Worker {
	bots := make(map[int64]*telegramClient, len(acfg.BotTokens))
	pending := make(map[int64]*atomic.Int64, len(acfg.BotTokens))

	for _, tok := range acfg.BotTokens {
		client := newTelegramClient(tok, log)
		id := client.botID()
		if id == 0 {
			log.Warn("could not resolve bot ID — skipping token")
			continue
		}
		bots[id] = client
		pending[id] = &atomic.Int64{}
		log.Info("bot registered", logger.Int64("bot_id", id))
	}

	if len(bots) == 0 {
		log.Fatal("no valid bot tokens resolved")
	}

	return &Worker{
		js:                js,
		pub:               pub,
		store:             store,
		pg:                pg,
		settings:          settings,
		registry:          registry,
		dl:                dl,
		scheduler:         sched,
		cfg:               cfg,
		bots:              bots,
		pending:           pending,
		instanceID:        newInstanceID(),
		idempotencyTTL:    sharedcfg.Duration("ACTION_IDEMPOTENCY_TTL", 5*time.Minute),
		aggregationWindow: sharedcfg.Duration("ACTION_AGGREGATION_WINDOW", 300*time.Millisecond),
		log:               log,
	}
}
