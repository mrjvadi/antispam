package groupsettings

import "testing"

// TestApplyVersionMigrations_ResetsLegacyAutoDeleteDefault pins the real
// live bug found 2026-08-29: DefaultAutoDeleteSecs changed 180 -> 0 (keep
// forever) because every ActionSendMessage — including /start's own
// reply — was being auto-deleted after 3 minutes by default, something
// no admin ever opted into. Existing groups already had 180 explicitly
// persisted (it was the default at the time they were created/last
// written), so a bare constant change alone would not fix them — this
// migration resets that specific stale value back to unset (inherit the
// new "keep" default) on any group whose stored AppVersion predates 9.
func TestApplyVersionMigrations_ResetsLegacyAutoDeleteDefault(t *testing.T) {
	old := legacyAutoDeleteSecsPre20260829

	t.Run("stale default gets reset", func(t *testing.T) {
		secs := old
		s := &Settings{AutoDeleteSecs: &secs}
		applyVersionMigrations(8, s)
		if s.AutoDeleteSecs != nil {
			t.Errorf("AutoDeleteSecs = %v, want nil (reset)", *s.AutoDeleteSecs)
		}
	})

	t.Run("a genuinely customized value is left untouched", func(t *testing.T) {
		secs := 90
		s := &Settings{AutoDeleteSecs: &secs}
		applyVersionMigrations(8, s)
		if s.AutoDeleteSecs == nil || *s.AutoDeleteSecs != 90 {
			t.Errorf("AutoDeleteSecs = %v, want unchanged 90", s.AutoDeleteSecs)
		}
	})

	t.Run("already-unset stays unset", func(t *testing.T) {
		s := &Settings{}
		applyVersionMigrations(8, s)
		if s.AutoDeleteSecs != nil {
			t.Errorf("AutoDeleteSecs = %v, want nil", *s.AutoDeleteSecs)
		}
	})

	t.Run("a document already at version 9+ is not touched again", func(t *testing.T) {
		secs := old
		s := &Settings{AutoDeleteSecs: &secs}
		applyVersionMigrations(9, s)
		if s.AutoDeleteSecs == nil || *s.AutoDeleteSecs != old {
			t.Errorf("AutoDeleteSecs = %v, want unchanged %d (migration already applied at v9)", s.AutoDeleteSecs, old)
		}
	})
}
