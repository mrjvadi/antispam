package groupsettings_test

import (
	"strings"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
)

func TestBackupRoundTrip(t *testing.T) {
	settings := groupsettings.Settings{WarnLimit: 5, AntiSpamEnabled: true}
	backup, err := groupsettings.NewBackup(-100123, 7, settings, 42)
	if err != nil {
		t.Fatalf("NewBackup: %v", err)
	}

	blob, err := backup.Marshal()
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	got, err := groupsettings.ParseBackup(blob)
	if err != nil {
		t.Fatalf("ParseBackup: %v", err)
	}
	if got.GroupID != -100123 || got.SourceVersion != 7 || got.Settings.WarnLimit != 5 {
		t.Fatalf("round-trip mismatch: %+v", got)
	}
}

// TestParseBackupRejectsTamperedChecksum is a security regression test —
// plan 008 §8.9 requires backups to be checksummed; editing the settings
// payload without recomputing the checksum must be detected, not silently
// applied to a live group's configuration.
func TestParseBackupRejectsTamperedChecksum(t *testing.T) {
	backup, _ := groupsettings.NewBackup(-100123, 1, groupsettings.Settings{WarnLimit: 3}, 1)
	blob, _ := backup.Marshal()

	tampered := strings.Replace(blob, `"warn_limit": 3`, `"warn_limit": 999`, 1)
	if tampered == blob {
		t.Fatal("test setup broken: replacement did not change the blob")
	}

	if _, err := groupsettings.ParseBackup(tampered); err == nil {
		t.Fatal("expected ParseBackup to reject a tampered checksum, got nil error")
	}
}

func TestParseBackupRejectsUnknownSchemaVersion(t *testing.T) {
	backup, _ := groupsettings.NewBackup(-100123, 1, groupsettings.Settings{}, 1)
	blob, _ := backup.Marshal()
	blob = strings.Replace(blob, `"schema_version": 1`, `"schema_version": 999`, 1)

	if _, err := groupsettings.ParseBackup(blob); err == nil {
		t.Fatal("expected ParseBackup to reject an unknown schema version")
	}
}

func TestDiffBackup(t *testing.T) {
	current := groupsettings.Settings{WarnLimit: 3, AntiSpamEnabled: true}
	incoming := groupsettings.Settings{WarnLimit: 5, AntiSpamEnabled: true}

	diffs, err := groupsettings.DiffBackup(current, incoming)
	if err != nil {
		t.Fatalf("DiffBackup: %v", err)
	}

	found := false
	for _, d := range diffs {
		if d.Field == "warn_limit" {
			found = true
			if d.From != "3" || d.To != "5" {
				t.Fatalf("warn_limit diff = %+v", d)
			}
		}
		if d.Field == "anti_spam_enabled" {
			t.Fatalf("unchanged field anti_spam_enabled should not appear in diff: %+v", d)
		}
	}
	if !found {
		t.Fatal("expected a warn_limit diff entry")
	}
}

func TestDiffBackupNoChanges(t *testing.T) {
	s := groupsettings.Settings{WarnLimit: 3}
	diffs, err := groupsettings.DiffBackup(s, s)
	if err != nil {
		t.Fatalf("DiffBackup: %v", err)
	}
	if len(diffs) != 0 {
		t.Fatalf("expected no diffs for identical settings, got %v", diffs)
	}
}
