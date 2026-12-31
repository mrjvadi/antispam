package cmdhandler

import (
	"context"
	"fmt"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// panellifetime.go is plan 015 Phase B item 4: "panel فقط read/write
// policy بسازد؛ deletion هنوز shadow" — a /panel section that reads and
// writes a group's MessageLifetimeDefault (plan 057/058), but with no live
// consumer yet: nothing reads this value to actually schedule a deletion
// (ResolveMessageLifetime has zero call sites in any producer). Setting it
// here is real, durable, and immediately visible on the next panel open —
// it just doesn't DO anything downstream yet, which is the literal meaning
// of "shadow" this item's own text calls for.
//
// Deliberately scoped to the group-level default only, not the 10-entry
// MessageSurface-keyed map — a per-surface editor is a substantially
// bigger UI (10 sub-pages) that belongs to its own future pass once a real
// consumer exists to make per-surface tuning meaningful; exposing it before
// then would be UI for a knob nothing reads. This mirrors the same
// "value settings not panel-exposed yet" precedent already applied to
// ForcedJoinChannel/MaxLinksAllowed/MaxTextLength/CaptchaType elsewhere in
// this package — MessageLifetimePolicy isn't a boolean panelToggle can
// represent, so it gets its own small section instead of being forced into
// that mechanism, the same way صف بازبینی/پیشنهادها did.

func intPtr(n int) *int { return &n }

// lifetimePreset is one selectable option in the panel — a small, fixed
// menu rather than free-form duration entry (no numeric-input flow exists
// in this project's inline-keyboard-only panel UI). 6 presets: keep, and 5
// delete_after durations spanning the range a group admin would plausibly
// want, all comfortably inside groupsettings.DefaultPlatformLifetimeBounds.
var lifetimePresets = []struct {
	Key      string
	LabelKey string
	Policy   groupsettings.MessageLifetimePolicy
}{
	{"keep", "cmd.panel_lifetime_preset_keep", groupsettings.MessageLifetimePolicy{Mode: groupsettings.LifetimeKeep}},
	{"30s", "cmd.panel_lifetime_preset_30s", groupsettings.MessageLifetimePolicy{Mode: groupsettings.LifetimeDeleteAfter, DeleteAfterSeconds: intPtr(30)}},
	{"1m", "cmd.panel_lifetime_preset_1m", groupsettings.MessageLifetimePolicy{Mode: groupsettings.LifetimeDeleteAfter, DeleteAfterSeconds: intPtr(60)}},
	{"5m", "cmd.panel_lifetime_preset_5m", groupsettings.MessageLifetimePolicy{Mode: groupsettings.LifetimeDeleteAfter, DeleteAfterSeconds: intPtr(300)}},
	{"1h", "cmd.panel_lifetime_preset_1h", groupsettings.MessageLifetimePolicy{Mode: groupsettings.LifetimeDeleteAfter, DeleteAfterSeconds: intPtr(3600)}},
	{"1d", "cmd.panel_lifetime_preset_1d", groupsettings.MessageLifetimePolicy{Mode: groupsettings.LifetimeDeleteAfter, DeleteAfterSeconds: intPtr(86400)}},
}

// lifetimeCurrentLabel resolves current (Settings.MessageLifetimeDefault)
// to a matching preset's own label, so the "current state" line always
// reads exactly like one of the buttons below it. nil (never configured)
// and a value that doesn't match any preset (e.g. a future non-panel
// writer using a duration outside this fixed menu) both fall back to a
// generic description rather than a false preset match.
func lifetimeCurrentLabel(lang locale.Lang, current *groupsettings.MessageLifetimePolicy) string {
	if current == nil {
		return locale.TPlain(lang, "cmd.panel_lifetime_state_unset")
	}
	for _, p := range lifetimePresets {
		if p.Policy.Mode != current.Mode {
			continue
		}
		if p.Policy.Mode != groupsettings.LifetimeDeleteAfter {
			return locale.TPlain(lang, p.LabelKey)
		}
		if p.Policy.DeleteAfterSeconds != nil && current.DeleteAfterSeconds != nil && *p.Policy.DeleteAfterSeconds == *current.DeleteAfterSeconds {
			return locale.TPlain(lang, p.LabelKey)
		}
	}
	if current.Mode == groupsettings.LifetimeDeleteAfter && current.DeleteAfterSeconds != nil {
		return fmt.Sprintf(locale.TPlain(lang, "cmd.panel_lifetime_state_custom_seconds"), *current.DeleteAfterSeconds)
	}
	return locale.TPlain(lang, "cmd.panel_lifetime_state_unset")
}

// renderLifetimeSection shows the group's current default and a preset
// picker — a plain list of buttons, not toggle-styled (unlike
// renderToggleSection, exactly one of these is ever "active" at a time,
// which a green/default toggle color would misrepresent as several
// independently-on switches).
func renderLifetimeSection(lang locale.Lang, settings groupsettings.Settings) (text, replyMarkup string) {
	rows := make([][]inlineButton, 0, len(lifetimePresets)+1)
	for _, p := range lifetimePresets {
		rows = append(rows, []inlineButton{{Text: locale.TPlain(lang, p.LabelKey), CallbackData: panelLifetimeSetPrefix + p.Key}})
	}
	// Reached only from تنظیمات پیشرفته's grid (advGridRows) — Back returns
	// there, not to the home menu, matching every other sub-screen's
	// convention of returning to its real immediate parent (bug found by a
	// structural audit: this used to hardcode panelRouteHome).
	rows = append(rows, []inlineButton{{Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: panelRouteAdv, Style: navButtonStyle("back"), IconCustomEmojiID: navButtonIconCustomEmojiID("back")}})

	current := lifetimeCurrentLabel(lang, settings.MessageLifetimeDefault)
	return locale.T(lang, "cmd.panel_lifetime_header", current), marshalKeyboard(rows)
}

// applyLifetimePreset writes the selected preset as the group's new
// MessageLifetimeDefault and re-renders the section. An unrecognized key
// (a stale button from a since-changed preset list) is a no-op re-render,
// matching findToggle's own "stale key -> ignore, don't error" convention.
func (h *Handler) applyLifetimePreset(ctx context.Context, lang locale.Lang, targetGroupID, actorID int64, key string) (text, replyMarkup string) {
	var chosen *groupsettings.MessageLifetimePolicy
	for _, p := range lifetimePresets {
		if p.Key == key {
			policy := p.Policy // copy — never store a shared pointer into settings
			chosen = &policy
			break
		}
	}
	if chosen == nil {
		snap, err := h.settings.Get(ctx, targetGroupID)
		if err != nil {
			return "", ""
		}
		return renderLifetimeSection(lang, snap.Settings)
	}

	after, err := h.settings.UpdateSettings(ctx, targetGroupID, func(s *groupsettings.Settings) {
		s.MessageLifetimeDefault = chosen
	})
	if err != nil {
		h.log.Error("panel: lifetime preset update failed", logger.Error(err))
		snap, getErr := h.settings.Get(ctx, targetGroupID)
		if getErr != nil {
			return "", ""
		}
		return renderLifetimeSection(lang, snap.Settings)
	}

	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID:  targetGroupID,
		ActorID:  actorID,
		Action:   "settings_change:message_lifetime_default",
		Reason:   fmt.Sprintf("panel: message lifetime default -> %s (%s)", chosen.Mode, key),
		Metadata: map[string]any{"field": "message_lifetime_default", "mode": string(chosen.Mode), "preset": key, "version": after.Version},
	}); err != nil {
		text, markup := renderLifetimeSection(lang, after.Settings)
		return auditFailureText(lang) + "\n\n" + text, markup
	}

	return renderLifetimeSection(lang, after.Settings)
}
