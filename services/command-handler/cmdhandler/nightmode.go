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

// timezoneForGroupLanguage deliberately chooses a stable IANA timezone rather
// than a numeric offset, so daylight-saving transitions remain correct. The
// repository currently ships fa/en catalogs; the extra mappings make the
// behavior sensible when another existing command language gains a catalog.
func timezoneForGroupLanguage(lang locale.Lang) string {
	base := strings.ToLower(string(lang))
	if i := strings.IndexAny(base, "-_"); i >= 0 {
		base = base[:i]
	}
	switch base {
	case "fa":
		return "Asia/Tehran"
	case "tr":
		return "Europe/Istanbul"
	case "ar":
		return "Asia/Riyadh"
	case "ru":
		return "Europe/Moscow"
	default:
		return "UTC"
	}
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

	tz := timezoneForGroupLanguage(lang)
	if _, err := h.settings.UpdateSettings(ctx, event.ChatID, func(s *groupsettings.Settings) {
		s.NightModeEnabled = true
		s.NightModeStartHour = startHour
		s.NightModeEndHour = endHour
		s.NightModeTimezone = tz
	}); err != nil {
		h.log.Error("auto lock: enable failed", logger.Error(err))
		return
	}

	if h.sched != nil {
		nextAt, shouldLock := models.NextNightModeTransition(time.Now(), startHour, endHour, tz)
		task := models.NightModeCheckTask{
			GroupID: event.ChatID, ShouldLock: shouldLock,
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
			lock := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionLockGroup, Reason: "auto lock: window active at configuration time"}
			h.publishBestEffort(ctx, lock.ActionSubject(), lock)
		}
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.autolock_on", startHour, endHour))
}

func (h *Handler) handleRemoveAutoLockCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)

	// Found 2026-08-15: removing the schedule only ever flipped
	// NightModeEnabled off — if the group happened to be inside its locked
	// window at that moment, it stayed locked forever (no pending task ever
	// runs again to reopen it, since the chain stops the next time it checks
	// s.NightModeEnabled). Read the current window before disabling it so we
	// know whether an explicit reopen is needed.
	wasLocked := false
	if before, err := h.settings.Get(ctx, event.ChatID); err == nil && before.Settings.NightModeEnabled {
		_, shouldLock := models.NextNightModeTransition(time.Now(), before.Settings.NightModeStartHour, before.Settings.NightModeEndHour, before.Settings.NightModeTimezone)
		wasLocked = !shouldLock
	}

	if _, err := h.settings.UpdateSettings(ctx, event.ChatID, func(s *groupsettings.Settings) {
		s.NightModeEnabled = false
	}); err != nil {
		h.log.Error("auto lock: disable failed", logger.Error(err))
		return
	}

	if wasLocked {
		reopen := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionReopenGroup, Reason: "auto lock: schedule removed while active"}
		h.publishBestEffort(ctx, reopen.ActionSubject(), reopen)
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.autolock_off"))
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
