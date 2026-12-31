package cmdhandler

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/settingsui"
	"github.com/mrjvadi/antispamV2/shared/telegramui"
)

// settingsuipanel.go wires shared/settingsui's Policy Editor component
// (plan 064) into 3 real /panel pages — Plan 020 Phase A's own remaining
// ask ("apply it to 3 pilot pages behind a flag"). Additive only: a new
// experimental section alongside the existing panel, gated behind
// SETTINGSUI_PILOT_ENABLED (default false, matching this project's
// unconditional "ships disabled by default" rule for every new-behavior
// change) — no existing panel route/page is migrated or altered.
//
// A real finding accounted for here, not guessed at: plan 020's own
// pilot-domain examples ("لینک، فلود، رسانه‌ها" — link/flood/media) predate
// Plan 019's actual models.PolicySpec design. Grep-confirmed before
// picking domains: shared/groupsettings/policymigration.go's
// BlockFieldsToPolicyKeys() — the only existing legacy-field -> PolicyKey
// mapping — has no entry for "link" or "flood" (both are numeric
// threshold settings, MaxLinksAllowed/FloodMaxMsgs+FloodWindowSecs, not
// simple enable+action+duration policies PolicySpec fits naturally). The 3
// pilot domains below are 3 real, already-existing PolicyKeys instead:
// media.photo (matches the plan's own "رسانه‌ها" example exactly),
// content.script.cyrillic, and forward.any — chosen for topic variety
// (media/content/forward) while staying inside what the current data
// model actually supports.
//
// Also grep-confirmed: groupsettings.Settings.Policies (the
// map[models.PolicyKey]models.PolicySpec field, plan 019/026) had ZERO
// production readers or writers anywhere in the repo before this file —
// this is genuinely the first real consumer.

// settingsUIPilotDomain is one pilot page's static configuration —
// everything settingsuipanel.go needs that doesn't come from live state.
type settingsUIPilotDomain struct {
	// Slug is this domain's callback-data segment AND its
	// groupsettings.Settings.Policies map key (cast to models.PolicyKey) —
	// deliberately the same string, so there's exactly one place a pilot
	// domain is named, not two that could drift.
	Slug      string
	NameKey   string // shown on the domain-list button and in the status header
	StatusKey string // e.g. "cmd.settingsui_status_media_photo" — one %s arg: the resolved action label
}

