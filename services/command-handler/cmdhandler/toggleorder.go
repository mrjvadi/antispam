package cmdhandler

import (
	"context"

	"github.com/mrjvadi/antispamV2/shared/logger"
)

// toggleorder.go floats the toggles a group actually uses to the top of its
// panel (2026-08-22 user request: "براساس تعداد کلیک دکمه ها تغییر کنه یعنی
// بیشترین استفاده ها بیاد اول").
//
// The catalogue has 53 locks. Most groups care about five or six of them,
// and which five differs per group — so a fixed order means almost every
// admin pages past things they will never touch to reach the one they
// always touch. Press counts are the cheapest honest signal for that, and
// they are per group for the same reason: one group's habits must not
// reorder another's panel.
//
// Ordering is a *view* concern only. It never changes which toggles exist,
// what they do, or what any of them is set to.

// orderedToggles returns toggles with this group's most-pressed ones first,
// everything else following in its original catalogue order.
//
// Fails open in every direction: no Redis, an error, or no history at all
// yields the static order unchanged. A panel with its buttons in the
// default order is completely usable; a panel that fails to render is not.
func (h *Handler) orderedToggles(ctx context.Context, groupID int64, toggles []panelToggle) []panelToggle {
	if h.redis == nil || groupID == 0 || len(toggles) < 2 {
		return toggles
	}
	ranked, err := h.redis.ToggleUsageOrder(ctx, groupID)
	if err != nil {
		h.log.Warn("panel: toggle usage read failed — using default order",
			logger.Error(err), logger.Int64("group_id", groupID))
		return toggles
	}
	if len(ranked) == 0 {
		return toggles
	}

	// rank[key] is the position a pressed toggle earned. Absent keys keep
	// their catalogue position, behind every ranked one.
	rank := make(map[string]int, len(ranked))
	for i, key := range ranked {
		rank[key] = i
	}

	out := make([]panelToggle, 0, len(toggles))
	// Ranked first, in press order.
	for _, key := range ranked {
		for _, t := range toggles {
			if t.Key == key {
				out = append(out, t)
				break
			}
		}
	}
	// Then everything never pressed, in its original order — a stable
	// arrangement matters more than a clever one: an admin who has learned
	// where something sits should not find it moved because an unrelated
	// button was pressed.
	for _, t := range toggles {
		if _, ok := rank[t.Key]; !ok {
			out = append(out, t)
		}
	}
	return out
}

// toggleSectionPageOf reports which page a key falls on within an
// already-ordered list.
//
// This must be computed from the same ordered slice the panel renders, not
// from the static catalogue: with usage ordering on, a toggle's page moves,
// and re-rendering "the page we were on" from the static index would jump
// the admin to a different page every time they pressed something.
func toggleSectionPageOf(toggles []panelToggle, key string) int {
	for i, t := range toggles {
		if t.Key == key {
			return i / panelTogglePageSize
		}
	}
	return 0
}

// recordTogglePress counts one press so the ordering can learn from it.
//
// Called AFTER the page has been rendered, never before (2026-08-22 user
// correction: "تغییر دکمه ها براساس کلیک رو نمیخواد همون لحظه انجام بدی").
// Recording first meant the very press an admin made re-ranked the list
// under their finger, so the button they had just aimed at jumped somewhere
// else in the same redraw. The count still lands; it simply takes effect the
// next time the section is opened.
//
// Best-effort: a lost count is a slightly staler order, nothing more.
func (h *Handler) recordTogglePress(ctx context.Context, groupID int64, key string) {
	if h.redis == nil || groupID == 0 {
		return
	}
	if err := h.redis.RecordToggleUse(ctx, groupID, key); err != nil {
		h.log.Warn("panel: toggle usage write failed", logger.Error(err),
			logger.Int64("group_id", groupID), logger.String("key", key))
	}
}
