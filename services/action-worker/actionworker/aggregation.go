package actionworker

import (
	"context"
	"encoding/json"
	"errors"
	"hash/fnv"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
	"github.com/mrjvadi/antispamV2/shared/tracer"
)

// aggregateMemberHash gives each buffered ActionRequest a short, stable
// identifier (computed client-side from its own marshaled JSON, never
// sent to Redis as a separate write) so a follower can later verify its
// own request was actually part of what the leader drained — see
// aggregateStatusIncludes' own doc comment for why this exists.
func aggregateMemberHash(reqJSON []byte) string {
	h := fnv.New64a()
	_, _ = h.Write(reqJSON)
	return strconv.FormatUint(h.Sum64(), 36)
}

// aggregateStatusIncludes reports whether a status value written by
// aggregate()'s leader path (redisstore.AggregateStatusSuccess + ":" +
// comma-joined member hashes) includes memberHash.
//
// Found 2026-08-17 via a load test with real concurrent groups/users: the
// leader's lock key and the follower-visible status key have independent
// TTLs (lock: aggregationWindow+1s; status: AckWait, usually much longer).
// A request that RPushes onto the buffer *after* the leader has already
// drained, but *before* the leader's lock key expires, becomes a follower
// of a cycle that already finished without it — SetNX fails (lock still
// held), so it never gets to lead a fresh cycle either. The old code then
// read the leftover "success" status and acked unconditionally, even
// though its own action was never part of any drain and so never
// executed — a real, reproducible, silent action loss under load (traced
// end to end: audit_log showed the sibling Warn executed while the
// paired Delete simply vanished — never executed, never dead-lettered).
// Encoding which specific requests a "success" status actually covers
// closes this: a follower whose own request isn't listed now Naks for a
// fresh retry instead of trusting an unrelated cycle's outcome.
func aggregateStatusIncludes(status, memberHash string) bool {
	prefix := redisstore.AggregateStatusSuccess + ":"
	rest, ok := strings.CutPrefix(status, prefix)
	if !ok {
		return false
	}
	return slices.Contains(strings.Split(rest, ","), memberHash)
}

// AggregateMemberHash exposes aggregateMemberHash for tests.
func AggregateMemberHash(reqJSON []byte) string { return aggregateMemberHash(reqJSON) }

// AggregateStatusIncludes exposes aggregateStatusIncludes for tests.
func AggregateStatusIncludes(status, memberHash string) bool {
	return aggregateStatusIncludes(status, memberHash)
}

// AggregationKeyFor exposes aggregationKeyFor for tests.
func AggregationKeyFor(req models.ActionRequest) string {
	return aggregationKeyFor(req)
}

// CoalesceActions exposes coalesceActions for tests.
func CoalesceActions(aggKey string, reqs []models.ActionRequest) []models.ActionRequest {
	return coalesceActions(aggKey, reqs)
}

// aggregationKeyFor groups ActionRequests that represent independent rules'
// opinions about the same underlying decision (prog.md §18) — deliberately
// omits the action type (unlike idempotencyKeyFor) so a Delete+Warn from
// message-analyzer and a Delete+Mute from nsfw-scanner on the same message
// land in the same bucket and get coalesced together.
func aggregationKeyFor(req models.ActionRequest) string {
	if req.Global {
		return "global:" + strconv.FormatInt(req.UserID, 10)
	}
	if req.MessageID != 0 {
		return strconv.FormatInt(req.GroupID, 10) + ":" + strconv.FormatInt(req.MessageID, 10)
	}
	return strconv.FormatInt(req.GroupID, 10) + ":" + strconv.FormatInt(req.UserID, 10)
}

// punitiveRank orders the "pick the strongest, drop the rest" actions
// (prog.md §18: "Ban supersedes mute", "mute may supersede warn"). Actions
// not listed here (Delete, Unpin, LockGroup, ...) are never superseded —
// each distinct one executes once instead.
var punitiveRank = map[models.ActionType]int{
	models.ActionGlobalBan: 4,
	models.ActionBan:       3,
	models.ActionMute:      2,
	models.ActionWarn:      1,
}

