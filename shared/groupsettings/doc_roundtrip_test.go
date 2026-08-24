package groupsettings

import (
	"reflect"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/bson"

	"github.com/mrjvadi/antispamV2/shared/mongostore"
)

// TestZeroSettings_EveryPlainFieldExplicitlyPersisted guards a real
// live-testing incident (2026-08-13): the user directly asked for
// "everything defined in the source" to actually land in the database,
// having repeatedly inspected group_settings via mongosh and found most
// lock/settings fields simply absent — not because /setup didn't set
// them (it always has, since Settings{} zero-initializes every unlisted
// field), but because mongostore.GroupSettingsDoc's bson tags had
// `omitempty` on every one of them, silently stripping every `false`/`0`
// value before it ever reached Mongo. A round-trip test alone can't catch
// this class of bug — Go's zero value decodes identically whether the
// key was absent or explicitly present as false/0 — so this marshals the
// doc to real BSON and checks the encoded map directly.
func TestZeroSettings_EveryPlainFieldExplicitlyPersisted(t *testing.T) {
	doc := docFromSettings(1, Settings{}, 1)

	raw, err := bson.Marshal(doc)
	if err != nil {
		t.Fatalf("bson.Marshal: %v", err)
	}
	var m bson.M
	if err := bson.Unmarshal(raw, &m); err != nil {
		t.Fatalf("bson.Unmarshal: %v", err)
	}

	mustBePresent := []string{
		"anti_spam_enabled", "nsfw_scan_enabled", "cross_group_enabled", "warn_limit",
		"block_forwarded", "block_inline_bots", "block_files", "block_telegram_service",
		"block_unknown_bots", "block_bot_adder", "block_public_commands", "welcome_enabled",
		"language", "dry_run_enabled",
		"block_photo", "block_video", "block_gif", "block_sticker", "block_voice",
		"block_audio", "block_video_note", "block_poll", "block_contact", "block_location",
		"block_dice", "block_venue", "block_game", "block_story", "block_giveaway", "block_checklist",
		"block_cyrillic", "block_english_text", "block_persian_text", "block_zalgo",
		"block_emoji", "block_mention", "block_duplicate_msg",
		"captcha_enabled", "skip_verified_users", "forced_add_enabled", "forced_add_count",
		"night_mode_enabled", "night_mode_start_hour", "night_mode_end_hour",
		"points_enabled", "points_per_message", "points_cooldown_secs", "points_per_level",
		"goodbye_enabled", "delete_disabled_invocations",
	}
	for _, key := range mustBePresent {
		if _, ok := m[key]; !ok {
			t.Errorf("key %q missing from marshaled BSON — a false/0 value must still persist explicitly, not be omitted", key)
		}
	}
}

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
			// Permissions (2026-08-15): the exact same silent-drop bug class
			// this test file's own doc comment describes, found again for a
			// new ChatStatus field before it could repeat — guards
			// chatPermissionsSnapshotFromDoc/chatPermissionsSnapshotToDoc.
			Permissions: &ChatPermissionsSnapshot{
				CanSendMessages: true,
				CanSendPhotos:   true,
				CanInviteUsers:  true,
			},
		},
	}

	doc := docFromSettings(1, original, 1)
	back := settingsFromDoc(doc)

	if !reflect.DeepEqual(original.ChatStatus, back.ChatStatus) {
		t.Errorf("ChatStatus round trip mismatch:\n  original = %+v\n  back     = %+v", original.ChatStatus, back.ChatStatus)
	}
}

func TestMediaFiltersRoundTripWithoutUsingTelegramIDAsBSONFieldName(t *testing.T) {
	when := time.Unix(123, 0).UTC()
	original := Settings{MediaFilters: map[string]MediaFilterEntry{
		"telegram-unique.id": {MediaType: "sticker", SetBy: 42, UpdatedAt: when},
	}}
	doc := docFromSettings(1, original, 1)
	if len(doc.MediaFilters) != 1 || doc.MediaFilters[0].FileUniqueID != "telegram-unique.id" {
		t.Fatalf("media filter must be stored as a typed array entry, got %+v", doc.MediaFilters)
	}
	back := settingsFromDoc(doc)
	if !reflect.DeepEqual(original.MediaFilters, back.MediaFilters) {
		t.Fatalf("media filters round trip mismatch: original=%+v back=%+v", original.MediaFilters, back.MediaFilters)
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

func TestBotMessageLifecycleSettingsRoundTripAndLegacyDefaults(t *testing.T) {
	autoDelete := 75
	original := Settings{AutoDeleteSecs: &autoDelete, BotMessageDedupSecs: 45, CommandCleanupSecs: 120}
	doc := docFromSettings(1, original, 1)
	if doc.BotMessageDedupSecs == nil || doc.CommandCleanupSecs == nil {
		t.Fatal("message lifecycle settings must be explicitly persisted in Mongo")
	}
	back := settingsFromDoc(doc)
	if back.AutoDeleteSecs == nil || *back.AutoDeleteSecs != 75 || back.BotMessageDedupSecs != 45 || back.CommandCleanupSecs != 120 {
		t.Fatalf("round trip mismatch: %+v", back)
	}

	legacy := settingsFromDoc(mongostore.GroupSettingsDoc{})
	if legacy.AutoDeleteSecs == nil || *legacy.AutoDeleteSecs != DefaultAutoDeleteSecs ||
		legacy.BotMessageDedupSecs != DefaultBotMessageDedupSecs || legacy.CommandCleanupSecs != DefaultCommandCleanupSecs {
		t.Fatalf("legacy document defaults mismatch: %+v", legacy)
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
