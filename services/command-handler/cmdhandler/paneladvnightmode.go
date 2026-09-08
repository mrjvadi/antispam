package cmdhandler

import (
	"context"
	"strconv"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
)

// paneladvnightmode.go makes «قفل خودکار» (auto-lock / night mode) a real
// control: an Enable/Disable button and, once on, two ◀ hour ▶ steppers for
// the start/end of the locked window — reusing nightmode.go's own
// applyNightModeSchedule/disableNightMode (the exact functions
// handleNightModeCommand/handleRemoveAutoLockCommand already call) so the
// panel and the typed «تنظیم قفل خودکار»/«حذف قفل خودکار» commands can never
// write this differently, immediate-lock/reopen side effect included.
//
// defaultNightStartHour/defaultNightEndHour (2026-09-03) is what pressing
// Enable seeds the window with, when the group has never configured one —
// 23:00-07:00 is the ordinary "overnight" window DigiAnti's own docs use as
// their example, not a value this codebase enforces anywhere else.
const (
	defaultNightStartHour = 23
	defaultNightEndHour   = 7
)

// stepHourAvoiding steps an hour-of-day (0-23) one unit in dir, wrapping
// past midnight, while never landing on avoid — the other boundary of the
// window, which handleNightModeCommand's own validation already rejects
// (startHour == endHour). 24 is an absolute upper bound on iterations (one
// full lap of the clock), so this always terminates.
func stepHourAvoiding(current int, dir string, avoid int) int {
	next := current
	for i := 0; i < 24; i++ {
		if dir == "inc" {
			next = (next + 1) % 24
		} else {
			next = (next + 23) % 24
		}
		if next != avoid {
			return next
		}
	}
	return current
}

func (h *Handler) renderNightModeEditScreen(lang locale.Lang, settings groupsettings.Settings) (text, markup string) {
	rows := make([][]inlineButton, 0, 4)
	var body string
	if settings.NightModeEnabled {
		body = locale.T(lang, "cmd.panel_adv_info_night_mode_on", settings.NightModeStartHour, settings.NightModeEndHour)
		rows = append(rows, []inlineButton{{Text: locale.TPlain(lang, "cmd.panel_adv_disable"), CallbackData: panelAdvNightPrefix + "toggle"}})
		rows = append(rows, stepperRow(
			locale.TPlain(lang, "cmd.panel_adv_night_start_label")+": "+strconv.Itoa(settings.NightModeStartHour),
			panelAdvNightPrefix+"start:dec", panelAdvNightPrefix+"noop", panelAdvNightPrefix+"start:inc",
		))
		rows = append(rows, stepperRow(
			locale.TPlain(lang, "cmd.panel_adv_night_end_label")+": "+strconv.Itoa(settings.NightModeEndHour),
			panelAdvNightPrefix+"end:dec", panelAdvNightPrefix+"noop", panelAdvNightPrefix+"end:inc",
		))
	} else {
		body = locale.T(lang, "cmd.panel_adv_info_night_mode_off")
		rows = append(rows, []inlineButton{{Text: locale.TPlain(lang, "cmd.panel_adv_enable"), CallbackData: panelAdvNightPrefix + "toggle"}})
	}
	rows = append(rows, advInfoBack(lang))
	return body, marshalKeyboard(rows)
}

// handleNightModeEditRoute applies one press from renderNightModeEditScreen.
func (h *Handler) handleNightModeEditRoute(ctx context.Context, lang locale.Lang, targetGroupID, actorID int64, data string) (text, markup, toast string, handled bool) {
	rest := strings.TrimPrefix(data, panelAdvNightPrefix)

	snap, err := h.settings.Get(ctx, targetGroupID)
	if err != nil {
		return "", "", locale.TPlain(lang, "cmd.panel_error"), true
	}

	switch {
	case rest == "noop":
		text, markup = h.renderNightModeEditScreen(lang, snap.Settings)
		return text, markup, "", true

	case rest == "toggle":
		if snap.Settings.NightModeEnabled {
			after, err := h.disableNightMode(ctx, targetGroupID)
			if err != nil {
				h.log.Error("panel: night mode disable failed", logger.Error(err), logger.Int64("group_id", targetGroupID))
				return "", "", locale.TPlain(lang, "cmd.panel_error"), true
			}
			text, markup = h.renderNightModeEditScreen(lang, after.Settings)
			return text, markup, locale.TPlain(lang, "cmd.autolock_off"), true
		}
		start, end := defaultNightStartHour, defaultNightEndHour
		if snap.Settings.NightModeStartHour != snap.Settings.NightModeEndHour {
			// Reuse whatever window this group had configured before (an
			// earlier enable/disable cycle), same "don't forget the admin's
			// own last choice" convention forced-join's own OFF button
			// keeps for its channel value.
			start, end = snap.Settings.NightModeStartHour, snap.Settings.NightModeEndHour
		}
		after, err := h.applyNightModeSchedule(ctx, targetGroupID, start, end, lang)
		if err != nil {
			h.log.Error("panel: night mode enable failed", logger.Error(err), logger.Int64("group_id", targetGroupID))
			return "", "", locale.TPlain(lang, "cmd.panel_error"), true
		}
		text, markup = h.renderNightModeEditScreen(lang, after.Settings)
		return text, markup, locale.T(lang, "cmd.autolock_on", start, end), true

	case rest == "start:inc" || rest == "start:dec":
		if !snap.Settings.NightModeEnabled {
			return "", "", "", false
		}
		dir := strings.TrimPrefix(rest, "start:")
		newStart := stepHourAvoiding(snap.Settings.NightModeStartHour, dir, snap.Settings.NightModeEndHour)
		after, err := h.applyNightModeSchedule(ctx, targetGroupID, newStart, snap.Settings.NightModeEndHour, lang)
		if err != nil {
			h.log.Error("panel: night mode start hour update failed", logger.Error(err), logger.Int64("group_id", targetGroupID))
			return "", "", locale.TPlain(lang, "cmd.panel_error"), true
		}
		text, markup = h.renderNightModeEditScreen(lang, after.Settings)
		return text, markup, locale.TPlain(lang, "cmd.panel_adv_night_start_label") + ": " + strconv.Itoa(newStart), true

	case rest == "end:inc" || rest == "end:dec":
		if !snap.Settings.NightModeEnabled {
			return "", "", "", false
		}
		dir := strings.TrimPrefix(rest, "end:")
		newEnd := stepHourAvoiding(snap.Settings.NightModeEndHour, dir, snap.Settings.NightModeStartHour)
		after, err := h.applyNightModeSchedule(ctx, targetGroupID, snap.Settings.NightModeStartHour, newEnd, lang)
		if err != nil {
			h.log.Error("panel: night mode end hour update failed", logger.Error(err), logger.Int64("group_id", targetGroupID))
			return "", "", locale.TPlain(lang, "cmd.panel_error"), true
		}
		text, markup = h.renderNightModeEditScreen(lang, after.Settings)
		return text, markup, locale.TPlain(lang, "cmd.panel_adv_night_end_label") + ": " + strconv.Itoa(newEnd), true
	}

	return "", "", "", false
}
