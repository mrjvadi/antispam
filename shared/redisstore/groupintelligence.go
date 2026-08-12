// Package redisstore: Group Intelligence's Redis/Lua foundation (plan 011
// §8, child plans 053 and 056). This file now implements all three atomic
// scripts §8.3 specifies: observeEventScript (per-event dedup/active-
// refresh/cap/aggregate, plan 053), claimAnalysisScript (AI-trigger lease +
// per-group budget) and completeAnalysisScript (result commit) — both
// added by plan 056, along with FailAnalysisScript, one script beyond
// §8.3's own explicit list. §8.3 only names a completion path; a pending
// lease that never resolves (a crashed worker, a failed downstream AI
// call) needs some way to release its budget slot, and waiting out
// PendingTTL for every *known* failure (as opposed to an unrecoverable
// crash) is wasted capacity for no reason — see plan 056's "Scope
// boundaries" section for the full reasoning and the two-key extension to
// §8.1's keyspace (gi:budget:*) this sub-step required.
//
// Plan 060 (Phase C item 4) additively extended observeEventScript itself:
// media-mix / reply-command-forward-flag counters and an hour-of-week
// activity histogram (gi:hourbucket:{group_id}), plus a read-only
// groupintelligence_reads.go for snapshotting them back out. See that
// script's own doc comment for the exact backward-compatibility argument
// (every new KEYS/ARGV slot is additive; an old caller that never sets the
// new GIObserveEventInput fields gets byte-identical behavior to before
// this extension).
//
// This is foundation-first, same as shared/groupintel.ExtractFeatures
// (plan 049): pure Redis/Lua/Go, and NOT §7.4's own trigger-decision logic
// (budget/coverage/circuit/queue-lag policy checks, min-interval-between-
// analyses judgment) — that logic belongs to a future consumer sitting
// above the primitives this file provides; this file only offers "try to
// claim the right to run one analysis right now," "record that a claimed
// analysis finished (or didn't)," and (as of plan 060) "record/read back
// one observed event's local aggregate." Group Intelligence is explicitly
// noncritical (§8.4) — a caller must always be able to log-and-continue on
// any error this file returns, never block or fail a moderation/action
// path on it. `services/group-intelligence` (plan 060) is this file's
// first real call site, for GIObserveEvent/GIBucketSnapshot/GIHourBuckets/
// GIContributorCount; ClaimAnalysis/CompleteAnalysis/FailAnalysis remain
// uncalled — that's a future AI-trigger-decision consumer's job (§7.4).
package redisstore

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// ── keyspace (plan 011 §8.1) ────────────────────────────────────────────────
//
// gi:active:{group_id}                              TTL activeTTL
// gi:dedup:{group_id}:{event_id}                     TTL dedupTTL
// gi:bucket:{group_id}:{window_bucket}               hash, TTL bucketTTL
// gi:contributors:{group_id}:{window_bucket}         set, TTL bucketTTL
// gi:usercap:{group_id}:{window_bucket}:{uid_hash}   TTL usercapTTL
// gi:hourbucket:{group_id}                           hash, TTL bucketTTL
//
// gi:hourbucket:{group_id} is plan 060's own additive extension (§18 Phase
// C item 4's "activity buckets"): a per-group histogram keyed by
// shared/groupintel.ExtractHourOfWeek's [0,167] output, refreshed
// (EXPIRE'd, same as gi:bucket/gi:contributors) on every accepted
// *created* event. It is deliberately NOT scoped by window_bucket like its
// siblings — a per-window hour histogram would almost always be a single
// data point, useless as a "when is this group active" signal — but it is
// still TTL-bound like everything else in this file (§8.4: "no local
// in-memory aggregate is a permanent source of truth"): a group that goes
// fully silent for longer than bucketTTL loses its accumulated hour
// histogram along with everything else, which is the intended trade-off
// for staying noncritical hot state rather than durable storage.
//
// Every key this file touches is hot/derived state, never a source of
// truth for anything durable: gi:active is purely "is this group in the
// currently-active worker set" membership (§8.2) — it must never be read
// as, or cause deletion of, settings/ban-list/durable-profile data, and it
// is refreshed (not just set) on every accepted event. gi:dedup is the
// exactly-once guard for event replay. gi:bucket/gi:contributors/gi:usercap
// are all scoped by window_bucket, so they age out with the window itself
// rather than needing manual cleanup.
//
// Cluster hash tag note (§8.3): every key above is prefixed by group_id
// (including gi:dedup, which additionally scopes by group even though
// event_id is already expected to be globally unique — cheap, and it means
// all five keys touched by one observeEventScript invocation share the
// same {group_id} segment). If this deployment ever moves to Redis
// Cluster, wrapping that segment in braces (e.g. "gi:{123}:active") is
// enough to land all of one group's keys in the same slot; no such wiring
// exists yet since this is a single-instance deployment, so the segment is
// left as a plain (unbraced) integer for now.

func giActiveKey(groupID int64) string {
	return fmt.Sprintf("gi:active:%d", groupID)
}

// giDedupKey scopes by group_id even though event_id is already expected
// to be globally unique on its own — see the cluster hash-tag note above.
// eventID is caller-supplied (an internal event identifier, not raw
// Telegram content) but is still run through sanitizeKeyComponent since
// nothing in this file controls its length or character set.
func giDedupKey(groupID int64, eventID string) string {
	return fmt.Sprintf("gi:dedup:%d:%s", groupID, sanitizeKeyComponent(eventID))
}

func giBucketKey(groupID int64, windowBucket string) string {
	return fmt.Sprintf("gi:bucket:%d:%s", groupID, sanitizeKeyComponent(windowBucket))
}

func giContributorsKey(groupID int64, windowBucket string) string {
	return fmt.Sprintf("gi:contributors:%d:%s", groupID, sanitizeKeyComponent(windowBucket))
}

// giUsercapKey's uid_hash component is deliberately NOT passed through
// sanitizeKeyComponent: it is always this file's own uidHash() output — a
// fixed-length (64 hex chars) HMAC-SHA256 digest that can never be
// over-length or contain a key delimiter, so sanitizing it would only add
// a pointless extra hash step.
func giUsercapKey(groupID int64, windowBucket, uidHash string) string {
	return fmt.Sprintf("gi:usercap:%d:%s:%s", groupID, sanitizeKeyComponent(windowBucket), uidHash)
}

