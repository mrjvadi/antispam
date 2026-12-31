package cmdhandler

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/enumwords"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// durationSuffixRE splits a compact "<digits><unit>" duration string (e.g.
// "5دقیقه", "12h") into its number and trailing unit word — the unit
// itself is resolved against config/locale/enums.yaml's duration_unit catalog
// (shared/enumwords) rather than a hardcoded fa/en list here, 2026-08-18
// at explicit user request ("ثانیه و دقیقه و ساعت... هر چیزی که فکر
// می‌کنی"): this also closes a real gap, since seconds ("s"/"ثانیه") had
// no recognized unit at all before this catalog existed.
var durationSuffixRE = regexp.MustCompile(`^(\d+)([a-zA-Z\p{Arabic}]+)$`)

// durationUnitSeconds converts a duration_unit catalog value to its
// seconds multiplier — a universal constant, not a translatable word, so
// it stays a plain Go map rather than living in the JSON catalog itself.
// "month" is a fixed 30-day approximation (2592000s) — a real calendar
// month is ambiguous (28-31 days) and this project's Duration fields are
// always a plain second count. "year" is a fixed 365-day approximation for
// the same reason — added 2026-08-28 at explicit user request ("سکوت ۹۰
// سال هم اضافه کن") for a practically-permanent mute duration that isn't
// the actual permanent sentinel (Duration 0): admins sometimes want a mute
// that shows a concrete future end date rather than "forever."
var durationUnitSeconds = map[string]int{
	"second": 1,
	"minute": 60,
	"hour":   3600,
	"day":    86400,
	"week":   604800,
	"month":  2592000,
	"year":   31536000,
}

// resolveTarget finds target user_id: reply > @username > numeric ID
func (h *Handler) resolveTarget(ctx context.Context, event models.CommandEvent) (int64, error) {
	if event.TargetID != 0 {
		// Rose/DigiAnti convention, added 2026-08-18 at explicit user
		// request: a common report workflow is posting a suspected
		// spammer's raw user_id as a message (e.g. "7654321"), then an
		// admin replies "بن" to it. Without this check the target would
		// resolve to whoever posted the ID (the reporter), not the ID
		// itself — the opposite of what the admin means. Only fires when
		// the entire replied-to message is nothing but the digits (a
		// message merely containing a number, like a price, must not
		// match) — commands.ParseInt already requires a full-string parse.
		if id, err := commands.ParseInt(strings.TrimSpace(event.ReplyText), 10, 64); err == nil && id > 0 {
			return id, nil
		}
		return event.TargetID, nil
	}

	args := strings.TrimSpace(event.Args)
	if args == "" {
		return 0, fmt.Errorf("no target: use reply or provide @username/user_id")
	}

	// Order-independent: the target may come before or after the duration
	// («سکوت @user ۳ ساعت» and «سکوت ۳ ساعت @user» are both valid). Taking
	// Fields(args)[0] here is what made «سکوت ۳ ساعت @MrAlfaIr» mute user
	// id 3 — see splitCommandArgs.
	target := splitCommandArgs(args).Target
	if target == "" {
		return 0, fmt.Errorf("cannot parse target from: %q", args)
	}

	// @username → Redis cache lookup
	if strings.HasPrefix(target, "@") {
		username := strings.TrimPrefix(target, "@")
		id, err := h.redis.GetUsernameID(ctx, username)
		if err != nil {
			return 0, fmt.Errorf("@%s not in cache — user must have sent a message first", username)
		}
		return id, nil
	}

	// Numeric user_id
	id, parseErr := commands.ParseInt(target, 10, 64)
	if parseErr == nil && id > 0 {
		return id, nil
	}

	return 0, fmt.Errorf("cannot parse target from: %q", args)
}

// requiredPermission maps command name to the bitmask permission needed.
// requiredPermission maps a command (raw trigger word in any language, or
// an already-canonical ID) to the groupsettings capability bit it needs.
// Backed by shared/commands — the registry's Spec.Perm — falling back to
// PermBan only when the command itself doesn't resolve at all (unknown
// trigger word).
//
// Found 2026-08-17 via real-world scenario testing: this used to also
// fall back to PermBan whenever a *resolved* command's own Spec.Perm was
// permNone (0) — indistinguishable from "spec not found" by a bare `== 0`
// check, since permNone's whole point is being the zero value. That
// silently turned every intentionally-public command relying on the
// generic gate (GetNote/ListNotes/ListFilters — Rules/Report/Setup/etc.
// escaped this only because they're special-cased with an early return
// before this function is ever called) into an admin-only one — e.g. a
// plain group member's `/get` on a note anyone was supposed to be able to
// read was silently denied. Only `!ok` (command genuinely unresolved)
// should fall back; a resolved command's real Perm — including a
// deliberate permNone — must be returned as-is.
func (h *Handler) requiredPermission(cmd string) int {
	id, ok := commands.Resolve(cmd)
	if !ok {
		return groupsettings.PermBan
	}
	spec, ok := commands.Get(id)
	if !ok {
		return groupsettings.PermBan
	}
	return spec.Perm
}