// coalesceActions merges every ActionRequest buffered for one aggregation
// key into the minimal set that should actually execute: the single
// strongest punitive action (Ban supersedes Mute supersedes Warn), plus
// each distinct non-punitive action (Delete executes once even if multiple
// rules asked for it) — with reasons concatenated and a stable merged
// idempotency key so a redelivered buffer entry still executes at most
// once.
func coalesceActions(aggKey string, reqs []models.ActionRequest) []models.ActionRequest {
	if len(reqs) == 0 {
		return nil
	}
	if len(reqs) == 1 {
		return reqs
	}

	var reasons []string
	seenReasons := map[string]struct{}{}
	nonPunitive := map[models.ActionType]models.ActionRequest{}
	var strongest *models.ActionRequest
	strongestRank := -1

	for i := range reqs {
		r := reqs[i]
		if r.Reason != "" {
			if _, ok := seenReasons[r.Reason]; !ok {
				reasons = append(reasons, r.Reason)
				seenReasons[r.Reason] = struct{}{}
			}
		}
		if rank, tracked := punitiveRank[r.Action]; tracked {
			if rank > strongestRank {
				strongestRank = rank
				cp := r
				strongest = &cp
			}
			continue
		}
		nonPunitive[r.Action] = r
	}

	mergedReason := strings.Join(reasons, "; ")
	idemBase := "agg:" + aggKey

	var out []models.ActionRequest
	for action, r := range nonPunitive {
		r.Reason = mergedReason
		r.IdempotencyKey = idemBase + ":" + string(action)
		out = append(out, r)
	}
	if strongest != nil {
		strongest.Reason = mergedReason
		strongest.IdempotencyKey = idemBase + ":" + string(strongest.Action)
		out = append(out, *strongest)
	}
	return out
}

// setAggregateStatus wraps store.SetAggregateStatus and logs (not
// discards) any failure — every follower waiting on this key
// (WaitAggregateStatus) times out rather than proceeding incorrectly if
// this never gets set, but a leader silently failing to signal them was
// previously invisible (2026-08-10 audit fix). Does not change control
// flow — every one of this file's 6 call sites already continues
// (Ack/Nak) regardless, matching the existing best-effort contract.
func (w *Worker) setAggregateStatus(ctx context.Context, key, status string, ttl time.Duration) {
	if err := w.store.SetAggregateStatus(ctx, key, status, ttl); err != nil {
		w.log.Warn("SetAggregateStatus failed", logger.Error(err), logger.String("key", key), logger.String("status", status))
	}
}

