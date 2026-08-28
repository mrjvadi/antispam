package pgstore

import (
	"context"
	"database/sql"
	"errors"
)

// systemflags.go: a tiny generic key/value store for fleet-wide on/off
// switches — see db/migrations/027_system_flags.sql. The first (and so
// far only) consumer is FlagGlobalAutomationPause, checked by
// action-worker before executing any automated (RuleName != "")
// ActionRequest — see cmdhandler/globaladmin.go's /globalpause and
// actionworker/worker.go's handle().

// FlagGlobalAutomationPause is the system_flags key /globalpause and
// /globalresume write, and action-worker reads before running an
// automated action.
const FlagGlobalAutomationPause = "global_automation_pause"

// GetSystemFlag returns a flag's current value, false (not an error) when
// the row doesn't exist yet — every flag defaults to "off" until someone
// explicitly sets it.
func (s *Store) GetSystemFlag(ctx context.Context, key string) (bool, error) {
	var value bool
	err := s.db.QueryRowContext(ctx, `SELECT value FROM system_flags WHERE key = $1`, key).Scan(&value)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	return value, nil
}

// SetSystemFlag upserts a flag's value, recording who last changed it.
func (s *Store) SetSystemFlag(ctx context.Context, key string, value bool, updatedBy int64) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO system_flags (key, value, updated_by, updated_at)
		VALUES ($1, $2, $3, now())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_by = EXCLUDED.updated_by, updated_at = now()
	`, key, value, updatedBy)
	return err
}
