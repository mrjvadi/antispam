package cmdhandler

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nats-io/nats.go/jetstream"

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
	panelRouteHome            = "pnl:home"
	panelRouteLocks           = "pnl:locks"
	panelRouteLocksPage2      = "pnl:locks:2"
	panelRouteLocksPage3      = "pnl:locks:3"
	panelRouteAdv             = "pnl:adv"
	panelRouteAdvPage2        = "pnl:adv:2"
	panelRouteLists           = "pnl:lists"
	panelRouteListsAdmins     = "pnl:lists:admins"
	panelRouteListsExempt     = "pnl:lists:exempt"
	panelRouteHelp            = "pnl:help"
	panelRouteHelpLocks       = "pnl:help:locks"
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
	panelReviewApprovePrefix  = "pnl:rq:appr:"
	panelReviewDismissPrefix  = "pnl:rq:dism:"
	panelRecApplyPrefix       = "pnl:rec:apply:"
	panelLifetimeSetPrefix    = "pnl:lt:set:"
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

// lockToggles backs /panel's "قفل‌ها" (Locks) submenu — every boolean lock
// /setup also initializes.
var lockToggles = []panelToggle{
	{"fwd", "cmd.panel_toggle_fwd",
		func(s groupsettings.Settings) bool { return s.BlockForwarded },
		func(s *groupsettings.Settings, v bool) { s.BlockForwarded = v }},
	{"inline", "cmd.panel_toggle_inline",
		func(s groupsettings.Settings) bool { return s.BlockInlineBots },
		func(s *groupsettings.Settings, v bool) { s.BlockInlineBots = v }},
	{"files", "cmd.panel_toggle_files",
		func(s groupsettings.Settings) bool { return s.BlockFiles },
		func(s *groupsettings.Settings, v bool) { s.BlockFiles = v }},
	{"tgservice", "cmd.panel_toggle_tgservice",
		func(s groupsettings.Settings) bool { return s.BlockTelegramService },
		func(s *groupsettings.Settings, v bool) { s.BlockTelegramService = v }},
	{"botjoin", "cmd.panel_toggle_botjoin",
		func(s groupsettings.Settings) bool { return s.BlockUnknownBots },
		func(s *groupsettings.Settings, v bool) { s.BlockUnknownBots = v }},
	{"botadder", "cmd.panel_toggle_botadder",
		func(s groupsettings.Settings) bool { return s.BlockBotAdder },
		func(s *groupsettings.Settings, v bool) { s.BlockBotAdder = v }},
	{"pubcmd", "cmd.panel_toggle_pubcmd",
		func(s groupsettings.Settings) bool { return s.BlockPublicCommands },
		func(s *groupsettings.Settings, v bool) { s.BlockPublicCommands = v }},
	// Link lock — was set by /setup (MaxLinksAllowed: &0) from day one but
	// had no panel toggle at all, so an admin could never see or change it
	// after initial setup (found via live-test bug report). "On" = block
	// every link (0 allowed, matching /setup's own default); "off" reverts
	// to nil, i.e. the system default threshold (message-analyzer's
	// MAX_LINKS_ALLOWED env, default 3) — same "unset = system default"
	// convention already used for MaxHashtagsAllowed/FloodMaxMsgs. A
	// group previously configured to a custom non-zero/non-nil threshold
	// (no UI sets one today, but future code might) reads as "off" here —
	// this toggle only exposes the boolean on/off Rose/DigiAnti both use,
	// not arbitrary count tuning.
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

	// Plan 017 Phase E / plan 031's newest structural locks — fully
	// enforced by dispatcher (services/dispatcher/dispatcher/dispatcher.go)
	// and round-tripped through storage since they were built, but never
	// wired into any panel at all — the exact same class of bug as the
	// link lock (plan 068): a working, enforced feature with no way for
	// an admin to ever see or toggle it, permanently off. Found while
	// closing out the rest of Plan 020 Phase B's domain list (plan 072).
	{"dice", "cmd.panel_toggle_dice",
		func(s groupsettings.Settings) bool { return s.BlockDice },
		func(s *groupsettings.Settings, v bool) { s.BlockDice = v }},
	{"venue", "cmd.panel_toggle_venue",
		func(s groupsettings.Settings) bool { return s.BlockVenue },
		func(s *groupsettings.Settings, v bool) { s.BlockVenue = v }},
	{"game", "cmd.panel_toggle_game",
		func(s groupsettings.Settings) bool { return s.BlockGame },
		func(s *groupsettings.Settings, v bool) { s.BlockGame = v }},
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
	for i := range advToggles {
		if advToggles[i].Key == key {
			return &advToggles[i], advToggles, "cmd.panel_title_advanced"
		}
	}
	return nil, nil, ""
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
func renderHome(lang locale.Lang, pendingReviewCount, recommendationCount int64, showSettingsUIPilot bool) (text, replyMarkup string) {
	rows := [][]inlineButton{
		{
			{Text: locale.TPlain(lang, "cmd.panel_menu_locks"), CallbackData: panelRouteLocks},
			{Text: locale.TPlain(lang, "cmd.panel_menu_advanced"), CallbackData: panelRouteAdv},
		},
		{
			{Text: locale.TPlain(lang, "cmd.panel_menu_lists"), CallbackData: panelRouteLists},
			{Text: locale.TPlain(lang, "cmd.panel_menu_help"), CallbackData: panelRouteHelp},
		},
		{{Text: fmt.Sprintf(locale.TPlain(lang, "cmd.panel_menu_review_queue"), pendingReviewCount), CallbackData: panelRouteReviewQueue}},
		{{Text: fmt.Sprintf(locale.TPlain(lang, "cmd.panel_menu_recommendations"), recommendationCount), CallbackData: panelRouteRecommendations}},
		{{Text: locale.TPlain(lang, "cmd.panel_menu_lifetime"), CallbackData: panelRouteLifetime}},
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
			Text:              locale.TPlain(lang, t.LabelKey),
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
const panelTogglePageSize = 9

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

func panelPageRoute(section string, page int) string {
	if section == "locks" {
		switch page {
		case 1:
			return panelRouteLocksPage2
		case 2:
			return panelRouteLocksPage3
		default:
			return panelRouteLocks
		}
	}
	if page == 1 {
		return panelRouteAdvPage2
	}
	return panelRouteAdv
}

func renderToggleSectionPage(lang locale.Lang, settings groupsettings.Settings, headerKey string, toggles []panelToggle, section string, page int) (text, replyMarkup string) {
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
	rows := make([][]inlineButton, 0, (end-start+1)/2+2)
	for i := start; i < end; i += 2 {
		row := make([]inlineButton, 0, 2)
		for j := i; j < i+2 && j < end; j++ {
			t := toggles[j]
			on := t.Get(settings)
			row = append(row, inlineButton{
				Text:              locale.TPlain(lang, t.LabelKey),
				CallbackData:      panelTogglePrefix + t.Key,
				Style:             toggleButtonStyle(on),
				IconCustomEmojiID: toggleIconCustomEmojiID(on),
			})
		}
		rows = append(rows, row)
	}
	back := inlineButton{Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: panelRouteHome, Style: navButtonStyle("back"), IconCustomEmojiID: navButtonIconCustomEmojiID("back")}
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
	return fmt.Sprintf("%s\n\n%s", locale.T(lang, headerKey), fmt.Sprintf(locale.T(lang, "cmd.panel_page_label"), page+1, pageCount)), marshalKeyboard(rows)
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

// renderHelpPage builds one help sub-page: static body text plus a Back
// button that returns to راهنما's own home (not /panel's home), matching
// the drill-down depth DigiAnti's help tree has.
func renderHelpPage(lang locale.Lang, bodyKey string) (text, replyMarkup string) {
	rows := [][]inlineButton{{{Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: panelRouteHelp, Style: navButtonStyle("back"), IconCustomEmojiID: navButtonIconCustomEmojiID("back")}}}
	return locale.T(lang, bodyKey), marshalKeyboard(rows)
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

// renderListsHome builds لیست‌ها's own home page (DigiAnti's stats+sublists
// shape, phase 3G) — a live count line plus drill-down buttons, instead of
// dumping the admin list directly. Best-effort: a lookup failure counts as
// zero rather than blocking navigation.
func (h *Handler) renderListsHome(ctx context.Context, lang locale.Lang, groupID int64) (text, replyMarkup string) {
	var adminCount int
	if admins, err := h.getChatAdministrators(ctx, groupID); err == nil {
		for _, a := range admins {
			if !a.IsBot {
				adminCount++
			}
		}
	}
	exemptCount, _ := h.settings.CountExemptions(ctx, groupID)

	text = locale.T(lang, "cmd.panel_lists_stats", adminCount, exemptCount)
	rows := [][]inlineButton{
		{{Text: locale.TPlain(lang, "cmd.panel_lists_btn_admins"), CallbackData: panelRouteListsAdmins}},
		{{Text: locale.TPlain(lang, "cmd.panel_lists_btn_exempt"), CallbackData: panelRouteListsExempt}},
		{{Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: panelRouteHome, Style: navButtonStyle("back"), IconCustomEmojiID: navButtonIconCustomEmojiID("back")}},
	}
	return text, marshalKeyboard(rows)
}

// renderListsAdmins is لیست‌ها's admin sub-list: a live lookup of the
// group's human admins (creator + delegated), skipping bots.
func (h *Handler) renderListsAdmins(ctx context.Context, lang locale.Lang, groupID int64) (text, replyMarkup string) {
	admins, err := h.getChatAdministrators(ctx, groupID)
	var lines []string
	if err == nil {
		for _, a := range admins {
			if a.IsBot {
				continue
			}
			name := strings.TrimSpace(a.Name)
			if name == "" {
				continue
			}
			lines = append(lines, fmt.Sprintf(locale.T(lang, "cmd.panel_admin_line"), name, adminStatusLabel(lang, a.Status)))
		}
	}
	body := locale.T(lang, "cmd.panel_lists_empty")
	if len(lines) > 0 {
		body = strings.Join(lines, "\n")
	}
	rows := [][]inlineButton{{{Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: panelRouteLists, Style: navButtonStyle("back"), IconCustomEmojiID: navButtonIconCustomEmojiID("back")}}}
	return locale.T(lang, "cmd.panel_lists_header", body), marshalKeyboard(rows)
}

// renderListsExempt is لیست‌ها's exempted-users sub-list (Rose's Approvals /
// DigiAnti's معاف — phase 3G). Names are resolved live via getChatMemberInfo
// per entry (bounded by listedUsersLimit) since ExemptionEntry only stores
// the numeric user id (as its map key in Settings.Exemptions).
func (h *Handler) renderListsExempt(ctx context.Context, lang locale.Lang, groupID int64) (text, replyMarkup string) {
	var lines []string
	if docs, err := h.settings.ListExemptions(ctx, groupID); err == nil {
		for i, d := range docs {
			if i >= listedUsersLimit {
				lines = append(lines, fmt.Sprintf(locale.T(lang, "cmd.panel_lists_truncated"), len(docs)-listedUsersLimit))
				break
			}
			name := fmt.Sprintf("%d", d.UserID)
			if info, err := h.getChatMemberInfo(ctx, groupID, d.UserID); err == nil {
				if full := strings.TrimSpace(info.FirstName + " " + info.LastName); full != "" {
					name = full
				}
			}
			reason := d.Reason
			if reason == "" {
				reason = locale.T(lang, "cmd.no_title")
			}
			lines = append(lines, fmt.Sprintf(locale.T(lang, "cmd.panel_admin_line"), name, reason))
		}
	}
	body := locale.T(lang, "cmd.panel_lists_empty")
	if len(lines) > 0 {
		body = strings.Join(lines, "\n")
	}
	rows := [][]inlineButton{{{Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: panelRouteLists, Style: navButtonStyle("back"), IconCustomEmojiID: navButtonIconCustomEmojiID("back")}}}
	return locale.T(lang, "cmd.panel_lists_header_exempt", body), marshalKeyboard(rows)
}

// handlePanelCommand sends /panel's initial home-menu message.
func (h *Handler) handlePanelCommand(ctx context.Context, event models.CommandEvent) {
	snap, err := h.settings.Get(ctx, event.ChatID)
	if err != nil {
		h.log.Warn("panel: failed to read settings", logger.Error(err))
		return
	}

	var pendingReview, recommendations int64
	if h.pg != nil {
		pendingReview, _ = h.pg.CountPendingReviewQueue(ctx, event.ChatID)
		recommendations, _ = h.pg.CountRuleRecommendations(ctx, event.ChatID, recommendationMinSamples, recommendationMinDismissalRate)
	}
	text, markup := renderHome(locale.Lang(snap.Settings.Language), pendingReview, recommendations, h.settingsUIPilotEnabled)
	send := models.ActionRequest{GroupID: event.ChatID, Action: models.ActionSendMessage, Reason: text, ReplyMarkup: markup}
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

	allowed, err := h.settings.CanManageSettings(ctx, event.ChatID, event.UserID)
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
			pendingReview, _ = h.pg.CountPendingReviewQueue(ctx, targetGroupID)
			recommendations, _ = h.pg.CountRuleRecommendations(ctx, targetGroupID, recommendationMinSamples, recommendationMinDismissalRate)
		}
		text, markup = renderHome(lang, pendingReview, recommendations, h.settingsUIPilotEnabled)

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

	case data == panelRouteLocks:
		text, markup = renderToggleSectionPage(lang, settings, "cmd.panel_title_locks", lockToggles, "locks", 0)

	case data == panelRouteLocksPage2:
		text, markup = renderToggleSectionPage(lang, settings, "cmd.panel_title_locks", lockToggles, "locks", 1)

	case data == panelRouteLocksPage3:
		text, markup = renderToggleSectionPage(lang, settings, "cmd.panel_title_locks", lockToggles, "locks", 2)

	case data == panelRouteAdv:
		text, markup = renderToggleSectionPage(lang, settings, "cmd.panel_title_advanced", advToggles, "advanced", 0)

	case data == panelRouteAdvPage2:
		text, markup = renderToggleSectionPage(lang, settings, "cmd.panel_title_advanced", advToggles, "advanced", 1)

	case data == panelRouteHelp:
		text, markup = renderHelpHome(lang)

	case data == panelRouteHelpLocks:
		text, markup = renderHelpPage(lang, "cmd.help_locks_text")

	case data == panelRouteHelpAdvanced:
		text, markup = renderHelpPage(lang, "cmd.help_adv_text")

	case data == panelRouteHelpMod:
		text, markup = renderHelpPage(lang, "cmd.help_mod_text")

	case data == panelRouteHelpNotes:
		text, markup = renderHelpPage(lang, "cmd.help_notes_text")

	case data == panelRouteHelpExempt:
		text, markup = renderHelpPage(lang, "cmd.help_exempt_text")

	case data == panelRouteHelpJoinGate:
		text, markup = renderHelpPage(lang, "cmd.help_joingate_text")

	case data == panelRouteHelpSetup:
		text, markup = renderHelpPage(lang, "cmd.help_setup_text")

	case data == panelRouteHelpFun:
		text, markup = renderHelpPage(lang, "cmd.help_fun_text")

	case data == panelRouteLists:
		text, markup = h.renderListsHome(ctx, lang, targetGroupID)

	case data == panelRouteListsAdmins:
		text, markup = h.renderListsAdmins(ctx, lang, targetGroupID)

	case data == panelRouteListsExempt:
		text, markup = h.renderListsExempt(ctx, lang, targetGroupID)

	case strings.HasPrefix(data, panelTogglePrefix):
		key := strings.TrimPrefix(data, panelTogglePrefix)
		toggle, section, headerKey := findToggle(key)
		if toggle == nil {
			handled = false
			return
		}

		newVal := !toggle.Get(settings)
		after, err := h.settings.UpdateSettings(ctx, targetGroupID, func(s *groupsettings.Settings) {
			toggle.Set(s, newVal)
		})
		if err != nil {
			h.log.Error("panel: toggle failed", logger.Error(err))
			toast = locale.TPlain(lang, "cmd.panel_error")
			return
		}

		_ = h.pg.WriteAuditLog(ctx, pgstore.AuditEntry{
			GroupID:  targetGroupID,
			ActorID:  actorID,
			Action:   "settings_change:" + toggle.Key,
			Reason:   fmt.Sprintf("panel toggle: %s -> %v", toggle.Key, newVal),
			Metadata: map[string]any{"field": toggle.Key, "value": newVal, "version": after.Version},
		})

		sectionName := "advanced"
		if headerKey == "cmd.panel_title_locks" {
			sectionName = "locks"
		}
		text, markup = renderToggleSectionPage(lang, after.Settings, headerKey, section, sectionName, panelTogglePage(toggle.Key))
		toast = locale.TPlain(lang, "cmd.panel_updated")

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
// /superpanel) may go untouched before it auto-closes with
// cmd.panel_idle_closed — see publishPanelEdit/schedulePanelTimeout and
// action-worker's handlePanelTimeoutTask.
const panelIdleTimeout = 2 * time.Minute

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
		Text: locale.T(lang, "cmd.panel_idle_closed"),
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
