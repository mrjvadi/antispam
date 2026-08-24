package features

import (
	"context"
	"sync"
	"time"

	"github.com/mrjvadi/antispamV2/shared/mongostore"
)

// cacheTTL bounds how stale a switch can be. The set changes almost
// never — an operator flips one every few weeks at most — while
// IsEnabled is consulted on essentially every command, so this is
// cached in-process rather than in Redis: it removes a network round
// trip from the hot path entirely, at the cost of a switch taking up to
// this long to reach every running service.
//
// Short enough that "I turned it off" feels immediate to the operator,
// long enough that a busy fleet is not hammering Mongo. Deliberately not
// a Redis cache like groupsettings: this is one tiny fleet-wide list,
// not per-group state, so every replica converging independently is
// simpler than a shared invalidation protocol.
const cacheTTL = 15 * time.Second

// Store answers "is this capability switched on" and is safe for
// concurrent use.
type Store struct {
	mongo *mongostore.Store

	mu        sync.RWMutex
	disabled  map[ID]struct{}
	fetchedAt time.Time
}

func NewStore(mongo *mongostore.Store) *Store {
	return &Store{mongo: mongo, disabled: map[ID]struct{}{}}
}

// IsEnabled reports whether a feature is currently switched on.
//
// Fails OPEN on every error path: an unreachable Mongo, a decode
// failure, or a nil store all report enabled. A kill switch that
// silently disables the whole bot when its own storage hiccups would be
// far worse than one that briefly fails to disable something — the
// safe direction here is "keep working", the same posture every other
// best-effort lookup in this codebase takes.
func (s *Store) IsEnabled(ctx context.Context, id ID) bool {
	if s == nil || s.mongo == nil {
		return true
	}
	s.refreshIfStale(ctx)

	s.mu.RLock()
	defer s.mu.RUnlock()
	_, off := s.disabled[id]
	return !off
}

// Disabled returns a copy of the currently switched-off set — for the
// /superpanel screen, which needs the whole picture at once rather than
// one lookup per row.
func (s *Store) Disabled(ctx context.Context) map[ID]struct{} {
	out := map[ID]struct{}{}
	if s == nil || s.mongo == nil {
		return out
	}
	s.refreshIfStale(ctx)

	s.mu.RLock()
	defer s.mu.RUnlock()
	for id := range s.disabled {
		out[id] = struct{}{}
	}
	return out
}

// SetEnabled persists a switch and updates this replica's cache
// immediately, so the operator who flipped it sees the effect on their
// very next action rather than waiting out cacheTTL. Other replicas
// converge within cacheTTL on their own.
func (s *Store) SetEnabled(ctx context.Context, id ID, enabled bool, actorID int64) error {
	if s == nil || s.mongo == nil {
		return nil
	}
	if err := s.mongo.SetGlobalFeatureDisabled(ctx, string(id), !enabled, actorID); err != nil {
		return err
	}
	s.mu.Lock()
	if enabled {
		delete(s.disabled, id)
	} else {
		s.disabled[id] = struct{}{}
	}
	s.mu.Unlock()
	return nil
}

// refreshIfStale reloads the set when the cache has aged out. A failed
// reload keeps the previous set and leaves fetchedAt alone, so the next
// call retries rather than serving an empty set as though everything
// were enabled.
func (s *Store) refreshIfStale(ctx context.Context) {
	s.mu.RLock()
	fresh := time.Since(s.fetchedAt) < cacheTTL
	s.mu.RUnlock()
	if fresh {
		return
	}

	ids, err := s.mongo.GetDisabledFeatures(ctx)
	if err != nil {
		return
	}
	next := make(map[ID]struct{}, len(ids))
	for _, id := range ids {
		next[ID(id)] = struct{}{}
	}

	s.mu.Lock()
	s.disabled = next
	s.fetchedAt = time.Now()
	s.mu.Unlock()
}

// CommandEnabled is the command-gate helper: a command no feature claims
// is always allowed (core moderation has no switch), otherwise its
// owning feature decides.
func (s *Store) CommandEnabled(ctx context.Context, commandID string) bool {
	id, owned := FeatureForCommand(commandID)
	if !owned {
		return true
	}
	return s.IsEnabled(ctx, id)
}

// ToggleEnabled and RouteEnabled are the menu-filter helpers, same
// "unclaimed means always available" rule.
func (s *Store) ToggleEnabled(ctx context.Context, toggleKey string) bool {
	id, owned := FeatureForToggle(toggleKey)
	if !owned {
		return true
	}
	return s.IsEnabled(ctx, id)
}

func (s *Store) RouteEnabled(ctx context.Context, route string) bool {
	id, owned := FeatureForRoute(route)
	if !owned {
		return true
	}
	return s.IsEnabled(ctx, id)
}
