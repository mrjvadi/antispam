package cmdhandler

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/commands"
	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/safeobs"
)

// isSettingsCommand reports whether cmd (a raw trigger word in any
// language, or an already-canonical ID) takes a value argument (on/off, or
// an integer) rather than a target user — routed separately from the
// ban/mute/warn/etc command path. Backed by shared/commands, the single
// place every command's identity and language triggers live.
func isSettingsCommand(cmd string) bool {
	id, ok := commands.Resolve(cmd)
	if !ok {
		return false
	}
	switch id {
	case commands.SetForward, commands.SetHashtag, commands.SetInline, commands.SetAutoDelete, commands.SetLogChannel, commands.SetLanguage, commands.SetForcedJoin, commands.SetCaptchaType,
		commands.SetEmergencyPolicy, commands.SetMaxTextLength, commands.SetFloodMax, commands.SetFloodWindow, commands.SetCaptchaMaxAttempts, commands.SetEmergencyDuration, commands.SetCaptchaKickSecs, commands.SetForcedAddCount,
		commands.SetWarnLimit:
		return true
	default:
		return false
	}
}

// handleSettingsCommand applies a per-group settings change (setforward,
// sethashtag, setinline, setautodelete), audits the old→new value, and
// publishes a confirmation reply.
func (h *Handler) handleSettingsCommand(ctx context.Context, event models.CommandEvent) error {
	before, err := h.settings.Get(ctx, event.ChatID)
	if err != nil {
		return fmt.Errorf("get settings: %w", err)
	}

	field, oldVal, newVal, mutate, perr := parseSettingsCommand(event.Command, event.Args, before.Settings)
	if perr != nil {
		h.log.Warn("invalid settings command argument",
			logger.String("cmd", event.Command), safeobs.SafeString("args", event.Args), logger.Error(perr))
		return nil // malformed input — don't retry, just skip
	}

	after, err := h.settings.UpdateSettings(ctx, event.ChatID, mutate)
	if err != nil {
		return fmt.Errorf("update settings: %w", err)
	}

	_ = h.pg.WriteAuditLog(ctx, pgstore.AuditEntry{
		GroupID:  event.ChatID,
		ActorID:  event.UserID,
		Action:   "settings_change:" + field,
		Reason:   fmt.Sprintf("%s: %s -> %s", field, oldVal, newVal),
		Metadata: map[string]any{"field": field, "old": oldVal, "new": newVal, "version": after.Version},
	})

	confirm := models.ActionRequest{
		GroupID:         event.ChatID,
		Action:          models.ActionSendMessage,
		Reason:          locale.T(locale.Lang(before.Settings.Language), "cmd.settings_confirm", field),
		SkipAggregation: true, // independent notification — must not coalesce with e.g. a log-channel forward to the same group
		// See logchannel.go's forwardToLogChannel for why an explicit key
		// is required here too — after.Version is unique per actual
		// settings change, so a genuine redelivery of this exact change
		// still dedupes correctly.
		IdempotencyKey: fmt.Sprintf("settings_confirm:%d:%d", event.ChatID, after.Version),
	}
	h.publishBestEffort(ctx, confirm.ActionSubject(), confirm)

	h.forwardToLogChannel(ctx, after.Settings.LogChannelID, locale.Lang(after.Settings.Language),
		"settings_change:"+field, event.ChatID, event.UserID, fmt.Sprintf("%s: %s -> %s", field, oldVal, newVal))
	return nil
}

