package cmdhandler

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/mrjvadi/antispamV2/shared/botregistry"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/mrjvadi/antispamV2/shared/enumwords"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/tracer"
)

// panelCallbackDedupTTL bounds how long a callback_query_id is remembered
// — Telegram never reuses one, so this only needs to outlive a redelivery
// window, not the panel message's lifetime.
const panelCallbackDedupTTL = 10 * time.Minute

// panelCallbackPrefix/panelCallbackPrefixPV must match dispatcher's own
// copies of these two literals exactly (services/dispatcher/dispatcher/
// dispatcher.go) — dispatcher recognizes which callback_query updates to
// forward as a PanelCallbackEvent by this same prefix, command-handler
// then tells the two panel surfaces (in-group vs private-chat, see
// panelpv.go) apart by it. Two independent services agreeing on a wire
// convention, not a shared Go constant, same as every other subject/route
// string this project already keeps in sync by hand across service
// boundaries.
const (
	panelCallbackPrefix   = "pnl:"
	panelCallbackPrefixPV = "pnv:"
)

// Callback data routes for /panel's menu. "pnl:tg:<key>" (a toggle press)
// is matched by prefix; every other route is a fixed string.
const (
	panelRouteHome = "pnl:home"
	// panelPagePrefix routes any page of any toggle section:
	// "pnl:pg:<section>:<page>". Replaces the fixed per-page constants
	// below, which capped locks at four pages and advanced at two — every
	// toggle past that was unreachable from the panel, silently, because
	// panelPageRoute fell back to page 0 rather than erroring.
	// The old constants are still routed so that a stale button in an
	// already-posted panel message keeps working — but note they now
	// over-promise: lockToggles/advToggles have shrunk since 2026-07-28's
	// locks split (30/8 entries, 2/1 pages), so a press on the stale
	// "page 3"/"page 4"/"adv page 2" button clamps to the real last page
	// via renderLocksPage/renderToggleSectionPage's own bounds check
	// rather than erroring — cosmetic only (the re-rendered "page X of Y"
	// label matches what's actually shown), and only reachable from a
	// panel message posted before that restructuring.
	// Sub-sections of the locks page. «قفل متن» and «سرویس تلگرام» are
	// categories, not switches: pressing them opens their own list rather
	// than toggling anything (2026-08-22 user request).
	panelRouteTextLocks    = "pnl:locks:text"
	panelRouteServiceLocks = "pnl:locks:svc"
	// مدیا/فوروارد (2026-08-29 user request) — same "category, not a
	// switch" shape as text/service above: مدیا groups every media-type
	// lock (photo/video/gif/...) that used to clutter the flat locks
	// list; فوروارد groups «فوروارد (همه)»/«از کانال»/«از کاربر» —
	// pressing «فوروارد» on the flat list itself used to just toggle
	// BlockForwarded directly, which is why the user asked for it to
	// become a real sub-page ("منو فروارد وقتی روش میزنیم ی صفحه جدید
	// باید باز بشه").
	panelRouteMediaLocks   = "pnl:locks:media"
	panelRouteForwardLocks = "pnl:locks:fwd"
	panelPagePrefix        = "pnl:pg:"
	panelRouteLocks        = "pnl:locks"
	panelRouteLocksPage2   = "pnl:locks:2"
	panelRouteLocksPage3   = "pnl:locks:3"
	panelRouteLocksPage4   = "pnl:locks:4"
	panelRouteAdv          = "pnl:adv"
	panelRouteAdvPage2     = "pnl:adv:2"
	panelRouteLists        = "pnl:lists"
	// panelRouteAI is /panel's «هوش مصنوعی» top-level entry (2026-08-29
	// redesign) — see paneladvanced.go/paneai.go for what it actually
	// surfaces.
	panelRouteAI              = "pnl:ai"
	panelRouteHelp            = "pnl:help"
	panelRouteHelpLocks       = "pnl:help:locks"
	panelRouteHelpLocksPage2  = "pnl:help:locks:2"
	panelRouteHelpLocksPage3  = "pnl:help:locks:3"
	panelRouteHelpLocksPage4  = "pnl:help:locks:4"
	panelRouteHelpAdvanced    = "pnl:help:adv"
	panelRouteHelpMod         = "pnl:help:mod"
	panelRouteHelpNotes       = "pnl:help:notes"
	panelRouteHelpExempt      = "pnl:help:exempt"
	panelRouteHelpJoinGate    = "pnl:help:joingate"
	panelRouteHelpSetup       = "pnl:help:setup"
	panelRouteHelpFun         = "pnl:help:fun"
	panelRouteReviewQueue     = "pnl:rq"
	panelRouteRecommendations = "pnl:rec"
	panelRouteLifetime        = "pnl:lt"
	panelRouteClose           = "pnl:close"
	panelTogglePrefix         = "pnl:tg:"
	panelHelpLockPrefix       = "pnl:help:lk:"
	panelHelpTopicPrefix      = "pnl:help:tp:"
	panelReviewApprovePrefix  = "pnl:rq:appr:"
	panelReviewDismissPrefix  = "pnl:rq:dism:"
	panelRecApplyPrefix       = "pnl:rec:apply:"
	// panelLearnApplyPrefix/panelLearnDismissPrefix + a numeric
	// learning_recommendations id act on one learning-worker finding
	// (prog.md §32.6's required Approve / Reject options).
	panelLearnApplyPrefix   = "pnl:learn:apply:"
	panelLearnDismissPrefix = "pnl:learn:dismiss:"
	panelLifetimeSetPrefix  = "pnl:lt:set:"
	// panelRouteStrict is سخت‌گیرانه (Strict Mode) — see panellockmode.go's
	// own doc comment on renderStrictModeSection for what this replaces:
	// every mode-capable lock (قفل‌ها/فوروارد/مدیا/قفل متن — see
	// strictModeLocks) in one combined, paginated list, instead of a
	// lock's action row auto-expanding under its own toggle button
	// (2026-09-03 user request — DigiAnti puts every action-bearing lock
	// under one "سخت‌گیرانه" submenu instead).
	panelRouteStrict = "pnl:strict"
	// panelStrictPagePrefix + a page number pages the combined list —
	// "pnl:strict:pg:<page>", the same shape as panelPagePrefix.
	panelStrictPagePrefix = "pnl:strict:pg:"
	// panelStrictOpenPrefix + a lock key expands that lock's action row
	// in place within the Strict Mode screen — "pnl:strict:open:<key>".
	// There was no equivalent "tap to open" route before this screen: the
	// old mechanism only ever auto-expanded a row at the moment a lock was
	// toggled ON (panel.go's toggle-press handling), never from a
	// subsequent tap — see this file's own doc comment.
	panelStrictOpenPrefix = "pnl:strict:open:"
	// panelStrictModePrefix + "<key>:<mode>" applies a choice made from
	// WITHIN the Strict Mode screen — "pnl:strict:md:<key>:<mode>".
	// Deliberately its own prefix rather than reusing panelLockModePrefix
	// verbatim: handleLockModeRoute re-renders whichever section the
	// lock's own table belongs to (sectionRouting/headerKey), which would
	// silently bounce an admin choosing a mode from Strict Mode back to
	// that lock's Locks/Forward/Media/Text sub-page instead of keeping
	// them on this combined screen.
	panelStrictModePrefix = "pnl:strict:md:"
	// panelStrictDurationPrefix + "<key>:<dir>" (dir is "inc" or "dec")
	// steps a mute lock's PolicySpec.Duration up/down one entry in
	// lockModeDurationSteps (panellockmode.go) — the "adjust with < >"
	// stepper 2026-09-03's user request added under a lock's own action
	// row, once that lock's chosen mode is سکوت (mute). Only mute carries
	// a meaningful duration among the four modes, so this row only ever
	// renders — and this route only ever does anything — while the lock's
	// current mode is mute; see handleStrictDurationRoute.
	panelStrictDurationPrefix = "pnl:strict:dur:"
)

// reviewQueueListLimit bounds how many pending entries صف بازبینی shows at
// once — same "keep one panel page readable" reasoning as
// listedUsersLimit for لیست‌ها's exempted sub-list.
const reviewQueueListLimit = 5

// Recommendation thresholds (phase 4): a rule only gets recommended off
// once it has at least recommendationMinSamples resolved صف بازبینی
// entries in a group, and at least recommendationMinDismissalRate of them
// were dismissed — floors that keep a couple of unlucky data points from
// triggering a suggestion.
const (
	recommendationMinSamples       = 5
	recommendationMinDismissalRate = 0.7
	// learningRecommendationLimit caps how many learning-worker findings
	// (prog.md §32) share the پیشنهادها page with the rule-dismissal
	// recommendations above — the miners already apply their own
	// significance floors, so this is purely about keeping one inline
	// message readable.
	learningRecommendationLimit = 5
)

// panelToggle is one row on a /panel toggle submenu: a short callback_data
// key, the locale key for its label, and how to read/write it on
// groupsettings.Settings.
type panelToggle struct {
	Key      string
	LabelKey string
	Get      func(groupsettings.Settings) bool
	Set      func(*groupsettings.Settings, bool)
}

// Label resolves this toggle's display word. Found 2026-08-18 on review:
// roughly 30 of these toggles (photo, link, fwd, cyrillic, ...) had their
// own LabelKey entry in fa.yaml/en.yaml duplicating a word already
// registered under the exact same name in enums.yaml's lock_name
// catalog (used for plain-text "قفل <name>" parsing) — the same word
// hand-maintained in two places that could silently drift apart. A toggle
// whose Key matches a lock_name entry now gets its label from there
// instead; a toggle with no lock_name equivalent (dry_run, welcome, pin,
// ...) still falls back to its own dedicated LabelKey exactly as before —
// nothing about those changes.
func (t panelToggle) Label(lang locale.Lang) string {
	// The catalog wins; the lock_name enum is the fallback.
	//
	// Reversed 2026-08-23. The enum's words exist to be TYPED — they are
	// what «قفل عکس» matches — and preferring them for display forced one
	// string to do two jobs it cannot do at once. A good button label
	// ("سایر پیام‌های سرویس") is a terrible thing to type, and a good
	// trigger ("سرویس") is too vague to label a button sitting next to five
	// of its own siblings. Toggles with no label key still fall through to
	// the enum, so nothing has to be written twice just to exist.
	if label := locale.TPlain(lang, t.LabelKey); label != "" && label != t.LabelKey {
		return label
	}
	if word, ok := enumwords.DisplayWord("lock_name", string(lang), t.Key); ok {
		return word
	}
	return t.LabelKey
}

type panelHelpTopic struct {
	Key      string
	LabelKey string
	BodyKey  string
}