// checkCapability dispatches a required permission bit to the matching
// named capability method on groupsettings.Store — never a generic
// "is_admin(bit)" check.
//
// permBit == 0 (permNone, shared/commands' own zero-value sentinel for "no
// capability required") short-circuits to always-allowed rather than
// falling into the switch below — companion fix to requiredPermission's
// own 2026-08-17 fix: a resolved command whose real Perm is permNone must
// reach here as permBit 0 and be treated as "everyone may run this," not
// hit the switch's default "unknown permission bit" error (which denied
// it just the same, via a different path, before this fix).
func (h *Handler) checkCapability(ctx context.Context, groupID, userID int64, permBit int, isAnonymousAdmin bool) (bool, error) {
	if permBit == 0 {
		return true, nil
	}

	// The bot's root admin holds every capability in every group, and a
	// group's own creator holds every capability in theirs (2026-08-23:
	// "تمام چیزایی که برای تنظیمات یه گروه هست و من می‌تونم انجام بدم مثل
	// اورنر").
	//
	// This is not a convenience. Every check below reads group_admins,
	// which is populated from Telegram events — and Telegram never resends
	// a status change just because our copy was lost. A database reset, or
	// any gap in the chat_member stream, left BOTH the bot's owner and the
	// group's own creator unable to run a single admin command, with no
	// error and no reply: the gate silently acks. That is exactly what
	// happened after the 2026-08-22 database wipe, and it is why «لقب» and
	// every other admin command did nothing for anyone at all.
	//
	// Asking Telegram directly for the creator is the one answer that
	// cannot be stale in the direction that matters.
	if h.isRootSuperAdmin(userID) {
		return true, nil
	}
	if h.isGroupOwner(ctx, groupID, userID) {
		return true, nil
	}
	// Anonymous admin (2026-08-31, "ربات ادمین های anonymous رو نمیشناسه"):
	// Telegram stamps UserID with its own fixed GroupAnonymousBot pseudo-id
	// for a message sent "as the group," never the real admin's own id —
	// group_admins can never contain that pseudo-id, so every permission
	// bit below would otherwise deny a genuine anonymous admin outright.
	// Only Telegram itself can grant a member the "remain anonymous" right,
	// and only alongside real admin rights, so this is the same
	// "is at least a group admin" tier every named capability bit already
	// represents — treated exactly like isRootSuperAdmin/isGroupOwner
	// above, not a new looser tier. This must never be consulted for a
	// root-only check (isRootSuperAdmin/isSuperAdmin elsewhere in this
	// package): those compare userID against a fixed root/DB-granted list
	// directly and are untouched by this flag, so they still correctly
	// deny the pseudo-id.
	if isAnonymousAdmin {
		return true, nil
	}
	switch permBit {
	case groupsettings.PermBan:
		return h.settings.CanBan(ctx, groupID, userID)
	case groupsettings.PermMute:
		return h.settings.CanMute(ctx, groupID, userID)
	case groupsettings.PermDelete:
		return h.settings.CanDelete(ctx, groupID, userID)
	case groupsettings.PermWarn:
		return h.settings.CanWarn(ctx, groupID, userID)
	case groupsettings.PermConfig:
		return h.settings.CanManageSettings(ctx, groupID, userID)
	case groupsettings.PermManageLocks:
		return h.settings.CanManageLocks(ctx, groupID, userID)
	case groupsettings.PermManageAdmins:
		return h.settings.CanManageAdmins(ctx, groupID, userID)
	case groupsettings.PermManageWelcome:
		return h.settings.CanManageWelcome(ctx, groupID, userID)
	case groupsettings.PermPin:
		return h.settings.CanPin(ctx, groupID, userID)
	case groupsettings.PermManageRules:
		return h.settings.CanManageRules(ctx, groupID, userID)
	case groupsettings.PermViewAudit:
		return h.settings.CanViewAudit(ctx, groupID, userID)
	case groupsettings.PermEmergencyMode:
		return h.settings.CanUseEmergencyMode(ctx, groupID, userID)
	case groupsettings.PermManageGlobalLists:
		return h.settings.CanManageGlobalLists(ctx, groupID, userID)
	case groupsettings.PermRestoreConfig:
		return h.settings.CanRestoreConfiguration(ctx, groupID, userID)
	case groupsettings.PermManageGroupIntelligence:
		return h.settings.CanManageGroupIntelligence(ctx, groupID, userID)
	default:
		return false, fmt.Errorf("unknown permission bit %d", permBit)
	}
}

