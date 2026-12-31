package cmdhandler

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// paneladvgroupcleanup.go replaces «پاکسازی گروه»'s old static-guidance
// screen (paneladvanced.go's own "«پاکسازی» ... is real and working ... so
// this stays guidance" comment, now stale — see this file) with a real
// control: up to maxGroupCleanupSlots daily hour-of-day slots, each one a
// self-rescheduling models.TaskTypeGroupCleanup chain (action-worker's
// groupcleanup.go actually executes it). Ships disabled by default: an
// empty GroupCleanupHours means no task is ever scheduled for a group that
// never opens this screen — see groupsettings.Settings.GroupCleanupHours's
// own doc comment.
//
// Every press here commits immediately, the same "no separate confirm
// step" convention every other 2026-09-03 editable screen uses
// (paneladvnightmode.go, paneladvtextlength.go) — there is deliberately no
// "pending, unconfirmed slot" state to track, since this panel has no
// server-side session beyond the settings document itself
// (panellifetime.go's own doc comment on why: no free-form input at all).
// Adding a slot picks the smallest hour not already configured; each
// existing slot then has its own ◀ HH:00 ▶ stepper (panelstepper.go) to
// move it and a remove button — the same pattern applyNightModeSchedule /
// stepHourAvoiding already establish for a single window, generalized here
// to avoid every OTHER configured hour rather than just one.

// maxGroupCleanupSlots is the product's explicit "up to 5" cap.
const maxGroupCleanupSlots = 5

// defaultGroupCleanupHour is where the search for a free hour starts when
// a slot is added — 4 (04:00) is chosen as a plausible low-traffic hour,
// the same reasoning defaultNightStartHour/EndHour's own doc comment gives
// for its 23/7 window, not a value this codebase enforces anywhere else.
const defaultGroupCleanupHour = 4

func (h *Handler) renderGroupCleanupEditScreen(lang locale.Lang, settings groupsettings.Settings) (text, markup string) {
	hours := append([]int(nil), settings.GroupCleanupHours...)
	sort.Ints(hours)

	rows := make([][]inlineButton, 0, len(hours)+2)
	for _, hour := range hours {
		label := fmt.Sprintf("%02d:00", hour)
		rows = append(rows, stepperRow(
			label,
			panelAdvCleanupPrefix+"hour:"+strconv.Itoa(hour)+":dec",
			panelAdvCleanupPrefix+"noop",
			panelAdvCleanupPrefix+"hour:"+strconv.Itoa(hour)+":inc",
		))
		rows = append(rows, []inlineButton{{
			Text:         locale.TPlain(lang, "cmd.panel_adv_cleanup_remove"),
			CallbackData: panelAdvCleanupPrefix + "remove:" + strconv.Itoa(hour),
		}})
	}
	if len(hours) < maxGroupCleanupSlots {
		rows = append(rows, []inlineButton{{
			Text:         locale.TPlain(lang, "cmd.panel_adv_cleanup_add"),
			CallbackData: panelAdvCleanupPrefix + "add",
		}})
	}
	rows = append(rows, advInfoBack(lang))

	var body string
	if len(hours) == 0 {
		body = locale.T(lang, "cmd.panel_adv_info_group_cleanup_off")
	} else {
		times := make([]string, 0, len(hours))
		for _, hour := range hours {
			times = append(times, fmt.Sprintf("%02d:00", hour))
		}
		body = locale.T(lang, "cmd.panel_adv_info_group_cleanup_on", len(hours), strings.Join(times, "، "))
	}
	return body, marshalKeyboard(rows)
}

// firstFreeCleanupHour returns the smallest hour (0-23) not already in
// hours, searching outward from defaultGroupCleanupHour — always
// terminates within 24 steps and always finds one, since the caller never
// calls this once len(hours) == maxGroupCleanupSlots (5 < 24).
func firstFreeCleanupHour(hours []int) int {
	used := make(map[int]bool, len(hours))
	for _, h := range hours {
		used[h] = true
	}
	for i := 0; i < 24; i++ {
		candidate := (defaultGroupCleanupHour + i) % 24
		if !used[candidate] {
			return candidate
		}
	}
	return defaultGroupCleanupHour // unreachable: len(hours) < 24 always holds
}

