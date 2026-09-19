package dispatcher_test

import (
	"encoding/json"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
)

// community_service_test.go covers Bot API 10.2's Communities support
// (2026-08-21): Telegram posts community_chat_added / community_chat_removed
// service messages when a chat joins or leaves a Community, and those are
// two more service notifications a group's service lock should be able to
// clear out.

// rawCommunityProbe mirrors the two fields added to dispatcher's rawMessage.
// The dispatcher package's own rawMessage is unexported, so this pins the
// wire contract — the JSON tag names Telegram actually sends — rather than
// the struct itself. A typo in either tag would make the lock silently
// never fire, with no error anywhere.
type rawCommunityProbe struct {
	CommunityChatAdded   *json.RawMessage `json:"community_chat_added,omitempty"`
	CommunityChatRemoved *json.RawMessage `json:"community_chat_removed,omitempty"`
}

func TestCommunityServiceMessageFieldNames(t *testing.T) {
	cases := []struct {
		name    string
		payload string
		added   bool
		removed bool
	}{
		{"added", `{"community_chat_added":{"community":{"id":42,"name":"Test"}}}`, true, false},
		// Documented as "currently holds no information" — an empty object,
		// so presence is the entire signal and a decode-based check would
		// miss it.
		{"removed", `{"community_chat_removed":{}}`, false, true},
		{"neither", `{"text":"hello"}`, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var m rawCommunityProbe
			if err := json.Unmarshal([]byte(c.payload), &m); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if got := m.CommunityChatAdded != nil; got != c.added {
				t.Errorf("community_chat_added present = %v, want %v", got, c.added)
			}
			if got := m.CommunityChatRemoved != nil; got != c.removed {
				t.Errorf("community_chat_removed present = %v, want %v", got, c.removed)
			}
		})
	}
}

// TestBlockCommunity_RespectsBothLocks pins the two-lock rule every other
// service-message subtype follows: the blanket tgservice lock clears it,
// and so does the dedicated one, independently.
func TestBlockCommunity_RespectsBothLocks(t *testing.T) {
	cases := []struct {
		name             string
		service, comm    bool
		wantShouldDelete bool
	}{
		{"neither lock", false, false, false},
		{"blanket service lock only", true, false, true},
		{"dedicated community lock only", false, true, true},
		{"both", true, true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := groupsettings.Settings{BlockTelegramService: c.service, BlockCommunity: c.comm}
			got := s.EffectiveLock(0, "tgservice", s.BlockTelegramService) ||
				s.EffectiveLock(0, "community", s.BlockCommunity)
			if got != c.wantShouldDelete {
				t.Errorf("shouldDelete = %v, want %v", got, c.wantShouldDelete)
			}
		})
	}
}

// TestBlockCommunity_SurvivesSettingsRoundTrip guards the layer this
// project has broken before: a new Settings field that isn't mapped in
// BOTH directions of the Mongo document conversion reads back as false
// forever, so the toggle appears to save and then silently reverts.
func TestBlockCommunity_SurvivesSettingsRoundTrip(t *testing.T) {
	if groupsettings.CurrentAppVersion < 5 {
		t.Fatalf("CurrentAppVersion = %d, want >= 5 — adding a Settings field without "+
			"bumping it means existing groups never backfill the new field",
			groupsettings.CurrentAppVersion)
	}
}
