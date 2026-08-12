// Package rulesnapshot connects three already-built pieces that had never
// been wired together (plan 009 §23 Phase E, plan 023): the Mongo Rule
// Repository (shared/mongostore's rule_definitions collection), the
// Dynamic Rule DSL compiler (shared/ruledsl), and the Redis snapshot cache
// (shared/redisstore's rules:snapshot/rules:active keys). Mongo stays the
// sole source of truth throughout — Redis is purely a cache, and a Mongo
// read failure here never touches (clears or overwrites) whatever
// snapshot Redis already has, matching plan 009 §15.3's "compile
// failure -> last known good snapshot" contract.
//
// Foundation only — no service calls this package yet (shadow, matching
// plan 022's ruledsl posture); Phase F (rule management UI/lifecycle) is
// expected to be the first real caller.
package rulesnapshot

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/mrjvadi/antispamV2/shared/mongostore"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
	"github.com/mrjvadi/antispamV2/shared/ruledsl"
)

type Store struct {
	mongo *mongostore.Store
	redis *redisstore.Store
}

func New(mongo *mongostore.Store, redis *redisstore.Store) *Store {
	return &Store{mongo: mongo, redis: redis}
}

// BuildDocs fetches every rule definition scoped to groupID plus every
// global-scoped rule, and for each one whose ActiveVersion is set, parses
// that version's Definition text as a ruledsl.Doc. A single rule's parse
// failure (bad JSON, or ActiveVersion pointing at a version that doesn't
// exist) is collected into the returned []ruledsl.CompileError and
// skipped — every other rule still contributes a Doc, the same isolation
// principle ruledsl.Compile itself uses one layer down. The returned error
// is non-nil only for a total failure (e.g. Mongo unreachable) — never for
// a per-rule parse problem.
func (s *Store) BuildDocs(ctx context.Context, groupID int64) ([]ruledsl.Doc, []ruledsl.CompileError, error) {
	groupDefs, err := s.mongo.ListRuleDefinitionsByScope(ctx, mongostore.RuleScopeGroup, groupID)
	if err != nil {
		return nil, nil, fmt.Errorf("list group-scoped rules: %w", err)
	}
	globalDefs, err := s.mongo.ListRuleDefinitionsByScope(ctx, mongostore.RuleScopeGlobal, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("list global-scoped rules: %w", err)
	}

	defs := make([]mongostore.RuleDefinitionDoc, 0, len(groupDefs)+len(globalDefs))
	defs = append(defs, groupDefs...)
	defs = append(defs, globalDefs...)

	var docs []ruledsl.Doc
	var errs []ruledsl.CompileError
	for _, def := range defs {
		if def.ActiveVersion == 0 {
			continue // no active version — this rule is not currently in force
		}
		var active *mongostore.RuleVersionDoc
		for i := range def.Versions {
			if def.Versions[i].Version == def.ActiveVersion {
				active = &def.Versions[i]
				break
			}
		}
		if active == nil {
			errs = append(errs, ruledsl.CompileError{RuleID: def.RuleID, RuleVersion: def.ActiveVersion,
				Err: fmt.Errorf("active_version %d not found among this rule's versions", def.ActiveVersion)})
			continue
		}
		var doc ruledsl.Doc
		if err := json.Unmarshal([]byte(active.Definition), &doc); err != nil {
			errs = append(errs, ruledsl.CompileError{RuleID: def.RuleID, RuleVersion: active.Version,
				Err: fmt.Errorf("parse definition: %w", err)})
			continue
		}
		docs = append(docs, doc)
	}
	return docs, errs, nil
}

// RefreshSnapshot rebuilds groupID's rule set from Mongo, compiles it, and
// (only on success) caches it into Redis. On a total failure — Mongo
// unreachable, a Redis read/write error — the existing cached snapshot, if
// any, is left completely untouched: this method only ever advances the
// cache forward on success, never clears it on failure. The returned
// []ruledsl.CompileError merges BuildDocs's per-rule parse failures with
// Compile's per-rule compile failures — both are "this specific rule
// didn't make it into the compiled set," worth reporting the same way to
// a caller.
func (s *Store) RefreshSnapshot(ctx context.Context, groupID int64, limits ruledsl.Limits, ttl time.Duration) (*ruledsl.CompiledRuleSet, []ruledsl.CompileError, error) {
	docs, parseErrs, err := s.BuildDocs(ctx, groupID)
	if err != nil {
		return nil, nil, fmt.Errorf("build docs: %w", err)
	}

	rs, compileErrs := ruledsl.Compile(docs, limits)
	allErrs := append(parseErrs, compileErrs...)

	data, err := json.Marshal(docs)
	if err != nil {
		return rs, allErrs, fmt.Errorf("marshal docs for cache: %w", err)
	}

	curVersion, _, err := s.redis.GetActiveRuleVersion(ctx, groupID)
	if err != nil {
		return rs, allErrs, fmt.Errorf("read current active version: %w", err)
	}
	nextVersion := curVersion + 1

	// Write the snapshot bytes BEFORE advancing the active-version pointer
	// — a concurrent reader following GetActiveRuleVersion can never
	// observe a pointer to a version whose snapshot isn't written yet
	// (plan 023 Step 2's "Lua/version guard" answer: ordering, not a
	// single atomic script — see that plan's own reasoning for why this
	// is sufficient for the race it targets).
	if err := s.redis.SetRuleSnapshot(ctx, groupID, nextVersion, data, ttl); err != nil {
		return rs, allErrs, fmt.Errorf("write snapshot: %w", err)
	}
	if err := s.redis.SetActiveRuleVersion(ctx, groupID, nextVersion, ttl); err != nil {
		return rs, allErrs, fmt.Errorf("advance active version pointer: %w", err)
	}

	return rs, allErrs, nil
}

// LoadCompiledSnapshot reads the cached Docs JSON for groupID from Redis
// and compiles it locally — the "local in-process parsed cache keyed by
// version" plan 009 §15.3 describes. Redis holds validated source data,
// not a serialized compiled object (ruledsl.CompiledRuleSet deliberately
// has no exported serialization — see plan 022), so every read pays a
// cheap local recompilation (pure regex compilation, not I/O) instead of
// a Mongo round-trip. found=false (no error) on a clean cache miss, so a
// caller falls back to RefreshSnapshot.
func (s *Store) LoadCompiledSnapshot(ctx context.Context, groupID int64, limits ruledsl.Limits) (rs *ruledsl.CompiledRuleSet, version int, found bool, err error) {
	version, found, err = s.redis.GetActiveRuleVersion(ctx, groupID)
	if err != nil || !found {
		return nil, 0, false, err
	}
	data, found, err := s.redis.GetRuleSnapshot(ctx, groupID, version)
	if err != nil {
		return nil, 0, false, err
	}
	if !found {
		return nil, 0, false, nil // pointer exists but the snapshot itself expired/missing — treat as a miss
	}
	var docs []ruledsl.Doc
	if err := json.Unmarshal(data, &docs); err != nil {
		return nil, 0, false, fmt.Errorf("unmarshal cached docs: %w", err)
	}
	rs, _ = ruledsl.Compile(docs, limits) // per-rule compile errors were already surfaced at RefreshSnapshot time; a cached doc set is already known-parseable JSON
	return rs, version, true, nil
}
