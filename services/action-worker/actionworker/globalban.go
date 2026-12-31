package actionworker

import (
	"context"
	"fmt"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// executeGlobalBan fans a global ban out as one independent ActionBan per
// group (paced by the queue, not a synchronous Telegram loop), but only
// after the final immunity gate for that destination group
// (fix-COURT.md §1.2/§1.3, D-03): a user who is VIP/exempt/admin/creator
// in a group is never banned there by fan-out, an unknown immunity read
// blocks that group, and every blocked group gets its own recorded
// disposition with the origin. Allowed per-group bans carry the full
// Producer/DecisionID/ActorID contract and re-enter handle(), where the
// gate runs again. The durable blacklist row is written only when at
// least one group actually allows the ban, and its failure is returned
// (retry), never logged-and-continued into a fake success.
func (w *Worker) executeGlobalBan(ctx context.Context, req models.ActionRequest) error {
	w.logActionStart(req)
	var groupIDs []int64
	var err error
	if w.globalGroupIDs != nil {
		groupIDs, err = w.globalGroupIDs(ctx)
	} else if w.pg != nil {
		groupIDs, err = w.pg.GetAllGroupIDs(ctx)
	} else {
		err = errAuditUnavailable
	}
	if err != nil {
		w.logActionEnd(req, "retry", err)
		return fmt.Errorf("GetAllGroupIDs: %w", err)
	}

	// No laundering (round-2 fix): a producer-less global ban keeps its
	// empty Producer, so every per-group fan-out request below is a
	// recorded missing_producer rejection at checkImmunityGate and no
	// group is banned or blacklisted under an invented origin.
	producer := req.Producer
	decisionID := req.DecisionID
	if decisionID == "" {
		decisionID = idempotencyKeyFor(req)
	}

	var allowed []int64
	blocked := 0
	for _, gid := range groupIDs {
		banReq := models.ActionRequest{
			GroupID: gid, UserID: req.UserID, AuthorID: req.UserID,
			Action: models.ActionBan, Reason: req.Reason, Duration: req.Duration,
			ActorID: req.ActorID, Producer: producer, DecisionID: decisionID,
			RuleName: req.RuleName, RuleVersion: req.RuleVersion, Confidence: req.Confidence,
			IdempotencyKey:  fmt.Sprintf("global-ban:%s:%d:%d", decisionID, gid, req.UserID),
			SkipAggregation: true,
		}
		if gate := w.checkImmunityGate(ctx, banReq); gate.blocked {
			blocked++
			extra := map[string]any{"global_ban": true, "immunity_reason": gate.result.Reason, "immunity_state": gate.result.State.String()}
			if gate.err != nil {
				extra["gate_error"] = gate.err.Error()
			}
			if rerr := w.recordTerminal(ctx, banReq, 0, nil, gate.outcome, gate.outcome, extra, true); rerr != nil {
				w.logActionEnd(req, "retry", rerr)
				return rerr
			}
			continue
		}
		allowed = append(allowed, gid)
	}

	if len(allowed) > 0 {
		if w.blacklistAdd != nil {
			err = w.blacklistAdd(ctx, req.UserID, req.Reason)
		} else if w.pg != nil {
			err = w.pg.AddToBlacklist(ctx, req.UserID, req.ActorID, req.Reason, "", nil)
		} else {
			err = errAuditUnavailable
		}
		if err != nil {
			w.logActionEnd(req, "retry", err)
			return fmt.Errorf("global ban: add to blacklist: %w", err)
		}
		if w.store != nil {
			if err := w.store.ClearBlacklistCache(ctx, req.UserID); err != nil {
				w.log.Warn("global ban: failed to invalidate blacklist cache", logger.Int64("user_id", req.UserID), logger.Error(err))
			}
		}
	}

	var errs []string
	for _, gid := range allowed {
		banReq := models.ActionRequest{
			GroupID: gid, UserID: req.UserID, AuthorID: req.UserID,
			Action: models.ActionBan, Reason: req.Reason, Duration: req.Duration,
			ActorID: req.ActorID, Producer: producer, DecisionID: decisionID,
			RuleName: req.RuleName, RuleVersion: req.RuleVersion, Confidence: req.Confidence,
			IdempotencyKey:  fmt.Sprintf("global-ban:%s:%d:%d", decisionID, gid, req.UserID),
			SkipAggregation: true,
		}
		var perr error
		if w.publishAction != nil {
			perr = w.publishAction(ctx, banReq)
		} else if w.pub != nil {
			perr = w.pub.Publish(ctx, banReq.ActionSubject(), banReq)
		} else {
			perr = errAuditUnavailable
		}
		if perr != nil {
			errs = append(errs, fmt.Sprintf("group %d: %v", gid, perr))
		}
	}

	if w.log != nil {
		w.log.Info("global ban fanned out",
			append(w.actionLogFields(req),
				logger.Int("groups", len(groupIDs)),
				logger.Int("allowed", len(allowed)),
				logger.Int("blocked", blocked),
				logger.Int("publish_errors", len(errs)),
				logger.String("outcome", "fanned_out"))...)
	}
	if len(errs) > 0 {
		err := fmt.Errorf("global ban fan-out partial errors: %s", strings.Join(errs, "; "))
		w.logActionEnd(req, "retry", err)
		return err
	}
	return nil
}
