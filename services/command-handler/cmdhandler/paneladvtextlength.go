package cmdhandler

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
)

// paneladvtextlength.go makes «قفل طول متن» a real control: an
// Enable/Disable toggle plus, once on, a ◀ limit ▶ stepper — writing
// through applyPanelSettingsField/commands.SetMaxTextLength, the exact same
// parseSettingsCommand case the typed «حداکثر طول متن …» command already
// uses (settingscommand.go), so panel and typed command can never drift.
//
// DigiAnti's own equivalent screen has TWO independent toggles — max-length
// and min-length. Only max existed here until 2026-09-03: there was no
// MinTextLength field and nothing enforcing a minimum, so that half of the
// screen was left out rather than wired to a button that would do nothing.
// The backend now exists (groupsettings.Settings.MinTextLength +
// rules.ShortTextRule + commands.SetMinTextLength, all built as exact
// mirrors of the max-length ones rather than as a parallel mechanism), so
// this screen carries both halves.
//
// Min-length ships OFF for every group and stays off until an admin sets a
// number here — MinTextLength has no system default to fall back to, unlike
// MaxTextLength's LONG_TEXT_THRESHOLD. The screen's own body text also
// carries the caution DigiAnti's does: a minimum length in a public group
// mostly annoys real members (it deletes "ok", "thanks", "salam"), so it
// suits an announcement-style group far more than a chat one.
//
// textLengthLadder is this project's usual "adjustable means steps through
// a fixed sane list" convention (panelstepper.go) — SetMaxTextLength
// itself still accepts any positive integer typed directly.
var textLengthLadder = []int{50, 100, 150, 200, 300, 400, 500, 750, 1000, 1500, 2000, 3000, 4096}

// minTextLengthLadder is deliberately a different, much shorter ladder than
// textLengthLadder: a useful minimum is a handful of characters (filtering
// out "ok"/"👍"-style noise), and reusing the max ladder would make the
// smallest selectable minimum 50 characters — a value that would delete
// essentially every real message in a normal group.
var minTextLengthLadder = []int{2, 3, 5, 8, 10, 15, 20, 30, 50, 75, 100}

// defaultTextLengthLimit / defaultMinTextLengthLimit are what pressing
// Enable seeds each limit with.
const (
	defaultTextLengthLimit    = 500
	defaultMinTextLengthLimit = 5
)

func (h *Handler) renderTextLengthEditScreen(lang locale.Lang, settings groupsettings.Settings) (text, markup string) {
	rows := make([][]inlineButton, 0, 5)

	// Maximum — "off" here means "fall back to the system default", so its
	// off-state label is «پیش‌فرض سیستم», not «خاموش».
	maxLimit := locale.TPlain(lang, "cmd.panel_adv_system_default")
	if settings.MaxTextLength == nil {
		rows = append(rows, []inlineButton{{Text: locale.TPlain(lang, "cmd.panel_adv_enable"), CallbackData: panelAdvTextLengthPrefix + "toggle"}})
	} else {
		maxLimit = fmt.Sprintf("%d", *settings.MaxTextLength)
		rows = append(rows, []inlineButton{{Text: locale.TPlain(lang, "cmd.panel_adv_disable"), CallbackData: panelAdvTextLengthPrefix + "toggle"}})
		rows = append(rows, stepperRow(
			locale.TPlain(lang, "cmd.panel_adv_tl_label")+": "+maxLimit,
			panelAdvTextLengthPrefix+"dec", panelAdvTextLengthPrefix+"noop", panelAdvTextLengthPrefix+"inc",
		))
	}

	// Minimum — genuinely off when unset (no system default underneath it).
	minLimit := locale.TPlain(lang, "cmd.panel_toggle_state_off")
	if settings.MinTextLength == nil {
		rows = append(rows, []inlineButton{advToggleButton(lang, "cmd.panel_adv_tl_min_enable", panelAdvTextLengthPrefix+"min:toggle", false)})
	} else {
		minLimit = fmt.Sprintf("%d", *settings.MinTextLength)
		rows = append(rows, []inlineButton{advToggleButton(lang, "cmd.panel_adv_tl_min_enable", panelAdvTextLengthPrefix+"min:toggle", true)})
		rows = append(rows, stepperRow(
			locale.TPlain(lang, "cmd.panel_adv_tl_min_label")+": "+minLimit,
			panelAdvTextLengthPrefix+"min:dec", panelAdvTextLengthPrefix+"noop", panelAdvTextLengthPrefix+"min:inc",
		))
	}

	body := locale.T(lang, "cmd.panel_adv_info_text_length", maxLimit, minLimit)
	rows = append(rows, advInfoBack(lang))
	return body, marshalKeyboard(rows)
}

// handleTextLengthEditRoute applies one press from renderTextLengthEditScreen.
func (h *Handler) handleTextLengthEditRoute(ctx context.Context, lang locale.Lang, targetGroupID, actorID int64, data string) (text, markup, toast string, handled bool) {
	rest := strings.TrimPrefix(data, panelAdvTextLengthPrefix)

	snap, err := h.settings.Get(ctx, targetGroupID)
	if err != nil {
		return "", "", locale.TPlain(lang, "cmd.panel_error"), true
	}

	var args string
	// cmd/field pick which half of this screen the press belongs to. Both
	// halves write through the exact same applyPanelSettingsField path,
	// differing only in which commands.ID they name — the mirror-image
	// symmetry the min-length backend was deliberately built for.
	cmd, field := string(commands.SetMaxTextLength), "max_text_length"
	switch {
	case rest == "noop":
		text, markup = h.renderTextLengthEditScreen(lang, snap.Settings)
		return text, markup, "", true

	case rest == "toggle":
		if snap.Settings.MaxTextLength != nil {
			args = "off"
		} else {
			args = strconv.Itoa(defaultTextLengthLimit)
		}

	case rest == "inc" || rest == "dec":
		if snap.Settings.MaxTextLength == nil {
			return "", "", "", false
		}
		args = strconv.Itoa(stepLadder(textLengthLadder, *snap.Settings.MaxTextLength, rest))

	case rest == "min:toggle":
		cmd, field = string(commands.SetMinTextLength), "min_text_length"
		if snap.Settings.MinTextLength != nil {
			args = "off"
		} else {
			args = strconv.Itoa(defaultMinTextLengthLimit)
		}

	case rest == "min:inc" || rest == "min:dec":
		if snap.Settings.MinTextLength == nil {
			return "", "", "", false
		}
		cmd, field = string(commands.SetMinTextLength), "min_text_length"
		args = strconv.Itoa(stepLadder(minTextLengthLadder, *snap.Settings.MinTextLength, strings.TrimPrefix(rest, "min:")))

	default:
		return "", "", "", false
	}

	after, err := h.applyPanelSettingsField(ctx, targetGroupID, actorID, cmd, args)
	if err != nil {
		h.log.Error("panel: text length update failed", logger.Error(err),
			logger.Int64("group_id", targetGroupID), logger.String("field", field))
		return "", "", locale.TPlain(lang, "cmd.panel_error"), true
	}
	text, markup = h.renderTextLengthEditScreen(lang, after.Settings)
	return text, markup, settingsConfirmation(lang, field, args), true
}
