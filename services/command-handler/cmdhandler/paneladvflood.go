package cmdhandler

import (
	"context"
	"strconv"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/enumwords"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// paneladvflood.go makes «پیام رگباری» (flood) a real control.
//
// FloodRule (message-analyzer's rules/checks.go) already tags every flood
// violation with PolicyKey "content.flood" — BuildActionsFromViolations
// (shared/models) already reads Settings.Policies["content.flood"] when it
// exists and is Enabled, exactly like every real lock's PolicySpec, falling
// back to the fixed severity-2 default (delete+mute) otherwise. So unlike
// forced_join/text_length, flood's action ALREADY has a live per-group
// override mechanism with zero new plumbing needed — only a panel screen to
// reach it, using applyLockMode's own PolicySpec-write shape (from
// panellockmode.go, read-only reused here — this file adds no toggle
// struct for flood since it isn't a boolean lock in advToggles).
//
// Judgment call: DigiAnti has a separate master on/off toggle plus a
// 4-option mode radio. This screen instead uses ONE 5-option radio
// («پیش‌فرض سیستم» + پاک‌کردن/اخطار/سکوت/مسدود) where «پیش‌فرض سیستم» IS
// the "off" state — matching this codebase's own established convention
// (applyLockMode: picking a mode always enables the policy; there is no
// separate "enabled" checkbox for a lock's mode elsewhere in this panel
// either) rather than introducing a second, differently-shaped on/off
// convention just for this one screen.
const floodPolicyKey models.PolicyKey = "content.flood"

// floodModeOrder mirrors panelLockModeOrder (least severe to most) with one
// extra leading option, "default" — reset to the system's fixed severity
// ladder outcome (delete+mute) instead of a per-group override.
var floodModeOrder = []string{"default", "delete", "warn", "mute", "ban"}

// floodMaxLadder/floodWindowLadder are this project's usual "adjustable
// means steps through a fixed sane list" convention (panelstepper.go) —
// commands.SetFloodMax/SetFloodWindow still accept any positive integer
// typed directly.
var floodMaxLadder = []int{3, 4, 5, 6, 8, 10, 12, 15, 20, 25, 30, 40, 50}
var floodWindowLadder = []int{3, 5, 8, 10, 15, 20, 25, 30, 45, 60, 90, 120, 180}

// currentFloodMode reads which of floodModeOrder is in force — "default"
// when the group has no enabled content.flood policy, exactly like
// currentLockMode's own fallback.
func currentFloodMode(settings groupsettings.Settings) string {
	spec, ok := settings.Policies[floodPolicyKey]
	if !ok || !spec.Enabled {
		return "default"
	}
	for mode, action := range lockModeAction {
		if action == spec.Action {
			return mode
		}
	}
	return "default"
}

func floodModeLabel(lang locale.Lang, mode string) string {
	if mode == "default" {
		return locale.TPlain(lang, "cmd.panel_adv_system_default")
	}
	label, _ := enumwords.DisplayWord("lock_mode", string(lang), mode)
	if label == "" {
		label = mode
	}
	return label
}

func (h *Handler) renderFloodEditScreen(ctx context.Context, lang locale.Lang, groupID int64, settings groupsettings.Settings) (text, markup string) {
	maxMsgs := locale.TPlain(lang, "cmd.panel_adv_system_default")
	if settings.FloodMaxMsgs != nil {
		maxMsgs = strconv.Itoa(*settings.FloodMaxMsgs)
	}
	window := locale.TPlain(lang, "cmd.panel_adv_system_default")
	if settings.FloodWindowSecs != nil {
		window = strconv.Itoa(*settings.FloodWindowSecs)
	}
	body := locale.T(lang, "cmd.panel_adv_info_flood", maxMsgs, window)

	current := currentFloodMode(settings)
	modeRow := make([]inlineButton, 0, len(floodModeOrder))
	for _, mode := range floodModeOrder {
		label := floodModeLabel(lang, mode)
		if mode == current {
			label = "✅ " + label
		}
		modeRow = append(modeRow, inlineButton{Text: label, CallbackData: panelAdvFloodPrefix + "mode:" + mode})
	}

	rows := [][]inlineButton{modeRow}
	if current == "mute" {
		spec := settings.Policies[floodPolicyKey]
		duration := spec.Duration
		if duration <= 0 {
			duration = defaultLockModeMuteSeconds
		}
		rows = append(rows, stepperRow(
			humanDuration(lang, int(duration)),
			panelAdvFloodPrefix+"dur:dec", panelAdvFloodPrefix+"noop", panelAdvFloodPrefix+"dur:inc",
		))
	}
	maxRow := stepperRow(
		locale.TPlain(lang, "cmd.panel_adv_flood_max_label")+": "+maxMsgs,
		panelAdvFloodPrefix+"max:dec", panelAdvFloodPrefix+"noop", panelAdvFloodPrefix+"max:inc",
	)
	if settings.FloodMaxMsgs != nil {
		// Only shown once an admin has actually stepped away from the
		// system default — ◀/▶ alone can never get back to nil (they only
		// walk floodMaxLadder), which used to leave «حداکثر پیام سیل خاموش»
		// as the only way back, unmentioned by this screen. Gap found in a
		// live walkthrough 2026-09-03.
		maxRow = append(maxRow, inlineButton{
			Text: locale.TPlain(lang, "cmd.panel_adv_system_default"), CallbackData: panelAdvFloodPrefix + "max:default",
		})
	}
	rows = append(rows, maxRow)

	winRow := stepperRow(
		locale.TPlain(lang, "cmd.panel_adv_flood_window_label")+": "+window,
		panelAdvFloodPrefix+"win:dec", panelAdvFloodPrefix+"noop", panelAdvFloodPrefix+"win:inc",
	)
	if settings.FloodWindowSecs != nil {
		winRow = append(winRow, inlineButton{
			Text: locale.TPlain(lang, "cmd.panel_adv_system_default"), CallbackData: panelAdvFloodPrefix + "win:default",
		})
	}
	rows = append(rows, winRow)

	rows = append(rows, advInfoBack(lang))
	return body, marshalKeyboard(rows)
}

// applyFloodMode writes Settings.Policies[floodPolicyKey] — the same
// PolicySpec shape applyLockMode (panellockmode.go) writes for a real lock,
// minus the toggle.Set call (flood has no boolean panelToggle).
func (h *Handler) applyFloodMode(ctx context.Context, groupID, actorID int64, mode string) (*groupsettings.Snapshot, error) {
	after, err := h.settings.UpdateSettings(ctx, groupID, func(s *groupsettings.Settings) {
		if s.Policies == nil {
			s.Policies = map[models.PolicyKey]models.PolicySpec{}
		}
		spec := s.Policies[floodPolicyKey]
		if mode == "default" {
			spec.Enabled = false
			s.Policies[floodPolicyKey] = spec
			return
		}
		action := lockModeAction[mode]
		spec.Enabled = true
		spec.Delete = true
		spec.Action = action
		if action == models.PolicyActionMute && spec.Duration == 0 {
			spec.Duration = defaultLockModeMuteSeconds
		}
		s.Policies[floodPolicyKey] = spec
	})
	if err != nil {
		return nil, err
	}
	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID: groupID, ActorID: actorID, Action: "settings_change:flood_mode",
		Reason:   "panel flood mode: -> " + mode,
		Metadata: map[string]any{"policy_key": string(floodPolicyKey), "mode": mode, "version": after.Version, "source": "panel"},
	}); err != nil {
		return nil, err
	}
	return after, nil
}