// handleSetupCommand initializes a group's settings document to the system
// defaults (groupsettings.DefaultSettings), giving the admin a visible,
// persisted baseline to tweak from instead of relying on Get's implicit
// fallback. A never-configured group (Version == 0) can be bootstrapped by
// anyone in it — see the caller in handle() for why. Re-running it on an
// already-configured group is a real settings change and requires
// PermConfig like any other.
func (h *Handler) handleSetupCommand(ctx context.Context, event models.CommandEvent) {
	before, err := h.settings.Get(ctx, event.ChatID)
	if err != nil {
		h.log.Warn("setup: failed to read current settings", logger.Error(err))
		return
	}

	if before.Version > 0 {
		allowed, err := h.settings.CanManageSettings(ctx, event.ChatID, event.UserID)
		if err != nil {
			h.log.Warn("setup: permission check failed — denying re-run", logger.Error(err), logger.Int64("group_id", event.ChatID))
			return
		}
		if !allowed {
			// Info, not Debug — this project's default LOG_LEVEL is Info,
			// so a Debug-only line here left every denied re-run attempt
			// completely invisible in a normal run.
			h.log.Info("non-admin setup re-run attempt",
				logger.Int64("user_id", event.UserID), logger.Int64("group_id", event.ChatID))
			return
		}
	}

	zero := 0
	after, err := h.settings.UpdateSettings(ctx, event.ChatID, func(s *groupsettings.Settings) {
		lang := s.Language // preserve any previously-chosen language across a /setup re-run
		*s = groupsettings.Settings{
			AntiSpamEnabled:      true,
			NSFWEnabled:          true,
			CrossGroupEnabled:    true,
			WarnLimit:            3,
			BlockForwarded:       true,  // قفل تبچی
			MaxLinksAllowed:      &zero, // قفل لینک
			BlockFiles:           true,  // قفل فایل
			BlockTelegramService: true,  // قفل سرویس تلگرام
			BlockUnknownBots:     true,  // قفل ورود ربات
			BlockBotAdder:        true,  // قفل اد کننده ربات
			BlockPublicCommands:  true,  // قفل دستورات عمومی
			WelcomeEnabled:       true,  // خوش‌آمدگویی
			Language:             lang,
		}
	})
	if err != nil {
		h.log.Error("setup: failed to apply default settings", logger.Error(err))
		return
	}

	_ = h.pg.WriteAuditLog(ctx, pgstore.AuditEntry{
		GroupID:  event.ChatID,
		ActorID:  event.UserID,
		Action:   "group_setup",
		Reason:   "default settings initialized via /setup",
		Metadata: map[string]any{"version": after.Version},
	})

	h.log.Info("group setup completed",
		logger.Int64("group_id", event.ChatID), logger.Int64("by", event.UserID))

	lang := locale.Lang(after.Settings.Language)

	ownerLine := locale.T(lang, "cmd.setup_owner_unknown")
	adminsFoundLine := locale.T(lang, "cmd.setup_no_admin_found")
	if admins, err := h.getChatAdministrators(ctx, event.ChatID); err != nil {
		h.log.Warn("setup: getChatAdministrators failed", logger.Error(err))
	} else {
		delegatedFound := false
		for _, a := range admins {
			if a.IsBot {
				continue
			}
			if a.Status == "creator" {
				name := a.Name
				if name == "" {
					name = locale.T(lang, "cmd.setup_owner_unknown")
				}
				ownerLine = locale.T(lang, "cmd.setup_owner_line", name)
				continue
			}
			delegatedFound = true
		}
		if delegatedFound {
			adminsFoundLine = ""
		}
	}

	body := locale.T(lang, "cmd.setup_installed") + "\n\n" + ownerLine + "\n\n"
	if adminsFoundLine != "" {
		body += adminsFoundLine + "\n\n"
	}
	body += locale.T(lang, "cmd.setup_locks_intro") + "\n\n" +
		locale.T(lang, "cmd.setup_lock_link") + "\n" +
		locale.T(lang, "cmd.setup_lock_file") + "\n" +
		locale.T(lang, "cmd.setup_lock_service") + "\n" +
		locale.T(lang, "cmd.setup_lock_botjoin") + "\n" +
		locale.T(lang, "cmd.setup_lock_botadder") + "\n" +
		locale.T(lang, "cmd.setup_lock_forward") + "\n" +
		locale.T(lang, "cmd.setup_lock_pubcmd") + "\n" +
		locale.T(lang, "cmd.setup_lock_welcome") + "\n\n" +
		locale.T(lang, "cmd.setup_footer")

	if link := sharedcfg.Env("SUPPORT_GROUP_LINK", ""); link != "" {
		body += "\n\n" + locale.T(lang, "cmd.setup_support", link)
	}

	confirm := models.ActionRequest{
		GroupID: event.ChatID,
		Action:  models.ActionSendMessage,
		Reason:  body,
	}
	h.publishBestEffort(ctx, confirm.ActionSubject(), confirm)

	cleanup := models.ActionRequest{
		GroupID:   event.ChatID,
		UserID:    event.UserID,
		MessageID: event.MessageID,
		Action:    models.ActionDelete,
		Reason:    "command message cleanup",
	}
	h.publishBestEffort(ctx, cleanup.ActionSubject(), cleanup)
}