var panelHelpTopics = map[string][]panelHelpTopic{
	"adv": {
		{"anti_spam", "cmd.help_topic_label_anti_spam", "cmd.help_topic_anti_spam"},
		{"nsfw", "cmd.help_topic_label_nsfw", "cmd.help_topic_nsfw"},
		{"duplicate", "cmd.help_topic_label_duplicate", "cmd.help_topic_duplicate"},
		{"auto_lock", "cmd.help_topic_label_auto_lock", "cmd.help_topic_auto_lock"},
		{"character", "cmd.help_topic_label_character", "cmd.help_topic_character"},
		{"flood", "cmd.help_topic_label_flood", "cmd.help_topic_flood"},
		{"welcome", "cmd.help_topic_label_welcome", "cmd.help_topic_welcome"},
		{"captcha", "cmd.help_topic_label_captcha", "cmd.help_topic_captcha"},
		{"forced_join", "cmd.help_topic_label_forced_join", "cmd.help_topic_forced_join"},
		{"forced_add", "cmd.help_topic_label_forced_add", "cmd.help_topic_forced_add"},
		{"goodbye", "cmd.help_topic_label_goodbye", "cmd.help_topic_goodbye"},
	},
	"mod": {
		{"ban", "cmd.help_topic_label_ban", "cmd.help_topic_ban"},
		{"mute", "cmd.help_topic_label_mute", "cmd.help_topic_mute"},
		{"warn", "cmd.help_topic_label_warn", "cmd.help_topic_warn"},
		{"delete", "cmd.help_topic_label_delete", "cmd.help_topic_delete"},
		{"purge", "cmd.help_topic_label_purge", "cmd.help_topic_purge"},
		{"pin", "cmd.help_topic_label_pin", "cmd.help_topic_pin"},
		{"title", "cmd.help_topic_label_title", "cmd.help_topic_title"},
		{"promote", "cmd.help_topic_label_promote", "cmd.help_topic_promote"},
	},
	"notes": {
		{"note_save", "cmd.help_topic_label_note_save", "cmd.help_topic_note_save"},
		{"note_manage", "cmd.help_topic_label_note_manage", "cmd.help_topic_note_manage"},
		{"filter_text", "cmd.help_topic_label_filter_text", "cmd.help_topic_filter_text"},
		{"filter_media", "cmd.help_topic_label_filter_media", "cmd.help_topic_filter_media"},
	},
	"exempt": {
		{"exempt_add", "cmd.help_topic_label_exempt_add", "cmd.help_topic_exempt_add"},
		{"exempt_remove", "cmd.help_topic_label_exempt_remove", "cmd.help_topic_exempt_remove"},
		{"exempt_list", "cmd.help_topic_label_exempt_list", "cmd.help_topic_exempt_list"},
	},
	"joingate": {
		{"captcha", "cmd.help_topic_label_captcha", "cmd.help_topic_captcha"},
		{"forced_join", "cmd.help_topic_label_forced_join", "cmd.help_topic_forced_join"},
		{"forced_add", "cmd.help_topic_label_forced_add", "cmd.help_topic_forced_add"},
	},
	"setup": {
		{"setup", "cmd.help_topic_label_setup", "cmd.help_topic_setup"},
		{"panel", "cmd.help_topic_label_panel", "cmd.help_topic_panel"},
		{"language", "cmd.help_topic_label_language", "cmd.help_topic_language"},
		{"permissions", "cmd.help_topic_label_permissions", "cmd.help_topic_permissions"},
		{"backup", "cmd.help_topic_label_backup", "cmd.help_topic_backup"},
	},
	"fun": {
		{"price", "cmd.help_topic_label_price", "cmd.help_topic_price"},
		{"weather", "cmd.help_topic_label_weather", "cmd.help_topic_weather"},
		{"rate", "cmd.help_topic_label_rate", "cmd.help_topic_rate"},
		{"gold", "cmd.help_topic_label_gold", "cmd.help_topic_gold"},
		{"points", "cmd.help_topic_label_points", "cmd.help_topic_points"},
		{"lottery", "cmd.help_topic_label_lottery", "cmd.help_topic_lottery"},
	},
}

// lockToggles backs /panel's "قفل‌ها" (Locks) submenu — every boolean lock
// /setup also initializes. فوروارد and every media-type lock moved out to
// their own sub-pages (forwardLockToggles/mediaLockToggles below,
// 2026-08-29 user request); profanity moved IN from textLockToggles the
// same day ("قفل کلمات رکیک هم بیا تو صفحه اصلی").
var lockToggles = []panelToggle{
	{"inline", "cmd.panel_toggle_inline",
		func(s groupsettings.Settings) bool { return s.BlockInlineBots },
		func(s *groupsettings.Settings, v bool) { s.BlockInlineBots = v }},
	{"botjoin", "cmd.panel_toggle_botjoin",
		func(s groupsettings.Settings) bool { return s.BlockUnknownBots },
		func(s *groupsettings.Settings, v bool) { s.BlockUnknownBots = v }},
	{"botadder", "cmd.panel_toggle_botadder",
		func(s groupsettings.Settings) bool { return s.BlockBotAdder },
		func(s *groupsettings.Settings, v bool) { s.BlockBotAdder = v }},
	{"pubcmd", "cmd.panel_toggle_pubcmd",
		func(s groupsettings.Settings) bool { return s.BlockPublicCommands },
		func(s *groupsettings.Settings, v bool) { s.BlockPublicCommands = v }},
	// profanity (plan 089 Phase 0, moved here from textLockToggles
	// 2026-08-29): BlockProfanity is *bool (nil = enabled, see that
	// field's own doc comment), so Get resolves through
	// ProfanityEnabled() rather than reading the pointer directly, and
	// Set always writes an explicit pointer so a deliberate admin toggle
	// is never confused with "unset."
	{"profanity", "cmd.panel_toggle_profanity",
		func(s groupsettings.Settings) bool { return s.ProfanityEnabled() },
		func(s *groupsettings.Settings, v bool) { s.BlockProfanity = &v }},

	// Plan 017 Phase E / plan 031's newest structural locks — fully
	// enforced by dispatcher (services/dispatcher/dispatcher/dispatcher.go)
	// and round-tripped through storage since they were built, but never
	// wired into any panel at all — the exact same class of bug as the
	// link lock (plan 068): a working, enforced feature with no way for
	// an admin to ever see or toggle it, permanently off. Found while
	// closing out the rest of Plan 020 Phase B's domain list (plan 072).
	{"story", "cmd.panel_toggle_story",
		func(s groupsettings.Settings) bool { return s.BlockStory },
		func(s *groupsettings.Settings, v bool) { s.BlockStory = v }},
	{"giveaway", "cmd.panel_toggle_giveaway",
		func(s groupsettings.Settings) bool { return s.BlockGiveaway },
		func(s *groupsettings.Settings, v bool) { s.BlockGiveaway = v }},
	{"checklist", "cmd.panel_toggle_checklist",
		func(s groupsettings.Settings) bool { return s.BlockChecklist },
		func(s *groupsettings.Settings, v bool) { s.BlockChecklist = v }},

	// Content (Rule Engine-enforced) locks.
	{"spoiler", "cmd.panel_toggle_spoiler",
		func(s groupsettings.Settings) bool { return s.BlockSpoiler },
		func(s *groupsettings.Settings, v bool) { s.BlockSpoiler = v }},
	{"edited_message", "cmd.panel_toggle_edited_message",
		func(s groupsettings.Settings) bool { return s.BlockEditedMessage },
		func(s *groupsettings.Settings, v bool) { s.BlockEditedMessage = v }},
	{"edited_media", "cmd.panel_toggle_edited_media",
		func(s groupsettings.Settings) bool { return s.BlockEditedMedia },
		func(s *groupsettings.Settings, v bool) { s.BlockEditedMedia = v }},
	{"reply", "cmd.panel_toggle_reply",
		func(s groupsettings.Settings) bool { return s.BlockReply },
		func(s *groupsettings.Settings, v bool) { s.BlockReply = v }},
	{"external_reply", "cmd.panel_toggle_external_reply",
		func(s groupsettings.Settings) bool { return s.BlockExternalReply },
		func(s *groupsettings.Settings, v bool) { s.BlockExternalReply = v }},

	// Plan 089 Phase 2 (2026-08-16) — same shape as Phase 1 above.
	{"guest_bot", "cmd.panel_toggle_guest_bot",
		func(s groupsettings.Settings) bool { return s.BlockGuestBot },
		func(s *groupsettings.Settings, v bool) { s.BlockGuestBot = v }},
	{"anonymous_admin", "cmd.panel_toggle_anonymous_admin",
		func(s groupsettings.Settings) bool { return s.BlockAnonymousAdmin },
		func(s *groupsettings.Settings, v bool) { s.BlockAnonymousAdmin = v }},
}

// forwardLockToggles backs /panel's «فوروارد» sub-page (2026-08-29 user
// request — pressing «فوروارد» on the flat locks list used to just
// toggle BlockForwarded straight on; now it opens this dedicated page
// with all three independent forward locks together). «همه» winning
// over «کانال»/«کاربر» is enforced in rules.ForwardedRule.Evaluate — see
// renderForwardLocksPage for the page-level hint shown when «همه» is on.
var forwardLockToggles = []panelToggle{
	{"fwd", "cmd.panel_toggle_fwd",
		func(s groupsettings.Settings) bool { return s.BlockForwarded },
		func(s *groupsettings.Settings, v bool) { s.BlockForwarded = v }},
	{"fwd_channel", "cmd.panel_toggle_fwd_channel",
		func(s groupsettings.Settings) bool { return s.BlockForwardedChannel },
		func(s *groupsettings.Settings, v bool) { s.BlockForwardedChannel = v }},
	{"fwd_user", "cmd.panel_toggle_fwd_user",
		func(s groupsettings.Settings) bool { return s.BlockForwardedUser },
		func(s *groupsettings.Settings, v bool) { s.BlockForwardedUser = v }},
}

// mediaLockToggles backs /panel's «مدیا» sub-page (2026-08-29 user
// request — "دکمه های که مربوط به مدیا هستن رو داخل ی صفحه ای دیگه بزار
// و همشون اونجا باشن"): every lock whose PolicyKey is "media.*"
// (lockmode.go's toggleKeyToPolicyKey), moved out of the flat locks list
// for the same "too many buttons to scan for one thing" reason
// textLockToggles was split out on 2026-08-22.
var mediaLockToggles = []panelToggle{
	{"photo", "cmd.panel_toggle_photo",
		func(s groupsettings.Settings) bool { return s.BlockPhoto },
		func(s *groupsettings.Settings, v bool) { s.BlockPhoto = v }},
	{"video", "cmd.panel_toggle_video",
		func(s groupsettings.Settings) bool { return s.BlockVideo },
		func(s *groupsettings.Settings, v bool) { s.BlockVideo = v }},
	{"gif", "cmd.panel_toggle_gif",
		func(s groupsettings.Settings) bool { return s.BlockGif },
		func(s *groupsettings.Settings, v bool) { s.BlockGif = v }},
	{"sticker", "cmd.panel_toggle_sticker",
		func(s groupsettings.Settings) bool { return s.BlockSticker },
		func(s *groupsettings.Settings, v bool) { s.BlockSticker = v }},
	{"voice", "cmd.panel_toggle_voice",
		func(s groupsettings.Settings) bool { return s.BlockVoice },
		func(s *groupsettings.Settings, v bool) { s.BlockVoice = v }},
	{"audio", "cmd.panel_toggle_audio",
		func(s groupsettings.Settings) bool { return s.BlockAudio },
		func(s *groupsettings.Settings, v bool) { s.BlockAudio = v }},
	{"video_note", "cmd.panel_toggle_video_note",
		func(s groupsettings.Settings) bool { return s.BlockVideoNote },
		func(s *groupsettings.Settings, v bool) { s.BlockVideoNote = v }},
	{"poll", "cmd.panel_toggle_poll",
		func(s groupsettings.Settings) bool { return s.BlockPoll },
		func(s *groupsettings.Settings, v bool) { s.BlockPoll = v }},
	{"contact", "cmd.panel_toggle_contact",
		func(s groupsettings.Settings) bool { return s.BlockContact },
		func(s *groupsettings.Settings, v bool) { s.BlockContact = v }},
	{"location", "cmd.panel_toggle_location",
		func(s groupsettings.Settings) bool { return s.BlockLocation },
		func(s *groupsettings.Settings, v bool) { s.BlockLocation = v }},
	{"files", "cmd.panel_toggle_files",
		func(s groupsettings.Settings) bool { return s.BlockFiles },
		func(s *groupsettings.Settings, v bool) { s.BlockFiles = v }},
	{"dice", "cmd.panel_toggle_dice",
		func(s groupsettings.Settings) bool { return s.BlockDice },
		func(s *groupsettings.Settings, v bool) { s.BlockDice = v }},
	{"venue", "cmd.panel_toggle_venue",
		func(s groupsettings.Settings) bool { return s.BlockVenue },
		func(s *groupsettings.Settings, v bool) { s.BlockVenue = v }},
	{"game", "cmd.panel_toggle_game",
		func(s groupsettings.Settings) bool { return s.BlockGame },
		func(s *groupsettings.Settings, v bool) { s.BlockGame = v }},
	{"animated_sticker", "cmd.panel_toggle_animated_sticker",
		func(s groupsettings.Settings) bool { return s.BlockAnimatedSticker },
		func(s *groupsettings.Settings, v bool) { s.BlockAnimatedSticker = v }},
}

