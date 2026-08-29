package cmdhandler

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/commands"
	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/enumwords"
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
	case commands.SetForward, commands.SetHashtag, commands.SetInline, commands.SetAutoDelete, commands.SetBotMessageDedup, commands.SetCommandCleanup, commands.SetLogChannel, commands.SetLanguage, commands.SetForcedJoin, commands.SetCaptchaType,
		commands.SetEmergencyPolicy, commands.SetMaxTextLength, commands.SetFloodMax, commands.SetFloodWindow, commands.SetCaptchaMaxAttempts, commands.SetEmergencyDuration, commands.SetCaptchaKickSecs, commands.SetForcedAddCount,
		commands.SetWarnLimit, commands.SetTempMedia:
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
		Reason:          settingsConfirmation(locale.Lang(before.Settings.Language), field, newVal),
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

var settingLabelKeys = map[string]string{
	"block_forwarded": "settings.label.block_forwarded", "block_inline_bots": "settings.label.block_inline_bots",
	"max_hashtags_allowed": "settings.label.max_hashtags", "auto_delete_secs": "settings.label.auto_delete",
	"bot_message_dedup_secs": "settings.label.bot_message_dedup", "command_cleanup_secs": "settings.label.command_cleanup",
	"log_channel_id": "settings.label.log_channel", "language": "settings.label.language",
	"forced_join_channel": "settings.label.forced_join", "captcha_type": "settings.label.captcha_type",
	"emergency_join_policy": "settings.label.emergency_policy", "max_text_length": "settings.label.max_text_length",
	"flood_max_msgs": "settings.label.flood_max", "flood_window_secs": "settings.label.flood_window",
	"captcha_max_attempts": "settings.label.captcha_attempts", "emergency_default_duration_secs": "settings.label.emergency_duration",
	"captcha_kick_secs": "settings.label.captcha_kick", "forced_add_count": "settings.label.forced_add_count",
	"warn_limit": "settings.label.warn_limit", "temp_media_secs": "settings.label.temp_media",
}

func settingsConfirmation(lang locale.Lang, field, value string) string {
	labelKey, ok := settingLabelKeys[field]
	if !ok {
		labelKey = "settings.label.general"
	}
	displayValue := value
	if value == "true" {
		displayValue = locale.T(lang, "settings.value.enabled")
	} else if value == "false" {
		displayValue = locale.T(lang, "settings.value.disabled")
	} else if value == "0" && (field == "auto_delete_secs" || field == "bot_message_dedup_secs" || field == "command_cleanup_secs") {
		displayValue = locale.T(lang, "settings.value.disabled")
	} else if strings.HasSuffix(field, "_secs") {
		displayValue = locale.T(lang, "settings.value.seconds", value)
	}
	return locale.TSafeHTML(lang, "cmd.settings_confirm_value", locale.T(lang, labelKey), displayValue)
}

// handleSetupCommand initializes a group's settings document to the system
// defaults (groupsettings.DefaultSettings), giving the admin a visible,
// persisted baseline to tweak from instead of relying on Get's implicit
// fallback. A never-configured group (Version == 0) can be bootstrapped by
// anyone in it — see the caller in handle() for why. Re-running it on an
// already-configured group is a real settings change and requires
// PermConfig like any other.
// setupPresetCommands maps every "/setup" family command id — the plain
// one plus every ready-made group-type variant (2026-08-28 user request:
// "نصب گروه چت"/"نصب گروه برنامه‌نویسی"/"نصب گروه هوش مصنوعی" و چندتای
// دیگه) — to the category applySetupPreset switches on. Plain Setup maps
// to "", which applySetupPreset treats identically to "chat": this
// project's original, single-profile /setup default, byte-for-byte
// unchanged from before presets existed.
var setupPresetCommands = map[commands.ID]string{
	commands.Setup:            "",
	commands.SetupChat:        "chat",
	commands.SetupProgramming: "programming",
	commands.SetupAI:          "ai",
	commands.SetupEducation:   "education",
	commands.SetupGaming:      "gaming",
}

