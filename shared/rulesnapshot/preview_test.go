package rulesnapshot_test

import (
	"testing"

	"github.com/mrjvadi/antispamV2/shared/ruledsl"
	"github.com/mrjvadi/antispamV2/shared/rulesnapshot"
)

func TestPreview_CandidateMatches(t *testing.T) {
	candidate := ruledsl.Doc{
		ID: "candidate-1", Version: 1, Priority: 10,
		When:    mustNode(t, `{"field":"message_type","op":"eq","value":"text"}`),
		Finding: ruledsl.FindingSpec{Type: "spam", BaseSeverity: 2},
	}
	matched, finding, err := rulesnapshot.Preview(candidate, nil, ruledsl.PipelineContext{MessageType: "text"}, ruledsl.DefaultLimits())
	if err != nil {
		t.Fatalf("unexpected compile error: %v", err)
	}
	if !matched {
		t.Fatal("expected candidate to match")
	}
	if finding == nil {
		t.Fatal("expected a non-nil Finding when matched")
	}
	if finding.RuleID != "candidate-1" {
		t.Errorf("finding.RuleID = %q, want %q", finding.RuleID, "candidate-1")
	}
}

func TestPreview_CandidateDoesNotMatch(t *testing.T) {
	candidate := ruledsl.Doc{
		ID: "candidate-1", Version: 1, Priority: 10,
		When:    mustNode(t, `{"field":"message_type","op":"eq","value":"photo"}`),
		Finding: ruledsl.FindingSpec{Type: "spam", BaseSeverity: 2},
	}
	matched, finding, err := rulesnapshot.Preview(candidate, nil, ruledsl.PipelineContext{MessageType: "text"}, ruledsl.DefaultLimits())
	if err != nil {
		t.Fatalf("unexpected compile error: %v", err)
	}
	if matched {
		t.Error("expected candidate not to match")
	}
	if finding != nil {
		t.Error("expected a nil Finding when not matched")
	}
}

func TestPreview_CandidateCompileErrorReportedDistinctly(t *testing.T) {
	candidate := ruledsl.Doc{
		ID: "candidate-1", Version: 1, Priority: 10,
		When:    mustNode(t, `{"field":"a","op":"regex_re2","value":"("}`), // unbalanced paren
		Finding: ruledsl.FindingSpec{Type: "spam", BaseSeverity: 2},
	}
	matched, finding, err := rulesnapshot.Preview(candidate, nil, ruledsl.PipelineContext{}, ruledsl.DefaultLimits())
	if err == nil {
		t.Fatal("expected a compile error for a candidate with an invalid regex")
	}
	if matched {
		t.Error("a candidate that failed to compile must never report matched=true")
	}
	if finding != nil {
		t.Error("a candidate that failed to compile must never report a Finding")
	}
}

func TestPreview_EvaluatedAlongsideExistingRules_NotConfusedWithThem(t *testing.T) {
	existing := []ruledsl.Doc{{
		ID: "existing-1", Version: 1, Priority: 10,
		When:    mustNode(t, `{"field":"message_type","op":"eq","value":"text"}`),
		Finding: ruledsl.FindingSpec{Type: "spam", BaseSeverity: 1},
	}}
	candidate := ruledsl.Doc{
		ID: "candidate-1", Version: 1, Priority: 20,
		When:    mustNode(t, `{"field":"message_type","op":"eq","value":"photo"}`),
		Finding: ruledsl.FindingSpec{Type: "spam", BaseSeverity: 2},
	}

	// ctx matches "existing-1" (message_type=text) but not "candidate-1"
	// (message_type=photo) — Preview must report matched=false even though
	// the underlying compiled set produced a Finding for the OTHER rule.
	matched, finding, err := rulesnapshot.Preview(candidate, existing, ruledsl.PipelineContext{MessageType: "text"}, ruledsl.DefaultLimits())
	if err != nil {
		t.Fatalf("unexpected compile error: %v", err)
	}
	if matched {
		t.Error("Preview must only report the candidate's own match, not an existing rule's")
	}
	if finding != nil {
		t.Error("expected a nil Finding — the match belongs to existing-1, not the candidate")
	}
}

func TestPreview_ExistingRuleCompileFailureDoesNotBlockCandidatePreview(t *testing.T) {
	existing := []ruledsl.Doc{{
		ID: "broken-existing", Version: 1, Priority: 10,
		When:    mustNode(t, `{"field":"a","op":"regex_re2","value":"("}`),
		Finding: ruledsl.FindingSpec{Type: "spam", BaseSeverity: 1},
	}}
	candidate := ruledsl.Doc{
		ID: "candidate-1", Version: 1, Priority: 20,
		When:    mustNode(t, `{"field":"message_type","op":"eq","value":"text"}`),
		Finding: ruledsl.FindingSpec{Type: "spam", BaseSeverity: 2},
	}

	matched, finding, err := rulesnapshot.Preview(candidate, existing, ruledsl.PipelineContext{MessageType: "text"}, ruledsl.DefaultLimits())
	if err != nil {
		t.Fatalf("a broken EXISTING rule must not surface as the candidate's compileErr: %v", err)
	}
	if !matched || finding == nil {
		t.Error("candidate should still preview correctly despite an unrelated broken existing rule")
	}
}
