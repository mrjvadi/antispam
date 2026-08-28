# ── Build ────────────────────────────────────────────────────────────────────
FROM golang:1.26-alpine AS builder

RUN apk add --no-cache git ca-certificates tzdata

WORKDIR /src
COPY . .
# The root module uses local replace directives for db/, shared/, and the
# service modules. Their go.mod files must exist before Go resolves the
# dependency graph; copying only the root manifest made every clean Docker
# build fail at `go mod download` with "db/go.mod: no such file".
RUN go mod download

RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build -ldflags="-s -w -X main.version=$(git describe --tags --always 2>/dev/null || echo dev)" \
    -o /bin/worker ./work.go

# ── Runtime ───────────────────────────────────────────────────────────────────
FROM scratch

COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=builder /usr/share/zoneinfo /usr/share/zoneinfo
COPY --from=builder /bin/worker /worker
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
# locale-service | group-intelligence
ENV SERVICE=""

EXPOSE 9090
ENTRYPOINT ["/worker"]
