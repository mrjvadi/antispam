// Package lexer is the declarative command engine's tokenization step —
// but it deliberately contains almost no code of its own. Every hard part
// of turning raw incoming text into a (canonical ID, remaining args) pair
// — ZWNJ/harakat/Arabic-letter-form normalization, per-group Redis
// trigger-word overrides, longest-multi-word-match — already exists,
// already works, and is already heavily tested in shared/commands
// (Resolve/ResolveText/ResolveForGroup and friends). Reimplementing any
// of that here would be exactly the kind of unnecessary duplication this
// project's own conventions warn against, so this package is a thin,
// named wrapper: it exists so the pipeline described in the plan
// (Lexer -> Parser -> ... ) has a real, importable stage, while the
// actual resolution logic has exactly one owner.
package lexer

import (
	"context"

	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
)

// Token is what the lexer stage hands to the rest of the pipeline: the
// canonical command ID text resolved to, plus the raw argument text that
// followed it (byte-exact, per ResolveText's own contract).
type Token struct {
	ID   commands.ID
	Args string
}

// Lex resolves raw text using only the global catalog (embedded baseline
// + any operator override/NATS update) — see commands.ResolveText.
func Lex(raw string) (Token, bool) {
	id, args, ok := commands.ResolveText(raw)
	if !ok {
		return Token{}, false
	}
	return Token{ID: id, Args: args}, true
}

// LexForGroup is Lex plus the per-group custom-trigger-word layer — see
// commands.ResolveForGroup. Unlike ResolveText's whole-message longest-
// prefix search, ResolveForGroup matches a single already-isolated
// candidate word; call sites that need the longest-prefix behavior with
// group overrides should keep using dispatcher's existing resolution path
// (unchanged by this package) rather than this convenience wrapper.
func LexForGroup(ctx context.Context, redis *redisstore.Store, groupID int64, raw string) (commands.ID, bool) {
	return commands.ResolveForGroup(ctx, redis, groupID, raw)
}
