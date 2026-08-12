package actionworker

import (
	"context"
	"encoding/json"
	"errors"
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
		status, waitErr := w.store.WaitAggregateStatus(ctx, key, w.aggregationWindow+w.cfg.AckWait, func() {
			// Keep the broker's ack lease alive (plan 007): this wait can
			// legitimately outlast AckWait when the leader is slow, and
			// without this the message is redelivered to another worker
			// while we are still blocked here — two workers then execute
			// the same aggregate.
			_ = msg.InProgress()
		})
		if waitErr != nil || status != redisstore.AggregateStatusSuccess {
			if waitErr == nil {
				waitErr = errors.New("aggregated action requires retry")
			}
			w.dl.HandleNak(ctx, msg, w.cfg.MaxDeliver, 0, req.ActionSubject(), waitErr)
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
	for _, b := range bufs {
		var r models.ActionRequest
		if json.Unmarshal(b, &r) == nil {
			reqs = append(reqs, r)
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

	w.setAggregateStatus(ctx, key, redisstore.AggregateStatusSuccess, w.cfg.AckWait)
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
