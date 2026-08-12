module github.com/mrjvadi/antispamV2

go 1.25.0

require (
	github.com/beorn7/perks v1.0.1 // indirect
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/dgryski/go-rendezvous v0.0.0-20200823014737-9f7001d12a5f // indirect
	github.com/klauspost/compress v1.17.2 // indirect
	github.com/lib/pq v1.10.9 // indirect
	github.com/munnerz/goautoneg v0.0.0-20191010083416-a7dc8b61c822 // indirect
	github.com/nats-io/nats.go v1.34.1 // indirect
	github.com/nats-io/nkeys v0.4.7 // indirect
	github.com/nats-io/nuid v1.0.1 // indirect
	github.com/prometheus/client_golang v1.19.1
	github.com/prometheus/client_model v0.6.1 // indirect
	github.com/prometheus/common v0.55.0 // indirect
	github.com/prometheus/procfs v0.15.1 // indirect
	github.com/redis/go-redis/v9 v9.5.3 // indirect
	golang.org/x/crypto v0.51.0 // indirect
	golang.org/x/sys v0.45.0 // indirect
	golang.org/x/text v0.37.0 // indirect
	google.golang.org/protobuf v1.36.11 // indirect
)

require (
	github.com/mrjvadi/antispamV2/db v0.0.0
	github.com/mrjvadi/antispamV2/services/action-worker v0.0.0
	github.com/mrjvadi/antispamV2/services/command-handler v0.0.0
	github.com/mrjvadi/antispamV2/services/data-fetcher v0.0.0
	github.com/mrjvadi/antispamV2/services/dispatcher v0.0.0
	github.com/mrjvadi/antispamV2/services/events-manager v0.0.0
	github.com/mrjvadi/antispamV2/services/gateway v0.0.0
	github.com/mrjvadi/antispamV2/services/message-analyzer v0.0.0
	github.com/mrjvadi/antispamV2/services/nsfw-model v0.0.0
	github.com/mrjvadi/antispamV2/services/nsfw-scanner v0.0.0
	github.com/mrjvadi/antispamV2/services/sybil-detection v0.0.0
	github.com/mrjvadi/antispamV2/services/utility-market v0.0.0
	github.com/mrjvadi/antispamV2/shared v0.0.0
)

require (
	github.com/cenkalti/backoff/v5 v5.0.3 // indirect
	github.com/go-logr/logr v1.4.3 // indirect
	github.com/go-logr/stdr v1.2.2 // indirect
	github.com/golang/snappy v0.0.4 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/grpc-ecosystem/grpc-gateway/v2 v2.29.0 // indirect
	github.com/montanaflynn/stats v0.7.1 // indirect
	github.com/xdg-go/pbkdf2 v1.0.0 // indirect
	github.com/xdg-go/scram v1.1.2 // indirect
	github.com/xdg-go/stringprep v1.0.4 // indirect
	github.com/youmark/pkcs8 v0.0.0-20240726163527-a2c0da244d78 // indirect
	go.mongodb.org/mongo-driver v1.17.9 // indirect
	go.opentelemetry.io/auto/sdk v1.2.1 // indirect
	go.opentelemetry.io/otel v1.44.0 // indirect
	go.opentelemetry.io/otel/exporters/otlp/otlptrace v1.44.0 // indirect
	go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp v1.44.0 // indirect
	go.opentelemetry.io/otel/metric v1.44.0 // indirect
	go.opentelemetry.io/otel/sdk v1.44.0 // indirect
	go.opentelemetry.io/otel/trace v1.44.0 // indirect
	go.opentelemetry.io/proto/otlp v1.10.0 // indirect
	golang.org/x/net v0.55.0 // indirect
	golang.org/x/sync v0.20.0 // indirect
	google.golang.org/genproto/googleapis/api v0.0.0-20260526163538-3dc84a4a5aaa // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20260526163538-3dc84a4a5aaa // indirect
	google.golang.org/grpc v1.81.1 // indirect
)

replace (
	github.com/mrjvadi/antispamV2/db => ./db
	github.com/mrjvadi/antispamV2/services/action-worker => ./services/action-worker
	github.com/mrjvadi/antispamV2/services/command-handler => ./services/command-handler
	github.com/mrjvadi/antispamV2/services/data-fetcher => ./services/data-fetcher
	github.com/mrjvadi/antispamV2/services/dispatcher => ./services/dispatcher
	github.com/mrjvadi/antispamV2/services/events-manager => ./services/events-manager
	github.com/mrjvadi/antispamV2/services/gateway => ./services/gateway
	github.com/mrjvadi/antispamV2/services/message-analyzer => ./services/message-analyzer
	github.com/mrjvadi/antispamV2/services/nsfw-model => ./services/nsfw-model
	github.com/mrjvadi/antispamV2/services/nsfw-scanner => ./services/nsfw-scanner
	github.com/mrjvadi/antispamV2/services/sybil-detection => ./services/sybil-detection
	github.com/mrjvadi/antispamV2/services/utility-market => ./services/utility-market
	github.com/mrjvadi/antispamV2/shared => ./shared
)
