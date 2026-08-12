package cmdhandler

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/models"
)

var muteDurations = map[string]int{
	"1h": 3600, "2h": 7200, "6h": 21600, "12h": 43200,
	"1d": 86400, "7d": 604800, "30d": 2592000,
	"1ساعت": 3600, "1روز": 86400, "1هفته": 604800,
}

// resolveTarget finds target user_id: reply > @username > numeric ID
func (h *Handler) resolveTarget(ctx context.Context, event models.CommandEvent) (int64, error) {
	if event.TargetID != 0 {
		return event.TargetID, nil
	}

	args := strings.TrimSpace(event.Args)
	if args == "" {
		return 0, fmt.Errorf("no target: use reply or provide @username/user_id")
	}

	first := strings.Fields(args)[0]

	// @username → Redis cache lookup
	if strings.HasPrefix(first, "@") {
		username := strings.TrimPrefix(first, "@")
		id, err := h.redis.GetUsernameID(ctx, username)
		if err != nil {
			return 0, fmt.Errorf("@%s not in cache — user must have sent a message first", username)
		}
		return id, nil
	}

	// Numeric user_id
	var id int64
	if _, err := fmt.Sscanf(first, "%d", &id); err == nil && id > 0 {
		return id, nil
	}

	return 0, fmt.Errorf("cannot parse target from: %q", args)
}

// requiredPermission maps command name to the bitmask permission needed.
// requiredPermission maps a command (raw trigger word in any language, or
// an already-canonical ID) to the groupsettings capability bit it needs.
// Backed by shared/commands — the registry's Spec.Perm — falling back to
// PermBan for anything unresolved or left at its zero-value default,
// matching this function's pre-registry behavior.
func (h *Handler) requiredPermission(cmd string) int {
	id, ok := commands.Resolve(cmd)
	if !ok {
		return groupsettings.PermBan
	}
	spec, ok := commands.Get(id)
	if !ok || spec.Perm == 0 {
		return groupsettings.PermBan
	}
	return spec.Perm
}

// checkCapability dispatches a required permission bit to the matching
// named capability method on groupsettings.Store — never a generic
// "is_admin(bit)" check.
func (h *Handler) checkCapability(ctx context.Context, groupID, userID int64, permBit int) (bool, error) {
	switch permBit {
	case groupsettings.PermBan:
		return h.settings.CanBan(ctx, groupID, userID)
	case groupsettings.PermMute:
		return h.settings.CanMute(ctx, groupID, userID)
	case groupsettings.PermDelete:
		return h.settings.CanDelete(ctx, groupID, userID)
	case groupsettings.PermWarn:
		return h.settings.CanWarn(ctx, groupID, userID)
	case groupsettings.PermConfig:
		return h.settings.CanManageSettings(ctx, groupID, userID)
	case groupsettings.PermManageLocks:
		return h.settings.CanManageLocks(ctx, groupID, userID)
	case groupsettings.PermManageAdmins:
		return h.settings.CanManageAdmins(ctx, groupID, userID)
	case groupsettings.PermManageWelcome:
		return h.settings.CanManageWelcome(ctx, groupID, userID)
	case groupsettings.PermPin:
		return h.settings.CanPin(ctx, groupID, userID)
	case groupsettings.PermManageRules:
		return h.settings.CanManageRules(ctx, groupID, userID)
	case groupsettings.PermViewAudit:
		return h.settings.CanViewAudit(ctx, groupID, userID)
	case groupsettings.PermEmergencyMode:
		return h.settings.CanUseEmergencyMode(ctx, groupID, userID)
	case groupsettings.PermManageGlobalLists:
		return h.settings.CanManageGlobalLists(ctx, groupID, userID)
	case groupsettings.PermRestoreConfig:
		return h.settings.CanRestoreConfiguration(ctx, groupID, userID)
	case groupsettings.PermManageGroupIntelligence:
		return h.settings.CanManageGroupIntelligence(ctx, groupID, userID)
	default:
		return false, fmt.Errorf("unknown permission bit %d", permBit)
	}
}

func mapCommandToAction(cmd, args string) (models.ActionType, int) {
	dur := parseDuration(strings.ToLower(strings.TrimSpace(args)))

	id, _ := commands.Resolve(cmd) // unresolved falls through to the zero-value "no action" below, same as before

	switch id {
	case commands.Ban:
		// dur is already parsed generically above (same muteDurations/
		// Go-duration mechanism /mute uses) — previously discarded here,
		// so /ban could never be temporary despite action-worker's own
		// ActionBan handler already fully supporting Duration > 0 (plan
		// 081, found via a reference-bot comparison: Rose's /tban has no
		// equivalent here even though the backend was already built for
		// it). Duration 0 still means permanent, unchanged.
		return models.ActionBan, dur
	case commands.Kick:
		return models.ActionKick, 0
	case commands.Promote:
		return models.ActionPromote, 0
	case commands.Demote:
		return models.ActionDemote, 0
	case commands.Unban:
		return models.ActionUnban, 0
	case commands.Mute:
		if dur == 0 {
			dur = 3600 // default 1h
		}
		return models.ActionMute, dur
	case commands.Unmute:
		return models.ActionUnlock, 0
	case commands.Warn:
		return models.ActionWarn, 0
	// commands.Delete is handled entirely by handleDeleteCommand before
	// this function is ever reached (see handle()) — never falls through
	// to here.
	case commands.Lock:
		return models.ActionLockGroup, 0
	case commands.Unlock:
		return models.ActionReopenGroup, 0
	}
	return "", 0
}

func parseDuration(s string) int {
	if d, ok := muteDurations[s]; ok {
		return d
	}
	// Try Go duration format: 2h30m
	d, err := time.ParseDuration(s)
	if err == nil {
		return int(d.Seconds())
	}
	return 0
}

func MapCommandToAction(cmd, args string) (models.ActionType, int) {
	return mapCommandToAction(cmd, args)
}

func ParseDuration(s string) int {
	return parseDuration(s)
}

func RequiredPermission(cmd string) int {
	h := &Handler{}
	return h.requiredPermission(cmd)
}
