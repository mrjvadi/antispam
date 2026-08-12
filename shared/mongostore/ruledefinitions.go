// Package mongostore's ruledefinitions.go implements plan 009 §15.1's Rule
// Repository v1: MongoDB as the source of truth for dynamic rule
// *configuration* (flexible, document-shaped), scoped narrower than the
// plan's own long-term shape ("rule_definitions, rule_versions, rule_sets,
// variant_sets" as separate collections) to the v1 the plan itself names as
// acceptable: "rule_definitions with embedded immutable versions and a
// separate active pointer". variant_sets/rule_sets are not built this pass.
//
// Foundation only — no Dynamic Rule DSL/compiler exists yet (plan 009 §7.2),
// so Definition is stored and versioned as opaque text, never parsed or
// evaluated here; no live Rule Engine consumer reads this collection.
package mongostore

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

const ruleDefinitionsCollection = "rule_definitions"

// RuleVersionStatus is the rule lifecycle state machine (plan 009 §16.1).
// No transition validation is enforced by this package — a caller may set
// any status on any version. Enforcing the state machine's legal-transition
// graph belongs to whatever service owns rule lifecycle management, not yet
// built.
type RuleVersionStatus string

const (
	RuleVersionCandidate   RuleVersionStatus = "candidate"
	RuleVersionDraft       RuleVersionStatus = "draft"
	RuleVersionValidating  RuleVersionStatus = "validating"
	RuleVersionShadow      RuleVersionStatus = "shadow"
	RuleVersionReviewReady RuleVersionStatus = "review-ready"
	RuleVersionApproved    RuleVersionStatus = "approved"
	RuleVersionCanary      RuleVersionStatus = "canary"
	RuleVersionActive      RuleVersionStatus = "active"
	RuleVersionRetired     RuleVersionStatus = "retired"
	RuleVersionRejected    RuleVersionStatus = "rejected"
)

// RuleScope mirrors plan 009 §15.1's group_settings.rule_policy scoping.
type RuleScope string

const (
	RuleScopeGlobal     RuleScope = "global"
	RuleScopeFederation RuleScope = "federation"
	RuleScopeGroup      RuleScope = "group"
)

// RuleVersionDoc is one immutable version of a rule's definition. Once
// created, Definition/CreatedBy/CreatedAt never change — only Status is
// ever updated in place, recording where in the lifecycle this version
// currently sits.
type RuleVersionDoc struct {
	Version int `bson:"version"`
	// Definition is opaque DSL/config text — no compiler or interpreter
	// exists yet, so this package never parses it.
	Definition string            `bson:"definition"`
	Status     RuleVersionStatus `bson:"status"`
	CreatedBy  string            `bson:"created_by,omitempty"`
	CreatedAt  time.Time         `bson:"created_at"`
	Notes      string            `bson:"notes,omitempty"`
}

// RuleDefinitionDoc is one dynamic rule's full version history.
// RuleID is a caller-assigned string (not a Mongo ObjectID) specifically so
// PostgreSQL's workflow tables (rule_feedback, rule_activation_history) can
// reference it as a plain TEXT column, per plan 009 §15.2's "connected by
// rule ID/version, not a distributed transaction."
type RuleDefinitionDoc struct {
	RuleID   string           `bson:"_id"`
	Name     string           `bson:"name"`
	Scope    RuleScope        `bson:"scope"`
	ScopeID  int64            `bson:"scope_id,omitempty"` // group_id or federation id; 0 for global
	Versions []RuleVersionDoc `bson:"versions"`
	// ActiveVersion is a pointer into Versions, not a copy — 0 means no
	// version is currently active for this rule.
	ActiveVersion int       `bson:"active_version,omitempty"`
	CreatedAt     time.Time `bson:"created_at"`
	UpdatedAt     time.Time `bson:"updated_at"`
}