// parseSettingsCommand resolves one settings command into (field name for
// audit, old value as string, new value as string, mutator) or an error if
// the argument couldn't be parsed.
func parseSettingsCommand(cmd, args string, current groupsettings.Settings) (field, oldVal, newVal string, mutate func(*groupsettings.Settings), err error) {
	args = strings.ToLower(strings.TrimSpace(args))

	id, _ := commands.Resolve(cmd) // unresolved falls through to the "unknown" error below, same as before

	switch id {
	case commands.SetForward:
		enabled, perr := parseOnOff(args)
		if perr != nil {
			return "", "", "", nil, perr
		}
		return "block_forwarded", strconv.FormatBool(current.BlockForwarded), strconv.FormatBool(enabled),
			func(s *groupsettings.Settings) { s.BlockForwarded = enabled }, nil

	case commands.SetInline:
		enabled, perr := parseOnOff(args)
		if perr != nil {
			return "", "", "", nil, perr
		}
		return "block_inline_bots", strconv.FormatBool(current.BlockInlineBots), strconv.FormatBool(enabled),
			func(s *groupsettings.Settings) { s.BlockInlineBots = enabled }, nil

	case commands.SetHashtag:
		n, perr := strconv.Atoi(args)
		if perr != nil || n < 0 {
			return "", "", "", nil, fmt.Errorf("invalid integer: %q", args)
		}
		return "max_hashtags_allowed", formatIntPtr(current.MaxHashtagsAllowed), strconv.Itoa(n),
			func(s *groupsettings.Settings) { s.MaxHashtagsAllowed = &n }, nil

	case commands.SetAutoDelete:
		n, perr := strconv.Atoi(args)
		if perr != nil || n < 0 {
			return "", "", "", nil, fmt.Errorf("invalid integer: %q", args)
		}
		return "auto_delete_secs", formatIntPtr(current.AutoDeleteSecs), strconv.Itoa(n),
			func(s *groupsettings.Settings) { s.AutoDeleteSecs = &n }, nil

	case commands.SetLogChannel:
		// "0" or "off" disables — everything else must be a real Telegram
		// chat id (always negative for a channel/supergroup), not
		// lowercased-and-mangled by the "on/off" parsing every boolean
		// setting above uses.
		if args == "0" || args == "off" || args == "خاموش" {
			return "log_channel_id", strconv.FormatInt(current.LogChannelID, 10), "0",
				func(s *groupsettings.Settings) { s.LogChannelID = 0 }, nil
		}
		id, perr := strconv.ParseInt(args, 10, 64)
		if perr != nil {
			return "", "", "", nil, fmt.Errorf("invalid chat id: %q", args)
		}
		return "log_channel_id", strconv.FormatInt(current.LogChannelID, 10), strconv.FormatInt(id, 10),
			func(s *groupsettings.Settings) { s.LogChannelID = id }, nil

	case commands.SetLanguage:
		// Validated against currently-loaded catalogs (plans 044-046),
		// not a free string — an admin can't accidentally set this group's
		// output language to something nothing can render.
		lang, ok := locale.NormalizeBCP47(args)
		if !ok {
			return "", "", "", nil, fmt.Errorf("unsupported language: %q", args)
		}
		return "language", current.Language, string(lang),
			func(s *groupsettings.Settings) { s.Language = string(lang) }, nil

	// SetForcedJoin (plan 075): the forced-join gate (services/events-manager/
	// eventsmanager/forcedjoin.go, manager.go) has been fully built and
	// enforced since Phase 3H (2026-07-28) — mute-on-join + a live
	// getChatMember re-check against Settings.ForcedJoinChannel — but had
	// no command anywhere that could ever set that field. An empty
	// ForcedJoinChannel disables the gate entirely, so this feature has
	// been permanently unreachable for every group since it shipped; the
	// same class of bug as the link lock (plan 068) and the 6 orphaned
	// structural locks (plan 072 round 2), found the same way (checking
	// whether a real setter exists for every Settings field the backend
	// already consumes).
	case commands.SetForcedJoin:
		if args == "" || args == "0" || args == "off" || args == "خاموش" {
			return "forced_join_channel", current.ForcedJoinChannel, "",
				func(s *groupsettings.Settings) { s.ForcedJoinChannel = "" }, nil
		}
		// isChannelMember (events-manager) passes this straight through as
		// Telegram's own chat_id query param, which accepts either a
		// "@username" or a numeric chat id — accept both, reject anything
		// else rather than silently storing an unusable value.
		if !strings.HasPrefix(args, "@") {
			if _, perr := strconv.ParseInt(args, 10, 64); perr != nil {
				return "", "", "", nil, fmt.Errorf("expected @channelusername, a numeric chat id, or off: %q", args)
			}
		}
		return "forced_join_channel", current.ForcedJoinChannel, args,
			func(s *groupsettings.Settings) { s.ForcedJoinChannel = args }, nil

	// SetCaptchaType (plan 075): buildChallenge (events-manager/captcha.go)
	// has fully implemented "digits"/"math"/"multi_choice" modes since
	// they were built — Settings.CaptchaType selects between them, empty
	// string falls through buildChallenge's own default case to a plain
	// one-tap button — but nothing could ever set it to anything but its
	// permanent zero-value, so every group has been stuck on the button
	// mode alone regardless of what was actually built. Same bug class as
	// SetForcedJoin above.
	case commands.SetCaptchaType:
		switch args {
		case "button", "دکمه", "":
			return "captcha_type", current.CaptchaType, "",
				func(s *groupsettings.Settings) { s.CaptchaType = "" }, nil
		case "digits", "اعداد":
			return "captcha_type", current.CaptchaType, "digits",
				func(s *groupsettings.Settings) { s.CaptchaType = "digits" }, nil
		case "math", "ریاضی":
			return "captcha_type", current.CaptchaType, "math",
				func(s *groupsettings.Settings) { s.CaptchaType = "math" }, nil
		case "multi_choice", "چندگزینه‌ای":
			return "captcha_type", current.CaptchaType, "multi_choice",
				func(s *groupsettings.Settings) { s.CaptchaType = "multi_choice" }, nil
		default:
			return "", "", "", nil, fmt.Errorf("expected button/digits/math/multi_choice: %q", args)
		}

	// SetEmergencyPolicy (plan 076): applyEmergencyJoinPolicy
	// (events-manager/emergency.go) fully implements 3 distinct responses
	// to a join during an active emergency — mute (default), kick, and
	// reject (join-requests only, see joinrequest.go) — but nothing could
	// ever set this away from its "mute" zero-value default. Same bug
	// class/severity as SetCaptchaType: a real, qualitatively different
	// implemented behavior permanently unreachable.
	case commands.SetEmergencyPolicy:
		switch args {
		case "mute", "خاموش‌کردن", "":
			return "emergency_join_policy", current.EmergencyJoinPolicy, "",
				func(s *groupsettings.Settings) { s.EmergencyJoinPolicy = "" }, nil
		case "kick", "اخراج":
			return "emergency_join_policy", current.EmergencyJoinPolicy, "kick",
				func(s *groupsettings.Settings) { s.EmergencyJoinPolicy = "kick" }, nil
		case "reject", "رد":
			return "emergency_join_policy", current.EmergencyJoinPolicy, "reject",
				func(s *groupsettings.Settings) { s.EmergencyJoinPolicy = "reject" }, nil
		default:
			return "", "", "", nil, fmt.Errorf("expected mute/kick/reject: %q", args)
		}

	// The 7 cases below (plan 076) are pure numeric threshold knobs — each
	// backs a real, already-enforced Settings field with a sensible
	// system-default fallback (nil/zero) that had no command anywhere.
	// "0"/"off" always means "clear the override, use the system
	// default" — same convention SetLogChannel already uses.
	case commands.SetMaxTextLength:
		n, mutate, perr := parseOptionalPositiveInt(args)
		if perr != nil {
			return "", "", "", nil, perr
		}
		return "max_text_length", formatIntPtr(current.MaxTextLength), n,
			func(s *groupsettings.Settings) { mutate(&s.MaxTextLength) }, nil

	case commands.SetFloodMax:
		n, mutate, perr := parseOptionalPositiveInt(args)
		if perr != nil {
			return "", "", "", nil, perr
		}
		return "flood_max_msgs", formatIntPtr(current.FloodMaxMsgs), n,
			func(s *groupsettings.Settings) { mutate(&s.FloodMaxMsgs) }, nil

	case commands.SetFloodWindow:
		n, mutate, perr := parseOptionalPositiveInt(args)
		if perr != nil {
			return "", "", "", nil, perr
		}
		return "flood_window_secs", formatIntPtr(current.FloodWindowSecs), n,
			func(s *groupsettings.Settings) { mutate(&s.FloodWindowSecs) }, nil

	case commands.SetCaptchaMaxAttempts:
		n, mutate, perr := parseOptionalPositiveInt(args)
		if perr != nil {
			return "", "", "", nil, perr
		}
		return "captcha_max_attempts", formatIntPtr(current.CaptchaMaxAttempts), n,
			func(s *groupsettings.Settings) { mutate(&s.CaptchaMaxAttempts) }, nil

	case commands.SetEmergencyDuration:
		n, mutate, perr := parseOptionalPositiveInt(args)
		if perr != nil {
			return "", "", "", nil, perr
		}
		return "emergency_default_duration_secs", formatIntPtr(current.EmergencyDefaultDurationSecs), n,
			func(s *groupsettings.Settings) { mutate(&s.EmergencyDefaultDurationSecs) }, nil

	case commands.SetCaptchaKickSecs:
		n, mutate, perr := parseOptionalPositiveInt(args)
		if perr != nil {
			return "", "", "", nil, perr
		}
		return "captcha_kick_secs", formatIntPtr(current.CaptchaKickSecs), n,
			func(s *groupsettings.Settings) { mutate(&s.CaptchaKickSecs) }, nil

	case commands.SetForcedAddCount:
		// Not a pointer (0 already means "use the system default of 1" per
		// this field's own doc comment) — plain non-negative integer, same
		// shape as SetHashtag.
		n, perr := strconv.Atoi(args)
		if perr != nil || n < 0 {
			return "", "", "", nil, fmt.Errorf("invalid integer: %q", args)
		}
		return "forced_add_count", strconv.Itoa(current.ForcedAddCount), strconv.Itoa(n),
			func(s *groupsettings.Settings) { s.ForcedAddCount = n }, nil

	case commands.SetWarnLimit:
		// Must be >= 1, not >= 0 like SetForcedAddCount above: handleWarn
		// (warn.go) compares warnCount >= WarnLimit with no "0 means
		// system default" fallback for this field — a limit of 0 would
		// auto-ban on the very first /warn ever issued, silently, for
		// every future warning in the group.
		n, perr := strconv.Atoi(args)
		if perr != nil || n < 1 {
			return "", "", "", nil, fmt.Errorf("invalid warn limit (must be >= 1): %q", args)
		}
		return "warn_limit", strconv.Itoa(current.WarnLimit), strconv.Itoa(n),
			func(s *groupsettings.Settings) { s.WarnLimit = n }, nil
	}

	return "", "", "", nil, fmt.Errorf("unknown settings command: %q", cmd)
}

