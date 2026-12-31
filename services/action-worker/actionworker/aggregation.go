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
	"github.com/mrjvadi/antispamV2/shared/redisstore"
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
// land in the same bucket and get coalesced together. The target user is
// part of the key (fix-COURT.md D-02): two users' actions on one message
// must never coalesce into one, eating the other user's action.
func aggregationKeyFor(req models.ActionRequest) string {
	if req.Global {
		return "global:" + strconv.FormatInt(req.UserID, 10)
	}
	target := req.PunitiveTargetID()
	if req.MessageID != 0 {
		return strconv.FormatInt(req.GroupID, 10) + ":" + strconv.FormatInt(req.MessageID, 10) + ":" + strconv.FormatInt(target, 10)
	}
	return strconv.FormatInt(req.GroupID, 10) + ":" + strconv.FormatInt(target, 10)
}

// punitiveRank orders the "pick the strongest, drop the rest" actions
// (prog.md §18: "Ban supersedes mute", "mute may supersede warn"; kick
// ranks between ban and mute). Actions not listed here (Delete, Unpin,
// LockGroup, ...) are never superseded — each distinct one executes once.
var punitiveRank = map[models.ActionType]int{
	models.ActionGlobalBan: 5,
	models.ActionBan:       4,
	models.ActionKick:      3,
	models.ActionMute:      2,
	models.ActionWarn:      1,
}

// supersededMember is one buffered request that coalescing dropped in
// favour of a stronger/distinct winner. It keeps its own reason, producer
// and decision so aggregate() can record it separately — reasons are
// never concatenated onto the winner (fix-COURT.md category 5).
type supersededMember struct {
	req          models.ActionRequest
	winnerAction models.ActionType
}

// coalesceActions merges every ActionRequest buffered for one aggregation
// key into the minimal set that should actually execute.
func coalesceActions(aggKey string, reqs []models.ActionRequest) []models.ActionRequest {
	out, _ := coalesceActionsWithSuperseded(aggKey, reqs)
	return out
}

// coalesceActionsWithSuperseded is coalesceActions plus the dropped
// members. Requests are grouped by target user first (defence in depth
// behind the user-scoped aggregation key), then per user the single
// strongest punitive action wins — ties broken by longer duration
// (permanent beats timed) — plus each distinct non-punitive action once.
// Every winner keeps its own reason/producer/decision and gets a stable
// merged idempotency key so a redelivered buffer entry executes at most
// once.
func coalesceActionsWithSuperseded(aggKey string, reqs []models.ActionRequest) ([]models.ActionRequest, []supersededMember) {
	if len(reqs) == 0 {
		return nil, nil
	}
	if len(reqs) == 1 {
		return reqs, nil
	}

	byTarget := map[int64][]models.ActionRequest{}
	var targets []int64
	for _, r := range reqs {
		t := r.PunitiveTargetID()
		if _, ok := byTarget[t]; !ok {
			targets = append(targets, t)
		}
		byTarget[t] = append(byTarget[t], r)
	}

	var out []models.ActionRequest
	var superseded []supersededMember
	for _, target := range targets {
		group := byTarget[target]
		nonPunitive := map[models.ActionType]models.ActionRequest{}
		var nonPunitiveOrder []models.ActionType
		var strongest *models.ActionRequest
		strongestRank := -1
		var dropped []models.ActionRequest

		for i := range group {
			r := group[i]
			if rank, tracked := punitiveRank[r.Action]; tracked {
				if rank > strongestRank ||
					(rank == strongestRank && strongest != nil && longerDuration(r.Duration, strongest.Duration)) {
					if strongest != nil {
						dropped = append(dropped, *strongest)
					}
					strongestRank = rank
					cp := r
					strongest = &cp
				} else {
					dropped = append(dropped, r)
				}
				continue
			}
			if _, exists := nonPunitive[r.Action]; exists {
				dropped = append(dropped, r)
				continue
			}
			nonPunitive[r.Action] = r
			nonPunitiveOrder = append(nonPunitiveOrder, r.Action)
		}

		idemBase := "agg:" + aggKey + ":" + strconv.FormatInt(target, 10)
		winnerFor := func(r models.ActionRequest) models.ActionType {
			if _, tracked := punitiveRank[r.Action]; tracked && strongest != nil {
				return strongest.Action
			}
			return r.Action
		}
		for _, action := range nonPunitiveOrder {
			r := nonPunitive[action]
			r.IdempotencyKey = idemBase + ":" + string(action)
			out = append(out, r)
		}
		if strongest != nil {
			strongest.IdempotencyKey = idemBase + ":" + string(strongest.Action)
			out = append(out, *strongest)
		}
		for _, d := range dropped {
			superseded = append(superseded, supersededMember{req: d, winnerAction: winnerFor(d)})
		}
	}
	return out, superseded
}

