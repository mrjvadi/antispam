package groupsettings

import (
	"context"
	"sort"
	"strconv"
	"time"
)

// AddExemption grants a user immunity from message-analyzer's automated
// Rule Engine actions in a group (Rose's Approvals / DigiAnti's معاف —
// phase 3G) — folded into the group's own settings document (see
// Settings.Exemptions), so this is a plain UpdateSettings call: the
// Redis-cached snapshot refreshes automatically, no separate cache to
// invalidate.
func (s *Store) AddExemption(ctx context.Context, groupID, userID, addedBy int64, reason string) (*Snapshot, error) {
	return s.UpdateSettings(ctx, groupID, func(set *Settings) {
		if set.Exemptions == nil {
			set.Exemptions = map[string]ExemptionEntry{}
		}
		set.Exemptions[strconv.FormatInt(userID, 10)] = ExemptionEntry{
			AddedBy: addedBy, Reason: reason, CreatedAt: time.Now().UTC(),
		}
	})
}

// RemoveExemption revokes a user's exemption. No error when they weren't
// exempt to begin with — same idempotent-removal convention the old
// mongostore-level methods used.
func (s *Store) RemoveExemption(ctx context.Context, groupID, userID int64) (*Snapshot, error) {
	return s.UpdateSettings(ctx, groupID, func(set *Settings) {
		delete(set.Exemptions, strconv.FormatInt(userID, 10))
	})
}

// IsExempt reports whether a user is currently exempt in a group. Kept for
// callers outside message-analyzer's hot path (which reads
// Settings.Exemptions directly off an already-fetched snapshot instead —
// see msganalyzer/filters.go) that don't already have a Settings value in
// hand.
func (s *Store) IsExempt(ctx context.Context, groupID, userID int64) (bool, error) {
	snap, err := s.Get(ctx, groupID)
	if err != nil {
		return false, err
	}
	_, ok := snap.Settings.Exemptions[strconv.FormatInt(userID, 10)]
	return ok, nil
}

// ExemptionListEntry is one exemption with its numeric user id restored
// (Settings.Exemptions' map key, parsed back) — /panel's لیست‌ها needs a
// stable, sliceable list (truncated at listedUsersLimit), not a map whose
// iteration order Go never guarantees.
type ExemptionListEntry struct {
	UserID int64
	ExemptionEntry
}

// ListExemptions returns every exempt user in a group, sorted by user id
// for a deterministic render — backs /panel's لیست‌ها sub-list.
func (s *Store) ListExemptions(ctx context.Context, groupID int64) ([]ExemptionListEntry, error) {
	snap, err := s.Get(ctx, groupID)
	if err != nil {
		return nil, err
	}
	out := make([]ExemptionListEntry, 0, len(snap.Settings.Exemptions))
	for k, v := range snap.Settings.Exemptions {
		id, err := strconv.ParseInt(k, 10, 64)
		if err != nil {
			continue
		}
		out = append(out, ExemptionListEntry{UserID: id, ExemptionEntry: v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UserID < out[j].UserID })
	return out, nil
}

// CountExemptions is a cheap count for /panel's لیست‌ها stats line.
func (s *Store) CountExemptions(ctx context.Context, groupID int64) (int64, error) {
	snap, err := s.Get(ctx, groupID)
	if err != nil {
		return 0, err
	}
	return int64(len(snap.Settings.Exemptions)), nil
}
