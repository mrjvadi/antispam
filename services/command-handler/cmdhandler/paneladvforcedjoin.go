package cmdhandler

import (
	"context"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
)

// paneladvforcedjoin.go makes «عضویت اجباری» a real control instead of a
// read-only channel display.
//
// The typed grammar (commands.SetForcedJoin, settingscommand.go) requires a
// channel username/id argument to turn the gate ON — this project's
// inline-keyboard panel has no free-form text input at all (see
// panellifetime.go's own doc comment), so a panel button can never collect
// a NEW channel the way a full DigiAnti-style setup flow would. What the
// panel CAN do for real, and now does: once a channel is already
// configured, a genuine OFF button that clears it — reusing
// commands.SetForcedJoin's own "off" branch through
// applyPanelSettingsField, the exact same write parseSettingsCommand gives
// the typed «عضویت اجباری خاموش» command. Turning it back ON still requires
// typing the channel once (an architectural limit of this panel, not a
// missed feature), and the screen says so plainly, same as it always has.

// renderForcedJoinEditScreen keeps the existing status body (already
// explains both directions via the typed grammar) and adds a real Disable
// button only when there is something to disable.
func (h *Handler) renderForcedJoinEditScreen(lang locale.Lang, settings groupsettings.Settings) (text, markup string) {
	var body string
	rows := make([][]inlineButton, 0, 2)
	if settings.ForcedJoinChannel == "" {
		body = locale.T(lang, "cmd.panel_adv_info_forced_join_unset")
	} else {
		body = locale.T(lang, "cmd.panel_adv_info_forced_join_set", settings.ForcedJoinChannel)
		rows = append(rows, []inlineButton{{
			Text:         locale.TPlain(lang, "cmd.panel_adv_disable"),
			CallbackData: panelAdvForcedJoinPrefix + "off",
		}})
	}
	rows = append(rows, advInfoBack(lang))
	return body, marshalKeyboard(rows)
}

// handleForcedJoinEditRoute applies a "pnl:adv:fj:off" press.
func (h *Handler) handleForcedJoinEditRoute(ctx context.Context, lang locale.Lang, targetGroupID, actorID int64, data string) (text, markup, toast string, handled bool) {
	if strings.TrimPrefix(data, panelAdvForcedJoinPrefix) != "off" {
		return "", "", "", false
	}

	after, err := h.applyPanelSettingsField(ctx, targetGroupID, actorID, string(commands.SetForcedJoin), "off")
	if err != nil {
		h.log.Error("panel: forced join disable failed", logger.Error(err), logger.Int64("group_id", targetGroupID))
		return "", "", locale.TPlain(lang, "cmd.panel_error"), true
	}

	text, markup = h.renderForcedJoinEditScreen(lang, after.Settings)
	return text, markup, settingsConfirmation(lang, "forced_join_channel", ""), true
}
