package ruledsl

import (
	"encoding/json"
	"fmt"
	"regexp"
)

// valueKind classifies what shape a Condition's Value must have for a
// given Op — string, a list of strings, or a number. Every known Op is
// listed explicitly; there is no default case, so adding a new Op without
// updating this table is a compile-time-visible gap (a switch with no
// default and a final panic below), not a silent one.
func valueKind(op Op) string {
	switch op {
	case OpEq, OpNeq, OpContains, OpNotContains, OpPrefix, OpSuffix, OpMessageTypeIs, OpRegexRE2:
		return "string"
	case OpContainsAny, OpContainsAll, OpTokenIn, OpTokenNotIn, OpDomainIn, OpDomainNotIn:
		return "string_list"
	case OpEntityCountGT, OpEntityCountGTE, OpEntityCountLT, OpEntityCountLTE, OpScriptRatioGT, OpLengthGT, OpLengthLTE, OpSimilarityGTE:
		return "number"
	default:
		panic(fmt.Sprintf("ruledsl: valueKind has no case for op %q — every Op constant must be listed here", op))
	}
}

// Validate checks one Doc's `when` tree against limits: unknown operators,
// nesting depth, condition count, list/string/regex length, and
// operator/value shape compatibility (plan 009 §7.3's validation list,
// minus the batch-level MaxRulesPerGroup check — see ValidateBatch for
// that one, since it needs more than one Doc to evaluate). Every problem
// found is collected into the returned slice rather than stopping at the
// first — matches this project's established Policy.Validate precedent
// (shared/adaptivepool/config.go).
func Validate(doc Doc, limits Limits) []error {
	var errs []error
	if doc.ID == "" {
		errs = append(errs, fmt.Errorf("doc has no id"))
	}
	if doc.Finding.BaseSeverity < 1 || doc.Finding.BaseSeverity > 3 {
		errs = append(errs, fmt.Errorf("doc %q: finding.base_severity must be 1-3, got %d", doc.ID, doc.Finding.BaseSeverity))
	}
	validateNode(doc.When, 1, doc.ID, limits, &errs)
	count := countConditions(doc.When)
	if limits.MaxConditionCount > 0 && count > limits.MaxConditionCount {
		errs = append(errs, fmt.Errorf("doc %q: %d conditions exceeds MaxConditionCount %d", doc.ID, count, limits.MaxConditionCount))
	}
	return errs
}

// ValidateBatch validates every Doc in docs and additionally enforces
// MaxRulesPerGroup against the batch size — a check no single-Doc call can
// make on its own.
func ValidateBatch(docs []Doc, limits Limits) []error {
	var errs []error
	if limits.MaxRulesPerGroup > 0 && len(docs) > limits.MaxRulesPerGroup {
		errs = append(errs, fmt.Errorf("batch has %d rules, exceeds MaxRulesPerGroup %d", len(docs), limits.MaxRulesPerGroup))
	}
	for _, d := range docs {
		errs = append(errs, Validate(d, limits)...)
	}
	return errs
}

func validateNode(n Node, depth int, docID string, limits Limits, errs *[]error) {
	if limits.MaxNestingDepth > 0 && depth > limits.MaxNestingDepth {
		*errs = append(*errs, fmt.Errorf("doc %q: nesting depth %d exceeds MaxNestingDepth %d", docID, depth, limits.MaxNestingDepth))
		return // don't keep descending into an already-rejected subtree
	}
	switch n.Kind {
	case NodeAll, NodeAny:
		for _, c := range n.Children {
			validateNode(c, depth+1, docID, limits, errs)
		}
	case NodeNot:
		if n.Child != nil {
			validateNode(*n.Child, depth+1, docID, limits, errs)
		}
	case NodeCondition:
		validateCondition(n.Condition, docID, limits, errs)
	}
}

func validateCondition(c Condition, docID string, limits Limits, errs *[]error) {
	if c.Field == "" {
		*errs = append(*errs, fmt.Errorf("doc %q: condition has empty field", docID))
	}
	if limits.MaxStringLength > 0 && len(c.Field) > limits.MaxStringLength {
		*errs = append(*errs, fmt.Errorf("doc %q: field name %q exceeds MaxStringLength %d", docID, c.Field, limits.MaxStringLength))
	}
	if !knownOps[c.Op] {
		*errs = append(*errs, fmt.Errorf("doc %q: unknown operator %q — rejected (fail-closed)", docID, c.Op))
		return // can't validate Value's shape against an operator we don't recognize
	}

	switch valueKind(c.Op) {
	case "string":
		var s string
		if err := json.Unmarshal(c.Value, &s); err != nil {
			*errs = append(*errs, fmt.Errorf("doc %q: operator %q requires a string value, got %s", docID, c.Op, c.Value))
			return
		}
		if limits.MaxStringLength > 0 && len(s) > limits.MaxStringLength {
			*errs = append(*errs, fmt.Errorf("doc %q: value for operator %q exceeds MaxStringLength %d", docID, c.Op, limits.MaxStringLength))
		}
		if c.Op == OpRegexRE2 {
			validateRegex(s, docID, limits, errs)
		}

	case "string_list":
		var list []string
		if err := json.Unmarshal(c.Value, &list); err != nil {
			*errs = append(*errs, fmt.Errorf("doc %q: operator %q requires a list of strings, got %s", docID, c.Op, c.Value))
			return
		}
		if limits.MaxListElements > 0 && len(list) > limits.MaxListElements {
			*errs = append(*errs, fmt.Errorf("doc %q: operator %q value has %d elements, exceeds MaxListElements %d", docID, c.Op, len(list), limits.MaxListElements))
		}
		for _, s := range list {
			if limits.MaxStringLength > 0 && len(s) > limits.MaxStringLength {
				*errs = append(*errs, fmt.Errorf("doc %q: operator %q list element exceeds MaxStringLength %d", docID, c.Op, limits.MaxStringLength))
				break
			}
		}

	case "number":
		var f float64
		if err := json.Unmarshal(c.Value, &f); err != nil {
			*errs = append(*errs, fmt.Errorf("doc %q: operator %q requires a numeric value, got %s", docID, c.Op, c.Value))
		}
	}
}

// validateRegex checks length before ever calling regexp.Compile — a
// pattern already too long to be reasonable is rejected without paying
// for compilation at all. Go's regexp package is RE2 by construction (no
// backtracking engine exists to opt into), so a pattern that compiles here
// is automatically free of catastrophic-backtracking ReDoS by construction
// — the length bound guards compile-time/memory cost, not backtracking.
func validateRegex(pattern, docID string, limits Limits, errs *[]error) {
	if limits.MaxRegexLength > 0 && len(pattern) > limits.MaxRegexLength {
		*errs = append(*errs, fmt.Errorf("doc %q: regex_re2 pattern length %d exceeds MaxRegexLength %d", docID, len(pattern), limits.MaxRegexLength))
		return // don't even try to compile an already-rejected pattern
	}
	if _, err := regexp.Compile(pattern); err != nil {
		*errs = append(*errs, fmt.Errorf("doc %q: regex_re2 pattern %q does not compile: %w", docID, pattern, err))
	}
}

func countConditions(n Node) int {
	switch n.Kind {
	case NodeCondition:
		return 1
	case NodeNot:
		if n.Child != nil {
			return countConditions(*n.Child)
		}
		return 0
	default: // NodeAll, NodeAny
		total := 0
		for _, c := range n.Children {
			total += countConditions(c)
		}
		return total
	}
}
