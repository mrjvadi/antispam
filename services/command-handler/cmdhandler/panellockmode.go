package cmdhandler

import (
	"context"
	"fmt"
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
// under a lock: پاک کردن / اخطار / سکوت / مسدود, with a check mark on
// whichever is currently in force.
//
// A single row, not a screen — tapping a lock must not navigate anywhere;
// the admin stays on the list they were already looking at and the choice
// appears beneath the row they just pressed.
//
// prefix is which route an apply-press reports back through: every caller
// today either hangs this row under a lock's own toggle-section page
// (panelLockModePrefix, "pnl:md:") or under سخت‌گیرانه's combined list
// (panelStrictModePrefix, "pnl:strict:md:") — see renderStrictModeSection.
// The two must stay distinct because handleLockModeRoute re-renders
// whichever section OWNS the lock, which is the wrong screen to land back
// on from سخت‌گیرانه.
//
// Order runs least severe to most, so "مسدود" is never the option that
// lands under a thumb aiming for the lock above it.
func lockModeRow(lang locale.Lang, settings groupsettings.Settings, key, prefix string) []inlineButton {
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
			CallbackData: prefix + key + ":" + mode,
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
		// The panel's mode row (پاک کردن/اخطار/سکوت/مسدود) has no input for
		// a custom duration — only the typed grammar's own "قفل لینک سکوت
		// 30" (plan 090) does — so a panel tap always keeps whatever
		// duration this policy already had, or defaultLockModeMuteSeconds
		// the first time a lock is put into mute mode.
		if action == models.PolicyActionMute && spec.Duration == 0 {
			spec.Duration = defaultLockModeMuteSeconds
		}
		s.Policies[policyKey] = spec
	})
	if err != nil {
		return after, err
	}

	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID: targetGroupID, ActorID: actorID,
		Action: "settings_change:" + toggle.Key,
		Reason: "panel lock mode: " + toggle.Key + " -> " + mode,
		Metadata: map[string]any{
			"field": toggle.Key, "policy_key": string(policyKey),
			"mode": mode, "version": after.Version, "source": "panel",
		},
	}); err != nil {
		return after, err
	}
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

// strictSelectedButtonStyle/strictSelectedIconCustomEmojiID mark سخت‌گیرانه's
// own currently-expanded row (2026-09-03 user request: "وقتی یه دکمه رو
// می‌زنیم آبی بشه تا بفهمم کدومه" — when a lock's row is tapped, color it
// so it's visibly the one whose action row is open below it).
//
// Sourced from the emoji registry ("strict_selected", config/locale/
// emoji.yaml) exactly like every other button color in this package
// (toggleButtonStyle/navButtonStyle) — never hardcoded — so an operator
// can retint it with no code change. "primary" is the value registered
// for it: Bot API 9.4's Style field only accepts "primary"/"success"/
// "danger" (see inlineButton.Style's own doc comment), "success" already
// means "this toggle is on" (toggle_on) and "danger" already means "this
// is a destructive nav control" (back/close/prev/next) everywhere else in
// this package, so "primary" — Telegram's own accent-blue rendering,
// which is exactly the "blue" the user asked for — is the one remaining
// value that doesn't collide with an existing meaning.
func strictSelectedButtonStyle() string {
	return locale.ButtonStyle("strict_selected")
}

func strictSelectedIconCustomEmojiID() string {
	id, ok := locale.PremiumEmojiID("strict_selected")
	if !ok {
		return ""
	}
	return id
}

// lockModeDurationSteps is the fixed ladder a mute lock's duration cycles
// through via panelStrictDurationPrefix's ◀ / ▶ buttons — this project's
// inline-keyboard panel has no free-form numeric input flow at all (see
// panellifetime.go's own doc comment), so, exactly like lifetimePresets,
// "adjustable" means "steps through a fixed, sane list" rather than typed
// entry. Every value sits inside [MinActionDurationSecs,
// MaxActionDurationSecs] (models.ValidateDuration), so a press here can
// never produce a duration action-worker would reject.
var lockModeDurationSteps = []int64{
	60,         // 1m
	5 * 60,     // 5m
	15 * 60,    // 15m
	30 * 60,    // 30m
	3600,       // 1h — defaultLockModeMuteSeconds
	3 * 3600,   // 3h
	6 * 3600,   // 6h
	12 * 3600,  // 12h
	86400,      // 1d
	3 * 86400,  // 3d
	7 * 86400,  // 7d
	30 * 86400, // 30d
}

