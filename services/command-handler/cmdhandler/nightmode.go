// Package cmdhandler's nightmode.go: /nightmode (plan 008 §11.2).
package cmdhandler

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// handleNightModeCommand: "/nightmode off" disables; "/nightmode <start>
// <end> [timezone]" enables (start/end are 0-23, timezone an IANA name
// defaulting to UTC) and schedules the first transition.
func (h *Handler) handleNightModeCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	args := strings.Fields(event.Args)
	if len(args) == 0 {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.nightmode_usage"))
		return
	}

	if strings.EqualFold(args[0], "off") {
		if _, err := h.settings.UpdateSettings(ctx, event.ChatID, func(s *groupsettings.Settings) {
			s.NightModeEnabled = false
		}); err != nil {
			h.log.Error("nightmode: disable failed", logger.Error(err))
			return
		}
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.nightmode_off"))
		return
	}

	if len(args) < 2 {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.nightmode_usage"))
		return
	}
	startHour, err1 := strconv.Atoi(args[0])
	endHour, err2 := strconv.Atoi(args[1])
	if err1 != nil || err2 != nil || startHour < 0 || startHour > 23 || endHour < 0 || endHour > 23 {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.nightmode_usage"))
		return
	}

	tz := "UTC"
	if len(args) >= 3 {
		if _, err := time.LoadLocation(args[2]); err != nil {
			h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.nightmode_bad_tz"))
			return
		}
		tz = args[2]
	}

	if _, err := h.settings.UpdateSettings(ctx, event.ChatID, func(s *groupsettings.Settings) {
		s.NightModeEnabled = true
		s.NightModeStartHour = startHour
		s.NightModeEndHour = endHour
		s.NightModeTimezone = tz
	}); err != nil {
		h.log.Error("nightmode: enable failed", logger.Error(err))
		return
	}

	if h.sched != nil {
		nextAt, shouldLock := models.NextNightModeTransition(time.Now(), startHour, endHour, tz)
		if err := h.sched.Schedule(ctx, models.TaskTypeNightModeCheck, models.NightModeCheckTask{GroupID: event.ChatID, ShouldLock: shouldLock}, nextAt); err != nil {
			h.log.Warn("nightmode: schedule failed", logger.Error(err))
		}
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.nightmode_on", startHour, endHour, tz))
}
