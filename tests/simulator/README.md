# Telegram simulator (fake, local)

Fully fake Telegram world for antispam's main path: real-shaped Bot API
updates in, every outbound Bot API call recorded, no real Telegram
connection, no real token, no customer data, no Docker/NATS/Redis/
Postgres/Mongo.

Real product code exercised: `message-analyzer` (`AnalyzeWithSnapshot`,
including the shared three-state producer immunity gate over VIP /
exempt / admin / creator and degraded snapshots),
`models.BuildActionsFromViolations`, `groupsettings.Settings` (filters /
dry-run). The fake executor mirrors action-worker's post-fix final gate
(missing Producer rejection, dry-run at execution time, immune/unknown
block, exact named service deletes) plus visible-notice + log-channel
notification; that mirroring is documented in `simulator.go` and does
not prove action-worker's own code. The capability registry stays
honest: 32 families, 13 executed, 19 blocked with reasons — no
full-coverage claim, and no independent scenario review is claimed.

Run:

```
export TMPDIR=$HOME/workspace/antispam-rules/tmp   # /tmp may be too small
cd tests
go test ./simulator/ -run 'TestSimulator|TestCapability' -v -count=1
```

Each scenario logs a `CHECKPOINT` line: detection, actions, fake API
calls, audit rows, notifications, origin and immune-hit flags. The
capability registry in `scenarios_test.go` lists every capability family
as executed or blocked with the reason; blocked means it needs a live
service and is not faked. Inspector scenarios (ungated delete,
missing Producer, dry-run queued action, degraded snapshot, join-request
hold) run in `TestSimulatorInspectorScenarios`.