// nearestDurationStepIndex finds the step closest to seconds, so a
// duration set outside this fixed ladder — e.g. a custom value from the
// typed grammar's "قفل لینک سکوت 90" (plan 090), which takes any duration,
// not just these steps — still gives ◀/▶ a sensible starting point to
// move from, instead of snapping to one end.
func nearestDurationStepIndex(seconds int64) int {
	best := 0
	var bestDiff int64 = -1
	for i, s := range lockModeDurationSteps {
		diff := s - seconds
		if diff < 0 {
			diff = -diff
		}
		if bestDiff == -1 || diff < bestDiff {
			bestDiff = diff
			best = i
		}
	}
	return best
}

// stepDuration moves current one entry up ("inc") or down ("dec") the
// ladder, clamped at either end — pressing ▶ on the last step or ◀ on the
// first is a harmless no-op re-render, the same "clamp, don't error"
// convention renderStrictModeSection's own page bounds already use.
func stepDuration(current int64, dir string) int64 {
	if current <= 0 {
		current = defaultLockModeMuteSeconds
	}
	idx := nearestDurationStepIndex(current)
	switch dir {
	case "inc":
		if idx < len(lockModeDurationSteps)-1 {
			idx++
		}
	case "dec":
		if idx > 0 {
			idx--
		}
	}
	return lockModeDurationSteps[idx]
}

// currentLockModeDuration reads a lock's configured mute duration, or
// defaultLockModeMuteSeconds when it has never been set — the exact same
// fallback applyLockMode itself writes the first time a lock enters mute
// mode, so the stepper's starting display always matches what's actually
// in force.
func currentLockModeDuration(settings groupsettings.Settings, key string) int64 {
	policyKey, ok := toggleKeyToPolicyKey[key]
	if !ok {
		return defaultLockModeMuteSeconds
	}
	spec, ok := settings.Policies[policyKey]
	if !ok || spec.Duration <= 0 {
		return defaultLockModeMuteSeconds
	}
	return spec.Duration
}

// lockModeDurationRow builds the ◀ <duration> ▶ row that appears directly
// under lockModeRow once a lock's mode is مسکوت (mute) — the only one of
// the four modes with a real duration concept (delete/warn/ban don't have
// one). The middle button deliberately reuses panelStrictOpenPrefix+key —
// the same route that opened this lock's row in the first place — rather
// than a dedicated no-op route: tapping it just re-renders the screen
// exactly as it already is, which is the correct behavior for a display-
// only middle button with no separate action of its own.
func lockModeDurationRow(lang locale.Lang, settings groupsettings.Settings, key string) []inlineButton {
	current := currentLockModeDuration(settings, key)
	return []inlineButton{
		{Text: "◀", CallbackData: panelStrictDurationPrefix + key + ":dec"},
		{Text: humanDuration(lang, int(current)), CallbackData: panelStrictOpenPrefix + key},
		{Text: "▶", CallbackData: panelStrictDurationPrefix + key + ":inc"},
	}
}

