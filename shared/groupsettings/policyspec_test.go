package groupsettings

import (
	"reflect"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/models"
)

// TestPolicies_RoundTripsThroughDocConversion covers plan 026 Step 3: a
// Policies map set on Settings must survive settingsFromDoc/docFromSettings
// unchanged — same shape both sides (shared/models.PolicySpec), no
// mirrored Doc type needed (see mongostore.GroupSettingsDoc.Policies's own
// doc comment for why, unlike RulePolicy).
func TestPolicies_RoundTripsThroughDocConversion(t *testing.T) {
	original := Settings{
		Policies: map[models.PolicyKey]models.PolicySpec{
			"media.photo": {
				Enabled: true, Action: models.PolicyActionMute, Duration: 600, Delete: true,
				Exceptions: models.PolicyScope{Users: []int64{111, 222}, Domains: []string{"example.com"}},
			},
			"forward.any": {Enabled: false, Action: models.PolicyActionWarn},
		},
	}

	doc := docFromSettings(-100123, original, 1)
	back := settingsFromDoc(doc)

	if !reflect.DeepEqual(original.Policies, back.Policies) {
		t.Errorf("round trip mismatch:\n  original = %+v\n  back     = %+v", original.Policies, back.Policies)
	}
}

func TestPolicies_NilStaysNilThroughConversion(t *testing.T) {
	doc := docFromSettings(-100123, Settings{}, 1)
	if doc.Policies != nil {
		t.Errorf("docFromSettings: Policies = %+v, want nil", doc.Policies)
	}
	back := settingsFromDoc(doc)
	if back.Policies != nil {
		t.Errorf("settingsFromDoc: Policies = %+v, want nil", back.Policies)
	}
}

func TestBlockFieldsToPolicyKeys_CoversAllThirtyFields(t *testing.T) {
	m := BlockFieldsToPolicyKeys()
	if len(m) != 30 {
		t.Fatalf("BlockFieldsToPolicyKeys() has %d entries, want 30 (24 original + 6 from plan 031)", len(m))
	}

	seenKeys := map[models.PolicyKey]bool{}
	for field, key := range m {
		if field == "" {
			t.Error("empty field name in mapping")
		}
		if key == "" {
			t.Errorf("field %q maps to an empty PolicyKey", field)
		}
		if seenKeys[key] {
			t.Errorf("PolicyKey %q is used by more than one field", key)
		}
		seenKeys[key] = true
	}
}

func TestBlockFieldsToPolicyKeys_ContainsExpectedFields(t *testing.T) {
	m := BlockFieldsToPolicyKeys()
	expected := []string{
		"BlockForwarded", "BlockInlineBots", "BlockFiles", "BlockTelegramService",
		"BlockUnknownBots", "BlockBotAdder", "BlockPublicCommands",
		"BlockPhoto", "BlockVideo", "BlockGif", "BlockSticker", "BlockVoice",
		"BlockAudio", "BlockVideoNote", "BlockPoll", "BlockContact", "BlockLocation",
		"BlockCyrillic", "BlockEnglishText", "BlockPersianText", "BlockZalgo",
		"BlockEmoji", "BlockMention", "BlockDuplicateMsg",
		"BlockDice", "BlockVenue", "BlockGame", "BlockStory", "BlockGiveaway", "BlockChecklist",
	}
	for _, field := range expected {
		if _, ok := m[field]; !ok {
			t.Errorf("BlockFieldsToPolicyKeys() is missing field %q", field)
		}
	}
}
