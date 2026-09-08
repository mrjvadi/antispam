# ── Build ────────────────────────────────────────────────────────────────────
FROM golang:1.26-alpine AS builder

RUN apk add --no-cache git ca-certificates tzdata

WORKDIR /src
COPY . .
# The root module uses local replace directives for db/, shared/, and the
# service modules. Their go.mod files must exist before Go resolves the
# dependency graph; copying only the root manifest made every clean Docker
# build fail at `go mod download` with "db/go.mod: no such file".
#
# GOSUMDB=off: found live (2026-09-04) — a module whose go.work.sum only
# carries its go.mod hash (never fully downloaded before, e.g. a fresh
# transitive dependency) makes `go mod download` reach out to
# sum.golang.org to verify the actual module zip. That network path from
# this build host hung for ~29 minutes before failing with "unexpected
# EOF", wasting most of an already slow (GOFLAGS=-p=1) build. go.sum/
# go.work.sum still pin every hash already known, so this only skips the
# extra third-party lookup for genuinely new entries, not integrity
# checking in general.
ENV GOSUMDB=off
RUN go mod download

# GOFLAGS=-p=1: found live (2026-08-30) — the production server has only
# 3.7GB RAM (+3GB swap added specifically to survive this build); Go's
# default build parallelism (-p=NumCPU) runs one compile subprocess per
# package concurrently, and gotd/td's huge auto-generated tg/telegram
# packages spiked peak memory high enough to repeatedly OOM the box (even
# with swap, the box thrashed so hard the SSH session itself dropped).
# Serializing package compilation trades build speed for a peak-memory
# footprint the server can actually survive; harmless on a real dev
# machine, just a bit slower there too.
ENV GOFLAGS=-p=1

RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build -ldflags="-s -w -X main.version=$(git describe --tags --always 2>/dev/null || echo dev)" \
    -o /bin/worker ./work.go

# agentctl: a standalone debug/ops CLI for services/userbot-pool (Plan 090)
# — run via `docker exec <userbot-pool container> /agentctl <slot> <op> [json]`.
# Built alongside /worker, not part of it, since it's a one-shot command,
# never something SERVICE= selects.
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build -ldflags="-s -w" \
    -o /bin/agentctl ./services/userbot-pool/cmd/agentctl

# simulate: a one-shot, full-capability live test harness (2026-09-04,
# explicit user request) — run via `docker exec <userbot-pool container>
# /simulate <group_id> <commander_slot> <actor_slot> [forced_join_channel]`.
# Same treatment as agentctl above: built alongside /worker, never part of
# it, never SERVICE=-selected.
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build -ldflags="-s -w" \
    -o /bin/simulate ./services/userbot-pool/cmd/simulate

# ── Runtime ───────────────────────────────────────────────────────────────────
FROM scratch

COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=builder /usr/share/zoneinfo /usr/share/zoneinfo
COPY --from=builder /bin/worker /worker
COPY --from=builder /bin/agentctl /agentctl
COPY --from=builder /bin/simulate /simulate
# Every service runs the idempotent migration bootstrap on startup. Keep the
# migration bundle in the runtime image at the configured ./db/migrations path.
COPY --from=builder /src/db/migrations /db/migrations
# command-handler's declarative command engine (shared/commandengine)
# reads config/commands/**/*.yaml + config/schemas/*.json at startup —
# same "ship the data directory next to the binary" pattern as
# db/migrations above. Missing is not fatal (commandengine.Init fails
# closed: every command just keeps running through the old hardcoded
# registry), but was silently missing entirely before this line, so the
# Phase 0 pilot (/ban) never actually activated in a built image.
COPY --from=builder /src/config /config

# SERVICE env var تعیین میکنه کدوم سرویس اجرا بشه (خالی = همه، dev mode):
# gateway | dispatcher | message-analyzer | command-handler |
# sybil-detection | nsfw-scanner | utility-market | data-fetcher |
# events-manager | behavior-analyzer | action-worker | nsfw-model |
# locale-service | group-intelligence | userbot-pool | userbot-login |
#   orchestrator
ENV SERVICE=""

EXPOSE 9090
ENTRYPOINT ["/worker"]
