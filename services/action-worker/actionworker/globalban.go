package actionworker

import (
	"context"
	"fmt"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// executeGlobalBan bans user from every group in PostgreSQL.
func (w *Worker) executeGlobalBan(ctx context.Context, client *telegramClient, req models.ActionRequest) error {
	groupIDs, err := w.pg.GetAllGroupIDs(ctx)
	if err != nil {
		return fmt.Errorf("GetAllGroupIDs: %w", err)
	}

	// Add to global blacklist — was silently discarded before; every call
	// here previously failed its foreign key (banned_by=0 passed as a
	// literal instead of NULL, see AddToBlacklist's own fix), so this was
	// a real, deterministic bug hidden by the swallowed error, not just a
	// theoretical worst-practice.
	if err := w.pg.AddToBlacklist(ctx, req.UserID, 0, req.Reason, "", nil); err != nil {
		w.log.Warn("global ban: failed to add to blacklist", logger.Int64("user_id", req.UserID), logger.Error(err))
	}

	var errs []string
	for _, gid := range groupIDs {
		if err := client.banUser(ctx, gid, req.UserID, 0, true); err != nil {
			errs = append(errs, fmt.Sprintf("group %d: %v", gid, err))
		}
	}

	w.log.Warn("global ban executed",
		logger.Int64("user_id", req.UserID),
		logger.Int("groups", len(groupIDs)),
		logger.Int("errors", len(errs)),
	)

	if len(errs) > 0 {
		return fmt.Errorf("global ban partial errors: %s", strings.Join(errs, "; "))
	}
	return nil
}