// reinstallPresetCommands mirrors setupPresetCommands exactly (2026-08-29,
// "نصب مجدد هم اضافه کن") — same category set, routed to handleSetupCommand
// with force=true instead of false.
var reinstallPresetCommands = map[commands.ID]string{
	commands.Reinstall:            "",
	commands.ReinstallChat:        "chat",
	commands.ReinstallProgramming: "programming",
	commands.ReinstallAI:          "ai",
	commands.ReinstallEducation:   "education",
	commands.ReinstallGaming:      "gaming",
}

// setupProfile is one /setup category's complete starting configuration —
// every field a profile can vary, gathered in ONE place (2026-08-29
// cleanup, explicit user request: "تمیزکاری بشه و بعد تغییری خواستیم
// بدیم راحت باشه" — easy to change later). Before this, the same 5
// categories were declared three times over in three separate switch
// statements/maps that had to be kept in sync by hand (the lock values
// here, setupLocksBlockKey's own switch, and the old setupPresetLabelKey
// map) — adding or tweaking a profile now means editing one table entry
// instead of three scattered places. See applySetupPreset's own doc
// comment below for what each field actually does; the per-category
// REASONING (why programming needs open links, why education alone
// leaves forwards unlocked, ...) lives in the table's own comments
// rather than repeated per-field prose.
type setupProfile struct {
	forwardLocked bool
	linksLocked   bool
	filesLocked   bool
	// labelKey names the locale key describing this profile in the
	// setup-complete confirmation — empty for "" (plain /setup), matching
	// this project's original confirmation text exactly (no extra line).
	labelKey string
	// locksBlockKey names the locale key listing which locks this
	// profile actually turned on — "" and "chat" reuse the project's
	// original cmd.setup_locks_block verbatim (it correctly describes
	// their identical profile); every other category needs its own,
	// since that fixed block literally claims "link lock is on"/"file
	// lock is on," which would be wrong for programming/ai/education.
	locksBlockKey string
}

// setupProfiles is the single source of truth every /setup ("" or
// "chat"/"programming"/"ai"/"education"/"gaming") and /reinstall
// category reads from. "" has no entry of its own — setupProfileFor
// falls back to "chat" for any unrecognized/empty category, which is
// this project's original, single-profile default (a general chat group
// has no reason to need open links/files, so it stays strict).
var setupProfiles = map[string]setupProfile{
	"chat": {
		forwardLocked: true, linksLocked: true, filesLocked: true,
		labelKey: "cmd.setup_preset_chat", locksBlockKey: "cmd.setup_locks_block",
	},
	// Links and files are core to how a coding/AI-discussion group
	// actually works (repo/package/doc/paper/model links, code snippets,
	// dataset samples, screenshots) — locking those down the way the
	// generic default does would break the group's whole purpose.
	// Forwards/service noise/bot spam still blocked, since none of that
	// is specific to this content. "ai" is deliberately identical to
	// "programming" rather than inventing an artificial difference
	// between two group types with the same real access needs.
	"programming": {
		forwardLocked: true, linksLocked: false, filesLocked: false,
		labelKey: "cmd.setup_preset_programming", locksBlockKey: "cmd.setup_locks_block_dev",
	},
	"ai": {
		forwardLocked: true, linksLocked: false, filesLocked: false,
		labelKey: "cmd.setup_preset_ai", locksBlockKey: "cmd.setup_locks_block_dev",
	},
	// Course groups regularly need to both share files (readings, slides,
	// assignments) and forward useful material from other channels — the
	// only category that leaves forwards unblocked, since forcing a
	// teacher to re-type/re-upload someone else's post just to share it
	// works against the group's purpose.
	"education": {
		forwardLocked: false, linksLocked: false, filesLocked: false,
		labelKey: "cmd.setup_preset_education", locksBlockKey: "cmd.setup_locks_block_education",
	},
	// Clips and screenshots are the normal currency of a gaming
	// community, so files stay open — but gaming groups are also a
	// favorite target for spam/scam links (free-item scams, cheat-seller
	// ads), so the strict link lock stays on, same as the generic default.
	"gaming": {
		forwardLocked: true, linksLocked: true, filesLocked: false,
		labelKey: "cmd.setup_preset_gaming", locksBlockKey: "cmd.setup_locks_block_gaming",
	},
}