// textLockToggles are the locks that inspect a message's TEXT — its script,
// its entities, the words in it. They live behind the «قفل متن» entry on
// the locks page rather than in the flat list (2026-08-22 user request:
// "قفل های که برای متن هست همش باید بره داخل زیر مجموعه قفل متن").
//
// Grouping them is not only tidiness: an admin looking for "stop Cyrillic
// spam" scans 53 buttons today, most of which are media types they will
// never touch.
var textLockToggles = []panelToggle{{"hashtag", "cmd.panel_toggle_hashtag",
	func(s groupsettings.Settings) bool { return s.MaxHashtagsAllowed != nil && *s.MaxHashtagsAllowed == 0 },
	func(s *groupsettings.Settings, v bool) {
		if v {
			zero := 0
			s.MaxHashtagsAllowed = &zero
		} else {
			s.MaxHashtagsAllowed = nil
		}
	}},
	{"link", "cmd.panel_toggle_link",
		func(s groupsettings.Settings) bool { return s.MaxLinksAllowed != nil && *s.MaxLinksAllowed == 0 },
		func(s *groupsettings.Settings, v bool) {
			if v {
				zero := 0
				s.MaxLinksAllowed = &zero
			} else {
				s.MaxLinksAllowed = nil
			}
		}},

	// 2026-07-28 lock expansion (Rose §4.2 / DigiAnti's 34-item lock list) —
	// structural (dispatcher-enforced) locks.
	{"cyrillic", "cmd.panel_toggle_cyrillic",
		func(s groupsettings.Settings) bool { return s.BlockCyrillic },
		func(s *groupsettings.Settings, v bool) { s.BlockCyrillic = v }},
	{"english", "cmd.panel_toggle_english",
		func(s groupsettings.Settings) bool { return s.BlockEnglishText },
		func(s *groupsettings.Settings, v bool) { s.BlockEnglishText = v }},
	{"persian", "cmd.panel_toggle_persian",
		func(s groupsettings.Settings) bool { return s.BlockPersianText },
		func(s *groupsettings.Settings, v bool) { s.BlockPersianText = v }},
	{"zalgo", "cmd.panel_toggle_zalgo",
		func(s groupsettings.Settings) bool { return s.BlockZalgo },
		func(s *groupsettings.Settings, v bool) { s.BlockZalgo = v }},
	{"emoji", "cmd.panel_toggle_emoji",
		func(s groupsettings.Settings) bool { return s.BlockEmoji },
		func(s *groupsettings.Settings, v bool) { s.BlockEmoji = v }},
	{"mention", "cmd.panel_toggle_mention",
		func(s groupsettings.Settings) bool { return s.BlockMention },
		func(s *groupsettings.Settings, v bool) { s.BlockMention = v }},
	// Plan 089 Phase 1 (DigiAnti lock-parity batch) — structural locks,
	// same shape as the dice/venue/game block above.
	{"plain_text", "cmd.panel_toggle_plain_text",
		func(s groupsettings.Settings) bool { return s.BlockPlainText },
		func(s *groupsettings.Settings, v bool) { s.BlockPlainText = v }},
	{"numbers", "cmd.panel_toggle_numbers",
		func(s groupsettings.Settings) bool { return s.BlockNumbers },
		func(s *groupsettings.Settings, v bool) { s.BlockNumbers = v }},
	{"code", "cmd.panel_toggle_code",
		func(s groupsettings.Settings) bool { return s.BlockCode },
		func(s *groupsettings.Settings, v bool) { s.BlockCode = v }},
	{"bold", "cmd.panel_toggle_bold",
		func(s groupsettings.Settings) bool { return s.BlockBold },
		func(s *groupsettings.Settings, v bool) { s.BlockBold = v }},
	{"italic", "cmd.panel_toggle_italic",
		func(s groupsettings.Settings) bool { return s.BlockItalic },
		func(s *groupsettings.Settings, v bool) { s.BlockItalic = v }},
	// هایپرلینک (2026-08-29 explicit user request) — masked/markdown-style
	// link (text_link entity), deliberately separate from "link" above.
	{"hyperlink", "cmd.panel_toggle_hyperlink",
		func(s groupsettings.Settings) bool { return s.BlockHyperlink },
		func(s *groupsettings.Settings, v bool) { s.BlockHyperlink = v }},

	// spec/44-CURRENT-STATE-MAPPING.md item #2 (2026-08-25).
	{"phone", "cmd.panel_toggle_phone",
		func(s groupsettings.Settings) bool { return s.BlockPhone },
		func(s *groupsettings.Settings, v bool) { s.BlockPhone = v }},
	{"email", "cmd.panel_toggle_email",
		func(s groupsettings.Settings) bool { return s.BlockEmail },
		func(s *groupsettings.Settings, v bool) { s.BlockEmail = v }}}

// serviceLockToggles are Telegram's own service notifications — "X joined",
// "Y pinned a message", video-chat and community events. They live behind
// the «سرویس تلگرام» entry, which opens this list instead of toggling
// anything itself (2026-08-22 user request): "سرویس تلگرام" is a category,
// and pressing a category should ask which of its members you mean.
//
// None of these carries an action mode — see lockmode.go: a notification
// Telegram generated has no sender to warn, mute or ban.
var serviceLockToggles = []panelToggle{{"tgservice", "cmd.panel_toggle_tgservice",
	func(s groupsettings.Settings) bool { return s.BlockTelegramService },
	func(s *groupsettings.Settings, v bool) { s.BlockTelegramService = v }},
	{"join_via_link", "cmd.panel_toggle_join_via_link",
		func(s groupsettings.Settings) bool { return s.BlockJoinViaLink },
		func(s *groupsettings.Settings, v bool) { s.BlockJoinViaLink = v }},
	{"member_added", "cmd.panel_toggle_member_added",
		func(s groupsettings.Settings) bool { return s.BlockMemberAdded },
		func(s *groupsettings.Settings, v bool) { s.BlockMemberAdded = v }},
	{"video_chat", "cmd.panel_toggle_video_chat",
		func(s groupsettings.Settings) bool { return s.BlockVideoChat },
		func(s *groupsettings.Settings, v bool) { s.BlockVideoChat = v }},
	{"community", "cmd.panel_toggle_community",
		func(s groupsettings.Settings) bool { return s.BlockCommunity },
		func(s *groupsettings.Settings, v bool) { s.BlockCommunity = v }},
	{"pin", "cmd.panel_toggle_pin",
		func(s groupsettings.Settings) bool { return s.BlockPin },
		func(s *groupsettings.Settings, v bool) { s.BlockPin = v }},
	// tabchi (قفل تبچی, 2026-08-18): unlike every other entry here this
	// one gates an action against a PERSON rather than a message type —
	// see groupsettings.Settings.BlockTabchi and
	// db/migrations/024_tabchi.sql.
}

// ownerToggles are fleet-level capabilities that belong to the bot's owner,
// not to a group's admins (2026-08-22 user request: "گروه تله تبچی برای
// پنل ادمین اصلی هست", "اشتراک گذاری امن ... برای پنل اصلی هست").
//
// A honeypot group and cross-group pattern sharing both act across every
// group the bot serves, so letting one group's admin flip them would let
// them change how the bot behaves in groups they have nothing to do with.
// They render in /superpanel; see superToggles.
var ownerToggles = []panelToggle{{"tabchi", "cmd.panel_toggle_tabchi",
	func(s groupsettings.Settings) bool { return s.BlockTabchi },
	func(s *groupsettings.Settings, v bool) { s.BlockTabchi = v }},
	// share_patterns is prog.md §32.8's mandatory opt-in for the Global
	// Pattern Library. Not a lock at all — it grants nothing over this
	// group's members, it only lets anonymized ad-domain patterns this
	// group already acted on contribute to the shared library. Listed
	// here because /panel's lock section is where every per-group boolean
	// already lives.
	{"share_patterns", "cmd.panel_toggle_share_patterns",
		func(s groupsettings.Settings) bool { return s.ShareGlobalPatterns },
		func(s *groupsettings.Settings, v bool) { s.ShareGlobalPatterns = v }},
	// honeypot marks the whole group as bait — see Settings.TabchiHoneypot.
	// Never enable on a real group: every member who joins it gets Tabchi
	// evidence recorded against them.
	{"honeypot", "cmd.panel_toggle_honeypot",
		func(s groupsettings.Settings) bool { return s.TabchiHoneypot },
		func(s *groupsettings.Settings, v bool) { s.TabchiHoneypot = v }},
	// 2026-08-18 — DigiAnti's split of "قفل سرویس" (see BlockJoinViaLink/
	// BlockMemberAdded/BlockVideoChat's own doc comments in groupsettings).
}

// advToggles backs /panel's "تنظیمات پیشرفته" (Advanced settings) submenu —
// engine-level and non-lock behavioral toggles.
var advToggles = []panelToggle{
	{"anti_spam", "cmd.panel_toggle_anti_spam",
		func(s groupsettings.Settings) bool { return s.AntiSpamEnabled },
		func(s *groupsettings.Settings, v bool) { s.AntiSpamEnabled = v }},
	{"nsfw", "cmd.panel_toggle_nsfw",
		func(s groupsettings.Settings) bool { return s.NSFWEnabled },
		func(s *groupsettings.Settings, v bool) { s.NSFWEnabled = v }},
	// CrossGroupEnabled and DryRunEnabled deliberately have no toggle here
	// — at the user's request, these two are bot-owner/developer knobs,
	// not a group admin's decision, so /panel must never expose them to a
	// group. CrossGroupEnabled keeps its existing default-true behavior
	// (groupsettings.DefaultSettings, handler.go's /setup) for every
	// group; DryRunEnabled keeps its default-false. Neither field was
	// removed from groupsettings.Settings — only pulled out of this UI.
	{"welcome", "cmd.panel_toggle_welcome",
		func(s groupsettings.Settings) bool { return s.WelcomeEnabled },
		func(s *groupsettings.Settings, v bool) { s.WelcomeEnabled = v }},
	{"dup_msg", "cmd.panel_toggle_dup_msg",
		func(s groupsettings.Settings) bool { return s.BlockDuplicateMsg },
		func(s *groupsettings.Settings, v bool) { s.BlockDuplicateMsg = v }},

	// 2026-07-28 join-gate subsystem (phase 3H) — ForcedJoinChannel is a
	// string value (target channel), not panel-exposed yet, same precedent
	// as MaxLinksAllowed/MaxTextLength.
	{"captcha", "cmd.panel_toggle_captcha",
		func(s groupsettings.Settings) bool { return s.CaptchaEnabled },
		func(s *groupsettings.Settings, v bool) { s.CaptchaEnabled = v }},
	// CaptchaType/CaptchaMaxAttempts/EmergencyJoinPolicy are value settings
	// (not booleans), not panel-exposed yet — same precedent as
	// ForcedJoinChannel/MaxLinksAllowed/MaxTextLength above.
	{"skip_verified", "cmd.panel_toggle_skip_verified",
		func(s groupsettings.Settings) bool { return s.SkipVerifiedUsers },
		func(s *groupsettings.Settings, v bool) { s.SkipVerifiedUsers = v }},
	{"forced_add", "cmd.panel_toggle_forced_add",
		func(s groupsettings.Settings) bool { return s.ForcedAddEnabled },
		func(s *groupsettings.Settings, v bool) { s.ForcedAddEnabled = v }},
	// Goodbye (plan 008 §8.5) — content set via /setgoodbye, this is only
	// the on/off switch, same split as welcome above.
	{"goodbye", "cmd.panel_toggle_goodbye",
		func(s groupsettings.Settings) bool { return s.GoodbyeEnabled },
		func(s *groupsettings.Settings, v bool) { s.GoodbyeEnabled = v }},
}

