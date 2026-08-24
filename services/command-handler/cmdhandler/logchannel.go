package cmdhandler

import (
	"context"
	"fmt"
	"time"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// forwardToLogChannel mirrors a command-handler-originated event (settings
// changes, invite-link revoke — the two plan 008 §8.6 log events that
// never produce an ActionRequest action-worker's own forwardToLogChannel
// could hook) into the group's configured log channel, when set. Reuses
// the existing action-publish pipeline instead of a direct Telegram call:
// an ActionSendMessage targeted at logChannelID as its GroupID needs no
// new plumbing at all. Best-effort — logChannelID being 0 (unset) is the
// overwhelmingly common case and silently no-ops.
func (h *Handler) forwardToLogChannel(ctx context.Context, logChannelID int64, lang locale.Lang, action string, groupID, actorID int64, reason string) {
	if logChannelID == 0 {
		return
	}
	entry := models.ActionRequest{
		GroupID: logChannelID,
		Action:  models.ActionSendMessage,
		Reason:  locale.T(lang, "log.entry", action, groupID, locale.Mention(actorID, ""), reason),
		// Independent notification, not a rule-engine opinion about a
		// shared decision — must never coalesce with another unrelated
		// send to the same channel (see SkipAggregation's doc comment).
		SkipAggregation: true,
		// idempotencyKeyFor's default fallback (GroupID:UserID:Action) is
		// identical for every plain send to the same channel (UserID is
		// always 0 here) — without an explicit distinguishing key, two
		// different log entries published moments apart would collide on
		// action-worker's separate action-execution idempotency check
		// (distinct from aggregation above) and the second would be
		// silently dropped as "already claimed."
		IdempotencyKey: fmt.Sprintf("logfwd:%d:%d", logChannelID, time.Now().UnixNano()),
	}
	h.publishBestEffort(ctx, entry.ActionSubject(), entry)
}