// setupProfileFor resolves category to its profile, falling back to
// "chat" for "" and any unrecognized value — the same fallback
// applySetupPreset's own switch's "default" case used to provide.
func setupProfileFor(category string) setupProfile {
	if p, ok := setupProfiles[category]; ok {
		return p
	}
	return setupProfiles["chat"]
}

// applySetupPreset applies category's starting lock/settings profile on
// top of groupsettings.DefaultSettings() — a genuinely different starting
// point per real group type, not the same defaults with a different
// label. This is a STARTING POINT only: every value here is a normal
// /panel toggle an admin can change afterward exactly like any other
// setting, nothing about a preset is a locked-in mode.
func applySetupPreset(category string, s *groupsettings.Settings) {
	zero := 0
	s.BlockTelegramService = true
	s.BlockUnknownBots = true
	s.BlockBotAdder = true
	s.BlockPublicCommands = true
	s.WelcomeEnabled = true

	// Every lock this function turns on is also written through
	// groupsettings.Settings.Policies — the same PolicySpec mechanism
	// lockmode.go's own handleLockModeCommand writes ("قفل X سکوت/اخطار/
	// مسدود") — rather than leaving it to BuildActionsFromViolations'
	// unconfigured-policy severity fallback (which happens to produce the
	// identical plain-delete outcome today, but only as an implicit
	// default, not a real configured policy an admin's later "قفل X
	// سکوت" can find and upgrade). Found 2026-08-28: the very first
	// version of this preset function only touched the boolean Block*
	// gate, the same "capability built, real config path skipped" pattern
	// this project has hit and fixed repeatedly elsewhere this session —
	// setLockPolicy below is the fix, applied to every lock every preset
	// enables, including the plain/"chat" default.
	if s.Policies == nil {
		s.Policies = map[models.PolicyKey]models.PolicySpec{}
	}
	setLockPolicy := func(toggleKey string, enabled bool) {
		key, ok := PolicyKeyForToggle(toggleKey)
		if !ok {
			return
		}
		if !enabled {
			delete(s.Policies, key)
			return
		}
		s.Policies[key] = models.PolicySpec{Enabled: true, Action: models.PolicyActionDeleteOnly, Delete: true}
	}

	p := setupProfileFor(category)
	s.BlockForwarded = p.forwardLocked
	setLockPolicy("fwd", p.forwardLocked)
	if p.linksLocked {
		s.MaxLinksAllowed = &zero
	} else {
		s.MaxLinksAllowed = nil // unlimited
	}
	setLockPolicy("link", p.linksLocked)
	s.BlockFiles = p.filesLocked
	setLockPolicy("files", p.filesLocked)
}

// setupLocksBlockKey names the locale key listing which locks category's
// profile actually turned on.
func setupLocksBlockKey(category string) string {
	return setupProfileFor(category).locksBlockKey
}

// setupPresetLabelKeyFor names the locale key describing category in the
// setup-complete confirmation — ok is false for "" (plain /setup), which
// gets no extra line at all, matching this project's original
// confirmation text exactly. Looks category up directly (not through
// setupProfileFor's "" -> "chat" fallback) since "" and "chat" share the
// exact same lock behavior but deliberately differ on this one field.
func setupPresetLabelKeyFor(category string) (key string, ok bool) {
	p, found := setupProfiles[category]
	if !found {
		return "", false
	}
	return p.labelKey, p.labelKey != ""
}