// applyLockModeDuration steps a lock's PolicySpec.Duration and reports
// whether it actually changed anything. applied is false when the policy
// isn't currently in mute mode at all — a stale ◀/▶ press from a screen
// rendered before the mode was switched away from mute, since the row
// itself only ever renders while the mode is mute — so
// handleStrictDurationRoute can reject it the same way a malformed or
// unknown callback is rejected elsewhere in this file, rather than
// silently writing a Duration nothing will read as a duration.
func (h *Handler) applyLockModeDuration(ctx context.Context, targetGroupID, actorID int64, toggle *panelToggle, dir string) (after *groupsettings.Snapshot, applied bool, err error) {
	policyKey := toggleKeyToPolicyKey[toggle.Key]
	var newDuration int64

	after, err = h.settings.UpdateSettings(ctx, targetGroupID, func(s *groupsettings.Settings) {
		if s.Policies == nil {
			return
		}
		spec, ok := s.Policies[policyKey]
		if !ok || !spec.Enabled || spec.Action != models.PolicyActionMute {
			return
		}
		newDuration = stepDuration(spec.Duration, dir)
		spec.Duration = newDuration
		s.Policies[policyKey] = spec
		applied = true
	})
	if err != nil || !applied {
		return after, applied, err
	}

	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID: targetGroupID, ActorID: actorID,
		Action: "settings_change:" + toggle.Key,
		Reason: "panel strict mode duration: " + toggle.Key + " -> " + dir,
		Metadata: map[string]any{
			"field": toggle.Key, "policy_key": string(policyKey),
			"duration_seconds": newDuration, "version": after.Version, "source": "panel",
		},
	}); err != nil {
		return after, applied, err
	}
	return after, applied, nil
}

// handleStrictDurationRoute applies a ◀/▶ press from سخت‌گیرانه's mute-
// duration stepper, re-rendering سخت‌گیرانه itself with the lock still
// expanded — same shape as handleStrictModeRoute.
func (h *Handler) handleStrictDurationRoute(ctx context.Context, lang locale.Lang, targetGroupID, actorID int64, data string) (text, markup, toast string, handled bool) {
	rest := strings.TrimPrefix(data, panelStrictDurationPrefix)
	i := strings.LastIndex(rest, ":")
	if i < 0 {
		return "", "", "", false
	}
	key, dir := rest[:i], rest[i+1:]
	if dir != "inc" && dir != "dec" {
		return "", "", "", false
	}

	toggle, _, _ := findToggle(key)
	if toggle == nil || !lockSupportsMode(key) {
		return "", "", "", false
	}

	after, applied, err := h.applyLockModeDuration(ctx, targetGroupID, actorID, toggle, dir)
	if err != nil {
		h.log.Error("panel: strict mode duration update failed", logger.Error(err),
			logger.Int64("group_id", targetGroupID), logger.String("key", key))
		return "", "", locale.TPlain(lang, "cmd.panel_error"), true
	}
	if !applied {
		// The lock's mode moved away from mute between this button being
		// rendered and pressed — reject rather than silently write a
		// duration nothing will read as one.
		return "", "", "", false
	}

	newDuration := currentLockModeDuration(after.Settings, key)
	locks := h.strictModeLocks(ctx)
	text, markup = h.renderStrictModeSection(ctx, lang, targetGroupID, after.Settings, toggleSectionPageOf(locks, key), key)
	return text, markup, locale.TPlain(lang, "cmd.panel_strict_duration_set", toggle.Label(lang), humanDuration(lang, int(newDuration))), true
}

// panelStrictLockTables lists the toggle tables سخت‌گیرانه (Strict Mode)
// combines, in the fixed order the user asked for. serviceLockToggles is
// excluded on purpose — see lockSupportsMode's own doc comment: a
// Telegram-generated notice has no sender to warn, mute or ban.
var panelStrictLockTables = [][]panelToggle{lockToggles, forwardLockToggles, mediaLockToggles, textLockToggles}

// strictModeLocks builds the one combined, ordered list سخت‌گیرانه shows:
// every mode-capable lock across قفل‌ها/فوروارد/مدیا/قفل متن, in that
// order — same combining shape as panel.go's allHelpableLocks(), minus
// serviceLockToggles, and filtered through visibleToggles (2026-09-03) so
// a fleet-disabled capability's lock still vanishes from this screen too.
// The lockSupportsMode filter is defensive, not load-bearing today —
// every entry in these four tables already has a toggleKeyToPolicyKey
// mapping — but keeps this screen honest if a future toggle is added to
// one of them without an enforcement path to back a mode.
func (h *Handler) strictModeLocks(ctx context.Context) []panelToggle {
	out := make([]panelToggle, 0, 64)
	for _, table := range panelStrictLockTables {
		for _, t := range h.visibleToggles(ctx, table) {
			if lockSupportsMode(t.Key) {
				out = append(out, t)
			}
		}
	}
	return out
}

