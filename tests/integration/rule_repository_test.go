package integration_test

import (
	"context"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/mongostore"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
)

// TestRuleDefinitionLifecycle covers plan 009 §15.1's Rule Repository v1
// Mongo store — infrastructure only this pass (see
// shared/mongostore/ruledefinitions.go's own doc comment: no Dynamic Rule
// DSL/compiler exists yet, and no live Rule Engine consumer reads this
// collection).
func TestRuleDefinitionLifecycle(t *testing.T) {
	mongo := mongostoreForIntegration(t)
	ctx := t.Context()

	ruleID := "test-rule-repo:cyrillic-heavy"

	if err := mongo.CreateRuleDefinition(ctx, ruleID, "Cyrillic-heavy text", mongostore.RuleScopeGroup, -1009000001, `{"op":"contains_script","value":"cyrillic"}`, "admin:1"); err != nil {
		t.Fatalf("CreateRuleDefinition: %v", err)
	}

	doc, err := mongo.GetRuleDefinition(ctx, ruleID)
	if err != nil {
		t.Fatalf("GetRuleDefinition: %v", err)
	}
	if doc == nil {
		t.Fatal("GetRuleDefinition: got nil, want the just-created doc")
	}
	if len(doc.Versions) != 1 || doc.Versions[0].Status != mongostore.RuleVersionCandidate {
		t.Fatalf("got %+v, want exactly one candidate version", doc.Versions)
	}
	if doc.ActiveVersion != 0 {
		t.Fatalf("ActiveVersion = %d, want 0 (nothing active yet)", doc.ActiveVersion)
	}

	v2, err := mongo.AddRuleVersion(ctx, ruleID, `{"op":"contains_script","value":"cyrillic","threshold":0.3}`, "admin:1")
	if err != nil {
		t.Fatalf("AddRuleVersion: %v", err)
	}
	if v2 != 2 {
		t.Fatalf("AddRuleVersion returned version %d, want 2", v2)
	}

	if err := mongo.SetVersionStatus(ctx, ruleID, v2, mongostore.RuleVersionActive); err != nil {
		t.Fatalf("SetVersionStatus: %v", err)
	}
	if err := mongo.SetActiveVersion(ctx, ruleID, v2); err != nil {
		t.Fatalf("SetActiveVersion: %v", err)
	}

	doc, err = mongo.GetRuleDefinition(ctx, ruleID)
	if err != nil {
		t.Fatalf("GetRuleDefinition (after activation): %v", err)
	}
	if doc.ActiveVersion != 2 {
		t.Fatalf("ActiveVersion = %d, want 2", doc.ActiveVersion)
	}
	if len(doc.Versions) != 2 {
		t.Fatalf("got %d versions, want 2 (first version must stay immutable, not be replaced)", len(doc.Versions))
	}
	if doc.Versions[0].Status != mongostore.RuleVersionCandidate {
		t.Errorf("version 1 status = %s, want unchanged 'candidate'", doc.Versions[0].Status)
	}
	if doc.Versions[1].Status != mongostore.RuleVersionActive {
		t.Errorf("version 2 status = %s, want 'active'", doc.Versions[1].Status)
	}

	list, err := mongo.ListRuleDefinitionsByScope(ctx, mongostore.RuleScopeGroup, -1009000001)
	if err != nil {
		t.Fatalf("ListRuleDefinitionsByScope: %v", err)
	}
	found := false
	for _, d := range list {
		if d.RuleID == ruleID {
			found = true
		}
	}
	if !found {
		t.Error("ListRuleDefinitionsByScope did not include the just-created rule")
	}
}

