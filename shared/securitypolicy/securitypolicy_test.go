package securitypolicy

import "testing"

func TestLoad_EmbeddedManifestValid(t *testing.T) {
	m, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if m.PolicyVersion() == "" {
		t.Error("expected a non-empty policy version")
	}
	if !m.RequiresControl("validated_ingress") {
		t.Error("expected validated_ingress in required_controls")
	}
}

func TestLoad_Idempotent(t *testing.T) {
	a, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	b, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if a != b {
		t.Error("Load must return the same snapshot pointer on every call within a process")
	}
}

func TestManifest_FieldPolicySnapshotNotMutable(t *testing.T) {
	m, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	sp, ok := m.SinkPolicy("openrouter")
	if !ok {
		t.Fatal("expected an openrouter sink policy")
	}
	sp["model"] = "tampered"

	sp2, _ := m.SinkPolicy("openrouter")
	if sp2["model"] == "tampered" {
		t.Error("mutating a returned SinkPolicy copy must not affect the shared snapshot")
	}
}

func TestManifest_UnknownFieldPolicy(t *testing.T) {
	m, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	_, ok := m.FieldPolicy("totally_unregistered_field")
	if ok {
		t.Error("an unregistered field must report ok=false, not a zero-value success")
	}
}

func TestParseAndValidate_RejectsMissingPolicyVersion(t *testing.T) {
	_, err := parseAndValidate([]byte(`{"field_policies":{"x":{"limit_id":"y","classification":"PII"}},"sink_policies":{"log":{}}}`))
	if err == nil {
		t.Error("expected an error for a manifest with no policy_version")
	}
}

func TestParseAndValidate_RejectsEmptyFieldPolicies(t *testing.T) {
	_, err := parseAndValidate([]byte(`{"policy_version":"v1","sink_policies":{"log":{}}}`))
	if err == nil {
		t.Error("expected an error for a manifest with no field_policies")
	}
}

func TestParseAndValidate_RejectsUnknownClassification(t *testing.T) {
	_, err := parseAndValidate([]byte(`{
		"policy_version":"v1",
		"field_policies":{"x":{"limit_id":"y","classification":"NOT_A_REAL_CLASS"}},
		"sink_policies":{"log":{}}
	}`))
	if err == nil {
		t.Error("expected an error for an unrecognized classification value")
	}
}

func TestParseAndValidate_RejectsSecretLikeContent(t *testing.T) {
	_, err := parseAndValidate([]byte(`{
		"policy_version":"v1",
		"field_policies":{"x":{"limit_id":"y","classification":"PII"}},
		"sink_policies":{"log":{}},
		"note":"123456789:AAFakeTokenValueForTestingOnly12345"
	}`))
	if err == nil {
		t.Error("expected the manifest loader to refuse content matching a secret-like pattern")
	}
}

func TestParseAndValidate_RejectsMalformedJSON(t *testing.T) {
	_, err := parseAndValidate([]byte(`{not valid json`))
	if err == nil {
		t.Error("expected an error for malformed JSON")
	}
}
