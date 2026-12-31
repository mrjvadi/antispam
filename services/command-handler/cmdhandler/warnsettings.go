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
// The mode words come from config/locale/enums.yaml's lock_mode catalog, the
// same vocabulary "قفل لینک سکوت" already uses, so an admin learns one set
// of words rather than one per feature.
//
// Ban is reachable here, but only here: it is never a default and never an
// automatic escalation a group did not ask for (2026-08-22 user request).

// parseWarnSettingsArgs reads «تنظیم اخطار …»'s own grammar: an optional
// leading limit number, then an optional mode word, then — only when a
// mode was actually given — whatever remains is a duration.
//
// Found 2026-08-28 live: this used to delegate to splitLockMode
// (lockmode.go), which only recognizes a mode word as the very LAST
// field — correct for "قفل لینک سکوت" (feature, then mode, nothing
// after), but wrong here, where a duration can follow the mode:
// "تنظیم اخطار ۵ سکوت ۲ ساعت" has "ساعت" as its last field, which is
// never a valid lock_mode word, so splitLockMode always returned
// mode="" whenever a duration was given — silently discarding both the
// mode and the duration and falling back to whatever the group's
// settings already had (usually the 1-hour default), while the command
// still reported the limit change as if it had fully succeeded. Parsed
// positionally instead, and factored out to its own pure function so
// this exact grammar is unit-testable without a live Handler/settings
// store.
// invalidDuration reports true only when a trailing duration was
// EXPLICITLY given and it was zero or negative — found live 2026-09-06,
// same bug class as /mute's own now-fixed one: durationSecs's own
// zero-means-"leave unchanged" convention (see applyWarnSettings' doc
// comment) meant "تنظیم اخطار 5 سکوت 0" silently left the duration exactly
// as it already was, reporting success with no hint the "0" did nothing.
func parseWarnSettingsArgs(args string) (limit int, mode string, durationSecs int, invalidDuration bool) {
	fields := strings.Fields(commands.NormalizeDecimalDigits(args))
	if len(fields) > 0 {
		if n, err := commands.Atoi(fields[0]); err == nil && n > 0 {
			limit = n
			fields = fields[1:]
		}
	}
	if len(fields) > 0 {
		if value, ok := enumwords.Resolve("lock_mode", fields[0]); ok {
			mode = value
			fields = fields[1:]
		}
	}
	if mode != "" && len(fields) > 0 {
		rest := strings.Join(fields, " ")
		if explicitNonPositiveDuration(rest) {
			return limit, mode, 0, true
		}
		if d := parseDuration(rest); d > 0 {
			durationSecs = d
		}
	}
	return limit, mode, durationSecs, false
}

// handleWarnSettingsCommand parses and applies «تنظیم اخطار …».
func (h *Handler) handleWarnSettingsCommand(ctx context.Context, event models.CommandEvent) {
	args := strings.TrimSpace(event.Args)
	if args == "" {
		h.showWarnSettings(ctx, event)
		return
	}

	limit, mode, durationSecs, invalidDuration := parseWarnSettingsArgs(args)
	if invalidDuration {
		h.replyAndCleanup(ctx, event, locale.T(h.langFor(ctx, event.ChatID), "cmd.invalid_duration"))
		return
	}

	if limit == 0 && mode == "" {
		h.replyAndCleanup(ctx, event, locale.T(h.langFor(ctx, event.ChatID), "cmd.warnset_usage"))
		return
	}

	after, err := h.applyWarnSettings(ctx, event.ChatID, event.UserID, limit, mode, durationSecs)
	if err != nil {
		h.log.Error("warn settings update failed", logger.Error(err), logger.Int64("group_id", event.ChatID))
		return
	}

	lang := locale.Lang(after.Settings.Language)
	action, secs := after.Settings.EffectiveWarnLimitAction()
	actionLabel, _ := enumwords.DisplayWord("lock_mode", string(lang), string(action))
	h.replyAndCleanup(ctx, event, locale.T(lang, "cmd.warnset_done",
		after.Settings.WarnLimit, actionLabel, humanDuration(lang, secs)))
}

// applyWarnSettings writes the warn-limit escalation fields — limit>0 sets
// WarnLimit, mode (a lock_mode catalog value) sets WarnLimitAction when
// non-empty, durationSecs>0 sets WarnLimitDuration — the exact zero-means-
// "leave unchanged" convention parseWarnSettingsArgs already established
// for «تنظیم اخطار»'s own partial-argument grammar ("تنظیم اخطار سکوت" only
// changes the mode, keeping whatever limit/duration the group already
// had). Shared by handleWarnSettingsCommand (the typed command, above) and
// paneladvwarn.go's panel controls (2026-09-03) so the two can never write
// this field differently.
func (h *Handler) applyWarnSettings(ctx context.Context, groupID, actorID int64, limit int, mode string, durationSecs int) (*groupsettings.Snapshot, error) {
	after, err := h.settings.UpdateSettings(ctx, groupID, func(s *groupsettings.Settings) {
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
		return nil, err
	}

	action, secs := after.Settings.EffectiveWarnLimitAction()
	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID: groupID, ActorID: actorID, Action: "warn_settings",
		Metadata: map[string]any{
			"warn_limit": after.Settings.WarnLimit,
			"escalation": string(action),
			"duration":   secs,
		},
	}); err != nil {
		return after, err
	}
	return after, nil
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