// findToggle locates a toggle by its callback_data key across every
// submenu, returning the submenu it belongs to (so the caller can re-render
// that same submenu after toggling) and that submenu's header locale key.
func findToggle(key string) (toggle *panelToggle, section []panelToggle, headerKey string) {
	for i := range lockToggles {
		if lockToggles[i].Key == key {
			return &lockToggles[i], lockToggles, "cmd.panel_title_locks"
		}
	}
	for i := range forwardLockToggles {
		if forwardLockToggles[i].Key == key {
			return &forwardLockToggles[i], forwardLockToggles, "cmd.panel_title_forward_locks"
		}
	}
	for i := range mediaLockToggles {
		if mediaLockToggles[i].Key == key {
			return &mediaLockToggles[i], mediaLockToggles, "cmd.panel_title_media_locks"
		}
	}
	for i := range textLockToggles {
		if textLockToggles[i].Key == key {
			return &textLockToggles[i], textLockToggles, "cmd.panel_title_text_locks"
		}
	}
	for i := range serviceLockToggles {
		if serviceLockToggles[i].Key == key {
			return &serviceLockToggles[i], serviceLockToggles, "cmd.panel_title_service_locks"
		}
	}
	for i := range ownerToggles {
		if ownerToggles[i].Key == key {
			return &ownerToggles[i], ownerToggles, "cmd.superpanel_group_title"
		}
	}
	for i := range advToggles {
		if advToggles[i].Key == key {
			return &advToggles[i], advToggles, "cmd.panel_title_advanced"
		}
	}
	return nil, nil, ""
}

// isOwnerOnlyToggle reports whether key belongs to ownerToggles — the
// fleet-level switches /panel never renders and must never apply, even
// though findToggle can resolve them (it is also the lookup /superpanel's
// own render path and the feature catalog's ToggleExists check share).
func isOwnerOnlyToggle(key string) bool {
	for i := range ownerToggles {
		if ownerToggles[i].Key == key {
			return true
		}
	}
	return false
}

type inlineButton struct {
	Text         string `json:"text"`
	CallbackData string `json:"callback_data,omitempty"`
	// URL, when set, makes this a link button instead of a callback button
	// — mutually exclusive with CallbackData (Telegram requires exactly
	// one). Used by MessageTemplate buttons (welcome/rules/goodbye); every
	// panel button still sets CallbackData and leaves this empty.
	URL string `json:"url,omitempty"`
	// Style is Bot API 9.4's real button-color field (Feb 2026): one of
	// "primary"/"success"/"danger", or omitted for the client's own
	// default look. Clients older than that release just ignore it and
	// render the button unstyled — safe to always set, never a breaking
	// field. Sourced from the emoji registry (locale.ButtonStyle) via
	// toggleButtonStyle, not hardcoded — see settings/emoji.json.
	Style string `json:"style,omitempty"`
	// IconCustomEmojiID is Bot API 9.4's icon_custom_emoji_id: a premium
	// custom emoji shown before the button text, via its own dedicated
	// field rather than text markup (unlike Emoji()/{emoji:name}, which
	// only work in message bodies — buttons have no entity support at
	// all). Same entitlement gate as every other premium emoji in this
	// project (Fragment username or the bot owner's Premium) — an
	// unregistered/empty value here must mean "omit the field", never an
	// empty string, since Telegram is stricter about this than a missing
	// key: a non-entitled bot's whole send is rejected, not downgraded.
	// See toggleIconCustomEmojiID.
	IconCustomEmojiID string `json:"icon_custom_emoji_id,omitempty"`
}

// toggleButtonStyle is Bot API 9.4's button color for a toggle, read from
// the emoji registry's "toggle_on"/"toggle_off" entries (settings/
// emoji.json's "style" field — same place their icon/fallback live)
// rather than hardcoded: green by default when the lock/setting is
// enabled, the client's own default look (no style at all) when it's
// off, but an operator can repoint either via config with no code change.
func toggleButtonStyle(on bool) string {
	if on {
		return locale.ButtonStyle("toggle_on")
	}
	return locale.ButtonStyle("toggle_off")
}

// navButtonStyle looks up a pure navigation control's (Back / Previous
// page / Next page / Close) button color from its own emoji registry
// entry — name must be one of "back"/"close"/"next_page"/"prev_page",
// registered with a default "danger" style in the embedded baseline,
// overridable via settings/emoji.json like everything else there. Distinct
// by default from both toggle colors and the unstyled look of every other
// panel button (section menu entries, صف بازبینی/پیشنهادها approve/apply
// buttons, ...).
func navButtonStyle(name string) string {
	return locale.ButtonStyle(name)
}

// navButtonIconCustomEmojiID mirrors navButtonStyle for Bot API 9.4's
// icon_custom_emoji_id: a nav button's text carries no emoji at all
// anymore (settings/emoji.json's fallback is no longer prefixed into
// button labels — see cmd.panel_back etc.), so the only visual marker
// left on these buttons is style color plus, when the operator has
// registered a premium_id for that name and the bot is entitled, this
// icon. "" when unregistered, exactly like toggleIconCustomEmojiID.
func navButtonIconCustomEmojiID(name string) string {
	id, ok := locale.PremiumEmojiID(name)
	if !ok {
		return ""
	}
	return id
}

// toggleIconCustomEmojiID returns the registered premium-emoji id for an
// active toggle (name "toggle_on", set via its emoji.json entry's
// premium_id field — see settings/emoji.json), or "" when off or
// unregistered — IconCustomEmojiID must stay empty in both of those cases
// so the json:",omitempty" tag omits the field entirely rather than
// sending an empty string.
func toggleIconCustomEmojiID(on bool) string {
	if !on {
		return ""
	}
	id, ok := locale.PremiumEmojiID("toggle_on")
	if !ok {
		return ""
	}
	return id
}

type inlineKeyboard struct {
	InlineKeyboard [][]inlineButton `json:"inline_keyboard"`
}

func marshalKeyboard(rows [][]inlineButton) string {
	b, _ := json.Marshal(inlineKeyboard{InlineKeyboard: rows})
	return string(b)
}

// renderHome builds /panel's top-level menu: one button per section plus
// Close. pendingReviewCount (phase 3K) and recommendationCount (phase 4)
// are shown on their buttons so admins see there's something to check
// without opening it — same stats-before-drilldown reasoning as 3G's
// لیست‌ها.
// routeAllowed reports whether a menu route's owning feature is switched
// on. A nil filter (unit tests, or a Handler built without the feature
// store) allows everything, matching features.Store's own fail-open rule.
type routeFilter func(route string) bool

// visibleToggles drops toggles whose owning feature is switched off, so a
// disabled capability's controls vanish from /panel entirely rather than
// sitting there configurable-but-inert. Returns the input untouched when
// no feature store is wired (unit tests), and re-slices rather than
// mutating the package-level lockToggles/advToggles.
func (h *Handler) visibleToggles(ctx context.Context, toggles []panelToggle) []panelToggle {
	if h.features == nil {
		return toggles
	}
	out := make([]panelToggle, 0, len(toggles))
	for _, t := range toggles {
		if h.features.ToggleEnabled(ctx, t.Key) {
			out = append(out, t)
		}
	}
	return out
}

// sectionToggles is what the panel actually renders: the feature-visible
// toggles for this group, ordered by how often that group presses them.
// Every render path goes through here so the order can never differ between
// the page an admin is looking at and the page a toggle press re-renders.
func (h *Handler) sectionToggles(ctx context.Context, groupID int64, toggles []panelToggle) []panelToggle {
	return h.orderedToggles(ctx, groupID, h.visibleToggles(ctx, toggles))
}

// routeFilter builds the menu filter for this Handler's feature switches.
// Returns nil when no feature store is wired, which renderHome reads as
// "allow everything".
func (h *Handler) routeFilter(ctx context.Context) routeFilter {
	if h.features == nil {
		return nil
	}
	return func(route string) bool { return h.features.RouteEnabled(ctx, route) }
}

func renderHome(lang locale.Lang, pendingReviewCount, recommendationCount int64, showSettingsUIPilot bool, allow routeFilter) (text, replyMarkup string) {
	if allow == nil {
		allow = func(string) bool { return true }
	}
	// Row order/pairing matches the 2026-08-29 spec exactly: قفل‌ها|لیست‌ها,
	// راهنما|تنظیمات پیشرفته, هوش مصنوعی alone. صف بازبینی/پیشنهادهای
	// هوشمند/طول عمر پیام‌ها used to be appended here too, but per the
	// user's own follow-up ("صف بازبینی و پیشنهادهای هوشمند هم باید بره تو
	// هوش مصنوعی، طول عمر هم داخل تنظیمات پیشرفته باید باشه") they moved
	// OUT of the home menu entirely: صف بازبینی and پیشنهادها now live only
	// on renderAIHome (paneai.go), طول عمر only on renderAdvancedHome's
	// grid (paneladvanced.go's advGridRows). pendingReviewCount and
	// recommendationCount are kept as renderHome parameters (unused here
	// now) rather than ripped out of both call sites, since renderAIHome
	// computes its own copies of the same two counts independently.
	rows := [][]inlineButton{
		{
			{Text: locale.TPlain(lang, "cmd.panel_menu_locks"), CallbackData: panelRouteLocks},
			{Text: locale.TPlain(lang, "cmd.panel_menu_lists"), CallbackData: panelRouteLists},
		},
		{
			{Text: locale.TPlain(lang, "cmd.panel_menu_help"), CallbackData: panelRouteHelp},
			{Text: locale.TPlain(lang, "cmd.panel_menu_advanced"), CallbackData: panelRouteAdv},
		},
	}
	if allow(panelRouteAI) {
		rows = append(rows, []inlineButton{{Text: locale.TPlain(lang, "cmd.panel_menu_ai"), CallbackData: panelRouteAI}})
	}
	// Plan 020 Phase A pilot (settingsuipanel.go) — SETTINGSUI_PILOT_ENABLED
	// gated: not rendered at all when off, not just non-functional if
	// pressed.
	if showSettingsUIPilot {
		rows = append(rows, []inlineButton{{Text: locale.TPlain(lang, "cmd.settingsui_pilot_menu"), CallbackData: "set:home"}})
	}
	rows = append(rows, []inlineButton{{Text: locale.TPlain(lang, "cmd.panel_close"), CallbackData: panelRouteClose, Style: navButtonStyle("close"), IconCustomEmojiID: navButtonIconCustomEmojiID("close")}})
	return locale.T(lang, "cmd.panel_header"), marshalKeyboard(rows)
}