// panelStrictPageRoute is panelPageRoute's sibling for سخت‌گیرانه's own
// pagination — page 0 keeps the fixed panelRouteStrict route so the
// Advanced Settings entry point and every existing deep link still
// resolve, same reasoning as panelPageRoute.
func panelStrictPageRoute(page int) string {
	if page <= 0 {
		return panelRouteStrict
	}
	return fmt.Sprintf("%s%d", panelStrictPagePrefix, page)
}

// renderStrictModeSection is سخت‌گیرانه — the 2026-09-03 relocation of the
// per-lock action picker. Turning a mode-capable lock ON used to
// auto-expand its اخطار/سکوت/مسدود row directly under the button just
// pressed, on the lock's own Locks/Forward/Media/Text page (see this
// file's earlier history and panel.go's renderToggleSectionPageWith). The
// user asked for DigiAnti's shape instead — one combined screen listing
// every mode-capable lock with its current action, where tapping a lock
// expands that same four-button row in place, relocated to live here
// instead of under the toggle itself. The lock's own on/off switch is
// UNCHANGED and still lives on its original sub-page — this screen never
// toggles anything, only the ACTION a lock already turned on takes.
//
// expandedKey, when it names a lock on this page, inserts lockModeRow
// directly underneath that lock's row — the same expand-in-place mechanic
// renderToggleSectionPageWith used to provide, reusing lockModeRow
// verbatim except for which prefix its buttons report back through (see
// panelStrictModePrefix's own doc comment for why that must differ from
// panelLockModePrefix).
func (h *Handler) renderStrictModeSection(ctx context.Context, lang locale.Lang, groupID int64, settings groupsettings.Settings, page int, expandedKey string) (text, markup string) {
	locks := h.strictModeLocks(ctx)

	if page < 0 {
		page = 0
	}
	pageCount := (len(locks) + panelTogglePageSize - 1) / panelTogglePageSize
	if pageCount == 0 {
		pageCount = 1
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
		expandHere := false
		for j := i; j < i+2 && j < end; j++ {
			t := locks[j]
			modeLabel, _ := enumwords.DisplayWord("lock_mode", string(lang), currentLockMode(settings, t.Key))
			btn := inlineButton{
				Text:         locale.TPlain(lang, "cmd.panel_strict_row_label", t.Label(lang), modeLabel),
				CallbackData: panelStrictOpenPrefix + t.Key,
			}
			// 2026-09-03 user request: color the row whose action picker is
			// open below it, so which lock's row is currently expanded is
			// visible at a glance — see strictSelectedButtonStyle's own doc
			// comment for why "primary" is the style reused here.
			if expandedKey != "" && t.Key == expandedKey {
				btn.Style = strictSelectedButtonStyle()
				btn.IconCustomEmojiID = strictSelectedIconCustomEmojiID()
				expandHere = true
			}
			row = append(row, btn)
		}
		rows = append(rows, row)
		if expandHere {
			rows = append(rows, lockModeRow(lang, settings, expandedKey, panelStrictModePrefix))
			// The mute-duration stepper only means anything once the lock's
			// chosen mode actually IS mute — delete/warn/ban have no
			// duration concept to adjust (see lockModeDurationRow's own doc
			// comment).
			if currentLockMode(settings, expandedKey) == "mute" {
				rows = append(rows, lockModeDurationRow(lang, settings, expandedKey))
			}
		}
	}

	back := inlineButton{Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: panelRouteAdv, Style: navButtonStyle("back"), IconCustomEmojiID: navButtonIconCustomEmojiID("back")}
	if pageCount > 1 {
		navigation := make([]inlineButton, 0, 2)
		if page > 0 {
			navigation = append(navigation, inlineButton{Text: locale.TPlain(lang, "cmd.panel_previous_page"), CallbackData: panelStrictPageRoute(page - 1), Style: navButtonStyle("prev_page"), IconCustomEmojiID: navButtonIconCustomEmojiID("prev_page")})
		}
		if page+1 < pageCount {
			navigation = append(navigation, inlineButton{Text: locale.TPlain(lang, "cmd.panel_next_page"), CallbackData: panelStrictPageRoute(page + 1), Style: navButtonStyle("next_page"), IconCustomEmojiID: navButtonIconCustomEmojiID("next_page")})
		}
		if len(navigation) == 1 {
			rows = append(rows, []inlineButton{back, navigation[0]})
		} else {
			rows = append(rows, navigation, []inlineButton{back})
		}
	} else {
		rows = append(rows, []inlineButton{back})
	}

	header := locale.T(lang, "cmd.panel_title_strict")
	return fmt.Sprintf("%s\n\n%s", header, fmt.Sprintf(locale.T(lang, "cmd.panel_page_label"), page+1, pageCount)), marshalKeyboard(rows)
}

