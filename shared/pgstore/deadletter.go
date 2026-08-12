package pgstore

import "context"

// InsertDeadLetter persists a message that exhausted its consumer's
// MaxDeliver attempts — queryable for investigation/replay (prog.md §20/§33),
// instead of letting JetStream silently drop it.
func (s *Store) InsertDeadLetter(ctx context.Context, subject string, payload []byte, lastErr string) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO dead_letters (subject, payload, last_error) VALUES ($1, $2, $3)
	`, subject, payload, lastErr)
	return err
}
