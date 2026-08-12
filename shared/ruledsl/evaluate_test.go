package ruledsl

import "testing"

func compileOne(t *testing.T, when string) *CompiledRuleSet {
	t.Helper()
	docs := []Doc{{
		ID: "r1", Version: 1, Priority: 10,
		When:    mustNode(t, when),
		Finding: FindingSpec{Type: "spam", BaseSeverity: 2},
	}}
	rs, failures := Compile(docs, DefaultLimits())
	if len(failures) != 0 {
		t.Fatalf("unexpected compile failures: %v", failures)
	}
	return rs
}

func TestEvaluate_OperatorsMatchPositiveAndNegativeCases(t *testing.T) {
	cases := []struct {
		name       string
		when       string
		matchCtx   PipelineContext
		noMatchCtx PipelineContext
	}{
		{"eq", `{"field":"message_type","op":"eq","value":"photo"}`,
			PipelineContext{MessageType: "photo"}, PipelineContext{MessageType: "text"}},
		{"neq", `{"field":"message_type","op":"neq","value":"photo"}`,
			PipelineContext{MessageType: "text"}, PipelineContext{MessageType: "photo"}},
		{"contains", `{"field":"tokens","op":"contains","value":"spam"}`,
			PipelineContext{Tokens: []string{"this", "is", "spam"}}, PipelineContext{Tokens: []string{"clean"}}},
		{"not_contains", `{"field":"tokens","op":"not_contains","value":"spam"}`,
			PipelineContext{Tokens: []string{"clean"}}, PipelineContext{Tokens: []string{"spam"}}},
		{"prefix", `{"field":"message_type","op":"prefix","value":"pho"}`,
			PipelineContext{MessageType: "photo"}, PipelineContext{MessageType: "text"}},
		{"suffix", `{"field":"message_type","op":"suffix","value":"oto"}`,
			PipelineContext{MessageType: "photo"}, PipelineContext{MessageType: "text"}},
		{"contains_any", `{"field":"tokens","op":"contains_any","value":["spam","ad"]}`,
			PipelineContext{Tokens: []string{"buy", "now", "ad"}}, PipelineContext{Tokens: []string{"clean"}}},
		{"contains_all", `{"field":"tokens","op":"contains_all","value":["free","money"]}`,
			PipelineContext{Tokens: []string{"free", "money", "now"}}, PipelineContext{Tokens: []string{"free"}}},
		{"token_in", `{"field":"tokens","op":"token_in","value":["spam","ad"]}`,
			PipelineContext{Tokens: []string{"spam"}}, PipelineContext{Tokens: []string{"clean"}}},
		{"token_not_in", `{"field":"tokens","op":"token_not_in","value":["spam","ad"]}`,
			PipelineContext{Tokens: []string{"clean"}}, PipelineContext{Tokens: []string{"spam"}}},
		{"domain_in", `{"field":"domains","op":"domain_in","value":["evil.com"]}`,
			PipelineContext{Domains: []string{"evil.com"}}, PipelineContext{Domains: []string{"good.com"}}},
		{"domain_not_in", `{"field":"domains","op":"domain_not_in","value":["evil.com"]}`,
			PipelineContext{Domains: []string{"good.com"}}, PipelineContext{Domains: []string{"evil.com"}}},
		{"message_type_is", `{"field":"message_type","op":"message_type_is","value":"video"}`,
			PipelineContext{MessageType: "video"}, PipelineContext{MessageType: "text"}},
		{"entity_count_gt", `{"field":"mentions","op":"entity_count_gt","value":3}`,
			PipelineContext{EntityCounts: map[string]int{"mentions": 4}}, PipelineContext{EntityCounts: map[string]int{"mentions": 2}}},
		{"entity_count_gte", `{"field":"mentions","op":"entity_count_gte","value":3}`,
			PipelineContext{EntityCounts: map[string]int{"mentions": 3}}, PipelineContext{EntityCounts: map[string]int{"mentions": 2}}},
		{"entity_count_lt", `{"field":"mentions","op":"entity_count_lt","value":3}`,
			PipelineContext{EntityCounts: map[string]int{"mentions": 2}}, PipelineContext{EntityCounts: map[string]int{"mentions": 4}}},
		{"entity_count_lte", `{"field":"mentions","op":"entity_count_lte","value":3}`,
			PipelineContext{EntityCounts: map[string]int{"mentions": 3}}, PipelineContext{EntityCounts: map[string]int{"mentions": 4}}},
		{"script_ratio_gt", `{"field":"script_ratio","op":"script_ratio_gt","value":0.5}`,
			PipelineContext{ScriptRatio: 0.9}, PipelineContext{ScriptRatio: 0.1}},
		{"length_gt", `{"field":"length","op":"length_gt","value":100}`,
			PipelineContext{TextLength: 200}, PipelineContext{TextLength: 10}},
		{"length_lte", `{"field":"length","op":"length_lte","value":100}`,
			PipelineContext{TextLength: 50}, PipelineContext{TextLength: 200}},
		{"regex_re2", `{"field":"tokens","op":"regex_re2","value":"^spam.*"}`,
			PipelineContext{Tokens: []string{"spammy"}}, PipelineContext{Tokens: []string{"clean"}}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rs := compileOne(t, c.when)
			if got := rs.Evaluate(c.matchCtx); len(got) != 1 {
				t.Errorf("matchCtx: got %d findings, want 1", len(got))
			}
			if got := rs.Evaluate(c.noMatchCtx); len(got) != 0 {
				t.Errorf("noMatchCtx: got %d findings, want 0", len(got))
			}
		})
	}
}

