package models

import "strconv"

// FindingScope identifies what a Finding (and the Dynamic Rule that
// produced it) applies to — plan 009 §7.2's `scope` object.
type FindingScope struct {
	Type string `json:"type"` // "group" or "global"
	ID   int64  `json:"id,omitempty"`
}

// Finding is the result type Dynamic Rules produce (plan 009 §7.2) —
// distinct from Violation (reserved for the built-in, compile-time Go
// Rule implementations in services/message-analyzer/msganalyzer/rules).
// ToViolation bridges a Finding into the existing severity→action
// pipeline (BuildActionsFromViolations) without that pipeline needing to
// know Dynamic Rules exist at all.
type Finding struct {
	Type           string       `json:"type"`
	Detail         string       `json:"detail"`
	BaseSeverity   int          `json:"base_severity"`
	BaseConfidence *float64     `json:"base_confidence,omitempty"`
	ReasonCode     string       `json:"reason_code,omitempty"`
	RuleID         string       `json:"rule_id"`
	RuleVersion    int          `json:"rule_version"`
	Scope          FindingScope `json:"scope"`
}

// ToViolation adapts a Finding onto the existing Violation shape —
// field-for-field, so BuildActionsFromViolations needs zero changes to
// accept a Dynamic-Rule-sourced Finding alongside a built-in Go rule's
// Violation (plan 009 §7: "Violation فعلی را با adapter پشتیبانی کن...
// policy mapping فعلی را بدون تغییر behavior wrap کن"). BaseConfidence's
// nil-passthrough matches Violation.Confidence's own "nil = unscored"
// convention exactly — no new sentinel invented.
func (f Finding) ToViolation() Violation {
	return Violation{
		Type:        ViolationType(f.Type),
		Detail:      f.Detail,
		Severity:    f.BaseSeverity,
		Rule:        f.RuleID,
		RuleVersion: strconv.Itoa(f.RuleVersion),
		Confidence:  f.BaseConfidence,
	}
}
