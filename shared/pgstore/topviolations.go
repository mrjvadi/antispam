package pgstore

import "context"

// RuleViolationCount is one rule's fleet-wide trigger count over a recent
// window — backs superpanel's dashboard "top violation types this week"
// health-snapshot line (2026-08-25 task).
type RuleViolationCount struct {
	RuleName string
	Count    int64
}

// GetTopViolationRules returns the most-triggered rule_name values in
// audit_log over the last 7 days, most frequent first. Reuses the same
// audit_log table and rule_name/created_at columns already read elsewhere
// (see learning.go's own audit_log rule_name aggregates, reviewqueue.go) —
// no new aggregation infra, just a narrower GROUP BY over an existing,
// already-indexed table.
func (s *Store) GetTopViolationRules(ctx context.Context, limit int) ([]RuleViolationCount, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT rule_name, COUNT(*) AS cnt
		FROM audit_log
		WHERE created_at > now() - interval '7 days'
		  AND rule_name IS NOT NULL AND rule_name <> ''
		GROUP BY rule_name
		ORDER BY cnt DESC
		LIMIT $1
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []RuleViolationCount
	for rows.Next() {
		var r RuleViolationCount
		if err := rows.Scan(&r.RuleName, &r.Count); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
