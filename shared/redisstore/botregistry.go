package redisstore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// ── Ingress Bot lease (prog.md §5-8) ──────────────────────────────────────────
// One bot at a time may publish "normal" updates for a group into the
// pipeline. The lease is a plain Redis key holding the owning bot ID with a
// sliding TTL; a fencing token (a separate monotonic counter, bumped only on
// a fresh acquire, never on a renew) is exposed alongside it so a future
// consumer can reject a write from a stale lease-holder if one is ever
// needed — today nothing downstream checks it, this is deliberately kept
// minimal rather than implementing a full Redlock-style protocol, since a
// single Redis instance already makes SETNX atomic and split-brain-free here.

func ingressLeaseKey(groupID int64) string   { return fmt.Sprintf("bot:ingress:%d", groupID) }
func ingressFencingKey(groupID int64) string { return fmt.Sprintf("bot:ingress:fencing:%d", groupID) }

// ingressAcquireOrRenewScript is the entire acquire-or-renew decision in one
// atomic round trip: read the current holder, then either claim the lease
// (nobody holds it), slide its TTL forward (we already hold it), or leave it
// untouched (someone else holds it) — all inside a single Lua script so no
// other gateway instance can observe or mutate the key between the GET and
// the SET/PEXPIRE. This replaces a previous three-round-trip version (a bare
// SETNX, then on failure a separate renew script, then a separate GET for
// the fencing token) that was also, before this change, calling the fencing
// GET even on the "someone else owns it" branch where the caller never used
// the value. Doing this as one script rather than one-call-per-op is what
// makes it cheap enough for the gateway to call on literally every accepted
// update with no cache in front of it — see ingress.go's allowIngress for
// the full reasoning on why the cache that used to sit in front of this was
// removed rather than kept or moved into Redis.
//
// Returns {owned, fresh, fencingToken}: owned=1 iff the caller now holds (or
// still holds) the lease; fresh=1 only on a brand-new acquire (fencingToken
// freshly incremented) — never on a renew, and never when another bot holds
// it (fencingToken is only meaningful when owned=1; it's returned as 0 on
// the "someone else owns it" branch since no caller reads it there).
var ingressAcquireOrRenewScript = redis.NewScript(`
local key = KEYS[1]
local fencingKey = KEYS[2]
local botID = ARGV[1]
local ttlMs = ARGV[2]

local current = redis.call("GET", key)
if not current then
	redis.call("SET", key, botID, "PX", ttlMs)
	local token = redis.call("INCR", fencingKey)
	return {1, 1, token}
elseif current == botID then
	redis.call("PEXPIRE", key, ttlMs)
	local token = tonumber(redis.call("GET", fencingKey) or "0")
	return {1, 0, token}
else
	return {0, 0, 0}
end
`)

// AcquireOrRenewIngress is called by the gateway on every accepted update for
// a group: if no bot currently owns the group's ingress lease, this bot
// claims it (fresh=true, fencing token incremented); if this bot already
// owns it, the lease TTL slides forward (fresh=false, same token); if
// another bot owns it, this returns owned=false so the caller drops the
// update. Callers should only publish an ownership-changed notification when
// fresh=true, not on every renew.
func (s *Store) AcquireOrRenewIngress(ctx context.Context, groupID, botID int64, ttl time.Duration) (owned, fresh bool, fencingToken int64, err error) {
	res, err := ingressAcquireOrRenewScript.Run(ctx, s.rdb,
		[]string{ingressLeaseKey(groupID), ingressFencingKey(groupID)},
		botID, ttl.Milliseconds(),
	).Result()
	if err != nil {
		return false, false, 0, fmt.Errorf("ingress acquire-or-renew: %w", err)
	}
	vals, ok := res.([]any)
	if !ok || len(vals) != 3 {
		return false, false, 0, fmt.Errorf("ingress acquire-or-renew: unexpected script result %#v", res)
	}
	toInt := func(v any) int64 {
		n, _ := v.(int64)
		return n
	}
	return toInt(vals[0]) == 1, toInt(vals[1]) == 1, toInt(vals[2]), nil
}

