package redisstore

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

type Store struct {
	rdb *redis.Client
}

// ── Lua scripts ──────────────────────────────────────────────────────────────
// At the user's request ("برای سرعت بیشتر از lua استفاده کن"): every Redis
// helper below that used to be two-or-more separate round trips (a Go
// pipeline still means one network round trip, but not one atomic
// server-side operation — nothing stops another client's command from
// interleaving between the pipelined commands) is now a single EVALSHA via
// redis.NewScript, which go-redis caches server-side after the first call
// and re-sends automatically on a NOSCRIPT miss. Genuinely single-command
// operations elsewhere in this file (SETNX-based claims, plain GET/SET)
// were already atomic and already one round trip, so they're untouched —
// Lua would add complexity there for zero benefit.

// incrWithTTLScript backs every "increment a counter, keep it alive for
// window" helper (IncrFlood, IncrJoin, IncrNameBase, RecordUserGroupHash) —
// they were already functionally identical two-command pipelines; this is
// the one place that shape is now defined.
var incrWithTTLScript = redis.NewScript(`
	local v = redis.call('INCR', KEYS[1])
	redis.call('EXPIRE', KEYS[1], ARGV[1])
	return v
`)

// incrMessageCountScript backs IncrMessageCount — previously two
// *unpipelined* calls (ZIncrBy then a separate Expire), meaning a crash or
// network drop between them left a message-count key with no TTL at all,
// a real (if rare) unbounded-growth bug. One atomic script closes it.
var incrMessageCountScript = redis.NewScript(`
	redis.call('ZINCRBY', KEYS[1], 1, ARGV[2])
	redis.call('EXPIRE', KEYS[1], ARGV[1])
	return redis.status_reply('OK')
`)

// recordCrossGroupScript backs RecordCrossGroup — was SAdd+Expire
// (pipelined) followed by a separate SCard round trip; now one round trip,
// and the count it returns can never observe a state some other client's
// concurrent SAdd hasn't finished applying yet.
var recordCrossGroupScript = redis.NewScript(`
	redis.call('SADD', KEYS[1], ARGV[2])
	redis.call('EXPIRE', KEYS[1], ARGV[1])
	return redis.call('SCARD', KEYS[1])
`)

// removePendingGateScript backs RemovePendingGate — was an unpipelined
// SRem then SCard; under two gates completing at nearly the same instant
// (e.g. captcha verified right as forced-join is satisfied), the old
// two-round-trip version could read a SCard that raced with the other
// gate's own SRem. One script makes "remove, then check what's left" a
// single indivisible step.
var removePendingGateScript = redis.NewScript(`
	redis.call('SREM', KEYS[1], ARGV[1])
	return redis.call('SCARD', KEYS[1])
`)

// getMessageRankScript backs GetMessageRank — was two separate read round
// trips (ZScore, then ZRevRank); combined into one. Read-only, so there
// was no correctness bug, just an avoidable extra round trip on every
// /info-style rank lookup.
var getMessageRankScript = redis.NewScript(`
	local score = redis.call('ZSCORE', KEYS[1], ARGV[1])
	if not score then
		return false
	end
	local rank = redis.call('ZREVRANK', KEYS[1], ARGV[1])
	return {score, rank}
`)

// getScript/setWithTTLScript/getExWithTTLScript/delScript are the generic,
// single-key building blocks behind every plain cache lookup below
// (exempt/filter/blacklist caches) — per the user's explicit standing
// instruction ("ردیس رو با lua باید بزنی"), every Redis access in this
// project goes through a script, even a single GET/SET/DEL that would
// already be atomic as a bare client call on its own. Shared across
// multiple cache helpers instead of one bespoke script per key space,
// since they're identical in shape.
var getScript = redis.NewScript(`return redis.call('GET', KEYS[1])`)

var setWithTTLScript = redis.NewScript(`
	redis.call('SET', KEYS[1], ARGV[1], 'EX', ARGV[2])
	return redis.status_reply('OK')
`)

var getExWithTTLScript = redis.NewScript(`return redis.call('GETEX', KEYS[1], 'EX', ARGV[1])`)

var delScript = redis.NewScript(`return redis.call('DEL', KEYS[1])`)

var existsScript = redis.NewScript(`return redis.call('EXISTS', KEYS[1])`)

// ttlScript backs EmergencyStatus's remaining-time check — same "every
// Redis access goes through a script" rule as the rest of this block, so a
// plain TTL read isn't a bare client call either.
var ttlScript = redis.NewScript(`return redis.call('TTL', KEYS[1])`)

var smembersScript = redis.NewScript(`return redis.call('SMEMBERS', KEYS[1])`)

// setNXWithTTLScript backs every "claim this key once, atomically" helper
// (IsDuplicate, TryClaimGroupMemberSeen, TryClaimActionIdempotency,
// IsDuplicateUpdate) — a bare SETNX was already a single atomic Redis
// command, so this script changes nothing about correctness, only the
// transport (EVALSHA instead of a direct command), per the user's
// standing instruction.
var setNXWithTTLScript = redis.NewScript(`
	if redis.call('SET', KEYS[1], ARGV[1], 'NX', 'EX', ARGV[2]) then
		return 1
	end
	return 0
`)

// addPendingGateScript backs AddPendingGate — was an SAdd+Expire pipeline
// (one round trip, but not one atomic server-side step); now a single
// script.
var addPendingGateScript = redis.NewScript(`
	redis.call('SADD', KEYS[1], ARGV[1])
	redis.call('EXPIRE', KEYS[1], ARGV[2])
	return redis.status_reply('OK')
`)

