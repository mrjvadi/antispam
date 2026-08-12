// rulefeedback.go implements plan 009 §15.2's PostgreSQL workflow/history
// half of the Rule Repository v1: rule_feedback and rule_activation_history.
// Rule *configuration* lives in MongoDB (shared/mongostore's
// rule_definitions); these tables reference it by plain rule_id/rule_version
// (TEXT/INT), not a distributed transaction, per the plan's own instruction.
//
// Infrastructure only this pass — no production call site (Review Queue
// approve/dismiss, admin manual actions, reversals) writes to these yet.
// Wiring feedback capture into those live paths is a separate follow-up,
// same "foundation before wiring" discipline as action_executions
// (actionexecutions.go).
package pgstore

import (
	"context"
	"database/sql"
	"time"
)

// RuleFeedbackSource enumerates plan 009 §16.2's feedback sources.
type RuleFeedbackSource string

const (
	FeedbackReviewApprove     RuleFeedbackSource = "review_approve"
	FeedbackReviewDismiss     RuleFeedbackSource = "review_dismiss"
	FeedbackAdminManual       RuleFeedbackSource = "admin_manual"
	FeedbackReversal          RuleFeedbackSource = "reversal"
	FeedbackExplicitException RuleFeedbackSource = "explicit_exception"
	FeedbackExplicitCreate    RuleFeedbackSource = "explicit_create"
	FeedbackReportOutcome     RuleFeedbackSource = "report_outcome"
)

// RuleFeedbackOutcome is the coarse positive/negative signal a Source maps
// to — e.g. a review-queue approve is positive (the rule was right), a
// dismiss is negative (a false positive).
type RuleFeedbackOutcome string

const (
	FeedbackPositive RuleFeedbackOutcome = "positive"
	FeedbackNegative RuleFeedbackOutcome = "negative"
)

// RuleFeedback is one row of rule_feedback.
type RuleFeedback struct {
	ID          int64
	RuleID      string
	RuleVersion int
	GroupID     int64
	Source      RuleFeedbackSource
	Outcome     RuleFeedbackOutcome
	MessageID   int64
	UserID      int64
	Detail      string
	CreatedAt   time.Time
}

// RecordRuleFeedback inserts one feedback row and returns its id.
func (s *Store) RecordRuleFeedback(ctx context.Context, f RuleFeedback) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO rule_feedback (rule_id, rule_version, group_id, source, outcome, message_id, user_id, detail)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING id
	`, f.RuleID, f.RuleVersion, nullInt64(f.GroupID), f.Source, f.Outcome, nullInt64(f.MessageID), nullInt64(f.UserID), nullString(f.Detail)).Scan(&id)
	return id, err
}

// ListRuleFeedback returns a rule (version)'s newest-first feedback rows,
// capped at limit — the raw data a future dismissal-rate aggregation query
// (mirroring recommendations.go's GetRuleFalsePositiveStats for phase
// 3F/4's built-in heuristic rules) would run against for dynamic rules.
func (s *Store) ListRuleFeedback(ctx context.Context, ruleID string, limit int) ([]RuleFeedback, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, rule_id, rule_version, group_id, source, outcome, message_id, user_id, detail, created_at
		FROM rule_feedback
		WHERE rule_id = $1
		ORDER BY created_at DESC
		LIMIT $2
	`, ruleID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []RuleFeedback
	for rows.Next() {
		var f RuleFeedback
		var groupID, messageID, userID sql.NullInt64
		var detail sql.NullString
		if err := rows.Scan(&f.ID, &f.RuleID, &f.RuleVersion, &groupID, &f.Source, &f.Outcome, &messageID, &userID, &detail, &f.CreatedAt); err != nil {
			return nil, err
		}
		f.GroupID = groupID.Int64
		f.MessageID = messageID.Int64
		f.UserID = userID.Int64
		f.Detail = detail.String
		out = append(out, f)
	}
	return out, rows.Err()
}

// RuleActivation is one row of rule_activation_history — plan 009 §16.1's
// lifecycle state machine transition log. This package doesn't validate
// that FromStatus->ToStatus is a legal transition; it only records what
// happened, same "no hidden or hand-authored enforcement inside a plain
// storage layer" split used throughout this codebase.
type RuleActivation struct {
	ID          int64
	RuleID      string
	RuleVersion int
	GroupID     int64 // 0/absent for global or federation-scoped rules
	FromStatus  string
	ToStatus    string
	Actor       string // "system" or an admin user_id as text
	Reason      string
	CreatedAt   time.Time
}

// RecordRuleActivation inserts one transition row and returns its id.
func (s *Store) RecordRuleActivation(ctx context.Context, a RuleActivation) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO rule_activation_history (rule_id, rule_version, group_id, from_status, to_status, actor, reason)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id
	`, a.RuleID, a.RuleVersion, nullInt64(a.GroupID), nullString(a.FromStatus), a.ToStatus, a.Actor, nullString(a.Reason)).Scan(&id)
	return id, err
}

// ListRuleActivationHistory returns a rule (version)'s newest-first
// transition history, capped at limit.
func (s *Store) ListRuleActivationHistory(ctx context.Context, ruleID string, limit int) ([]RuleActivation, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, rule_id, rule_version, group_id, from_status, to_status, actor, reason, created_at
		FROM rule_activation_history
		WHERE rule_id = $1
		ORDER BY created_at DESC
		LIMIT $2
	`, ruleID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []RuleActivation
	for rows.Next() {
		var a RuleActivation
		var groupID sql.NullInt64
		var fromStatus, reason sql.NullString
		if err := rows.Scan(&a.ID, &a.RuleID, &a.RuleVersion, &groupID, &fromStatus, &a.ToStatus, &a.Actor, &reason, &a.CreatedAt); err != nil {
			return nil, err
		}
		a.GroupID = groupID.Int64
		a.FromStatus = fromStatus.String
		a.Reason = reason.String
		out = append(out, a)
	}
	return out, rows.Err()
}
