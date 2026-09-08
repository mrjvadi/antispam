// Package commands is the single source of truth for every bot command's
// identity: what a user can type to trigger it (in any supported
// language), which NATS subject family it routes to, and what permission
// it requires. Nothing outside this package should ever hardcode a
// trigger word — dispatcher resolves raw text to a canonical ID here once,
// at the edge, and every downstream consumer (command-handler,
// utility-market) switches on that ID, never on localized text again.
//
// Trigger words themselves live in triggers.json, not in this file — same
// reasoning and same three-layer shape as shared/locale's catalog
// (embedded baseline → optional config/locale/commands.yaml override →
// NATS KV distribution, see reload.go/kv.go): adding a language's word for
// an existing command is a pure YAML edit, no rebuild required. ID, Route
// and Perm stay Go constants here because they're routing/authorization
// logic, not translatable text.
//
// Per-group custom trigger words (a group renaming a command to its own
// word) are a separate, Redis-backed layer on top of this — see
// ResolveForGroup.
package commands

import (
	"strings"
	"sync/atomic"
	"unicode"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
)

// ID is a canonical, language-independent command identifier.
type ID string

const (
	Ban ID = "ban"
	// Kick is a real, distinct command from Ban (plan 008 §8.2) — ban then
	// immediately unban with only_if_banned, so the user is removed now
	// but can rejoin via invite link, unlike a permanent ban. "kick"/
	// "اخراج" used to be plain trigger-word aliases for Ban itself; that
	// was a real behavioral bug (a "kick" was actually a permanent ban),
	// not just a naming gap.
	Kick   ID = "kick"
	Unban  ID = "unban"
	Mute   ID = "mute"
	Unmute ID = "unmute"
	Warn   ID = "warn"
	Unwarn ID = "unwarn"
	Delete ID = "del"
	// Purge/SPurge are real bulk-delete commands (plan 008 §8.1) — "purge"
	// used to be a plain trigger-word alias of Delete itself (single
	// message only), same alias-masquerading-as-feature bug as Kick/Ban.
	// SPurge is the quiet variant (no "N messages deleted" confirmation).
	Purge      ID = "purge"
	SPurge     ID = "spurge"
	Lock       ID = "lock"
	Unlock     ID = "unlock"
	Pin        ID = "pin"
	Unpin      ID = "unpin"
	Promote    ID = "promote"
	Demote     ID = "demote"
	Admins     ID = "admins"
	Rules      ID = "rules"
	SetRules   ID = "setrules"
	ClearRules ID = "clearrules"
	Report     ID = "report"
	Info       ID = "info"
	Id         ID = "id"
	Setup      ID = "setup"
	// Setup<Category> are /setup's ready-made group-type presets (2026-08-28
	// user request: "نصب گروه چت"/"نصب گروه برنامه‌نویسی"/"نصب گروه هوش
	// مصنوعی" — a few more added on top). Each is its own ID (not a
	// free-text argument on Setup) matching every other multi-trigger
	// command family in this registry (e.g. Ban/Unban are separate IDs,
	// not "ban" + a parsed direction) — resolveTarget/mapCommandToAction
	// and every other generic mechanism this project has never needed to
	// parse a category out of free text, so this doesn't start now.
	// Bare "نصب"/Setup itself is completely unchanged — these are
	// additional, alternative entry points into the exact same
	// handleSetupCommand, just pre-selecting a different settings profile.
	SetupChat        ID = "setup_chat"
	SetupProgramming ID = "setup_programming"
	SetupAI          ID = "setup_ai"
	SetupEducation   ID = "setup_education"
	SetupGaming      ID = "setup_gaming"
	// Reinstall<Category> (2026-08-29, "نصب مجدد هم اضافه کن") is the one
	// deliberate exception to Setup's own hard-won safety rule ("/setup
	// re-run on an already-configured group must never touch existing
	// settings" — a real 2026-08-13 bug wiped every group's settings on
	// every re-run before that guard existed). "نصب مجدد" is a distinct
	// phrase an admin has to type on purpose — it reapplies the chosen
	// preset EVEN on an already-configured group, same
	// handleSetupCommand, just with force=true skipping that one guard.
	// Same per-category-ID shape as Setup<Category> above, not a
	// free-text argument, for the same reasons.
	Reinstall            ID = "reinstall"
	ReinstallChat        ID = "reinstall_chat"
	ReinstallProgramming ID = "reinstall_programming"
	ReinstallAI          ID = "reinstall_ai"
	ReinstallEducation   ID = "reinstall_education"
	ReinstallGaming      ID = "reinstall_gaming"
	// Userbotlogin (Plan 090, "دستیار آنلاین") relays a super admin's
	// answer during a services/userbot-pool account's interactive MTProto
	// login (phone -> code -> optional 2FA password) back to that service
	// via shared/userbotlogin's KV relay — see cmdhandler/userbotlogin.go.
	// DM-only, gated on isSuperAdmin inside the handler itself (same
	// pattern as /global* in globaladmin.go), not the generic Perm gate —
	// permNone here, exactly like Reinstall above, is deliberate.
	Userbotlogin ID = "userbotlogin"
	// ChatStatus is plan 050's read-only display of getChat's ChatFullInfo
	// group-status fields (join_by_request/has_visible_history/
	// slow_mode_delay/has_aggressive_anti_spam_enabled/
	// unrestrict_boost_count) — a locally-cached snapshot refreshed by
	// action-worker's chat_status_sweep, not a live lookup (see
	// services/action-worker/actionworker/chatstatussweep.go). Same
	// read-only-lookup shape as Info/Id, not a settings mutation.
	ChatStatus ID = "chatstatus"
	// GroupIntel is Plan 011 Phase C item 6's admin-facing surface onto
	// shared/redisstore's already-existing group-intelligence read
	// functions (GIBucketSnapshot/GIContributorCount/GIHourBuckets) —
	// aggregate volume/media-mix/activity stats only, never raw message
	// content (matches the master plan's own §14 minimized-exposure
	// posture). The master plan's own text calls for "a real HTTP surface
	// + an access-control decision" — deliberately built as a Telegram
	// command instead: this project has no existing raw-HTTP admin
	// surface anywhere, and reusing the Bot-API-mediated command/
	// permission-bit machinery every other admin feature already goes
	// through avoids opening a new unauthenticated network surface for a
	// read-only debug view. See services/command-handler/cmdhandler/
	// groupintel.go.
	GroupIntel ID = "groupintel"
	// ReloadAdmins (plan 081) forces an immediate admin-permission resync
	// against Telegram's live getChatAdministrators — the only other path
	// that keeps group_admins in sync (action-worker's admin_reconcile_sweep)
	// is disabled by default and, even when on, deliberately never
	// re-syncs an already-tracked admin's permissions (to avoid silently
	// overwriting a manual override). This command is different: an
	// explicit, one-time, admin-requested action, so upserting every
	// current admin's real permissions (not just adding missing ones) is
	// exactly what was asked for, not an unwanted background side effect.
	// See services/command-handler/cmdhandler/adminreload.go.
	ReloadAdmins ID = "reloadadmins"
	// BotAdmin/RemoveBotAdmin (2026-08-18, explicit user request): grants
	// or revokes bot-command permissions independent of Telegram's own
	// admin status — a group owner can make someone a full admin *inside
	// the bot* (able to run /ban, /panel, etc.) without ever promoting
	// them to a real Telegram chat administrator. See
	// services/command-handler/cmdhandler/botadmin.go for the write path
	// and syncAdminsFromTelegram's own doc comment (adminreload.go) for
	// why a manually-granted record survives a live-Telegram resync that
	// would otherwise remove it (Source == "manual" is protected there).
	BotAdmin       ID = "botadmin"
	RemoveBotAdmin ID = "removebotadmin"
	// Help (plan 082) is a standalone command listing every category of
	// available commands — genuinely absent before this: /panel's own
	// راهنما drill-down tree (plan 072/3J) exists, but /panel itself is
	// gated on CanManageSettings, so any admin below that tier (and every
	// regular member) had zero way to ever see it. Gated at PermBan, the
	// same tier as the other read-only lookups (Info/Id/ChatStatus/
	// GroupIntel) rather than made fully public — matches this project's
	// existing precedent for "read-only lookup" commands rather than
	// inventing a new no-permission tier. See
	// services/command-handler/cmdhandler/help.go.
	Help  ID = "help"
	Panel ID = "panel"
	// Start is the private-chat onboarding entry point (/start). Group
	// chats never route it — see dispatcher's privateAdminCommands — and
	// it carries permNone because a brand-new user in a DM has no group
	// and therefore no permissions to check.
	Start ID = "start"
	// WarnSettings configures the warn limit and what happens at it.
	WarnSettings ID = "warnsettings"
	// AntiBetraySettings configures plan 090's Anti-Betrayal feature (ضد
	// خیانت) — on/off plus the rolling window/threshold a group's admins'
	// combined Ban+Mute actions are checked against. Owner-only in
	// addition to (not instead of) the PermConfig gate below — see
	// cmdhandler's handleAntiBetraySettingsCommand's own explicit
	// h.isGroupOwner check, the same "base permission bit, plus a stronger
	// owner-only escalation layered on top" shape /settitle already uses.
	AntiBetraySettings ID = "antibetraysettings"
	// SuperPanel is a bot-owner/developer surface, not a group-admin one —
	// only reachable via a private chat with the bot, gated on
	// SUPER_ADMIN_IDS (root tier) plus a mongo-backed grant list rather
	// than any groupsettings permission bit. See
	// services/command-handler/cmdhandler/superpanel.go.
	SuperPanel       ID = "superpanel"
	AddSuperAdmin    ID = "addsuperadmin"
	RemoveSuperAdmin ID = "removesuperadmin"
	// Global* fan a single admin action out across every group the bot
	// manages (groupsettings.ListAllGroupIDs) instead of the one group a
	// command is typed in — also DM-only/superpanel-gated, see
	// services/command-handler/cmdhandler/globaladmin.go.
	GlobalBan      ID = "globalban"
	GlobalUnban    ID = "globalunban"
	GlobalMute     ID = "globalmute"
	GlobalUnmute   ID = "globalunmute"
	GlobalExempt   ID = "globalexempt"
	GlobalUnexempt ID = "globalunexempt"
	GlobalTitle    ID = "globaltitle"
	// GlobalBroadcast posts a message to every group the bot manages — same
	// fan-out shape as the above, but models.ActionSendMessage instead of a
	// moderation action. Any super admin (root or DB-granted), same gate as
	// the rest of this group.
	GlobalBroadcast ID = "globalbroadcast"
	// GlobalPause/GlobalResume toggle the fleet-wide automation pause (see
	// shared/pgstore/systemflags.go, actionworker/worker.go's handle()) —
	// root tier ONLY (isRootSuperAdmin, not isSuperAdmin): stricter than the
	// rest of this file because it silences every automated Rule Engine
	// action fleet-wide, not just one user/group.
	GlobalPause  ID = "globalpause"
	GlobalResume ID = "globalresume"
	// FindUser answers "which groups is this user relevant to" — a
	// support lookup, see
	// services/command-handler/cmdhandler/finduser.go.
	FindUser ID = "finduser"
	// FindGroup answers "which known group's title matches this text" — the
	// group-search counterpart of FindUser, see
	// services/command-handler/cmdhandler/findgroup.go.
	FindGroup ID = "findgroup"
	// Ping (2026-08-16, direct user request) — DM-only, super-admin-gated
	// latency diagnostic: receive/processing/send, each in seconds. See
	// services/command-handler/cmdhandler/ping.go.
	Ping ID = "ping"
	// Bot answers "is this bot alive and does it have the rights it needs
	// here" — public, like Ping. Echo repeats an admin's text back into
	// the chat and is admin-gated through this registry.
	Bot ID = "bot"
	// BotStatus is the "can this bot actually work here" card that «ربات»
	// used to print before it became a greeting.
	BotStatus ID = "botstatus"
	Echo      ID = "echo"
	// SetTitle sets a target USER's custom nickname (shown in /info) — not
	// to be confused with SetGroupTitle below, which changes the GROUP's
	// own Telegram title. Two different, deliberately distinct commands.
	SetTitle ID = "settitle"
	// ClearTitle is SetTitle's exact inverse (2026-08-26, "Titleuser {
	// Set/Del/Call }") — removes a target user's group title. Same
	// TargetUser default as SetTitle (reply or @username/id resolves the
	// target the same way); no free-text argument needed.
	ClearTitle ID = "cleartitle"
	// SetGroupTitle (plan 083) calls Telegram's setChatTitle to rename the
	// group itself — the underlying client method existed since plan
	// 017/030's API-coverage pass but had no command/ActionType wiring it
	// up at all until now (see models.ActionSetGroupTitle). Free-text
	// argument (the new title), TargetNone (no reply/user resolution).
	SetGroupTitle      ID = "setgrouptitle"
	SetForward         ID = "setforward"
	SetHashtag         ID = "sethashtag"
	SetInline          ID = "setinline"
	SetAutoDelete      ID = "setautodelete"
	SetBotMessageDedup ID = "setbotmessagededup"
	SetCommandCleanup  ID = "setcommandcleanup"
	// SetLogChannel points this group's moderation events at a separate
	// chat/channel (plan 008 §8.6) — a value-argument settings command,
	// same shape as SetAutoDelete/SetHashtag.
	SetLogChannel ID = "setlogchannel"
	// SetLanguage sets GroupOutputLocale (Plan 013 §8.1) — the language
	// welcome/moderation/rules/panel text renders in for this group. A
	// value-argument settings command, same shape as SetAutoDelete/
	// SetHashtag; the value itself is validated against currently-loaded
	// locale.NormalizeBCP47/IsKnownLang (plan 044-046), not a free string.
	SetLanguage ID = "setlanguage"
	// SetForcedJoin/SetCaptchaType (plan 075) set two group-settings
	// fields the forced-join gate and multi-mode captcha (both fully
	// built and enforced, events-manager) had no way to ever configure —
	// a real bug (same class as plan 068/072), not previously-unbuilt
	// scope. Value-argument settings commands, same shape as
	// SetAutoDelete/SetHashtag.
	SetForcedJoin  ID = "setforcedjoin"
	SetCaptchaType ID = "setcaptchatype"
	// The 8 below (plan 076) close out every remaining "value setting,
	// not panel-exposed yet" field found by the same whole-codebase sweep
	// that found SetForcedJoin/SetCaptchaType — each backs a real,
	// already-enforced Settings field with a system-default fallback that
	// had no command anywhere. SetEmergencyPolicy is the one qualitative
	// case (3 real distinct implemented behaviors — mute/kick/reject —
	// permanently locked to the default); the other 7 are pure numeric
	// threshold tuning knobs (system default already sensible, this only
	// adds per-group customization).
	SetEmergencyPolicy    ID = "setemergencypolicy"
	SetMaxTextLength      ID = "setmaxtextlength"
	SetFloodMax           ID = "setfloodmax"
	SetFloodWindow        ID = "setfloodwindow"
	SetCaptchaMaxAttempts ID = "setcaptchamaxattempts"
	SetEmergencyDuration  ID = "setemergencyduration"
	SetCaptchaKickSecs    ID = "setcaptchakicksecs"
	SetForcedAddCount     ID = "setforcedaddcount"
	// SetWarnLimit (plan 081) — WarnLimit is read by /warn's own auto-ban
	// threshold check (handleWarn, warn.go) and set by /setup, but had no
	// command anywhere to change it afterward. Same "field exists, no
	// setter" bug class as the 8 above, found via a reference-bot
	// comparison rather than a fresh field sweep.
	SetWarnLimit ID = "setwarnlimit"
	// SetTempMedia (plan 089 Phase 2, رسانه موقت): same "*int threshold,
	// 0/off clears it" shape as SetMaxTextLength — auto-deletes a group's
	// own media messages this many seconds after they're posted.
	SetTempMedia ID = "settempmedia"
	// SetMinTextLength (2026-09-03) is SetMaxTextLength's mirror image, added
	// alongside the new Settings.MinTextLength field and ShortTextRule. Same
	// "*int threshold, 0/off clears it" shape as SetMaxTextLength, so the two
	// halves of «قفل طول متن» are configured identically — the only asymmetry
	// is that clearing the minimum disables the check outright (there is no
	// system default beneath it), while clearing the maximum falls back to
	// LONG_TEXT_THRESHOLD.
	SetMinTextLength ID = "setmintextlength"
	// Welcome/Goodbye templates (plan 008 §8.5).
	SetWelcome   ID = "setwelcome"
	ClearWelcome ID = "clearwelcome"
	SetGoodbye   ID = "setgoodbye"
	ClearGoodbye ID = "cleargoodbye"
	// Disable command per group (plan 008 §8.7).
	DisableCommand ID = "disable"
	EnableCommand  ID = "enable"
	ListDisabled   ID = "disabled"

	// AllowMention/AllowLink (2026-08-25, "این ها رو میتونی وایت لیست
	// کنی؟"): whitelist a single username/domain against the mention/link
	// locks without turning the lock itself off.
	AllowMention   ID = "allowmention"
	UnallowMention ID = "unallowmention"
	AllowLink      ID = "allowlink"
	UnallowLink    ID = "unallowlink"
	// Backup/Restore settings (plan 008 §8.9).
	Backup  ID = "backup"
	Restore ID = "restore"
	// CurrentSettings (2026-08-29, explicit user request — "تنظیمات رو
	// میزینیم باید تنظیمات فعلی گروه رو نمایش بده نه پنل رو") is
	// deliberately separate from Backup: Backup's JSON blob is a
	// machine-restorable snapshot for Restore, this is a human-readable
	// text summary of only the currently-active locks and their
	// configured actions — see cmdhandler's currentsettings.go.
	CurrentSettings ID = "currentsettings"
	// SetCommandWord lets a group admin add a custom trigger word for an
	// existing command, on top of (never replacing) the global JSON
	// defaults — see ResolveForGroup and shared/redisstore's
	// GroupCommandTrigger methods.
	SetCommandWord ID = "setcommandword"
	Price          ID = "price"
	Weather        ID = "weather"
	Rate           ID = "rate"
	Gold           ID = "gold"
	// Exempt/Unexempt back prog.md-adjacent §5's exemption/approval concept
	// (Rose's Approvals, DigiAnti's معاف list, phase 3G): a lighter trust
	// tier than admin — immune to automated Rule Engine actions, no actual
	// moderation power granted.
	Exempt   ID = "exempt"
	Unexempt ID = "unexempt"
	// AddVIP/RemoveVIP (plan 089 Phase 2, DigiAnti's اعضای ویژه): same
	// Rule-Engine immunity as Exempt/Unexempt, deliberately a separate
	// list — see groupsettings.VIPEntry's own doc comment for why.
	AddVIP    ID = "addvip"
	RemoveVIP ID = "removevip"
	// Notes (Rose §6.2 / DigiAnti's پاسخ‌های خودکار — manual /get
	// retrieval only this pass; the #trigger hashtag-retrieval form is a
	// follow-up) and Filters (Rose §6.1 / DigiAnti's کلمات فیلتر —
	// automatic on any matching message) — phase 3I.
	SaveNote    ID = "save"
	GetNote     ID = "get"
	ListNotes   ID = "notes"
	ClearNote   ID = "clearnote"
	SaveFilter  ID = "filter"
	StopFilter  ID = "stop"
	ListFilters ID = "filters"
	// Warn/ban/violation management (plan 008 §8.3).
	ListWarns  ID = "warns"
	ClearWarns ID = "clearwarns"
	// ClearFilters/ClearVIPs (plan 089 Phase 2 continued, DigiAnti's own
	// پاکسازی فیلتری‌ها / پاکسازی ویژه‌ها) — bulk-clear an entire
	// per-group list at once, not a single-target removal like
	// DeleteFilter/RemoveVIP already are.
	ClearFilters     ID = "clearfilters"
	ClearVIPs        ID = "clearvips"
	BanList          ID = "banlist"
	MuteList         ID = "mutelist"
	ListViolations   ID = "violations"
	ResolveViolation ID = "resolveviolation"
	IgnoreViolation  ID = "ignoreviolation"
	// Invite link lifecycle (plan 008 §8.8).
	InviteLinks ID = "invitelinks"
	NewLink     ID = "newlink"
	RevokeLink  ID = "revokelink"
	LinkStats   ID = "linkstats"
	// Emergency/Under-Attack mode (plan 008 §9.4).
	UnderAttack ID = "underattack"
	NoAttack    ID = "noattack"
	// Global verified users (plan 008 §9.2).
	VerifyStats ID = "verifystats"
	Unverify    ID = "unverify"
	// Federation (plan 008 §10) — every command is typed inside the group
	// it affects; a federation is managed from whichever group its owner
	// is admin of, there is no separate PM-based management surface this
	// pass (flagged as a follow-up, not built here).
	NewFed         ID = "newfed"
	RenameFed      ID = "renamefed"
	JoinFed        ID = "joinfed"
	LeaveFed       ID = "leavefed"
	FedInfo        ID = "fedinfo"
	FedAdmins      ID = "fedadmins"
	AddFedAdmin    ID = "addfedadmin"
	RemoveFedAdmin ID = "removefedadmin"
	FBan           ID = "fban"
	UnFBan         ID = "unfban"
	FedBans        ID = "fedbans"
	// Scheduled posts and Night Mode (plan 008 §11).
	SchedulePost ID = "schedulepost"
	ListPosts    ID = "listposts"
	PausePost    ID = "pausepost"
	ResumePost   ID = "resumepost"
	CancelPost   ID = "cancelpost"
	// NightMode is retained as the stable canonical ID for setting the
	// daily automatic lock. The user-facing name is Auto Lock; keeping the
	// ID avoids breaking stored per-group aliases and older clients.
	NightMode      ID = "nightmode"
	RemAutoLock    ID = "remautolock"
	AutoLockStatus ID = "autolockstatus"
	// Points/Levels and Lottery (plan 008 §14.1/§14.2) — explicitly
	// optional/P3 community features, never required for moderation.
	Points        ID = "points"
	Leaderboard   ID = "leaderboard"
	Checkin       ID = "checkin"
	AddPoints     ID = "addpoints"
	Lottery       ID = "lottery"
	JoinLottery   ID = "joinlottery"
	EndLottery    ID = "endlottery"
	CancelLottery ID = "cancellottery"
	// InstallHelper (2026-08-31 explicit user request, "نصب ربات کمکی")
	// asks the userbot fleet's always-on "default" account
	// (services/userbot-pool) to join THIS group via a freshly generated
	// invite link, then promotes it automatically when this bot itself
	// already has promote rights here — see cmdhandler/installhelper.go.
	// Group-scoped only (no group context in a DM), gated at the same
	// PermManageAdmins tier as Promote/Demote/ReloadAdmins since its whole
	// point is granting the helper account admin rights.
	InstallHelper ID = "installhelper"
	// JoinToLink (2026-08-31, same request) is the root-admin-only,
	// works-anywhere counterpart: join the userbot to an arbitrary invite
	// link given as an argument, not necessarily the chat the command was
	// typed in. DM-only in practice (see dispatcher's privateAdminCommands)
	// but not tied to a group's own permission system at all — permNone,
	// isRootSuperAdmin checked inside the handler, same "handled specially"
	// precedent as Userbotlogin. See cmdhandler/jointolink.go.
	JoinToLink ID = "jointolink"
	// JoinAllBots (2026-09-01 explicit user request: "یه دستور بذار وقتی
	// من میزنم همه یوزربات ها بیان تو اون گروه" — a command so every
	// userbot joins that group when I run it) brings EVERY known userbot
	// account (ListAllUserbotSlots — every type, not just "helper") into
	// the group the command was typed in, via one freshly generated
	// invite link shared across all of them. Unlike InstallHelper (a
	// single type-resolved account, group-admin-tier gated) this is a
	// fleet-wide operation, so it takes JoinToLink's own gating shape
	// instead: permNone, isRootSuperAdmin checked inside the handler, not
	// a groupsettings capability — a group's own owner/admin must not be
	// able to trigger every fleet account joining their group. Unlike
	// JoinToLink, though, it acts on the group it was typed in (like
	// InstallHelper), not an arbitrary invite-link argument. See
	// cmdhandler/joinallbots.go.
	JoinAllBots ID = "joinallbots"
)