// stepHourAvoidingSet generalizes paneladvnightmode.go's stepHourAvoiding
// to a whole set of hours to avoid (every OTHER configured slot) instead
// of just one boundary — same wrap/24-iteration-cap termination guarantee.
func stepHourAvoidingSet(current int, dir string, avoid map[int]bool) int {
	next := current
	for i := 0; i < 24; i++ {
		if dir == "inc" {
			next = (next + 1) % 24
		} else {
			next = (next + 23) % 24
		}
		if !avoid[next] {
			return next
		}
	}
	return current
}

// groupCleanupTimezone returns the group's already-configured cleanup
// timezone, or seeds it from the group's language the first time a slot
// is ever added — mirrors timezoneForGroupLanguage's role in
// applyNightModeSchedule exactly.
func groupCleanupTimezone(settings groupsettings.Settings, lang locale.Lang) string {
	if settings.GroupCleanupTimezone != "" {
		return settings.GroupCleanupTimezone
	}
	return timezoneForGroupLanguage(lang)
}

// scheduleGroupCleanupSlot starts (or restarts, after an hour change) one
// slot's self-rescheduling chain — the command-handler-side half of
// action-worker's handleGroupCleanupTask. No dedup key: the settings
// mutation that precedes every call site already guarantees at most one
// live hour value per slot, the same "the write path itself prevents
// duplicates" reasoning applyNightModeSchedule relies on for its own
// single window (see this file's own package doc comment for why a
// literal WithDedupKey would be actively wrong for a self-rescheduling
// chain like this one).
func (h *Handler) scheduleGroupCleanupSlot(ctx context.Context, groupID int64, hour int, tz string) {
	if h.sched == nil {
		return
	}
	task := models.GroupCleanupTask{GroupID: groupID, Hour: hour, Timezone: tz}
	nextAt := models.NextDailyHourOccurrence(time.Now(), hour, tz)
	if err := h.sched.Schedule(ctx, models.TaskTypeGroupCleanup, task, nextAt); err != nil {
		h.log.Warn("panel: group cleanup schedule failed", logger.Error(err), logger.Int64("group_id", groupID), logger.Int("hour", hour))
	}
}