// handleStrictModeRoute applies a choice made from WITHIN سخت‌گیرانه — the
// same PolicySpec write as handleLockModeRoute (applyLockMode), but
// re-renders سخت‌گیرانه itself rather than the lock's own
// Locks/Forward/Media/Text sub-page, so the admin never leaves this
// screen. See panelStrictModePrefix's own doc comment for why this
// couldn't just reuse handleLockModeRoute's existing route.
func (h *Handler) handleStrictModeRoute(ctx context.Context, lang locale.Lang, targetGroupID, actorID int64, data string) (text, markup, toast string, handled bool) {
	rest := strings.TrimPrefix(data, panelStrictModePrefix)
	i := strings.LastIndex(rest, ":")
	if i < 0 {
		return "", "", "", false
	}
	key, mode := rest[:i], rest[i+1:]

	toggle, _, _ := findToggle(key)
	if toggle == nil || !lockSupportsMode(key) {
		return "", "", "", false
	}
	if _, ok := lockModeAction[mode]; !ok {
		return "", "", "", false
	}

	after, err := h.applyLockMode(ctx, targetGroupID, actorID, toggle, mode)
	if err != nil {
		h.log.Error("panel: strict mode update failed", logger.Error(err),
			logger.Int64("group_id", targetGroupID), logger.String("key", key))
		return "", "", locale.TPlain(lang, "cmd.panel_error"), true
	}

	modeLabel, _ := enumwords.DisplayWord("lock_mode", string(lang), mode)
	locks := h.strictModeLocks(ctx)
	text, markup = h.renderStrictModeSection(ctx, lang, targetGroupID, after.Settings, toggleSectionPageOf(locks, key), key)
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
	// 2026-09-03 UI-consistency pass: قفل‌ها home used to be the one screen
	// in the "live status before click" family (لیست‌ها/تنظیمات
	// پیشرفته/هوش مصنوعی already did this) with no summary line at all —
	// a bare grid of toggle buttons. Reuses activeLocksSummary (paneladvanced.go),
	// the exact same computation تنظیمات پیشرفته's own header already trusts,
	// so this line can never drift from that one's idea of "active."
	status := advStatusLine(lang, "cmd.panel_adv_status_active_locks", h.activeLocksSummary(ctx, lang, groupID, settings))
	return renderToggleSectionPageWith(lang, settings, "cmd.panel_title_locks",
		h.sectionToggles(ctx, groupID, lockToggles), "locks", page, expandedKey, "", entries, status)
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
		h.sectionToggles(ctx, groupID, forwardLockToggles), "fwdlocks", 0, expandedKey, panelRouteLocks, nil, "")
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
	return renderToggleSectionPageWith(lang, settings, headerKey, ordered, sectionName, page, expandedKey, backRoute, nil, "")
}