// Route says which NATS subject family a resolved command publishes to.
type Route int

const (
	RouteCommand Route = iota // → SubjectCommand (command-handler)
	RouteUtility              // → SubjectUtility (utility-market)
)

const permNone = 0

// TargetShape says what a command acts on, so command-handler can dispatch
// to the right resolution step *before* falling into the generic
// resolveTarget-then-mapCommandToAction path — a command that acts on the
// whole group (Lock) must never be asked to resolve a target user, and one
// that acts on a specific message (Delete, Pin, Report) must never have its
// own reply target confused with the command message it was typed in.
type TargetShape int

const (
	// TargetUser is the default (zero value, so existing registry entries
	// that don't set it keep today's behavior): resolveTarget finds a
	// target user via reply/@username/numeric id.
	TargetUser TargetShape = iota
	// TargetNone is a group-scoped command (e.g. /lock, /unlock, /rules) —
	// no target resolution of any kind, acts on the group itself.
	TargetNone
	// TargetMessage acts on a specific message — ReplyToID when the
	// command was sent as a reply (e.g. /del, /pin, /report). Unlike
	// TargetUser this is never resolved from an @username/numeric
	// argument; each TargetMessage command decides for itself whether a
	// missing reply is an error (Pin, Report) or a fallback to a
	// group-wide action (Unpin with no reply unpins everything).
	TargetMessage
)

