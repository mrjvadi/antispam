package ruledsl

// Limits bounds a Doc's cost before it's ever compiled or evaluated —
// plan 009 §7.3's validation limit list, made concrete. Every limit here
// exists to keep a single pathological (or adversarial) rule document from
// costing unbounded parse/compile/match time.
type Limits struct {
	// MaxNestingDepth bounds how deep all/any/not can nest. 5 is deep
	// enough for any realistic policy (an admin composing "all of (any of
	// (A, B), not C)" is already at depth 3) and shallow enough that a
	// pathological 1000-level-deep JSON document is rejected in
	// microseconds rather than walked.
	MaxNestingDepth int
	// MaxConditionCount bounds the total number of leaf Conditions across
	// the whole tree — independent of nesting depth, since a very wide
	// (not deep) `any` with thousands of leaves is just as much of a cost
	// problem as deep nesting.
	MaxConditionCount int
	// MaxListElements bounds any single condition's value list (e.g.
	// contains_any's phrase list, domain_in's domain list).
	MaxListElements int
	// MaxStringLength bounds any single string value (a phrase, a domain,
	// a field name).
	MaxStringLength int
	// MaxRegexLength bounds a compiled regex_re2 pattern's length — checked
	// against the pattern's own source length before compilation, so an
	// absurdly long pattern is rejected before regexp.Compile ever runs.
	MaxRegexLength int
	// MaxRulesPerGroup is a count the caller supplies (this package has no
	// way to know how many rules a group already has active) — Validate
	// compares it against len(docs) in the batch being validated. 0 means
	// "not enforced by this call" (the caller didn't supply a count).
	MaxRulesPerGroup int
}

// DefaultLimits returns the values documented on each Limits field above —
// a caller can start here and override individual fields rather than
// re-deriving every number from scratch.
func DefaultLimits() Limits {
	return Limits{
		MaxNestingDepth:   5,
		MaxConditionCount: 50,
		MaxListElements:   100,
		MaxStringLength:   500,
		MaxRegexLength:    200,
		MaxRulesPerGroup:  0,
	}
}
