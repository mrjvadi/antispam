package cmdhandler

import (
	"context"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/enumwords"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// warnsettings.go configures what a group does about warnings:
//
//	تنظیم اخطار ۵            → warn limit
//	تنظیم اخطار سکوت         → what happens at the limit
//	تنظیم اخطار سکوت ۲ ساعت  → …and for how long
//
// The mode words come from settings/enums.json's lock_mode catalog, the
// same vocabulary "قفل لینک سکوت" already uses, so an admin learns one set
// of words rather than one per feature.
//
// Ban is reachable here, but only here: it is never a default and never an
// automatic escalation a group did not ask for (2026-08-22 user request).

// handleWarnSettingsCommand parses and applies «تنظیم اخطار …».
func (h *Handler) handleWarnSettingsCommand(ctx context.Context, event models.CommandEvent) {
	args := strings.TrimSpace(event.Args)
	if args == "" {
		h.showWarnSettings(ctx, event)
		return
	}

	rest, mode := splitLockMode(args)
	limit := 0
	if n, err := commands.Atoi(strings.TrimSpace(commands.NormalizeDecimalDigits(strings.Fields(rest + " ")[0]))); err == nil && n > 0 {
		limit = n
	}
	// A trailing duration only makes sense for a timed escalation; the mode
	// word has already been peeled off, so whatever remains after the limit
	// is the duration.
	durationSecs := 0
	if mode != "" {
		if d := parseDuration(strings.TrimSpace(strings.TrimPrefix(rest, strings.Fields(rest + " ")[0]))); d > 0 {
			durationSecs = d
		}
	}

	if limit == 0 && mode == "" {
		h.replyAndCleanup(ctx, event, locale.T(h.langFor(ctx, event.ChatID), "cmd.warnset_usage"))
		return
	}

	after, err := h.settings.UpdateSettings(ctx, event.ChatID, func(s *groupsettings.Settings) {
		if limit > 0 {
			s.WarnLimit = limit
		}
		if mode != "" {
			if action, ok := lockModeAction[mode]; ok {
				s.WarnLimitAction = action
			}
		}
		if durationSecs > 0 {
			s.WarnLimitDuration = int64(durationSecs)
		}
	})
	if err != nil {
		h.log.Error("warn settings update failed", logger.Error(err), logger.Int64("group_id", event.ChatID))
		return
	}

	lang := locale.Lang(after.Settings.Language)
	action, secs := after.Settings.EffectiveWarnLimitAction()
	actionLabel, _ := enumwords.DisplayWord("lock_mode", string(lang), string(action))
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.warnset_done",
		after.Settings.WarnLimit, actionLabel, humanDuration(lang, secs)))

	_ = h.pg.WriteAuditLog(ctx, pgstore.AuditEntry{
		GroupID: event.ChatID, ActorID: event.UserID, Action: "warn_settings",
		Metadata: map[string]any{
			"warn_limit": after.Settings.WarnLimit,
			"escalation": string(action),
			"duration":   secs,
		},
	})
}

// showWarnSettings reports the current configuration when «تنظیم اخطار» is
// sent with no arguments — a settings command with no way to read the
// setting back is half a command.
func (h *Handler) showWarnSettings(ctx context.Context, event models.CommandEvent) {
	lang := h.langFor(ctx, event.ChatID)
	limit := 3
	action, secs := models.PolicyActionMute, int(groupsettings.DefaultWarnLimitDurationSecs)
	if snap, err := h.settings.Get(ctx, event.ChatID); err == nil {
		limit = snap.Settings.WarnLimit
		action, secs = snap.Settings.EffectiveWarnLimitAction()
	}
	actionLabel, _ := enumwords.DisplayWord("lock_mode", string(lang), string(action))
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.warnset_status",
		limit, actionLabel, humanDuration(lang, secs)))
}