func mapCommandToAction(cmd, args string) (models.ActionType, int) {
	dur := parseDuration(strings.ToLower(strings.TrimSpace(args)))

	id, _ := commands.Resolve(cmd) // unresolved falls through to the zero-value "no action" below, same as before

	switch id {
	case commands.Ban:
		// dur is already parsed generically above (same duration-unit/
		// Go-duration mechanism /mute uses) — previously discarded here,
		// so /ban could never be temporary despite action-worker's own
		// ActionBan handler already fully supporting Duration > 0 (plan
		// 081, found via a reference-bot comparison: Rose's /tban has no
		// equivalent here even though the backend was already built for
		// it). Duration 0 still means permanent, unchanged.
		return models.ActionBan, dur
	case commands.Kick:
		return models.ActionKick, 0
	case commands.Promote:
		return models.ActionPromote, 0
	case commands.Demote:
		return models.ActionDemote, 0
	case commands.Unban:
		return models.ActionUnban, 0
	case commands.Mute:
		if dur == 0 {
			dur = 3600 // default 1h
		}
		return models.ActionMute, dur
	case commands.Unmute:
		return models.ActionUnlock, 0
	case commands.Warn:
		return models.ActionWarn, 0
	// commands.Delete is handled entirely by handleDeleteCommand before
	// this function is ever reached (see handle()) — never falls through
	// to here.
	case commands.Lock:
		return models.ActionLockGroup, 0
	case commands.Unlock:
		return models.ActionReopenGroup, 0
	}
	return "", 0
}

// explicitNonPositiveDuration reports whether raw is a plain "0" or a
// negative integer (Persian digits normalized first) — the two shapes an
// admin can explicitly type that parseDuration itself cannot distinguish
// from "no duration given at all" (its own "n > 0" fast path skips both,
// and its Go-duration fallback treats a bare "0" as a valid zero and a
// bare negative integer as a parse failure — both land back on 0 either
// way). Every parseDuration call site in this package that lets 0 mean
// something drastic when a duration argument is genuinely absent (a
// permanent mute/ban, a lock's escalation action needing no explicit
// duration, an indefinite emergency lockdown) must check this FIRST and
// reject outright — found live 2026-09-06 via "سکوت 0"/"سکوت -5" silently
// becoming a permanent mute; shared/commandengine/executor's own
// explicitNonPositiveDuration is the identical check for the commands
// that already migrated off this package's parseDuration entirely (ban,
// mute) — this is the same fix for every call site still on the old path.
// A call site where 0 already means something harmless when explicit too
// (an invite link's expiry, say) is free to skip this and keep its
// existing "d > 0" convention; it isn't wrong there, just lower stakes.
func explicitNonPositiveDuration(raw string) bool {
	raw = strings.TrimSpace(commands.NormalizeDecimalDigits(raw))
	if raw == "" {
		return false
	}
	n, err := strconv.Atoi(raw)
	return err == nil && n <= 0
}

func parseDuration(s string) int {
	s = commands.NormalizeDecimalDigits(strings.ToLower(strings.TrimSpace(s)))
	// Drop the target token wherever it sits, rather than guessing that it
	// leads. The old positional guess dropped the wrong field whenever the
	// duration came first, which is how «سکوت ۳ ساعت @MrAlfaIr» lost its
	// duration as well as its target.
	//
	// A bare number is only treated as the target when a duration actually
	// remains without it. On its own it is a duration: «سکوت ۵» in reply to
	// someone means five minutes, and most callers here (lottery, invite
	// link expiry, scheduled posts, emergency mode) pass a pure duration
	// string with no target in it at all. An @username is unambiguous and
	// always dropped.
	split := splitCommandArgs(s)
	rest := split.Duration
	if rest == "" && split.Target != "" && !strings.HasPrefix(split.Target, "@") {
		rest = split.Target
	}
	fields := strings.Fields(rest)
	compact := strings.Join(fields, "")
	if compact == "" {
		return 0
	}
	// A bare number means minutes, matching the Persian command UX:
	// "سکوت 5" = five minutes.
	if n, err := commands.Atoi(compact); err == nil && n > 0 {
		return n * 60
	}
	if match := durationSuffixRE.FindStringSubmatch(compact); len(match) == 3 {
		n, _ := commands.Atoi(match[1])
		if unit, ok := enumwords.Resolve("duration_unit", match[2]); ok {
			return n * durationUnitSeconds[unit]
		}
	}
	// Try Go duration format: 2h30m
	d, err := time.ParseDuration(s)
	if err == nil {
		return int(d.Seconds())
	}
	return 0
}

