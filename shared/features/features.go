// Package features is the fleet-wide feature kill-switch: which of the
// bot's capabilities exist at all, decided by the bot owner from
// /superpanel rather than by any group.
//
// Built 2026-08-18 at explicit user request: "تمام قابلیت ها باید داخل
// پنل ادمین اصلی خاموش روشن بشه و بتونیم اون رو کامل خاموش و روشن کنیم و
// همچنین وقتی خاموش هست کلا دیگه تو گروه ها نمیتونن استفاده کنن و داخل
// منو هم نیست". Both halves of that are load-bearing: a disabled feature
// must be unusable AND invisible, not merely a button that errors when
// pressed. The codebase already had one instance of exactly this shape
// (SETTINGS_UI_PILOT_ENABLED, "not rendered at all when off, not just
// non-functional if pressed") — this generalizes it from one env var to
// every capability, controlled at runtime.
//
// This is deliberately COARSE. A feature is a capability a person would
// name ("captcha", "lottery", "the Tabchi detector"), not an individual
// lock — per-lock control is what a group's own /panel is for. The two
// layers compose: a group can turn a lock off for itself, and the owner
// can remove the whole capability from every group at once.
package features

// ID is a feature's stable identifier. These strings are persisted, so
// renaming one silently re-enables it everywhere — treat them as a data
// contract, not a label.
type ID string

const (
	Tabchi         ID = "tabchi"
	Learning       ID = "learning"
	GlobalPatterns ID = "global_patterns"
	ReviewQueue    ID = "review_queue"
	Captcha        ID = "captcha"
	ForcedJoin     ID = "forced_join"
	ForcedAdd      ID = "forced_add"
	NSFW           ID = "nsfw"
	Points         ID = "points"
	Lottery        ID = "lottery"
	Federation     ID = "federation"
	Notes          ID = "notes"
	Filters        ID = "filters"
	ScheduledPosts ID = "scheduled_posts"
	NightMode      ID = "night_mode"
	Utility        ID = "utility"
	InviteLinks    ID = "invite_links"
	Exemptions     ID = "exemptions"
)

// Feature describes one capability and everything that belongs to it, so
// a single switch can withdraw all of it at once — the commands that
// invoke it, the /panel toggles that configure it, and the panel routes
// that display it.
type Feature struct {
	ID ID
	// LabelKey/DescKey are locale keys for the /superpanel row.
	LabelKey string
	// Commands are canonical command IDs (shared/commands) this feature
	// owns. A disabled feature's commands stop resolving entirely.
	Commands []string
	// Toggles are /panel toggle keys (lockToggles/advToggles) this
	// feature owns. A disabled feature's toggles vanish from the panel.
	Toggles []string
	// Routes are /panel callback routes this feature owns, so its whole
	// menu entry disappears rather than leading to an empty screen.
	Routes []string
}

// Catalog is every switchable feature. Anything NOT listed here has no
// switch and can never be turned off — that is the safe default for
// core moderation (ban/mute/warn/delete, /setup, /panel itself), which
// must not be removable at all.
var Catalog = []Feature{
	{ID: Tabchi, LabelKey: "cmd.feat_tabchi",
		Toggles: []string{"tabchi", "honeypot"}},
	{ID: Learning, LabelKey: "cmd.feat_learning",
		Routes: []string{"pnl:rec"}},
	{ID: GlobalPatterns, LabelKey: "cmd.feat_global_patterns",
		Toggles: []string{"share_patterns"}},
	{ID: ReviewQueue, LabelKey: "cmd.feat_review_queue",
		Routes: []string{"pnl:rq"}},
	{ID: Captcha, LabelKey: "cmd.feat_captcha",
		Commands: []string{"setcaptchatype", "setcaptchakicksecs", "setcaptchamaxattempts"},
		Toggles:  []string{"captcha", "skip_verified"}},
	{ID: ForcedJoin, LabelKey: "cmd.feat_forced_join",
		Commands: []string{"setforcedjoin"}},
	{ID: ForcedAdd, LabelKey: "cmd.feat_forced_add",
		Commands: []string{"setforcedaddcount"},
		Toggles:  []string{"forced_add"}},
	{ID: NSFW, LabelKey: "cmd.feat_nsfw",
		Toggles: []string{"nsfw"}},
	{ID: Points, LabelKey: "cmd.feat_points",
		Commands: []string{"points", "leaderboard", "checkin", "addpoints"}},
	{ID: Lottery, LabelKey: "cmd.feat_lottery",
		Commands: []string{"lottery", "joinlottery", "endlottery", "cancellottery"}},
	{ID: Federation, LabelKey: "cmd.feat_federation",
		Commands: []string{"newfed", "renamefed", "joinfed", "leavefed", "fedinfo",
			"fedadmins", "addfedadmin", "removefedadmin", "fban", "unfban", "fedbans"}},
	{ID: Notes, LabelKey: "cmd.feat_notes",
		Commands: []string{"save", "get", "notes", "clearnote"}},
	{ID: Filters, LabelKey: "cmd.feat_filters",
		Commands: []string{"filter", "stop", "filters", "clearfilters"}},
	{ID: ScheduledPosts, LabelKey: "cmd.feat_scheduled_posts",
		Commands: []string{"schedulepost", "listposts", "pausepost", "resumepost", "cancelpost"}},
	{ID: NightMode, LabelKey: "cmd.feat_night_mode",
		Commands: []string{"nightmode", "remautolock", "autolockstatus"}},
	{ID: Utility, LabelKey: "cmd.feat_utility",
		Commands: []string{"price", "weather", "rate", "gold"}},
	{ID: InviteLinks, LabelKey: "cmd.feat_invite_links",
		Commands: []string{"newlink", "invitelinks", "revokelink", "linkstats"}},
	{ID: Exemptions, LabelKey: "cmd.feat_exemptions",
		Commands: []string{"exempt", "unexempt"},
		Routes:   []string{"pnl:exempt"}},
}

// byCommand / byToggle / byRoute are reverse indexes built once at
// startup, so the per-message lookups below are a map hit rather than a
// scan of the whole catalog.
var (
	byCommand = map[string]ID{}
	byToggle  = map[string]ID{}
	byRoute   = map[string]ID{}
)

func init() {
	for _, f := range Catalog {
		for _, c := range f.Commands {
			byCommand[c] = f.ID
		}
		for _, t := range f.Toggles {
			byToggle[t] = f.ID
		}
		for _, r := range f.Routes {
			byRoute[r] = f.ID
		}
	}
}

// FeatureForCommand returns which feature owns a canonical command ID.
// ok is false for a command no feature claims — core moderation, which
// has no switch and is always available.
func FeatureForCommand(commandID string) (ID, bool) {
	id, ok := byCommand[commandID]
	return id, ok
}

// FeatureForToggle returns which feature owns a /panel toggle key.
func FeatureForToggle(toggleKey string) (ID, bool) {
	id, ok := byToggle[toggleKey]
	return id, ok
}

// FeatureForRoute returns which feature owns a /panel callback route.
func FeatureForRoute(route string) (ID, bool) {
	id, ok := byRoute[route]
	return id, ok
}

// Valid reports whether id names a real feature — used to reject a stale
// button or a hand-typed id rather than persisting a switch for
// something that does not exist.
func Valid(id ID) bool {
	for _, f := range Catalog {
		if f.ID == id {
			return true
		}
	}
	return false
}
