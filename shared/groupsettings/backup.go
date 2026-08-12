package groupsettings

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"
)

// BackupSchemaVersion is bumped whenever Backup's own shape changes (not
// Settings' shape — Settings already evolves via ordinary additive JSON
// fields) — plan 008 §8.9's "backup versioned و schema-aware".
const BackupSchemaVersion = 1

// Backup is a group's exportable, checksummed settings snapshot (plan 008
// §8.9) — Mongo configuration only, never Redis runtime state, and never a
// secret/token (Settings itself carries none). Deliberately excludes
// admins (a separate Mongo document/concern — restoring settings must
// never silently change who has admin rights) and Filters/Exemptions/
// Titles content stays in Settings as-is since it already lives in the
// same document being backed up.
type Backup struct {
	SchemaVersion int       `json:"schema_version"`
	GroupID       int64     `json:"group_id"`
	SourceVersion int64     `json:"source_version"`
	Checksum      string    `json:"checksum"`
	ExportedAt    time.Time `json:"exported_at"`
	ExportedBy    int64     `json:"exported_by"`
	Settings      Settings  `json:"settings"`
}

// checksumSettings hashes a canonical JSON encoding of s — used both when
// creating a Backup and when verifying one hasn't been tampered with
// (plan 008 §8.9's "checksum/signature").
func checksumSettings(s Settings) (string, error) {
	b, err := json.Marshal(s)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// NewBackup builds a checksummed Backup from the group's current settings.
func NewBackup(groupID, sourceVersion int64, settings Settings, exportedBy int64) (Backup, error) {
	sum, err := checksumSettings(settings)
	if err != nil {
		return Backup{}, err
	}
	return Backup{
		SchemaVersion: BackupSchemaVersion,
		GroupID:       groupID,
		SourceVersion: sourceVersion,
		Checksum:      sum,
		ExportedAt:    time.Now().UTC(),
		ExportedBy:    exportedBy,
		Settings:      settings,
	}, nil
}

// Marshal/ParseBackup round-trip a Backup to/from the plain-text form sent
// as a Telegram message — plain JSON, human-copyable, no binary encoding.
func (b Backup) Marshal() (string, error) {
	out, err := json.MarshalIndent(b, "", "  ")
	return string(out), err
}

// ParseBackup decodes and verifies raw — returns an error if the JSON is
// malformed, the schema version is one this build doesn't understand, or
// the checksum doesn't match the embedded settings (tampered or corrupted
// in transit/copy-paste).
func ParseBackup(raw string) (Backup, error) {
	var b Backup
	if err := json.Unmarshal([]byte(raw), &b); err != nil {
		return Backup{}, fmt.Errorf("invalid backup JSON: %w", err)
	}
	if b.SchemaVersion != BackupSchemaVersion {
		return Backup{}, fmt.Errorf("unsupported backup schema version %d (expected %d)", b.SchemaVersion, BackupSchemaVersion)
	}
	want, err := checksumSettings(b.Settings)
	if err != nil {
		return Backup{}, err
	}
	if want != b.Checksum {
		return Backup{}, fmt.Errorf("backup checksum mismatch — data may be corrupted or edited")
	}
	return b, nil
}

// FieldDiff is one changed field between a backup and the group's current
// live settings — plan 008 §8.9's "restore preview/diff قبل از اعمال".
// Deliberately a coarse top-level diff (not deep struct/map introspection)
// for a first pass — good enough to show an admin what a restore would
// touch without building a general-purpose reflection-based differ.
type FieldDiff struct {
	Field string
	From  string
	To    string
}

// DiffBackup compares backup.Settings against current and returns every
// top-level field that differs, using the same JSON encoding as the
// checksum so the comparison is exactly what will actually change on
// disk. Field-level granularity (not "everything changed") since the
// struct is large and an admin restoring a months-old backup needs to see
// what's actually different, not just that a restore is possible.
func DiffBackup(current, incoming Settings) ([]FieldDiff, error) {
	curJSON, err := toFieldMap(current)
	if err != nil {
		return nil, err
	}
	newJSON, err := toFieldMap(incoming)
	if err != nil {
		return nil, err
	}

	var diffs []FieldDiff
	seen := map[string]bool{}
	for field, curVal := range curJSON {
		seen[field] = true
		newVal, ok := newJSON[field]
		if !ok || curVal != newVal {
			diffs = append(diffs, FieldDiff{Field: field, From: curVal, To: newVal})
		}
	}
	for field, newVal := range newJSON {
		if !seen[field] {
			diffs = append(diffs, FieldDiff{Field: field, From: "", To: newVal})
		}
	}
	return diffs, nil
}

func toFieldMap(s Settings) (map[string]string, error) {
	b, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		out[k] = string(v)
	}
	return out, nil
}
