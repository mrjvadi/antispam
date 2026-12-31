package cmdhandler

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// renderReviewQueue builds صف بازبینی (phase 3K, prog.md §45): the oldest
// reviewQueueListLimit pending entries, each with its own تایید/رد row.
// Best-effort: a lookup failure renders as empty rather than blocking
// navigation, same convention as لیست‌ها.
func (h *Handler) renderReviewQueue(ctx context.Context, lang locale.Lang, groupID int64) (text, replyMarkup string) {
	rows := [][]inlineButton{}
	body := locale.T(lang, "cmd.rq_empty")

	if h.pg != nil {
		if entries, err := h.pg.ListPendingReviewQueue(ctx, groupID, reviewQueueListLimit); err == nil && len(entries) > 0 {
			lines := make([]string, 0, len(entries))
			for i, e := range entries {
				n := i + 1
				lines = append(lines, locale.TSafeHTML(lang, "cmd.rq_entry_line", n, e.ViolationType, censorDetail(e.ViolationType, e.Detail), locale.Mention(e.UserID, "")))
				rows = append(rows, []inlineButton{
					{Text: locale.TPlain(lang, "cmd.rq_approve_btn"), CallbackData: fmt.Sprintf("%s%d", panelReviewApprovePrefix, e.ID)},
					{Text: locale.TPlain(lang, "cmd.rq_dismiss_btn"), CallbackData: fmt.Sprintf("%s%d", panelReviewDismissPrefix, e.ID)},
				})
			}
			body = strings.Join(lines, "\n")
		}
	}

	// Reached only from هوش مصنوعی (panelRouteAI) — Back returns there, not
	// to the home menu, matching every other sub-screen's convention of
	// returning to its real immediate parent (bug found by a structural
	// audit: this used to hardcode panelRouteHome).
	rows = append(rows, []inlineButton{{Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: panelRouteAI, Style: navButtonStyle("back"), IconCustomEmojiID: navButtonIconCustomEmojiID("back")}})
	return locale.T(lang, "cmd.rq_header", body), marshalKeyboard(rows)
}

// errReviewImmune marks an approval refused because the target is
// immune NOW (or immunity is unknown). The entry stays pending: the
// admin may remove the immunity (separate audited step) and approve
// again, or dismiss the entry.
var errReviewImmune = errors.New("review queue: target is immune")

// reviewQueueVerifyLimit bounds the id+group verification scan below.
// The panel shows 5 at a time; a command may name any pending id, so
// the scan is generous but still bounded.
const reviewQueueVerifyLimit = 10000

func (h *Handler) listPendingReview(ctx context.Context, groupID int64, limit int) ([]pgstore.ReviewQueueEntry, error) {
	if h.reviewList != nil {
		return h.reviewList(ctx, groupID, limit)
	}
	if h.pg == nil {
		return nil, fmt.Errorf("no postgres store configured")
	}
	return h.pg.ListPendingReviewQueue(ctx, groupID, limit)
}

func (h *Handler) resolveReviewRow(ctx context.Context, id, actorID int64, status string) (pgstore.ReviewQueueEntry, error) {
	if h.reviewResolve != nil {
		return h.reviewResolve(ctx, id, actorID, status)
	}
	if h.pg == nil {
		return pgstore.ReviewQueueEntry{}, fmt.Errorf("no postgres store configured")
	}
	return h.pg.ResolveReviewQueueEntry(ctx, id, actorID, status)
}

// resolveReviewQueueEntry applies one تایید/رد press. The entry is
// resolved ONLY as id + targetGroupID (court category 2): a stale or
// hand-made button naming another group's row is refused and that row
// is left untouched. The panel re-renders either way; a refusal is
// audited inside applyReviewDecision.
func (h *Handler) resolveReviewQueueEntry(ctx context.Context, lang locale.Lang, targetGroupID, actorID int64, idStr string, approve bool) (text, replyMarkup string) {
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		return h.renderReviewQueue(ctx, lang, targetGroupID)
	}
	if _, err := h.applyReviewDecision(ctx, targetGroupID, id, actorID, approve); err != nil && h.log != nil {
		h.log.Warn("review queue decision refused/failed", logger.Error(err),
			logger.Int64("group_id", targetGroupID), logger.Int64("entry_id", id))
	}
	return h.renderReviewQueue(ctx, lang, targetGroupID)
}