// New opens a Redis client. poolSize/minIdleConns default to 20/5 when
// passed as 0 (a caller not yet updated to pass shared/config's
// RedisConfig.PoolSize/MinIdleConns keeps today's exact behavior) — see
// plan 091's Risks ("Connection pool sizing is a prerequisite, not an
// afterthought"): these were previously hardcoded here with no way for an
// operator to raise them alongside DISPATCHER_WORKER_COUNT/
// MSGANALYZER_*_WORKER_COUNT.
func New(addr, password string, db, poolSize, minIdleConns int) *Store {
	if poolSize <= 0 {
		poolSize = 20
	}
	if minIdleConns <= 0 {
		minIdleConns = 5
	}
	return &Store{
		rdb: redis.NewClient(&redis.Options{
			Addr:         addr,
			Password:     password,
			DB:           db,
			DialTimeout:  3 * time.Second,
			ReadTimeout:  2 * time.Second,
			WriteTimeout: 2 * time.Second,
			PoolSize:     poolSize,
			MinIdleConns: minIdleConns,
		}),
	}
}

func (s *Store) Ping(ctx context.Context) error {
	return s.rdb.Ping(ctx).Err()
}

// ── Deduplication ─────────────────────────────────────────────────────────────

func (s *Store) IsDuplicate(ctx context.Context, groupID, messageID int64, ttl time.Duration) (bool, error) {
	key := fmt.Sprintf("dedup:msg:%d:%d", groupID, messageID)
	claimed, err := setNXWithTTLScript.Run(ctx, s.rdb, []string{key}, "1", int(ttl.Seconds())).Int64()
	if err != nil {
		return false, fmt.Errorf("dedup script: %w", err)
	}
	return claimed == 0, nil
}

// TryClaimGroupMemberSeen throttles dispatcher's group_members upserts
// (shared/pgstore's UpsertGroupMember/UpsertUser/UpsertGroup, called from
// dispatcher's recordGroupMember) — the first sighting of a (group, user)
// pair within ttl gets claimed=true and should write to Postgres; every
// other message from the same user in the same window gets claimed=false,
// so a busy chatter doesn't turn into a Postgres write on every message.
func (s *Store) TryClaimGroupMemberSeen(ctx context.Context, groupID, userID int64, ttl time.Duration) (claimed bool, err error) {
	key := fmt.Sprintf("groupmember:seen:%d:%d", groupID, userID)
	n, err := setNXWithTTLScript.Run(ctx, s.rdb, []string{key}, "1", int(ttl.Seconds())).Int64()
	if err != nil {
		return false, fmt.Errorf("group member seen script: %w", err)
	}
	return n == 1, nil
}

// SetPanelActive refreshes an open panel message's "still being used"
// flag, keyed by (chatID, messageID) and expiring after ttl — called on
// every button press (cmdhandler.publishPanelEdit), never on the initial
// send (command-handler doesn't learn the message id Telegram assigns
// until the first callback arrives). IsPanelActive is how action-worker's
// scheduled panel_timeout task (see models.TaskTypePanelTimeout) decides
// whether nobody has touched the panel since the timeout was scheduled: if
// the flag has since expired, close it; if a later press refreshed it,
// no-op — a strictly TTL-based version of the boolean-flag pattern
// IsCaptchaPending/ClearCaptchaPending already use, needed here because
// there's no way to cancel an already-scheduled task (see
// shared/scheduler), only to recognize it's now stale.
func (s *Store) SetPanelActive(ctx context.Context, chatID, messageID int64, ttl time.Duration) error {
	key := fmt.Sprintf("panel:active:%d:%d", chatID, messageID)
	_, err := setWithTTLScript.Run(ctx, s.rdb, []string{key}, "1", int(ttl.Seconds())).Result()
	return err
}

// IsPanelActive reports whether the panel at (chatID, messageID) has been
// interacted with more recently than its own idle timeout.
func (s *Store) IsPanelActive(ctx context.Context, chatID, messageID int64) (bool, error) {
	key := fmt.Sprintf("panel:active:%d:%d", chatID, messageID)
	n, err := existsScript.Run(ctx, s.rdb, []string{key}).Int64()
	if err != nil {
		return false, fmt.Errorf("panel active exists script: %w", err)
	}
	return n > 0, nil
}

// ClearPanelActive drops the activity flag when a panel is explicitly
// closed (the Close button, or the auto-close itself) — best-effort
// cleanup so a still-pending panel_timeout task recognizes the message is
// already gone rather than needlessly trying to edit it.
func (s *Store) ClearPanelActive(ctx context.Context, chatID, messageID int64) error {
	key := fmt.Sprintf("panel:active:%d:%d", chatID, messageID)
	_, err := delScript.Run(ctx, s.rdb, []string{key}).Result()
	return err
}

// TryClaimActionIdempotency atomically claims an action idempotency key: the
// first caller within ttl gets claimed=true and should execute the action;
// a redelivered/duplicate ActionRequest with the same key gets claimed=false
// and should be treated as already-handled (ack, no second Telegram call).
func (s *Store) TryClaimActionIdempotency(ctx context.Context, key string, ttl time.Duration) (claimed bool, err error) {
	n, err := setNXWithTTLScript.Run(ctx, s.rdb, []string{fmt.Sprintf("action:idempotency:%s", key)}, "1", int(ttl.Seconds())).Int64()
	if err != nil {
		return false, fmt.Errorf("action idempotency script: %w", err)
	}
	return n == 1, nil
}

