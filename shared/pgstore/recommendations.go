package pgstore

import "context"

// RuleStat is one rule's real-world false-positive rate in a group,
// computed from review_queue's resolved entries (phase 4, prog.md §32) —
// approved means the flagged rule was right, dismissed means it wasn't.
type RuleStat struct {
	RuleName      string
	Total         int
	Dismissed     int
	DismissalRate float64
}

// GetRuleFalsePositiveStats returns every rule whose dismissal rate in
// this group is at or above minDismissalRate, based on at least
// minSamples resolved review_queue entries — the two floors exist so a
// rule never gets recommended off a couple of unlucky data points.
func (s *Store) GetRuleFalsePositiveStats(ctx context.Context, groupID int64, minSamples int, minDismissalRate float64) ([]RuleStat, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT
			rule_name,
			COUNT(*) AS total,
			COUNT(*) FILTER (WHERE status = 'dismissed') AS dismissed
		FROM review_queue
		WHERE group_id = $1 AND status IN ('approved', 'dismissed') AND rule_name IS NOT NULL
		GROUP BY rule_name
		HAVING COUNT(*) >= $2
		   AND COUNT(*) FILTER (WHERE status = 'dismissed')::float / COUNT(*) >= $3
		ORDER BY dismissed DESC
	`, groupID, minSamples, minDismissalRate)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var stats []RuleStat
	for rows.Next() {
		var s RuleStat
		if err := rows.Scan(&s.RuleName, &s.Total, &s.Dismissed); err != nil {
			return nil, err
		}
		if s.Total > 0 {
			s.DismissalRate = float64(s.Dismissed) / float64(s.Total)
		}
		stats = append(stats, s)
	}
	return stats, rows.Err()
}

// CountRuleRecommendations is a cheap count for /panel's home-menu badge.
func (s *Store) CountRuleRecommendations(ctx context.Context, groupID int64, minSamples int, minDismissalRate float64) (int64, error) {
	stats, err := s.GetRuleFalsePositiveStats(ctx, groupID, minSamples, minDismissalRate)
	return int64(len(stats)), err
}
