package ruledsl

import (
	"encoding/json"
	"testing"
)

func mustNode(t *testing.T, raw string) Node {
	t.Helper()
	var n Node
	if err := json.Unmarshal([]byte(raw), &n); err != nil {
		t.Fatalf("mustNode: %v", err)
	}
	return n
}

func baseDoc(t *testing.T, when string) Doc {
	t.Helper()
	return Doc{
		ID:       "test-rule",
		Version:  1,
		Priority: 40,
		When:     mustNode(t, when),
		Finding:  FindingSpec{Type: "spam", BaseSeverity: 1},
	}
}

func TestValidate_ValidDocHasNoErrors(t *testing.T) {
	doc := baseDoc(t, `{"all":[{"field":"tokens","op":"contains_any","value":["a","b"]}]}`)
	if errs := Validate(doc, DefaultLimits()); len(errs) != 0 {
		t.Errorf("unexpected errors: %v", errs)
	}
}

func TestValidate_UnknownOperatorRejected(t *testing.T) {
	doc := baseDoc(t, `{"field":"tokens","op":"delete_everything","value":"x"}`)
	errs := Validate(doc, DefaultLimits())
	if len(errs) == 0 {
		t.Fatal("expected an error for an unknown operator, got none")
	}
}

func TestValidate_NestingDepthExceeded(t *testing.T) {
	// Build a chain of "not" nodes 10 deep — exceeds DefaultLimits' 5.
	inner := `{"field":"a","op":"eq","value":"x"}`
	nested := inner
	for range 10 {
		nested = `{"not":` + nested + `}`
	}
	doc := baseDoc(t, nested)
	errs := Validate(doc, DefaultLimits())
	if len(errs) == 0 {
		t.Fatal("expected a nesting-depth error, got none")
	}
}

func TestValidate_ConditionCountExceeded(t *testing.T) {
	limits := DefaultLimits()
	limits.MaxConditionCount = 2
	doc := baseDoc(t, `{"all":[{"field":"a","op":"eq","value":"1"},{"field":"b","op":"eq","value":"2"},{"field":"c","op":"eq","value":"3"}]}`)
	errs := Validate(doc, limits)
	if len(errs) == 0 {
		t.Fatal("expected a condition-count error, got none")
	}
}

func TestValidate_ListElementsExceeded(t *testing.T) {
	limits := DefaultLimits()
	limits.MaxListElements = 2
	doc := baseDoc(t, `{"field":"tokens","op":"contains_any","value":["a","b","c"]}`)
	errs := Validate(doc, limits)
	if len(errs) == 0 {
		t.Fatal("expected a list-elements error, got none")
	}
}

func TestValidate_StringLengthExceeded(t *testing.T) {
	limits := DefaultLimits()
	limits.MaxStringLength = 3
	doc := baseDoc(t, `{"field":"a","op":"eq","value":"waytoolongvalue"}`)
	errs := Validate(doc, limits)
	if len(errs) == 0 {
		t.Fatal("expected a string-length error, got none")
	}
}

func TestValidate_RegexLengthExceeded(t *testing.T) {
	limits := DefaultLimits()
	limits.MaxRegexLength = 3
	doc := baseDoc(t, `{"field":"a","op":"regex_re2","value":"abcdef"}`)
	errs := Validate(doc, limits)
	if len(errs) == 0 {
		t.Fatal("expected a regex-length error, got none")
	}
}

func TestValidate_InvalidRegexRejected(t *testing.T) {
	doc := baseDoc(t, `{"field":"a","op":"regex_re2","value":"("}`) // unbalanced paren
	errs := Validate(doc, DefaultLimits())
	if len(errs) == 0 {
		t.Fatal("expected an invalid-regex error, got none")
	}
}

func TestValidate_ValidRegexPasses(t *testing.T) {
	doc := baseDoc(t, `{"field":"a","op":"regex_re2","value":"^spam.*"}`)
	if errs := Validate(doc, DefaultLimits()); len(errs) != 0 {
		t.Errorf("unexpected errors for a valid regex: %v", errs)
	}
}

func TestValidate_WrongValueShapeRejected(t *testing.T) {
	cases := []struct {
		name string
		when string
	}{
		{"contains_any expects a list, got a string", `{"field":"a","op":"contains_any","value":"not-a-list"}`},
		{"entity_count_gt expects a number, got a string", `{"field":"a","op":"entity_count_gt","value":"not-a-number"}`},
		{"eq expects a string, got a number", `{"field":"a","op":"eq","value":42}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			doc := baseDoc(t, c.when)
			if errs := Validate(doc, DefaultLimits()); len(errs) == 0 {
				t.Error("expected a value-shape error, got none")
			}
		})
	}
}

func TestValidate_SeverityOutOfRangeRejected(t *testing.T) {
	doc := baseDoc(t, `{"field":"a","op":"eq","value":"x"}`)
	doc.Finding.BaseSeverity = 5
	if errs := Validate(doc, DefaultLimits()); len(errs) == 0 {
		t.Error("expected a base_severity range error, got none")
	}
}

func TestValidate_CollectsMultipleErrorsInOnePass(t *testing.T) {
	// Two independent problems: unknown op AND empty field.
	doc := baseDoc(t, `{"field":"","op":"nonsense","value":"x"}`)
	errs := Validate(doc, DefaultLimits())
	if len(errs) < 2 {
		t.Fatalf("expected at least 2 collected errors, got %d: %v", len(errs), errs)
	}
}

func TestValidateBatch_MaxRulesPerGroupExceeded(t *testing.T) {
	limits := DefaultLimits()
	limits.MaxRulesPerGroup = 1
	docs := []Doc{
		baseDoc(t, `{"field":"a","op":"eq","value":"x"}`),
		baseDoc(t, `{"field":"b","op":"eq","value":"y"}`),
	}
	errs := ValidateBatch(docs, limits)
	if len(errs) == 0 {
		t.Fatal("expected a MaxRulesPerGroup error, got none")
	}
}

func TestValidateBatch_UnderLimitPasses(t *testing.T) {
	limits := DefaultLimits()
	limits.MaxRulesPerGroup = 10
	docs := []Doc{baseDoc(t, `{"field":"a","op":"eq","value":"x"}`)}
	if errs := ValidateBatch(docs, limits); len(errs) != 0 {
		t.Errorf("unexpected errors: %v", errs)
	}
}