// CreateRuleDefinition inserts a new rule with its first version at
// RuleVersionCandidate — plan 009 §16.1's own starting state, never
// 'active' directly ("no hidden or direct candidate -> active transition
// is allowed").
func (s *Store) CreateRuleDefinition(ctx context.Context, ruleID, name string, scope RuleScope, scopeID int64, definition, createdBy string) error {
	now := time.Now().UTC()
	doc := RuleDefinitionDoc{
		RuleID:  ruleID,
		Name:    name,
		Scope:   scope,
		ScopeID: scopeID,
		Versions: []RuleVersionDoc{{
			Version: 1, Definition: definition, Status: RuleVersionCandidate,
			CreatedBy: createdBy, CreatedAt: now,
		}},
		CreatedAt: now,
		UpdatedAt: now,
	}
	_, err := s.db.Collection(ruleDefinitionsCollection).InsertOne(ctx, doc)
	return err
}

// AddRuleVersion appends a new immutable version at RuleVersionCandidate,
// returning its version number (existing max + 1).
func (s *Store) AddRuleVersion(ctx context.Context, ruleID, definition, createdBy string) (version int, err error) {
	existing, err := s.GetRuleDefinition(ctx, ruleID)
	if err != nil {
		return 0, err
	}
	if existing == nil {
		return 0, mongo.ErrNoDocuments
	}
	next := 1
	for _, v := range existing.Versions {
		if v.Version >= next {
			next = v.Version + 1
		}
	}
	newVersion := RuleVersionDoc{
		Version: next, Definition: definition, Status: RuleVersionCandidate,
		CreatedBy: createdBy, CreatedAt: time.Now().UTC(),
	}
	_, err = s.db.Collection(ruleDefinitionsCollection).UpdateOne(ctx,
		bson.M{"_id": ruleID},
		bson.M{
			"$push": bson.M{"versions": newVersion},
			"$set":  bson.M{"updated_at": time.Now().UTC()},
		},
	)
	if err != nil {
		return 0, err
	}
	return next, nil
}

// SetVersionStatus updates a specific version's lifecycle status in place —
// the version's own history of transitions belongs in PostgreSQL's
// rule_activation_history (shared/pgstore), not here; this method only
// records current state.
func (s *Store) SetVersionStatus(ctx context.Context, ruleID string, version int, status RuleVersionStatus) error {
	_, err := s.db.Collection(ruleDefinitionsCollection).UpdateOne(ctx,
		bson.M{"_id": ruleID, "versions.version": version},
		bson.M{
			"$set": bson.M{
				"versions.$.status": status,
				"updated_at":        time.Now().UTC(),
			},
		},
	)
	return err
}

// SetActiveVersion updates the rule's active-version pointer. It does not
// itself change the target version's Status — callers set that via
// SetVersionStatus (typically to RuleVersionActive) before or after
// pointing to it, as the two are recorded as separate, auditable steps.
func (s *Store) SetActiveVersion(ctx context.Context, ruleID string, version int) error {
	_, err := s.db.Collection(ruleDefinitionsCollection).UpdateOne(ctx,
		bson.M{"_id": ruleID},
		bson.M{"$set": bson.M{"active_version": version, "updated_at": time.Now().UTC()}},
	)
	return err
}

// GetRuleDefinition returns nil, nil (not an error) when ruleID doesn't exist.
func (s *Store) GetRuleDefinition(ctx context.Context, ruleID string) (*RuleDefinitionDoc, error) {
	var doc RuleDefinitionDoc
	err := s.db.Collection(ruleDefinitionsCollection).FindOne(ctx, bson.M{"_id": ruleID}).Decode(&doc)
	if err == mongo.ErrNoDocuments {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &doc, nil
}

// ListRuleDefinitionsByScope backs a future rule-management panel — listing
// every rule defined for a given scope (e.g. all group-scoped rules for one
// group, or every global rule).
func (s *Store) ListRuleDefinitionsByScope(ctx context.Context, scope RuleScope, scopeID int64) ([]RuleDefinitionDoc, error) {
	filter := bson.M{"scope": scope}
	if scope != RuleScopeGlobal {
		filter["scope_id"] = scopeID
	}
	cur, err := s.db.Collection(ruleDefinitionsCollection).Find(ctx, filter)
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)

	var docs []RuleDefinitionDoc
	if err := cur.All(ctx, &docs); err != nil {
		return nil, err
	}
	return docs, nil
}
