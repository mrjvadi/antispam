# ── Build ────────────────────────────────────────────────────────────────────
FROM golang:1.26-alpine AS builder

RUN apk add --no-cache git ca-certificates tzdata

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build -ldflags="-s -w -X main.version=$(git describe --tags --always 2>/dev/null || echo dev)" \
    -o /bin/worker ./work.go

# ── Runtime ───────────────────────────────────────────────────────────────────
FROM scratch

COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=builder /usr/share/zoneinfo /usr/share/zoneinfo
COPY --from=builder /bin/worker /worker

# SERVICE env var تعیین میکنه کدوم سرویس اجرا بشه:
# gateway | dispatcher | message-analyzer | command-handler |
# sybil-detection | nsfw-scanner | utility-market | data-fetcher
ENV SERVICE=""

EXPOSE 9090
ENTRYPOINT ["/worker"]