// applyReviewDecision is resolveReviewQueueEntry's core, shared with
// /resolveviolation and /ignoreviolation. groupID is the group whose
// queue is being acted on; the entry must belong to it.
//
// Store boundary: pgstore.ResolveReviewQueueEntry still resolves by
// id alone (shared/pgstore is outside this change's scope), so the
// id+group binding is verified here against the group's pending list
// BEFORE resolving — an entry's group never changes, so a verified
// id cannot drift to another group between check and resolve. The
// store-side follow-up is an atomic ResolveReviewQueueEntryInGroup
// (id + group_id in one UPDATE); until then this check is the gate
// and a row beyond reviewQueueVerifyLimit pending entries reads as
// not-found rather than resolving unverified.
//
// On approve, the target's CURRENT immunity in that group is
// re-checked before anything is resolved or published: a user who
// became VIP/admin/exempt since the entry was queued is not punished,
// the entry stays pending, and the refusal is audited. Published
// actions carry ActorID/Producer/AuthorID and are counted; a publish
// failure is returned, never reported as success.
func (h *Handler) applyReviewDecision(ctx context.Context, groupID, id, actorID int64, approve bool) (found bool, err error) {
	entries, err := h.listPendingReview(ctx, groupID, reviewQueueVerifyLimit)
	if err != nil {
		return false, err
	}
	var entry *pgstore.ReviewQueueEntry
	for i := range entries {
		if entries[i].ID == id {
			entry = &entries[i]
			break
		}
	}
	if entry == nil {
		// Wrong group, already resolved, or unknown id: refuse and
		// leave every row untouched. Audited, because probing
		// sequential ids across groups is exactly the abuse this
		// gate exists for.
		h.auditRefusal(ctx, groupID, actorID, 0, "review_queue_resolve", producerReviewQueue, "wrong_group_or_missing", false)
		return false, nil
	}

	if approve {
		if proceed, kind, unknown := h.gatePunitiveTarget(ctx, groupID, actorID, entry.UserID, "review_queue_approve", producerReviewQueue); !proceed {
			_ = kind
			_ = unknown
			return true, errReviewImmune
		}
	}

	status := "dismissed"
	if approve {
		status = "approved"
	}
	// Audit the decision BEFORE resolving/publishing: if the audit
	// write fails, nothing changes and no punishment is published.
	if err := h.writeAudit(ctx, pgstore.AuditEntry{
		GroupID: groupID, TargetID: entry.UserID, ActorID: actorID,
		Action:   "review_queue_" + status,
		Reason:   fmt.Sprintf("%s: entry %d %s (%s)", producerReviewQueue, id, status, entry.ViolationType),
		Metadata: map[string]any{"producer": producerReviewQueue, "entry_id": id, "outcome": status},
	}); err != nil {
		if h.log != nil {
			h.log.Error("review queue: audit write failed — decision not applied", logger.Error(err))
		}
		return true, fmt.Errorf("review queue audit: %w", err)
	}

	resolved, err := h.resolveReviewRow(ctx, id, actorID, status)
	if err != nil {
		return false, err
	}
	if resolved.GroupID != groupID {
		// Defensive: the pre-check makes this unreachable unless the
		// store contract changes under us. Never publish into a
		// group other than the one that was verified.
		if h.log != nil {
			h.log.Error("review queue: resolved entry group mismatch — not publishing",
				logger.Int64("expected_group_id", groupID), logger.Int64("entry_group_id", resolved.GroupID))
		}
		return true, fmt.Errorf("review queue: entry group mismatch")
	}

	if approve {
		v := models.Violation{
			Type:        models.ViolationType(resolved.ViolationType),
			Detail:      resolved.Detail,
			Severity:    resolved.Severity,
			Rule:        resolved.RuleName,
			RuleVersion: resolved.RuleVersion,
			Confidence:  resolved.Confidence,
		}
		te := models.TextEvent{ChatID: groupID, UserID: resolved.UserID, MessageID: resolved.MessageID}
		// policies stays nil: pgstore.ReviewQueueEntry has no
		// policy_key column (see git history); reconstructing one
		// needs a schema migration outside this scope.
		actions := models.BuildActionsFromViolations(h.langFor(ctx, groupID), te, []models.Violation{v}, nil)
		published, failed := 0, 0
		for _, action := range actions {
			action.ActorID = actorID
			action.Producer = producerReviewQueue
			action.AuthorID = resolved.UserID
			action.DecisionID = fmt.Sprintf("review:%d:%d", groupID, id)
			if err := h.publishChecked(ctx, action); err != nil {
				failed++
				if h.log != nil {
					h.log.Warn("review queue: action publish failed", logger.Error(err),
						logger.String("action", string(action.Action)), logger.Int64("group_id", groupID))
				}
				continue
			}
			published++
		}
		if failed > 0 {
			return true, fmt.Errorf("review queue: %d of %d actions failed to publish", failed, len(actions))
		}
		_ = published
	}
	return true, nil
}