// durationUnit resolves a duration in seconds to its coarsest evenly-
// dividing unit key (one of the four locale.T "duration.<unit>_one"/
// "_other" pairs) plus that unit's count — the reverse of parseDuration's
// own units. Falls back to seconds for a remainder that doesn't divide
// evenly into a coarser unit.
func durationUnit(seconds int) (unitKey string, count int) {
	switch {
	case seconds >= 31536000 && seconds%31536000 == 0:
		return "year", seconds / 31536000
	case seconds >= 604800 && seconds%604800 == 0:
		return "week", seconds / 604800
	case seconds >= 86400 && seconds%86400 == 0:
		return "day", seconds / 86400
	case seconds >= 3600 && seconds%3600 == 0:
		return "hour", seconds / 3600
	case seconds >= 60 && seconds%60 == 0:
		return "minute", seconds / 60
	default:
		return "second", seconds
	}
}

// harmfulModerationActions are the commands a target-privilege check must
// gate — actions that remove or restrict a user, as opposed to promote/
// unban/unmute (never harmful) or demote (already gated by CanManageAdmins
// elsewhere, and demoting yourself-as-creator isn't meaningful).
var harmfulModerationActions = map[models.ActionType]bool{
	models.ActionBan:  true,
	models.ActionKick: true,
	models.ActionMute: true,
	models.ActionWarn: true,
}

// isProtectedTarget reports whether targetID is off-limits for a harmful
// moderation action in groupID. Since the fix court (fix-COURT.md §1.2)
// this is the full shared immunity check (immunity.go): creator, admin,
// VIP and exempt are ALL immune to a manual punitive command — the old
// hierarchy rule (creator may ban a fellow admin, VIP/exempt not read at
// all) is exactly the complaint the court closed. The lawful route is
// two auditable steps: remove the immunity first, then punish. A lookup
// error is returned and every caller must fail closed.
//
// actorID is kept in the signature for the commandengine Deps contract;
// immunity no longer depends on who is asking — not even the creator or
// a super-admin crosses it, and an anonymous admin (whose real id is a
// Telegram pseudo-id) cannot reach an admin target either.
func (h *Handler) isProtectedTarget(ctx context.Context, groupID, actorID, targetID int64) (blocked bool, targetIsCreator bool, err error) {
	immune, kind, err := h.checkTargetImmunity(ctx, groupID, targetID)
	if err != nil {
		return false, false, err
	}
	return immune, kind == immunityCreator, nil
}

// isDemoteProtectedTarget is the demote/removebotadmin gate, deliberately
// NOT the full immunity check: demoting an admin is step one of the
// court's two-step route, so gating it with admin immunity would
// deadlock. The hierarchy rules are: the creator can never be demoted
// or have their record removed (by anyone, including a super-admin),
// and a fellow admin can only be demoted by the creator. A lookup
// error is returned; the caller must fail closed.
func (h *Handler) isDemoteProtectedTarget(ctx context.Context, groupID, actorID, targetID int64) (blocked bool, targetIsCreator bool, err error) {
	immune, kind, err := h.checkTargetImmunity(ctx, groupID, targetID)
	if err != nil {
		return false, false, err
	}
	if !immune {
		return false, false, nil
	}
	switch kind {
	case immunityCreator:
		return true, true, nil
	case immunityAdmin:
		actor, err := h.getChatMemberInfo(ctx, groupID, actorID)
		if err != nil {
			return false, false, err
		}
		return actor.Status != "creator", false, nil
	default:
		// VIP/exempt standing is not admin standing; demote has nothing
		// to take from them and Telegram will refuse on its own.
		return false, false, nil
	}
}