// ReleaseActionIdempotency undoes a TryClaimActionIdempotency claim that
// turned out not to correspond to an actual Telegram call (e.g. the group
// was paused, no candidate bot was eligible, or every candidate failed with
// a retryable error) — without this, the claim's TTL would silently make
// the next redelivery look like an already-handled duplicate and get
// Ack'd/dropped instead of actually retried (found 2026-08-15: the root
// cause of intermittently "lost" moderation actions).
func (s *Store) ReleaseActionIdempotency(ctx context.Context, key string) error {
	_, err := delScript.Run(ctx, s.rdb, []string{fmt.Sprintf("action:idempotency:%s", key)}).Result()
	return err
}

// TryClaimBotMessage suppresses identical bot output for a short window.
// fingerprint is a SHA-256 digest produced by action-worker, so neither
// private message text nor an unbounded user-controlled value is stored in
// the Redis key.
func (s *Store) TryClaimBotMessage(ctx context.Context, fingerprint string, ttl time.Duration) (claimed bool, err error) {
	n, err := setNXWithTTLScript.Run(ctx, s.rdb, []string{fmt.Sprintf("botmsg:dedup:%s", fingerprint)}, "1", int(ttl.Seconds())).Int64()
	if err != nil {
		return false, fmt.Errorf("bot message dedup script: %w", err)
	}
	return n == 1, nil
}

// ReleaseBotMessageClaim permits a retry when the Telegram send failed. A
// successful send deliberately leaves the key until its TTL expires.
func (s *Store) ReleaseBotMessageClaim(ctx context.Context, fingerprint string) error {
	_, err := delScript.Run(ctx, s.rdb, []string{fmt.Sprintf("botmsg:dedup:%s", fingerprint)}).Result()
	return err
}

// IsDuplicateUpdate dedups on the raw Telegram (bot_label, update_id) pair —
// an ingestion-level check the dispatcher runs before fanning a raw update
// out into events.*, catching duplicate deliveries (e.g. getUpdates overlap
// on a poller restart) before they cost downstream CPU. This is separate
// from and complements IsDuplicate, which dedups the normalized
// (chat_id, message_id) further downstream.
func (s *Store) IsDuplicateUpdate(ctx context.Context, botLabel string, updateID int64, ttl time.Duration) (bool, error) {
	key := fmt.Sprintf("dedup:update:%s:%d", botLabel, updateID)
	claimed, err := setNXWithTTLScript.Run(ctx, s.rdb, []string{key}, "1", int(ttl.Seconds())).Int64()
	if err != nil {
		return false, fmt.Errorf("dedup update script: %w", err)
	}
	return claimed == 0, nil
}

// IsDuplicateChatAction claims one chat-action event for processing (plan
// 001) — events-manager's redelivery guard. Deliberately its own key
// namespace rather than reusing IsDuplicate's "dedup:msg:" — a chat action
// is keyed by update_id while IsDuplicate is keyed by message_id, and the
// two number spaces overlap, so sharing a namespace could let a message_id
// collide with an update_id in the same group and silently drop a
// legitimate event.
func (s *Store) IsDuplicateChatAction(ctx context.Context, groupID, updateID int64, ttl time.Duration) (bool, error) {
	key := fmt.Sprintf("dedup:chataction:%d:%d", groupID, updateID)
	claimed, err := setNXWithTTLScript.Run(ctx, s.rdb, []string{key}, "1", int(ttl.Seconds())).Int64()
	if err != nil {
		return false, fmt.Errorf("dedup chataction script: %w", err)
	}
	return claimed == 0, nil
}

// ReleaseChatActionClaim drops the claim so a Nak'd event can be retried.
// Without this, the claim written on the failed attempt would make the
// redelivery look like a duplicate and silently skip the retry.
func (s *Store) ReleaseChatActionClaim(ctx context.Context, groupID, updateID int64) error {
	key := fmt.Sprintf("dedup:chataction:%d:%d", groupID, updateID)
	_, err := delScript.Run(ctx, s.rdb, []string{key}).Result()
	return err
}

// ── Self-inflicted restrict marker (mute/join disambiguation) ──────────────
// Telegram reports the exact same (old_status="left"/"kicked",
// new_status="restricted") chat_member transition for two unrelated
// events: a genuine new member landing directly in restricted status (a
// group with restrictive default permissions, or a join-request flow), and
// action-worker muting a user Telegram currently considers not-a-member
// (e.g. banned earlier, then unbanned — unban does not make Telegram treat
// them as "member" again until they actually rejoin). Both look identical
// to dispatcher's classifyMemberChange from the (old, new) pair alone, so
// muting such a user was misclassified as a fresh "join" and triggered the
// group's welcome message (found 2026-08-28: reply-muting an
// already-banned-then-unbanned member fired the welcome flow).
//
// action-worker calls MarkSelfInflictedRestrict immediately before issuing
// the restrictChatMember call for a mute — well before Telegram's resulting
// chat_member update can round-trip back through the gateway — and
// dispatcher's routeChatMember calls ConsumeSelfInflictedRestrictMarker
// (a single atomic get-and-delete) when it sees that exact ambiguous
// transition, so the marker only ever suppresses the one expected event: a
// second, unrelated left/kicked→restricted transition for the same user
// finds no marker and is still treated as a genuine join.
var getDelScript = redis.NewScript(`
	local v = redis.call('GET', KEYS[1])
	if v then
		redis.call('DEL', KEYS[1])
	end
	return v
`)

func selfInflictedRestrictKey(groupID, userID int64) string {
	return fmt.Sprintf("selfrestrict:%d:%d", groupID, userID)
}

