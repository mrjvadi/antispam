package cmdhandler

import (
	"context"
	"fmt"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// paneladvhelpers.go holds the write-path shared by every editable
// تنظیمات پیشرفته screen added 2026-09-03 (the user's own complaint: "a lot
// of these buttons are just cosmetic/display-only" — see paneladvanced.go's
// panelAdv*Prefix constants for the full list).

// applyPanelSettingsField reuses parseSettingsCommand (settingscommand.go)
// — the exact function the typed «تنظیم …» commands already call — so a
// panel button and its equivalent slash command can never drift onto two
// different write paths for the same field. This is the panel's own
// equivalent of handleSettingsCommand, minus the group-facing confirm
// broadcast/log-channel forward a typed command sends: those exist so an
// admin who wasn't watching the panel still learns a setting changed, which
// doesn't apply to a press an admin just made themselves — the same
// distinction applyLockMode/applyLifetimePreset already draw for their own
// panel writes (audit log only, no broadcast).
//
// cmd must be one of the commands.ID string constants parseSettingsCommand
// switches on (e.g. commands.SetMaxTextLength) — every one of those IDs is
// also registered as its own English trigger alias in
// config/locale/commands.yaml, so passing the ID string straight through
// commands.Resolve inside parseSettingsCommand always finds it.
func (h *Handler) applyPanelSettingsField(ctx context.Context, targetGroupID, actorID int64, cmd, args string) (*groupsettings.Snapshot, error) {
	before, err := h.settings.Get(ctx, targetGroupID)
	if err != nil {
		return nil, err
	}
	field, oldVal, newVal, mutate, perr := parseSettingsCommand(cmd, args, before.Settings)
	if perr != nil {
		return nil, perr
	}
	after, err := h.settings.UpdateSettings(ctx, targetGroupID, mutate)
	if err != nil {
		return nil, err
	}
	if err := h.auditRequired(ctx, pgstore.AuditEntry{
		GroupID: targetGroupID, ActorID: actorID,
		Action: "settings_change:" + field,
		Reason: fmt.Sprintf("panel: %s: %s -> %s", field, oldVal, newVal),
		Metadata: map[string]any{
			"field": field, "old": oldVal, "new": newVal, "version": after.Version, "source": "panel",
		},
	}); err != nil {
		return nil, err
	}
	return after, nil
}
