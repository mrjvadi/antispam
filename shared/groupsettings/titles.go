package groupsettings

import (
	"context"
	"strconv"
	"time"
)

// SetUserTitle inserts or updates a user's custom title in a group (shown
// in /info's "لقب کاربر"). Folded into the group's own settings document
// (see Settings.Titles), so this is a plain UpdateSettings call.
func (s *Store) SetUserTitle(ctx context.Context, groupID, userID, setBy int64, title string) error {
	_, err := s.UpdateSettings(ctx, groupID, func(set *Settings) {
		if set.Titles == nil {
			set.Titles = map[string]TitleEntry{}
		}
		set.Titles[strconv.FormatInt(userID, 10)] = TitleEntry{Title: title, SetBy: setBy, UpdatedAt: time.Now().UTC()}
	})
	return err
}

// ClearUserTitle removes a user's custom title in a group. 2026-08-26 fix
// ("Titleuser { Set / Del / Call }" — the user pointed out Set (تنظیم لقب)
// and Call (لقب) existed but Del never did, so a title once set could
// never be taken back). Clearing one that was never set is not an error —
// the caller's intent ("this user should have no group title") is already
// true.
func (s *Store) ClearUserTitle(ctx context.Context, groupID, userID int64) error {
	_, err := s.UpdateSettings(ctx, groupID, func(set *Settings) {
		delete(set.Titles, strconv.FormatInt(userID, 10))
	})
	return err
}

// GetUserTitle returns a user's custom title in a group. found is false
// (not an error) when no title has ever been set.
func (s *Store) GetUserTitle(ctx context.Context, groupID, userID int64) (title string, found bool, err error) {
	snap, err := s.Get(ctx, groupID)
	if err != nil {
		return "", false, err
	}
	entry, ok := snap.Settings.Titles[strconv.FormatInt(userID, 10)]
	if !ok {
		return "", false, nil
	}
	return entry.Title, true, nil
}