// handleSetupCommand handles both "/setup" (force=false: never touches an
// already-configured group's settings, per the 2026-08-13 incident this
// whole safety guard exists for) and "/reinstall" (force=true, 2026-08-29
// user request "نصب مجدد هم اضافه کن": a distinct, deliberately-typed
// phrase that reapplies the chosen preset even on an already-configured
// group). Everything else — permission checking, admin resync, preset
// application, confirmation — is shared; force only changes whether the
// "already configured" branch returns early with a no-op confirmation or
// falls through to actually reapplying defaults(category).
func (h *Handler) handleSetupCommand(ctx context.Context, event models.CommandEvent, category string, force bool) {
	before, err := h.settings.Get(ctx, event.ChatID)
	if err != nil {
		h.log.Warn("setup: failed to read current settings", logger.Error(err))
		return
	}

	alreadyConfigured := before.Version > 0
	if alreadyConfigured {
		allowed, err := h.settings.CanManageSettings(ctx, event.ChatID, event.UserID)
		if err != nil {
			h.log.Warn("setup: permission check failed — denying re-run", logger.Error(err), logger.Int64("group_id", event.ChatID))
			return
		}
		if !allowed {
			// Found 2026-08-19 on a real deployment: a database reset (or
			// any gap in the my_chat_member/chat_member event stream)
			// leaves group_admins empty even for the group's real owner —
			// Telegram never resends a status-change event just because
			// our own state was wiped, so the local permission record can
			// be stale/empty while the live Telegram side is completely
			// correct, permanently locking every real admin out of their
			// own group's /setup. Before denying, fall back to exactly
			// what /reloadadmins does (live getChatAdministrators resync)
			// — cheap (one Telegram call), self-healing, and turns
			// "nobody can ever recover a group after a reset" into "the
			// group's real admins just work." The sync always runs first,
			// even for the bot's own super admin — it's what actually
			// persists a group_admins record so every OTHER command
			// (/panel, /id, ...), which has no super-admin bypass of its
			// own, also starts working right after this. Found 2026-08-19
			// on the same real deployment: an earlier version of this fix
			// checked super-admin first and returned immediately on a
			// match, so /setup itself would succeed but group_admins
			// stayed empty — every other command kept failing right
			// after a "successful" /setup. The super admin (owner) is
			// still guaranteed to pass /setup itself even if the sync
			// doesn't grant them a Telegram-side permission bit (e.g. a
			// developer bootstrapping a client's group they aren't
			// formally an admin of there), but that fallback alone can't
			// fix the other commands' permission gate — only a real
			// Telegram admin/owner benefits from the persisted sync.
			if _, _, syncErr := h.syncAdminsFromTelegram(ctx, event.ChatID); syncErr != nil {
				h.log.Warn("setup: live-Telegram admin resync failed", logger.Error(syncErr), logger.Int64("group_id", event.ChatID))
			} else {
				allowed, _ = h.settings.CanManageSettings(ctx, event.ChatID, event.UserID)
			}
			if !allowed {
				if super, superErr := h.isSuperAdmin(ctx, event.UserID); superErr == nil && super {
					allowed = true
				}
			}
		}
		if !allowed {
			// Info, not Debug — this project's default LOG_LEVEL is Info,
			// so a Debug-only line here left every denied re-run attempt
			// completely invisible in a normal run.
			h.log.Info("non-admin setup re-run attempt",
				logger.Int64("user_id", event.UserID), logger.Int64("group_id", event.ChatID))
			return
		}

		if !force {
			// Materialize the complete current Settings shape for legacy Mongo
			// documents without resetting any value. UpdateSettings reads the
			// existing document, applies this no-op, and docFromSettings writes all
			// durable defaults/new fields explicitly. This makes /setup a safe
			// schema-refresh command for old groups as well as an initializer.
			refreshed, refreshErr := h.settings.UpdateSettings(ctx, event.ChatID, func(*groupsettings.Settings) {})
			if refreshErr != nil {
				h.log.Warn("setup: failed to materialize complete settings document", logger.Error(refreshErr), logger.Int64("group_id", event.ChatID))
				return
			}

			// A real live bug (2026-08-13): this used to unconditionally
			// `*s = groupsettings.Settings{...}` below regardless of
			// alreadyConfigured — a full struct replacement that silently
			// wiped every setting the group had (every /panel lock toggle,
			// filters, exemptions, captcha config, everything) back to the
			// bare install-time defaults on every single /setup re-run, with
			// a confirmation message that only mentioned the handful of
			// defaults being "activated," giving zero indication anything
			// else had just been erased. /setup re-run on an already-
			// configured group must never touch existing settings — send a
			// plain confirmation and stop, exactly like /reloadadmins is the
			// dedicated command for resyncing admins rather than /setup
			// silently doing it as a side effect. "/reinstall" (force=true,
			// 2026-08-29) is the one deliberate, distinctly-typed exception —
			// it skips this whole branch and falls through to the real
			// preset-apply below instead.
			// Always resync the admin list on a re-run, and say how many were
			// found (2026-08-22, from a real deployment).
			//
			// The resync used to happen only inside the !allowed branch above,
			// as a way to unstick an admin the bot no longer recognised. That
			// left the common case useless: an admin the bot DOES recognise
			// re-runs "نصب" — which is exactly what someone does when the bot
			// is misbehaving — and got "already configured" with nothing
			// resynced and no indication of what, if anything, had happened.
			//
			// Telegram never resends a status-change event just because our own
			// state was lost, so a group whose admin records were wiped (a
			// database reset, a gap in the chat_member stream) can only recover
			// by asking Telegram again. Making the obvious command do that,
			// idempotently, is worth more than reserving it for /reloadadmins —
			// and re-reading a live admin list can never damage settings, which
			// is the thing this branch exists to protect.
			lang := locale.Lang(refreshed.Settings.Language)
			syncedAdmins, _, syncErr := h.syncAdminsFromTelegram(ctx, event.ChatID)
			if syncErr != nil {
				h.log.Warn("setup: admin resync on re-run failed",
					logger.Error(syncErr), logger.Int64("group_id", event.ChatID))
			}

			confirmText := locale.T(lang, "cmd.setup_already_done")
			if syncErr == nil {
				confirmText = locale.T(lang, "cmd.setup_already_done_synced", syncedAdmins)
			}
			confirm := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: confirmText}
			h.publishBestEffort(ctx, confirm.ActionSubject(), confirm)
			cleanup := models.ActionRequest{GroupID: event.ChatID, UserID: event.UserID, MessageID: event.MessageID, Action: models.ActionDelete, Reason: "command message cleanup"}
			h.publishBestEffort(ctx, cleanup.ActionSubject(), cleanup)
			return
		}
		// force==true ("/reinstall"): permission already confirmed above —
		// fall through to the real preset-apply below instead of returning.
		// Still resync admins first, same as the non-force branch did, since
		// that's independently valuable and never damages settings.
		if _, _, syncErr := h.syncAdminsFromTelegram(ctx, event.ChatID); syncErr != nil {
			h.log.Warn("reinstall: admin resync failed", logger.Error(syncErr), logger.Int64("group_id", event.ChatID))
		}
	}

	after, err := h.settings.UpdateSettings(ctx, event.ChatID, func(s *groupsettings.Settings) {
		lang := s.Language // preserve any previously-chosen language
		defaults := groupsettings.DefaultSettings()
		applySetupPreset(category, &defaults)
		defaults.Language = lang
		*s = defaults
	})
	if err != nil {
		h.log.Error("setup: failed to apply default settings", logger.Error(err))
		return
	}

	auditAction, auditReason := "group_setup", "default settings initialized via /setup"
	if force && alreadyConfigured {
		auditAction, auditReason = "group_reinstall", "existing settings reset and reinstalled via /reinstall"
	}
	_ = h.pg.WriteAuditLog(ctx, pgstore.AuditEntry{
		GroupID:  event.ChatID,
		ActorID:  event.UserID,
		Action:   auditAction,
		Reason:   auditReason,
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
				ownerLine = locale.T(lang, "cmd.setup_owner_line", locale.Mention(a.UserID, name))
				continue
			}
			delegatedFound = true
		}
		if delegatedFound {
			adminsFoundLine = ""
		}
	}

	// The only genuinely dynamic pieces are joined here: which owner/admin
	// line applies (conditional on the live getChatAdministrators lookup
	// above) and whether a support link is configured. Everything else —
	// the locks-enabled block and the command-reference footer — is fixed
	// text and lives as one template each (cmd.setup_locks_block,
	// cmd.setup_footer), not nine separate T() calls glued with "\n".
	installedLine := locale.T(lang, "cmd.setup_installed")
	if force && alreadyConfigured {
		// "/reinstall" on a group that already had settings — say plainly
		// that a reset happened, not just "installed", so the admin isn't
		// left assuming their previous configuration is still there.
		installedLine = locale.T(lang, "cmd.setup_reinstalled")
	}
	sections := []string{installedLine}
	if labelKey, ok := setupPresetLabelKeyFor(category); ok {
		sections = append(sections, locale.T(lang, labelKey))
	}
	sections = append(sections, ownerLine)
	if adminsFoundLine != "" {
		sections = append(sections, adminsFoundLine)
	}
	sections = append(sections, locale.T(lang, setupLocksBlockKey(category)), locale.T(lang, "cmd.setup_footer"))
	if link := sharedcfg.Env("SUPPORT_GROUP_LINK", ""); link != "" {
		sections = append(sections, locale.T(lang, "cmd.setup_support", link))
	}
	body := strings.Join(sections, "\n\n")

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
	args = commands.NormalizeDecimalDigits(strings.ToLower(strings.TrimSpace(args)))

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
		n, perr := commands.Atoi(args)
		if perr != nil || n < 0 {
			return "", "", "", nil, fmt.Errorf("invalid integer: %q", args)
		}
		return "max_hashtags_allowed", formatIntPtr(current.MaxHashtagsAllowed), strconv.Itoa(n),
			func(s *groupsettings.Settings) { s.MaxHashtagsAllowed = &n }, nil

	case commands.SetAutoDelete:
		n, perr := commands.Atoi(args)
		if perr != nil || n < 0 {
			return "", "", "", nil, fmt.Errorf("invalid integer: %q", args)
		}
		return "auto_delete_secs", formatIntPtr(current.AutoDeleteSecs), strconv.Itoa(n),
			func(s *groupsettings.Settings) { s.AutoDeleteSecs = &n }, nil

	case commands.SetBotMessageDedup:
		n, perr := commands.Atoi(args)
		if perr != nil || n < 0 || n > 86400 {
			return "", "", "", nil, fmt.Errorf("invalid dedup seconds: %q", args)
		}
		return "bot_message_dedup_secs", strconv.Itoa(current.BotMessageDedupSecs), strconv.Itoa(n),
			func(s *groupsettings.Settings) { s.BotMessageDedupSecs = n }, nil

	case commands.SetCommandCleanup:
		n, perr := commands.Atoi(args)
		if perr != nil || n < 0 || n > 86400 {
			return "", "", "", nil, fmt.Errorf("invalid cleanup seconds: %q", args)
		}
		return "command_cleanup_secs", strconv.Itoa(current.CommandCleanupSecs), strconv.Itoa(n),
			func(s *groupsettings.Settings) { s.CommandCleanupSecs = n }, nil

	case commands.SetLogChannel:
		// "0" or "off" disables — everything else must be a real Telegram
		// chat id (always negative for a channel/supergroup), not
		// lowercased-and-mangled by the "on/off" parsing every boolean
		// setting above uses.
		if isDisableWord(args) {
			return "log_channel_id", strconv.FormatInt(current.LogChannelID, 10), "0",
				func(s *groupsettings.Settings) { s.LogChannelID = 0 }, nil
		}
		id, perr := commands.ParseInt(args, 10, 64)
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
		if args == "" || isDisableWord(args) {
			return "forced_join_channel", current.ForcedJoinChannel, "",
				func(s *groupsettings.Settings) { s.ForcedJoinChannel = "" }, nil
		}
		// isChannelMember (events-manager) passes this straight through as
		// Telegram's own chat_id query param, which accepts either a
		// "@username" or a numeric chat id — accept both, reject anything
		// else rather than silently storing an unusable value.
		if !strings.HasPrefix(args, "@") {
			if _, perr := commands.ParseInt(args, 10, 64); perr != nil {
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
		// Word list lives in settings/enums.json (shared/enumwords), not a
		// hardcoded fa/en switch — 2026-08-18, explicit user request: a
		// hardcoded switch here meant every future language needed a Go
		// source edit; the word list is now a pure JSON edit instead. An
		// empty argument still means "reset to the button default" —
		// that's an absence of input, not a translatable word, so it's
		// handled directly rather than registered in the catalog.
		if strings.TrimSpace(args) == "" {
			return "captcha_type", current.CaptchaType, "",
				func(s *groupsettings.Settings) { s.CaptchaType = "" }, nil
		}
		value, ok := enumwords.Resolve("captcha_type", args)
		if !ok {
			return "", "", "", nil, fmt.Errorf("expected button/digits/math/multi_choice: %q", args)
		}
		if value == "button" {
			value = "" // CaptchaType's own zero-value default, see buildChallenge
		}
		return "captcha_type", current.CaptchaType, value,
			func(s *groupsettings.Settings) { s.CaptchaType = value }, nil

	// SetEmergencyPolicy (plan 076): applyEmergencyJoinPolicy
	// (events-manager/emergency.go) fully implements 3 distinct responses
	// to a join during an active emergency — mute (default), kick, and
	// reject (join-requests only, see joinrequest.go) — but nothing could
	// ever set this away from its "mute" zero-value default. Same bug
	// class/severity as SetCaptchaType: a real, qualitatively different
	// implemented behavior permanently unreachable.
	case commands.SetEmergencyPolicy:
		// Same enumwords catalog approach as SetCaptchaType above — see
		// its comment for the rationale.
		if strings.TrimSpace(args) == "" {
			return "emergency_join_policy", current.EmergencyJoinPolicy, "",
				func(s *groupsettings.Settings) { s.EmergencyJoinPolicy = "" }, nil
		}
		value, ok := enumwords.Resolve("emergency_join_policy", args)
		if !ok {
			return "", "", "", nil, fmt.Errorf("expected mute/kick/reject: %q", args)
		}
		if value == "mute" {
			value = "" // EmergencyJoinPolicy's own zero-value default
		}
		return "emergency_join_policy", current.EmergencyJoinPolicy, value,
			func(s *groupsettings.Settings) { s.EmergencyJoinPolicy = value }, nil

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

	case commands.SetTempMedia:
		n, mutate, perr := parseOptionalPositiveInt(args)
		if perr != nil {
			return "", "", "", nil, perr
		}
		return "temp_media_secs", formatIntPtr(current.TempMediaSecs), n,
			func(s *groupsettings.Settings) { mutate(&s.TempMediaSecs) }, nil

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
		n, perr := commands.Atoi(args)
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
		n, perr := commands.Atoi(args)
		if perr != nil || n < 1 {
			return "", "", "", nil, fmt.Errorf("invalid warn limit (must be >= 1): %q", args)
		}
		return "warn_limit", strconv.Itoa(current.WarnLimit), strconv.Itoa(n),
			func(s *groupsettings.Settings) { s.WarnLimit = n }, nil
	}

	return "", "", "", nil, fmt.Errorf("unknown settings command: %q", cmd)
}