// renderToggleSection builds one submenu's message text and keyboard from
// the group's current settings — a button per toggle (colored green via
// Style when enabled, the client's default look otherwise — see
// toggleButtonStyle) plus a Back button to return to the home menu.
func renderToggleSection(lang locale.Lang, settings groupsettings.Settings, headerKey string, toggles []panelToggle) (text, replyMarkup string) {
	rows := make([][]inlineButton, 0, len(toggles)+1)
	for _, t := range toggles {
		on := t.Get(settings)
		rows = append(rows, []inlineButton{{
			Text:              t.Label(lang),
			CallbackData:      panelTogglePrefix + t.Key,
			Style:             toggleButtonStyle(on),
			IconCustomEmojiID: toggleIconCustomEmojiID(on),
		}})
	}
	rows = append(rows, []inlineButton{{Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: panelRouteHome, Style: navButtonStyle("back"), IconCustomEmojiID: navButtonIconCustomEmojiID("back")}})
	return locale.T(lang, headerKey), marshalKeyboard(rows)
}

// Panel pages keep Telegram keyboards compact on phones. The unpaged helper
// above remains useful for contract tests and callers that need the complete
// section; the live panel uses these bounded pages.
//
// 2026-08-22: twelve ROWS per page, at two toggles per row — the request was
// "پنل ۱۲ ردیف باشه", counted in rows as they appear on screen, not in
// buttons.
const panelToggleRowsPerPage = 12
const panelToggleButtonsPerRow = 2
const panelTogglePageSize = panelToggleRowsPerPage * panelToggleButtonsPerRow

func panelTogglePage(key string) int {
	for i, t := range lockToggles {
		if t.Key == key {
			return i / panelTogglePageSize
		}
	}
	for i, t := range advToggles {
		if t.Key == key {
			return i / panelTogglePageSize
		}
	}
	return 0
}

// panelSectionHomeRoute is a section's page-0 route — the fixed route its
// own menu entry uses, which every existing deep link and every already-
// posted panel message still resolves.
//
// 2026-09-03 audit fix: this used to live inline in panelPageRoute as
// «"locks" → pnl:locks, everything else → pnl:adv». That was correct only
// while locks/advanced were the sole paginated sections. Since the
// 2026-08-22/08-29 splits there are four more (textlocks, servicelocks,
// medialocks, fwdlocks) plus /superpanel's own — for all of which
// «everything else» meant a «صفحه قبل» button on page 1 quietly
// navigating the admin to تنظیمات پیشرفته instead of back to page 0 of
// the list they were reading. Latent today (no section currently exceeds
// panelTogglePageSize, so no nav row renders at all) but it would come
// back the moment any of those tables grows past 24 entries, which is
// exactly how this class of bug shipped last time.
func panelSectionHomeRoute(section string) string {
	switch section {
	case "locks":
		return panelRouteLocks
	case "textlocks":
		return panelRouteTextLocks
	case "servicelocks":
		return panelRouteServiceLocks
	case "medialocks":
		return panelRouteMediaLocks
	case "fwdlocks":
		return panelRouteForwardLocks
	default:
		return panelRouteAdv
	}
}

func panelPageRoute(section string, page int) string {
	if page <= 0 {
		return panelSectionHomeRoute(section)
	}
	return fmt.Sprintf("%s%s:%d", panelPagePrefix, section, page)
}

// parsePanelPageRoute reads "pnl:pg:<section>:<page>".
func parsePanelPageRoute(data string) (section string, page int, ok bool) {
	rest := strings.TrimPrefix(data, panelPagePrefix)
	i := strings.LastIndex(rest, ":")
	if i < 0 {
		return "", 0, false
	}
	n, err := strconv.Atoi(rest[i+1:])
	if err != nil || n < 0 {
		return "", 0, false
	}
	return rest[:i], n, true
}

func panelHelpLocksPageRoute(page int) string {
	switch page {
	case 1:
		return panelRouteHelpLocksPage2
	case 2:
		return panelRouteHelpLocksPage3
	case 3:
		return panelRouteHelpLocksPage4
	default:
		return panelRouteHelpLocks
	}
}

// renderToggleSectionPage renders one page of a toggle section.
//
// expandedKey, when it names a lock on this page, inserts that lock's
// action row (پاک کردن / اخطار / سکوت / مسدود) directly underneath the
// lock's own button — 2026-08-22 user correction: turning a lock on must
// open a new line in place, not navigate away to a separate screen.
func renderToggleSectionPage(lang locale.Lang, settings groupsettings.Settings, headerKey string, toggles []panelToggle, section string, page int, expandedKey string) (text, replyMarkup string) {
	return renderToggleSectionPageWith(lang, settings, headerKey, toggles, section, page, expandedKey, "", nil, "")
}

// renderToggleSectionPageWith is the full form. backRoute overrides where
// Back leads (a sub-section returns to its parent, not to the home menu),
// extraRows are appended under the toggles — used by the locks page for its
// «قفل متن» / «سرویس تلگرام» category entries — and headerStatus, when
// non-empty, is inserted as one extra line directly under the header title
// (2026-09-03: قفل‌ها home's own "live status before click" line, built with
// the same advStatusLine shape تنظیمات پیشرفته's header already uses).
// Empty for every other caller, which keeps their rendered text byte-for-byte
// identical to before this parameter existed.
func renderToggleSectionPageWith(lang locale.Lang, settings groupsettings.Settings, headerKey string, toggles []panelToggle, section string, page int, expandedKey, backRoute string, extraRows [][]inlineButton, headerStatus string) (text, replyMarkup string) {
	if page < 0 {
		page = 0
	}
	pageCount := (len(toggles) + panelTogglePageSize - 1) / panelTogglePageSize
	if page >= pageCount {
		page = pageCount - 1
	}
	start := page * panelTogglePageSize
	end := start + panelTogglePageSize
	if end > len(toggles) {
		end = len(toggles)
	}
	rows := make([][]inlineButton, 0, (end-start+1)/2+3)
	for i := start; i < end; i += 2 {
		row := make([]inlineButton, 0, 2)
		expandHere := false
		for j := i; j < i+2 && j < end; j++ {
			t := toggles[j]
			on := t.Get(settings)
			row = append(row, inlineButton{
				Text:              t.Label(lang),
				CallbackData:      panelTogglePrefix + t.Key,
				Style:             toggleButtonStyle(on),
				IconCustomEmojiID: toggleIconCustomEmojiID(on),
			})
			if expandedKey != "" && t.Key == expandedKey && lockSupportsMode(t.Key) {
				expandHere = true
			}
		}
		rows = append(rows, row)
		if expandHere {
			rows = append(rows, lockModeRow(lang, settings, expandedKey, panelLockModePrefix))
		}
	}
	// The lock reference used to hang off every locks page. It is
	// documentation, not a setting, so it now lives in راهنما where the
	// rest of the documentation is (2026-08-22 user request) — see
	// help.go's locks topic.
	rows = append(rows, extraRows...)

	backTo := panelRouteHome
	if backRoute != "" {
		backTo = backRoute
	}
	back := inlineButton{Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: backTo, Style: navButtonStyle("back"), IconCustomEmojiID: navButtonIconCustomEmojiID("back")}
	if pageCount > 1 {
		navigation := make([]inlineButton, 0, 2)
		if page > 0 {
			navigation = append(navigation, inlineButton{Text: locale.TPlain(lang, "cmd.panel_previous_page"), CallbackData: panelPageRoute(section, page-1), Style: navButtonStyle("prev_page"), IconCustomEmojiID: navButtonIconCustomEmojiID("prev_page")})
		}
		if page+1 < pageCount {
			navigation = append(navigation, inlineButton{Text: locale.TPlain(lang, "cmd.panel_next_page"), CallbackData: panelPageRoute(section, page+1), Style: navButtonStyle("next_page"), IconCustomEmojiID: navButtonIconCustomEmojiID("next_page")})
		}
		// Only one of prev/next exists on the first/last page — merge Back
		// into that same row instead of giving it a lonely row of its own.
		// Both prev and next present (a middle page) keeps Back on its own
		// row below, same as before.
		if len(navigation) == 1 {
			rows = append(rows, []inlineButton{back, navigation[0]})
		} else {
			rows = append(rows, navigation, []inlineButton{back})
		}
	} else {
		rows = append(rows, []inlineButton{back})
	}
	header := locale.T(lang, headerKey)
	if headerStatus != "" {
		header = header + "\n" + headerStatus
	}
	return fmt.Sprintf("%s\n\n%s", header, fmt.Sprintf(locale.T(lang, "cmd.panel_page_label"), page+1, pageCount)), marshalKeyboard(rows)
}

// renderHelpHome builds راهنما's own drill-down home page (phase 3J,
// DigiAnti's 3-level help tree — this project's actual feature set, not a
// copy of DigiAnti's own item list) instead of one flat static block.
func renderHelpHome(lang locale.Lang) (text, replyMarkup string) {
	rows := [][]inlineButton{
		{
			{Text: locale.TPlain(lang, "cmd.help_menu_locks"), CallbackData: panelRouteHelpLocks},
			{Text: locale.TPlain(lang, "cmd.help_menu_adv"), CallbackData: panelRouteHelpAdvanced},
		},
		{
			{Text: locale.TPlain(lang, "cmd.help_menu_mod"), CallbackData: panelRouteHelpMod},
			{Text: locale.TPlain(lang, "cmd.help_menu_notes"), CallbackData: panelRouteHelpNotes},
		},
		{
			{Text: locale.TPlain(lang, "cmd.help_menu_exempt"), CallbackData: panelRouteHelpExempt},
			{Text: locale.TPlain(lang, "cmd.help_menu_joingate"), CallbackData: panelRouteHelpJoinGate},
		},
		{
			{Text: locale.TPlain(lang, "cmd.help_menu_setup"), CallbackData: panelRouteHelpSetup},
			{Text: locale.TPlain(lang, "cmd.help_menu_fun"), CallbackData: panelRouteHelpFun},
		},
		{{Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: panelRouteHome, Style: navButtonStyle("back"), IconCustomEmojiID: navButtonIconCustomEmojiID("back")}},
	}
	return locale.T(lang, "cmd.help_header"), marshalKeyboard(rows)
}

func panelHelpCategoryRoute(category string) string {
	switch category {
	case "adv":
		return panelRouteHelpAdvanced
	case "mod":
		return panelRouteHelpMod
	case "notes":
		return panelRouteHelpNotes
	case "exempt":
		return panelRouteHelpExempt
	case "joingate":
		return panelRouteHelpJoinGate
	case "setup":
		return panelRouteHelpSetup
	case "fun":
		return panelRouteHelpFun
	default:
		return panelRouteHelp
	}
}

func renderHelpTopicIndex(lang locale.Lang, category, introKey string) (text, replyMarkup string) {
	topics := panelHelpTopics[category]
	rows := make([][]inlineButton, 0, (len(topics)+1)/2+1)
	for i := 0; i < len(topics); i += 2 {
		row := make([]inlineButton, 0, 2)
		for j := i; j < i+2 && j < len(topics); j++ {
			topic := topics[j]
			row = append(row, inlineButton{
				Text:         locale.TPlain(lang, topic.LabelKey),
				CallbackData: panelHelpTopicPrefix + category + ":" + topic.Key,
			})
		}
		rows = append(rows, row)
	}
	rows = append(rows, []inlineButton{{Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: panelRouteHelp, Style: navButtonStyle("back"), IconCustomEmojiID: navButtonIconCustomEmojiID("back")}})
	return locale.T(lang, introKey), marshalKeyboard(rows)
}