// humanDuration renders a duration in seconds as a short localized phrase
// ("2 hours"/"2 ساعت", "1 day"/"1 روز") for user-facing confirmations, via
// the locale catalog rather than hardcoding unit words in Go — used only
// by the ban confirmation today, factored out so any future duration-
// bearing confirmation (temp-mute, etc.) can reuse it directly.
//
// Every locale.T call below uses a literal key, deliberately not a
// computed "duration."+unit+"_one" string: this project's own guard
// (localeargs_test.go) can only verify a call site's argument count/types
// against a literal key, and a prior bug (the warn-limit notice) shipped
// with a computed key that the guard silently could not check — see that
// test file's own doc comment.
func humanDuration(lang locale.Lang, seconds int) string {
	unit, count := durationUnit(seconds)
	one := count == 1
	switch unit {
	case "year":
		if one {
			return locale.T(lang, "duration.year_one", count)
		}
		return locale.T(lang, "duration.year_other", count)
	case "week":
		if one {
			return locale.T(lang, "duration.week_one", count)
		}
		return locale.T(lang, "duration.week_other", count)
	case "day":
		if one {
			return locale.T(lang, "duration.day_one", count)
		}
		return locale.T(lang, "duration.day_other", count)
	case "hour":
		if one {
			return locale.T(lang, "duration.hour_one", count)
		}
		return locale.T(lang, "duration.hour_other", count)
	case "minute":
		if one {
			return locale.T(lang, "duration.minute_one", count)
		}
		return locale.T(lang, "duration.minute_other", count)
	default:
		if one {
			return locale.T(lang, "duration.second_one", count)
		}
		return locale.T(lang, "duration.second_other", count)
	}
}

func isPositiveInteger(s string) bool {
	n, err := commands.ParseInt(s, 10, 64)
	return err == nil && n > 0
}

func MapCommandToAction(cmd, args string) (models.ActionType, int) {
	return mapCommandToAction(cmd, args)
}

func ParseDuration(s string) int {
	return parseDuration(s)
}

// SplitArgsRemainder is the exported test/external-use wrapper around
// splitCommandArgs(args).Duration (commandargs.go) — same shape as
// ParseDuration/MapCommandToAction above. Named for what
// shared/commandengine/executor actually needs from it (the args string
// with a no-reply command's target token already removed), not for the
// commandArgs struct field it happens to be sourced from.
func SplitArgsRemainder(args string) string {
	return splitCommandArgs(args).Duration
}

func RequiredPermission(cmd string) int {
	h := &Handler{}
	return h.requiredPermission(cmd)
}

func ResolveLockToggleWord(word string) (key string, ok bool) {
	toggle, ok := resolveLockToggleWord(word)
	if !ok {
		return "", false
	}
	return toggle.Key, true
}

// IsLockAllWord reports whether word is the explicit whole-group lock/
// unlock qualifier (e.g. "گروه"/"group") — exported test/external-use
// wrapper around isLockAllWord, same shape as ResolveLockToggleWord above.
func IsLockAllWord(word string) bool {
	return isLockAllWord(word)
}

// SplitTopicQualifier is the exported test/external-use wrapper around
// splitTopicQualifier (locktext.go) — same shape as
// ResolveLockToggleWord/IsLockAllWord above, named for what
// shared/commandengine/executor.LockDeps' own SplitTopicQualifier field
// needs from it. engineLockDeps (commandengine.go) binds this directly in
// production; tests/unit/commandengine lives outside this package and
// needs this wrapper to exercise the REAL, unmodified topic-qualifier
// parsing rather than a fake standing in for it.
func SplitTopicQualifier(args string) (remainder string, topicScoped bool) {
	return splitTopicQualifier(args)
}

// SplitLockMode is the exported test/external-use wrapper around
// splitLockMode (lockmode.go) — same shape as SplitTopicQualifier above.
func SplitLockMode(args string) (remainder, mode string, durationSeconds int) {
	return splitLockMode(args)
}

// ResolveLockCommand is the exported test/external-use wrapper around
// resolveLockCommand (locktext.go), reduced to a plain string toggle key
// so callers outside this package never need the unexported *panelToggle
// type — same reduction shared/commandengine/executor.LockDeps'
// ResolveLockCommand field itself uses. groupWide is true and toggleKey
// is "" for the whole-group qualifier; ok is false for bare/unrecognized
// text.
func ResolveLockCommand(args string) (toggleKey string, groupWide, ok bool) {
	toggle, groupWide, ok := resolveLockCommand(args)
	if toggle != nil {
		toggleKey = toggle.Key
	}
	return toggleKey, groupWide, ok
}