// isDisableWord reports whether args is a recognized "turn this off"
// sentinel — used by every "0"/"off" numeric-setting-reset convention in
// this file (SetLogChannel, SetForcedJoin, parseOptionalPositiveInt).
// "0" is a universal numeric literal, not a translatable word, so it's
// checked directly rather than registered in the catalog; "off"/"خاموش"/
// "غیرفعال" come from settings/enums.json's bool_toggle entry — same
// catalog parseOnOff below uses, so the two stay in sync automatically.
func isDisableWord(args string) bool {
	if args == "0" {
		return true
	}
	value, ok := enumwords.Resolve("bool_toggle", args)
	return ok && value == "off"
}

func parseOnOff(s string) (bool, error) {
	// "true"/"1"/"false"/"0" are universal literals (not translatable
	// words) — checked directly; "on"/"off" and their fa equivalents come
	// from settings/enums.json's bool_toggle entry (shared/enumwords),
	// not a hardcoded switch — 2026-08-18, explicit user request: a
	// hardcoded switch here meant every future language needed a Go
	// source edit; the word list is now a pure JSON edit instead.
	switch s {
	case "true", "1":
		return true, nil
	case "false", "0":
		return false, nil
	}
	if value, ok := enumwords.Resolve("bool_toggle", s); ok {
		return value == "on", nil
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
	if isDisableWord(args) {
		return "default", func(p **int) { *p = nil }, nil
	}
	n, perr := commands.Atoi(args)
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
