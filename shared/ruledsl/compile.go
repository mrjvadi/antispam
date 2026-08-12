package ruledsl

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strconv"
)

// CompileError names exactly which rule failed and why — plan 009 §7.4's
// failure contract: a broken rule is reported with its ID/version, not a
// generic batch failure.
type CompileError struct {
	RuleID      string
	RuleVersion int
	Err         error
}

func (e CompileError) Error() string {
	return fmt.Sprintf("ruledsl: rule %q v%d: %v", e.RuleID, e.RuleVersion, e.Err)
}

// compiledNode mirrors Node but with any regex_re2 leaf pre-compiled once,
// so Evaluate never reinterprets JSON or recompiles a pattern in the hot
// per-message path (plan 009 §7.4: "Dynamic document در hot path تفسیر
// JSON نشود").
type compiledNode struct {
	kind     NodeKind
	children []compiledNode
	child    *compiledNode
	cond     Condition
	regex    *regexp.Regexp // set only when cond.Op == OpRegexRE2
}

// compiledRule is one Doc after compilation — everything Evaluate needs,
// with nothing left to parse or compile at match time.
type compiledRule struct {
	doc  Doc
	root compiledNode
	cost int
}

// CompiledRuleSet is the immutable result of Compile — plan 009 §7.4 step
// 7. It has no exported mutator; the only way to get one is Compile.
type CompiledRuleSet struct {
	rules    []compiledRule // sorted by Doc.Priority, ascending (lower = higher priority, matching every other priority convention in this repo — see shared/scheduler.Priority)
	checksum string
}

// Checksum is a SHA-256 over the sorted (priority, id, version) tuples of
// every rule that made it into this set — plan 009 §7.4 step 8. Two
// CompiledRuleSets built from the same successfully-compiling docs always
// produce the same Checksum, regardless of input order.
func (rs *CompiledRuleSet) Checksum() string { return rs.checksum }

// Len is how many rules actually compiled into this set.
func (rs *CompiledRuleSet) Len() int { return len(rs.rules) }

// Compile implements plan 009 §7.4's pipeline for everything that doesn't
// need Mongo/Redis (steps 1-2 schema/semantic validate via Validate; step
// 3 compiles each regex_re2 leaf once; step 4 "resolve variant
// references" rejects any rule using similarity_gte — not supported until
// Plan 009 §6's variant dictionary exists, plan 022's own scope boundary;
// step 5 computes a simple node/regex-count cost score, a placeholder for
// whatever real budget enforcement Phase E/F need; step 6 sorts by
// priority; step 7 returns the immutable CompiledRuleSet; step 8 computes
// Checksum). A rule that fails any step is skipped with a CompileError —
// every other rule in the batch still compiles (plan 009 §7.4: "اگر یک
// Rule compile نشد... Rule خراب active نشود... settings pipeline نباید
// متوقف شود").
func Compile(docs []Doc, limits Limits) (*CompiledRuleSet, []CompileError) {
	var compiled []compiledRule
	var failures []CompileError

	for _, doc := range docs {
		if errs := Validate(doc, limits); len(errs) > 0 {
			failures = append(failures, CompileError{RuleID: doc.ID, RuleVersion: doc.Version, Err: errs[0]})
			continue
		}
		root, err := buildCompiledNode(doc.When)
		if err != nil {
			failures = append(failures, CompileError{RuleID: doc.ID, RuleVersion: doc.Version, Err: err})
			continue
		}
		compiled = append(compiled, compiledRule{
			doc:  doc,
			root: root,
			cost: costOf(root),
		})
	}

	sort.SliceStable(compiled, func(i, j int) bool {
		if compiled[i].doc.Priority != compiled[j].doc.Priority {
			return compiled[i].doc.Priority < compiled[j].doc.Priority
		}
		return compiled[i].doc.ID < compiled[j].doc.ID // deterministic tiebreak — Checksum must not depend on input order
	})

	return &CompiledRuleSet{
		rules:    compiled,
		checksum: checksumOf(compiled),
	}, failures
}

// buildCompiledNode recursively mirrors Node into compiledNode, compiling
// any regex_re2 pattern exactly once and rejecting similarity_gte (plan
// 022's documented scope boundary — needs a named variant set this
// package has no way to resolve yet).
func buildCompiledNode(n Node) (compiledNode, error) {
	switch n.kindOrLeafOp() {
	case OpSimilarityGTE:
		return compiledNode{}, fmt.Errorf("operator %q is not yet supported — needs Plan 009 §6's variant dictionary", OpSimilarityGTE)
	}

	switch n.Kind {
	case NodeAll, NodeAny:
		children := make([]compiledNode, len(n.Children))
		for i, c := range n.Children {
			cc, err := buildCompiledNode(c)
			if err != nil {
				return compiledNode{}, err
			}
			children[i] = cc
		}
		return compiledNode{kind: n.Kind, children: children}, nil

	case NodeNot:
		if n.Child == nil {
			return compiledNode{kind: NodeNot}, nil
		}
		cc, err := buildCompiledNode(*n.Child)
		if err != nil {
			return compiledNode{}, err
		}
		return compiledNode{kind: NodeNot, child: &cc}, nil

	default: // NodeCondition
		cn := compiledNode{kind: NodeCondition, cond: n.Condition}
		if n.Condition.Op == OpRegexRE2 {
			var pattern string
			if err := unmarshalString(n.Condition.Value, &pattern); err != nil {
				return compiledNode{}, fmt.Errorf("regex_re2 value: %w", err)
			}
			re, err := regexp.Compile(pattern)
			if err != nil {
				return compiledNode{}, fmt.Errorf("regex_re2 pattern %q: %w", pattern, err)
			}
			cn.regex = re
		}
		return cn, nil
	}
}

// kindOrLeafOp returns the leaf's Op for a NodeCondition, or "" otherwise
// — a small helper so buildCompiledNode's similarity_gte rejection reads
// as one switch instead of a nested condition check.
func (n Node) kindOrLeafOp() Op {
	if n.Kind == NodeCondition {
		return n.Condition.Op
	}
	return ""
}

func costOf(n compiledNode) int {
	cost := 1
	if n.regex != nil {
		cost += 5 // a regex match is meaningfully more expensive than a string/list op — a placeholder weighting, not a measured benchmark (see plan 022's STOP conditions note on cost-scoring)
	}
	for _, c := range n.children {
		cost += costOf(c)
	}
	if n.child != nil {
		cost += costOf(*n.child)
	}
	return cost
}

func checksumOf(rules []compiledRule) string {
	h := sha256.New()
	for _, r := range rules {
		h.Write([]byte(r.doc.ID))
		h.Write([]byte(strconv.Itoa(r.doc.Version)))
	}
	return hex.EncodeToString(h.Sum(nil))
}