// giHourBucketKey — see this file's keyspace comment above for why this is
// group-scoped only, not window_bucket-scoped like its siblings.
func giHourBucketKey(groupID int64) string {
	return fmt.Sprintf("gi:hourbucket:%d", groupID)
}

// uidHash returns an HMAC-SHA256 digest of the raw Telegram user id, hex
// encoded — mirrors shared/inputguard.Text.Fingerprint's exact
// construction (same primitive, same encoding) rather than inventing a
// different one, per plan 011 §8.1's explicit requirement that uid_hash
// never be the raw numeric ID embedded visibly in a Redis key. key should
// be a rotating, non-exported secret sourced from a Secret, never logged or
// placed in a config map; as with Fingerprint, the caller is responsible
// for tracking which key version produced a given digest if correlation
// across a key rotation is ever needed — this function only ever sees one
// key at a time.
func uidHash(userID int64, key []byte) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(strconv.FormatInt(userID, 10)))
	return hex.EncodeToString(mac.Sum(nil))
}

// GIObserveStatus is observeEventScript's outcome for a single event.
type GIObserveStatus string

const (
	// GIObserveAccepted: first delivery of this event, under the user's
	// per-window cap — active TTL refreshed, aggregate bucket and
	// contributor set both updated.
	GIObserveAccepted GIObserveStatus = "accepted"
	// GIObserveDuplicate: this event_id was already processed for this
	// group (dedup key already present) — a pure no-op replay, nothing
	// else in this script ran.
	GIObserveDuplicate GIObserveStatus = "duplicate"
	// GIObserveCapped: first delivery, but this user already hit
	// perUserCap contributions for this window — active TTL was still
	// refreshed (the group itself is genuinely active), but the aggregate
	// bucket and contributor set were NOT updated, so one user can't
	// dominate a window's signal.
	GIObserveCapped GIObserveStatus = "capped"
)

// GIObserveResult is observeEventScript's decoded reply. MessageCount and
// ContributorCount are read back from the same atomic script call (never a
// separate round trip, so they can't observe a concurrent script
// invocation's half-applied state) and reflect the window's aggregate
// state AFTER this call — for a duplicate/capped event, that means the
// state as it already stood, not incremented by this call.
//
// This is deliberately NOT a general "trigger facts" object: §7.4's full
// trigger-decision logic (budget, coverage, circuit, queue lag, min
// interval — see plan 011 §7.4/§8.3) belongs to claimAnalysisScript, which
// is out of scope for this pass. MessageCount/ContributorCount are just
// what naturally falls out of the counters this script already touches;
// they let a caller do cheap threshold checks (e.g. "is this window even
// worth considering yet") without guessing at logic this script doesn't
// own.
type GIObserveResult struct {
	Status           GIObserveStatus
	MessageCount     int64
	ContributorCount int64
}

// GIObserveEventInput bundles observeEventScript's parameters. A struct
// rather than ten-plus positional arguments of the same few types
// (int64/time.Duration repeated five times over) — positional would be an
// easy transposition hazard at every call site (e.g. swapping dedupTTL and
// usercapTTL compiles silently) for very little benefit at a single call
// site each.
type GIObserveEventInput struct {
	GroupID      int64
	EventID      string
	UserID       int64
	HMACKey      []byte
	WindowBucket string

	// DedupTTL should be >= the event-replay horizon (§8.1).
	DedupTTL time.Duration
	// ActiveTTL is the "hot active group" membership window — §8.2's 10m,
	// or whatever the caller configures.
	ActiveTTL time.Duration
	// BucketTTL bounds both the aggregate hash and the contributor set for
	// this window_bucket; both should outlive the window itself by a
	// margin, never be unbounded.
	BucketTTL time.Duration
	// UsercapTTL bounds the per-user counter for this window_bucket.
	UsercapTTL time.Duration
	// PerUserCap is the max accepted contributions one user may make to a
	// single window before further events from them are capped.
	PerUserCap int64

	// ── plan 060 additive extension (§18 Phase C item 4) — all optional ──
	//
	// ObservationKind distinguishes a brand-new message ("created", or the
	// empty string for a caller that predates this extension) from a
	// subsequent edit of an already-observed message ("edited") — plan 011
	// §6.1's own rule: an edit must advance edit_count only, never
	// message_count/contributors/media-mix/flag-counters/hour-of-week
	// again (those already counted once at creation). Any value other than
	// the literal string "edited" takes the created path, so a caller that
	// never sets this field behaves byte-for-byte as before this
	// extension (plan 053's own pre-existing tests never set it).
	ObservationKind string
	// MessageKind, ReplyToMessage, IsCommand, IsForwarded, IsInlineBot
	// mirror models.MessageObservedEvent's own fields of the same name.
	// All optional: an empty MessageKind skips the per-kind media-mix
	// counter, and a false flag skips its own counter — a caller that
	// never sets any of these touches none of the new gi:bucket fields.
	MessageKind    string
	ReplyToMessage bool
	IsCommand      bool
	IsForwarded    bool
	IsInlineBot    bool
	// HourOfWeek is shared/groupintel.ExtractHourOfWeek's own [0,167]
	// output for this event's OccurredAt. Always incremented on the
	// created path — 0 is itself a valid hour bucket, not a sentinel for
	// "unset" — so a caller that never sets this simply always increments
	// hour 0's counter in gi:hourbucket:{group_id}; harmless, and never
	// asserted on by any pre-existing test.
	HourOfWeek int
}

// validate rejects an obviously malformed input before it ever reaches
// Redis (plan 011 §8.3's "argument sizes are validated") — cheaper than a
// round trip, and it means a caller bug shows up as a clear Go error
// instead of a Lua-side type error.
func (in GIObserveEventInput) validate() error {
	if in.GroupID == 0 {
		return fmt.Errorf("group id is required")
	}
	if in.EventID == "" {
		return fmt.Errorf("event id is required")
	}
	if in.UserID == 0 {
		return fmt.Errorf("user id is required")
	}
	if len(in.HMACKey) == 0 {
		return fmt.Errorf("hmac key is required")
	}
	if in.WindowBucket == "" {
		return fmt.Errorf("window bucket is required")
	}
	if in.DedupTTL <= 0 || in.ActiveTTL <= 0 || in.BucketTTL <= 0 || in.UsercapTTL <= 0 {
		return fmt.Errorf("all TTLs must be positive")
	}
	if in.PerUserCap <= 0 {
		return fmt.Errorf("per-user cap must be positive")
	}
	if in.HourOfWeek < 0 || in.HourOfWeek > 167 {
		return fmt.Errorf("hour of week must be in [0, 167]")
	}
	return nil
}

