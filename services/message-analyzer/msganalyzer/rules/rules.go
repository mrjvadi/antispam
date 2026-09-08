// Package rules implements message-analyzer's Rule Engine and Plugin System
// (prog.md §14/§15): every moderation check is a compile-time registered
// Rule operating only on a PipelineContext — no Rule may reach into Redis,
// Mongo, or Postgres directly. I/O-dependent facts (flood counters,
// cross-group membership) are fetched once by the analyzer and handed to
// rules as precomputed context fields, keeping Evaluate pure and testable.
package rules

import (
	"context"

	"github.com/mrjvadi/antispamV2/shared/groupsettings"
	"github.com/mrjvadi/antispamV2/shared/models"
)

// PipelineContext (prog.md §13) carries everything a Rule needs for one
// message — built once per message by the analyzer before running the
// Registry.
type PipelineContext struct {
	Event      models.TextEvent
	Normalized string
	Hash       string
	Settings   groupsettings.Settings

	// Resolved thresholds: per-group override when set, else system default.
	MaxLinks            int
	MaxHashtags         int
	FloodMax            int
	CrossGroupThreshold int
	// MaxTextLength backs LongTextRule — per-group override when
	// Settings.MaxTextLength is set, else the rule's own constructor
	// default (see LongTextRule.Evaluate).
	MaxTextLength int
	// MinTextLength backs ShortTextRule — the group's Settings.MinTextLength,
	// or 0 when unset. Unlike MaxTextLength there is no system-default
	// fallback: 0 means the rule does not run at all (see ShortTextRule).
	MinTextLength int

	// Precomputed I/O facts — fetched by the analyzer, never by a Rule.
	FloodCount       int64
	CrossGroupCount  int64
	CrossGroupGroups []string
	// DuplicateCount backs DuplicateMessageRule (پیام تکراری) — how many
	// times this exact hash has been seen from this user in this group
	// within the dedup TTL, including this message.
	DuplicateCount int64

	Profanity map[string]struct{}

	// DryRun (prog.md §42) doesn't change rule evaluation — every Rule
	// still runs and reports findings normally, so admins can see what
	// would match. It's carried here for explainability/traceability
	// (visible on the completed pipeline context); the actual publish-vs-
	// log branching happens in the analyzer after Registry.Run returns.
	DryRun bool

	// ShadowNormalizerVersion (plan 009 Phase B) records which version of
	// the shadow normalizer package ran alongside the legacy pipeline for
	// this message — carried through to evidence for later correlation,
	// never read by any Rule.
	ShadowNormalizerVersion string
}

// RuleResult is what a Rule hands back to the Registry.
type RuleResult struct {
	Violations []models.Violation
	// Definitive marks this result as high-confidence enough that
	// lower-priority cosmetic rules may be skipped (prog.md §16) — e.g. a
	// cross-group spam hit already resolves to the strongest action
	// (global ban), so nothing a lower-priority rule finds could change
	// the outcome.
	Definitive bool
}

// Rule is the interface every moderation check implements (prog.md §14).
type Rule interface {
	Name() string
	Version() string
	Priority() int // lower runs first
	Applies(ctx *PipelineContext) bool
	Evaluate(ctx context.Context, pctx *PipelineContext) (RuleResult, error)
}