func parseOnOff(s string) (bool, error) {
	switch s {
	case "on", "true", "1", "روشن", "فعال":
		return true, nil
	case "off", "false", "0", "خاموش", "غیرفعال":
		return false, nil
	}
	return false, fmt.Errorf("expected on/off, got %q", s)
}

func formatIntPtr(p *int) string {
	if p == nil {
		return "default"
	}
	return strconv.Itoa(*p)
}

// parseOptionalPositiveInt is the shared parsing shape behind every
// *int threshold setting command added in plan 076 (SetMaxTextLength,
// SetFloodMax, SetFloodWindow, SetCaptchaMaxAttempts,
// SetEmergencyDuration, SetCaptchaKickSecs) — "0"/"off" clears the
// per-group override back to the system default (nil), matching
// SetLogChannel's own "0"/"off" convention; anything else must be a
// positive integer. mutate takes a pointer to the *int field itself
// (e.g. &s.MaxTextLength) so it can either nil it out or point it at a
// freshly-parsed value.
func parseOptionalPositiveInt(args string) (newVal string, mutate func(**int), err error) {
	if args == "0" || args == "off" || args == "خاموش" {
		return "default", func(p **int) { *p = nil }, nil
	}
	n, perr := strconv.Atoi(args)
	if perr != nil || n <= 0 {
		return "", nil, fmt.Errorf("expected a positive integer or off: %q", args)
	}
	return strconv.Itoa(n), func(p **int) { *p = &n }, nil
}

func ParseSettingsCommand(cmd, args string, current groupsettings.Settings) (field, oldVal, newVal string, mutate func(*groupsettings.Settings), err error) {
	return parseSettingsCommand(cmd, args, current)
}

func IsSettingsCommand(cmd string) bool {
	return isSettingsCommand(cmd)
}
