// Package conformance is the shared test-helper suite plan 012 §6.1
// calls for: every current and future service's own tests call into
// these helpers rather than each hand-rolling its own security checks.
// Deliberately small this pass — the minimum plan 012 names explicitly
// (safe observability, output policy) plus health-metadata hygiene;
// HTTP-admission and event-schema checks grow here once
// shared/eventguard/shared/telegramfmt (documented in plan 012, not built
// yet) exist to check against.
package conformance

import (
	"fmt"

	"github.com/mrjvadi/antispamV2/shared/inputguard"
	"github.com/mrjvadi/antispamV2/shared/securitypolicy"
)

// CheckNoSecretLeak scans output (a log line, response body, error
// message — whatever a test captured) for a deterministic secret-like
// pattern and returns a non-nil error describing the match category if
// found. Never returns the matched text itself, only its category — a
// test failure message built from this should say *what kind* leaked,
// not paste the leaked value into CI logs.
func CheckNoSecretLeak(output string) error {
	matches := inputguard.DetectSecrets(output)
	if len(matches) == 0 {
		return nil
	}
	categories := make(map[string]bool, len(matches))
	for _, m := range matches {
		categories[m.Category] = true
	}
	cats := make([]string, 0, len(categories))
	for c := range categories {
		cats = append(cats, c)
	}
	return fmt.Errorf("conformance: output matched %d secret-like pattern(s): %v", len(matches), cats)
}

// CheckHealthMetadata verifies a service's own health/build payload only
// declares a low-cardinality policy version — plan 012 §6.5 rule 4:
// "فقط security_policy_version کم‌کاردینالیتی را اعلام می‌کند؛ محتوای
// policy، path داخلی یا secret را expose نمی‌کند." forbiddenKeys lets a
// caller assert its own payload never carries specific sensitive keys
// (e.g. "token", "dsn", "internal_path") without conformance needing to
// guess every service's own field names.
func CheckHealthMetadata(payload map[string]any, forbiddenKeys ...string) error {
	m, err := securitypolicy.Load()
	if err != nil {
		return fmt.Errorf("conformance: policy registry unavailable: %w", err)
	}
	v, ok := payload["security_policy_version"]
	if !ok {
		return fmt.Errorf("conformance: health payload missing security_policy_version")
	}
	if v != m.PolicyVersion() {
		return fmt.Errorf("conformance: health payload declares policy version %v, registry has %s", v, m.PolicyVersion())
	}
	for _, key := range forbiddenKeys {
		if _, present := payload[key]; present {
			return fmt.Errorf("conformance: health payload must not expose key %q", key)
		}
	}
	return nil
}

// CheckFieldWithinPolicy is a thin wrapper around inputguard.ValidateText
// for tests that just want a pass/fail on "is this value within its
// field's declared policy" without needing the full Text/Violation API.
func CheckFieldWithinPolicy(kind inputguard.FieldKind, raw string) []inputguard.Violation {
	_, violations := inputguard.ValidateText(kind, raw)
	return violations
}

// RequireRegistryLoaded is the minimal startup-sanity check every
// service's own test suite should run once — the registry embedded in
// that service's binary parses and validates.
func RequireRegistryLoaded() error {
	_, err := securitypolicy.Load()
	return err
}