// Every groupsettings.BlockFieldsToPolicyKeys() entry, now that all 30
// have a real /panel label and toggle to migrate from — the last 6
// (media.dice/venue/game, content.story/giveaway/checklist) were
// themselves found to have zero panel exposure anywhere (the same class
// of bug as the link lock, plan 068: fully enforced by dispatcher, never
// reachable by an admin) and fixed into the legacy panel's own
// lockToggles first, which is what makes migrating them here a real
// migration rather than inventing new capability. Plan 020 Phase B's own
// instruction is "migrate gradually, page by page," not one all-at-once
// redesign — this table is exactly the mechanism that makes each
// increment a data-only change (rendering, callback routing, and
// mutation below are already fully generic over whatever domains this
// slice lists).
var settingsUIPilotDomains = []settingsUIPilotDomain{
	{Slug: "media.photo", NameKey: "cmd.settingsui_domain_media_photo", StatusKey: "cmd.settingsui_status_media_photo"},
	{Slug: "content.script.cyrillic", NameKey: "cmd.settingsui_domain_cyrillic", StatusKey: "cmd.settingsui_status_cyrillic"},
	{Slug: "forward.any", NameKey: "cmd.settingsui_domain_forward", StatusKey: "cmd.settingsui_status_forward"},
	{Slug: "content.inline_bot", NameKey: "cmd.settingsui_domain_inline", StatusKey: "cmd.settingsui_status_inline"},
	{Slug: "media.file", NameKey: "cmd.settingsui_domain_files", StatusKey: "cmd.settingsui_status_files"},
	{Slug: "service.telegram", NameKey: "cmd.settingsui_domain_tgservice", StatusKey: "cmd.settingsui_status_tgservice"},
	{Slug: "member.unknown_bot", NameKey: "cmd.settingsui_domain_botjoin", StatusKey: "cmd.settingsui_status_botjoin"},
	{Slug: "member.bot_adder", NameKey: "cmd.settingsui_domain_botadder", StatusKey: "cmd.settingsui_status_botadder"},
	{Slug: "command.public", NameKey: "cmd.settingsui_domain_pubcmd", StatusKey: "cmd.settingsui_status_pubcmd"},
	{Slug: "media.video", NameKey: "cmd.settingsui_domain_video", StatusKey: "cmd.settingsui_status_video"},
	{Slug: "media.gif", NameKey: "cmd.settingsui_domain_gif", StatusKey: "cmd.settingsui_status_gif"},
	{Slug: "media.sticker", NameKey: "cmd.settingsui_domain_sticker", StatusKey: "cmd.settingsui_status_sticker"},
	{Slug: "media.voice", NameKey: "cmd.settingsui_domain_voice", StatusKey: "cmd.settingsui_status_voice"},
	{Slug: "media.audio", NameKey: "cmd.settingsui_domain_audio", StatusKey: "cmd.settingsui_status_audio"},
	{Slug: "media.video_note", NameKey: "cmd.settingsui_domain_video_note", StatusKey: "cmd.settingsui_status_video_note"},
	{Slug: "media.poll", NameKey: "cmd.settingsui_domain_poll", StatusKey: "cmd.settingsui_status_poll"},
	{Slug: "media.contact", NameKey: "cmd.settingsui_domain_contact", StatusKey: "cmd.settingsui_status_contact"},
	{Slug: "media.location", NameKey: "cmd.settingsui_domain_location", StatusKey: "cmd.settingsui_status_location"},
	{Slug: "content.script.english", NameKey: "cmd.settingsui_domain_english", StatusKey: "cmd.settingsui_status_english"},
	{Slug: "content.script.persian", NameKey: "cmd.settingsui_domain_persian", StatusKey: "cmd.settingsui_status_persian"},
	{Slug: "content.script.zalgo", NameKey: "cmd.settingsui_domain_zalgo", StatusKey: "cmd.settingsui_status_zalgo"},
	{Slug: "content.emoji_excess", NameKey: "cmd.settingsui_domain_emoji", StatusKey: "cmd.settingsui_status_emoji"},
	{Slug: "content.mention_spam", NameKey: "cmd.settingsui_domain_mention", StatusKey: "cmd.settingsui_status_mention"},
	{Slug: "content.duplicate", NameKey: "cmd.settingsui_domain_dup_msg", StatusKey: "cmd.settingsui_status_dup_msg"},
	{Slug: "media.dice", NameKey: "cmd.settingsui_domain_dice", StatusKey: "cmd.settingsui_status_dice"},
	{Slug: "media.venue", NameKey: "cmd.settingsui_domain_venue", StatusKey: "cmd.settingsui_status_venue"},
	{Slug: "media.game", NameKey: "cmd.settingsui_domain_game", StatusKey: "cmd.settingsui_status_game"},
	{Slug: "content.story", NameKey: "cmd.settingsui_domain_story", StatusKey: "cmd.settingsui_status_story"},
	{Slug: "content.giveaway", NameKey: "cmd.settingsui_domain_giveaway", StatusKey: "cmd.settingsui_status_giveaway"},
	{Slug: "content.checklist", NameKey: "cmd.settingsui_domain_checklist", StatusKey: "cmd.settingsui_status_checklist"},
}

func findSettingsUIPilotDomain(slug string) *settingsUIPilotDomain {
	for i := range settingsUIPilotDomains {
		if settingsUIPilotDomains[i].Slug == slug {
			return &settingsUIPilotDomains[i]
		}
	}
	return nil
}

// settingsUIActionOrder/settingsUIActionLabelKeys — plan 020 §Target
// Architecture item 2's own example action row ("خاموش/اخطار/حذف/سکوت/
// اخراج/مسدود"), matching models.PolicyAction's full 6 non-Notify values
// in that exact order. PolicyActionNotify is deliberately excluded from
// this pilot's action row — it has no natural one-word button label
// distinct from Off in this project's existing vocabulary and isn't one
// of plan 020's own named examples.
var settingsUIActionOrder = []models.PolicyAction{
	models.PolicyActionOff,
	models.PolicyActionWarn,
	models.PolicyActionDeleteOnly,
	models.PolicyActionMute,
	models.PolicyActionKick,
	models.PolicyActionBan,
}