// MarkSelfInflictedRestrict records that the next left/kicked→restricted
// chat_member transition for (groupID, userID) was caused by our own mute
// action, not an organic Telegram join. ttl only needs to outlast the
// round trip to Telegram and back through the gateway — a few seconds is
// generous; it is not meant to survive long enough to matter for an
// unrelated later event.
func (s *Store) MarkSelfInflictedRestrict(ctx context.Context, groupID, userID int64, ttl time.Duration) error {
	key := selfInflictedRestrictKey(groupID, userID)
	_, err := setWithTTLScript.Run(ctx, s.rdb, []string{key}, "1", int(ttl.Seconds())).Result()
	return err
}

// ConsumeSelfInflictedRestrictMarker atomically checks for and clears the
// marker left by MarkSelfInflictedRestrict, so it suppresses at most one
// chat_member event. found=false (with no error) means either no marker
// was ever set, or it already expired — the caller must then treat the
// transition as a genuine join.
func (s *Store) ConsumeSelfInflictedRestrictMarker(ctx context.Context, groupID, userID int64) (found bool, err error) {
	key := selfInflictedRestrictKey(groupID, userID)
	v, err := getDelScript.Run(ctx, s.rdb, []string{key}).Text()
	if err != nil {
		if err == redis.Nil {
			return false, nil
		}
		return false, fmt.Errorf("consume self-inflicted restrict marker: %w", err)
	}
	return v != "", nil
}

// ── Cross-group spam ──────────────────────────────────────────────────────────

func (s *Store) RecordCrossGroup(ctx context.Context, userID int64, hash string, groupID int64, ttl time.Duration) (int64, error) {
	key := fmt.Sprintf("spam:cross:%d:%s", userID, hash)
	n, err := recordCrossGroupScript.Run(ctx, s.rdb, []string{key}, int(ttl.Seconds()), groupID).Int64()
	if err != nil {
		return 0, fmt.Errorf("cross-group script: %w", err)
	}
	return n, nil
}

func (s *Store) GetCrossGroupMembers(ctx context.Context, userID int64, hash string) ([]string, error) {
	key := fmt.Sprintf("spam:cross:%d:%s", userID, hash)
	res, err := smembersScript.Run(ctx, s.rdb, []string{key}).Result()
	if err != nil {
		return nil, err
	}
	members, ok := res.([]any)
	if !ok {
		return nil, nil
	}
	out := make([]string, 0, len(members))
	for _, m := range members {
		if str, ok := m.(string); ok {
			out = append(out, str)
		}
	}
	return out, nil
}

// ── Duplicate message (in-group) ────────────────────────────────────────────

// RecordUserGroupHash mirrors RecordCrossGroup but scoped to one group
// instead of every group a user is in — backs پیام تکراری (the same user
// reposting the same text in one group), a distinct signal from
// cross-group spam. Returns how many times this exact hash has been seen
// from this user in this group within ttl, including this call.
func (s *Store) RecordUserGroupHash(ctx context.Context, groupID, userID int64, hash string, ttl time.Duration) (int64, error) {
	key := fmt.Sprintf("dup:group:%d:%d:%s", groupID, userID, hash)
	n, err := incrWithTTLScript.Run(ctx, s.rdb, []string{key}, int(ttl.Seconds())).Int64()
	if err != nil {
		return 0, fmt.Errorf("dup-group script: %w", err)
	}
	return n, nil
}

// ── Flood detection ───────────────────────────────────────────────────────────

func (s *Store) IncrFlood(ctx context.Context, groupID, userID int64, window time.Duration) (int64, error) {
	key := fmt.Sprintf("flood:%d:%d", groupID, userID)
	n, err := incrWithTTLScript.Run(ctx, s.rdb, []string{key}, int(window.Seconds())).Int64()
	if err != nil {
		return 0, fmt.Errorf("flood script: %w", err)
	}
	return n, nil
}

// ── Captcha pending state (phase 3H) ────────────────────────────────────────
// Tracks which (group, user) pairs are currently muted awaiting captcha
// verification — set when the prompt is sent, cleared on verify. The
// scheduled auto-kick task checks this before kicking, so a user who
// verifies in time is never wrongly removed.

func (s *Store) SetCaptchaPending(ctx context.Context, groupID, userID int64, ttl time.Duration) error {
	key := fmt.Sprintf("captcha:pending:%d:%d", groupID, userID)
	_, err := setWithTTLScript.Run(ctx, s.rdb, []string{key}, "1", int(ttl.Seconds())).Result()
	return err
}

func (s *Store) IsCaptchaPending(ctx context.Context, groupID, userID int64) (bool, error) {
	key := fmt.Sprintf("captcha:pending:%d:%d", groupID, userID)
	n, err := existsScript.Run(ctx, s.rdb, []string{key}).Int64()
	return n > 0, err
}

func (s *Store) ClearCaptchaPending(ctx context.Context, groupID, userID int64) error {
	key := fmt.Sprintf("captcha:pending:%d:%d", groupID, userID)
	_, err := delScript.Run(ctx, s.rdb, []string{key}).Result()
	return err
}

// ── Combined join-gate coordination (phase 3H) ──────────────────────────────
// A user can be muted by more than one join-gate at once (captcha +
// forced-join + forced-add) — each gate adds itself here when it mutes and
// removes itself when satisfied; only once the set is empty is it safe to
// actually unmute, so one gate being satisfied can never prematurely free
// a user still failing another. pendingGateTTL is generous (forced-join in
// particular has no timeout of its own — a user could stay muted for a
// long time before joining the required channel).
const pendingGateTTL = 30 * 24 * time.Hour