func renderHelpTopicDetail(lang locale.Lang, route string) (text, replyMarkup string, ok bool) {
	parts := strings.SplitN(route, ":", 2)
	if len(parts) != 2 {
		return "", "", false
	}
	category, key := parts[0], parts[1]
	for _, topic := range panelHelpTopics[category] {
		if topic.Key != key {
			continue
		}
		rows := [][]inlineButton{{{Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: panelHelpCategoryRoute(category), Style: navButtonStyle("back"), IconCustomEmojiID: navButtonIconCustomEmojiID("back")}}}
		return locale.T(lang, topic.BodyKey), marshalKeyboard(rows), true
	}
	return "", "", false
}

// allHelpableLocks is every lock with a help entry — lockToggles plus the
// text-lock, service-lock, forward-lock, and media-lock categories split
// out of it (text/service on 2026-08-22, forward/media on 2026-08-29).
// renderLockHelpIndex/findLockToggle iterate this instead of lockToggles
// alone (2026-08-25 fix): the help index was never updated when those
// categories moved to their own submenus, so their locks — each with a
// real cmd.help_lock_<key> body already written in fa.yaml — were
// unreachable from راهنما even though the settings pages themselves show
// them fine. The forward/media omission was caught by a later structural
// audit — allHelpableLocks() didn't include those two tables either.
func allHelpableLocks() []panelToggle {
	out := make([]panelToggle, 0, len(lockToggles)+len(forwardLockToggles)+len(mediaLockToggles)+len(textLockToggles)+len(serviceLockToggles))
	out = append(out, lockToggles...)
	out = append(out, forwardLockToggles...)
	out = append(out, mediaLockToggles...)
	out = append(out, textLockToggles...)
	out = append(out, serviceLockToggles...)
	return out
}

// renderLockHelpIndex presents every real lock as an inline ("glass")
// button. Unlike the Locks settings page these buttons never mutate state;
// they drill into a precise explanation, so an accidental help tap cannot
// change moderation policy.
func renderLockHelpIndex(lang locale.Lang, page int) (text, replyMarkup string) {
	locks := allHelpableLocks()
	pageCount := (len(locks) + panelTogglePageSize - 1) / panelTogglePageSize
	if page < 0 {
		page = 0
	}
	if page >= pageCount {
		page = pageCount - 1
	}
	start := page * panelTogglePageSize
	end := start + panelTogglePageSize
	if end > len(locks) {
		end = len(locks)
	}
	rows := make([][]inlineButton, 0, (end-start+1)/2+2)
	for i := start; i < end; i += 2 {
		row := make([]inlineButton, 0, 2)
		for j := i; j < i+2 && j < end; j++ {
			t := locks[j]
			row = append(row, inlineButton{Text: t.Label(lang), CallbackData: panelHelpLockPrefix + t.Key})
		}
		rows = append(rows, row)
	}
	nav := make([]inlineButton, 0, 2)
	if page > 0 {
		nav = append(nav, inlineButton{Text: locale.TPlain(lang, "cmd.panel_previous_page"), CallbackData: panelHelpLocksPageRoute(page - 1), Style: navButtonStyle("prev_page"), IconCustomEmojiID: navButtonIconCustomEmojiID("prev_page")})
	}
	if page+1 < pageCount {
		nav = append(nav, inlineButton{Text: locale.TPlain(lang, "cmd.panel_next_page"), CallbackData: panelHelpLocksPageRoute(page + 1), Style: navButtonStyle("next_page"), IconCustomEmojiID: navButtonIconCustomEmojiID("next_page")})
	}
	if len(nav) > 0 {
		rows = append(rows, nav)
	}
	rows = append(rows, []inlineButton{{Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: panelRouteHelp, Style: navButtonStyle("back"), IconCustomEmojiID: navButtonIconCustomEmojiID("back")}})
	body := fmt.Sprintf("%s\n\n%s", locale.T(lang, "cmd.help_locks_index"), fmt.Sprintf(locale.T(lang, "cmd.panel_page_label"), page+1, pageCount))
	return body, marshalKeyboard(rows)
}

func findLockToggle(key string) *panelToggle {
	locks := allHelpableLocks()
	for i := range locks {
		if locks[i].Key == key {
			return &locks[i]
		}
	}
	return nil
}

func renderLockHelpDetail(lang locale.Lang, key string) (text, replyMarkup string, ok bool) {
	toggle := findLockToggle(key)
	if toggle == nil {
		return "", "", false
	}
	label := toggle.Label(lang)
	description := locale.TPlain(lang, "cmd.help_lock_"+key)
	permission := locale.TPlain(lang, "cmd.help_lock_permission_delete")
	if key == "botjoin" || key == "botadder" || key == "tabchi" {
		permission = locale.TPlain(lang, "cmd.help_lock_permission_restrict")
	}
	text = locale.T(lang, "cmd.help_lock_detail", label, description, label, label, permission)
	rows := [][]inlineButton{{{Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: panelHelpLocksPageRoute(panelTogglePage(key)), Style: navButtonStyle("back"), IconCustomEmojiID: navButtonIconCustomEmojiID("back")}}}
	return text, marshalKeyboard(rows), true
}

// adminStatusLabel renders a getChatAdministrators status ("creator"/
// "administrator") using /id's existing rank labels rather than duplicating
// new ones.
func adminStatusLabel(lang locale.Lang, status string) string {
	switch status {
	case "creator":
		return locale.T(lang, "cmd.id_rank_owner")
	case "administrator":
		return locale.T(lang, "cmd.id_rank_admin")
	default:
		return locale.T(lang, "cmd.id_rank_member")
	}
}

// listedUsersLimit bounds how many rows a لیست‌ها sub-list live-resolves
// names for — each entry costs a Telegram API round-trip (getChatMember),
// so an unbounded list on a large/very-active group could turn one button
// press into dozens of calls.
const listedUsersLimit = 30

// handlePanelCommand sends /panel's initial home-menu message.
func (h *Handler) handlePanelCommand(ctx context.Context, event models.CommandEvent) {
	snap, err := h.settings.Get(ctx, event.ChatID)
	if err != nil {
		h.log.Warn("panel: failed to read settings", logger.Error(err))
		return
	}

	var pendingReview, recommendations int64
	if h.pg != nil {
		pendingReview, _ = h.countPendingReviewQueueCached(ctx, event.ChatID)
		recommendations, _ = h.countRuleRecommendationsCached(ctx, event.ChatID, recommendationMinSamples, recommendationMinDismissalRate)
	}
	text, markup := renderHome(locale.Lang(snap.Settings.Language), pendingReview, recommendations, h.settingsUIPilotEnabled, h.routeFilter(ctx))
	send := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: text, ReplyMarkup: markup, InteractivePanel: true}
	h.publishBestEffort(ctx, send.ActionSubject(), send)

	cleanup := models.ActionRequest{
		GroupID:   event.ChatID,
		UserID:    event.UserID,
		MessageID: event.MessageID,
		Action:    models.ActionDelete,
		Reason:    "command message cleanup",
	}
	h.publishBestEffort(ctx, cleanup.ActionSubject(), cleanup)
}

// handlePanelMsg unmarshals one panel callback message off the dedicated
// command-handler-panel consumer and dispatches it.
func (h *Handler) handlePanelMsg(ctx context.Context, msg jetstream.Msg) {
	ctx = tracer.FromNATSHeaders(ctx, msg.Headers())
	ctx, span := tracer.Start(ctx, "handlePanelMsg")
	defer span.End()

	var event models.PanelCallbackEvent
	if err := json.Unmarshal(msg.Data(), &event); err != nil {
		_ = msg.Term()
		return
	}

	// callback_query_id is never reused by Telegram — a plain SetNX claim
	// is enough to make redelivery a no-op instead of a second toggle.
	if event.CallbackQueryID != "" {
		claimed, err := h.redis.TryClaimActionIdempotency(ctx, "panel_callback:"+event.CallbackQueryID, panelCallbackDedupTTL)
		if err == nil && !claimed {
			_ = msg.Ack()
			return
		}
	}

	switch {
	case strings.HasPrefix(event.Data, panelCallbackPrefixPV):
		h.handlePanelCallbackPV(ctx, event)
	case strings.HasPrefix(event.Data, superPanelCallbackPrefix):
		h.handleSuperPanelCallback(ctx, event)
	case strings.HasPrefix(event.Data, helpCallbackPrefix):
		h.handleHelpCallback(ctx, event)
	case strings.HasPrefix(event.Data, langCallbackPrefix):
		h.handleLanguageCallback(ctx, event)
	case strings.HasPrefix(event.Data, revealCallbackPrefix):
		h.handleRevealCallback(ctx, event)
	default:
		h.handlePanelCallback(ctx, event)
	}
	_ = msg.Ack()
}

// handlePanelCallback applies one button press: navigates between the home
// menu and its submenus, toggles a setting (re-checking admin permission on
// every click, since anyone in the group can physically press an inline
// button, not just whoever ran /panel), or closes the panel. Every
// non-close route edits the existing panel message in place — via
// ActionEditMessage pinned to event.BotID, the exact bot Telegram delivered
// this callback_query to — instead of the earlier delete+resend, so the
// message never flickers.
func (h *Handler) handlePanelCallback(ctx context.Context, event models.PanelCallbackEvent) {
	before, err := h.settings.Get(ctx, event.ChatID)
	if err != nil {
		h.log.Warn("panel: failed to read settings", logger.Error(err))
		h.answerPanelCallback(ctx, event, "")
		return
	}
	lang := locale.Lang(before.Settings.Language)

	// Routed through checkCapability rather than a bare CanManageSettings
	// call, so the bot's root admin and the group's own creator get the
	// same bypass here that every other admin command already gets (see
	// checkCapability's doc comment) — before this fix, /panel itself
	// (handler.go's generic gate) recognized the root admin fine, but every
	// button press inside the opened panel silently denied them, since this
	// was the one remaining call site still asking CanManageSettings
	// directly instead of going through checkCapability.
	// PanelCallbackEvent carries no sender_chat/anonymous-admin signal
	// (Telegram's callback_query payload has no sender_chat field at all),
	// so this call site always passes false — unaffected by the anonymous-
	// admin fix in checkCapability (see permissions.go's own doc comment).
	allowed, err := h.checkCapability(ctx, event.ChatID, event.UserID, groupsettings.PermConfig, false)
	if err != nil || !allowed {
		h.answerPanelCallback(ctx, event, locale.TPlain(lang, "cmd.panel_no_permission"))
		return
	}

	if event.Data == panelRouteClose {
		h.publishPanelClose(ctx, event)
		h.answerPanelCallback(ctx, event, "")
		return
	}

	text, markup, toast, handled := h.renderPanelRoute(ctx, lang, event.ChatID, event.UserID, event.Data, before.Settings)
	if !handled {
		h.answerPanelCallback(ctx, event, "")
		return
	}
	if text == "" {
		// Recognized route, but nothing to re-render (e.g. a toggle update
		// failed) — still answer with whatever toast renderPanelRoute set,
		// but never publish an edit with an empty message.
		h.answerPanelCallback(ctx, event, toast)
		return
	}

	h.publishPanelEdit(ctx, event, lang, text, markup)

	h.answerPanelCallback(ctx, event, toast)
}