var settingsUIActionLabelKeys = map[models.PolicyAction]string{
	models.PolicyActionOff:        "cmd.settingsui_action_off",
	models.PolicyActionWarn:       "cmd.settingsui_action_warn",
	models.PolicyActionDeleteOnly: "cmd.settingsui_action_delete",
	models.PolicyActionMute:       "cmd.settingsui_action_mute",
	models.PolicyActionKick:       "cmd.settingsui_action_kick",
	models.PolicyActionBan:        "cmd.settingsui_action_ban",
}

// settingsUIDurationPresets — plan 020 §Target Architecture item 2's own
// example chip list ("۱ساعت/۱روز/۷روز/۳۰روز/∞").
var settingsUIDurationPresets = []settingsui.DurationPreset{
	{LabelKey: "cmd.settingsui_dur_1h", Seconds: 3600},
	{LabelKey: "cmd.settingsui_dur_1d", Seconds: 86400},
	{LabelKey: "cmd.settingsui_dur_7d", Seconds: 604800},
	{LabelKey: "cmd.settingsui_dur_30d", Seconds: 2592000},
	{LabelKey: "cmd.settingsui_dur_forever", Seconds: 0},
}

// settingsUIHomePageSize matches panelTogglePageSize — same "keep an
// inline keyboard readable on a phone" reasoning, now that Phase B grew
// this list from 3 pilot domains to 24.
const settingsUIHomePageSize = 9

// settingsUIHomeRoute builds the paginated home list's own callback data
// — "set:home" for page 0 (preserves the pre-Phase-B literal every
// existing entry point already sends) and "set:home:<n>" for any other
// page.
func settingsUIHomeRoute(page int) string {
	if page <= 0 {
		return "set:home"
	}
	return "set:home:" + strconv.Itoa(page)
}

// renderSettingsUIPilotHome lists every migrated domain — plan 020's own
// "list -> detail" pattern (§Target Architecture item 3), paginated the
// same way the legacy panel's own toggle sections are (see
// panelTogglePageSize/renderToggleSectionPage) now that this list is no
// longer small enough for one page.
func renderSettingsUIPilotHome(lang locale.Lang, page int) (text, markup string) {
	if page < 0 {
		page = 0
	}
	pageCount := (len(settingsUIPilotDomains) + settingsUIHomePageSize - 1) / settingsUIHomePageSize
	if page >= pageCount {
		page = pageCount - 1
	}
	start := page * settingsUIHomePageSize
	end := start + settingsUIHomePageSize
	if end > len(settingsUIPilotDomains) {
		end = len(settingsUIPilotDomains)
	}

	rows := make([][]inlineButton, 0, end-start+2)
	for _, d := range settingsUIPilotDomains[start:end] {
		rows = append(rows, []inlineButton{{
			Text:         locale.TPlain(lang, d.NameKey),
			CallbackData: "set:" + d.Slug + ":" + "open",
		}})
	}

	back := inlineButton{Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: panelRouteHome, Style: navButtonStyle("back"), IconCustomEmojiID: navButtonIconCustomEmojiID("back")}
	if pageCount > 1 {
		navigation := make([]inlineButton, 0, 2)
		if page > 0 {
			navigation = append(navigation, inlineButton{Text: locale.TPlain(lang, "cmd.panel_previous_page"), CallbackData: settingsUIHomeRoute(page - 1), Style: navButtonStyle("prev_page"), IconCustomEmojiID: navButtonIconCustomEmojiID("prev_page")})
		}
		if page+1 < pageCount {
			navigation = append(navigation, inlineButton{Text: locale.TPlain(lang, "cmd.panel_next_page"), CallbackData: settingsUIHomeRoute(page + 1), Style: navButtonStyle("next_page"), IconCustomEmojiID: navButtonIconCustomEmojiID("next_page")})
		}
		if len(navigation) == 1 {
			rows = append(rows, []inlineButton{back, navigation[0]})
		} else {
			rows = append(rows, navigation, []inlineButton{back})
		}
	} else {
		rows = append(rows, []inlineButton{back})
	}
	return locale.T(lang, "cmd.settingsui_pilot_home_header"), marshalKeyboard(rows)
}

// policySpecFor reads settings.Policies[slug], defaulting to
// PolicyActionOff (not the zero value's empty PolicyAction, which would
// highlight no action button at all) when the group has never configured
// this domain — a sensible default for the UI to show, not a change to
// what's actually stored.
func policySpecFor(settings pgstoreSettingsPolicies, slug string) models.PolicySpec {
	if spec, ok := settings[models.PolicyKey(slug)]; ok {
		return spec
	}
	return models.PolicySpec{Action: models.PolicyActionOff}
}

