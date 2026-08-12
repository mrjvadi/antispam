package redisstore

import (
	"context"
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

// ingressRenewScript extends the lease TTL only if the caller still holds it —
// prevents a bot that lost the lease from accidentally reviving it.
var ingressRenewScript = redis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
	redis.call("PEXPIRE", KEYS[1], ARGV[2])
	return 1
else
	return 0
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
	key := ingressLeaseKey(groupID)

	acquired, err := s.rdb.SetNX(ctx, key, botID, ttl).Result()
	if err != nil {
		return false, false, 0, fmt.Errorf("ingress acquire: %w", err)
	}
	if acquired {
		token, err := s.rdb.Incr(ctx, ingressFencingKey(groupID)).Result()
		if err != nil {
			return true, true, 0, fmt.Errorf("ingress fencing incr: %w", err)
		}
		return true, true, token, nil
	}

	renewed, err := ingressRenewScript.Run(ctx, s.rdb, []string{key}, botID, ttl.Milliseconds()).Int()
	if err != nil {
		return false, false, 0, fmt.Errorf("ingress renew: %w", err)
	}
	token, _ := s.rdb.Get(ctx, ingressFencingKey(groupID)).Int64()
	return renewed == 1, false, token, nil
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
// Runtime-only, never persisted to Postgres. A hash per bot; the weighted
// score itself is computed by shared/botregistry at selection time so the
// scoring formula can evolve without a cache-format migration.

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

func botHealthKey(botID int64) string { return fmt.Sprintf("bot:health:%d", botID) }

func (s *Store) ReportBotHealth(ctx context.Context, h BotHealth) error {
	floodUntil := int64(0)
	if !h.FloodUntil.IsZero() {
		floodUntil = h.FloodUntil.Unix()
	}
	return s.rdb.HSet(ctx, botHealthKey(h.BotID),
		"heartbeat", time.Now().Unix(),
		"pending", h.PendingQueue,
		"latency_ms", h.LatencyMs,
		"success", h.SuccessCount,
		"errors", h.ErrorCount,
		"flood_until", floodUntil,
		"groups", h.AssignedGroups,
	).Err()
}

// Heartbeat records liveness only, leaving other fields untouched.
func (s *Store) Heartbeat(ctx context.Context, botID int64) error {
	return s.rdb.HSet(ctx, botHealthKey(botID), "heartbeat", time.Now().Unix()).Err()
}

func (s *Store) GetBotHealth(ctx context.Context, botID int64) (BotHealth, bool, error) {
	vals, err := s.rdb.HGetAll(ctx, botHealthKey(botID)).Result()
	if err != nil {
		return BotHealth{}, false, err
	}
	if len(vals) == 0 {
		return BotHealth{}, false, nil
	}
	h := BotHealth{BotID: botID}
	if v, ok := vals["heartbeat"]; ok {
		var ts int64
		fmt.Sscanf(v, "%d", &ts)
		h.LastHeartbeat = time.Unix(ts, 0)
	}
	fmt.Sscanf(vals["pending"], "%d", &h.PendingQueue)
	fmt.Sscanf(vals["latency_ms"], "%f", &h.LatencyMs)
	fmt.Sscanf(vals["success"], "%d", &h.SuccessCount)
	fmt.Sscanf(vals["errors"], "%d", &h.ErrorCount)
	fmt.Sscanf(vals["groups"], "%d", &h.AssignedGroups)
	if v, ok := vals["flood_until"]; ok {
		var ts int64
		fmt.Sscanf(v, "%d", &ts)
		if ts > 0 {
			h.FloodUntil = time.Unix(ts, 0)
		}
	}
	return h, true, nil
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
