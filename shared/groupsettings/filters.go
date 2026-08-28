package groupsettings

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"
	"unicode"
)

// NormalizeFilterText folds harmless visual variations commonly used to
// evade Persian/Arabic word filters while preserving ordinary spelling:
// Arabic/Persian ی and ک variants are unified, diacritics/tatweel/zero-width
// joiners are removed, whitespace is compacted, and only exaggerated runs of
// 3+ identical letters collapse to one (a legitimate double letter remains
// distinct). The same function is used at write and match time so legacy
// stored keys and new filters behave consistently.
func NormalizeFilterText(text string) string {
	text = strings.ToLower(strings.TrimSpace(text))
	canonical := make([]rune, 0, len([]rune(text)))
	for _, r := range text {
		switch r {
		case '\u0640', '\u200c', '\u200d', '\u200b', '\u200e', '\u200f', '\ufeff':
			continue
		case '\u064a', '\u0649':
			r = '\u06cc'
		case '\u0643':
			r = '\u06a9'
		}
		if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) {
			continue
		}
		if unicode.IsSpace(r) {
			r = ' '
		}
		canonical = append(canonical, r)
	}

	compacted := strings.Join(strings.Fields(string(canonical)), " ")
	runes := []rune(compacted)
	out := make([]rune, 0, len(runes))
	for i := 0; i < len(runes); {
		j := i + 1
		for j < len(runes) && runes[j] == runes[i] {
			j++
		}
		runLength := j - i
		if runLength >= 3 && unicode.IsLetter(runes[i]) {
			out = append(out, runes[i])
		} else {
			out = append(out, runes[i:j]...)
		}
		i = j
	}
	return string(out)
}

// NormalizeFilterMatchText removes punctuation, emoji/symbols, and invisible
// control characters from an already-human word for an additional
// anti-evasion comparison. Spaces remain boundaries. Running the canonical
// normalizer again after removal also collapses letters that became adjacent
// (for example س🔥س🔥س). This is deliberately separate from storage/display:
// a filter intentionally containing punctuation such as C++ keeps its exact
// meaning and does not use this relaxed key.
func NormalizeFilterMatchText(text string) string {
	normalized := NormalizeFilterText(text)
	out := make([]rune, 0, len([]rune(normalized)))
	for _, r := range normalized {
		if unicode.IsPunct(r) || unicode.IsSymbol(r) || (unicode.IsControl(r) && !unicode.IsSpace(r)) {
			continue
		}
		out = append(out, r)
	}
	return NormalizeFilterText(string(out))
}

// FilterTriggerAllowsRelaxedMatch restricts punctuation/emoji stripping to
// ordinary word/phrase filters. A trigger with meaningful punctuation keeps
// exact matching only (e.g. C++, @name, domain-like filters).
func FilterTriggerAllowsRelaxedMatch(trigger string) bool {
	normalized := NormalizeFilterText(trigger)
	hasLetterOrDigit := false
	for _, r := range normalized {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			hasLetterOrDigit = true
			continue
		}
		if unicode.IsSpace(r) {
			continue
		}
		return false
	}
	return hasLetterOrDigit
}

// SaveFilter inserts or overwrites a blocked word/phrase (DigiAnti's
// کلمات فیلتر — see FilterEntry's own doc comment for why this is not an
// auto-reply). Folded into the group's own settings document (see
// Settings.Filters), so this is a plain UpdateSettings call — the
// Redis-cached snapshot refreshes automatically, no separate cache to
// invalidate.
//
// alreadyExisted reports whether trigger was already a filter before this
// call — found missing live 2026-08-28 ("فیلتر هم وقتی میزنیم اگه باز
// همون کلمه رو فیلتر کنیم نمیگه که این بوده"): a plain map assignment
// always "succeeds" with no way to tell an admin they just re-set an
// existing filter rather than adding a new one, so the confirmation
// message read identically either way. The entry itself is still
// overwritten either way (refreshing SetBy/UpdatedAt to the latest caller
// is the right behavior, not a bug) — only the caller-facing wording
// changes based on this flag.
func (s *Store) SaveFilter(ctx context.Context, groupID int64, trigger string, setBy int64) (snap *Snapshot, alreadyExisted bool, err error) {
	trigger = NormalizeFilterText(trigger)
	snap, err = s.UpdateSettings(ctx, groupID, func(set *Settings) {
		if set.Filters == nil {
			set.Filters = map[string]FilterEntry{}
		}
		if _, ok := set.Filters[trigger]; ok {
			alreadyExisted = true
		}
		set.Filters[trigger] = FilterEntry{SetBy: setBy, UpdatedAt: time.Now().UTC()}
	})
	return snap, alreadyExisted, err
}

// DeleteFilter removes a trigger. No error when it didn't exist — same
// idempotent-removal convention as the rest of this package.
func (s *Store) DeleteFilter(ctx context.Context, groupID int64, trigger string) (*Snapshot, error) {
	trigger = NormalizeFilterText(trigger)
	return s.UpdateSettings(ctx, groupID, func(set *Settings) {
		for stored := range set.Filters {
			if NormalizeFilterText(stored) == trigger {
				delete(set.Filters, stored)
			}
		}
	})
}

// ClearFilters removes every text filter in the group (plan 089 Phase 2
// continued, DigiAnti's پاکسازی فیلتری‌ها) — scoped to text filters only,
// same "فیلتری" list DigiAnti's own command names; media filters
// (Settings.MediaFilters) are a separate feature this project added
// independently and aren't touched by this command.
func (s *Store) ClearFilters(ctx context.Context, groupID int64) (*Snapshot, error) {
	return s.UpdateSettings(ctx, groupID, func(set *Settings) {
		set.Filters = nil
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

func (s *Store) SaveMediaFilter(ctx context.Context, groupID int64, uniqueID, mediaType string, setBy int64) (*Snapshot, error) {
	uniqueID = strings.TrimSpace(uniqueID)
	mediaType = strings.TrimSpace(mediaType)
	if uniqueID == "" || mediaType == "" {
		return nil, errors.New("media filter requires unique id and media type")
	}
	return s.UpdateSettings(ctx, groupID, func(set *Settings) {
		if set.MediaFilters == nil {
			set.MediaFilters = map[string]MediaFilterEntry{}
		}
		set.MediaFilters[uniqueID] = MediaFilterEntry{MediaType: mediaType, SetBy: setBy, UpdatedAt: time.Now().UTC()}
	})
}

func (s *Store) DeleteMediaFilter(ctx context.Context, groupID int64, uniqueID string) (*Snapshot, error) {
	return s.UpdateSettings(ctx, groupID, func(set *Settings) {
		delete(set.MediaFilters, strings.TrimSpace(uniqueID))
	})
}

type MediaFilterListEntry struct {
	FileUniqueID string
	MediaFilterEntry
}

func (s *Store) ListMediaFilters(ctx context.Context, groupID int64) ([]MediaFilterListEntry, error) {
	snap, err := s.Get(ctx, groupID)
	if err != nil {
		return nil, err
	}
	out := make([]MediaFilterListEntry, 0, len(snap.Settings.MediaFilters))
	for id, entry := range snap.Settings.MediaFilters {
		out = append(out, MediaFilterListEntry{FileUniqueID: id, MediaFilterEntry: entry})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].FileUniqueID < out[j].FileUniqueID })
	return out, nil
}