// GetIngressBot reads the current ingress owner without attempting to
// acquire or renew — used for a fast read-only membership-bypass check.
func (s *Store) GetIngressBot(ctx context.Context, groupID int64) (botID int64, found bool, err error) {
	val, err := s.rdb.Get(ctx, ingressLeaseKey(groupID)).Int64()
	if err == redis.Nil {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return val, true, nil
}

// ── Bot health (prog.md §8) ───────────────────────────────────────────────────
// Runtime-only, never persisted to Postgres. Horizontal scaling means the
// SAME bot ID can be served by several action-worker instances at once
// (each holding that bot's token, each with its own share of that bot's
// in-flight actions), so a bot's health can never be one instance's
// private fact.
//
// Found 2026-09-07: the original design kept exactly one Redis hash per
// bot (bot:health:<botID>) that every reporting instance blindly
// HSET-overwrote every 5s (action-worker/health.go's reportHealth ticker),
// so whichever instance's report landed last silently discarded every
// other instance's PendingQueue contribution — the fleet-wide in-flight
// count CandidateActionBots' WeightedScore/IsHealthy select on was never
// actually the sum across instances, just whoever reported most recently.
// The same design also folded FloodUntil into that one overwritten hash,
// so a flood-based deprioritization set by reportFlood almost never
// survived past the very next plain pending report 5s later (that report
// carries a zero-value FloodUntil, silently clearing it).
//
// Fixed by splitting this into three key spaces:
//   - bot:health:<botID>:instances — a plain Set enumerating instance IDs
//     that have ever reported for this bot.
//   - bot:health:<botID>:instance:<instanceID> — one hash per (bot,
//     instance) pair, holding that instance's own pending/latency/
//     success/error/assigned-groups snapshot, with a short TTL
//     (instanceHealthTTL) so a crashed/stopped instance's stale numbers
//     age out a few missed ticks after it goes quiet instead of
//     overstating fleet load forever. GetBotHealth sums/averages across
//     every currently-live member of the instances set, self-pruning any
//     member whose hash has already expired so the set never grows
//     unbounded even though nothing else ever explicitly removes a
//     stopped instance from it.
//   - bot:health:<botID>:flood — a single bot-wide key, because a
//     Telegram 429 is a fact about the bot TOKEN, not about whichever
//     process happened to make the throttled call: every instance sharing
//     that token is equally rate-limited. Set with a TTL matching its own
//     remaining duration, so a passed flood window disappears on its own.
//
// The weighted score itself is still computed by shared/botregistry at
// selection time so the scoring formula can evolve without a cache-format
// migration.

// instanceHealthTTL bounds how long one instance's per-report contribution
// survives before GetBotHealth's aggregation excludes it — long enough to
// absorb a couple of missed reportHealth ticks (5s interval, see
// action-worker/health.go) without flapping a live instance's numbers out,
// short enough that a genuinely dead instance's stale PendingQueue stops
// being counted within seconds rather than overstating fleet load
// indefinitely.
const instanceHealthTTL = 20 * time.Second

func botHealthInstancesKey(botID int64) string {
	return fmt.Sprintf("bot:health:%d:instances", botID)
}

func botHealthInstanceKey(botID int64, instanceID string) string {
	return fmt.Sprintf("bot:health:%d:instance:%s", botID, instanceID)
}

func botHealthFloodKey(botID int64) string { return fmt.Sprintf("bot:health:%d:flood", botID) }

type BotHealth struct {
	BotID          int64
	LastHeartbeat  time.Time
	PendingQueue   int
	LatencyMs      float64
	SuccessCount   int64
	ErrorCount     int64
	FloodUntil     time.Time // zero value = not in FloodWait
	AssignedGroups int
}

// reportBotHealthScript records ONE instance's own contribution for one
// bot: SADD registers the instance in the bot's known-reporters set
// (self-pruned lazily by aggregateBotHealthScript below, never here);
// PEXPIRE on the instance's own hash is what lets a crashed/stopped
// instance's numbers age out automatically instead of lingering forever.
// Deliberately never touches flood_until — that lives in its own
// bot-wide key (see ReportBotFlood) precisely so this call, which fires
// unconditionally every 5s for every bot, can never clobber it.
var reportBotHealthScript = redis.NewScript(`
	redis.call('SADD', KEYS[1], ARGV[1])
	redis.call('HSET', KEYS[2],
		'heartbeat', ARGV[3],
		'pending', ARGV[4],
		'latency_ms', ARGV[5],
		'success', ARGV[6],
		'errors', ARGV[7],
		'groups', ARGV[8]
	)
	redis.call('PEXPIRE', KEYS[2], ARGV[2])
	return redis.status_reply('OK')
`)

// ReportBotHealth records instanceID's own current pending/latency/
// success/error/assigned-groups snapshot for h.BotID. Call this once per
// (bot, instance) pair on every report tick — it never touches h.FloodUntil
// (use ReportBotFlood for that) or any other instance's own numbers.
func (s *Store) ReportBotHealth(ctx context.Context, instanceID string, h BotHealth) error {
	err := reportBotHealthScript.Run(ctx, s.rdb,
		[]string{botHealthInstancesKey(h.BotID), botHealthInstanceKey(h.BotID, instanceID)},
		instanceID, instanceHealthTTL.Milliseconds(), time.Now().Unix(),
		h.PendingQueue, h.LatencyMs, h.SuccessCount, h.ErrorCount, h.AssignedGroups,
	).Err()
	if err != nil {
		return fmt.Errorf("report bot health script: %w", err)
	}
	return nil
}

// reportBotFloodScript sets the bot-wide FloodWait deadline with a TTL
// matching its own remaining duration, so a passed flood window
// disappears on its own instead of needing a separate clear call.
var reportBotFloodScript = redis.NewScript(`
	redis.call('SET', KEYS[1], ARGV[1], 'PX', ARGV[2])
	return redis.status_reply('OK')
`)

// ReportBotFlood records that botID is in a Telegram FloodWait until
// "until" — a fact about the bot's TOKEN, so it applies fleet-wide
// regardless of which instance observed the 429 or how many other
// instances share that same token.
func (s *Store) ReportBotFlood(ctx context.Context, botID int64, until time.Time) error {
	ttl := time.Until(until)
	if ttl <= 0 {
		return nil // already expired — nothing to record
	}
	err := reportBotFloodScript.Run(ctx, s.rdb,
		[]string{botHealthFloodKey(botID)}, until.Unix(), ttl.Milliseconds(),
	).Err()
	if err != nil {
		return fmt.Errorf("report bot flood script: %w", err)
	}
	return nil
}

// heartbeatScript is reportBotHealthScript's liveness-only sibling: it
// registers the instance and refreshes its hash's TTL exactly like a full
// report, but leaves every field except heartbeat untouched.
var heartbeatScript = redis.NewScript(`
	redis.call('SADD', KEYS[1], ARGV[1])
	redis.call('HSET', KEYS[2], 'heartbeat', ARGV[3])
	redis.call('PEXPIRE', KEYS[2], ARGV[2])
	return redis.status_reply('OK')
`)

// Heartbeat records liveness only for one (bot, instance) pair, leaving
// that instance's other fields untouched.
func (s *Store) Heartbeat(ctx context.Context, instanceID string, botID int64) error {
	err := heartbeatScript.Run(ctx, s.rdb,
		[]string{botHealthInstancesKey(botID), botHealthInstanceKey(botID, instanceID)},
		instanceID, instanceHealthTTL.Milliseconds(), time.Now().Unix(),
	).Err()
	if err != nil {
		return fmt.Errorf("heartbeat script: %w", err)
	}
	return nil
}

// aggregateBotHealthScript takes the per-instance hash keys already
// resolved from the instances set (Go-side, via smembersScript — see
// GetBotHealth) and returns each one's raw HGETALL, self-pruning any
// member whose hash has already expired (HGETALL returns empty) from the
// instances set (KEYS[1]) so it never grows unbounded. Deliberately
// returns raw field strings rather than doing the sum/average arithmetic
// in Lua: a Lua script's numeric return values are truncated to integers
// on the way back to Go (a real footgun for the float64 latency_ms field),
// so the actual aggregation happens in Go, same as the rest of this file's
// float-carrying fields always have.
var aggregateBotHealthScript = redis.NewScript(`
	local results = {}
	for i = 2, #KEYS do
		local vals = redis.call('HGETALL', KEYS[i])
		if #vals == 0 then
			redis.call('SREM', KEYS[1], ARGV[i-1])
		end
		table.insert(results, vals)
	end
	return results
`)

// GetBotHealth returns botID's fleet-wide aggregate health: PendingQueue,
// SuccessCount, ErrorCount, and AssignedGroups are summed across every
// currently-live reporting instance, LatencyMs is their average, and
// LastHeartbeat is the most recent of theirs — so one instance going quiet
// (or a slow ticket elsewhere) never hides another still-live instance's
// contribution the way a single shared key used to. FloodUntil comes from
// the separate bot-wide flood key, independent of whether any instance
// currently has a live record. found=false only when there is no live
// instance AND no active flood record — i.e. genuinely nothing has ever
// been reported for this bot, or every reporter has gone stale.
func (s *Store) GetBotHealth(ctx context.Context, botID int64) (BotHealth, bool, error) {
	instancesKey := botHealthInstancesKey(botID)
	memberRes, err := smembersScript.Run(ctx, s.rdb, []string{instancesKey}).Result()
	if err != nil {
		return BotHealth{}, false, fmt.Errorf("bot health instances script: %w", err)
	}
	members, _ := memberRes.([]any)

	h := BotHealth{BotID: botID}
	live := false

	if len(members) > 0 {
		instanceIDs := make([]string, 0, len(members))
		keys := make([]string, 0, len(members)+1)
		keys = append(keys, instancesKey)
		for _, m := range members {
			id, ok := m.(string)
			if !ok || id == "" {
				continue
			}
			instanceIDs = append(instanceIDs, id)
			keys = append(keys, botHealthInstanceKey(botID, id))
		}

		if len(instanceIDs) > 0 {
			argv := make([]any, len(instanceIDs))
			for i, id := range instanceIDs {
				argv[i] = id
			}
			res, err := aggregateBotHealthScript.Run(ctx, s.rdb, keys, argv...).Result()
			if err != nil {
				return BotHealth{}, false, fmt.Errorf("bot health aggregate script: %w", err)
			}
			resList, ok := res.([]any)
			if !ok {
				return BotHealth{}, false, fmt.Errorf("bot health aggregate script: unexpected result %#v", res)
			}

			var (
				maxHeartbeat int64
				pendingSum   int64
				latencySum   float64
				latencyCount int
				successSum   int64
				errorSum     int64
				groupsSum    int64
			)
			for _, item := range resList {
				pairs, ok := item.([]any)
				if !ok || len(pairs) == 0 {
					continue // pruned/expired instance — not a live contributor
				}
				live = true
				vals := make(map[string]string, len(pairs)/2)
				for i := 0; i+1 < len(pairs); i += 2 {
					k, kok := pairs[i].(string)
					v, vok := pairs[i+1].(string)
					if kok && vok {
						vals[k] = v
					}
				}
				if v, ok := vals["heartbeat"]; ok {
					var ts int64
					fmt.Sscanf(v, "%d", &ts)
					if ts > maxHeartbeat {
						maxHeartbeat = ts
					}
				}
				if v, ok := vals["pending"]; ok {
					var n int64
					fmt.Sscanf(v, "%d", &n)
					pendingSum += n
				}
				if v, ok := vals["latency_ms"]; ok {
					var f float64
					fmt.Sscanf(v, "%f", &f)
					latencySum += f
					latencyCount++
				}
				if v, ok := vals["success"]; ok {
					var n int64
					fmt.Sscanf(v, "%d", &n)
					successSum += n
				}
				if v, ok := vals["errors"]; ok {
					var n int64
					fmt.Sscanf(v, "%d", &n)
					errorSum += n
				}
				if v, ok := vals["groups"]; ok {
					var n int64
					fmt.Sscanf(v, "%d", &n)
					groupsSum += n
				}
			}

			if maxHeartbeat > 0 {
				h.LastHeartbeat = time.Unix(maxHeartbeat, 0)
			}
			h.PendingQueue = int(pendingSum)
			h.SuccessCount = successSum
			h.ErrorCount = errorSum
			h.AssignedGroups = int(groupsSum)
			if latencyCount > 0 {
				h.LatencyMs = latencySum / float64(latencyCount)
			}
		}
	}

	floodVal, err := getScript.Run(ctx, s.rdb, []string{botHealthFloodKey(botID)}).Int64()
	if err != nil && !errors.Is(err, redis.Nil) {
		return BotHealth{}, false, fmt.Errorf("bot health flood script: %w", err)
	}
	if err == nil && floodVal > 0 {
		h.FloodUntil = time.Unix(floodVal, 0)
	}

	return h, live || !h.FloodUntil.IsZero(), nil
}

// ── Per-group candidate Action Bot cache ──────────────────────────────────────
// Mirrors the Group Snapshot pattern: a JSON blob per group with a sliding
// TTL, rebuilt from Postgres bot_group_permissions on a miss, refreshed
// immediately (write-through) whenever membership changes.

func candidatesKey(groupID int64) string { return fmt.Sprintf("bot:candidates:%d", groupID) }

func (s *Store) GetRawCandidates(ctx context.Context, groupID int64, ttl time.Duration) (data []byte, found bool, err error) {
	val, err := s.rdb.GetEx(ctx, candidatesKey(groupID), ttl).Bytes()
	if err == redis.Nil {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return val, true, nil
}

func (s *Store) SetRawCandidates(ctx context.Context, groupID int64, data []byte, ttl time.Duration) error {
	return s.rdb.Set(ctx, candidatesKey(groupID), data, ttl).Err()
}

// ── Bot visibility facts (Plan 011 §4.3, plan 051) ────────────────────────────
// A versioned per-(bot,group) hash recording exactly the two facts
// visibility_mode must be derived from (never guessed): getMe's
// can_read_all_group_messages, and the latest my_chat_member-derived admin
// status. Runtime-only, like Bot health above: no Postgres table, degrades
// to "unknown" on loss rather than risk a stale persisted record being
// trusted. Per this project's own standing rule, every op below goes
// through redis.NewScript — even the plain HSET/HGETALL a bare client call
// could otherwise do in one round trip — matching schedEnqueueDueScript/
// schedDequeueDueWindowScript's established pattern in scheduler.go exactly.

func visibilityFactsKey(botID, groupID int64) string {
	return fmt.Sprintf("bot:visibility:%d:%d", botID, groupID)
}

// visibilityFactsSetScript preserves the hash's existing "started" field
// (the first-ever-observed time for this bot/group pair) across repeated
// calls, while "observed"/"admin"/"privacy" always advance to the latest
// values — an HSET alone can't express "keep this one field unless unset,
// overwrite the rest," so this needs the script even though it is, in
// isolation, a single logical write.
var visibilityFactsSetScript = redis.NewScript(`
	local started = redis.call('HGET', KEYS[1], 'started')
	if not started then
		started = ARGV[1]
	end
	redis.call('HSET', KEYS[1],
		'started', started,
		'observed', ARGV[1],
		'admin', ARGV[2],
		'privacy', ARGV[3]
	)
	return redis.status_reply('OK')
`)

// visibilityFactsGetScript is a plain HGETALL — genuinely a single command,
// but still routed through redis.NewScript per this project's own
// unconditional standing rule (see scheduler.go's header comment) rather
// than a bare s.rdb.HGetAll call.
var visibilityFactsGetScript = redis.NewScript(`
	return redis.call('HGETALL', KEYS[1])
`)

// VisibilityFactsInput is the raw signal shared/botregistry.Store combines
// into a versioned ObservationCoverage record.
type VisibilityFactsInput struct {
	CanReadAllGroupMessages bool
	BotIsAdmin              bool
	ObservedAt              time.Time
}

func visibilityBoolArg(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// SetBotVisibilityFacts records botID's latest visibility facts for groupID.
func (s *Store) SetBotVisibilityFacts(ctx context.Context, botID, groupID int64, in VisibilityFactsInput) error {
	key := visibilityFactsKey(botID, groupID)
	err := visibilityFactsSetScript.Run(ctx, s.rdb, []string{key},
		in.ObservedAt.Unix(), visibilityBoolArg(in.BotIsAdmin), visibilityBoolArg(in.CanReadAllGroupMessages),
	).Err()
	if err != nil {
		return fmt.Errorf("set bot visibility facts script: %w", err)
	}
	return nil
}

// VisibilityFactsRecord is the raw stored shape GetBotVisibilityFacts
// returns. shared/botregistry.Store.GetVisibilityCoverage is the one that
// turns this into a derived ObservationCoverage — freshness/VisibilityMode
// computation belongs at read time against the caller's current clock, not
// baked into the stored bytes.
type VisibilityFactsRecord struct {
	StartedAt               time.Time
	LastObservedAt          time.Time
	BotIsAdmin              bool
	CanReadAllGroupMessages bool
}

// GetBotVisibilityFacts returns botID's last recorded visibility facts for
// groupID. found=false when nothing has ever been recorded for this pair.
func (s *Store) GetBotVisibilityFacts(ctx context.Context, botID, groupID int64) (VisibilityFactsRecord, bool, error) {
	key := visibilityFactsKey(botID, groupID)
	res, err := visibilityFactsGetScript.Run(ctx, s.rdb, []string{key}).Result()
	if err != nil {
		return VisibilityFactsRecord{}, false, fmt.Errorf("get bot visibility facts script: %w", err)
	}
	pairs, ok := res.([]any)
	if !ok || len(pairs) == 0 {
		return VisibilityFactsRecord{}, false, nil
	}
	vals := make(map[string]string, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		k, kok := pairs[i].(string)
		v, vok := pairs[i+1].(string)
		if !kok || !vok {
			continue
		}
		vals[k] = v
	}
	rec := VisibilityFactsRecord{}
	if v, ok := vals["started"]; ok {
		var ts int64
		fmt.Sscanf(v, "%d", &ts)
		rec.StartedAt = time.Unix(ts, 0)
	}
	if v, ok := vals["observed"]; ok {
		var ts int64
		fmt.Sscanf(v, "%d", &ts)
		rec.LastObservedAt = time.Unix(ts, 0)
	}
	rec.BotIsAdmin = vals["admin"] == "1"
	rec.CanReadAllGroupMessages = vals["privacy"] == "1"
	return rec, true, nil
}
