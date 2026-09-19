# Command Engine

Single source of truth: command registry.

raw text -> candidate -> lexer -> parser -> AST -> target resolver -> permission -> policy -> action

Handlers نباید raw string را با strings.Fields به‌صورت مستقل parse کنند.

Destructive commands در parse مبهم fail-closed هستند.

Aliases بعد از normalization resolve می‌شوند.
