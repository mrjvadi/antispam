package ruledsl

import (
	"encoding/json"
	"testing"
)

// FuzzValidate seeds Go's built-in fuzzer with plan 009 §7.2's own example
// document (mutated from there) — Validate must never panic on
// malformed/adversarial JSON, only ever return errors. This is the actual
// adversarial-input guard: Compile calls Validate first, so a panic here
// would be a crash on untrusted, admin-supplied rule content.
func FuzzValidate(f *testing.F) {
	seeds := []string{
		`{
			"id": "group:-1001:advertisement-income",
			"version": 3,
			"scope": {"type": "group", "id": -1001},
			"status": "shadow",
			"priority": 40,
			"normalizer_version": "fa-v1",
			"when": {
				"all": [
					{"field": "tokens", "op": "contains_any", "value": ["income", "invest"]},
					{"field": "domains", "op": "domain_not_in", "value": []}
				]
			},
			"finding": {
				"type": "advertisement",
				"base_severity": 1,
				"base_confidence": 0.82,
				"reason_code": "advertisement_income_phrase"
			},
			"exceptions": {"admins": true, "exempt_users": true, "allowed_domains": []},
			"expires_at": null
		}`,
		`{}`,
		`{"when":{"field":"a","op":"regex_re2","value":"(((("}}`,
		`{"when":{"all":[{"not":{"any":[{"field":"a","op":"eq","value":1}]}}]}}`,
		`not even json`,
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, raw string) {
		var doc Doc
		if err := json.Unmarshal([]byte(raw), &doc); err != nil {
			return // malformed JSON is Validate's caller's problem (json.Unmarshal), not something Validate itself needs to survive
		}
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("Validate panicked on input %q: %v", raw, r)
			}
		}()
		_ = Validate(doc, DefaultLimits())
	})
}
