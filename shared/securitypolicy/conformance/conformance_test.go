package conformance

import (
	"testing"

	"github.com/mrjvadi/antispamV2/shared/inputguard"
	"github.com/mrjvadi/antispamV2/shared/securitypolicy"
)

func TestCheckNoSecretLeak_CleanOutput(t *testing.T) {
	if err := CheckNoSecretLeak("group settings updated successfully"); err != nil {
		t.Errorf("unexpected error for clean output: %v", err)
	}
}

func TestCheckNoSecretLeak_DetectsLeak(t *testing.T) {
	err := CheckNoSecretLeak("token=123456789:AAFakeTokenValueForTestingOnly12345 leaked in log")
	if err == nil {
		t.Error("expected an error for output containing a token-shaped secret")
	}
}

func TestCheckHealthMetadata_Valid(t *testing.T) {
	m, err := securitypolicy.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	payload := map[string]any{"security_policy_version": m.PolicyVersion(), "status": "ok"}
	if err := CheckHealthMetadata(payload); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestCheckHealthMetadata_MissingVersion(t *testing.T) {
	if err := CheckHealthMetadata(map[string]any{"status": "ok"}); err == nil {
		t.Error("expected an error when security_policy_version is missing")
	}
}

func TestCheckHealthMetadata_ForbiddenKeyPresent(t *testing.T) {
	m, _ := securitypolicy.Load()
	payload := map[string]any{"security_policy_version": m.PolicyVersion(), "db_dsn": "postgres://..."}
	if err := CheckHealthMetadata(payload, "db_dsn"); err == nil {
		t.Error("expected an error when a forbidden key is present")
	}
}

func TestCheckFieldWithinPolicy(t *testing.T) {
	violations := CheckFieldWithinPolicy(inputguard.FieldUsername, "a_perfectly_normal_username")
	if len(violations) != 0 {
		t.Errorf("unexpected violations for a normal username: %+v", violations)
	}
}

func TestRequireRegistryLoaded(t *testing.T) {
	if err := RequireRegistryLoaded(); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
}
