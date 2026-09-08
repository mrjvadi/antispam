package main

import (
	"context"
	"fmt"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
)

// permissions.go: temporarily grants the commander this project's own
// PermConfig capability bit for the real "قفل"/"باز" chat-command battery
// (lockcycle.go).
//
// Found live (2026-09-04), in two stages:
//
//  1. Neither fleet account holds enough of a real permission bitmask by
//     default to run "قفل"/"باز" at all — every attempt was refused
//     ("non-admin command attempt").
//  2. The first fix attempt granted the WRONG bit: shared/commands/
//     commands.go defines {ID: Lock, Perm: groupsettings.PermConfig} and
//     {ID: Unlock, Perm: groupsettings.PermConfig} — PermConfig (16), not
//     PermManageLocks (32, which the *name* suggests but which actually
//     gates a different, smaller cluster of commands — AllowMention/
//     AllowLink/CurrentSettings/Panel). Granting PermManageLocks changed
//     nothing observable because it was never the bit being checked;
//     PermConfig is.
//
// This goes through groupsettings.Store.AddAdmin directly — the exact
// same cache-invalidating write path a real permission grant uses — to OR
// in PermConfig on the commander's existing admin entry, and restores the
// byte-for-byte original entry afterward. action-worker's admin-reconcile
// sweep (ADMIN_RECONCILE_INTERVAL, 60s default) COULD in principle
// overwrite this mid-battery if it happens to process this exact group on
// its single-group-per-tick round robin during the ~1-2 minutes the lock
// battery runs — acceptable, low-probability risk for a one-shot test
// harness, not worth a real-Telegram-promotion detour to eliminate
// entirely.

func (h *harness) grantCommanderManageLocks(ctx context.Context) (priorAdmin *groupsettings.Admin, err error) {
	snap, err := h.inf.Settings.Get(ctx, h.groupID)
	if err != nil {
		return nil, fmt.Errorf("read current admin snapshot: %w", err)
	}
	var current *groupsettings.Admin
	for i := range snap.Admins {
		if snap.Admins[i].UserID == h.commanderID {
			a := snap.Admins[i]
			current = &a
			break
		}
	}
	if current == nil {
		return nil, fmt.Errorf("commander %d has no group_admins entry at all in group %d — cannot safely grant/restore a permission bit", h.commanderID, h.groupID)
	}
	saved := *current // copy, so the caller's restore has the exact original

	granted := *current
	granted.Permissions |= groupsettings.PermConfig
	if _, err := h.inf.Settings.AddAdmin(ctx, h.groupID, granted); err != nil {
		return nil, fmt.Errorf("grant PermConfig to commander: %w", err)
	}
	return &saved, nil
}

func (h *harness) restoreCommanderPermissions(ctx context.Context, prior *groupsettings.Admin) error {
	if prior == nil {
		return nil
	}
	if _, err := h.inf.Settings.AddAdmin(ctx, h.groupID, *prior); err != nil {
		return fmt.Errorf("restore commander's original admin entry: %w", err)
	}
	return nil
}
