package groupsettings

import (
	"reflect"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/mongostore"
)

// doc_roundtrip_test.go covers settingsFromDoc(docFromSettings(...)) for
// ChatStatus and the new MessageLifetime* fields (plan 015 Phase B item 3)
// — the top-level Settings<->GroupSettingsDoc mapping, not just a single
// field's own converter pair (rulepolicy_test.go's kind of test already
// covered that narrower case, and would NOT have caught this).
//
// This exists because of a real bug found while adding the MessageLifetime
// wiring (2026-08-07): ChatStatus (plan 050) was set on an in-memory
// Settings value by action-worker's chat_status_sweep, but was never
// mapped into mongostore.GroupSettingsDoc at all — docFromSettings silently
// dropped it, and the very next reload (which reads back from Mongo, not
// from memory) discarded it again. The whole feature was a no-op past a
// single in-memory mutation, and nothing caught it because no test
// exercised the full Settings->Doc->Settings round trip for that field.

func TestChatStatus_RoundTripsThroughSettingsDocConversion(t *testing.T) {
	original := Settings{
		ChatStatus: &ChatStatus{
			JoinByRequest:                true,
			HasVisibleHistory:            true,
			SlowModeDelay:                30,
			HasAggressiveAntiSpamEnabled: true,
			UnrestrictBoostCount:         5,
			UpdatedAt:                    1735689600,
		},
	}

	doc := docFromSettings(1, original, 1)
	back := settingsFromDoc(doc)

	if !reflect.DeepEqual(original.ChatStatus, back.ChatStatus) {
		t.Errorf("ChatStatus round trip mismatch:\n  original = %+v\n  back     = %+v", original.ChatStatus, back.ChatStatus)
	}
}

func TestChatStatus_NilStaysNilThroughSettingsDocConversion(t *testing.T) {
	doc := docFromSettings(1, Settings{}, 1)
	if doc.ChatStatus != nil {
		t.Errorf("docFromSettings with nil ChatStatus produced a non-nil doc field: %+v", doc.ChatStatus)
	}
	back := settingsFromDoc(doc)
	if back.ChatStatus != nil {
		t.Errorf("settingsFromDoc round trip produced a non-nil ChatStatus from a nil source: %+v", back.ChatStatus)
	}
}

func TestMessageLifetimeFields_RoundTripThroughSettingsDocConversion(t *testing.T) {
	secs := 60
	deferral := 300
	original := Settings{
		MessageLifetimeDefault: &MessageLifetimePolicy{Mode: LifetimeDeleteAfter, DeleteAfterSeconds: &secs},
		MessageLifetimeSurfaces: map[MessageSurface]MessageLifetimePolicy{
			SurfaceModerationNotice: {Mode: LifetimeDeleteAfter, DeleteAfterSeconds: &secs},
			SurfacePanel:            {Mode: LifetimeSession, MaxDeferralSeconds: &deferral},
			SurfaceRules:            {Mode: LifetimeKeep},
		},
	}

	doc := docFromSettings(1, original, 1)
	if doc.MessageLifetimeSchemaVersion != CurrentMessageLifetimeSchemaVersion {
		t.Errorf("docFromSettings: MessageLifetimeSchemaVersion = %d, want %d (data was configured)", doc.MessageLifetimeSchemaVersion, CurrentMessageLifetimeSchemaVersion)
	}

	back := settingsFromDoc(doc)
	if !reflect.DeepEqual(original.MessageLifetimeDefault, back.MessageLifetimeDefault) {
		t.Errorf("MessageLifetimeDefault round trip mismatch:\n  original = %+v\n  back     = %+v", original.MessageLifetimeDefault, back.MessageLifetimeDefault)
	}
	if !reflect.DeepEqual(original.MessageLifetimeSurfaces, back.MessageLifetimeSurfaces) {
		t.Errorf("MessageLifetimeSurfaces round trip mismatch:\n  original = %+v\n  back     = %+v", original.MessageLifetimeSurfaces, back.MessageLifetimeSurfaces)
	}
}

func TestMessageLifetimeFields_UnconfiguredGroupWritesVersionZero(t *testing.T) {
	doc := docFromSettings(1, Settings{}, 1)
	if doc.MessageLifetimeSchemaVersion != 0 {
		t.Errorf("an unconfigured group must write schema version 0 (byte-identical to a pre-plan-015 doc), got %d", doc.MessageLifetimeSchemaVersion)
	}
	if doc.MessageLifetimeDefault != nil || doc.MessageLifetimeSurfaces != nil {
		t.Errorf("an unconfigured group must write nil lifetime fields, got default=%+v surfaces=%+v", doc.MessageLifetimeDefault, doc.MessageLifetimeSurfaces)
	}
}

// TestMessageLifetimeFields_UnknownSchemaVersionDegradesToUnconfigured
// proves the fail-closed behavior CurrentMessageLifetimeSchemaVersion's doc
// comment promises: a doc whose recorded version this build doesn't
// recognize must never be decoded and potentially misread.
func TestMessageLifetimeFields_UnknownSchemaVersionDegradesToUnconfigured(t *testing.T) {
	secs := 60
	doc := mongostore.GroupSettingsDoc{
		GroupID:                      1,
		MessageLifetimeSchemaVersion: CurrentMessageLifetimeSchemaVersion + 1, // a future/unknown shape
		MessageLifetimeDefault:       &mongostore.MessageLifetimePolicyDoc{Mode: "delete_after", DeleteAfterSeconds: &secs},
	}

	got := settingsFromDoc(doc)
	if got.MessageLifetimeDefault != nil {
		t.Errorf("an unrecognized schema version must degrade to nil, got %+v", got.MessageLifetimeDefault)
	}
	if got.MessageLifetimeSurfaces != nil {
		t.Errorf("an unrecognized schema version must degrade to nil surfaces, got %+v", got.MessageLifetimeSurfaces)
	}
}
