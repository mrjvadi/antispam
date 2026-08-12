package ruledsl

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/mrjvadi/antispamV2/shared/models"
)

// PipelineContext is the minimal set of facts a compiled Doc's `when` tree
// can match against — deliberately this package's own small struct rather
// than importing message-analyzer's real rules.PipelineContext (that
// would make a foundation package depend on a service, backwards from
// every other package in this repo). Wiring a real message's actual facts
// into this shape is a future consumer's job, not this plan's (shadow
// only, zero live callers).
type PipelineContext struct {
	Tokens       []string
	Domains      []string
	MessageType  string
	ScriptRatio  float64
	TextLength   int
	EntityCounts map[string]int
}

// Evaluate runs every compiled rule's `when` tree against ctx and returns
// one models.Finding per rule that matched — pure, read-only, no I/O, safe
// to call from any goroutine on a shared *CompiledRuleSet (nothing here
// mutates rs or ctx).
func (rs *CompiledRuleSet) Evaluate(ctx PipelineContext) []models.Finding {
	var findings []models.Finding
	for _, r := range rs.rules {
		if matchNode(r.root, ctx) {
			findings = append(findings, models.Finding{
				Type:           r.doc.Finding.Type,
				Detail:         fmt.Sprintf("matched dynamic rule %q", r.doc.ID),
				BaseSeverity:   r.doc.Finding.BaseSeverity,
				BaseConfidence: r.doc.Finding.BaseConfidence,
				ReasonCode:     r.doc.Finding.ReasonCode,
				RuleID:         r.doc.ID,
				RuleVersion:    r.doc.Version,
				Scope:          models.FindingScope{Type: r.doc.Scope.Type, ID: r.doc.Scope.ID},
			})
		}
	}
	return findings
}

func matchNode(n compiledNode, ctx PipelineContext) bool {
	switch n.kind {
	case NodeAll:
		for _, c := range n.children {
			if !matchNode(c, ctx) {
				return false
			}
		}
		return true
	case NodeAny:
		for _, c := range n.children {
			if matchNode(c, ctx) {
				return true
			}
		}
		return false
	case NodeNot:
		if n.child == nil {
			return true // an empty "not" negates a vacuous true — matches nothing to negate, stays inert rather than panicking
		}
		return !matchNode(*n.child, ctx)
	default: // NodeCondition
		return matchCondition(n, ctx)
	}
}

// matchCondition evaluates one leaf against ctx's facts. Field names are
// the small fixed set this package's PipelineContext exposes — an
// unrecognized field simply never matches (fail-closed: an unknown field
// name in an already-validated Doc is a caller/schema-version mismatch,
// not something that should silently match everything).
func matchCondition(n compiledNode, ctx PipelineContext) bool {
	c := n.cond
	switch c.Op {
	case OpTokenIn, OpTokenNotIn:
		// token_in/token_not_in: does any of the message's own tokens
		// (ctx.Tokens) appear in the rule's given token set (c.Value)?
		var set []string
		_ = unmarshalStringList(c.Value, &set)
		anyMatch := false
		for _, t := range ctx.Tokens {
			if slices.Contains(set, t) {
				anyMatch = true
				break
			}
		}
		if c.Op == OpTokenIn {
			return anyMatch
		}
		return !anyMatch

	case OpContainsAny, OpContainsAll:
		var list []string
		_ = unmarshalStringList(c.Value, &list)
		field := valueOf(c.Field, ctx)
		if c.Op == OpContainsAny {
			return slices.ContainsFunc(list, func(s string) bool { return strings.Contains(field, s) })
		}
		for _, s := range list {
			if !strings.Contains(field, s) {
				return false
			}
		}
		return true

	case OpDomainIn, OpDomainNotIn:
		var list []string
		_ = unmarshalStringList(c.Value, &list)
		in := slices.ContainsFunc(list, func(s string) bool { return slices.Contains(ctx.Domains, s) })
		if c.Op == OpDomainIn {
			return in
		}
		return !in

	case OpContains, OpNotContains, OpPrefix, OpSuffix, OpEq, OpNeq:
		var want string
		_ = unmarshalString(c.Value, &want)
		field := valueOf(c.Field, ctx)
		switch c.Op {
		case OpContains:
			return strings.Contains(field, want)
		case OpNotContains:
			return !strings.Contains(field, want)
		case OpPrefix:
			return strings.HasPrefix(field, want)
		case OpSuffix:
			return strings.HasSuffix(field, want)
		case OpEq:
			return field == want
		default: // OpNeq
			return field != want
		}

	case OpMessageTypeIs:
		var want string
		_ = unmarshalString(c.Value, &want)
		return ctx.MessageType == want

	case OpScriptRatioGT:
		var want float64
		_ = unmarshalFloat(c.Value, &want)
		return ctx.ScriptRatio > want

	case OpLengthGT, OpLengthLTE:
		var want float64
		_ = unmarshalFloat(c.Value, &want)
		if c.Op == OpLengthGT {
			return float64(ctx.TextLength) > want
		}
		return float64(ctx.TextLength) <= want

	case OpEntityCountGT, OpEntityCountGTE, OpEntityCountLT, OpEntityCountLTE:
		var want float64
		_ = unmarshalFloat(c.Value, &want)
		got := float64(ctx.EntityCounts[c.Field])
		switch c.Op {
		case OpEntityCountGT:
			return got > want
		case OpEntityCountGTE:
			return got >= want
		case OpEntityCountLT:
			return got < want
		default: // OpEntityCountLTE
			return got <= want
		}

	case OpRegexRE2:
		if n.regex == nil {
			return false // compiled without a regex (shouldn't happen post-Compile, but never treat as a match)
		}
		return n.regex.MatchString(valueOf(c.Field, ctx))

	default: // OpSimilarityGTE and anything else Compile should already have rejected
		return false
	}
}

// valueOf resolves a Condition's Field name against ctx for the string-ish
// operators (contains/eq/prefix/.../regex) — the only two fields this
// minimal PipelineContext exposes as plain strings are "message_type" and
// a joined view of tokens; anything else resolves to "" (fail-closed, see
// matchCondition's own doc comment).
func valueOf(field string, ctx PipelineContext) string {
	switch field {
	case "message_type":
		return ctx.MessageType
	case "tokens":
		return strings.Join(ctx.Tokens, " ")
	case "domains":
		return strings.Join(ctx.Domains, " ")
	default:
		return ""
	}
}

func unmarshalString(raw json.RawMessage, out *string) error {
	return json.Unmarshal(raw, out)
}

func unmarshalStringList(raw json.RawMessage, out *[]string) error {
	return json.Unmarshal(raw, out)
}

func unmarshalFloat(raw json.RawMessage, out *float64) error {
	return json.Unmarshal(raw, out)
}