// TestRuleFeedbackAndActivationHistory covers plan 009 §15.2's PostgreSQL
// workflow tables — infrastructure only, no production writer exists yet
// (see shared/pgstore/rulefeedback.go's own doc comment).
func TestRuleFeedbackAndActivationHistory(t *testing.T) {
	log := logger.Nop()
	pg, err := pgstore.New(log)
	if err != nil {
		t.Skipf("Postgres not available: %v", err)
	}
	defer pg.Close()
	if err := pg.Ping(context.Background()); err != nil {
		t.Skipf("Postgres not reachable: %v", err)
	}

	ctx := context.Background()
	ruleID := "test-rule-repo:english-heavy"
	t.Cleanup(func() {
		db := rawPG(t)
		_, _ = db.ExecContext(ctx, `DELETE FROM rule_feedback WHERE rule_id = $1`, ruleID)
		_, _ = db.ExecContext(ctx, `DELETE FROM rule_activation_history WHERE rule_id = $1`, ruleID)
	})

	id, err := pg.RecordRuleFeedback(ctx, pgstore.RuleFeedback{
		RuleID: ruleID, RuleVersion: 1, GroupID: -1009000002,
		Source: pgstore.FeedbackReviewDismiss, Outcome: pgstore.FeedbackNegative,
		MessageID: 555, UserID: 777, Detail: "false positive on English brand name",
	})
	if err != nil {
		t.Fatalf("RecordRuleFeedback: %v", err)
	}
	if id == 0 {
		t.Fatal("RecordRuleFeedback returned id 0")
	}

	feedback, err := pg.ListRuleFeedback(ctx, ruleID, 10)
	if err != nil {
		t.Fatalf("ListRuleFeedback: %v", err)
	}
	if len(feedback) != 1 {
		t.Fatalf("got %d feedback rows, want 1", len(feedback))
	}
	if feedback[0].Outcome != pgstore.FeedbackNegative || feedback[0].GroupID != -1009000002 {
		t.Errorf("got %+v, want outcome=negative group_id=-1009000002", feedback[0])
	}

	histID, err := pg.RecordRuleActivation(ctx, pgstore.RuleActivation{
		RuleID: ruleID, RuleVersion: 1, FromStatus: string(mongostore.RuleVersionCandidate),
		ToStatus: string(mongostore.RuleVersionShadow), Actor: "system", Reason: "auto-promoted to shadow after validation",
	})
	if err != nil {
		t.Fatalf("RecordRuleActivation: %v", err)
	}
	if histID == 0 {
		t.Fatal("RecordRuleActivation returned id 0")
	}

	history, err := pg.ListRuleActivationHistory(ctx, ruleID, 10)
	if err != nil {
		t.Fatalf("ListRuleActivationHistory: %v", err)
	}
	if len(history) != 1 {
		t.Fatalf("got %d history rows, want 1", len(history))
	}
	if history[0].ToStatus != string(mongostore.RuleVersionShadow) || history[0].FromStatus != string(mongostore.RuleVersionCandidate) {
		t.Errorf("got %+v, want candidate -> shadow", history[0])
	}
}

// TestRuleSnapshotCache covers plan 009 §15.3's Redis compiled-snapshot
// cache primitives — infrastructure only, nothing calls these yet (see
// shared/redisstore/rulesnapshot.go's own doc comment).
func TestRuleSnapshotCache(t *testing.T) {
	store := redisstore.New(redisURL, "", 0, 0, 0)
	if err := store.Ping(context.Background()); err != nil {
		t.Skipf("Redis not available — run: docker compose up redis: %v", err)
	}

	ctx := context.Background()
	groupID := time.Now().UnixNano()

	_, found, err := store.GetRuleSnapshot(ctx, groupID, 1)
	if err != nil {
		t.Fatalf("GetRuleSnapshot (miss): %v", err)
	}
	if found {
		t.Fatal("GetRuleSnapshot: got found=true on a key that was never set")
	}

	payload := []byte(`{"compiled":"snapshot-bytes"}`)
	if err := store.SetRuleSnapshot(ctx, groupID, 1, payload, time.Minute); err != nil {
		t.Fatalf("SetRuleSnapshot: %v", err)
	}
	got, found, err := store.GetRuleSnapshot(ctx, groupID, 1)
	if err != nil {
		t.Fatalf("GetRuleSnapshot (hit): %v", err)
	}
	if !found || string(got) != string(payload) {
		t.Fatalf("got found=%v data=%q, want found=true data=%q", found, got, payload)
	}

	if err := store.SetActiveRuleVersion(ctx, groupID, 1, time.Minute); err != nil {
		t.Fatalf("SetActiveRuleVersion: %v", err)
	}
	version, found, err := store.GetActiveRuleVersion(ctx, groupID)
	if err != nil {
		t.Fatalf("GetActiveRuleVersion: %v", err)
	}
	if !found || version != 1 {
		t.Fatalf("got found=%v version=%d, want found=true version=1", found, version)
	}

	if err := store.InvalidateRuleSnapshot(ctx, groupID, 1); err != nil {
		t.Fatalf("InvalidateRuleSnapshot: %v", err)
	}
	_, found, err = store.GetRuleSnapshot(ctx, groupID, 1)
	if err != nil {
		t.Fatalf("GetRuleSnapshot (after invalidate): %v", err)
	}
	if found {
		t.Fatal("GetRuleSnapshot: got found=true after InvalidateRuleSnapshot")
	}
}