// renderPanelRoute is /panel's entire route table, decoupled from which
// chat the resulting message is actually delivered into: given a specific
// targetGroupID (whose settings are read/mutated) and a "pnl:..." route
// string, it returns what to show. handlePanelCallback (in-group:
// targetGroupID == event.ChatID) and handlePanelCallbackPV (private chat:
// targetGroupID parsed out of a "pnv:<groupID>:..." callback, distinct
// from event.ChatID which is the PV chat the message is delivered to) both
// funnel through this, so the two surfaces can never silently drift apart
// in what they support. handled is false only when data doesn't match any
// known route at all (a stale/unrecognized button); a recognized route
// whose action failed still reports handled=true with an empty text (the
// caller must then answer with toast but publish no edit).
func (h *Handler) renderPanelRoute(ctx context.Context, lang locale.Lang, targetGroupID, actorID int64, data string, settings groupsettings.Settings) (text, markup, toast string, handled bool) {
	handled = true

	switch {
	case data == panelRouteHome:
		var pendingReview, recommendations int64
		if h.pg != nil {
			pendingReview, _ = h.countPendingReviewQueueCached(ctx, targetGroupID)
			recommendations, _ = h.countRuleRecommendationsCached(ctx, targetGroupID, recommendationMinSamples, recommendationMinDismissalRate)
		}
		text, markup = renderHome(lang, pendingReview, recommendations, h.settingsUIPilotEnabled, h.routeFilter(ctx))

	case h.settingsUIPilotEnabled && data == "set:home":
		text, markup = renderSettingsUIPilotHome(lang, 0)

	case h.settingsUIPilotEnabled && strings.HasPrefix(data, "set:home:"):
		page, _ := strconv.Atoi(strings.TrimPrefix(data, "set:home:"))
		text, markup = renderSettingsUIPilotHome(lang, page)

	case h.settingsUIPilotEnabled && strings.HasPrefix(data, "set:"):
		text, markup, toast = h.handleSettingsUICallback(ctx, lang, targetGroupID, actorID, data)

	case data == panelRouteReviewQueue:
		text, markup = h.renderReviewQueue(ctx, lang, targetGroupID)

	case data == panelRouteRecommendations:
		text, markup = h.renderRecommendations(ctx, lang, targetGroupID)

	case strings.HasPrefix(data, panelLearnApplyPrefix):
		text, markup, toast = h.resolveLearningRecommendation(ctx, lang, targetGroupID, actorID, strings.TrimPrefix(data, panelLearnApplyPrefix), true)
	case strings.HasPrefix(data, panelLearnDismissPrefix):
		text, markup, toast = h.resolveLearningRecommendation(ctx, lang, targetGroupID, actorID, strings.TrimPrefix(data, panelLearnDismissPrefix), false)
	case strings.HasPrefix(data, panelRecApplyPrefix):
		text, markup = h.applyRecommendation(ctx, lang, targetGroupID, strings.TrimPrefix(data, panelRecApplyPrefix))

	case data == panelRouteLifetime:
		text, markup = renderLifetimeSection(lang, settings)

	case strings.HasPrefix(data, panelLifetimeSetPrefix):
		text, markup = h.applyLifetimePreset(ctx, lang, targetGroupID, actorID, strings.TrimPrefix(data, panelLifetimeSetPrefix))

	case strings.HasPrefix(data, panelReviewApprovePrefix):
		text, markup = h.resolveReviewQueueEntry(ctx, lang, targetGroupID, actorID, strings.TrimPrefix(data, panelReviewApprovePrefix), true)

	case strings.HasPrefix(data, panelReviewDismissPrefix):
		text, markup = h.resolveReviewQueueEntry(ctx, lang, targetGroupID, actorID, strings.TrimPrefix(data, panelReviewDismissPrefix), false)

	case strings.HasPrefix(data, panelPagePrefix):
		section, page, valid := parsePanelPageRoute(data)
		if !valid {
			handled = false
			return
		}
		switch section {
		case "locks":
			text, markup = h.renderLocksPage(ctx, lang, targetGroupID, settings, page, "")
		case "advanced":
			// تنظیمات پیشرفته is no longer a paginated toggle list at all
			// (2026-08-29 redesign: renderAdvancedHome's status header +
			// spec grid). This route can only arrive from a panel message
			// posted before that redesign, and rendering the retired flat
			// list for it would show an admin a screen that no longer
			// exists anywhere else in the product — so a stale button
			// lands on the real current section instead.
			text, markup = h.renderAdvancedHome(ctx, lang, targetGroupID, settings)
		case "medialocks":
			text, markup = renderToggleSectionPageWith(lang, settings, "cmd.panel_title_media_locks",
				h.sectionToggles(ctx, targetGroupID, mediaLockToggles), "medialocks", page, "", panelRouteLocks, nil, "")
		case "fwdlocks":
			text, markup = h.renderForwardLocksPage(ctx, lang, targetGroupID, settings, "")
		case "textlocks":
			text, markup = renderToggleSectionPageWith(lang, settings, "cmd.panel_title_text_locks",
				h.sectionToggles(ctx, targetGroupID, textLockToggles), "textlocks", page, "", panelRouteLocks, nil, "")
		case "servicelocks":
			text, markup = renderToggleSectionPageWith(lang, settings, "cmd.panel_title_service_locks",
				h.sectionToggles(ctx, targetGroupID, serviceLockToggles), "servicelocks", page, "", panelRouteLocks, nil, "")
		default:
			handled = false
		}

	case data == panelRouteLocks:
		text, markup = h.renderLocksPage(ctx, lang, targetGroupID, settings, 0, "")

	case data == panelRouteTextLocks:
		text, markup = renderToggleSectionPageWith(lang, settings, "cmd.panel_title_text_locks",
			h.sectionToggles(ctx, targetGroupID, textLockToggles), "textlocks", 0, "", panelRouteLocks, nil, "")

	case data == panelRouteServiceLocks:
		text, markup = renderToggleSectionPageWith(lang, settings, "cmd.panel_title_service_locks",
			h.sectionToggles(ctx, targetGroupID, serviceLockToggles), "servicelocks", 0, "", panelRouteLocks, nil, "")

	case data == panelRouteForwardLocks:
		text, markup = h.renderForwardLocksPage(ctx, lang, targetGroupID, settings, "")

	case data == panelRouteMediaLocks:
		text, markup = renderToggleSectionPageWith(lang, settings, "cmd.panel_title_media_locks",
			h.sectionToggles(ctx, targetGroupID, mediaLockToggles), "medialocks", 0, "", panelRouteLocks, nil, "")

	case data == panelRouteLocksPage2:
		text, markup = h.renderLocksPage(ctx, lang, targetGroupID, settings, 1, "")

	case data == panelRouteLocksPage3:
		text, markup = h.renderLocksPage(ctx, lang, targetGroupID, settings, 2, "")

	case data == panelRouteLocksPage4:
		text, markup = h.renderLocksPage(ctx, lang, targetGroupID, settings, 3, "")

	case data == panelRouteAdvPage2:
		// Legacy route, same reasoning as the "advanced" case in the
		// panelPagePrefix switch above: تنظیمات پیشرفته has no page 2
		// anymore, so a stale button renders the section as it actually is
		// today rather than the retired flat toggle list.
		text, markup = h.renderAdvancedHome(ctx, lang, targetGroupID, settings)

	case data == panelRouteHelp:
		text, markup = renderHelpHome(lang)

	case data == panelRouteHelpLocks:
		text, markup = renderLockHelpIndex(lang, 0)

	case data == panelRouteHelpLocksPage2:
		text, markup = renderLockHelpIndex(lang, 1)

	case data == panelRouteHelpLocksPage3:
		text, markup = renderLockHelpIndex(lang, 2)

	case data == panelRouteHelpLocksPage4:
		text, markup = renderLockHelpIndex(lang, 3)

	case strings.HasPrefix(data, panelHelpLockPrefix):
		var ok bool
		text, markup, ok = renderLockHelpDetail(lang, strings.TrimPrefix(data, panelHelpLockPrefix))
		if !ok {
			handled = false
			return
		}

	case strings.HasPrefix(data, panelHelpTopicPrefix):
		var ok bool
		text, markup, ok = renderHelpTopicDetail(lang, strings.TrimPrefix(data, panelHelpTopicPrefix))
		if !ok {
			handled = false
			return
		}

	case data == panelRouteHelpAdvanced:
		text, markup = renderHelpTopicIndex(lang, "adv", "cmd.help_adv_text")

	case data == panelRouteHelpMod:
		text, markup = renderHelpTopicIndex(lang, "mod", "cmd.help_mod_text")

	case data == panelRouteHelpNotes:
		text, markup = renderHelpTopicIndex(lang, "notes", "cmd.help_notes_text")

	case data == panelRouteHelpExempt:
		text, markup = renderHelpTopicIndex(lang, "exempt", "cmd.help_exempt_text")

	case data == panelRouteHelpJoinGate:
		text, markup = renderHelpTopicIndex(lang, "joingate", "cmd.help_joingate_text")

	case data == panelRouteHelpSetup:
		text, markup = renderHelpTopicIndex(lang, "setup", "cmd.help_setup_text")

	case data == panelRouteHelpFun:
		text, markup = renderHelpTopicIndex(lang, "fun", "cmd.help_fun_text")

	case strings.HasPrefix(data, "pnl:lists:"):
		if t, m, ok := h.renderListRoute(ctx, lang, targetGroupID, data); ok {
			text, markup = t, m
		} else {
			handled = false
		}

	case data == panelRouteLists:
		text, markup = h.renderListsMenu(ctx, lang, targetGroupID)

	case data == panelRouteAI:
		text, markup = h.renderAIHome(ctx, lang, targetGroupID, settings)

	case data == panelRouteAdv:
		text, markup = h.renderAdvancedHome(ctx, lang, targetGroupID, settings)

	case strings.HasPrefix(data, panelAdvInfoPrefix):
		var ok bool
		text, markup, ok = h.renderAdvInfoRoute(ctx, lang, targetGroupID, strings.TrimPrefix(data, panelAdvInfoPrefix), settings)
		if !ok {
			handled = false
			return
		}

	case strings.HasPrefix(data, panelAdvNoticePrefix):
		toast = h.advNoticeToast(lang, strings.TrimPrefix(data, panelAdvNoticePrefix))

	case strings.HasPrefix(data, panelAdvForcedJoinPrefix):
		return h.handleForcedJoinEditRoute(ctx, lang, targetGroupID, actorID, data)

	case strings.HasPrefix(data, panelAdvWarnPrefix):
		return h.handleWarnSettingsEditRoute(ctx, lang, targetGroupID, actorID, data)

	case strings.HasPrefix(data, panelAdvNightPrefix):
		return h.handleNightModeEditRoute(ctx, lang, targetGroupID, actorID, data)

	case strings.HasPrefix(data, panelAdvTextLengthPrefix):
		return h.handleTextLengthEditRoute(ctx, lang, targetGroupID, actorID, data)

	case strings.HasPrefix(data, panelAdvFloodPrefix):
		return h.handleFloodEditRoute(ctx, lang, targetGroupID, actorID, data)

	case strings.HasPrefix(data, panelAdvPermissionPrefix):
		return h.handleGroupPermissionsEditRoute(ctx, lang, targetGroupID, actorID, data)

	case strings.HasPrefix(data, panelAdvReportPrefix):
		return h.handleReportEditRoute(ctx, lang, targetGroupID, actorID, data)

	case strings.HasPrefix(data, panelAdvCleanupPrefix):
		return h.handleGroupCleanupEditRoute(ctx, lang, targetGroupID, actorID, data)

	case data == panelRouteStrict:
		text, markup = h.renderStrictModeSection(ctx, lang, targetGroupID, settings, 0, "")

	case strings.HasPrefix(data, panelStrictPagePrefix):
		page, err := strconv.Atoi(strings.TrimPrefix(data, panelStrictPagePrefix))
		if err != nil || page < 0 {
			handled = false
			return
		}
		text, markup = h.renderStrictModeSection(ctx, lang, targetGroupID, settings, page, "")

	case strings.HasPrefix(data, panelStrictOpenPrefix):
		key := strings.TrimPrefix(data, panelStrictOpenPrefix)
		locks := h.strictModeLocks(ctx)
		found := false
		for _, t := range locks {
			if t.Key == key {
				found = true
				break
			}
		}
		if !found {
			handled = false
			return
		}
		text, markup = h.renderStrictModeSection(ctx, lang, targetGroupID, settings, toggleSectionPageOf(locks, key), key)

	case strings.HasPrefix(data, panelStrictModePrefix):
		return h.handleStrictModeRoute(ctx, lang, targetGroupID, actorID, data)

	case strings.HasPrefix(data, panelStrictDurationPrefix):
		return h.handleStrictDurationRoute(ctx, lang, targetGroupID, actorID, data)

	case strings.HasPrefix(data, panelLockModePrefix):
		return h.handleLockModeRoute(ctx, lang, targetGroupID, actorID, data)

	case strings.HasPrefix(data, panelTogglePrefix):
		key := strings.TrimPrefix(data, panelTogglePrefix)
		toggle, section, headerKey := findToggle(key)
		if toggle == nil {
			handled = false
			return
		}
		// findToggle also knows ownerToggles (tabchi/honeypot/share_patterns
		// — bot-owner/fleet decisions, see that table's own doc comment),
		// which /panel deliberately never renders a button for. No keyboard
		// this surface produces can reach them, but "no button renders it"
		// is not an authorization check: a hand-crafted "pnl:tg:honeypot"
		// callback from any group admin would otherwise flip a fleet-level
		// switch through this branch. They are settable only from
		// /superpanel (superToggles/findSuperToggle), so reject them here.
		if isOwnerOnlyToggle(key) {
			handled = false
			return
		}

		newVal := !toggle.Get(settings)
		if newVal && toggleRequiresDelete(toggle.Key) && h.bots != nil {
			candidates, candidateErr := h.bots.CandidateActionBots(ctx, targetGroupID, botregistry.CapDelete)
			if candidateErr != nil {
				h.log.Error("panel: delete capability check failed", logger.Error(candidateErr), logger.Int64("group_id", targetGroupID))
				toast = locale.TPlain(lang, "cmd.panel_error")
				return
			}
			if len(candidates) == 0 {
				label := toggle.Label(lang)
				sectionName, backRoute := sectionRouting(headerKey)
				ordered := h.sectionToggles(ctx, targetGroupID, section)
				text, markup = h.renderSectionAfterChange(ctx, lang, targetGroupID, settings,
					headerKey, ordered, sectionName, backRoute, toggleSectionPageOf(ordered, toggle.Key), "")
				toast = locale.TPlain(lang, "cmd.lock_disabled_no_delete_permission", label)
				return
			}
		}
		// فوروارد used to special-case here (a standalone mode-picker
		// screen, forwardlockmode.go) — removed 2026-08-29 per direct
		// user correction ("قفل فوروارد باید مثل policies باشه"): "fwd"/
		// "fwd_channel"/"fwd_user" are now three ordinary independent
		// toggles (see groupsettings.Settings.BlockForwardedChannel's own
		// doc comment), so pressing any of them from the panel falls
		// straight through to the unchanged generic toggle behavior
		// below — no special case needed at all anymore.

		// h.settings can be nil (a Handler assembled without the store, as
		// this package's own unit-test harnesses do) — guarded the same way
		// every other optional-dependency call site in this package is
		// (e.g. handler.go's commandCleanupSeconds, panellists.go's stats
		// fan-out): degrade to a clean "not saved" toast instead of the nil
		// mongo/store dereference this used to panic with (found via
		// TestForwardLocksAreOrdinaryIndependentToggles).
		if h.settings == nil {
			h.log.Error("panel: settings store unavailable, toggle not saved", logger.String("key", toggle.Key), logger.Int64("group_id", targetGroupID))
			sectionName, backRoute := sectionRouting(headerKey)
			ordered := h.sectionToggles(ctx, targetGroupID, section)
			text, markup = h.renderSectionAfterChange(ctx, lang, targetGroupID, settings,
				headerKey, ordered, sectionName, backRoute, toggleSectionPageOf(ordered, toggle.Key), "")
			toast = locale.TPlain(lang, "cmd.panel_error")
			return
		}

		after, err := h.settings.UpdateSettings(ctx, targetGroupID, func(s *groupsettings.Settings) {
			toggle.Set(s, newVal)
		})
		if err != nil {
			h.log.Error("panel: toggle failed", logger.Error(err))
			toast = locale.TPlain(lang, "cmd.panel_error")
			return
		}

		if err := h.auditRequired(ctx, pgstore.AuditEntry{
			GroupID:  targetGroupID,
			ActorID:  actorID,
			Action:   "settings_change:" + toggle.Key,
			Reason:   fmt.Sprintf("panel toggle: %s -> %v", toggle.Key, newVal),
			Metadata: map[string]any{"field": toggle.Key, "value": newVal, "version": after.Version},
		}); err != nil {
			toast = auditFailureText(lang)
			return
		}

		sectionName, backRoute := sectionRouting(headerKey)
		// Turning a lock on/off in its own Locks/Forward/Media/Text page no
		// longer auto-expands an action row here (2026-09-03 user request:
		// every mode-capable lock's action picker now lives in one place,
		// سخت‌گیرانه — see panellockmode.go's renderStrictModeSection). A
		// plain toggle press just flips the button's color/icon; expandedKey
		// stays empty unconditionally.
		ordered := h.sectionToggles(ctx, targetGroupID, section)
		text, markup = h.renderSectionAfterChange(ctx, lang, targetGroupID, after.Settings,
			headerKey, ordered, sectionName, backRoute, toggleSectionPageOf(ordered, toggle.Key), "")
		// Named toast, not a bare "settings saved" — mirrors
		// cmd.panel_lock_mode_set's "<label>: <state>" shape below so a
		// plain on/off toggle and a mode change read the same way. An admin
		// pressing several toggles in a row otherwise can't tell from the
		// toast alone which one just changed or which way it went.
		stateKey := "cmd.panel_toggle_state_off"
		if newVal {
			stateKey = "cmd.panel_toggle_state_on"
		}
		toast = locale.TPlain(lang, "cmd.panel_toggle_set", toggle.Label(lang), locale.TPlain(lang, stateKey))

		// Recorded last, on purpose — see recordTogglePress. The page above
		// was built from the ordering as it stood before this press, so
		// nothing moves while the admin is looking at it.
		h.recordTogglePress(ctx, targetGroupID, toggle.Key)

	default:
		handled = false
	}
	return
}

