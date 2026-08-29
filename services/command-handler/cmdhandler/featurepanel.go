package cmdhandler

import (
	"context"
	"fmt"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/features"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// featurepanel.go is the bot owner's master switchboard: one on/off
// control per capability, fleet-wide.
//
// Built 2026-08-18 at explicit user request — "تمام قابلیت ها باید داخل
// پنل ادمین اصلی خاموش روشن بشه... وقتی خاموش هست کلا دیگه تو گروه ها
// نمیتونن استفاده کنن و داخل منو هم نیست". A switched-off capability is
// withdrawn on three fronts at once (see shared/features): its commands
// stop resolving, its /panel toggles disappear, and its menu entries are
// not rendered. Nothing is left as a button that errors when pressed.

const (
	superPanelFeaturesRoute = "sap:features"
	// superPanelFeatureTogglePrefix + a feature id flips one switch.
	superPanelFeatureTogglePrefix = "sap:features:t:"
)

// renderFeatureSwitches lists every switchable capability with its
// current state. Core moderation (ban/mute/warn/delete, /setup, /panel)
// is deliberately absent — it has no switch at all, so it cannot be
// turned off by accident or otherwise.
func (h *Handler) renderFeatureSwitches(ctx context.Context, lang locale.Lang) (text, markup string) {
	disabled := map[features.ID]struct{}{}
	if h.features != nil {
		disabled = h.features.Disabled(ctx)
	}

	rows := make([][]inlineButton, 0, len(features.Catalog)+1)
	lines := make([]string, 0, len(features.Catalog))
	for _, f := range features.Catalog {
		_, off := disabled[f.ID]
		label := locale.TPlain(lang, f.LabelKey)
		stateKey := "cmd.feat_state_on"
		if off {
			stateKey = "cmd.feat_state_off"
		}
		lines = append(lines, locale.TSafeHTML(lang, "cmd.feat_line", label, locale.TPlain(lang, stateKey)))
		rows = append(rows, []inlineButton{{
			Text:         label,
			CallbackData: fmt.Sprintf("%s%s", superPanelFeatureTogglePrefix, f.ID),
			// Green while on, default while off — the same visual
			// convention every other toggle in this panel uses.
			Style:             toggleButtonStyle(!off),
			IconCustomEmojiID: toggleIconCustomEmojiID(!off),
		}})
	}

	rows = append(rows, []inlineButton{{
		Text: locale.TPlain(lang, "cmd.panel_back"), CallbackData: superPanelPickRoute,
	}})
	return locale.T(lang, "cmd.feat_header", strings.Join(lines, "\n")), marshalKeyboard(rows)
}

// handleFeatureToggleCallback flips one capability. Returns handled=false
// when the callback is not one of this file's routes.
//
// Root-tier only, re-checked here at press time rather than trusted from
// whoever the button was rendered for — withdrawing a capability from
// every group at once is the most far-reaching control in the product,
// so it gets the same treatment as granting super-admin itself.
func (h *Handler) handleFeatureToggleCallback(ctx context.Context, event models.PanelCallbackEvent, lang locale.Lang) (text, markup, toast string, handled bool) {
	idStr, ok := strings.CutPrefix(event.Data, superPanelFeatureTogglePrefix)
	if !ok {
		return "", "", "", false
	}
	if !h.isRootSuperAdmin(event.UserID) {
		return "", "", locale.TPlain(lang, "cmd.superpanel_root_only"), true
	}
	id := features.ID(idStr)
	if !features.Valid(id) || h.features == nil {
		return "", "", "", true
	}

	// Flip relative to the state we just read, so a stale button rendered
	// before someone else's change cannot force a specific value.
	_, currentlyOff := h.features.Disabled(ctx)[id]
	enable := currentlyOff

	if err := h.features.SetEnabled(ctx, id, enable, event.UserID); err != nil {
		h.log.Warn("feature switch failed", logger.Error(err), logger.String("feature", idStr))
		return "", "", locale.TPlain(lang, "cmd.panel_error"), true
	}
	h.log.Warn("feature switched fleet-wide",
		logger.String("feature", idStr), logger.Bool("enabled", enable), logger.Int64("by", event.UserID))

	text, markup = h.renderFeatureSwitches(ctx, lang)
	return text, markup, locale.TPlain(lang, "cmd.panel_updated"), true
}

// ToggleExists reports whether key names a real /panel toggle. Exported
// solely so tests/unit/featurecatalog can verify shared/features' catalog
// against the actual toggle list — a catalog entry naming a toggle that
// does not exist would hide nothing when its feature is switched off.
func ToggleExists(key string) (string, bool) {
	toggle, _, _ := findToggle(key)
	if toggle == nil {
		return "", false
	}
	return toggle.Key, true
}

// PolicyKeyForToggle exposes toggleKeyToPolicyKey (lockmode.go) to tests
// outside this package. tests/unit/rules cross-checks it against every
// Rule Engine rule's own Violation.PolicyKey literal — the two are
// hand-maintained string constants in two separate modules with no
// compiler check tying them together, so a typo in either one (e.g.
// "content.plaintext" here vs "content.plain_text" on the rule) would
// otherwise leave a lock's panel-set mode silently unreachable, exactly
// the failure class lockmode.go's own doc comment describes.
func PolicyKeyForToggle(key string) (models.PolicyKey, bool) {
	pk, ok := toggleKeyToPolicyKey[key]
	return pk, ok
}

// AllLockToggleKeys lists every key in lockToggles, forwardLockToggles,
// mediaLockToggles, textLockToggles, and serviceLockToggles (panel.go) —
// the five tables config/locks/*.yaml's catalog is meant to fully cover
// (forwardLockToggles/mediaLockToggles added 2026-08-29 when فوروارد and
// every media-type lock moved out of the flat lockToggles list into
// their own sub-pages — a real coverage gap otherwise, since this
// function is the only thing tests/unit/locks checks against).
// Deliberately excludes advToggles/ownerToggles: those are «تنظیمات
// پیشرفته»/root-admin settings (dry-run, welcome text, captcha enable,
// ...), not locks in the panel's own UI sense, so they're out of scope
// for the lock catalog. Exported so tests/unit/locks can check parity in
// both directions against config/locks/*.yaml: every cataloged id names
// a real toggle (via ToggleExists), and every real toggle here has a
// catalog entry.
func AllLockToggleKeys() []string {
	tables := [][]panelToggle{lockToggles, forwardLockToggles, mediaLockToggles, textLockToggles, serviceLockToggles}
	total := 0
	for _, t := range tables {
		total += len(t)
	}
	keys := make([]string, 0, total)
	for _, table := range tables {
		for _, t := range table {
			keys = append(keys, t.Key)
		}
	}
	return keys
}
