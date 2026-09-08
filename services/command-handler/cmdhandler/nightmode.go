// Package cmdhandler's nightmode.go implements the user-facing daily
// "Auto Lock" schedule. The stable command ID remains nightmode for backward
// compatibility, but timezone selection is derived from the group's language.
package cmdhandler

import (
	"context"
	"strings"
	"time"

	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// timezoneForGroupLanguage delegates to shared/locale.TimezoneForLanguage —
// moved there 2026-08-27 so events-manager's welcome-message date/time
// rendering can share the exact same language→timezone mapping instead of
// forking its own copy. Kept as a thin wrapper so every existing call site
// in this package (and the exported TimezoneForGroupLanguage below, which
// tests/unit depends on) stays unchanged.
func timezoneForGroupLanguage(lang locale.Lang) string {
	return locale.TimezoneForLanguage(lang)
}

// handleNightModeCommand sets the schedule. Exactly two whole hours are
// accepted; users never need to know or type an IANA timezone name.
func (h *Handler) handleNightModeCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	args := strings.Fields(event.Args)

	// Keep the old "/nightmode off" form as a compatibility path while the
	// documented command is now RemAutoLock / حذف قفل خودکار.
	if len(args) == 1 && strings.EqualFold(args[0], "off") {
		h.handleRemoveAutoLockCommand(ctx, event)
		return
	}
	if len(args) != 2 {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.autolock_usage"))
		return
	}

	startHour, err1 := commands.Atoi(args[0])
	endHour, err2 := commands.Atoi(args[1])
	if err1 != nil || err2 != nil || startHour < 0 || startHour > 23 || endHour < 0 || endHour > 23 || startHour == endHour {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.autolock_usage"))
		return
	}

	if _, err := h.applyNightModeSchedule(ctx, event.ChatID, startHour, endHour, lang); err != nil {
		h.log.Error("auto lock: enable failed", logger.Error(err))
		return
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.autolock_on", startHour, endHour))
}

// applyNightModeSchedule writes the auto-lock window and (re)schedules the
// next transition — the exact same write handleNightModeCommand (the typed
// «تنظیم قفل خودکان») already performs, extracted 2026-09-03 so
// paneladvnightmode.go's panel controls call the identical logic rather
// than a second copy of it.
func (h *Handler) applyNightModeSchedule(ctx context.Context, groupID int64, startHour, endHour int, lang locale.Lang) (*groupsettings.Snapshot, error) {
	tz := timezoneForGroupLanguage(lang)
	after, err := h.settings.UpdateSettings(ctx, groupID, func(s *groupsettings.Settings) {
		s.NightModeEnabled = true
		s.NightModeStartHour = startHour
		s.NightModeEndHour = endHour
		s.NightModeTimezone = tz
	})
	if err != nil {
		return nil, err
	}

	if h.sched != nil {
		nextAt, shouldLock := models.NextNightModeTransition(time.Now(), startHour, endHour, tz)
		task := models.NightModeCheckTask{
			GroupID: groupID, ShouldLock: shouldLock,
			StartHour: startHour, EndHour: endHour, Timezone: tz,
		}
		if err := h.sched.Schedule(ctx, models.TaskTypeNightModeCheck, task, nextAt); err != nil {
			h.log.Warn("auto lock: schedule failed", logger.Error(err))
		}
		// Found 2026-08-15: NextNightModeTransition only ever schedules the
		// *next* boundary crossing — configuring a window "now" already
		// inside (e.g. setting 23-7 at 23:30) used to leave the group open
		// until the following night's transition instead of locking
		// immediately. shouldLock=false for the computed next transition
		// means that transition is a reopen, which only makes sense if the
		// group is supposed to be locked right now — so apply that lock
		// immediately instead of waiting for it.
		if !shouldLock {
			lock := models.ActionRequest{GroupID: groupID, Action: models.ActionLockGroup, Reason: "auto lock: window active at configuration time"}
			h.publishBestEffort(ctx, lock.ActionSubject(), lock)
		}
	}
	return after, nil
}

func (h *Handler) handleRemoveAutoLockCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	if _, err := h.disableNightMode(ctx, event.ChatID); err != nil {
		h.log.Error("auto lock: disable failed", logger.Error(err))
		return
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.autolock_off"))
}

// disableNightMode turns the schedule off — the exact same write
// handleRemoveAutoLockCommand (the typed «حذف قفل خودکار») already
// performs, extracted 2026-09-03 so paneladvnightmode.go's panel Disable
// button calls the identical logic (including the "reopen immediately if
// the group happened to be inside its locked window" fix) rather than a
// second copy of it.
func (h *Handler) disableNightMode(ctx context.Context, groupID int64) (*groupsettings.Snapshot, error) {
	// Found 2026-08-15: removing the schedule only ever flipped
	// NightModeEnabled off — if the group happened to be inside its locked
	// window at that moment, it stayed locked forever (no pending task ever
	// runs again to reopen it, since the chain stops the next time it checks
	// s.NightModeEnabled). Read the current window before disabling it so we
	// know whether an explicit reopen is needed.
	wasLocked := false
	if before, err := h.settings.Get(ctx, groupID); err == nil && before.Settings.NightModeEnabled {
		_, shouldLock := models.NextNightModeTransition(time.Now(), before.Settings.NightModeStartHour, before.Settings.NightModeEndHour, before.Settings.NightModeTimezone)
		wasLocked = !shouldLock
	}

	after, err := h.settings.UpdateSettings(ctx, groupID, func(s *groupsettings.Settings) {
		s.NightModeEnabled = false
	})
	if err != nil {
		return nil, err
	}

	if wasLocked {
		reopen := models.ActionRequest{GroupID: groupID, Action: models.ActionReopenGroup, Reason: "auto lock: schedule removed while active"}
		h.publishBestEffort(ctx, reopen.ActionSubject(), reopen)
	}
	return after, nil
}

func (h *Handler) handleAutoLockStatusCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	snap, err := h.settings.Get(ctx, event.ChatID)
	if err != nil {
		h.log.Error("auto lock: status failed", logger.Error(err))
		return
	}
	if !snap.Settings.NightModeEnabled {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.autolock_status_off"))
		return
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.autolock_status_on", snap.Settings.NightModeStartHour, snap.Settings.NightModeEndHour))
}

// Exported for focused cross-package regression tests.
func TimezoneForGroupLanguage(lang locale.Lang) string { return timezoneForGroupLanguage(lang) }