func (s *Store) AddPendingGate(ctx context.Context, groupID, userID int64, gate string) error {
	key := fmt.Sprintf("joingate:pending:%d:%d", groupID, userID)
	_, err := addPendingGateScript.Run(ctx, s.rdb, []string{key}, gate, int(pendingGateTTL.Seconds())).Result()
	return err
}

// RemovePendingGate removes one satisfied gate and reports whether any
// gates remain — the caller must only unmute when this returns false.
func (s *Store) RemovePendingGate(ctx context.Context, groupID, userID int64, gate string) (anyRemaining bool, err error) {
	key := fmt.Sprintf("joingate:pending:%d:%d", groupID, userID)
	n, err := removePendingGateScript.Run(ctx, s.rdb, []string{key}, gate).Int64()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// ── Captcha challenge state (multi-mode, plan 008 §9.1) ─────────────────────
// digits/math/multi_choice present several inline buttons, each with its own
// opaque token in callback_data — the correct answer never travels in the
// callback itself (plan 008 §9.1: "answer یا secret challenge نباید در
// callback data قابل جعل قرار گیرد"), only a per-token correctness flag kept
// here server-side. SetCaptchaChoice/GetCaptchaChoice reuse the existing
// generic setWithTTLScript/getScript rather than adding new Lua, matching
// this package's own stated Lua-for-single-ops convention (a single hash
// field write per option, not a multi-field pipeline).

func (s *Store) SetCaptchaChoice(ctx context.Context, groupID, userID int64, token string, correct bool, ttl time.Duration) error {
	key := fmt.Sprintf("captcha:choice:%d:%d:%s", groupID, userID, token)
	v := "0"
	if correct {
		v = "1"
	}
	_, err := setWithTTLScript.Run(ctx, s.rdb, []string{key}, v, int(ttl.Seconds())).Result()
	return err
}

// GetCaptchaChoice reports whether token was ever issued for this
// (group, user) challenge and, if so, whether it was the correct one.
func (s *Store) GetCaptchaChoice(ctx context.Context, groupID, userID int64, token string) (correct, found bool, err error) {
	key := fmt.Sprintf("captcha:choice:%d:%d:%s", groupID, userID, token)
	text, err := getScript.Run(ctx, s.rdb, []string{key}).Text()
	if err != nil {
		if err == redis.Nil {
			return false, false, nil
		}
		return false, false, err
	}
	if text == "" {
		return false, false, nil
	}
	return text == "1", true, nil
}

// IncrCaptchaAttempts counts wrong picks for a digits/math/multi_choice
// challenge — the caller kicks once this crosses the group's
// CaptchaMaxAttempts instead of waiting out the full timeout.
func (s *Store) IncrCaptchaAttempts(ctx context.Context, groupID, userID int64, ttl time.Duration) (int64, error) {
	key := fmt.Sprintf("captcha:attempts:%d:%d", groupID, userID)
	n, err := incrWithTTLScript.Run(ctx, s.rdb, []string{key}, int(ttl.Seconds())).Int64()
	if err != nil {
		return 0, fmt.Errorf("captcha-attempts script: %w", err)
	}
	return n, nil
}

// ── Join-request captcha pending state (plan 008 §9.3) ──────────────────────
// Mirrors SetCaptchaPending/IsCaptchaPending/ClearCaptchaPending exactly,
// but keyed for a chat_join_request instead of an already-admitted member —
// the scheduled decline task checks this before declining, so a user who
// verified in time is never wrongly rejected.

func (s *Store) SetJoinRequestPending(ctx context.Context, groupID, userID int64, ttl time.Duration) error {
	key := fmt.Sprintf("joinreq:pending:%d:%d", groupID, userID)
	_, err := setWithTTLScript.Run(ctx, s.rdb, []string{key}, "1", int(ttl.Seconds())).Result()
	return err
}

func (s *Store) IsJoinRequestPending(ctx context.Context, groupID, userID int64) (bool, error) {
	key := fmt.Sprintf("joinreq:pending:%d:%d", groupID, userID)
	n, err := existsScript.Run(ctx, s.rdb, []string{key}).Int64()
	return n > 0, err
}

func (s *Store) ClearJoinRequestPending(ctx context.Context, groupID, userID int64) error {
	key := fmt.Sprintf("joinreq:pending:%d:%d", groupID, userID)
	_, err := delScript.Run(ctx, s.rdb, []string{key}).Result()
	return err
}

// ── Emergency/Under-Attack mode (plan 008 §9.4) ─────────────────────────────
// Runtime "is emergency currently active" state is Redis-only with a plain
// TTL (plan 008 §6.3/§9.4: "Redis runtime TTL + Mongo policy durable") — the
// key's own expiry is the deactivation mechanism; no separate cleanup call
// is needed for the automatic-timeout case, only for /noattack's early exit.

func (s *Store) SetEmergencyActive(ctx context.Context, groupID int64, ttl time.Duration) error {
	key := fmt.Sprintf("emergency:active:%d", groupID)
	_, err := setWithTTLScript.Run(ctx, s.rdb, []string{key}, "1", int(ttl.Seconds())).Result()
	return err
}

// EmergencyStatus reports whether emergency mode is active for groupID and,
// if so, the remaining TTL (via GETEX so the read itself doesn't disturb
// the expiry — a status check must never extend or shorten activation).
func (s *Store) EmergencyStatus(ctx context.Context, groupID int64) (active bool, remaining time.Duration, err error) {
	key := fmt.Sprintf("emergency:active:%d", groupID)
	secs, err := ttlScript.Run(ctx, s.rdb, []string{key}).Int64()
	if err != nil {
		return false, 0, err
	}
	if secs <= 0 {
		return false, 0, nil
	}
	return true, time.Duration(secs) * time.Second, nil
}

func (s *Store) ClearEmergencyActive(ctx context.Context, groupID int64) error {
	key := fmt.Sprintf("emergency:active:%d", groupID)
	_, err := delScript.Run(ctx, s.rdb, []string{key}).Result()
	return err
}

// ── Points cooldown (plan 008 §14.1) ────────────────────────────────────────
// A plain claim-once-per-window key so a spammer can't farm points by
// flooding messages — same setNXWithTTLScript primitive as every other
// dedup/claim helper in this file.

func (s *Store) TryClaimPointsCooldown(ctx context.Context, groupID, userID int64, ttl time.Duration) (bool, error) {
	key := fmt.Sprintf("points:cooldown:%d:%d", groupID, userID)
	ok, err := setNXWithTTLScript.Run(ctx, s.rdb, []string{key}, "1", int(ttl.Seconds())).Bool()
	if err != nil {
		return false, fmt.Errorf("points-cooldown script: %w", err)
	}
	return ok, nil
}

// ── Group pause (429 handling) ────────────────────────────────────────────────

func (s *Store) IsGroupPaused(ctx context.Context, groupID int64) (bool, error) {
	n, err := existsScript.Run(ctx, s.rdb, []string{fmt.Sprintf("group:pause:%d", groupID)}).Int64()
	return n > 0, err
}

func (s *Store) PauseGroup(ctx context.Context, groupID int64, ttl time.Duration) error {
	key := fmt.Sprintf("group:pause:%d", groupID)
	_, err := setWithTTLScript.Run(ctx, s.rdb, []string{key}, "1", int(ttl.Seconds())).Result()
	return err
}

// ── Username → UserID cache ───────────────────────────────────────────────────

func (s *Store) SetUsernameID(ctx context.Context, username string, userID int64) error {
	key := fmt.Sprintf("user:username_to_id:%s", sanitizeKeyComponent(username))
	_, err := setWithTTLScript.Run(ctx, s.rdb, []string{key}, strconv.FormatInt(userID, 10), int((24 * time.Hour).Seconds())).Result()
	return err
}

func (s *Store) GetUsernameID(ctx context.Context, username string) (int64, error) {
	key := fmt.Sprintf("user:username_to_id:%s", sanitizeKeyComponent(username))
	return getScript.Run(ctx, s.rdb, []string{key}).Int64()
}

// ── Chat member status cache (Telegram getChatMember result) ─────────────────
// A short-TTL cache in front of a live Telegram API call — used by /info to
// show a user's real rank (creator/administrator/member) without hitting
// Telegram on every single lookup.

// GetChatMemberRaw/SetChatMemberRaw cache the raw JSON-encoded result of a
// getChatMember call (status + user info) — the caller (command-handler)
// owns the shape, this package just stores bytes.
func (s *Store) GetChatMemberRaw(ctx context.Context, groupID, userID int64) (raw []byte, found bool, err error) {
	key := fmt.Sprintf("chatmember:%d:%d", groupID, userID)
	text, err := getScript.Run(ctx, s.rdb, []string{key}).Text()
	if err == redis.Nil {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return []byte(text), true, nil
}

func (s *Store) SetChatMemberRaw(ctx context.Context, groupID, userID int64, raw []byte, ttl time.Duration) error {
	key := fmt.Sprintf("chatmember:%d:%d", groupID, userID)
	_, err := setWithTTLScript.Run(ctx, s.rdb, []string{key}, raw, int(ttl.Seconds())).Result()
	return err
}

// GetChatPermissionsRaw/SetChatPermissionsRaw cache the raw JSON-encoded
// "permissions" object of a getChat call — same shape as GetChatMemberRaw/
// SetChatMemberRaw just above, keyed by group only (permissions are a
// group-wide default, not per-member). Fronts «اختیارات گروه»'s panel
// screen (command-handler), which used to have no way to populate itself
// short of action-worker's chat_status_sweep — disabled by default — ever
// reaching that group; a live getChat call on every screen open is
// avoidable Telegram traffic the same way GetChatMemberRaw's cache already
// avoids it for /info.
func (s *Store) GetChatPermissionsRaw(ctx context.Context, groupID int64) (raw []byte, found bool, err error) {
	key := fmt.Sprintf("chatpermissions:%d", groupID)
	text, err := getScript.Run(ctx, s.rdb, []string{key}).Text()
	if err == redis.Nil {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return []byte(text), true, nil
}

func (s *Store) SetChatPermissionsRaw(ctx context.Context, groupID int64, raw []byte, ttl time.Duration) error {
	key := fmt.Sprintf("chatpermissions:%d", groupID)
	_, err := setWithTTLScript.Run(ctx, s.rdb, []string{key}, raw, int(ttl.Seconds())).Result()
	return err
}

// GetUserBio/SetUserBio cache a Telegram user's profile bio, which is
// the ONLY way to obtain it: Telegram never includes bio in an update, so
// it costs a getChat call per user. Cached aggressively and keyed by user
// (not by group) because a bio is a property of the person — one fetch
// serves every group they turn up in. Found empty is indistinguishable
// from not cached on purpose: a user with no bio is the common case and
// re-fetching them occasionally is cheaper than a second key to record
// the absence.
func (s *Store) GetUserBio(ctx context.Context, userID int64) (bio string, found bool, err error) {
	key := fmt.Sprintf("userbio:%d", userID)
	text, err := getScript.Run(ctx, s.rdb, []string{key}).Text()
	if err == redis.Nil {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return text, true, nil
}

func (s *Store) SetUserBio(ctx context.Context, userID int64, bio string, ttl time.Duration) error {
	key := fmt.Sprintf("userbio:%d", userID)
	_, err := setWithTTLScript.Run(ctx, s.rdb, []string{key}, bio, int(ttl.Seconds())).Result()
	return err
}

// ── Daily message count + leaderboard (for /info's "پیام‌های امروز" and
// "رتبه در تعداد پیام") ────────────────────────────────────────────────────
// One sorted set per (group, day) — score is message count, so both a
// user's own count and their rank among the group's senders that day are
// O(log N) lookups. day is the caller's chosen key, e.g. "2026-07-27" —
// keeping date formatting out of this package.

func dailyMessageCountKey(groupID int64, day string) string {
	return fmt.Sprintf("msgcount:%d:%s", groupID, day)
}

// IncrMessageCount increments a user's message count for (groupID, day) and
// (re)sets the key's TTL — called on every text message dispatcher routes.
func (s *Store) IncrMessageCount(ctx context.Context, groupID, userID int64, day string, ttl time.Duration) error {
	key := dailyMessageCountKey(groupID, day)
	_, err := incrMessageCountScript.Run(ctx, s.rdb, []string{key}, int(ttl.Seconds()), strconv.FormatInt(userID, 10)).Result()
	return err
}

// GetMessageRank returns a user's message count and 1-based rank (1 = most
// messages) for (groupID, day). found is false when the user sent nothing
// that day.
func (s *Store) GetMessageRank(ctx context.Context, groupID, userID int64, day string) (count, rank int64, found bool, err error) {
	key := dailyMessageCountKey(groupID, day)
	member := strconv.FormatInt(userID, 10)

	res, err := getMessageRankScript.Run(ctx, s.rdb, []string{key}, member).Result()
	if err != nil {
		return 0, 0, false, err
	}
	// The script returns `false` (nil to the Go client) when the member
	// has no score yet, or a two-element {score, rank} array otherwise.
	pair, ok := res.([]any)
	if !ok || len(pair) != 2 {
		return 0, 0, false, nil
	}
	scoreStr, _ := pair[0].(string)
	score, err := strconv.ParseFloat(scoreStr, 64)
	if err != nil {
		return 0, 0, false, fmt.Errorf("message rank: parse score %q: %w", scoreStr, err)
	}
	rev, _ := pair[1].(int64)

	// ZRevRank is 0-based (0 = highest score) — +1 for a human-readable rank.
	return int64(score), rev + 1, true, nil
}

// ── Proactive market cache ────────────────────────────────────────────────────

func (s *Store) SetMarketPrice(ctx context.Context, symbol string, price string, ttl time.Duration) error {
	key := fmt.Sprintf("market:price:%s", symbol)
	_, err := setWithTTLScript.Run(ctx, s.rdb, []string{key}, price, int(ttl.Seconds())).Result()
	return err
}

func (s *Store) GetMarketPrice(ctx context.Context, symbol string) (string, error) {
	key := fmt.Sprintf("market:price:%s", symbol)
	return getScript.Run(ctx, s.rdb, []string{key}).Text()
}

// ── Raid detection: join counter ─────────────────────────────────────────────

func (s *Store) IncrJoin(ctx context.Context, groupID int64, window time.Duration) (int64, error) {
	key := fmt.Sprintf("raid:joins:%d", groupID)
	return incrWithTTLScript.Run(ctx, s.rdb, []string{key}, int(window.Seconds())).Int64()
}

// IncrNameBase counts joins sharing the same normalized "name base" in a
// group within window (prog.md §6.6's similar-username/profile pattern
// signal) — e.g. "user123" and "user456" both base to "user", a common
// raid-bot naming pattern (shared prefix, varying numeric suffix).
func (s *Store) IncrNameBase(ctx context.Context, groupID int64, base string, window time.Duration) (int64, error) {
	key := fmt.Sprintf("raid:namebase:%d:%s", groupID, sanitizeKeyComponent(base))
	return incrWithTTLScript.Run(ctx, s.rdb, []string{key}, int(window.Seconds())).Int64()
}

// ── Per-group settings cache ──────────────────────────────────────────────────
// A group's settings are stored as one JSON blob per group, with a sliding
// TTL: GetRaw refreshes the TTL on every hit (via GETEX), so a group that
// keeps getting messages stays cached, and one that goes quiet naturally
// falls out — at thousands of groups this keeps Redis memory proportional to
// *active* groups, not the total group count. shared/groupsettings owns the
// JSON shape; this package only knows bytes in, bytes out, TTL semantics.

func groupSettingsKey(groupID int64) string {
	return fmt.Sprintf("group:settings:%d", groupID)
}

// GetRawGroupSettings returns the cached JSON blob for a group, refreshing
// its TTL on this read (found=false, no error, on a cache miss).
func (s *Store) GetRawGroupSettings(ctx context.Context, groupID int64, ttl time.Duration) (data []byte, found bool, err error) {
	text, err := getExWithTTLScript.Run(ctx, s.rdb, []string{groupSettingsKey(groupID)}, int(ttl.Seconds())).Text()
	if err == redis.Nil {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return []byte(text), true, nil
}

// SetRawGroupSettings populates the cache for a group with a fresh TTL —
// called after a Postgres read-through (cache miss) or immediately after an
// admin changes a setting (so the new value is visible without waiting for
// the old entry to expire).
func (s *Store) SetRawGroupSettings(ctx context.Context, groupID int64, data []byte, ttl time.Duration) error {
	_, err := setWithTTLScript.Run(ctx, s.rdb, []string{groupSettingsKey(groupID)}, data, int(ttl.Seconds())).Result()
	return err
}

// ── Global blacklist cache (per-user result, TTL + write-invalidated) ──────
// events-manager's join handler used to call pgstore.IsBlacklisted on
// every single join with no caching at all. Originally shipped TTL-only
// ("no explicit invalidation call site exists anywhere in this codebase
// yet... blacklist rows are written by hand today") — no longer true as of
// the 2026-08-28 global-ban/unban work, which gave AddToBlacklist its
// first real callers and added RemoveFromBlacklist for /globalunban. See
// ClearBlacklistCache below, called from both directions of that change.

func blacklistKey(userID int64) string {
	return fmt.Sprintf("blacklist:%d", userID)
}

func (s *Store) GetBlacklistCache(ctx context.Context, userID int64) (blacklisted bool, found bool, err error) {
	v, err := getScript.Run(ctx, s.rdb, []string{blacklistKey(userID)}).Text()
	if err == redis.Nil {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	return v == "1", true, nil
}

func (s *Store) SetBlacklistCache(ctx context.Context, userID int64, blacklisted bool, ttl time.Duration) error {
	v := "0"
	if blacklisted {
		v = "1"
	}
	_, err := setWithTTLScript.Run(ctx, s.rdb, []string{blacklistKey(userID)}, v, int(ttl.Seconds())).Result()
	return err
}

// ── Dispatcher bot-group-permissions cache (short-TTL burst smoothing) ────────
// services/dispatcher's isRegisteredBot (backs BlockGuestBot enforcement)
// used to call pgstore.GetBotGroupPermissions with no cache at all; a
// worker-pool burst of guest-bot messages in one group turned into N
// *simultaneous* uncached Postgres round trips instead of N sequential
// ones. Converted 2026-09-07 from an in-process map (a cross-instance-state
// violation — this fleet runs multiple horizontally-scaled dispatcher
// instances) to this Redis-backed cache. A fixed TTL per write (not a
// sliding GETEX like GetRawGroupSettings/SetRawGroupSettings above) — this
// is a short "smooth over one burst" window, not a long-lived
// activity-retention cache, so refreshing it on every hit would have no
// benefit and would just make a permission change take longer to become
// visible under sustained traffic.

func botGroupPermsCacheKey(groupID int64) string {
	return fmt.Sprintf("dispatcher:botperms:%d", groupID)
}

// GetBotGroupPermsCache returns the cached permission list for a group
// (found=false, no error, on a cache miss — including a value that never
// existed and one that has since expired; go-redis reports both as
// redis.Nil, and this cache never needs to tell them apart).
func (s *Store) GetBotGroupPermsCache(ctx context.Context, groupID int64) (perms []pgstore.BotGroupPermission, found bool, err error) {
	text, err := getScript.Run(ctx, s.rdb, []string{botGroupPermsCacheKey(groupID)}).Text()
	if err == redis.Nil {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if err := json.Unmarshal([]byte(text), &perms); err != nil {
		return nil, false, err
	}
	return perms, true, nil
}

// SetBotGroupPermsCache populates the cache for a group with a fresh
// fixed-window TTL, JSON-marshaled the same way groupsettings.Store
// marshals its own Redis-cached snapshot.
func (s *Store) SetBotGroupPermsCache(ctx context.Context, groupID int64, perms []pgstore.BotGroupPermission, ttl time.Duration) error {
	data, err := json.Marshal(perms)
	if err != nil {
		return err
	}
	_, err = setWithTTLScript.Run(ctx, s.rdb, []string{botGroupPermsCacheKey(groupID)}, data, int(ttl.Seconds())).Result()
	return err
}

// ClearBlacklistCache invalidates the cached blacklist result for a user —
// write-invalidation for both directions of a change to pgstore's blacklist
// table (AddToBlacklist and the new RemoveFromBlacklist), matching this
// file's own ClearPanelActive/ClearCaptchaPending/ClearEmergencyActive
// naming convention for "drop a cached value on write" helpers. Deleting
// the key (rather than overwriting it with the new known value) is
// deliberate: the very next GetBlacklistCache call simply misses and falls
// through to a fresh pgstore.IsBlacklisted read, so this can't drift from
// whatever AddToBlacklist/RemoveFromBlacklist actually persisted even if a
// caller passed the "wrong" boolean here.
//
// Before this existed, this cache was documented as deliberately
// TTL-only "since there's no live write path to hook a Clear into yet" —
// no longer true as of the 2026-08-28 global-ban/unban work: AddToBlacklist
// gained its first real callers (handleGlobalBanCommand,
// executeGlobalBan) and RemoveFromBlacklist now exists for
// handleGlobalUnbanCommand. Without this, a freshly-banned user could keep
// reading as "not banned" — or a freshly-unbanned user keep reading as
// "banned" — from a stale cache entry for up to blacklistCacheTTL (30
// minutes) after the Postgres row already changed.
func (s *Store) ClearBlacklistCache(ctx context.Context, userID int64) error {
	_, err := delScript.Run(ctx, s.rdb, []string{blacklistKey(userID)}).Result()
	return err
}