// handleGroupCleanupEditRoute applies one press from
// renderGroupCleanupEditScreen.
func (h *Handler) handleGroupCleanupEditRoute(ctx context.Context, lang locale.Lang, targetGroupID, actorID int64, data string) (text, markup, toast string, handled bool) {
	rest := strings.TrimPrefix(data, panelAdvCleanupPrefix)

	snap, err := h.settings.Get(ctx, targetGroupID)
	if err != nil {
		return "", "", locale.TPlain(lang, "cmd.panel_error"), true
	}

	switch {
	case rest == "noop":
		text, markup = h.renderGroupCleanupEditScreen(lang, snap.Settings)
		return text, markup, "", true

	case rest == "add":
		current := snap.Settings.GroupCleanupHours
		if len(current) >= maxGroupCleanupSlots {
			text, markup = h.renderGroupCleanupEditScreen(lang, snap.Settings)
			return text, markup, locale.TPlain(lang, "cmd.panel_adv_cleanup_max_reached"), true
		}
		hour := firstFreeCleanupHour(current)
		tz := groupCleanupTimezone(snap.Settings, lang)
		after, err := h.settings.UpdateSettings(ctx, targetGroupID, func(s *groupsettings.Settings) {
			s.GroupCleanupHours = append(append([]int(nil), s.GroupCleanupHours...), hour)
			sort.Ints(s.GroupCleanupHours)
			s.GroupCleanupTimezone = tz
		})
		if err != nil {
			h.log.Error("panel: group cleanup add slot failed", logger.Error(err), logger.Int64("group_id", targetGroupID))
			return "", "", locale.TPlain(lang, "cmd.panel_error"), true
		}
		h.scheduleGroupCleanupSlot(ctx, targetGroupID, hour, tz)
		text, markup = h.renderGroupCleanupEditScreen(lang, after.Settings)
		if err := h.writeGroupCleanupAudit(ctx, targetGroupID, actorID, "add", hour); err != nil {
			return text, markup, auditFailureText(lang), true
		}
		return text, markup, locale.TPlain(lang, "cmd.panel_adv_cleanup_added"), true

	case strings.HasPrefix(rest, "remove:"):
		hour, perr := strconv.Atoi(strings.TrimPrefix(rest, "remove:"))
		if perr != nil {
			return "", "", "", false
		}
		after, err := h.settings.UpdateSettings(ctx, targetGroupID, func(s *groupsettings.Settings) {
			kept := make([]int, 0, len(s.GroupCleanupHours))
			for _, h := range s.GroupCleanupHours {
				if h != hour {
					kept = append(kept, h)
				}
			}
			s.GroupCleanupHours = kept
		})
		if err != nil {
			h.log.Error("panel: group cleanup remove slot failed", logger.Error(err), logger.Int64("group_id", targetGroupID))
			return "", "", locale.TPlain(lang, "cmd.panel_error"), true
		}
		// No explicit unschedule call: this slot's already-pending task
		// will see (groupCleanupTaskMatchesSettings) that its hour is no
		// longer configured the next time it fires, do nothing, and not
		// reschedule — the same "chain simply stops" idiom
		// handleNightModeCheckTask's own doc comment describes.
		text, markup = h.renderGroupCleanupEditScreen(lang, after.Settings)
		if err := h.writeGroupCleanupAudit(ctx, targetGroupID, actorID, "remove", hour); err != nil {
			return text, markup, auditFailureText(lang), true
		}
		return text, markup, locale.TPlain(lang, "cmd.panel_adv_cleanup_removed"), true

	case strings.HasPrefix(rest, "hour:"):
		body := strings.TrimPrefix(rest, "hour:")
		parts := strings.SplitN(body, ":", 2)
		if len(parts) != 2 {
			return "", "", "", false
		}
		oldHour, perr := strconv.Atoi(parts[0])
		if perr != nil || (parts[1] != "inc" && parts[1] != "dec") {
			return "", "", "", false
		}
		avoid := make(map[int]bool, len(snap.Settings.GroupCleanupHours))
		found := false
		for _, existing := range snap.Settings.GroupCleanupHours {
			if existing == oldHour {
				found = true
				continue
			}
			avoid[existing] = true
		}
		if !found {
			// Stale button (slot already removed from another session) —
			// just redraw the current, real state.
			text, markup = h.renderGroupCleanupEditScreen(lang, snap.Settings)
			return text, markup, "", true
		}
		newHour := stepHourAvoidingSet(oldHour, parts[1], avoid)
		tz := groupCleanupTimezone(snap.Settings, lang)
		after, err := h.settings.UpdateSettings(ctx, targetGroupID, func(s *groupsettings.Settings) {
			for i, existing := range s.GroupCleanupHours {
				if existing == oldHour {
					s.GroupCleanupHours[i] = newHour
					break
				}
			}
			sort.Ints(s.GroupCleanupHours)
			s.GroupCleanupTimezone = tz
		})
		if err != nil {
			h.log.Error("panel: group cleanup hour update failed", logger.Error(err), logger.Int64("group_id", targetGroupID))
			return "", "", locale.TPlain(lang, "cmd.panel_error"), true
		}
		// Reconfiguring a slot's hour starts a new schedule chain for it,
		// same reasoning as applyNightModeSchedule's own doc comment: the
		// old chain (still pending for oldHour) will see the mismatch next
		// time it fires and stop itself rather than double-fire.
		h.scheduleGroupCleanupSlot(ctx, targetGroupID, newHour, tz)
		text, markup = h.renderGroupCleanupEditScreen(lang, after.Settings)
		if err := h.writeGroupCleanupAudit(ctx, targetGroupID, actorID, "move", newHour); err != nil {
			return text, markup, auditFailureText(lang), true
		}
		return text, markup, fmt.Sprintf("%02d:00", newHour), true
	}

	return "", "", "", false
}

func (h *Handler) writeGroupCleanupAudit(ctx context.Context, groupID, actorID int64, action string, hour int) error {
	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID: groupID, ActorID: actorID,
		Action: "group_cleanup_slot:" + action,
		Reason: fmt.Sprintf("panel: group cleanup slot %s: %02d:00", action, hour),
		Metadata: map[string]any{
			"hour": hour, "source": "panel",
		},
	}); err != nil {
		return err
	}
	return nil
}
