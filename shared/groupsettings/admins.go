package groupsettings

import (
	"context"
	"time"

	"github.com/mrjvadi/antispamV2/shared/mongostore"
)

// AddAdmin records (or updates) a user's admin permissions in a group, then
// refreshes the cached snapshot immediately.
func (s *Store) AddAdmin(ctx context.Context, groupID int64, admin Admin) (*Snapshot, error) {
	entry := mongostore.GroupAdminEntry{
		UserID:      admin.UserID,
		Permissions: admin.Permissions,
		Source:      admin.Source,
		ExpiresAt:   admin.ExpiresAt,
	}
	if err := s.mongo.UpsertGroupAdmin(ctx, groupID, entry); err != nil {
		return nil, err
	}
	return s.reload(ctx, groupID)
}

// RemoveAdmin removes a user's admin permissions from a group (e.g. on
// Telegram demotion), then refreshes the cached snapshot immediately.
func (s *Store) RemoveAdmin(ctx context.Context, groupID, userID int64) (*Snapshot, error) {
	if err := s.mongo.RemoveGroupAdmin(ctx, groupID, userID); err != nil {
		return nil, err
	}
	return s.reload(ctx, groupID)
}

// hasPermission is the single place that scans a snapshot's admin list and
// checks a bit — every public capability check below is a thin, named
// wrapper around it. Callers never do a generic "does this bit match"
// check themselves.
func (s *Store) hasPermission(ctx context.Context, groupID, userID int64, bit int) (bool, error) {
	snap, err := s.Get(ctx, groupID)
	if err != nil {
		return false, err
	}
	now := time.Now()
	for _, a := range snap.Admins {
		if a.UserID != userID {
			continue
		}
		if a.ExpiresAt != nil && now.After(*a.ExpiresAt) {
			return false, nil
		}
		return a.Permissions&bit == bit, nil
	}
	return false, nil
}

// Named capabilities — the only permission-check API callers should use
// (command-handler, events-manager), per the project's requirement to
// avoid a generic "is_admin" check for every command.

func (s *Store) CanBan(ctx context.Context, groupID, userID int64) (bool, error) {
	return s.hasPermission(ctx, groupID, userID, PermBan)
}

func (s *Store) CanMute(ctx context.Context, groupID, userID int64) (bool, error) {
	return s.hasPermission(ctx, groupID, userID, PermMute)
}

func (s *Store) CanDelete(ctx context.Context, groupID, userID int64) (bool, error) {
	return s.hasPermission(ctx, groupID, userID, PermDelete)
}

func (s *Store) CanWarn(ctx context.Context, groupID, userID int64) (bool, error) {
	return s.hasPermission(ctx, groupID, userID, PermWarn)
}

func (s *Store) CanManageSettings(ctx context.Context, groupID, userID int64) (bool, error) {
	return s.hasPermission(ctx, groupID, userID, PermConfig)
}

func (s *Store) CanManageLocks(ctx context.Context, groupID, userID int64) (bool, error) {
	return s.hasPermission(ctx, groupID, userID, PermManageLocks)
}

func (s *Store) CanManageAdmins(ctx context.Context, groupID, userID int64) (bool, error) {
	return s.hasPermission(ctx, groupID, userID, PermManageAdmins)
}

func (s *Store) CanManageWelcome(ctx context.Context, groupID, userID int64) (bool, error) {
	return s.hasPermission(ctx, groupID, userID, PermManageWelcome)
}

func (s *Store) CanPin(ctx context.Context, groupID, userID int64) (bool, error) {
	return s.hasPermission(ctx, groupID, userID, PermPin)
}

func (s *Store) CanManageRules(ctx context.Context, groupID, userID int64) (bool, error) {
	return s.hasPermission(ctx, groupID, userID, PermManageRules)
}

func (s *Store) CanViewAudit(ctx context.Context, groupID, userID int64) (bool, error) {
	return s.hasPermission(ctx, groupID, userID, PermViewAudit)
}

func (s *Store) CanUseEmergencyMode(ctx context.Context, groupID, userID int64) (bool, error) {
	return s.hasPermission(ctx, groupID, userID, PermEmergencyMode)
}

func (s *Store) CanManageGlobalLists(ctx context.Context, groupID, userID int64) (bool, error) {
	return s.hasPermission(ctx, groupID, userID, PermManageGlobalLists)
}

func (s *Store) CanRestoreConfiguration(ctx context.Context, groupID, userID int64) (bool, error) {
	return s.hasPermission(ctx, groupID, userID, PermRestoreConfig)
}

func (s *Store) CanManageGroupIntelligence(ctx context.Context, groupID, userID int64) (bool, error) {
	return s.hasPermission(ctx, groupID, userID, PermManageGroupIntelligence)
}

// GroupsForAdmin returns every group where userID currently holds
// PermConfig (the same bit CanManageSettings checks, and the one every
// /panel action re-checks on each button press) — the private-chat /panel
// flow's entry point, since a DM has no group context to check permission
// against until the admin picks one. Reads mongostore.GetAdminGroups
// directly rather than through the Redis-cached per-group Get, so this
// reflects the durable record immediately; that's fine here since the
// result is only ever used to build a picker, never as the authorization
// decision itself — every actual action still goes through
// CanManageSettings again once a specific group is chosen.
func (s *Store) GroupsForAdmin(ctx context.Context, userID int64) ([]int64, error) {
	docs, err := s.mongo.GetAdminGroups(ctx, userID)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	groups := make([]int64, 0, len(docs))
	for _, d := range docs {
		if d.ExpiresAt != nil && now.After(*d.ExpiresAt) {
			continue
		}
		if d.Permissions&PermConfig != PermConfig {
			continue
		}
		groups = append(groups, d.GroupID)
	}
	return groups, nil
}

// ListAllGroupIDs returns every group known to the bot (has ever had a
// settings document saved) — the super-admin panel's group picker, which
// (unlike GroupsForAdmin) isn't scoped to any one Telegram user's own
// per-group admin membership: a super admin manages every group, not just
// ones they happen to also be a Telegram admin of.
func (s *Store) ListAllGroupIDs(ctx context.Context) ([]int64, error) {
	return s.mongo.ListGroupIDs(ctx)
}

// IsAdmin reports whether userID is registered as any kind of admin in
// groupID at all, regardless of specific capability bits — used where a
// command isn't tied to one particular permission dimension (e.g. utility
// commands gated by قفل دستورات عمومی).
func (s *Store) IsAdmin(ctx context.Context, groupID, userID int64) (bool, error) {
	snap, err := s.Get(ctx, groupID)
	if err != nil {
		return false, err
	}
	now := time.Now()
	for _, a := range snap.Admins {
		if a.UserID != userID {
			continue
		}
		if a.ExpiresAt != nil && now.After(*a.ExpiresAt) {
			return false, nil
		}
		return true, nil
	}
	return false, nil
}