func TestEvaluate_LengthBoundaries(t *testing.T) {
	rs := compileOne(t, `{"field":"length","op":"length_gt","value":100}`)
	if got := rs.Evaluate(PipelineContext{TextLength: 100}); len(got) != 0 {
		t.Error("length_gt: exactly 100 should NOT match '> 100'")
	}
	if got := rs.Evaluate(PipelineContext{TextLength: 101}); len(got) != 1 {
		t.Error("length_gt: 101 should match '> 100'")
	}

	rs2 := compileOne(t, `{"field":"length","op":"length_lte","value":100}`)
	if got := rs2.Evaluate(PipelineContext{TextLength: 100}); len(got) != 1 {
		t.Error("length_lte: exactly 100 SHOULD match '<= 100'")
	}
	if got := rs2.Evaluate(PipelineContext{TextLength: 101}); len(got) != 0 {
		t.Error("length_lte: 101 should NOT match '<= 100'")
	}
}

func TestEvaluate_AllRequiresEveryChild(t *testing.T) {
	rs := compileOne(t, `{"all":[{"field":"message_type","op":"eq","value":"text"},{"field":"tokens","op":"contains","value":"spam"}]}`)
	if got := rs.Evaluate(PipelineContext{MessageType: "text", Tokens: []string{"spam"}}); len(got) != 1 {
		t.Error("both conditions true: expected a match")
	}
	if got := rs.Evaluate(PipelineContext{MessageType: "text", Tokens: []string{"clean"}}); len(got) != 0 {
		t.Error("one condition false: expected no match")
	}
}

func TestEvaluate_AnyRequiresOneChild(t *testing.T) {
	rs := compileOne(t, `{"any":[{"field":"message_type","op":"eq","value":"photo"},{"field":"tokens","op":"contains","value":"spam"}]}`)
	if got := rs.Evaluate(PipelineContext{MessageType: "text", Tokens: []string{"spam"}}); len(got) != 1 {
		t.Error("one condition true: expected a match")
	}
	if got := rs.Evaluate(PipelineContext{MessageType: "text", Tokens: []string{"clean"}}); len(got) != 0 {
		t.Error("no condition true: expected no match")
	}
}

func TestEvaluate_NotNegates(t *testing.T) {
	rs := compileOne(t, `{"not":{"field":"message_type","op":"eq","value":"photo"}}`)
	if got := rs.Evaluate(PipelineContext{MessageType: "text"}); len(got) != 1 {
		t.Error("negated false condition: expected a match")
	}
	if got := rs.Evaluate(PipelineContext{MessageType: "photo"}); len(got) != 0 {
		t.Error("negated true condition: expected no match")
	}
}

func TestEvaluate_NestedComposition(t *testing.T) {
	// all( any(type=photo, type=video), not(contains spam) )
	rs := compileOne(t, `{"all":[{"any":[{"field":"message_type","op":"eq","value":"photo"},{"field":"message_type","op":"eq","value":"video"}]},{"not":{"field":"tokens","op":"contains","value":"spam"}}]}`)

	if got := rs.Evaluate(PipelineContext{MessageType: "photo", Tokens: []string{"clean"}}); len(got) != 1 {
		t.Error("photo + no spam: expected a match")
	}
	if got := rs.Evaluate(PipelineContext{MessageType: "photo", Tokens: []string{"spam"}}); len(got) != 0 {
		t.Error("photo + spam: expected no match (negated)")
	}
	if got := rs.Evaluate(PipelineContext{MessageType: "text", Tokens: []string{"clean"}}); len(got) != 0 {
		t.Error("text (not photo/video): expected no match")
	}
}

func TestEvaluate_FindingCarriesRuleProvenance(t *testing.T) {
	conf := 0.75
	docs := []Doc{{
		ID: "group:-1001:ad-rule", Version: 3, Priority: 40,
		Scope:   Scope{Type: "group", ID: -1001},
		When:    mustNode(t, `{"field":"message_type","op":"eq","value":"text"}`),
		Finding: FindingSpec{Type: "advertisement", BaseSeverity: 1, BaseConfidence: &conf, ReasonCode: "ad_phrase"},
	}}
	rs, failures := Compile(docs, DefaultLimits())
	if len(failures) != 0 {
		t.Fatalf("unexpected failures: %v", failures)
	}

	findings := rs.Evaluate(PipelineContext{MessageType: "text"})
	if len(findings) != 1 {
		t.Fatalf("got %d findings, want 1", len(findings))
	}
	f := findings[0]
	if f.RuleID != "group:-1001:ad-rule" || f.RuleVersion != 3 {
		t.Errorf("RuleID/RuleVersion = %q/%d, want group:-1001:ad-rule/3", f.RuleID, f.RuleVersion)
	}
	if f.Type != "advertisement" || f.ReasonCode != "ad_phrase" {
		t.Errorf("Type/ReasonCode = %q/%q", f.Type, f.ReasonCode)
	}
	if f.BaseConfidence == nil || *f.BaseConfidence != conf {
		t.Errorf("BaseConfidence = %v, want pointer to %v", f.BaseConfidence, conf)
	}
	if f.Scope.Type != "group" || f.Scope.ID != -1001 {
		t.Errorf("Scope = %+v", f.Scope)
	}
}

func TestEvaluate_DeterministicAcrossRepeatedCalls(t *testing.T) {
	rs := compileOne(t, `{"field":"tokens","op":"contains","value":"spam"}`)
	ctx := PipelineContext{Tokens: []string{"this", "is", "spam"}}
	first := rs.Evaluate(ctx)
	second := rs.Evaluate(ctx)
	if len(first) != len(second) {
		t.Fatalf("Evaluate is not deterministic: %d vs %d findings", len(first), len(second))
	}
}
