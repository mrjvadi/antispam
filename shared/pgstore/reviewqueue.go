package pgstore

import (
	"context"
	"time"
)

// ReviewQueueEntry is one Quarantine / Review Queue row (phase 3K, prog.md
// §45) — a medium-confidence Violation held for admin approval instead of
// an automatic action. Mirrors AuditEntry's shape/conventions.
type ReviewQueueEntry struct {
	ID            int64
	GroupID       int64
	UserID        int64
	MessageID     int64
	ViolationType string
	RuleName      string
	RuleVersion   string
	Detail        string
	Severity      int
	Confidence    *float64
	Status        string // "pending" | "approved" | "dismissed"
	CreatedAt     time.Time
	ResolvedAt    *time.Time
	// ResolvedBy is NULL for every still-pending entry (resolved_by is
	// only set by ResolveReviewQueueEntry's UPDATE) — a pointer, same
	// convention as ResolvedAt right above it. Was previously a bare
	// int64, which made every scan of a pending row (i.e. every call to
	// ListPendingReviewQueue, since it filters on status = 'pending')
	// fail with "converting NULL to int64 is unsupported" — the panel's
	// صف بازبینی list was silently empty for any group with real pending
	// entries from the day this shipped (its caller checks err == nil
	// before using the result, so the failure never surfaced as a
	// visible error either). Found live-testing an unrelated change.
	ResolvedBy *int64
}

// AddReviewQueueEntry inserts one pending entry and returns its id.
// Defensively ensures groups(id) exists first — review_queue.group_id is
// a real foreign key, and message-analyzer (this method's only caller)
// has no group-existence guarantee of its own; it relies entirely on
// dispatcher's recordGroupMember having already run earlier in the same
// message's pipeline, which holds today but isn't a guarantee this method
// should depend on silently (see prog.md architecture-review notes).
func (s *Store) AddReviewQueueEntry(ctx context.Context, e ReviewQueueEntry) (int64, error) {
	if err := s.UpsertGroup(ctx, e.GroupID, "", ""); err != nil {
		return 0, err
	}

	var id int64
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO review_queue (
			group_id, user_id, message_id, violation_type, rule_name, rule_version, detail, severity, confidence
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING id
	`,
		e.GroupID, e.UserID, e.MessageID, e.ViolationType, nullString(e.RuleName), nullString(e.RuleVersion), e.Detail, e.Severity, e.Confidence,
	).Scan(&id)
	return id, err
}

// ListPendingReviewQueue returns a group's oldest-first pending entries,
// capped at limit — backs /panel's صف بازبینی section.
func (s *Store) ListPendingReviewQueue(ctx context.Context, groupID int64, limit int) ([]ReviewQueueEntry, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, group_id, user_id, message_id, violation_type, rule_name, rule_version, detail, severity, confidence, status, created_at, resolved_at, resolved_by
		FROM review_queue
		WHERE group_id = $1 AND status = 'pending'
		ORDER BY created_at ASC
		LIMIT $2
	`, groupID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var entries []ReviewQueueEntry
	for rows.Next() {
		var e ReviewQueueEntry
		var ruleName, ruleVersion *string
		if err := rows.Scan(&e.ID, &e.GroupID, &e.UserID, &e.MessageID, &e.ViolationType, &ruleName, &ruleVersion, &e.Detail, &e.Severity, &e.Confidence, &e.Status, &e.CreatedAt, &e.ResolvedAt, &e.ResolvedBy); err != nil {
			return nil, err
		}
		if ruleName != nil {
			e.RuleName = *ruleName
		}
		if ruleVersion != nil {
			e.RuleVersion = *ruleVersion
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

// ListReviewQueueForUser returns one user's most-recent review_queue
// entries in a group, any status — backs /violations (plan 008 §8.3),
// unlike ListPendingReviewQueue above which is group-wide and pending-only.
func (s *Store) ListReviewQueueForUser(ctx context.Context, groupID, userID int64, limit int) ([]ReviewQueueEntry, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, group_id, user_id, message_id, violation_type, rule_name, rule_version, detail, severity, confidence, status, created_at, resolved_at, resolved_by
		FROM review_queue
		WHERE group_id = $1 AND user_id = $2
		ORDER BY created_at DESC
		LIMIT $3
	`, groupID, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var entries []ReviewQueueEntry
	for rows.Next() {
		var e ReviewQueueEntry
		var ruleName, ruleVersion *string
		if err := rows.Scan(&e.ID, &e.GroupID, &e.UserID, &e.MessageID, &e.ViolationType, &ruleName, &ruleVersion, &e.Detail, &e.Severity, &e.Confidence, &e.Status, &e.CreatedAt, &e.ResolvedAt, &e.ResolvedBy); err != nil {
			return nil, err
		}
		if ruleName != nil {
			e.RuleName = *ruleName
		}
		if ruleVersion != nil {
			e.RuleVersion = *ruleVersion
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

// CountPendingReviewQueue is a cheap count for /panel's home-menu badge,
// without materializing the full list.
func (s *Store) CountPendingReviewQueue(ctx context.Context, groupID int64) (int64, error) {
	var count int64
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM review_queue WHERE group_id = $1 AND status = 'pending'`, groupID).Scan(&count)
	return count, err
}

// ResolveReviewQueueEntry marks a pending entry approved or dismissed and
// returns the resolved row so the caller (command-handler's panel, for
// "approved") can rebuild the original Violation and act on it.
func (s *Store) ResolveReviewQueueEntry(ctx context.Context, id, resolvedBy int64, status string) (ReviewQueueEntry, error) {
	var e ReviewQueueEntry
	var ruleName, ruleVersion *string
	err := s.db.QueryRowContext(ctx, `
		UPDATE review_queue
		SET status = $2, resolved_at = now(), resolved_by = $3
		WHERE id = $1 AND status = 'pending'
		RETURNING id, group_id, user_id, message_id, violation_type, rule_name, rule_version, detail, severity, confidence, status, created_at, resolved_at, resolved_by
	`, id, status, resolvedBy).Scan(&e.ID, &e.GroupID, &e.UserID, &e.MessageID, &e.ViolationType, &ruleName, &ruleVersion, &e.Detail, &e.Severity, &e.Confidence, &e.Status, &e.CreatedAt, &e.ResolvedAt, &e.ResolvedBy)
	if ruleName != nil {
		e.RuleName = *ruleName
	}
	if ruleVersion != nil {
		e.RuleVersion = *ruleVersion
	}
	return e, err
}
