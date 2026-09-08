package cmdhandler

import (
	"context"
	"strconv"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/enumwords"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// paneladvwarn.go makes «تنظیم اخطار» a real control: a ◀ limit ▶ stepper,
// an اخطار/سکوت/مسدود/حذف mode radio (the same panelLockModeOrder
// vocabulary panellockmode.go's own lockModeRow already uses for every
// lock's action picker — one vocabulary for "what happens" across the
// whole panel), and — only once the mode is سکوت (mute) — a ◀ duration ▶
// stepper, reusing panellockmode.go's own lockModeDurationSteps/
// stepDuration exactly rather than inventing a second duration ladder.
//
// warnLimitLadder is this project's usual "adjustable means steps through
// a fixed sane list" convention (see panelstepper.go's own doc comment),
// not a validation ceiling — commands.SetWarnLimit still accepts any
// integer >= 1 typed directly.
var warnLimitLadder = []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 12, 15, 20, 25, 30}

func (h *Handler) renderWarnSettingsEditScreen(lang locale.Lang, settings groupsettings.Settings) (text, markup string) {
	action, secs := settings.EffectiveWarnLimitAction()
	actionLabel, _ := enumwords.DisplayWord("lock_mode", string(lang), string(action))
	body := locale.T(lang, "cmd.panel_adv_info_warn_settings", settings.WarnLimit, actionLabel, humanDuration(lang, secs))

	rows := [][]inlineButton{
		stepperRow(
			locale.TPlain(lang, "cmd.panel_adv_warn_limit_label")+": "+strconv.Itoa(settings.WarnLimit),
			panelAdvWarnPrefix+"limit:dec", panelAdvWarnPrefix+"noop", panelAdvWarnPrefix+"limit:inc",
		),
	}

	modeRow := make([]inlineButton, 0, len(panelLockModeOrder))
	currentMode := "delete"
	for mode, a := range lockModeAction {
		if a == action {
			currentMode = mode
		}
	}
	for _, mode := range panelLockModeOrder {
		label, _ := enumwords.DisplayWord("lock_mode", string(lang), mode)
		if label == "" {
			label = mode
		}
		if mode == currentMode {
			label = "✅ " + label
		}
		modeRow = append(modeRow, inlineButton{Text: label, CallbackData: panelAdvWarnPrefix + "mode:" + mode})
	}
	rows = append(rows, modeRow)

	if action == models.PolicyActionMute {
		rows = append(rows, stepperRow(
			humanDuration(lang, secs),
			panelAdvWarnPrefix+"dur:dec", panelAdvWarnPrefix+"noop", panelAdvWarnPrefix+"dur:inc",
		))
	}

	rows = append(rows, advInfoBack(lang))
	return body, marshalKeyboard(rows)
}

// handleWarnSettingsEditRoute applies one press from renderWarnSettingsEditScreen.
func (h *Handler) handleWarnSettingsEditRoute(ctx context.Context, lang locale.Lang, targetGroupID, actorID int64, data string) (text, markup, toast string, handled bool) {
	rest := strings.TrimPrefix(data, panelAdvWarnPrefix)

	switch {
	case rest == "noop":
		snap, err := h.settings.Get(ctx, targetGroupID)
		if err != nil {
			return "", "", "", false
		}
		text, markup = h.renderWarnSettingsEditScreen(lang, snap.Settings)
		return text, markup, "", true

	case rest == "limit:inc" || rest == "limit:dec":
		snap, err := h.settings.Get(ctx, targetGroupID)
		if err != nil {
			return "", "", locale.TPlain(lang, "cmd.panel_error"), true
		}
		dir := strings.TrimPrefix(rest, "limit:")
		newLimit := stepLadder(warnLimitLadder, snap.Settings.WarnLimit, dir)
		after, err := h.applyWarnSettings(ctx, targetGroupID, actorID, newLimit, "", 0)
		if err != nil {
			h.log.Error("panel: warn limit update failed", logger.Error(err), logger.Int64("group_id", targetGroupID))
			return "", "", locale.TPlain(lang, "cmd.panel_error"), true
		}
		text, markup = h.renderWarnSettingsEditScreen(lang, after.Settings)
		return text, markup, locale.TPlain(lang, "cmd.panel_adv_warn_limit_label") + ": " + strconv.Itoa(after.Settings.WarnLimit), true

	case strings.HasPrefix(rest, "mode:"):
		mode := strings.TrimPrefix(rest, "mode:")
		if _, ok := lockModeAction[mode]; !ok {
			return "", "", "", false
		}
		after, err := h.applyWarnSettings(ctx, targetGroupID, actorID, 0, mode, 0)
		if err != nil {
			h.log.Error("panel: warn mode update failed", logger.Error(err), logger.Int64("group_id", targetGroupID))
			return "", "", locale.TPlain(lang, "cmd.panel_error"), true
		}
		modeLabel, _ := enumwords.DisplayWord("lock_mode", string(lang), mode)
		text, markup = h.renderWarnSettingsEditScreen(lang, after.Settings)
		return text, markup, locale.TPlain(lang, "cmd.panel_adv_warn_action_label") + ": " + modeLabel, true

	case rest == "dur:inc" || rest == "dur:dec":
		snap, err := h.settings.Get(ctx, targetGroupID)
		if err != nil {
			return "", "", locale.TPlain(lang, "cmd.panel_error"), true
		}
		action, secs := snap.Settings.EffectiveWarnLimitAction()
		if action != models.PolicyActionMute {
			return "", "", "", false
		}
		dir := strings.TrimPrefix(rest, "dur:")
		newSecs := stepDuration(int64(secs), dir)
		after, err := h.applyWarnSettings(ctx, targetGroupID, actorID, 0, "", int(newSecs))
		if err != nil {
			h.log.Error("panel: warn duration update failed", logger.Error(err), logger.Int64("group_id", targetGroupID))
			return "", "", locale.TPlain(lang, "cmd.panel_error"), true
		}
		_, effectiveSecs := after.Settings.EffectiveWarnLimitAction()
		text, markup = h.renderWarnSettingsEditScreen(lang, after.Settings)
		return text, markup, locale.TPlain(lang, "cmd.panel_adv_warn_duration_label") + ": " + humanDuration(lang, effectiveSecs), true
	}

	return "", "", "", false
}