// pgstoreSettingsPolicies names groupsettings.Settings.Policies' own map
// type locally so this file's helpers read clearly — not a new type, an
// alias.
type pgstoreSettingsPolicies = map[models.PolicyKey]models.PolicySpec

// renderSettingsUIDomain builds one pilot domain's Policy Editor screen —
// the actual shared/settingsui.BuildPolicyEditorScreen call site.
func renderSettingsUIDomain(lang locale.Lang, d settingsUIPilotDomain, spec models.PolicySpec) (text, markup string, err error) {
	actionLabelText := locale.TPlain(lang, settingsUIActionLabelKeys[spec.Action])
	safeAction, safeErr := telegramui.NewSafePlainText(actionLabelText)
	if safeErr != nil {
		// Empty action label text (should not happen — every
		// PolicyAction in settingsUIActionOrder has a catalog entry) —
		// fall back to a placeholder rather than fail the whole render.
		safeAction, _ = telegramui.NewSafePlainText("?")
	}

	screen, buildErr := settingsui.BuildPolicyEditorScreen(settingsui.PolicyEditorInput{
		CallbackDomain:   d.Slug,
		StatusHeaderKey:  d.StatusKey,
		StatusHeaderArgs: map[string]telegramui.SafeValue{"action": safeAction},
		Spec:             spec,
		AvailableActions: settingsUIActionOrder,
		ActionLabelKeys:  settingsUIActionLabelKeys,
		DurationPresets:  settingsUIDurationPresets,
		ExceptionCount:   len(spec.Exceptions.Users) + len(spec.Exceptions.Channels) + len(spec.Exceptions.Domains),
	})
	if buildErr != nil {
		return "", "", buildErr
	}

	resolve := policyEditorResolver(lang)
	body, err := telegramui.RenderBody(screen.BodyNodes, resolve)
	if err != nil {
		return "", "", err
	}
	var rows [][]inlineButton
	if screen.Keyboard != nil {
		rendered, err := telegramui.RenderKeyboard(*screen.Keyboard, resolve)
		if err != nil {
			return "", "", err
		}
		rows = convertRenderedKeyboard(rendered)
	}
	return body, marshalKeyboard(rows), nil
}

// convertRenderedKeyboard adapts telegramui.RenderKeyboard's generic
// [][]map[string]string output to this project's own inlineButton type,
// the shape marshalKeyboard (and every existing panel page) expects —
// the seam between Plan 013's typed renderer and this project's
// pre-existing, simpler panel button representation.
func convertRenderedKeyboard(rendered [][]map[string]string) [][]inlineButton {
	rows := make([][]inlineButton, len(rendered))
	for i, row := range rendered {
		out := make([]inlineButton, len(row))
		for j, m := range row {
			out[j] = inlineButton{
				Text:         m["text"],
				CallbackData: m["callback_data"],
				URL:          m["url"],
			}
		}
		rows[i] = out
	}
	return rows
}

