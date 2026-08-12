// Package securitypolicy implements plan 012 §6.5's Security Policy
// Registry: a versioned, machine-readable manifest embedded into every
// service binary, validated once at startup into an immutable in-memory
// snapshot. It is documentation-as-data, not an enforcement engine — the
// manifest records classifications, limit IDs, sink policies, and reason
// codes; the actual validation/redaction/encoding logic lives in typed Go
// packages (shared/inputguard today; shared/safeobs/shared/telegramfmt/
// shared/eventguard are documented in plan 012 but not built this pass).
//
// The manifest must never contain a secret, token, or raw user-content
// sample — Load validates this at parse time using inputguard's own
// secret detector, so a future manifest edit that accidentally pastes a
// real credential fails startup instead of shipping it in every binary.
package securitypolicy

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/mrjvadi/antispamV2/shared/inputguard"
)

//go:embed manifest.json
var embeddedManifest []byte

// FieldPolicy is one field's classification/limit reference — the actual
// numeric limit lives in shared/inputguard's own policy table; this only
// records which limit_id applies and how sensitive the field is.
type FieldPolicy struct {
	LimitID        string `json:"limit_id"`
	Classification string `json:"classification"`
}

// SinkPolicy is intentionally untyped (plan 012's manifest shape varies
// per sink — an OpenRouter sink policy has entirely different keys from a
// Redis sink policy) — callers read specific keys they know about via the
// small typed accessors below rather than assuming a fixed shape.
type SinkPolicy map[string]any

// Manifest is the parsed, validated registry — always accessed through
// Load()'s returned pointer, which callers must treat as read-only; the
// exported accessor methods return copies specifically so a caller can
// never mutate the shared snapshot through a returned map/slice.
type Manifest struct {
	policyVersion       string
	requiredControls    []string
	fieldPolicies       map[string]FieldPolicy
	sinkPolicies        map[string]SinkPolicy
	reasonCodes         []string
	mandatoryMiddleware []string
}

// rawManifest mirrors manifest.json's on-disk shape for decoding only —
// Manifest itself keeps its fields private so nothing outside Load can
// construct one bypassing validation.
type rawManifest struct {
	PolicyVersion       string                 `json:"policy_version"`
	RequiredControls    []string               `json:"required_controls"`
	FieldPolicies       map[string]FieldPolicy `json:"field_policies"`
	SinkPolicies        map[string]SinkPolicy  `json:"sink_policies"`
	ReasonCodes         []string               `json:"reason_codes"`
	MandatoryMiddleware []string               `json:"mandatory_middleware"`
}

var (
	once     sync.Once
	snapshot *Manifest
	loadErr  error
)

// Load parses and validates the embedded manifest once per process and
// returns the same immutable snapshot on every subsequent call — plan 012
// §6.5's "snapshot immutable داخل memory هر process". Fails closed: a
// malformed or missing-mandatory-field manifest is an error the caller
// should treat as fatal at startup (§6.5 rule 3: "startup با manifest
// خراب... fail-fast است"), never silently substituted with an empty
// policy.
func Load() (*Manifest, error) {
	once.Do(func() {
		snapshot, loadErr = parseAndValidate(embeddedManifest)
	})
	return snapshot, loadErr
}

func parseAndValidate(raw []byte) (*Manifest, error) {
	var rm rawManifest
	if err := json.Unmarshal(raw, &rm); err != nil {
		return nil, fmt.Errorf("securitypolicy: manifest parse failed: %w", err)
	}

	if rm.PolicyVersion == "" {
		return nil, fmt.Errorf("securitypolicy: manifest missing policy_version")
	}
	if len(rm.FieldPolicies) == 0 {
		return nil, fmt.Errorf("securitypolicy: manifest has no field_policies")
	}
	if len(rm.SinkPolicies) == 0 {
		return nil, fmt.Errorf("securitypolicy: manifest has no sink_policies")
	}

	// The manifest must never carry a secret or raw user sample — scan its
	// own serialized bytes with inputguard's deterministic secret
	// detector as a defense-in-depth check against an accidental paste.
	if inputguard.HasSecretLike(string(raw)) {
		return nil, fmt.Errorf("securitypolicy: manifest content matched a secret-like pattern — refusing to load")
	}

	validClass := map[string]bool{
		"SECRET": true, "SENSITIVE_CONTENT": true, "PII": true,
		"SECURITY_METADATA": true, "PUBLIC_CONFIG": true,
		"TRUSTED_TEMPLATE": true, "UNTRUSTED_GENERATED": true,
	}
	for field, fp := range rm.FieldPolicies {
		if fp.LimitID == "" {
			return nil, fmt.Errorf("securitypolicy: field_policies[%s] missing limit_id", field)
		}
		if !validClass[fp.Classification] {
			return nil, fmt.Errorf("securitypolicy: field_policies[%s] has unknown classification %q", field, fp.Classification)
		}
	}

	return &Manifest{
		policyVersion:       rm.PolicyVersion,
		requiredControls:    append([]string(nil), rm.RequiredControls...),
		fieldPolicies:       rm.FieldPolicies,
		sinkPolicies:        rm.SinkPolicies,
		reasonCodes:         append([]string(nil), rm.ReasonCodes...),
		mandatoryMiddleware: append([]string(nil), rm.MandatoryMiddleware...),
	}, nil
}

// PolicyVersion is the only thing a service should expose in its own
// health/build metadata (plan 012 §6.5 rule 4) — never the manifest
// content, internal paths, or secrets.
func (m *Manifest) PolicyVersion() string { return m.policyVersion }

func (m *Manifest) RequiredControls() []string {
	return append([]string(nil), m.requiredControls...)
}

func (m *Manifest) ReasonCodes() []string {
	return append([]string(nil), m.reasonCodes...)
}

// FieldPolicy looks up one field's classification/limit reference —
// ok=false for an unregistered field name, the caller's own code should
// then fail closed (see shared/inputguard's identical "unregistered kind
// -> conservative default" convention) rather than assume no policy
// means no risk.
func (m *Manifest) FieldPolicy(field string) (FieldPolicy, bool) {
	fp, ok := m.fieldPolicies[field]
	return fp, ok
}

// SinkPolicy looks up one sink's policy map — returns a copy so a caller
// can never mutate the shared snapshot.
func (m *Manifest) SinkPolicy(sink string) (SinkPolicy, bool) {
	sp, ok := m.sinkPolicies[sink]
	if !ok {
		return nil, false
	}
	out := make(SinkPolicy, len(sp))
	for k, v := range sp {
		out[k] = v
	}
	return out, true
}

// RequiresControl reports whether name is in required_controls — the
// typical way a service's own startup check confirms it has what the
// registry expects of it.
func (m *Manifest) RequiresControl(name string) bool {
	for _, c := range m.requiredControls {
		if c == name {
			return true
		}
	}
	return false
}
