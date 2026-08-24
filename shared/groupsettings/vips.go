package groupsettings

import (
	"context"
	"sort"
	"strconv"
	"time"
)

// AddVIP grants a user VIP status in a group (plan 089 Phase 2, DigiAnti's
// اعضای ویژه) — immune to message-analyzer's automated Rule Engine
// actions, same mechanism as AddExemption but tracked separately (see
// VIPEntry's own doc comment for why).
func (s *Store) AddVIP(ctx context.Context, groupID, userID, addedBy int64, reason string) (*Snapshot, error) {
	return s.UpdateSettings(ctx, groupID, func(set *Settings) {
		if set.VIPs == nil {
			set.VIPs = map[string]VIPEntry{}
		}
		set.VIPs[strconv.FormatInt(userID, 10)] = VIPEntry{
			AddedBy: addedBy, Reason: reason, CreatedAt: time.Now().UTC(),
		}
	})
}

// RemoveVIP revokes a user's VIP status. No error when they weren't VIP to
// begin with — same idempotent-removal convention as RemoveExemption.
func (s *Store) RemoveVIP(ctx context.Context, groupID, userID int64) (*Snapshot, error) {
	return s.UpdateSettings(ctx, groupID, func(set *Settings) {
		delete(set.VIPs, strconv.FormatInt(userID, 10))
	})
}

// IsVIP reports whether a user currently has VIP status in a group.
func (s *Store) IsVIP(ctx context.Context, groupID, userID int64) (bool, error) {
	snap, err := s.Get(ctx, groupID)
	if err != nil {
		return false, err
	}
	_, ok := snap.Settings.VIPs[strconv.FormatInt(userID, 10)]
	return ok, nil
}

// VIPListEntry is one VIP with its numeric user id restored — see
// ExemptionListEntry's own doc comment for the identical rationale.
type VIPListEntry struct {
	UserID int64
	VIPEntry
}

// ListVIPs returns every VIP user in a group, sorted by user id for a
// deterministic render — backs /panel's لیست‌ها sub-list.
func (s *Store) ListVIPs(ctx context.Context, groupID int64) ([]VIPListEntry, error) {
	snap, err := s.Get(ctx, groupID)
	if err != nil {
		return nil, err
	}
	out := make([]VIPListEntry, 0, len(snap.Settings.VIPs))
	for k, v := range snap.Settings.VIPs {
		id, err := strconv.ParseInt(k, 10, 64)
		if err != nil {
			continue
		}
		out = append(out, VIPListEntry{UserID: id, VIPEntry: v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UserID < out[j].UserID })
	return out, nil
}

// CountVIPs is a cheap count for /panel's لیست‌ها stats line.
func (s *Store) CountVIPs(ctx context.Context, groupID int64) (int64, error) {
	snap, err := s.Get(ctx, groupID)
	if err != nil {
		return 0, err
	}
	return int64(len(snap.Settings.VIPs)), nil
}

// ClearVIPs revokes every user's VIP status in the group (plan 089 Phase 2
// continued, DigiAnti's پاکسازی ویژه‌ها) — same shape as ClearFilters.
func (s *Store) ClearVIPs(ctx context.Context, groupID int64) (*Snapshot, error) {
	return s.UpdateSettings(ctx, groupID, func(set *Settings) {
		set.VIPs = nil
	})
}
