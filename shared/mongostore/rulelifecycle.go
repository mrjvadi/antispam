package mongostore

import (
	"context"
	"fmt"
	"slices"
)

// legalTransitions implements plan 009 §16.1's exact rule lifecycle graph
// as an explicit adjacency table — deliberately not a numeric-ordering
// check (e.g. "to's index > from's index"), so the "no hidden or direct
// candidate -> active transition" invariant is visible by inspection and
// immune to a future reordering of the RuleVersionStatus constants
// silently changing behavior. Every non-terminal state may additionally
// go to RuleVersionRejected; RuleVersionRejected and RuleVersionRetired
// are terminal (no outgoing transitions at all, including to each other).
var legalTransitions = map[RuleVersionStatus][]RuleVersionStatus{
	RuleVersionCandidate:   {RuleVersionDraft, RuleVersionRejected},
	RuleVersionDraft:       {RuleVersionValidating, RuleVersionRejected},
	RuleVersionValidating:  {RuleVersionShadow, RuleVersionRejected},
	RuleVersionShadow:      {RuleVersionReviewReady, RuleVersionRejected},
	RuleVersionReviewReady: {RuleVersionApproved, RuleVersionRejected},
	RuleVersionApproved:    {RuleVersionCanary, RuleVersionRejected},
	RuleVersionCanary:      {RuleVersionActive, RuleVersionRejected},
	RuleVersionActive:      {RuleVersionRetired, RuleVersionRejected},
	RuleVersionRetired:     {},
	RuleVersionRejected:    {},
}

// IsValidTransition reports whether from -> to is a legal single step in
// plan 009 §16.1's lifecycle graph.
func IsValidTransition(from, to RuleVersionStatus) bool {
	return slices.Contains(legalTransitions[from], to)
}

// SetVersionStatusChecked is SetVersionStatus plus an IsValidTransition
// guard — returns an error and writes nothing on an illegal transition,
// instead of silently accepting any status like the unchecked method
// does. SetVersionStatus itself is untouched (still directly callable by
// a caller that has already validated elsewhere, e.g. a migration
// script) — this is an additive, stricter sibling, not a replacement.
func (s *Store) SetVersionStatusChecked(ctx context.Context, ruleID string, version int, from, to RuleVersionStatus) error {
	if !IsValidTransition(from, to) {
		return fmt.Errorf("mongostore: illegal rule lifecycle transition %q -> %q for rule %q v%d", from, to, ruleID, version)
	}
	return s.SetVersionStatus(ctx, ruleID, version, to)
}