// panelEditAction centralizes the Telegram identity requirements for every
// in-place panel navigation action. Telegram requires edits to be issued by
// the same bot that owns the callback's message.
func panelEditAction(event models.PanelCallbackEvent, text, markup string) models.ActionRequest {
	return models.ActionRequest{
		GroupID:     event.ChatID,
		MessageID:   event.MessageID,
		Action:      models.ActionEditMessage,
		Reason:      text,
		ReplyMarkup: markup,
		BotID:       event.BotID,
	}
}

func panelCloseAction(event models.PanelCallbackEvent) models.ActionRequest {
	return models.ActionRequest{
		GroupID:   event.ChatID,
		MessageID: event.MessageID,
		Action:    models.ActionDelete,
		Reason:    "panel closed",
		BotID:     event.BotID,
	}
}

// panelIdleTimeout is how long an open panel message (/panel, /panel PV,
// /superpanel) may go untouched before action-worker deletes it. Every
// interaction refreshes this sliding deadline.
const panelIdleTimeout = time.Duration(models.DefaultPanelIdleSeconds) * time.Second

// publishPanelEdit is the one place every panel surface publishes an
// in-place edit, so schedulePanelTimeout's refresh can never be forgotten
// at an individual call site — every renderPanelRoute/renderToggleSectionPage/
// etc. result flows through here on its way to becoming an
// ActionEditMessage.
func (h *Handler) publishPanelEdit(ctx context.Context, event models.PanelCallbackEvent, lang locale.Lang, text, markup string) {
	edit := panelEditAction(event, text, markup)
	h.publishBestEffort(ctx, edit.ActionSubject(), edit)
	h.schedulePanelTimeout(ctx, event, lang)
}

// publishPanelClose is panelCloseAction's own publish wrapper — clears the
// activity flag so a still-pending panel_timeout task recognizes the
// message is already gone and no-ops, rather than trying (harmlessly, but
// needlessly) to edit a deleted message.
func (h *Handler) publishPanelClose(ctx context.Context, event models.PanelCallbackEvent) {
	del := panelCloseAction(event)
	h.publishBestEffort(ctx, del.ActionSubject(), del)
	if h.redis != nil {
		_ = h.redis.ClearPanelActive(ctx, event.ChatID, event.MessageID)
	}
}

// schedulePanelTimeout refreshes the panel's "still active" flag and
// schedules a fresh panel_timeout task panelIdleTimeout from now. Every
// press re-schedules — there's no way to cancel the previous task (see
// shared/scheduler), so when an earlier task eventually fires it checks
// IsPanelActive itself and no-ops if a later press already covers it (see
// action-worker's handlePanelTimeoutTask). Only engages from the first
// button press onward: command-handler never learns the message id
// Telegram assigns to the initial send, so a panel opened and never
// touched at all has no timeout — an accepted gap, not an oversight.
func (h *Handler) schedulePanelTimeout(ctx context.Context, event models.PanelCallbackEvent, lang locale.Lang) {
	if h.redis != nil {
		if err := h.redis.SetPanelActive(ctx, event.ChatID, event.MessageID, panelIdleTimeout); err != nil {
			h.log.Warn("panel: failed to refresh activity flag", logger.Error(err))
		}
	}
	if h.sched == nil {
		return
	}
	task := models.PanelTimeoutTask{
		ChatID: event.ChatID, MessageID: event.MessageID, BotID: event.BotID,
		Text: locale.T(lang, "cmd.panel_idle_closed"), // retained for wire compatibility; timeout now deletes
	}
	if err := h.sched.Schedule(ctx, models.TaskTypePanelTimeout, task, time.Now().Add(panelIdleTimeout)); err != nil {
		h.log.Warn("panel: failed to schedule idle timeout", logger.Error(err))
	}
}

// answerPanelCallback dismisses the callback's loading spinner (and
// optionally shows a short toast), pinned via event.BotID to the exact bot
// Telegram requires this call come from.
func (h *Handler) answerPanelCallback(ctx context.Context, event models.PanelCallbackEvent, text string) {
	if event.CallbackQueryID == "" {
		return
	}
	req := panelAnswerAction(event, text)
	h.publishBestEffort(ctx, req.ActionSubject(), req)
}

func panelAnswerAction(event models.PanelCallbackEvent, text string) models.ActionRequest {
	return models.ActionRequest{
		GroupID:         event.ChatID,
		Action:          models.ActionAnswerCallback,
		CallbackQueryID: event.CallbackQueryID,
		Reason:          text,
		BotID:           event.BotID,
	}
}