// longerDuration reports whether a outlasts b, with 0 (permanent) longest.
func longerDuration(a, b int) bool {
	if a == 0 {
		return b != 0
	}
	if b == 0 {
		return false
	}
	return a > b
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
			w.nakOrDeadLetter(ctx, msg, retryDelay, req.ActionSubject(), waitErr)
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
		w.nakOrDeadLetter(ctx, msg, 0, req.ActionSubject(), err)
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
		w.nakOrDeadLetter(ctx, msg, 0, req.ActionSubject(), err)
		return true
	}

	merged, superseded := coalesceActionsWithSuperseded(key, reqs)

	// Superseded members keep their own reason/producer/decision in their
	// own audit row — never concatenated onto the winner.
	needsRetry := false
	for _, sup := range superseded {
		if err := w.recordTerminal(ctx, sup.req, 0, nil, "superseded", "superseded",
			map[string]any{"aggregated": true, "winner_action": string(sup.winnerAction)}, false); err != nil {
			needsRetry = true
			w.log.Warn("aggregated superseded audit failed — retrying members", logger.Error(err))
		}
	}

	terminalKeys := map[models.ActionType]string{} // winner action -> claim key, for retry dedup
	for _, m := range merged {
		terminal, execErr := w.executeAggregated(ctx, m)
		if terminal {
			terminalKeys[m.Action] = idempotencyKeyFor(m)
			continue
		}
		needsRetry = true
		w.log.Warn("aggregated action requires retry", logger.Error(execErr), logger.String("action", string(m.Action)))
	}

	if needsRetry {
		// Republish the original members through the normal per-action
		// path. A member whose merged winner already reached a terminal
		// disposition carries that winner's claim key, so the normal path
		// records it as a duplicate instead of executing it a second
		// time — only genuinely failed members re-execute.
		supersededWinner := map[string]models.ActionType{}
		for _, sup := range superseded {
			b, _ := json.Marshal(sup.req)
			supersededWinner[aggregateMemberHash(b)] = sup.winnerAction
		}
		for _, retryReq := range reqs {
			retryReq.SkipAggregation = true
			if key, ok := terminalKeys[retryReq.Action]; ok {
				retryReq.IdempotencyKey = key
			} else if winner, ok := supersededWinner[aggregateMemberHash(mustMarshal(retryReq))]; ok {
				if key, ok := terminalKeys[winner]; ok {
					retryReq.IdempotencyKey = key
				}
			}
			payload, marshalErr := json.Marshal(retryReq)
			if marshalErr != nil {
				w.setAggregateStatus(ctx, key, redisstore.AggregateStatusRetry, w.cfg.AckWait)
				w.nakOrDeadLetter(ctx, msg, 0, req.ActionSubject(), marshalErr)
				return true
			}
			if w.js == nil {
				w.setAggregateStatus(ctx, key, redisstore.AggregateStatusRetry, w.cfg.AckWait)
				w.nakOrDeadLetter(ctx, msg, 0, req.ActionSubject(), errors.New("aggregated retry: publisher unavailable"))
				return true
			}
			if _, publishErr := w.js.Publish(ctx, retryReq.ActionSubject(), payload); publishErr != nil {
				w.log.Warn("aggregated retry republish failed", logger.Error(publishErr))
				w.setAggregateStatus(ctx, key, redisstore.AggregateStatusRetry, w.cfg.AckWait)
				w.nakOrDeadLetter(ctx, msg, 0, req.ActionSubject(), publishErr)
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

func mustMarshal(req models.ActionRequest) []byte {
	b, _ := json.Marshal(req)
	return b
}

// executeAggregated runs one coalesced action through exactly the same
// chain as handle()'s single-request path (fix-COURT.md D-02): group
// pause, global automation pause, final immunity gate, idempotency claim,
// candidate selection, error classification, audit/outcome/notification
// recording. It returns terminal=true for success, already-applied,
// permanent, blocked, duplicate and pause-drop dispositions; retryable
// outcomes return false so aggregate() republishes the members.
func (w *Worker) executeAggregated(ctx context.Context, req models.ActionRequest) (bool, error) {
	w.logActionStart(req)

	if paused, err := w.groupPaused(ctx, req.GroupID); err != nil {
		w.log.Warn("aggregated group pause check failed — proceeding", logger.Error(err), logger.Int64("group_id", req.GroupID))
	} else if paused {
		w.logActionEnd(req, "group_pause_retry", nil)
		return false, errors.New("group paused")
	}

	if isAutomatedRequest(req) && w.globalPaused(ctx) {
		if err := w.recordTerminal(ctx, req, 0, nil, "pause_drop", "pause_drop",
			map[string]any{"aggregated": true}, true); err != nil {
			return false, err
		}
		return true, nil
	}

	if gate := w.checkImmunityGate(ctx, req); gate.blocked {
		extra := map[string]any{"aggregated": true, "immunity_reason": gate.result.Reason, "immunity_state": gate.result.State.String()}
		if gate.err != nil {
			extra["gate_error"] = gate.err.Error()
		}
		if err := w.recordTerminal(ctx, req, 0, nil, gate.outcome, gate.outcome, extra, true); err != nil {
			return false, err
		}
		return true, nil
	}

	candidates, err := w.candidateBotsFor(ctx, req)
	if err != nil || len(candidates) == 0 {
		w.log.Warn("aggregated action: no eligible bot",
			logger.String("action", string(req.Action)), logger.Int64("group_id", req.GroupID), logger.Error(err))
		if err == nil {
			err = errors.New("no eligible action bot")
		}
		w.logActionEnd(req, "retry", err)
		return false, err
	}

	// Idempotency claim, same contract as handle(): duplicate is a
	// recorded terminal disposition; a claim-store error on a punitive
	// action retries instead of executing possibly-twice.
	var claimKey string
	if w.store != nil && !isBotMessageAction(req.Action) {
		claimKey = idempotencyKeyFor(req)
		claimed, cerr := w.store.TryClaimActionIdempotency(ctx, claimKey, w.idempotencyTTL)
		if cerr != nil {
			w.log.Warn("aggregated idempotency claim failed", logger.Error(cerr), logger.String("idempotency_key", claimKey))
			if isPunitiveRequest(req) {
				w.logActionEnd(req, "retry", cerr)
				return false, cerr
			}
			claimKey = ""
		} else if !claimed {
			if rerr := w.recordTerminal(ctx, req, 0, nil, "duplicate", "duplicate",
				map[string]any{"aggregated": true, "idempotency_key": claimKey}, true); rerr != nil {
				return false, rerr
			}
			return true, nil
		}
	}
	releaseClaim := func() {
		if claimKey != "" && w.store != nil {
			if err := w.store.ReleaseActionIdempotency(ctx, claimKey); err != nil {
				w.log.Warn("release aggregated idempotency claim failed", logger.Error(err), logger.String("idempotency_key", claimKey))
			}
		}
	}

	for _, botID := range candidates {
		w.botsMu.RLock()
		client, ok := w.bots[botID]
		w.botsMu.RUnlock()
		if !ok {
			continue
		}

		if w.pending[botID] != nil {
			w.pending[botID].Add(1)
		}
		pendingActions.Inc()
		execErr := w.execute(ctx, client, req, nil)
		if w.pending[botID] != nil {
			w.pending[botID].Add(-1)
		}
		pendingActions.Dec()

		if execErr == nil {
			actionsExecuted.WithLabelValues(string(req.Action), "ok").Inc()
			if rerr := w.recordTerminal(ctx, req, botID, client, "succeeded", "ok",
				map[string]any{"aggregated": true}, false); rerr != nil {
				releaseClaim()
				return false, rerr
			}
			w.sendConfirmText(ctx, client, req)
			w.notifyDefault(ctx, client, req, "succeeded")
			w.emitBehaviorSignal(ctx, req)
			if aerr := w.checkAntiBetrayal(ctx, req); aerr != nil {
				w.log.Error("anti-betrayal check failed", logger.Error(aerr),
					logger.Int64("group_id", req.GroupID), logger.Int64("actor_id", req.ActorID))
			}
			w.releaseCounterpartClaim(ctx, req)
			return true, nil
		}

		switch ClassifyTelegramError(execErr) {
		case ErrClassRateLimited:
			var tgErr *telegramError
			if errors.As(execErr, &tgErr) {
				if w.store != nil {
					if err := w.store.PauseGroup(ctx, req.GroupID, time.Duration(tgErr.RetryAfter+5)*time.Second); err != nil {
						w.log.Warn("PauseGroup failed", logger.Error(err), logger.Int64("group_id", req.GroupID))
					}
				}
				w.reportFlood(ctx, botID, tgErr.RetryAfter)
			}
			actionsExecuted.WithLabelValues(string(req.Action), "rate_limited").Inc()
			w.logActionEnd(req, "retry", execErr)
			releaseClaim()
			return false, execErr
		case ErrClassAlreadyApplied:
			actionsExecuted.WithLabelValues(string(req.Action), "already_applied").Inc()
			if rerr := w.recordTerminal(ctx, req, botID, client, "already_applied", "already_applied",
				map[string]any{"aggregated": true}, false); rerr != nil {
				releaseClaim()
				return false, rerr
			}
			w.sendConfirmText(ctx, client, req)
			w.notifyDefault(ctx, client, req, "already_applied")
			w.releaseCounterpartClaim(ctx, req)
			return true, nil
		case ErrClassPermanent:
			actionsExecuted.WithLabelValues(string(req.Action), "permanent").Inc()
			if rerr := w.recordTerminal(ctx, req, botID, client, "failed", "permanent",
				map[string]any{"aggregated": true, "error": execErr.Error()}, true); rerr != nil {
				releaseClaim()
				return false, rerr
			}
			return true, nil
		default:
			continue // try next candidate
		}
	}
	actionsExecuted.WithLabelValues(string(req.Action), "error").Inc()
	w.logActionEnd(req, "retry", errors.New("all aggregated candidate bots failed"))
	releaseClaim()
	return false, errors.New("all aggregated candidate bots failed")
}
