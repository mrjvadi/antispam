package groupsettings

import (
	"context"
	"sort"
	"strings"
	"time"
)

// SaveFilter inserts or overwrites a group's trigger→content auto-reply
// pair (Rose §6.1 / DigiAnti's کلمات فیلتر — phase 3I). Folded into the
// group's own settings document (see Settings.Filters), so this is a
// plain UpdateSettings call — the Redis-cached snapshot refreshes
// automatically, no separate cache to invalidate.
func (s *Store) SaveFilter(ctx context.Context, groupID int64, trigger, content string, setBy int64) (*Snapshot, error) {
	trigger = strings.ToLower(strings.TrimSpace(trigger))
	return s.UpdateSettings(ctx, groupID, func(set *Settings) {
		if set.Filters == nil {
			set.Filters = map[string]FilterEntry{}
		}
		set.Filters[trigger] = FilterEntry{Content: content, SetBy: setBy, UpdatedAt: time.Now().UTC()}
	})
}

// DeleteFilter removes a trigger. No error when it didn't exist — same
// idempotent-removal convention as the rest of this package.
func (s *Store) DeleteFilter(ctx context.Context, groupID int64, trigger string) (*Snapshot, error) {
	trigger = strings.ToLower(strings.TrimSpace(trigger))
	return s.UpdateSettings(ctx, groupID, func(set *Settings) {
		delete(set.Filters, trigger)
	})
}

// FilterListEntry is one filter with its trigger restored (Settings.
// Filters' map key) — /filters needs a stable, sliceable list, not a map
// whose iteration order Go never guarantees.
type FilterListEntry struct {
	Trigger string
	FilterEntry
}

// ListFilters returns every filter configured for a group, sorted by
// trigger — used by /filters. message-analyzer's own per-message
// matchFilter reads Settings.Filters directly off an already-fetched
// snapshot instead (see msganalyzer/filters.go), not through this method.
func (s *Store) ListFilters(ctx context.Context, groupID int64) ([]FilterListEntry, error) {
	snap, err := s.Get(ctx, groupID)
	if err != nil {
		return nil, err
	}
	out := make([]FilterListEntry, 0, len(snap.Settings.Filters))
	for trigger, entry := range snap.Settings.Filters {
		out = append(out, FilterListEntry{Trigger: trigger, FilterEntry: entry})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Trigger < out[j].Trigger })
	return out, nil
}
