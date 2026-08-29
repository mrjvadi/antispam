package cmdhandler

import (
	"context"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/enumwords"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// panellockmode.go is the "…and then what?" step of /panel.
//
// 2026-08-22 user request: turning a lock on from the panel should ask what
// the lock does, not silently pick. Tapping a lock now opens a small menu —
// پاک کردن / اخطار / سکوت / مسدود — and the choice is written as that
// feature's PolicySpec, the same record the typed form ("قفل لینک سکوت")
// writes. Panel and text command are two doors into one setting.
//
// Only locks with a policy-driven enforcement path get the menu, i.e. the
// ones in toggleKeyToPolicyKey. A service-message lock like tgservice has
// nothing to decide — the message is a Telegram notification with no sender
// to punish — so those keep the plain on/off behaviour they have today.
// That is the distinction the user drew: "بجز چیزایی که همیشه باید پاک بشن
// مثل سرویس تلگرام".

// panelLockModePrefix routes the menu. "pnl:md:<toggleKey>" opens it;
// "pnl:md:<toggleKey>:<mode>" applies a choice.
const panelLockModePrefix = "pnl:md:"

// panelLockModeOrder is the order the buttons appear in — least severe
// first, so the most destructive option is never the one under the thumb
// by accident.
var panelLockModeOrder = []string{"delete", "warn", "mute", "ban"}

// sectionRouting maps a section's header key to the page-route name it
// paginates under and the route its Back button returns to.
//
// Derived from the header rather than hardcoded per call site: three
// separate places re-render "the section this toggle belongs to" after a
// press, and before the locks page grew sub-sections they each carried
// their own two-line if/else that only knew "locks" and "advanced". A text
// lock toggled from «قفل متن» would have re-rendered as the advanced
// section — wrong list, wrong Back button.
func sectionRouting(headerKey string) (sectionName, backRoute string) {
	switch headerKey {
	case "cmd.panel_title_locks":
		return "locks", ""
	case "cmd.panel_title_text_locks":
		return "textlocks", panelRouteLocks
	case "cmd.panel_title_service_locks":
		return "servicelocks", panelRouteLocks
	case "cmd.panel_title_forward_locks":
		return "fwdlocks", panelRouteLocks
	case "cmd.panel_title_media_locks":
		return "medialocks", panelRouteLocks
	default:
		return "advanced", ""
	}
}

// lockSupportsMode reports whether this toggle has an action to choose at
// all.
func lockSupportsMode(key string) bool {
	_, ok := toggleKeyToPolicyKey[key]
	return ok
}

// currentLockMode reports the mode a lock is currently set to. A lock with
// no PolicySpec — or one whose spec is disabled — reads as plain delete,
// which is exactly what it does.
func currentLockMode(settings groupsettings.Settings, key string) string {
	policyKey, ok := toggleKeyToPolicyKey[key]
	if !ok {
		return "delete"
	}
	spec, ok := settings.Policies[policyKey]
	if !ok || !spec.Enabled {
		return "delete"
	}
	for mode, action := range lockModeAction {
		if action == spec.Action {
			return mode
		}
	}
	return "delete"
}

// lockModeRow builds the one extra keyboard row that appears directly
// under a just-enabled lock: پاک کردن / اخطار / سکوت / مسدود, with a check
// mark on whichever is currently in force.
//
// A single row, not a screen. The 2026-08-22 correction was specifically
// that tapping a lock must not navigate anywhere — the admin stays in the
// list they were already looking at and the choice appears beneath the
// button they just pressed.
//
// Order runs least severe to most, so "مسدود" is never the option that
// lands under a thumb aiming for the lock above it.
func lockModeRow(lang locale.Lang, settings groupsettings.Settings, key string) []inlineButton {
	active := currentLockMode(settings, key)
	row := make([]inlineButton, 0, len(panelLockModeOrder))
	for _, mode := range panelLockModeOrder {
		label, _ := enumwords.DisplayWord("lock_mode", string(lang), mode)
		if label == "" {
			label = mode
		}
		if mode == active {
			// These behave as a radio group, not as toggles, so the check
			// mark is the only state each button carries.
			label = "✅ " + label
		}
		row = append(row, inlineButton{
			Text:         label,
			CallbackData: panelLockModePrefix + key + ":" + mode,
		})
	}
	return row
}

// applyLockMode writes the chosen action as this feature's PolicySpec.
//
// Delete is always true regardless of the choice: a lock that leaves the
// offending message in place is not a lock. The mode decides what happens
// to the sender on top of that.
func (h *Handler) applyLockMode(ctx context.Context, targetGroupID, actorID int64, toggle *panelToggle, mode string) (*groupsettings.Snapshot, error) {
	policyKey := toggleKeyToPolicyKey[toggle.Key]
	action := lockModeAction[mode]

	after, err := h.settings.UpdateSettings(ctx, targetGroupID, func(s *groupsettings.Settings) {
		toggle.Set(s, true)
		if s.Policies == nil {
			s.Policies = map[models.PolicyKey]models.PolicySpec{}
		}
		spec := s.Policies[policyKey]
		spec.Enabled = true
		spec.Delete = true
		spec.Action = action
		if action == models.PolicyActionMute && spec.Duration == 0 {
			spec.Duration = defaultLockModeMuteSeconds
		}
		s.Policies[policyKey] = spec
	})
	if err != nil {
		return after, err
	}

	_ = h.pg.WriteAuditLog(ctx, pgstore.AuditEntry{
		GroupID: targetGroupID, ActorID: actorID,
		Action: "settings_change:" + toggle.Key,
		Reason: "panel lock mode: " + toggle.Key + " -> " + mode,
		Metadata: map[string]any{
			"field": toggle.Key, "policy_key": string(policyKey),
			"mode": mode, "version": after.Version, "source": "panel",
		},
	})
	return after, nil
}

// handleLockModeRoute applies a choice from the inline action row and
// re-renders the same section page with that lock still expanded, so the
// check mark visibly moves and the admin never leaves the list.
func (h *Handler) handleLockModeRoute(ctx context.Context, lang locale.Lang, targetGroupID, actorID int64, data string) (text, markup, toast string, handled bool) {
	rest := strings.TrimPrefix(data, panelLockModePrefix)
	i := strings.LastIndex(rest, ":")
	if i < 0 {
		return "", "", "", false
	}
	key, mode := rest[:i], rest[i+1:]

	toggle, section, headerKey := findToggle(key)
	if toggle == nil || !lockSupportsMode(key) {
		return "", "", "", false
	}
	if _, ok := lockModeAction[mode]; !ok {
		return "", "", "", false
	}

	after, err := h.applyLockMode(ctx, targetGroupID, actorID, toggle, mode)
	if err != nil {
		h.log.Error("panel: lock mode update failed", logger.Error(err),
			logger.Int64("group_id", targetGroupID), logger.String("key", key))
		return "", "", locale.TPlain(lang, "cmd.panel_error"), true
	}

	sectionName, backRoute := sectionRouting(headerKey)
	modeLabel, _ := enumwords.DisplayWord("lock_mode", string(lang), mode)
	ordered := h.sectionToggles(ctx, targetGroupID, section)
	text, markup = h.renderSectionAfterChange(ctx, lang, targetGroupID, after.Settings,
		headerKey, ordered, sectionName, backRoute, toggleSectionPageOf(ordered, key), key)
	return text, markup, locale.TPlain(lang, "cmd.panel_lock_mode_set", toggle.Label(lang), modeLabel), true
}

// renderLocksPage draws the locks section with its two category entries
// underneath — «قفل متن» and «سرویس تلگرام» (2026-08-22 user request).
//
// Both are categories rather than switches. Pressing «سرویس تلگرام» used to
// toggle every Telegram service notification at once; it now opens the list
// so an admin can say which ones they mean. The text locks moved behind
// their own entry for the opposite reason: there are fourteen of them, and
// they were buried among media types nobody scrolling for "block Cyrillic"
// wants to read past.
func (h *Handler) renderLocksPage(ctx context.Context, lang locale.Lang, groupID int64, settings groupsettings.Settings, page int, expandedKey string) (text, markup string) {
	entries := [][]inlineButton{
		{
			{Text: locale.TPlain(lang, "cmd.panel_entry_forward_locks"), CallbackData: panelRouteForwardLocks},
			{Text: locale.TPlain(lang, "cmd.panel_entry_media_locks"), CallbackData: panelRouteMediaLocks},
		},
		{
			{Text: locale.TPlain(lang, "cmd.panel_entry_text_locks"), CallbackData: panelRouteTextLocks},
			{Text: locale.TPlain(lang, "cmd.panel_entry_service_locks"), CallbackData: panelRouteServiceLocks},
		},
	}
	return renderToggleSectionPageWith(lang, settings, "cmd.panel_title_locks",
		h.sectionToggles(ctx, groupID, lockToggles), "locks", page, expandedKey, "", entries)
}

// renderForwardLocksPage draws «فوروارد»'s dedicated sub-page (2026-08-29
// user request): «همه»/«از کانال»/«از کاربر» together, with a dynamic
// header hint when «همه» is on — "وقتی روی همه بزنیم دیگه پایینی‌ها عملا
// کارایی نداره" (rules.ForwardedRule.Evaluate already makes «همه» win
// outright over the other two; this just makes that fact visible instead
// of leaving an admin to configure two locks that silently do nothing).
func (h *Handler) renderForwardLocksPage(ctx context.Context, lang locale.Lang, groupID int64, settings groupsettings.Settings, expandedKey string) (text, markup string) {
	headerKey := "cmd.panel_title_forward_locks"
	if settings.BlockForwarded {
		headerKey = "cmd.panel_title_forward_locks_all_active"
	}
	return renderToggleSectionPageWith(lang, settings, headerKey,
		h.sectionToggles(ctx, groupID, forwardLockToggles), "fwdlocks", 0, expandedKey, panelRouteLocks, nil)
}

// renderSectionAfterChange re-renders whichever section a toggle belongs to.
//
// The locks page needs its category entries redrawn with it; every other
// section is a plain list. Centralised so the three post-change render
// paths cannot drift apart on which extras a section carries.
func (h *Handler) renderSectionAfterChange(ctx context.Context, lang locale.Lang, groupID int64, settings groupsettings.Settings, headerKey string, ordered []panelToggle, sectionName, backRoute string, page int, expandedKey string) (text, markup string) {
	if sectionName == "locks" {
		return h.renderLocksPage(ctx, lang, groupID, settings, page, expandedKey)
	}
	// «فوروارد» (2026-08-29) needs the same dynamic-header treatment as
	// «locks» itself — see renderForwardLocksPage's own doc comment.
	if sectionName == "fwdlocks" {
		return h.renderForwardLocksPage(ctx, lang, groupID, settings, expandedKey)
	}
	// «تنظیمات پیشرفته» (2026-08-29 redesign) has its own live-status-header
	// + spec-grid renderer (paneladvanced.go) instead of the generic
	// paginated toggle list every other section still uses — a toggle
	// press inside it must re-render through that same renderer, or the
	// admin would see the old flat list snap back the moment they touch
	// anything.
	if sectionName == "advanced" {
		return h.renderAdvancedHome(ctx, lang, groupID, settings)
	}
	return renderToggleSectionPageWith(lang, settings, headerKey, ordered, sectionName, page, expandedKey, backRoute, nil)
}
