package ruledsl

import (
	"encoding/json"
	"testing"
)

func TestNode_UnmarshalJSON_Leaf(t *testing.T) {
	var n Node
	if err := json.Unmarshal([]byte(`{"field":"tokens","op":"contains_any","value":["a","b"]}`), &n); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if n.Kind != NodeCondition {
		t.Fatalf("Kind = %v, want NodeCondition", n.Kind)
	}
	if n.Condition.Field != "tokens" || n.Condition.Op != OpContainsAny {
		t.Errorf("Condition = %+v", n.Condition)
	}
}

func TestNode_UnmarshalJSON_All(t *testing.T) {
	var n Node
	raw := `{"all":[{"field":"a","op":"eq","value":"x"},{"field":"b","op":"eq","value":"y"}]}`
	if err := json.Unmarshal([]byte(raw), &n); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if n.Kind != NodeAll || len(n.Children) != 2 {
		t.Fatalf("got Kind=%v len(Children)=%d", n.Kind, len(n.Children))
	}
}

func TestNode_UnmarshalJSON_Any(t *testing.T) {
	var n Node
	raw := `{"any":[{"field":"a","op":"eq","value":"x"}]}`
	if err := json.Unmarshal([]byte(raw), &n); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if n.Kind != NodeAny || len(n.Children) != 1 {
		t.Fatalf("got Kind=%v len(Children)=%d", n.Kind, len(n.Children))
	}
}

func TestNode_UnmarshalJSON_Not(t *testing.T) {
	var n Node
	raw := `{"not":{"field":"a","op":"eq","value":"x"}}`
	if err := json.Unmarshal([]byte(raw), &n); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if n.Kind != NodeNot || n.Child == nil {
		t.Fatalf("got Kind=%v Child=%v", n.Kind, n.Child)
	}
	if n.Child.Kind != NodeCondition {
		t.Errorf("Child.Kind = %v, want NodeCondition", n.Child.Kind)
	}
}

func TestNode_UnmarshalJSON_NestedComposition(t *testing.T) {
	var n Node
	raw := `{"all":[{"any":[{"field":"a","op":"eq","value":"x"},{"field":"b","op":"eq","value":"y"}]},{"not":{"field":"c","op":"eq","value":"z"}}]}`
	if err := json.Unmarshal([]byte(raw), &n); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if n.Kind != NodeAll || len(n.Children) != 2 {
		t.Fatalf("got Kind=%v len(Children)=%d", n.Kind, len(n.Children))
	}
	if n.Children[0].Kind != NodeAny {
		t.Errorf("Children[0].Kind = %v, want NodeAny", n.Children[0].Kind)
	}
	if n.Children[1].Kind != NodeNot {
		t.Errorf("Children[1].Kind = %v, want NodeNot", n.Children[1].Kind)
	}
}

func TestNode_UnmarshalJSON_RejectsAmbiguousShape(t *testing.T) {
	cases := []string{
		`{}`,                  // none of the recognized shapes
		`{"all":[],"any":[]}`, // two boolean keys at once
		`{"all":[],"field":"a","op":"eq","value":"x"}`, // boolean key mixed with a leaf
		`{"field":"a"}`, // leaf missing "op"
		`{"op":"eq"}`,   // leaf missing "field"
	}
	for _, raw := range cases {
		var n Node
		if err := json.Unmarshal([]byte(raw), &n); err == nil {
			t.Errorf("expected an error unmarshaling %s, got none", raw)
		}
	}
}

// TestNode_MarshalJSON_RoundTrips is a regression test for a real bug
// found while building shared/rulesnapshot (plan 023): Node originally had
// UnmarshalJSON but no matching MarshalJSON, so json.Marshal silently fell
// back to the default struct encoding — a shape Node's own UnmarshalJSON
// couldn't read back. Anything that marshals a Doc (e.g. caching it) and
// later unmarshals it must get back an identical tree.
func TestNode_MarshalJSON_RoundTrips(t *testing.T) {
	cases := []string{
		`{"field":"tokens","op":"contains_any","value":["a","b"]}`,
		`{"all":[{"field":"a","op":"eq","value":"x"},{"field":"b","op":"eq","value":"y"}]}`,
		`{"any":[{"field":"a","op":"eq","value":"x"}]}`,
		`{"not":{"field":"a","op":"eq","value":"x"}}`,
		`{"all":[{"any":[{"field":"a","op":"eq","value":"x"},{"field":"b","op":"eq","value":"y"}]},{"not":{"field":"c","op":"eq","value":"z"}}]}`,
	}
	for _, raw := range cases {
		var original Node
		if err := json.Unmarshal([]byte(raw), &original); err != nil {
			t.Fatalf("unmarshal seed %s: %v", raw, err)
		}

		marshaled, err := json.Marshal(original)
		if err != nil {
			t.Fatalf("marshal %s: %v", raw, err)
		}

		var roundTripped Node
		if err := json.Unmarshal(marshaled, &roundTripped); err != nil {
			t.Fatalf("unmarshal marshaled output of %s: %v (marshaled = %s)", raw, err, marshaled)
		}

		remarshaled, err := json.Marshal(roundTripped)
		if err != nil {
			t.Fatalf("re-marshal: %v", err)
		}
		if string(marshaled) != string(remarshaled) {
			t.Errorf("round trip not stable for %s:\n  first  = %s\n  second = %s", raw, marshaled, remarshaled)
		}
	}
}

func TestNode_UnmarshalJSON_NotObjectIsError(t *testing.T) {
	var n Node
	if err := json.Unmarshal([]byte(`"just a string"`), &n); err == nil {
		t.Error("expected an error unmarshaling a non-object into Node")
	}
}
