package cmdhandler

import (
	"context"
	"strconv"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// antibetrayalsettings.go implements plan 090's Anti-Betrayal feature (ضد
// خیانت): «ضد خیانت روشن|خاموش» toggles it, «ضد خیانت <تعداد> [دقیقه]» (or
// just «ضد خیانت <تعداد>») adjusts the threshold/window, and a bare «ضد
// خیانت» reports the current configuration — mirroring warnsettings.go's
// own "no args = status" convention for a settings command with a way to
// read its own value back.
//
// Explicitly gated to the group's owner ONLY, on top of (not instead of)
// the ordinary PermConfig capability check every settings command already
// goes through — matches the real, observed DigiAnti restriction verbatim
// ("تنها مالک گروه به این بخش دسترسی دارد", confirmed live: an admin-level
// account was denied access to this settings page) and reuses the exact
// permission check /settitle's own owner-escalation already uses
// (h.isGroupOwner, titles.go) rather than inventing a new permission tier.

// handleAntiBetraySettingsCommand parses and applies «ضد خیانت …».
func (h *Handler) handleAntiBetraySettingsCommand(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)

	if !h.isGroupOwner(ctx, event.ChatID, event.UserID) {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.antibetrayal_denied_not_owner"))
		return
	}

	args := strings.TrimSpace(event.Args)
	if args == "" {
		h.showAntiBetraySettings(ctx, event, lang)
		return
	}

	if enabled, ok := parseOnOffArg(args); ok {
		h.applyAntiBetrayalToggle(ctx, event, lang, enabled)
		return
	}

	maxActions, windowMinutes, ok := parseAntiBetrayalThresholdArgs(args)
	if !ok {
		h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.antibetrayal_usage"))
		return
	}
	h.applyAntiBetrayalThreshold(ctx, event, lang, maxActions, windowMinutes)
}

// parseOnOffArg wraps parseOnOff (settingscommand.go) with an "ok" result
// instead of an error — this command's grammar tries on/off FIRST and only
// falls through to the numeric threshold shape on failure, unlike every
// caller of parseOnOff today which already knows it's looking at a
// boolean-only argument.
func parseOnOffArg(s string) (enabled bool, ok bool) {
	v, err := parseOnOff(s)
	return v, err == nil
}

// parseAntiBetrayalThresholdArgs reads «<تعداد> [دقیقه]» — one integer
// (the new AntiBetrayalMaxActions) optionally followed by a second (the
// new AntiBetrayalWindowMinutes). A single number alone only ever adjusts
// the threshold count, matching DigiAnti's own two independent steppers
// (count defaults to changing on its own; the window is a separate,
// less-frequently-touched control) — an owner who wants both changed sends
// both numbers.
func parseAntiBetrayalThresholdArgs(args string) (maxActions, windowMinutes int, ok bool) {
	fields := strings.Fields(args)
	if len(fields) == 0 || len(fields) > 2 {
		return 0, 0, false
	}
	n, err := strconv.Atoi(fields[0])
	if err != nil || n < 1 {
		return 0, 0, false
	}
	maxActions = n
	if len(fields) == 2 {
		w, err := strconv.Atoi(fields[1])
		if err != nil || w < 1 {
			return 0, 0, false
		}
		windowMinutes = w
	}
	return maxActions, windowMinutes, true
}

func (h *Handler) applyAntiBetrayalToggle(ctx context.Context, event models.CommandEvent, lang locale.Lang, enabled bool) {
	after, err := h.settings.UpdateSettings(ctx, event.ChatID, func(s *groupsettings.Settings) {
		s.AntiBetrayalEnabled = enabled
		// A group turning this on for the very first time (window/max still
		// their zero value — never configured) gets the same defaults a
		// brand-new group's own defaultSettings() would have given it,
		// rather than an enabled feature with a zero-length window.
		if s.AntiBetrayalWindowMinutes <= 0 {
			s.AntiBetrayalWindowMinutes = groupsettings.DefaultAntiBetrayalWindowMinutes
		}
		if s.AntiBetrayalMaxActions <= 0 {
			s.AntiBetrayalMaxActions = groupsettings.DefaultAntiBetrayalMaxActions
		}
	})
	if err != nil {
		h.log.Error("anti-betrayal: settings update failed", logger.Error(err), logger.Int64("group_id", event.ChatID))
		return
	}

	key := "cmd.antibetrayal_toggle_off"
	if enabled {
		key = "cmd.antibetrayal_toggle_on"
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, key))

	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, ActorID: event.UserID, Action: "antibetrayal_toggle",
		Metadata: map[string]any{"enabled": enabled, "version": after.Version},
	}); err != nil {
		h.replyAndCleanup(ctx, event, auditFailureText(lang))
		return
	}
}

func (h *Handler) applyAntiBetrayalThreshold(ctx context.Context, event models.CommandEvent, lang locale.Lang, maxActions, windowMinutes int) {
	after, err := h.settings.UpdateSettings(ctx, event.ChatID, func(s *groupsettings.Settings) {
		s.AntiBetrayalMaxActions = maxActions
		if windowMinutes > 0 {
			s.AntiBetrayalWindowMinutes = windowMinutes
		} else if s.AntiBetrayalWindowMinutes <= 0 {
			s.AntiBetrayalWindowMinutes = groupsettings.DefaultAntiBetrayalWindowMinutes
		}
	})
	if err != nil {
		h.log.Error("anti-betrayal: settings update failed", logger.Error(err), logger.Int64("group_id", event.ChatID))
		return
	}

	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.antibetrayal_threshold_set",
		after.Settings.AntiBetrayalMaxActions, after.Settings.AntiBetrayalWindowMinutes))

	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, ActorID: event.UserID, Action: "antibetrayal_threshold",
		Metadata: map[string]any{
			"max_actions":    after.Settings.AntiBetrayalMaxActions,
			"window_minutes": after.Settings.AntiBetrayalWindowMinutes,
			"version":        after.Version,
		},
	}); err != nil {
		h.replyAndCleanup(ctx, event, auditFailureText(lang))
		return
	}
}

// showAntiBetraySettings reports the current configuration when «ضد
// خیانت» is sent with no arguments.
func (h *Handler) showAntiBetraySettings(ctx context.Context, event models.CommandEvent, lang locale.Lang) {
	enabled := false
	windowMinutes := groupsettings.DefaultAntiBetrayalWindowMinutes
	maxActions := groupsettings.DefaultAntiBetrayalMaxActions
	if snap, err := h.settings.Get(ctx, event.ChatID); err == nil {
		enabled = snap.Settings.AntiBetrayalEnabled
		if snap.Settings.AntiBetrayalWindowMinutes > 0 {
			windowMinutes = snap.Settings.AntiBetrayalWindowMinutes
		}
		if snap.Settings.AntiBetrayalMaxActions > 0 {
			maxActions = snap.Settings.AntiBetrayalMaxActions
		}
	}
	statusKey := "cmd.antibetrayal_status_off"
	if enabled {
		statusKey = "cmd.antibetrayal_status_on"
	}
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.antibetrayal_status",
		locale.T(lang, statusKey), maxActions, windowMinutes))
}
