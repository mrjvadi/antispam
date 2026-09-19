# Agent guide

This repository is a Go workspace monorepo for the Telegram moderation system.
Read `prog.md` before changing architecture or event contracts; it is the
authoritative design document.

## Verification

- `make test` runs unit tests with the race detector.
- `make test-integration` runs tests that require NATS, Redis and PostgreSQL.
- `make build` compiles every service, `shared`, and `db`.
- `make vet` runs `go vet` across services and shared packages.
- Run commands from the repository root. Child modules have their own
  `go.mod` files and are included by `go.work`.

## Boundaries

- Gateway receives updates and publishes events; it must not contain
  moderation rules.
- Dispatcher normalizes Telegram updates; it must not execute Telegram actions.
- Analyzer rules produce violations/actions but never call Telegram directly.
- Action worker is the only normal Telegram action executor.
- Use `ActionSendMessage` for ordinary notifications and `ActionWarn` only for
  actual moderation warnings.

## Security

- Never commit Telegram tokens, passwords, or populated Kubernetes Secrets.
- Never log raw tokens or include transport URLs containing tokens in responses.
- Keep Kubernetes credentials in the externally provisioned
  `tg-moderation-runtime` Secret.
- Avoid storing or logging clean private message content unnecessarily.

## Security Policy Registry

Before building a new service or a capability with a new source/sink (file
upload, webhook, external provider, HTML/URL/regex/dynamic config), load
`shared/securitypolicy`'s current manifest, declare that capability's data
classification, and pass `shared/securitypolicy/conformance`'s checks. Reuse
`shared/inputguard` for field validation rather than a local, duplicate
policy. See `prog.md` §84 for the full rule; this registry is authoritative
over anything said in a single conversation.

## Change handoff

Any behavior, deployment, schema, or operational change must add a dated entry
to `CHANGELOG.md` with verification results. Keep changes incremental and add a
focused regression test for every bug fix.