// aggregate buffers req under its aggregation key. Followers remain
// unacknowledged until the leader publishes an outcome. This is important:
// acknowledging a follower before the leader finishes makes a Redis/NATS or
// Telegram outage permanently lose that action.
func (w *Worker) aggregate(ctx context.Context, msg jetstream.Msg, req models.ActionRequest) bool {
	key := aggregationKeyFor(req)
	reqJSON, err := json.Marshal(req)
	if err != nil {
		return false
	}

	isLeader, err := w.store.AggregateBuffer(ctx, key, reqJSON, w.aggregationWindow)
	if err != nil {
		w.log.Warn("aggregation buffer failed — processing individually", logger.Error(err))
		return false
	}
	if !isLeader {
		myHash := aggregateMemberHash(reqJSON)
		status, waitErr := w.store.WaitAggregateStatus(ctx, key, w.aggregationWindow+w.cfg.AckWait, func() {
			// Keep the broker's ack lease alive (plan 007): this wait can
			// legitimately outlast AckWait when the leader is slow, and
			// without this the message is redelivered to another worker
			// while we are still blocked here — two workers then execute
			// the same aggregate.
			_ = msg.InProgress()
		})
		// A bare status==AggregateStatusSuccess check used to be trusted
		// unconditionally — but that status can be leftover from a
		// completely different, already-finished aggregation cycle this
		// exact request's own RPush arrived too late to be part of (see
		// aggregateStatusIncludes' own doc comment for the full trace of
		// how that silently lost a real action under load). Only ack when
		// this request's own member hash is actually listed in the
		// status; otherwise Nak for a fresh retry, same as any other
		// non-success outcome.
		if waitErr != nil || !aggregateStatusIncludes(status, myHash) {
			if waitErr == nil {
				waitErr = errors.New("aggregated action requires retry")
			}
			// A not-included follower is, by construction, retrying into
			// the exact same race it just lost: the sibling that beat it
			// to leadership is still holding a lock key valid for
			// aggregationWindow+1s (redisstore.AggregateBuffer's own TTL),
			// so an immediate Nak (old behavior) redelivers straight back
			// into that still-live lock and follows it again — under
			// sustained contention (found 2026-08-17, same load test as
			// the fix above) this can burn through MaxDeliver attempts
			// before ever landing after the stale lock actually expires,
			// dead-lettering a request that would otherwise have
			// succeeded on its own as a fresh leader. Delaying past that
			// TTL (plus a small margin for clock/processing skew) lets
			// the redelivered attempt cleanly become its own leader
			// instead of racing the same lock again.
			retryDelay := w.aggregationWindow + time.Second + 250*time.Millisecond
			w.dl.HandleNak(ctx, msg, w.cfg.MaxDeliver, retryDelay, req.ActionSubject(), waitErr)
			return true
		}
		_ = msg.Ack()
		return true
	}

	// Leader: wait out the window for followers to buffer their requests.
	select {
	case <-time.After(w.aggregationWindow):
	case <-ctx.Done():
		return false
	}

	bufs, err := w.store.AggregateDrain(ctx, key)
	if err != nil || len(bufs) == 0 {
		if err == nil {
			err = errors.New("aggregation drain returned no requests")
		}
		w.log.Warn("aggregation drain failed — retrying aggregate", logger.Error(err))
		w.setAggregateStatus(ctx, key, redisstore.AggregateStatusRetry, w.cfg.AckWait)
		w.dl.HandleNak(ctx, msg, w.cfg.MaxDeliver, 0, req.ActionSubject(), err)
		return true
	}

	var reqs []models.ActionRequest
	var memberHashes []string
	for _, b := range bufs {
		var r models.ActionRequest
		if json.Unmarshal(b, &r) == nil {
			reqs = append(reqs, r)
			memberHashes = append(memberHashes, aggregateMemberHash(b))
		}
	}
	if len(reqs) == 0 {
		err = errors.New("aggregation buffer contained no valid requests")
		w.setAggregateStatus(ctx, key, redisstore.AggregateStatusRetry, w.cfg.AckWait)
		w.dl.HandleNak(ctx, msg, w.cfg.MaxDeliver, 0, req.ActionSubject(), err)
		return true
	}

	needsRetry := false
	for _, merged := range coalesceActions(key, reqs) {
		terminal, execErr := w.executeAggregated(ctx, merged)
		if terminal {
			continue
		}
		needsRetry = true
		w.log.Warn("aggregated action requires retry", logger.Error(execErr), logger.String("action", string(merged.Action)))
	}

	if needsRetry {
		// Republish every original member, not only the coalesced winner. The
		// followers will Nak and the leader is Acked only after these durable
		// retry publications succeed. SkipAggregation sends retries through the
		// normal per-action retry/dead-letter path.
		for _, retryReq := range reqs {
			retryReq.SkipAggregation = true
			payload, marshalErr := json.Marshal(retryReq)
			if marshalErr != nil {
				w.setAggregateStatus(ctx, key, redisstore.AggregateStatusRetry, w.cfg.AckWait)
				w.dl.HandleNak(ctx, msg, w.cfg.MaxDeliver, 0, req.ActionSubject(), marshalErr)
				return true
			}
			if _, publishErr := w.js.Publish(ctx, retryReq.ActionSubject(), payload); publishErr != nil {
				w.log.Warn("aggregated retry republish failed", logger.Error(publishErr))
				w.setAggregateStatus(ctx, key, redisstore.AggregateStatusRetry, w.cfg.AckWait)
				w.dl.HandleNak(ctx, msg, w.cfg.MaxDeliver, 0, req.ActionSubject(), publishErr)
				return true
			}
		}
		w.setAggregateStatus(ctx, key, redisstore.AggregateStatusRetry, w.cfg.AckWait)
		_ = msg.Ack()
		return true
	}

	// Member hashes let a follower verify its own request was actually
	// part of this drain (see aggregateStatusIncludes' own doc comment) —
	// a bare "success" would be indistinguishable from a stale status
	// left over by an unrelated, already-finished cycle on the same key.
	w.setAggregateStatus(ctx, key, redisstore.AggregateStatusSuccess+":"+strings.Join(memberHashes, ","), w.cfg.AckWait)
	_ = msg.Ack()
	return true
}

