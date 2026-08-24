package commands

import (
	"context"

	"github.com/mrjvadi/antispamV2/shared/redisstore"
)

// ResolveForGroup is Resolve plus a per-group custom-trigger-word layer on
// top: a group can rename an existing command to its own word via
// /setcommandword (shared/redisstore's GroupCommandTrigger methods), on
// top of (never replacing) the global JSON catalog every group shares.
//
// The global catalog is checked first and is a pure in-memory map lookup —
// Redis is only ever consulted when raw doesn't already match a global
// trigger word, so recognizing an ordinary, unmodified command costs
// nothing extra. redis == nil (e.g. a call site with no Redis client
// wired, or a unit test) degrades to plain Resolve.
//
// Scope note: this is wired only at dispatcher's real command-resolution
// edges (an incoming /-prefixed or @botname-suffixed command, or a
// callback-query's data), not into the bare/no-prefix Persian-style
// command pre-filter — that pre-filter runs on every plain-text message a
// group receives, and a Redis round trip there for every ordinary chat
// message would be a real hot-path cost. A group's custom word therefore
// currently only triggers its command when typed with the bot prefix
// (e.g. "/بزن" or "@bot بزن"), not bare ("بزن" alone) — a deliberate,
// flagged v1 limitation, not an oversight.
func ResolveForGroup(ctx context.Context, redis *redisstore.Store, groupID int64, raw string) (ID, bool) {
	if id, ok := Resolve(raw); ok {
		return id, true
	}
	if redis == nil {
		return "", false
	}
	idStr, found, err := redis.ResolveGroupCommandTrigger(ctx, groupID, raw)
	if err != nil || !found {
		return "", false
	}
	return ID(idStr), true
}

// ResolveForGroupLanguages applies the group's allowed global languages first,
// then preserves its explicit Redis-backed custom alias layer. A custom alias
// is group-owned configuration rather than a language-catalog alias, so it is
// intentionally not filtered by the global language selection.
func ResolveForGroupLanguages(ctx context.Context, redis *redisstore.Store, groupID int64, raw string, languages ...string) (ID, bool) {
	if id, ok := ResolveForLanguages(raw, languages...); ok {
		return id, true
	}
	if redis == nil {
		return "", false
	}
	idStr, found, err := redis.ResolveGroupCommandTrigger(ctx, groupID, raw)
	if err != nil || !found {
		return "", false
	}
	return ID(idStr), true
}