// Spec is everything about one command that isn't business logic.
type Spec struct {
	ID    ID
	Route Route
	// Perm is the groupsettings capability required to run this command.
	// 0 means "use the caller's own default" (command-handler defaults to
	// PermBan, matching its pre-registry behavior for anything unlisted).
	Perm int
	// Target says what this command resolves against before it runs — see
	// TargetShape. Zero value is TargetUser, today's universal behavior.
	Target TargetShape
	// Triggers maps a language tag ("en", "fa", ...) to every word/phrase
	// that means this command in that language. "en" must be present.
	// Populated at init from triggers.json (see reload.go), not written
	// inline here.
	Triggers map[string][]string
}

// registry holds every command's structural identity (ID/Route/Perm).
// Trigger words are attached separately at init from the loaded catalog —
// see rebuildIndex below — so this list never needs to change just
// because a translator adds a word.
var registry = []Spec{
	{ID: Ban, Route: RouteCommand, Perm: groupsettings.PermBan},
	{ID: Kick, Route: RouteCommand, Perm: groupsettings.PermBan},
	{ID: Unban, Route: RouteCommand, Perm: groupsettings.PermBan},
	{ID: Mute, Route: RouteCommand, Perm: groupsettings.PermMute},
	{ID: Unmute, Route: RouteCommand, Perm: groupsettings.PermMute},
	{ID: Warn, Route: RouteCommand, Perm: groupsettings.PermWarn},
	{ID: Unwarn, Route: RouteCommand, Perm: groupsettings.PermWarn},
	{ID: Delete, Route: RouteCommand, Perm: groupsettings.PermDelete, Target: TargetMessage},
	{ID: Purge, Route: RouteCommand, Perm: groupsettings.PermDelete, Target: TargetMessage},
	{ID: SPurge, Route: RouteCommand, Perm: groupsettings.PermDelete, Target: TargetMessage},
	{ID: Lock, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	{ID: Unlock, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	// PermPin (not permNone): pinning/unpinning is a real admin capability,
	// not a public action — see groupsettings.CanPin.
	{ID: Pin, Route: RouteCommand, Perm: groupsettings.PermPin, Target: TargetMessage},
	{ID: Unpin, Route: RouteCommand, Perm: groupsettings.PermPin, Target: TargetMessage},
	{ID: Promote, Route: RouteCommand, Perm: groupsettings.PermManageAdmins},
	{ID: Demote, Route: RouteCommand, Perm: groupsettings.PermManageAdmins},
	{ID: Admins, Route: RouteCommand, Perm: groupsettings.PermBan, Target: TargetNone},
	// Rules and Report are public/read commands — any group member may
	// view rules or report a message, so command-handler bypasses the
	// generic admin-permission gate for both entirely (same "handled
	// specially" precedent as Info/Id) rather than relying on permNone's
	// fallback-to-PermBan default, which would wrongly require ban rights.
	{ID: Rules, Route: RouteCommand, Perm: permNone, Target: TargetNone},
	{ID: SetRules, Route: RouteCommand, Perm: groupsettings.PermManageRules, Target: TargetMessage},
	{ID: ClearRules, Route: RouteCommand, Perm: groupsettings.PermManageRules, Target: TargetNone},
	{ID: Report, Route: RouteCommand, Perm: permNone, Target: TargetMessage},
	{ID: Info, Route: RouteCommand, Perm: groupsettings.PermBan},
	{ID: Id, Route: RouteCommand, Perm: groupsettings.PermBan},
	// ChatStatus: PermBan (same tier as Info/Id above), not PermConfig —
	// it's a read-only lookup like Info/Id, not a settings mutation like
	// /setlanguage et al., so any admin who can already see /info/
	// /id can see this too.
	{ID: ChatStatus, Route: RouteCommand, Perm: groupsettings.PermBan},
	{ID: GroupIntel, Route: RouteCommand, Perm: groupsettings.PermManageGroupIntelligence},
	{ID: ReloadAdmins, Route: RouteCommand, Perm: groupsettings.PermManageAdmins},
	{ID: BotAdmin, Route: RouteCommand, Perm: groupsettings.PermManageAdmins},
	{ID: RemoveBotAdmin, Route: RouteCommand, Perm: groupsettings.PermManageAdmins},
	// Help: PermBan, same tier as Info/Id/ChatStatus/GroupIntel above — a
	// read-only lookup, not a settings mutation.
	{ID: Help, Route: RouteCommand, Perm: groupsettings.PermBan},
	{ID: Setup, Route: RouteCommand, Perm: permNone}, // handled specially, bypasses the generic gate
	// The preset variants bypass the generic gate for the exact same
	// reason Setup itself does — handleSetupCommand does its own
	// CanManageSettings/creator-fallback check, same function, same
	// permission logic, just pre-selecting a different starting profile.
	{ID: SetupChat, Route: RouteCommand, Perm: permNone},
	{ID: SetupProgramming, Route: RouteCommand, Perm: permNone},
	{ID: SetupAI, Route: RouteCommand, Perm: permNone},
	{ID: SetupEducation, Route: RouteCommand, Perm: permNone},
	{ID: SetupGaming, Route: RouteCommand, Perm: permNone},
	{ID: Reinstall, Route: RouteCommand, Perm: permNone}, // handled specially, bypasses the generic gate — see handleSetupCommand's own permission check
	{ID: ReinstallChat, Route: RouteCommand, Perm: permNone},
	{ID: ReinstallProgramming, Route: RouteCommand, Perm: permNone},
	{ID: ReinstallAI, Route: RouteCommand, Perm: permNone},
	{ID: ReinstallEducation, Route: RouteCommand, Perm: permNone},
	{ID: ReinstallGaming, Route: RouteCommand, Perm: permNone},
	{ID: Userbotlogin, Route: RouteCommand, Perm: permNone, Target: TargetNone}, // handled specially — isSuperAdmin checked inside the handler, see cmdhandler/userbotlogin.go
	// /panel's toggles are all group locks/on-off switches, so
	// PermManageLocks (not the more general PermConfig) is the closest fit
	// now that it exists.
	{ID: Panel, Route: RouteCommand, Perm: groupsettings.PermManageLocks},
	{ID: Start, Route: RouteCommand, Perm: permNone, Target: TargetNone},
	{ID: WarnSettings, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	// PermConfig is the base gate (matches every other settings command);
	// the stronger owner-only restriction is enforced inside the handler
	// itself, not expressible as a groupsettings permission bit.
	{ID: AntiBetraySettings, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	// permNone: authorization isn't a groupsettings capability at all here
	// — command-handler's own SUPER_ADMIN_IDS check gates it, same
	// "handled specially, bypasses the generic gate" precedent as Setup.
	{ID: SuperPanel, Route: RouteCommand, Perm: permNone},
	{ID: AddSuperAdmin, Route: RouteCommand, Perm: permNone},
	{ID: RemoveSuperAdmin, Route: RouteCommand, Perm: permNone},
	{ID: GlobalBan, Route: RouteCommand, Perm: permNone},
	{ID: GlobalUnban, Route: RouteCommand, Perm: permNone},
	{ID: GlobalMute, Route: RouteCommand, Perm: permNone},
	{ID: GlobalUnmute, Route: RouteCommand, Perm: permNone},
	{ID: GlobalExempt, Route: RouteCommand, Perm: permNone},
	{ID: GlobalUnexempt, Route: RouteCommand, Perm: permNone},
	{ID: GlobalTitle, Route: RouteCommand, Perm: permNone},
	{ID: GlobalBroadcast, Route: RouteCommand, Perm: permNone},
	{ID: GlobalPause, Route: RouteCommand, Perm: permNone},
	{ID: GlobalResume, Route: RouteCommand, Perm: permNone},
	{ID: FindUser, Route: RouteCommand, Perm: permNone},
	{ID: FindGroup, Route: RouteCommand, Perm: permNone},
	{ID: Ping, Route: RouteCommand, Perm: permNone},
	{ID: Bot, Route: RouteCommand, Perm: permNone, Target: TargetNone},
	{ID: BotStatus, Route: RouteCommand, Perm: permNone, Target: TargetNone},
	// Echo is the one of the three that is NOT public: handler.go's
	// generic capability gate denies it to non-admins before it reaches a
	// handler, so publiccommands.go does no permission work for it.
	{ID: Echo, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	// /settitle sets a per-user custom nickname — not really a "lock" or
	// "welcome" concern, so it stays on the general PermConfig capability.
	{ID: SetTitle, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: ClearTitle, Route: RouteCommand, Perm: groupsettings.PermConfig},
	// SetGroupTitle: same PermConfig tier as SetTitle above — TargetNone
	// since its argument is free-text (the new group title), not a
	// user reference.
	{ID: SetGroupTitle, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	{ID: Exempt, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: Unexempt, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: AddVIP, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: RemoveVIP, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SaveNote, Route: RouteCommand, Perm: groupsettings.PermConfig},
	// GetNote/ListNotes/ListFilters: permNone, not PermBan — found
	// 2026-08-17 via scenario testing against a real running stack (a
	// fresh non-admin group member's /get was silently denied). Notes and
	// filters exist so *any* member can retrieve them (Rose §6.2/6.3's own
	// design this feature was modeled after — "/get"/"#trigger" is
	// explicitly member-facing, only /save|/filter|/clearnote|/stop are
	// admin-gated at PermConfig above/below). PermBan — the ability to ban
	// users — has no logical connection to reading a saved note; this was
	// a copy/paste mistake, not an intentional restriction.
	{ID: GetNote, Route: RouteCommand, Perm: permNone},
	{ID: ListNotes, Route: RouteCommand, Perm: permNone},
	{ID: ClearNote, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SaveFilter, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: StopFilter, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: ListFilters, Route: RouteCommand, Perm: permNone},
	// Warn/ban/violation management (plan 008 §8.3) — all fully special-
	// cased in command-handler (like Info/Id), so Target is left at its
	// TargetUser default except the two group/global-scoped list commands.
	{ID: ListWarns, Route: RouteCommand, Perm: groupsettings.PermBan},
	{ID: ClearWarns, Route: RouteCommand, Perm: groupsettings.PermWarn},
	{ID: ClearFilters, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: ClearVIPs, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: BanList, Route: RouteCommand, Perm: groupsettings.PermBan, Target: TargetNone},
	{ID: MuteList, Route: RouteCommand, Perm: groupsettings.PermBan, Target: TargetNone},
	{ID: ListViolations, Route: RouteCommand, Perm: groupsettings.PermBan},
	{ID: ResolveViolation, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	{ID: IgnoreViolation, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	{ID: InviteLinks, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	{ID: NewLink, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	{ID: RevokeLink, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	{ID: LinkStats, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	{ID: UnderAttack, Route: RouteCommand, Perm: groupsettings.PermEmergencyMode, Target: TargetNone},
	{ID: NoAttack, Route: RouteCommand, Perm: groupsettings.PermEmergencyMode, Target: TargetNone},
	{ID: VerifyStats, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	{ID: Unverify, Route: RouteCommand, Perm: groupsettings.PermBan},
	{ID: NewFed, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	{ID: RenameFed, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	{ID: JoinFed, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	{ID: LeaveFed, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	{ID: FedInfo, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	{ID: FedAdmins, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	{ID: AddFedAdmin, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: RemoveFedAdmin, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: FBan, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: UnFBan, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: FedBans, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	{ID: SchedulePost, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetMessage},
	{ID: ListPosts, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	{ID: PausePost, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	{ID: ResumePost, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	{ID: CancelPost, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	{ID: NightMode, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	{ID: RemAutoLock, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	{ID: AutoLockStatus, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	// Points/Leaderboard/Checkin/JoinLottery are public (any member usable,
	// no admin permission) — dispatched before the generic admin gate in
	// command-handler, same "handled specially" precedent as Rules/Report.
	{ID: Points, Route: RouteCommand, Perm: permNone, Target: TargetNone},
	{ID: Leaderboard, Route: RouteCommand, Perm: permNone, Target: TargetNone},
	{ID: Checkin, Route: RouteCommand, Perm: permNone, Target: TargetNone},
	{ID: JoinLottery, Route: RouteCommand, Perm: permNone, Target: TargetNone},
	{ID: AddPoints, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: Lottery, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	{ID: EndLottery, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	{ID: CancelLottery, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	{ID: SetForward, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SetHashtag, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SetInline, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SetAutoDelete, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SetBotMessageDedup, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SetCommandCleanup, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SetLogChannel, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SetLanguage, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SetForcedJoin, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SetCaptchaType, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SetEmergencyPolicy, Route: RouteCommand, Perm: groupsettings.PermEmergencyMode},
	{ID: SetMaxTextLength, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SetMinTextLength, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SetFloodMax, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SetFloodWindow, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SetCaptchaMaxAttempts, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SetEmergencyDuration, Route: RouteCommand, Perm: groupsettings.PermEmergencyMode},
	{ID: SetCaptchaKickSecs, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SetForcedAddCount, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SetWarnLimit, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SetTempMedia, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SetWelcome, Route: RouteCommand, Perm: groupsettings.PermManageWelcome, Target: TargetMessage},
	{ID: ClearWelcome, Route: RouteCommand, Perm: groupsettings.PermManageWelcome, Target: TargetNone},
	{ID: SetGoodbye, Route: RouteCommand, Perm: groupsettings.PermManageWelcome, Target: TargetMessage},
	{ID: ClearGoodbye, Route: RouteCommand, Perm: groupsettings.PermManageWelcome, Target: TargetNone},
	{ID: DisableCommand, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	{ID: EnableCommand, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	{ID: ListDisabled, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	{ID: AllowMention, Route: RouteCommand, Perm: groupsettings.PermManageLocks, Target: TargetNone},
	{ID: UnallowMention, Route: RouteCommand, Perm: groupsettings.PermManageLocks, Target: TargetNone},
	{ID: AllowLink, Route: RouteCommand, Perm: groupsettings.PermManageLocks, Target: TargetNone},
	{ID: UnallowLink, Route: RouteCommand, Perm: groupsettings.PermManageLocks, Target: TargetNone},
	{ID: Backup, Route: RouteCommand, Perm: groupsettings.PermRestoreConfig, Target: TargetNone},
	{ID: CurrentSettings, Route: RouteCommand, Perm: groupsettings.PermManageLocks, Target: TargetNone},
	{ID: Restore, Route: RouteCommand, Perm: groupsettings.PermRestoreConfig, Target: TargetMessage},
	{ID: SetCommandWord, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: InstallHelper, Route: RouteCommand, Perm: groupsettings.PermManageAdmins, Target: TargetNone},
	// permNone: authorization isn't a groupsettings capability here — the
	// bot's own root/owner tier gates it inside the handler, same
	// "handled specially" precedent as Userbotlogin/SuperPanel above.
	{ID: JoinToLink, Route: RouteCommand, Perm: permNone, Target: TargetNone},
	// permNone: same reasoning as JoinToLink immediately above — a
	// fleet-wide operation gated on isRootSuperAdmin inside the handler,
	// not a groupsettings capability a group's own owner/admin could hold.
	{ID: JoinAllBots, Route: RouteCommand, Perm: permNone, Target: TargetNone},
	{ID: Price, Route: RouteUtility},
	{ID: Weather, Route: RouteUtility},
	{ID: Rate, Route: RouteUtility},
	{ID: Gold, Route: RouteUtility},
}

// commandIndex is immutable after publication. Reloading builds a complete
// replacement and swaps one pointer, so Resolve/Get can run concurrently with
// a locale reload without racing on Go maps or observing a half-built index.
type commandIndex struct {
	byTrigger       map[string]ID
	byLanguage      map[string]map[string]ID
	bySpec          map[ID]Spec
	maxTriggerWords int
}

var liveIndex atomic.Pointer[commandIndex]

func init() {
	rebuildIndex(freshTriggerBaseline())
}

// rebuildIndex attaches triggers (ID string → lang → words, as loaded by
// reload.go) onto registry's structural specs and rebuilds the lookup
// maps. Called at init with the embedded baseline, and again by
// reload.go/kv.go whenever a new catalog arrives — the only writers,
// both funnelling through here so the two maps can never drift apart.
func rebuildIndex(triggers map[string]map[string][]string) {
	newBySpec := make(map[ID]Spec, len(registry))
	newByTrigger := make(map[string]ID, len(registry)*2)
	newByLanguage := make(map[string]map[string]ID)
	newMaxWords := 1

	// Canonical IDs are reserved before localized aliases are loaded. An
	// operator typo such as assigning "ban" to another command must never
	// make the stable /ban API route somewhere else.
	for _, spec := range registry {
		canonical := normalizeTrigger(string(spec.ID))
		newByTrigger[canonical] = spec.ID
		putLanguageTrigger(newByLanguage, "en", canonical, spec.ID)
	}

	for _, spec := range registry {
		spec.Triggers = triggers[string(spec.ID)]
		newBySpec[spec.ID] = spec
		for lang, words := range spec.Triggers {
			lang = normalizeLanguageTag(lang)
			for _, w := range words {
				w = normalizeTrigger(w)
				if w == "" {
					continue
				}
				// First registry entry wins an alias collision. This is
				// deterministic (unlike map iteration), while the reserved
				// canonical IDs above always retain the strongest priority.
				if _, exists := newByTrigger[w]; !exists {
					newByTrigger[w] = spec.ID
				}
				putLanguageTrigger(newByLanguage, lang, w, spec.ID)
				// Persian compound words are typed inconsistently with a
				// normal space, ZWNJ, or no separator at all. Keep a compact
				// lookup form too, so all three spellings behave the same.
				compact := compactTrigger(w)
				if _, exists := newByTrigger[compact]; !exists {
					newByTrigger[compact] = spec.ID
				}
				putLanguageTrigger(newByLanguage, lang, compact, spec.ID)
				if n := strings.Count(w, " ") + 1; n > newMaxWords {
					newMaxWords = n
				}
			}
		}
	}
	liveIndex.Store(&commandIndex{
		byTrigger:       newByTrigger,
		byLanguage:      newByLanguage,
		bySpec:          newBySpec,
		maxTriggerWords: newMaxWords,
	})
}

func normalizeLanguageTag(lang string) string {
	lang = strings.ToLower(strings.TrimSpace(lang))
	if base, _, ok := strings.Cut(lang, "-"); ok {
		return base
	}
	if base, _, ok := strings.Cut(lang, "_"); ok {
		return base
	}
	return lang
}

func putLanguageTrigger(index map[string]map[string]ID, lang, trigger string, id ID) {
	if lang == "" || trigger == "" {
		return
	}
	if index[lang] == nil {
		index[lang] = make(map[string]ID)
	}
	if _, exists := index[lang][trigger]; !exists {
		index[lang][trigger] = id
	}
}

// normalizeTrigger makes command matching tolerant of differences that are
// visually insignificant in everyday Persian typing. It deliberately does
// not transliterate words or remove ordinary punctuation: only letter forms,
// Arabic combining marks and separators that users/keyboards commonly vary.
func normalizeTrigger(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	separatorPending := false

	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		switch r {
		case '\u064a', '\u0649': // Arabic yeh/alef maksura -> Persian yeh
			r = '\u06cc'
		case '\u0643': // Arabic kaf -> Persian kaf
			r = '\u06a9'
		case '\u0622', '\u0623', '\u0625', '\u0671': // alef variants
			r = '\u0627'
		case '\u0629', '\u06c0', '\u06be': // heh variants
			r = '\u0647'
		case '\u0624':
			r = '\u0648'
		case '\u0640': // Arabic tatweel is purely decorative
			continue
		}

		if unicode.Is(unicode.Mn, r) { // harakat/combining marks
			continue
		}
		if unicode.IsSpace(r) || r == '\u200c' || r == '\u200d' || r == '\u2060' {
			separatorPending = b.Len() > 0
			continue
		}
		if separatorPending {
			b.WriteByte(' ')
			separatorPending = false
		}
		b.WriteRune(r)
	}

	return b.String()
}

func compactTrigger(normalized string) string {
	return strings.ReplaceAll(normalized, " ", "")
}

func resolveFromIndex(idx *commandIndex, raw string) (ID, bool) {
	normalized := normalizeTrigger(raw)
	if id, ok := idx.byTrigger[normalized]; ok {
		return id, true
	}
	id, ok := idx.byTrigger[compactTrigger(normalized)]
	return id, ok
}

func resolveForLanguagesFromIndex(idx *commandIndex, raw string, languages []string) (ID, bool) {
	normalized := normalizeTrigger(raw)
	compact := compactTrigger(normalized)
	for _, lang := range languages {
		langIndex := idx.byLanguage[normalizeLanguageTag(lang)]
		if id, ok := langIndex[normalized]; ok {
			return id, true
		}
		if id, ok := langIndex[compact]; ok {
			return id, true
		}
	}
	return "", false
}

// Resolve maps raw input — a trigger word in any registered language, or
// an already-canonical ID — to its canonical ID, using only the global
// catalog (embedded baseline plus any operator-configured override/NATS
// update, see reload.go/kv.go). ok is false when raw isn't a recognized
// command at all. raw may itself be a multi-word phrase (matched as a
// single exact string) — use ResolveText instead when raw is a whole
// incoming message and you need the trigger's word-count boundary found
// for you. Use ResolveForGroup instead of either when a per-group custom
// trigger word should also be considered.
func Resolve(raw string) (ID, bool) {
	idx := liveIndex.Load()
	if idx == nil {
		return "", false
	}
	return resolveFromIndex(idx, raw)
}

// ResolveForLanguages is Resolve restricted to aliases from the requested
// languages. Canonical command IDs belong to English, so callers that include
// "en" retain the stable API surface while excluding aliases from unrelated
// group languages.
func ResolveForLanguages(raw string, languages ...string) (ID, bool) {
	idx := liveIndex.Load()
	if idx == nil {
		return "", false
	}
	return resolveForLanguagesFromIndex(idx, raw, languages)
}

// splitWords recognizes the same separators normalizeTrigger does, while
// retaining byte offsets into the original input. That lets ResolveText accept
// normal spaces, non-breaking spaces and نیم‌فاصله alike without rebuilding or
// otherwise corrupting a multi-line argument.
func splitWords(s string, limit int) (words []string, ends []int) {
	wordStart := -1
	for offset, r := range s {
		separator := unicode.IsSpace(r) || r == '\u200c' || r == '\u200d' || r == '\u2060'
		if separator {
			if wordStart >= 0 {
				words = append(words, s[wordStart:offset])
				ends = append(ends, offset)
				wordStart = -1
				if len(words) == limit {
					return words, ends
				}
			}
			continue
		}
		if wordStart < 0 {
			wordStart = offset
		}
	}
	if wordStart >= 0 && len(words) < limit {
		words = append(words, s[wordStart:])
		ends = append(ends, len(s))
	}
	return words, ends
}

func trimTriggerSeparatorsLeft(s string) string {
	return strings.TrimLeftFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || r == '\u200c' || r == '\u200d' || r == '\u2060'
	})
}

// ResolveText finds the longest registered trigger — single- or
// multi-word — that is a whole-word prefix of text, and returns the
// remaining text (byte-exact, including any newlines an argument itself
// contains) as args. A no-prefix Persian trigger can be more than one
// word (e.g. "قفل همه", "پاک کردن اخطارها") — this tries progressively
// shorter word-count prefixes of text, LONGEST first, so a more specific
// multi-word trigger (e.g. "قفل کلمه" for /filter) takes priority over a
// shorter one that happens to also be its own prefix (e.g. "قفل" for
// /lock) — found and fixed 2026-08-13: without this, no multi-word
// trigger could ever match at all, since the previous caller (dispatcher.
// parseCommand) only ever looked at text's first single word. ok is false
// if no prefix of text (from 1 word up to min(maxTriggerWords,
// len(words))) matches any registered trigger.
func ResolveText(text string) (id ID, args string, ok bool) {
	idx := liveIndex.Load()
	if idx == nil {
		return "", "", false
	}
	words, ends := splitWords(text, idx.maxTriggerWords)
	for k := len(words); k >= 1; k-- {
		candidate := strings.Join(words[:k], " ")
		if resolved, found := resolveFromIndex(idx, candidate); found {
			return resolved, trimTriggerSeparatorsLeft(text[ends[k-1]:]), true
		}
	}
	return "", "", false
}

// ResolveTextForLanguages is ResolveText with language-scoped alias lookup.
// It still performs longest-prefix matching and preserves argument bytes.
func ResolveTextForLanguages(text string, languages ...string) (id ID, args string, ok bool) {
	idx := liveIndex.Load()
	if idx == nil {
		return "", "", false
	}
	words, ends := splitWords(text, idx.maxTriggerWords)
	for k := len(words); k >= 1; k-- {
		candidate := strings.Join(words[:k], " ")
		if resolved, found := resolveForLanguagesFromIndex(idx, candidate, languages); found {
			return resolved, trimTriggerSeparatorsLeft(text[ends[k-1]:]), true
		}
	}
	return "", "", false
}

// engineLookup, when set, lets shared/commandengine's declarative YAML
// registry answer Get for a command it has migrated, before this
// package's own hardcoded registry gets a chance to. nil until (and
// unless) something actually calls RegisterEngineLookup — a process that
// never imports shared/commandengine behaves exactly as before this
// existed.
var engineLookup atomic.Pointer[func(id ID, legacy Spec, legacyOK bool) (Spec, bool)]

// RegisterEngineLookup is shared/commandengine's own seam into this
// package's Get, added for the Phase 0 migration described in
// shared/commandengine's package doc. shared/commands cannot import
// shared/commandengine directly — commandengine needs the ID/Spec types
// defined in THIS file, so the dependency can only point one direction,
// and a plain function-pointer hook (populated by commandengine's own
// Init, called from a service's startup) is how the reverse direction
// still gets to participate in Get without an import cycle.
//
// fn receives this package's own answer for id (legacy/legacyOK) as a
// hint, computed unconditionally before fn is ever consulted — so an
// override can reuse Triggers/Route/etc. it has no reason to redefine
// (see shared/commandengine/registry.Definition.ToLegacySpec, the only
// current caller). Call exactly once per process, typically from a
// service's New()/main(); calling it again simply replaces the hook.
func RegisterEngineLookup(fn func(id ID, legacy Spec, legacyOK bool) (Spec, bool)) {
	engineLookup.Store(&fn)
}

// Get returns a command's full spec — shared/commandengine's registered
// hook (if any) is consulted first for a command it has migrated off this
// package's own hardcoded registry; every other command falls straight
// through to that registry exactly as before RegisterEngineLookup
// existed.
func Get(id ID) (Spec, bool) {
	idx := liveIndex.Load()
	var legacy Spec
	var legacyOK bool
	if idx != nil {
		legacy, legacyOK = idx.bySpec[id]
	}
	if fn := engineLookup.Load(); fn != nil {
		if spec, ok := (*fn)(id, legacy, legacyOK); ok {
			return spec, ok
		}
	}
	return legacy, legacyOK
}