// handleSettingsUICallback dispatches every "set:<domain>:<op>[:<arg>]"
// callback — shared/settingsui.BuildPolicyEditorScreen's own callback
// namespace (plan 064 §Events). Routed here from renderPanelRoute's own
// switch (this file's data == / HasPrefix cases), reusing
// handlePanelCallback's existing permission-check/edit-publish/toast
// plumbing rather than a parallel dispatch mechanism.
func (h *Handler) handleSettingsUICallback(ctx context.Context, lang locale.Lang, targetGroupID, actorID int64, data string) (text, markup, toast string) {
	rest := strings.TrimPrefix(data, "set:")
	parts := strings.SplitN(rest, ":", 3)
	if len(parts) < 2 {
		return "", "", locale.TPlain(lang, "cmd.panel_error")
	}
	slug, op := parts[0], parts[1]
	arg := ""
	if len(parts) == 3 {
		arg = parts[2]
	}

	d := findSettingsUIPilotDomain(slug)
	if d == nil {
		return "", "", locale.TPlain(lang, "cmd.panel_error")
	}

	switch op {
	case "open", "back":
		snap, err := h.settings.Get(ctx, targetGroupID)
		if err != nil {
			return "", "", locale.TPlain(lang, "cmd.panel_error")
		}
		text, markup, err = renderSettingsUIDomain(lang, *d, policySpecFor(snap.Settings.Policies, d.Slug))
		if err != nil {
			h.log.Error("settingsui: render failed", logger.Error(err))
			return "", "", locale.TPlain(lang, "cmd.panel_error")
		}
		return text, markup, ""

	case "home":
		text, markup = renderSettingsUIPilotHome(lang, 0)
		return text, markup, ""
	case "help":
		return locale.T(lang, "cmd.settingsui_help_text"), marshalKeyboard([][]inlineButton{
			{{Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: "set:" + d.Slug + ":open"}},
		}), ""

	case "action":
		action := models.PolicyAction(arg)
		if _, ok := settingsUIActionLabelKeys[action]; !ok {
			return "", "", locale.TPlain(lang, "cmd.panel_error")
		}
		return h.mutateSettingsUIPolicy(ctx, lang, targetGroupID, actorID, *d, func(spec *models.PolicySpec) {
			spec.Action = action
			spec.Enabled = action != models.PolicyActionOff
		})

	case "duration":
		secs, parseErr := strconv.ParseInt(arg, 10, 64)
		if parseErr != nil {
			return "", "", locale.TPlain(lang, "cmd.panel_error")
		}
		return h.mutateSettingsUIPolicy(ctx, lang, targetGroupID, actorID, *d, func(spec *models.PolicySpec) {
			spec.Duration = secs
		})

	case "toggle_delete":
		return h.mutateSettingsUIPolicy(ctx, lang, targetGroupID, actorID, *d, func(spec *models.PolicySpec) {
			spec.Delete = !spec.Delete
		})

	case "toggle_notify":
		return h.mutateSettingsUIPolicy(ctx, lang, targetGroupID, actorID, *d, func(spec *models.PolicySpec) {
			spec.Notify = !spec.Notify
		})

	case "exceptions":
		// Not built this pass — see plan's own Scope boundaries. A minimal,
		// honest placeholder rather than a dead/broken button.
		return locale.T(lang, "cmd.settingsui_exceptions_placeholder"), marshalKeyboard([][]inlineButton{
			{{Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: "set:" + d.Slug + ":open"}},
		}), ""

	default:
		return "", "", locale.TPlain(lang, "cmd.panel_error")
	}
}

// mutateSettingsUIPolicy is the shared read-mutate-write-audit path every
// PolicySpec-changing op above uses — mirrors applyLifetimePreset's own
// established shape (panellifetime.go, plan 059) exactly.
func (h *Handler) mutateSettingsUIPolicy(ctx context.Context, lang locale.Lang, targetGroupID, actorID int64, d settingsUIPilotDomain, mutate func(*models.PolicySpec)) (text, markup, toast string) {
	var newSpec models.PolicySpec
	after, err := h.settings.UpdateSettings(ctx, targetGroupID, func(s *groupsettings.Settings) {
		spec := policySpecFor(s.Policies, d.Slug)
		mutate(&spec)
		if s.Policies == nil {
			s.Policies = map[models.PolicyKey]models.PolicySpec{}
		}
		s.Policies[models.PolicyKey(d.Slug)] = spec
		newSpec = spec
	})
	if err != nil {
		h.log.Error("settingsui: policy update failed", logger.Error(err), logger.String("domain", d.Slug))
		return "", "", locale.TPlain(lang, "cmd.panel_error")
	}

	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID:  targetGroupID,
		ActorID:  actorID,
		Action:   "settings_change:policy:" + d.Slug,
		Reason:   fmt.Sprintf("panel (settingsui pilot): %s -> action=%s duration=%d delete=%v notify=%v", d.Slug, newSpec.Action, newSpec.Duration, newSpec.Delete, newSpec.Notify),
		Metadata: map[string]any{"policy_key": d.Slug, "action": string(newSpec.Action), "duration": newSpec.Duration, "delete": newSpec.Delete, "notify": newSpec.Notify, "version": after.Version},
	}); err != nil {
		return "", "", auditFailureText(lang)
	}

	text, markup, renderErr := renderSettingsUIDomain(lang, d, newSpec)
	if renderErr != nil {
		h.log.Error("settingsui: render after update failed", logger.Error(renderErr))
		return "", "", locale.TPlain(lang, "cmd.panel_error")
	}
	return text, markup, ""
}
