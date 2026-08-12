package ruledsl

import "testing"

func TestCompile_IsolatesOneBadRuleFromTheBatch(t *testing.T) {
	docs := []Doc{
		{ID: "good-1", Version: 1, Priority: 10, When: mustNode(t, `{"field":"a","op":"eq","value":"x"}`), Finding: FindingSpec{Type: "spam", BaseSeverity: 1}},
		{ID: "bad", Version: 1, Priority: 20, When: mustNode(t, `{"field":"a","op":"nonexistent_op","value":"x"}`), Finding: FindingSpec{Type: "spam", BaseSeverity: 1}},
		{ID: "good-2", Version: 1, Priority: 30, When: mustNode(t, `{"field":"a","op":"eq","value":"y"}`), Finding: FindingSpec{Type: "spam", BaseSeverity: 1}},
	}

	rs, failures := Compile(docs, DefaultLimits())

	if len(failures) != 1 {
		t.Fatalf("expected exactly 1 failure, got %d: %v", len(failures), failures)
	}
	if failures[0].RuleID != "bad" {
		t.Errorf("failure RuleID = %q, want %q", failures[0].RuleID, "bad")
	}
	if rs.Len() != 2 {
		t.Fatalf("expected 2 compiled rules, got %d", rs.Len())
	}
}

func TestCompile_SimilarityGTEIsRejected(t *testing.T) {
	docs := []Doc{
		{ID: "uses-similarity", Version: 1, Priority: 10, When: mustNode(t, `{"field":"a","op":"similarity_gte","value":0.9}`), Finding: FindingSpec{Type: "spam", BaseSeverity: 1}},
	}
	rs, failures := Compile(docs, DefaultLimits())
	if len(failures) != 1 {
		t.Fatalf("expected 1 failure for similarity_gte, got %d", len(failures))
	}
	if rs.Len() != 0 {
		t.Errorf("expected 0 compiled rules, got %d", rs.Len())
	}
}

func TestCompile_DeterministicChecksum(t *testing.T) {
	docs := []Doc{
		{ID: "r1", Version: 1, Priority: 10, When: mustNode(t, `{"field":"a","op":"eq","value":"x"}`), Finding: FindingSpec{Type: "spam", BaseSeverity: 1}},
		{ID: "r2", Version: 2, Priority: 20, When: mustNode(t, `{"field":"b","op":"eq","value":"y"}`), Finding: FindingSpec{Type: "spam", BaseSeverity: 1}},
	}

	rs1, f1 := Compile(docs, DefaultLimits())
	rs2, f2 := Compile(docs, DefaultLimits())

	if len(f1) != 0 || len(f2) != 0 {
		t.Fatalf("unexpected compile failures: %v %v", f1, f2)
	}
	if rs1.Checksum() != rs2.Checksum() {
		t.Errorf("Checksum differs across identical compiles: %q vs %q", rs1.Checksum(), rs2.Checksum())
	}
	if rs1.Checksum() == "" {
		t.Error("Checksum is empty")
	}
}

func TestCompile_ChecksumIndependentOfInputOrder(t *testing.T) {
	a := Doc{ID: "r1", Version: 1, Priority: 10, When: mustNode(t, `{"field":"a","op":"eq","value":"x"}`), Finding: FindingSpec{Type: "spam", BaseSeverity: 1}}
	b := Doc{ID: "r2", Version: 1, Priority: 10, When: mustNode(t, `{"field":"b","op":"eq","value":"y"}`), Finding: FindingSpec{Type: "spam", BaseSeverity: 1}}

	rs1, _ := Compile([]Doc{a, b}, DefaultLimits())
	rs2, _ := Compile([]Doc{b, a}, DefaultLimits())

	if rs1.Checksum() != rs2.Checksum() {
		t.Errorf("Checksum depends on input order: %q vs %q", rs1.Checksum(), rs2.Checksum())
	}
}

func TestCompile_DifferentRuleSetsProduceDifferentChecksums(t *testing.T) {
	docs1 := []Doc{{ID: "r1", Version: 1, Priority: 10, When: mustNode(t, `{"field":"a","op":"eq","value":"x"}`), Finding: FindingSpec{Type: "spam", BaseSeverity: 1}}}
	docs2 := []Doc{{ID: "r2", Version: 1, Priority: 10, When: mustNode(t, `{"field":"a","op":"eq","value":"x"}`), Finding: FindingSpec{Type: "spam", BaseSeverity: 1}}}

	rs1, _ := Compile(docs1, DefaultLimits())
	rs2, _ := Compile(docs2, DefaultLimits())

	if rs1.Checksum() == rs2.Checksum() {
		t.Error("different rule sets produced the same Checksum")
	}
}

func TestCompile_SortsByPriority(t *testing.T) {
	docs := []Doc{
		{ID: "low", Version: 1, Priority: 90, When: mustNode(t, `{"field":"a","op":"eq","value":"x"}`), Finding: FindingSpec{Type: "spam", BaseSeverity: 1}},
		{ID: "critical", Version: 1, Priority: 10, When: mustNode(t, `{"field":"a","op":"eq","value":"x"}`), Finding: FindingSpec{Type: "spam", BaseSeverity: 1}},
		{ID: "normal", Version: 1, Priority: 50, When: mustNode(t, `{"field":"a","op":"eq","value":"x"}`), Finding: FindingSpec{Type: "spam", BaseSeverity: 1}},
	}
	rs, failures := Compile(docs, DefaultLimits())
	if len(failures) != 0 {
		t.Fatalf("unexpected failures: %v", failures)
	}
	if rs.rules[0].doc.ID != "critical" || rs.rules[1].doc.ID != "normal" || rs.rules[2].doc.ID != "low" {
		t.Fatalf("compile order = %s, %s, %s — want critical, normal, low",
			rs.rules[0].doc.ID, rs.rules[1].doc.ID, rs.rules[2].doc.ID)
	}
}

func TestCompile_InvalidRegexFailsThatRuleOnly(t *testing.T) {
	docs := []Doc{
		{ID: "bad-regex", Version: 1, Priority: 10, When: mustNode(t, `{"field":"a","op":"regex_re2","value":"("}`), Finding: FindingSpec{Type: "spam", BaseSeverity: 1}},
		{ID: "fine", Version: 1, Priority: 20, When: mustNode(t, `{"field":"a","op":"eq","value":"x"}`), Finding: FindingSpec{Type: "spam", BaseSeverity: 1}},
	}
	rs, failures := Compile(docs, DefaultLimits())
	if len(failures) != 1 || failures[0].RuleID != "bad-regex" {
		t.Fatalf("failures = %v, want exactly 1 for bad-regex", failures)
	}
	if rs.Len() != 1 {
		t.Fatalf("expected 1 surviving compiled rule, got %d", rs.Len())
	}
}
