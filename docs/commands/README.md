# Command reference

This is a generated reference for every command and lock currently
migrated onto the declarative command engine (`shared/commandengine/`) —
the YAML-driven pipeline described in
`/home/javad/.claude/plans/shimmying-rolling-pillow.md`. It documents the
real, live state of `config/commands/**/*.yaml` and `config/locks/*.yaml`
as of **2026-08-28**, cross-checked against `settings/commands.json` (the
real trigger words), `shared/commandengine/registry/symbols.go` (the
permission/action symbol tables), and the real executor/handler Go code.

**Not every command in the bot is here.** Roughly half the command set
(Phase 5's simulation work, and every command each phase's own triage
explicitly left unmigrated — see each page's "Deliberately NOT migrated"
section) is still served entirely by `services/command-handler/
cmdhandler/handler.go`'s original switch, plus a fallback path in
`shared/commands/commands.go` for anything the new registry doesn't
recognize. **Both of those still exist and are still load-bearing** — this
documentation does not imply, and this pass did not perform, any cutover
or deletion of that old system. See "Scope of this pass" below.

## Categories

| Category | Commands | Page |
|---|---|---|
| Moderation | 10 (ban, unban, kick, mute, unmute, warn, promote, demote, lock, unlock) | [moderation.md](moderation.md) |
| Users | 6 (settitle, cleartitle, exempt, unexempt, addvip, removevip) | [users.md](users.md) |
| Federation | 5 (newfed, renamefed, joinfed, leavefed, fedinfo) | [federation.md](federation.md) |
| Scheduling | 1 (schedulepost) | [scheduling.md](scheduling.md) |
| Notes | 2 (savenote, clearnote) | [notes.md](notes.md) |
| Filters | 2 (savefilter, stopfilter) | [filters.md](filters.md) |
| Locks | 52 (content/media/text/service catalogs) | [locks.md](locks.md) |

**26 commands + 52 locks documented**, matching every file currently under
`config/commands/**/*.yaml` and `config/locks/*.yaml` — confirmed by
listing those directories directly for this pass, not assumed from an
older count.

## How this works (pipeline overview)

Each migrated command flows through `shared/commandengine/`'s six
subpackages, in this order, for a real incoming message:

1. **Lexer** (`shared/commandengine/lexer`) — a thin wrapper, not a
   reimplementation, around the existing `shared/commands.ResolveText` /
   `ResolveForGroup`. Turns raw incoming text into a `(canonical command ID,
   remaining argument text)` pair, handling ZWNJ/harakat/Arabic-letter-form
   normalization and per-group Redis trigger-word overrides — logic that
   already existed and is unchanged by the command engine.
2. **Registry** (`shared/commandengine/registry`) — loads and validates
   every `config/commands/**/*.yaml` file at startup against
   `config/schemas/command.schema.json`, fail-closed: a file that doesn't
   parse or doesn't validate is logged and skipped (that command simply
   falls back to the old hardcoded table), never crashes the process. Also
   decodes the symbolic `permission.required` / `execution.action` /
   `target.types` strings into real Go values
   (`groupsettings.PermXxx`, `models.ActionType`,
   `commands.TargetShape`) via `registry/symbols.go`'s explicit translation
   tables.
3. **Parser** (`shared/commandengine/parser`) — turns a command's declared
   `arguments:` list (name/type/required/consume_rest) plus the raw
   argument text into named, typed values — the one generic,
   config-driven replacement for this project's several hand-rolled
   first-token splitters. Only `duration`, `text`, and `integer` argument
   types exist today; several bespoke commands (warn, exempt, settitle,
   schedulepost, ...) deliberately declare **no** `arguments:` list at all
   and pass the raw event through untouched to their real handler instead,
   because their existing parsing has its own quirks that this generic
   parser doesn't (and shouldn't) reproduce.
4. **Resolver** (`shared/commandengine/resolver`) — a dependency-injection
   seam, not a reimplementation: the real user-target resolution logic
   (reply > `@username` > numeric id) still lives in
   `services/command-handler/cmdhandler`'s `resolveTarget` method, passed
   in as a plain function value at startup (`shared` cannot import a
   `services/*` package, so this is the only cycle-free way to reuse it).
5. **Validator** (`shared/commandengine/validator`) — compiles
   `config/schemas/*.schema.json` (JSON Schema draft 2020-12, via
   `github.com/santhosh-tekuri/jsonschema/v5`) and validates every YAML
   document against it before the registry ever decodes it into Go.
6. **Executor** (`shared/commandengine/executor`) — runs the validated
   command. Most commands use the plain shape (`Execute`): resolve target →
   check protected-target policy → build and publish one
   `models.ActionRequest` → confirm → audit — the same generic tail
   `handler.go`'s old dispatch already used for ban/mute/kick/etc. Seven
   other `execution.kind` values exist for commands that don't fit that
   shape (`settings_toggle` for lock/unlock, `warn_escalation` for warn,
   `list_membership` for exempt/vip, `custom_title` for settitle/cleartitle,
   `federation_action`, `scheduled_post_action`, `named_entry` for
   notes/filters) — each one sequences calls into the real, unmodified
   `cmdhandler` functions rather than reimplementing their logic. See each
   category page above for exactly which kind each command uses.

`shared/commands.Get(id)` is the actual integration point: it checks the
new YAML registry first (via `commandengine.LookupDefinition`), falling
back to the old hardcoded `registry []Spec` table
(`shared/commands/commands.go`) for anything not yet migrated. Every
caller — dispatcher, `handler.go`, `/help`, `/panel` — keeps working
unmodified regardless of which system actually answered.

## Scope of this pass

This documentation was generated read-only against real config/code — no
`.go` file, and no file under `config/`, was modified to produce it. In
particular:

- `services/command-handler/cmdhandler/handler.go`'s old switch/case
  dispatch is untouched and still handles every command not listed as
  migrated above.
- `shared/commands/commands.go`'s fallback-to-old-registry path is
  untouched.
- `shared/commandengine/commandengine.go`'s fallback wiring is untouched.

Deleting the old switch and removing the fallback path (the other half of
the plan's own Phase 6 description) is a **separate, later, deliberate
decision** — not performed here, and not implied to be safe by this
documentation's existence. Several sub-commands (`/warns`, `fedbans`,
`listposts`, and others — see each category page's own "Deliberately NOT
migrated" section) are permanently expected to stay on the old system, by
explicit design triage in earlier phases, not as a temporary gap.

## Accuracy check performed for this pass

Every command YAML's documented trigger words were cross-checked against
the real `settings/commands.json` entry for its `legacy_id` — no drift
found. Every command and lock YAML was confirmed to load and validate
against its real JSON Schema by running the project's own existing test
suites (`shared/commandengine/...`, `tests/unit/commandengine/...`,
`tests/unit/locks/...`) rather than a new one-off script — all passed with
zero failures, meaning every file catalogued here is genuinely loadable by
the running binaries today, not just plausible-looking YAML.
