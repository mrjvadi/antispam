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
// (embedded baseline → optional LOCALE_LANG_DIR/commands.json override →
// NATS KV distribution, see reload.go/kv.go): adding a language's word for
// an existing command is a pure JSON edit, no rebuild required. ID, Route
// and Perm stay Go constants here because they're routing/authorization
// logic, not translatable text.
//
// Per-group custom trigger words (a group renaming a command to its own
// word) are a separate, Redis-backed layer on top of this — see
// ResolveForGroup.
package commands

import (
	"strings"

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
	Panel        ID = "panel"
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
	GlobalBan    ID = "globalban"
	GlobalUnban  ID = "globalunban"
	GlobalMute   ID = "globalmute"
	GlobalUnmute ID = "globalunmute"
	GlobalExempt ID = "globalexempt"
	GlobalTitle  ID = "globaltitle"
	// FindUser answers "which groups is this user relevant to" — a
	// support lookup, see
	// services/command-handler/cmdhandler/finduser.go.
	FindUser      ID = "finduser"
	SetTitle      ID = "settitle"
	SetForward    ID = "setforward"
	SetHashtag    ID = "sethashtag"
	SetInline     ID = "setinline"
	SetAutoDelete ID = "setautodelete"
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
	// Welcome/Goodbye templates (plan 008 §8.5).
	SetWelcome   ID = "setwelcome"
	ClearWelcome ID = "clearwelcome"
	SetGoodbye   ID = "setgoodbye"
	ClearGoodbye ID = "cleargoodbye"
	// Disable command per group (plan 008 §8.7).
	DisableCommand ID = "disable"
	EnableCommand  ID = "enable"
	ListDisabled   ID = "disabled"
	// Backup/Restore settings (plan 008 §8.9).
	Backup  ID = "backup"
	Restore ID = "restore"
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
	ListWarns        ID = "warns"
	ClearWarns       ID = "clearwarns"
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
	NightMode    ID = "nightmode"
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
	{ID: Setup, Route: RouteCommand, Perm: permNone}, // handled specially, bypasses the generic gate
	// /panel's toggles are all group locks/on-off switches, so
	// PermManageLocks (not the more general PermConfig) is the closest fit
	// now that it exists.
	{ID: Panel, Route: RouteCommand, Perm: groupsettings.PermManageLocks},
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
	{ID: GlobalTitle, Route: RouteCommand, Perm: permNone},
	{ID: FindUser, Route: RouteCommand, Perm: permNone},
	// /settitle sets a per-user custom nickname — not really a "lock" or
	// "welcome" concern, so it stays on the general PermConfig capability.
	{ID: SetTitle, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: Exempt, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: Unexempt, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SaveNote, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: GetNote, Route: RouteCommand, Perm: groupsettings.PermBan},
	{ID: ListNotes, Route: RouteCommand, Perm: groupsettings.PermBan},
	{ID: ClearNote, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SaveFilter, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: StopFilter, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: ListFilters, Route: RouteCommand, Perm: groupsettings.PermBan},
	// Warn/ban/violation management (plan 008 §8.3) — all fully special-
	// cased in command-handler (like Info/Id), so Target is left at its
	// TargetUser default except the two group/global-scoped list commands.
	{ID: ListWarns, Route: RouteCommand, Perm: groupsettings.PermBan},
	{ID: ClearWarns, Route: RouteCommand, Perm: groupsettings.PermWarn},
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
	{ID: SetLogChannel, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SetLanguage, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SetForcedJoin, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SetCaptchaType, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SetEmergencyPolicy, Route: RouteCommand, Perm: groupsettings.PermEmergencyMode},
	{ID: SetMaxTextLength, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SetFloodMax, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SetFloodWindow, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SetCaptchaMaxAttempts, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SetEmergencyDuration, Route: RouteCommand, Perm: groupsettings.PermEmergencyMode},
	{ID: SetCaptchaKickSecs, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SetForcedAddCount, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SetWarnLimit, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: SetWelcome, Route: RouteCommand, Perm: groupsettings.PermManageWelcome, Target: TargetMessage},
	{ID: ClearWelcome, Route: RouteCommand, Perm: groupsettings.PermManageWelcome, Target: TargetNone},
	{ID: SetGoodbye, Route: RouteCommand, Perm: groupsettings.PermManageWelcome, Target: TargetMessage},
	{ID: ClearGoodbye, Route: RouteCommand, Perm: groupsettings.PermManageWelcome, Target: TargetNone},
	{ID: DisableCommand, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	{ID: EnableCommand, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	{ID: ListDisabled, Route: RouteCommand, Perm: groupsettings.PermConfig, Target: TargetNone},
	{ID: Backup, Route: RouteCommand, Perm: groupsettings.PermRestoreConfig, Target: TargetNone},
	{ID: Restore, Route: RouteCommand, Perm: groupsettings.PermRestoreConfig, Target: TargetMessage},
	{ID: SetCommandWord, Route: RouteCommand, Perm: groupsettings.PermConfig},
	{ID: Price, Route: RouteUtility},
	{ID: Weather, Route: RouteUtility},
	{ID: Rate, Route: RouteUtility},
	{ID: Gold, Route: RouteUtility},
}

var (
	byTrigger = map[string]ID{}
	bySpec    = map[ID]Spec{}
)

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
	for _, spec := range registry {
		spec.Triggers = triggers[string(spec.ID)]
		newBySpec[spec.ID] = spec
		for _, words := range spec.Triggers {
			for _, w := range words {
				newByTrigger[strings.ToLower(w)] = spec.ID
			}
		}
		// The canonical ID is always itself a valid trigger, so a value
		// that's already been resolved once (e.g. NATS event.Command)
		// round-trips through Resolve without special-casing callers.
		newByTrigger[string(spec.ID)] = spec.ID
	}
	bySpec = newBySpec
	byTrigger = newByTrigger
}

// Resolve maps raw input — a trigger word in any registered language, or
// an already-canonical ID — to its canonical ID, using only the global
// catalog (embedded baseline plus any operator-configured override/NATS
// update, see reload.go/kv.go). ok is false when raw isn't a recognized
// command at all. Use ResolveForGroup instead when a per-group custom
// trigger word should also be considered.
func Resolve(raw string) (ID, bool) {
	id, ok := byTrigger[strings.ToLower(raw)]
	return id, ok
}

// Get returns a command's full spec.
func Get(id ID) (Spec, bool) {
	spec, ok := bySpec[id]
	return spec, ok
}