// applyFloodDuration steps the mute duration, mirroring
// applyLockModeDuration's (panellockmode.go) own shape and clamp ladder.
func (h *Handler) applyFloodDuration(ctx context.Context, groupID, actorID int64, dir string) (after *groupsettings.Snapshot, applied bool, err error) {
	var newDuration int64
	after, err = h.settings.UpdateSettings(ctx, groupID, func(s *groupsettings.Settings) {
		if s.Policies == nil {
			return
		}
		spec, ok := s.Policies[floodPolicyKey]
		if !ok || !spec.Enabled || spec.Action != models.PolicyActionMute {
			return
		}
		newDuration = stepDuration(spec.Duration, dir)
		spec.Duration = newDuration
		s.Policies[floodPolicyKey] = spec
		applied = true
	})
	if err != nil || !applied {
		return after, applied, err
	}
	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID: groupID, ActorID: actorID, Action: "settings_change:flood_mode",
		Reason:   "panel flood duration: -> " + dir,
		Metadata: map[string]any{"policy_key": string(floodPolicyKey), "duration_seconds": newDuration, "version": after.Version, "source": "panel"},
	}); err != nil {
		return after, applied, err
	}
	return after, applied, nil
}

// handleFloodEditRoute applies one press from renderFloodEditScreen.
func (h *Handler) handleFloodEditRoute(ctx context.Context, lang locale.Lang, targetGroupID, actorID int64, data string) (text, markup, toast string, handled bool) {
	rest := strings.TrimPrefix(data, panelAdvFloodPrefix)

	if rest == "noop" {
		snap, err := h.settings.Get(ctx, targetGroupID)
		if err != nil {
			return "", "", "", false
		}
		text, markup = h.renderFloodEditScreen(ctx, lang, targetGroupID, snap.Settings)
		return text, markup, "", true
	}

	if strings.HasPrefix(rest, "mode:") {
		mode := strings.TrimPrefix(rest, "mode:")
		found := false
		for _, m := range floodModeOrder {
			if m == mode {
				found = true
				break
			}
		}
		if !found {
			return "", "", "", false
		}
		after, err := h.applyFloodMode(ctx, targetGroupID, actorID, mode)
		if err != nil {
			h.log.Error("panel: flood mode update failed", logger.Error(err), logger.Int64("group_id", targetGroupID))
			return "", "", locale.TPlain(lang, "cmd.panel_error"), true
		}
		text, markup = h.renderFloodEditScreen(ctx, lang, targetGroupID, after.Settings)
		return text, markup, locale.TPlain(lang, "cmd.panel_adv_flood_action_label") + ": " + floodModeLabel(lang, mode), true
	}

	if rest == "dur:inc" || rest == "dur:dec" {
		dir := strings.TrimPrefix(rest, "dur:")
		after, applied, err := h.applyFloodDuration(ctx, targetGroupID, actorID, dir)
		if err != nil {
			h.log.Error("panel: flood duration update failed", logger.Error(err), logger.Int64("group_id", targetGroupID))
			return "", "", locale.TPlain(lang, "cmd.panel_error"), true
		}
		if !applied {
			return "", "", "", false
		}
		spec := after.Settings.Policies[floodPolicyKey]
		text, markup = h.renderFloodEditScreen(ctx, lang, targetGroupID, after.Settings)
		return text, markup, humanDuration(lang, int(spec.Duration)), true
	}

	if rest == "max:inc" || rest == "max:dec" || rest == "max:default" ||
		rest == "win:inc" || rest == "win:dec" || rest == "win:default" {
		snap, err := h.settings.Get(ctx, targetGroupID)
		if err != nil {
			return "", "", locale.TPlain(lang, "cmd.panel_error"), true
		}
		var cmd, args, field string
		switch {
		case strings.HasPrefix(rest, "max:"):
			cmd, field = string(commands.SetFloodMax), "flood_max_msgs"
			if rest == "max:default" {
				// Restores the system default (nil override) — the exact
				// "off" branch SetFloodMax already gives the typed «حداکثر
				// پیام سیل خاموش» command, reused here rather than
				// duplicated.
				args = "off"
				break
			}
			current := 0
			if snap.Settings.FloodMaxMsgs != nil {
				current = *snap.Settings.FloodMaxMsgs
			}
			if current == 0 {
				current = floodMaxLadder[0]
			}
			args = strconv.Itoa(stepLadder(floodMaxLadder, current, strings.TrimPrefix(rest, "max:")))
		default:
			cmd, field = string(commands.SetFloodWindow), "flood_window_secs"
			if rest == "win:default" {
				args = "off"
				break
			}
			current := 0
			if snap.Settings.FloodWindowSecs != nil {
				current = *snap.Settings.FloodWindowSecs
			}
			if current == 0 {
				current = floodWindowLadder[0]
			}
			args = strconv.Itoa(stepLadder(floodWindowLadder, current, strings.TrimPrefix(rest, "win:")))
		}
		after, err := h.applyPanelSettingsField(ctx, targetGroupID, actorID, cmd, args)
		if err != nil {
			h.log.Error("panel: flood threshold update failed", logger.Error(err), logger.Int64("group_id", targetGroupID))
			return "", "", locale.TPlain(lang, "cmd.panel_error"), true
		}
		text, markup = h.renderFloodEditScreen(ctx, lang, targetGroupID, after.Settings)
		return text, markup, settingsConfirmation(lang, field, args), true
	}

	return "", "", "", false
}
