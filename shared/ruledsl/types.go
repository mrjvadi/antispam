// Package ruledsl implements plan 009 §7.2-§7.4's Dynamic Rule DSL: a
// bounded, validated JSON AST for per-group configurable pattern matching
// — deliberately never Go code, SQL, Lua, or an arbitrary expression
// language. This package is foundation only (plan 022, Plan 009 Phases
// C-D child plan): schema types, a strict validator, and a pure
// compiler/evaluator. It has zero live callers — no service reads a
// Dynamic Rule from storage or fires a real action from one yet (that's
// Phase E, a separate, not-yet-written child plan).
package ruledsl

import "encoding/json"

// Doc is one Dynamic Rule document — plan 009 §7.2's exact JSON shape.
type Doc struct {
	ID                string      `json:"id"`
	Version           int         `json:"version"`
	Scope             Scope       `json:"scope"`
	Status            string      `json:"status"` // e.g. "shadow", "active" — Phase E owns the lifecycle state machine; this package only carries the value through
	Priority          int         `json:"priority"`
	NormalizerVersion string      `json:"normalizer_version"`
	When              Node        `json:"when"`
	Finding           FindingSpec `json:"finding"`
	Exceptions        Exceptions  `json:"exceptions"`
	ExpiresAt         *string     `json:"expires_at"` // RFC3339 or null; kept as a raw string here — Phase E owns real time parsing/expiry enforcement
}

// FindingSpec is the `finding` object a matched Doc produces — the
// template models.Finding is built from (RuleID/RuleVersion/Scope come
// from the owning Doc, not this struct).
type FindingSpec struct {
	Type           string   `json:"type"`
	BaseSeverity   int      `json:"base_severity"`
	BaseConfidence *float64 `json:"base_confidence,omitempty"`
	ReasonCode     string   `json:"reason_code,omitempty"`
}

// Scope identifies what a Doc applies to.
type Scope struct {
	Type string `json:"type"` // "group" or "global"
	ID   int64  `json:"id,omitempty"`
}

// Exceptions carries the standard exemption knobs every Dynamic Rule gets
// for free — evaluated by whatever future consumer wires this package in,
// not by Evaluate itself (Evaluate is pure pattern matching against facts;
// "is this user an admin/exempt" is caller-side context this package has
// no access to).
type Exceptions struct {
	Admins         bool     `json:"admins,omitempty"`
	ExemptUsers    bool     `json:"exempt_users,omitempty"`
	AllowedDomains []string `json:"allowed_domains,omitempty"`
}

// Op is one of plan 009 §7.3's allowed leaf-condition operators — a
// closed, explicit set. An operator string that isn't one of these
// constants fails validation immediately (fail-closed, per §7.3).
type Op string

const (
	OpEq             Op = "eq"
	OpNeq            Op = "neq"
	OpContains       Op = "contains"
	OpNotContains    Op = "not_contains"
	OpContainsAny    Op = "contains_any"
	OpContainsAll    Op = "contains_all"
	OpPrefix         Op = "prefix"
	OpSuffix         Op = "suffix"
	OpTokenIn        Op = "token_in"
	OpTokenNotIn     Op = "token_not_in"
	OpDomainIn       Op = "domain_in"
	OpDomainNotIn    Op = "domain_not_in"
	OpEntityCountGT  Op = "entity_count_gt"
	OpEntityCountGTE Op = "entity_count_gte"
	OpEntityCountLT  Op = "entity_count_lt"
	OpEntityCountLTE Op = "entity_count_lte"
	OpMessageTypeIs  Op = "message_type_is"
	OpScriptRatioGT  Op = "script_ratio_gt"
	OpLengthGT       Op = "length_gt"
	OpLengthLTE      Op = "length_lte"
	OpRegexRE2       Op = "regex_re2"
	OpSimilarityGTE  Op = "similarity_gte" // parses; Compile rejects it (plan 022 scope boundary — needs Plan 009 §6's variant dictionary, not built yet)
)

// knownOps is the closed set every Op must belong to.
var knownOps = map[Op]bool{
	OpEq: true, OpNeq: true, OpContains: true, OpNotContains: true,
	OpContainsAny: true, OpContainsAll: true, OpPrefix: true, OpSuffix: true,
	OpTokenIn: true, OpTokenNotIn: true, OpDomainIn: true, OpDomainNotIn: true,
	OpEntityCountGT: true, OpEntityCountGTE: true, OpEntityCountLT: true, OpEntityCountLTE: true,
	OpMessageTypeIs: true, OpScriptRatioGT: true, OpLengthGT: true, OpLengthLTE: true,
	OpRegexRE2: true, OpSimilarityGTE: true,
}

// Condition is a leaf node: `{"field": ..., "op": ..., "value": ...}`.
// Value is kept as raw JSON — its real shape (string/[]string/number)
// depends on Op, interpreted by Validate/Compile, not here.
type Condition struct {
	Field string          `json:"field"`
	Op    Op              `json:"op"`
	Value json.RawMessage `json:"value"`
}
