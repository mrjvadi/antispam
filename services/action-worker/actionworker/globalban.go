package actionworker

import (
	"context"
	"fmt"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// executeGlobalBan registers user in the durable global blacklist (so
// isBlacklisted checks — on join, and on every message, see
// services/events-manager/eventsmanager/manager.go and
// services/dispatcher/dispatcher/routemessage.go — catch them from then
// on regardless of whether every group has been individually banned yet)
// and fans the actual per-group ban out via NATS instead of calling
// Telegram directly in a loop here.
//
// Found live 2026-08-28 (real user report): the previous version looped
// over every group and called client.banUser synchronously, one at a
// time, inside this single execution — with hundreds or thousands of
// groups that is hundreds or thousands of back-to-back Bot API calls in
// one go, hitting Telegram's real rate limits. Fixed by reusing the exact
// pattern this project already established for "do X in every group"
// elsewhere (command-handler's fanOutModerationAction and
// handleGlobalBroadcastCommand, globaladmin.go): publish one independent
// ActionBan ActionRequest per group and let each one go through this same
// worker's normal per-action bot-selection/retry pipeline on its own
// schedule — turning N synchronous Telegram calls into N cheap NATS
// publishes, naturally paced by however fast the queue actually drains
// rather than however fast one execution can loop.
func (w *Worker) executeGlobalBan(ctx context.Context, req models.ActionRequest) error {
	groupIDs, err := w.pg.GetAllGroupIDs(ctx)
	if err != nil {
		return fmt.Errorf("GetAllGroupIDs: %w", err)
	}

	// Registering the ban is instant and independent of the fan-out below
	// succeeding or even finishing — this is the durable record isBlacklisted
	// (join-time and message-time checks) consults, so a user is caught
	// everywhere from this point on even before every group's individual
	// ActionBan has been processed.
	if err := w.pg.AddToBlacklist(ctx, req.UserID, 0, req.Reason, "", nil); err != nil {
		w.log.Warn("global ban: failed to add to blacklist", logger.Int64("user_id", req.UserID), logger.Error(err))
	}
	// Invalidate the Redis cache-aside result immediately rather than
	// leaving a stale "not blacklisted" answer to expire on its own — same
	// write-through fix applied to the command-triggered path
	// (cmdhandler's handleGlobalBanCommand), found and fixed together
	// 2026-08-28: this is the OTHER caller of AddToBlacklist, and would
	// have the exact same up-to-30-minute stale-cache window without it.
	if err := w.store.ClearBlacklistCache(ctx, req.UserID); err != nil {
		w.log.Warn("global ban: failed to invalidate blacklist cache", logger.Int64("user_id", req.UserID), logger.Error(err))
	}

	var errs []string
	for _, gid := range groupIDs {
		banReq := models.ActionRequest{GroupID: gid, UserID: req.UserID, Action: models.ActionBan, Reason: req.Reason}
		if err := w.pub.Publish(ctx, banReq.ActionSubject(), banReq); err != nil {
			errs = append(errs, fmt.Sprintf("group %d: %v", gid, err))
		}
	}

	w.log.Warn("global ban fanned out",
		logger.Int64("user_id", req.UserID),
		logger.Int("groups", len(groupIDs)),
		logger.Int("publish_errors", len(errs)),
	)

	if len(errs) > 0 {
		return fmt.Errorf("global ban fan-out partial errors: %s", strings.Join(errs, "; "))
	}
	return nil
}
