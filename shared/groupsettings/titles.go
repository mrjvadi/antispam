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
