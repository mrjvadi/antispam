package integration_test

import (
	"context"
	"testing"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// TestRecordBehaviorIncident guards a real live bug found 2026-08-13:
// RecordBehaviorIncident's own SQL used LEAST($2, $3) against
// global_risk_score (DOUBLE PRECISION) with $2=sig.Weight (float64) and
// $3=riskScoreCap, an untyped Go constant that boxed to int through
// database/sql's []any args — lib/pq couldn't resolve a consistent type
// for the LEAST() expression against the double precision column and
// every single call failed with "column \"global_risk_score\" is of type
// double precision but expression is of type text". This has been firing
// on every rule violation since the table was created (confirmed live via
// the worker's own logs — dozens of "behavior-analyzer: record failed"
// warnings during a live anti-spam test), meaning risk scores have never
// actually been persisted. Fixed by giving riskScoreCap an explicit
// float64 type; this test proves the fix against a real Postgres
// instance, not just that the code compiles.
func TestRecordBehaviorIncident(t *testing.T) {
	log := logger.Nop()
	pg, err := pgstore.New(log)
	if err != nil {
		t.Skipf("Postgres not available: %v", err)
	}
	defer pg.Close()
	ctx := context.Background()
	if err := pg.Ping(ctx); err != nil {
		t.Skipf("Postgres not reachable: %v", err)
	}

	db := rawPG(t)
	userID := -(int64(1) << 40) - 12345 // out of real Telegram ID range, won't collide
	groupID := -(int64(1) << 40) - 6789
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM behavior_incidents WHERE user_id = $1`, userID)
		_, _ = db.ExecContext(ctx, `DELETE FROM user_group_behavior WHERE user_id = $1`, userID)
		_, _ = db.ExecContext(ctx, `DELETE FROM user_behavior_profiles WHERE user_id = $1`, userID)
	})

	err = pg.RecordBehaviorIncident(ctx, pgstore.BehaviorIncidentInput{
		UserID:     userID,
		GroupID:    groupID,
		SignalType: "rule_violation",
		Weight:     5.0,
		Severity:   2,
		RuleName:   "test_rule",
	})
	if err != nil {
		t.Fatalf("RecordBehaviorIncident: %v (this is exactly the bug — LEAST($2,$3) against global_risk_score DOUBLE PRECISION)", err)
	}

	var globalScore float64
	if err := db.QueryRowContext(ctx, `SELECT global_risk_score FROM user_behavior_profiles WHERE user_id = $1`, userID).Scan(&globalScore); err != nil {
		t.Fatalf("querying global_risk_score: %v", err)
	}
	if globalScore != 5.0 {
		t.Errorf("global_risk_score = %v, want 5.0", globalScore)
	}

	var groupScore float64
	if err := db.QueryRowContext(ctx, `SELECT risk_score FROM user_group_behavior WHERE user_id = $1 AND group_id = $2`, userID, groupID).Scan(&groupScore); err != nil {
		t.Fatalf("querying group risk_score: %v", err)
	}
	if groupScore != 5.0 {
		t.Errorf("group risk_score = %v, want 5.0", groupScore)
	}

	// A second incident must accumulate, not overwrite, and respect the cap.
	if err := pg.RecordBehaviorIncident(ctx, pgstore.BehaviorIncidentInput{
		UserID: userID, GroupID: groupID, SignalType: "rule_violation", Weight: 5.0, Severity: 2, RuleName: "test_rule",
	}); err != nil {
		t.Fatalf("second RecordBehaviorIncident: %v", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT global_risk_score FROM user_behavior_profiles WHERE user_id = $1`, userID).Scan(&globalScore); err != nil {
		t.Fatalf("querying global_risk_score after second incident: %v", err)
	}
	if globalScore != 10.0 {
		t.Errorf("global_risk_score after 2 incidents = %v, want 10.0", globalScore)
	}
}