// executeAggregated runs one coalesced action through the same candidate
// selection, capability filtering, and error classification as handle()'s
// single-request path. It returns terminal=true for success, already-applied,
// and permanent outcomes. Retryable outcomes are returned to aggregate(),
// which republishes the member before acknowledging the leader message.
func (w *Worker) executeAggregated(ctx context.Context, req models.ActionRequest) (bool, error) {
	candidates, err := w.candidateBotsFor(ctx, req)
	if err != nil || len(candidates) == 0 {
		w.log.Warn("aggregated action: no eligible bot",
			logger.String("action", string(req.Action)), logger.Int64("group_id", req.GroupID), logger.Error(err))
		return false, err
	}

	for _, botID := range candidates {
		w.botsMu.RLock()
		client, ok := w.bots[botID]
		w.botsMu.RUnlock()
		if !ok {
			continue
		}

		w.pending[botID].Add(1)
		pendingActions.Inc()
		execErr := w.execute(ctx, client, req, nil)
		w.pending[botID].Add(-1)
		pendingActions.Dec()

		if execErr == nil {
			actionsExecuted.WithLabelValues(string(req.Action), "ok").Inc()
			// Confirmation strictly after execution, same as the
			// non-aggregated success path (worker.go's own handle()) —
			// missing here meant every action routed through aggregation
			// (the default: ACTION_AGGREGATION_WINDOW > 0 for every
			// non-independent-send action, i.e. every mute/ban/kick/
			// promote/demote/unban/unmute/lock/unlock) executed correctly
			// but silently dropped its req.ConfirmText, with no error
			// logged anywhere (found live 2026-08-28: audit_log showed
			// "aggregated": true on 100% of recent moderation actions,
			// each missing its confirmation message).
			w.sendConfirmText(ctx, client, req)
			_ = w.pg.WriteAuditLog(ctx, pgstore.AuditEntry{
				GroupID:           req.GroupID,
				TargetID:          req.UserID,
				Action:            string(req.Action),
				Reason:            req.Reason,
				Metadata:          map[string]any{"message_id": req.MessageID, "bot_id": botID, "global": req.Global, "aggregated": true},
				RuleName:          req.RuleName,
				RuleVersion:       req.RuleVersion,
				Confidence:        req.Confidence,
				SelectedActionBot: botID,
				TelegramAPIResult: "ok",
				TraceID:           tracer.TraceIDFromContext(ctx),
			})
			return true, nil
		}

		switch ClassifyTelegramError(execErr) {
		case ErrClassRateLimited:
			var tgErr *telegramError
			if errors.As(execErr, &tgErr) {
				if err := w.store.PauseGroup(ctx, req.GroupID, time.Duration(tgErr.RetryAfter+5)*time.Second); err != nil {
					w.log.Warn("PauseGroup failed", logger.Error(err), logger.Int64("group_id", req.GroupID))
				}
				w.reportFlood(ctx, botID, tgErr.RetryAfter)
			}
			actionsExecuted.WithLabelValues(string(req.Action), "rate_limited").Inc()
			return false, execErr
		case ErrClassAlreadyApplied:
			actionsExecuted.WithLabelValues(string(req.Action), "already_applied").Inc()
			return true, nil
		case ErrClassPermanent:
			actionsExecuted.WithLabelValues(string(req.Action), "permanent").Inc()
			return true, nil
		default:
			continue // try next candidate
		}
	}
	actionsExecuted.WithLabelValues(string(req.Action), "error").Inc()
	return false, errors.New("all aggregated candidate bots failed")
}
