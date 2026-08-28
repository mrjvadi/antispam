// Package resolver is the declarative command engine's target-resolution
// stage — a thin seam, not a reimplementation. Real target resolution
// (reply > @username via Redis cache > numeric id, see the live 2026-08-18
// bug fix in its own doc comment) lives in
// services/command-handler/cmdhandler's resolveTarget, a method on
// Handler that reaches into that service's own Redis client. shared/
// commandengine cannot import services/command-handler to call it
// directly: services depend on shared, never the reverse — that would be
// an import cycle (cmdhandler already imports shared/commands et al.,
// and Phase 0 wires cmdhandler to call INTO shared/commandengine's
// executor, not the other way around).
//
// This is exactly the "resolver-sharing-with-cmdhandler cycle concern"
// flagged in the plan's own Phase 0 checklist. The chosen answer:
// dependency injection via a plain function type, not a shared
// reimplementation. cmdhandler passes its own h.resolveTarget method
// value in at the executor.Deps call site (a bound method value is just a
// func(context.Context, models.CommandEvent) (int64, error) — no adapter
// boilerplate needed) — so the logic has exactly one real owner
// (cmdhandler), and this package only defines the seam's shape plus a
// nil-safe fail-closed default.
package resolver

import (
	"context"
	"errors"

	"github.com/mrjvadi/antispamV2/shared/models"
)

// TargetFunc matches services/command-handler/cmdhandler's own
// (*Handler).resolveTarget signature exactly, so that method's value can
// be passed in directly with no wrapping.
type TargetFunc func(ctx context.Context, event models.CommandEvent) (int64, error)

// ErrNotConfigured is returned by Resolve when fn is nil — a caller that
// wired up the executor without a real target resolver. Fails closed
// (never resolves a bogus target) rather than panicking.
var ErrNotConfigured = errors.New("commandengine/resolver: no target resolver configured")

// Resolve calls fn, or fails closed if fn is nil.
func Resolve(ctx context.Context, fn TargetFunc, event models.CommandEvent) (int64, error) {
	if fn == nil {
		return 0, ErrNotConfigured
	}
	return fn(ctx, event)
}