// boolArg renders a Go bool as the "1"/"0" string observeEventScript's Lua
// side compares against — mirrors visibilityBoolArg's identical convention
// in botregistry.go rather than inventing a second one.
func boolArg(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// observeEventScript is plan 011 §8.3's observeEventScript, minus the
// bounded-sample-reservoir step, additively extended by plan 060 (§18
// Phase C item 4) with media-mix / reply-command-forward-flag counters and
// an hour-of-week activity histogram. The bounded-sample-reservoir step
// ("update bounded sample only when eligible") is still deliberately NOT
// implemented here: §7.3's stratified reservoir sampling is a separable,
// nontrivial design of its own (what makes a sample "eligible," how
// eviction is stratified) and doesn't belong bolted onto this script as a
// guess. See the child plan's "Scope boundaries" section —
// gi:sample:{group_id}:{window_bucket} is left entirely untouched by this
// script for now.
//
// KEYS[1] = dedup key
// KEYS[2] = active key
// KEYS[3] = bucket key (hash)
// KEYS[4] = contributors key (set)
// KEYS[5] = usercap key
// KEYS[6] = hourbucket key (hash) — plan 060
// ARGV[1] = dedup TTL seconds
// ARGV[2] = active TTL seconds
// ARGV[3] = bucket TTL seconds (shared by bucket hash + contributors set +
//
//	hourbucket hash)
//
// ARGV[4] = usercap TTL seconds
// ARGV[5] = per-user cap (integer, as a string)
// ARGV[6] = uid_hash
// ARGV[7] = observation_kind ("created"/"edited"/"") — plan 060
// ARGV[8] = message_kind (may be "") — plan 060
// ARGV[9] = reply_to_message ("1"/"0") — plan 060
// ARGV[10] = is_command ("1"/"0") — plan 060
// ARGV[11] = is_forwarded ("1"/"0") — plan 060
// ARGV[12] = is_inline_bot ("1"/"0") — plan 060
// ARGV[13] = hour_of_week (0-167, as a string) — plan 060
//
// Exactly-once is enforced first and short-circuits everything else: once
// an event_id has been fully processed, a replay of that same event_id
// must be a pure no-op, not a partial re-application of some of those
// effects. An "edited" observation_kind takes its own short branch right
// after that (plan 011 §6.1: an edit only ever advances edit_count, never
// message_count/contributors/media-mix/flag-counters/hour-of-week —
// those already counted once when the message was first created); every
// other observation_kind value, INCLUDING THE EMPTY STRING a pre-plan-060
// caller always sends, takes the exact same "created" path this script
// already ran before this extension — this is what makes the extension
// additive rather than a breaking change to plan 053's own behavior.
var observeEventScript = redis.NewScript(`
	local dedupKey = KEYS[1]
	local activeKey = KEYS[2]
	local bucketKey = KEYS[3]
	local contributorsKey = KEYS[4]
	local usercapKey = KEYS[5]
	local hourbucketKey = KEYS[6]

	local dedupTTL = tonumber(ARGV[1])
	local activeTTL = tonumber(ARGV[2])
	local bucketTTL = tonumber(ARGV[3])
	local usercapTTL = tonumber(ARGV[4])
	local perUserCap = tonumber(ARGV[5])
	local uidHashArg = ARGV[6]
	local observationKindArg = ARGV[7]
	local messageKindArg = ARGV[8]
	local replyArg = ARGV[9]
	local commandArg = ARGV[10]
	local forwardedArg = ARGV[11]
	local inlineBotArg = ARGV[12]
	local hourOfWeekArg = ARGV[13]

	local firstSeen = redis.call('SET', dedupKey, '1', 'NX', 'EX', dedupTTL)
	if not firstSeen then
		local existingCount = redis.call('HGET', bucketKey, 'message_count') or '0'
		local existingContrib = redis.call('SCARD', contributorsKey)
		return {'duplicate', existingCount, existingContrib}
	end

	-- Hot "is this group currently active" membership only (plan 011 §8.2)
	-- — never read as, and never causes deletion of, durable settings/
	-- ban-list/profile data. Refreshed for BOTH created and edited events
	-- — an edit is still evidence the group is active — before either
	-- branch below.
	redis.call('SET', activeKey, '1', 'EX', activeTTL)

	if observationKindArg == 'edited' then
		-- §6.1: edit_count only, never message_count/contributors/
		-- media-mix/flag-counters/hour-of-week again, and no per-user cap
		-- accounting either (the cap bounds a user's contribution to the
		-- aggregate *signal*, which an edit of an already-counted message
		-- doesn't add to).
		redis.call('HINCRBY', bucketKey, 'edit_count', 1)
		redis.call('EXPIRE', bucketKey, bucketTTL)
		local existingCount = redis.call('HGET', bucketKey, 'message_count') or '0'
		local existingContrib = redis.call('SCARD', contributorsKey)
		return {'accepted', existingCount, existingContrib}
	end

	-- Created path (or observation_kind not supplied — pre-plan-060
	-- caller compatibility): per-user cap; window_bucket is already
	-- embedded in usercapKey, so this counter resets itself every window
	-- with no manual cleanup.
	local userCount = redis.call('INCR', usercapKey)
	if userCount == 1 then
		redis.call('EXPIRE', usercapKey, usercapTTL)
	end

	if userCount > perUserCap then
		local existingCount = redis.call('HGET', bucketKey, 'message_count') or '0'
		local existingContrib = redis.call('SCARD', contributorsKey)
		return {'capped', existingCount, existingContrib}
	end

	-- HINCRBY does not reset a hash's own TTL, so EXPIRE is re-applied on
	-- every accepted event; otherwise a bucket that was created once and
	-- then only ever HINCRBY'd again could end up with no TTL at all.
	local messageCount = redis.call('HINCRBY', bucketKey, 'message_count', 1)
	if messageKindArg ~= '' then
		redis.call('HINCRBY', bucketKey, 'kind:' .. messageKindArg, 1)
	end
	if replyArg == '1' then
		redis.call('HINCRBY', bucketKey, 'reply_count', 1)
	end
	if commandArg == '1' then
		redis.call('HINCRBY', bucketKey, 'command_count', 1)
	end
	if forwardedArg == '1' then
		redis.call('HINCRBY', bucketKey, 'forwarded_count', 1)
	end
	if inlineBotArg == '1' then
		redis.call('HINCRBY', bucketKey, 'inline_bot_count', 1)
	end
	redis.call('EXPIRE', bucketKey, bucketTTL)

	redis.call('SADD', contributorsKey, uidHashArg)
	redis.call('EXPIRE', contributorsKey, bucketTTL)
	local contributorCount = redis.call('SCARD', contributorsKey)

	redis.call('HINCRBY', hourbucketKey, hourOfWeekArg, 1)
	redis.call('EXPIRE', hourbucketKey, bucketTTL)

	-- Bounded sample reservoir update is intentionally NOT done here —
	-- deferred, see this script's own doc comment above.

	return {'accepted', tostring(messageCount), contributorCount}
`)

// GIObserveEvent records one observed Group Intelligence event atomically:
// exactly-once dedup, active-membership refresh, per-user cap enforcement,
// and aggregate bucket/contributor accounting — everything §8.3's
// observeEventScript specifies except the bounded sample reservoir (see
// that script's doc comment). Group Intelligence is explicitly noncritical
// (§8.4): every error this returns is meant to be logged and the caller's
// moderation/action path continued, never blocked on it.
func (s *Store) GIObserveEvent(ctx context.Context, in GIObserveEventInput) (GIObserveResult, error) {
	if err := in.validate(); err != nil {
		return GIObserveResult{}, fmt.Errorf("gi observe event: invalid input: %w", err)
	}

	uh := uidHash(in.UserID, in.HMACKey)
	keys := []string{
		giDedupKey(in.GroupID, in.EventID),
		giActiveKey(in.GroupID),
		giBucketKey(in.GroupID, in.WindowBucket),
		giContributorsKey(in.GroupID, in.WindowBucket),
		giUsercapKey(in.GroupID, in.WindowBucket, uh),
		giHourBucketKey(in.GroupID),
	}
	argv := []any{
		int64(in.DedupTTL / time.Second),
		int64(in.ActiveTTL / time.Second),
		int64(in.BucketTTL / time.Second),
		int64(in.UsercapTTL / time.Second),
		in.PerUserCap,
		uh,
		in.ObservationKind,
		in.MessageKind,
		boolArg(in.ReplyToMessage),
		boolArg(in.IsCommand),
		boolArg(in.IsForwarded),
		boolArg(in.IsInlineBot),
		strconv.Itoa(in.HourOfWeek),
	}

	res, err := observeEventScript.Run(ctx, s.rdb, keys, argv...).Result()
	if err != nil {
		return GIObserveResult{}, fmt.Errorf("gi observe event script: %w", err)
	}

	return parseGIObserveReply(res)
}

// parseGIObserveReply decodes observeEventScript's {status, message_count,
// contributor_count} reply. message_count comes back as a Lua string
// (tostring'd on the script side so the 'or "0"' fallback and the
// HINCRBY'd number share one type) while contributor_count comes back as a
// native Redis integer reply (a plain SCARD) — both are accepted here
// regardless of which concrete Go type go-redis decoded them to, rather
// than assuming one and erroring out on a client-library version
// difference.
func parseGIObserveReply(res any) (GIObserveResult, error) {
	arr, ok := res.([]any)
	if !ok || len(arr) != 3 {
		return GIObserveResult{}, fmt.Errorf("gi observe event script: unexpected reply shape %#v", res)
	}

	statusStr, ok := arr[0].(string)
	if !ok {
		return GIObserveResult{}, fmt.Errorf("gi observe event script: non-string status %#v", arr[0])
	}
	var status GIObserveStatus
	switch GIObserveStatus(statusStr) {
	case GIObserveAccepted, GIObserveDuplicate, GIObserveCapped:
		status = GIObserveStatus(statusStr)
	default:
		return GIObserveResult{}, fmt.Errorf("gi observe event script: unknown status %q", statusStr)
	}

	messageCount, err := giReplyInt(arr[1])
	if err != nil {
		return GIObserveResult{}, fmt.Errorf("gi observe event script: message count: %w", err)
	}
	contributorCount, err := giReplyInt(arr[2])
	if err != nil {
		return GIObserveResult{}, fmt.Errorf("gi observe event script: contributor count: %w", err)
	}

	return GIObserveResult{
		Status:           status,
		MessageCount:     messageCount,
		ContributorCount: contributorCount,
	}, nil
}

func giReplyInt(v any) (int64, error) {
	switch t := v.(type) {
	case int64:
		return t, nil
	case string:
		n, err := strconv.ParseInt(t, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("not an integer: %q", t)
		}
		return n, nil
	default:
		return 0, fmt.Errorf("unexpected type %T", v)
	}
}

// ── analysis attempt keyspace (plan 011 §8.1, extended by plan 056) ────────
//
// gi:analysis:{analysis_id}              hash: status/version/[result_ref/
//
//	result_version], TTL
//
// gi:budget:{group_id}:{period_bucket}   INCR counter, TTL
//
// gi:analysis:{analysis_id} is exactly §8.1's own line — analysis_id is not
// generated by this file (it's a future consumer's job, e.g. deriving it
// from group_id+window_bucket+an attempt counter so a retry after a
// failure naturally mints a new id rather than reusing a resolved one).
// This file's job is purely: is this id already pending/completed/failed
// (reject if so — an id is meant to resolve exactly once), and if not,
// atomically move it to pending.
//
// gi:budget:{group_id}:{period_bucket} is NOT in §8.1's own keyspace list —
// §8.3 says claimAnalysisScript must "enforce per-group budget atomically"
// but the spec never names a key shape for the counter that enforces it.
// This is this file's own extension, deliberately mirroring the exact
// shape gi:bucket:{group_id}:{window_bucket} already uses one section up:
// a plain caller-supplied bucket-string suffix (here "period_bucket," e.g.
// a day-granularity string like "2026-08-07") rather than this file trying
// to own calendar/period logic itself. A plain INCR-with-TTL-on-first-write
// counter, exactly like every other bounded counter in this file.
func giAnalysisKey(analysisID string) string {
	return fmt.Sprintf("gi:analysis:%s", sanitizeKeyComponent(analysisID))
}

func giBudgetKey(groupID int64, periodBucket string) string {
	return fmt.Sprintf("gi:budget:%d:%s", groupID, sanitizeKeyComponent(periodBucket))
}

// maxAnalysisResultRefLen bounds CompleteAnalysisInput.ResultRef — an
// opaque pointer string (e.g. a Mongo ObjectID or similar reference), not a
// key component, so sanitizeKeyComponent's own bounding doesn't apply to
// it; it is stored as a hash *value*, not embedded in a key. Bounded
// separately here per §8.3's "argument sizes are validated."
const maxAnalysisResultRefLen = 256

// ── claimAnalysisScript (plan 011 §8.3, second of three scripts) ───────────

// ClaimAnalysisStatus is claimAnalysisScript's outcome for one claim
// attempt.
type ClaimAnalysisStatus string

const (
	// ClaimAccepted: this AnalysisID had no prior status, the per-group
	// budget was under BudgetLimit, and both the pending lease and the
	// budget increment were applied atomically in this one call.
	ClaimAccepted ClaimAnalysisStatus = "claimed"
	// ClaimAlreadyPending: another claim already holds this exact
	// AnalysisID's lease (still within its PendingTTL). Per this file's
	// one-id-resolves-once design, this is not a race to retry on the
	// same id — the caller's AnalysisID-minting scheme is expected to
	// avoid reusing an id that might still be in flight.
	ClaimAlreadyPending ClaimAnalysisStatus = "already_pending"
	// ClaimAlreadyCompleted: this AnalysisID already resolved to a
	// completed analysis. A caller wanting a fresh analysis must mint a
	// new AnalysisID (e.g. bump the attempt/version component of
	// whatever scheme produced this one), not reclaim this id.
	ClaimAlreadyCompleted ClaimAnalysisStatus = "already_completed"
	// ClaimAlreadyFailed: this AnalysisID already resolved to a failed
	// analysis. Same guidance as ClaimAlreadyCompleted — mint a new id
	// for a retry rather than attempting to reclaim a resolved one; the
	// budget slot a failed attempt consumed was already released by
	// FailAnalysis (or will free up on its own via the budget key's own
	// TTL if no one ever called FailAnalysis).
	ClaimAlreadyFailed ClaimAnalysisStatus = "already_failed"
	// ClaimBudgetExceeded: this AnalysisID was free to claim, but the
	// per-(group,period) budget counter was already at or above
	// BudgetLimit. Neither the pending lease nor the budget counter was
	// touched — a rejected claim must leave zero trace, otherwise a
	// caller that retries with the *same* AnalysisID after a budget
	// rejection (reasonable, since nothing was consumed) would
	// incorrectly find it already "pending" from its own prior attempt.
	ClaimBudgetExceeded ClaimAnalysisStatus = "budget_exceeded"
)

// ClaimAnalysisResult is claimAnalysisScript's decoded reply.
type ClaimAnalysisResult struct {
	Status ClaimAnalysisStatus
	// BudgetCount is the per-(group,period) budget counter's value AFTER
	// this call for ClaimAccepted/ClaimBudgetExceeded (letting a caller
	// log/alert on how close to the limit a group is); it is always 0 for
	// the already_* statuses, since those never touch the budget counter.
	BudgetCount int64
}

// ClaimAnalysisInput bundles claimAnalysisScript's parameters. See the
// package doc comment and this file's "analysis attempt keyspace" section
// for AnalysisID's/PeriodBucket's caller-owned semantics.
type ClaimAnalysisInput struct {
	// AnalysisID identifies this specific analysis attempt. Caller-
	// generated (this file never mints one) — see gi:analysis's doc
	// comment above for the recommended construction.
	AnalysisID string
	// GroupID and PeriodBucket together select the budget counter this
	// claim will consume one unit of on success. PeriodBucket is a plain
	// caller-supplied string (e.g. a day-granularity bucket), mirroring
	// GIObserveEventInput.WindowBucket's own caller-owned-bucketing
	// precedent — this file does not own calendar/period logic.
	GroupID      int64
	PeriodBucket string
	// Version is this claim's opaque lease token — an attempt/version
	// number the caller mints (e.g. a monotonically increasing counter
	// alongside AnalysisID). CompleteAnalysis/FailAnalysis must present
	// the exact same Version to transition this lease; a mismatched
	// value is rejected rather than allowed to silently overwrite
	// another owner's in-flight claim. Deliberately not a generic
	// optimistic-concurrency system — just an equality check against
	// whatever the claimer supplied.
	Version int64
	// BudgetLimit is the max accepted claims for this (GroupID,
	// PeriodBucket) pair; BudgetTTL bounds how long the counter itself
	// lives (should span at least PeriodBucket's own real-world duration,
	// e.g. a day, so the counter naturally resets between periods without
	// manual cleanup).
	BudgetLimit int64
	BudgetTTL   time.Duration
	// PendingTTL bounds the pending lease. Doubles as this file's sole
	// crash-recovery mechanism for an unknown failure (a worker that
	// crashes before ever calling FailAnalysis): once PendingTTL elapses,
	// gi:analysis:{analysis_id} itself simply expires. Note this does NOT
	// by itself release the budget slot the claim consumed — the budget
	// counter has its own independent TTL (BudgetTTL) that is the actual
	// safety net for budget recovery from an unknown crash; a known
	// failure should call FailAnalysis instead, which releases the
	// budget slot immediately rather than waiting out either TTL.
	PendingTTL time.Duration
}

func (in ClaimAnalysisInput) validate() error {
	if in.AnalysisID == "" {
		return fmt.Errorf("analysis id is required")
	}
	if in.GroupID == 0 {
		return fmt.Errorf("group id is required")
	}
	if in.PeriodBucket == "" {
		return fmt.Errorf("period bucket is required")
	}
	if in.Version <= 0 {
		return fmt.Errorf("version must be positive")
	}
	if in.BudgetLimit <= 0 {
		return fmt.Errorf("budget limit must be positive")
	}
	if in.BudgetTTL <= 0 {
		return fmt.Errorf("budget ttl must be positive")
	}
	if in.PendingTTL <= 0 {
		return fmt.Errorf("pending ttl must be positive")
	}
	return nil
}

// claimAnalysisScript is plan 011 §8.3's claimAnalysisScript. Both checks
// (identity, budget) run to completion BEFORE either mutation (pending
// lease, budget increment) is applied — this is what makes "enforce
// per-group budget atomically" actually mean something: a claim that fails
// the budget check must not have accidentally taken a pending lease
// anyway, and a claim rejected because the id already resolved must not
// have accidentally consumed a budget unit. Lua scripts already execute
// atomically end-to-end in Redis, so this ordering (check everything,
// mutate only if every check passed) is sufficient — no compensating
// rollback logic is needed.
//
// KEYS[1] = analysis key (hash)
// KEYS[2] = budget key (counter)
// ARGV[1] = version (caller's opaque lease token, as a string)
// ARGV[2] = pending TTL seconds
// ARGV[3] = budget limit (integer, as a string)
// ARGV[4] = budget TTL seconds
// ARGV[5] = group_id (stored on the analysis hash for operational
//
//	visibility only — e.g. `redis-cli HGETALL` — never read back by
//	any script in this file)
var claimAnalysisScript = redis.NewScript(`
	local analysisKey = KEYS[1]
	local budgetKey = KEYS[2]

	local version = ARGV[1]
	local pendingTTL = tonumber(ARGV[2])
	local budgetLimit = tonumber(ARGV[3])
	local budgetTTL = tonumber(ARGV[4])
	local groupIDArg = ARGV[5]

	local existingStatus = redis.call('HGET', analysisKey, 'status')
	if existingStatus then
		return {'already_' .. existingStatus, '0'}
	end

	local currentBudget = tonumber(redis.call('GET', budgetKey) or '0')
	if currentBudget >= budgetLimit then
		return {'budget_exceeded', tostring(currentBudget)}
	end

	local newBudget = redis.call('INCR', budgetKey)
	if newBudget == 1 then
		redis.call('EXPIRE', budgetKey, budgetTTL)
	end

	redis.call('HSET', analysisKey, 'status', 'pending', 'version', version, 'group_id', groupIDArg)
	redis.call('EXPIRE', analysisKey, pendingTTL)

	return {'claimed', tostring(newBudget)}
`)

// ClaimAnalysis atomically claims the right to run one AI analysis attempt
// for a group, subject to a per-(group,period) budget — plan 011 §8.3's
// claimAnalysisScript. It does NOT decide WHETHER an analysis should run
// (§7.4's trigger-decision logic — budget policy beyond this raw counter,
// coverage, circuit, queue lag, min interval — is a future consumer's
// job); it only enforces that a given AnalysisID resolves exactly once and
// that no more than BudgetLimit claims succeed per (GroupID, PeriodBucket).
// Group Intelligence is explicitly noncritical (§8.4): every error this
// returns is meant to be logged and the caller's moderation/action path
// continued, never blocked on it.
func (s *Store) ClaimAnalysis(ctx context.Context, in ClaimAnalysisInput) (ClaimAnalysisResult, error) {
	if err := in.validate(); err != nil {
		return ClaimAnalysisResult{}, fmt.Errorf("claim analysis: invalid input: %w", err)
	}

	keys := []string{
		giAnalysisKey(in.AnalysisID),
		giBudgetKey(in.GroupID, in.PeriodBucket),
	}
	argv := []any{
		strconv.FormatInt(in.Version, 10),
		int64(in.PendingTTL / time.Second),
		in.BudgetLimit,
		int64(in.BudgetTTL / time.Second),
		in.GroupID,
	}

	res, err := claimAnalysisScript.Run(ctx, s.rdb, keys, argv...).Result()
	if err != nil {
		return ClaimAnalysisResult{}, fmt.Errorf("claim analysis script: %w", err)
	}
	return parseClaimAnalysisReply(res)
}

func parseClaimAnalysisReply(res any) (ClaimAnalysisResult, error) {
	arr, ok := res.([]any)
	if !ok || len(arr) != 2 {
		return ClaimAnalysisResult{}, fmt.Errorf("claim analysis script: unexpected reply shape %#v", res)
	}
	statusStr, ok := arr[0].(string)
	if !ok {
		return ClaimAnalysisResult{}, fmt.Errorf("claim analysis script: non-string status %#v", arr[0])
	}
	var status ClaimAnalysisStatus
	switch ClaimAnalysisStatus(statusStr) {
	case ClaimAccepted, ClaimAlreadyPending, ClaimAlreadyCompleted, ClaimAlreadyFailed, ClaimBudgetExceeded:
		status = ClaimAnalysisStatus(statusStr)
	default:
		return ClaimAnalysisResult{}, fmt.Errorf("claim analysis script: unknown status %q", statusStr)
	}
	budgetCount, err := giReplyInt(arr[1])
	if err != nil {
		return ClaimAnalysisResult{}, fmt.Errorf("claim analysis script: budget count: %w", err)
	}
	return ClaimAnalysisResult{Status: status, BudgetCount: budgetCount}, nil
}

// ── completeAnalysisScript (plan 011 §8.3, third of three scripts) ─────────

// CompleteAnalysisStatus is completeAnalysisScript's outcome.
type CompleteAnalysisStatus string

const (
	// CompleteAccepted: the analysis was pending under the exact Version
	// supplied, and was transitioned to completed with its result
	// pointer/version cached.
	CompleteAccepted CompleteAnalysisStatus = "completed"
	// CompleteNotFound: no gi:analysis hash exists for this AnalysisID —
	// either it was never claimed, or its pending lease already expired
	// (PendingTTL) before this call arrived.
	CompleteNotFound CompleteAnalysisStatus = "not_found"
	// CompleteAlreadyCompleted / CompleteAlreadyFailed: this AnalysisID
	// already resolved to a different terminal state. A second completion
	// call for the same id (e.g. a retried network call whose first
	// attempt actually succeeded server-side) must not silently
	// overwrite an already-resolved result.
	CompleteAlreadyCompleted CompleteAnalysisStatus = "already_completed"
	CompleteAlreadyFailed    CompleteAnalysisStatus = "already_failed"
	// CompleteVersionMismatch: the analysis is pending, but under a
	// different Version than the one supplied here — this caller is not
	// (or is no longer) the lease's owner and must not transition it.
	CompleteVersionMismatch CompleteAnalysisStatus = "version_mismatch"
)

// CompleteAnalysisResult is completeAnalysisScript's decoded reply.
type CompleteAnalysisResult struct {
	Status CompleteAnalysisStatus
}

// CompleteAnalysisInput bundles completeAnalysisScript's parameters.
type CompleteAnalysisInput struct {
	// AnalysisID and Version must match exactly what ClaimAnalysis was
	// called with — Version is the "verify owner/version" check plan 011
	// §8.3 calls for: only the claim that minted this Version may
	// complete it.
	AnalysisID string
	Version    int64
	// ResultRef is an opaque pointer to the actual analysis result (e.g.
	// a Mongo document id) — this file caches only the pointer, never the
	// result content itself, matching §8.4's "no local in-memory
	// aggregate is a permanent source of truth" spirit by keeping Redis's
	// own role here equally thin (a cache of *where* the result lives,
	// not the result).
	ResultRef string
	// ResultVersion is the schema/model version the result was produced
	// under (e.g. a prompt/schema version per §7.4's "shadow refresh"
	// trigger) — cached alongside ResultRef so a future reader can tell
	// whether a cached result needs a shadow-refresh without a second
	// round trip to wherever ResultRef points.
	ResultVersion int64
	// CompletedTTL bounds how long the completed record (and its cached
	// result pointer/version) survives in Redis — deliberately a
	// separate parameter from ClaimAnalysisInput.PendingTTL, since a
	// resolved result is reasonably kept around longer than an in-flight
	// lease (e.g. so a near-simultaneous duplicate trigger attempt can
	// still observe "already_completed" for a while after the fact).
	CompletedTTL time.Duration
}

func (in CompleteAnalysisInput) validate() error {
	if in.AnalysisID == "" {
		return fmt.Errorf("analysis id is required")
	}
	if in.Version <= 0 {
		return fmt.Errorf("version must be positive")
	}
	if in.ResultRef == "" {
		return fmt.Errorf("result ref is required")
	}
	if len(in.ResultRef) > maxAnalysisResultRefLen {
		return fmt.Errorf("result ref exceeds %d bytes", maxAnalysisResultRefLen)
	}
	if in.ResultVersion <= 0 {
		return fmt.Errorf("result version must be positive")
	}
	if in.CompletedTTL <= 0 {
		return fmt.Errorf("completed ttl must be positive")
	}
	return nil
}

// completeAnalysisScript is plan 011 §8.3's completeAnalysisScript:
// verifies the caller is the lease's current owner (matching Version)
// before transitioning pending -> completed, and caches the result
// pointer/version in the same atomic call.
//
// KEYS[1] = analysis key (hash)
// ARGV[1] = expected version (string) — must match the hash's stored
//
//	'version' field exactly, or the call is rejected
//
// ARGV[2] = result ref
// ARGV[3] = result version (as a string)
// ARGV[4] = completed TTL seconds
var completeAnalysisScript = redis.NewScript(`
	local analysisKey = KEYS[1]
	local expectedVersion = ARGV[1]
	local resultRef = ARGV[2]
	local resultVersion = ARGV[3]
	local completedTTL = tonumber(ARGV[4])

	local status = redis.call('HGET', analysisKey, 'status')
	if not status then
		return {'not_found'}
	end
	if status ~= 'pending' then
		return {'already_' .. status}
	end

	local storedVersion = redis.call('HGET', analysisKey, 'version')
	if storedVersion ~= expectedVersion then
		return {'version_mismatch'}
	end

	redis.call('HSET', analysisKey, 'status', 'completed', 'result_ref', resultRef, 'result_version', resultVersion)
	redis.call('EXPIRE', analysisKey, completedTTL)

	return {'completed'}
`)

// CompleteAnalysis records that a previously-claimed analysis attempt
// finished successfully, per plan 011 §8.3's completeAnalysisScript. Group
// Intelligence is explicitly noncritical (§8.4): every error this returns
// is meant to be logged and the caller's moderation/action path continued,
// never blocked on it.
func (s *Store) CompleteAnalysis(ctx context.Context, in CompleteAnalysisInput) (CompleteAnalysisResult, error) {
	if err := in.validate(); err != nil {
		return CompleteAnalysisResult{}, fmt.Errorf("complete analysis: invalid input: %w", err)
	}

	keys := []string{giAnalysisKey(in.AnalysisID)}
	argv := []any{
		strconv.FormatInt(in.Version, 10),
		in.ResultRef,
		strconv.FormatInt(in.ResultVersion, 10),
		int64(in.CompletedTTL / time.Second),
	}

	res, err := completeAnalysisScript.Run(ctx, s.rdb, keys, argv...).Result()
	if err != nil {
		return CompleteAnalysisResult{}, fmt.Errorf("complete analysis script: %w", err)
	}
	return parseCompleteAnalysisReply(res)
}

func parseCompleteAnalysisReply(res any) (CompleteAnalysisResult, error) {
	arr, ok := res.([]any)
	if !ok || len(arr) != 1 {
		return CompleteAnalysisResult{}, fmt.Errorf("complete analysis script: unexpected reply shape %#v", res)
	}
	statusStr, ok := arr[0].(string)
	if !ok {
		return CompleteAnalysisResult{}, fmt.Errorf("complete analysis script: non-string status %#v", arr[0])
	}
	switch CompleteAnalysisStatus(statusStr) {
	case CompleteAccepted, CompleteNotFound, CompleteAlreadyCompleted, CompleteAlreadyFailed, CompleteVersionMismatch:
		return CompleteAnalysisResult{Status: CompleteAnalysisStatus(statusStr)}, nil
	default:
		return CompleteAnalysisResult{}, fmt.Errorf("complete analysis script: unknown status %q", statusStr)
	}
}

// ── FailAnalysisScript (beyond §8.3's own list — see package doc comment) ──

// FailAnalysisStatus is FailAnalysisScript's outcome.
type FailAnalysisStatus string

const (
	// FailAccepted: the analysis was pending under the exact Version
	// supplied, was transitioned to failed, and its budget slot was
	// released (the per-(group,period) budget counter was decremented,
	// floored at 0).
	FailAccepted FailAnalysisStatus = "failed"
	// FailNotFound / FailAlreadyCompleted / FailAlreadyFailed /
	// FailVersionMismatch mirror CompleteAnalysis's identical statuses —
	// same "verify owner/version, reject rather than silently overwrite
	// or double-release" semantics.
	FailNotFound         FailAnalysisStatus = "not_found"
	FailAlreadyCompleted FailAnalysisStatus = "already_completed"
	FailAlreadyFailed    FailAnalysisStatus = "already_failed"
	FailVersionMismatch  FailAnalysisStatus = "version_mismatch"
)

// FailAnalysisResult is FailAnalysisScript's decoded reply.
type FailAnalysisResult struct {
	Status FailAnalysisStatus
	// BudgetCount is the per-(group,period) budget counter's value after
	// release (0 if the budget key had already expired on its own by the
	// time this call ran — nothing left to release, which is not an
	// error). Always 0 for the non-FailAccepted statuses, since those
	// never touch the budget counter.
	BudgetCount int64
}

// FailAnalysisInput bundles FailAnalysisScript's parameters. GroupID and
// PeriodBucket must be the exact same pair ClaimAnalysis was called with —
// they select which budget counter this release applies to; this file has
// no way to recover them from AnalysisID alone (AnalysisID's internal
// structure, if any, is caller-owned, not parsed here).
type FailAnalysisInput struct {
	AnalysisID   string
	GroupID      int64
	PeriodBucket string
	// Version must match exactly what ClaimAnalysis was called with — the
	// same "verify owner/version" check CompleteAnalysis performs, so
	// only the claim that minted this Version may fail it.
	Version int64
	// FailedTTL bounds how long the failed record survives in Redis
	// (deliberately its own parameter, distinct from both
	// ClaimAnalysisInput.PendingTTL and CompleteAnalysisInput.CompletedTTL
	// — a failed record has different useful retention than either).
	FailedTTL time.Duration
}

func (in FailAnalysisInput) validate() error {
	if in.AnalysisID == "" {
		return fmt.Errorf("analysis id is required")
	}
	if in.GroupID == 0 {
		return fmt.Errorf("group id is required")
	}
	if in.PeriodBucket == "" {
		return fmt.Errorf("period bucket is required")
	}
	if in.Version <= 0 {
		return fmt.Errorf("version must be positive")
	}
	if in.FailedTTL <= 0 {
		return fmt.Errorf("failed ttl must be positive")
	}
	return nil
}

// failAnalysisScript releases a known-failed analysis attempt's pending
// lease AND its consumed budget slot in one atomic call. This is design
// choice (b) from plan 056's "Scope boundaries": §8.3 only names a
// completion path, but relying solely on PendingTTL/BudgetTTL expiry to
// recover from every failure (design choice (a)) means a fixed wait after
// every KNOWN failure, not just genuine crashes — a real, cheap win to
// avoid when the caller already knows the attempt failed and can say so
// immediately. The TTLs remain the sole recovery path for a crash that
// never gets to call anything (a worker that dies mid-call), which is
// exactly the case an explicit release call cannot help with anyway.
//
// KEYS[1] = analysis key (hash)
// KEYS[2] = budget key (counter)
// ARGV[1] = expected version (string)
// ARGV[2] = failed TTL seconds
var failAnalysisScript = redis.NewScript(`
	local analysisKey = KEYS[1]
	local budgetKey = KEYS[2]
	local expectedVersion = ARGV[1]
	local failedTTL = tonumber(ARGV[2])

	local status = redis.call('HGET', analysisKey, 'status')
	if not status then
		return {'not_found', '0'}
	end
	if status ~= 'pending' then
		return {'already_' .. status, '0'}
	end

	local storedVersion = redis.call('HGET', analysisKey, 'version')
	if storedVersion ~= expectedVersion then
		return {'version_mismatch', '0'}
	end

	redis.call('HSET', analysisKey, 'status', 'failed')
	redis.call('EXPIRE', analysisKey, failedTTL)

	local newBudget = 0
	if redis.call('EXISTS', budgetKey) == 1 then
		newBudget = redis.call('DECR', budgetKey)
		if newBudget < 0 then
			redis.call('SET', budgetKey, 0, 'KEEPTTL')
			newBudget = 0
		end
	end

	return {'failed', tostring(newBudget)}
`)

// FailAnalysis records that a previously-claimed analysis attempt failed,
// releasing its budget slot immediately rather than waiting for either
// TTL to expire — see failAnalysisScript's doc comment for why this exists
// beyond §8.3's own explicit script list. Group Intelligence is explicitly
// noncritical (§8.4): every error this returns is meant to be logged and
// the caller's moderation/action path continued, never blocked on it.
func (s *Store) FailAnalysis(ctx context.Context, in FailAnalysisInput) (FailAnalysisResult, error) {
	if err := in.validate(); err != nil {
		return FailAnalysisResult{}, fmt.Errorf("fail analysis: invalid input: %w", err)
	}

	keys := []string{
		giAnalysisKey(in.AnalysisID),
		giBudgetKey(in.GroupID, in.PeriodBucket),
	}
	argv := []any{
		strconv.FormatInt(in.Version, 10),
		int64(in.FailedTTL / time.Second),
	}

	res, err := failAnalysisScript.Run(ctx, s.rdb, keys, argv...).Result()
	if err != nil {
		return FailAnalysisResult{}, fmt.Errorf("fail analysis script: %w", err)
	}
	return parseFailAnalysisReply(res)
}

func parseFailAnalysisReply(res any) (FailAnalysisResult, error) {
	arr, ok := res.([]any)
	if !ok || len(arr) != 2 {
		return FailAnalysisResult{}, fmt.Errorf("fail analysis script: unexpected reply shape %#v", res)
	}
	statusStr, ok := arr[0].(string)
	if !ok {
		return FailAnalysisResult{}, fmt.Errorf("fail analysis script: non-string status %#v", arr[0])
	}
	var status FailAnalysisStatus
	switch FailAnalysisStatus(statusStr) {
	case FailAccepted, FailNotFound, FailAlreadyCompleted, FailAlreadyFailed, FailVersionMismatch:
		status = FailAnalysisStatus(statusStr)
	default:
		return FailAnalysisResult{}, fmt.Errorf("fail analysis script: unknown status %q", statusStr)
	}
	budgetCount, err := giReplyInt(arr[1])
	if err != nil {
		return FailAnalysisResult{}, fmt.Errorf("fail analysis script: budget count: %w", err)
	}
	return FailAnalysisResult{Status: status, BudgetCount: budgetCount}, nil
}
