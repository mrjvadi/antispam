# Concurrency

- no unbounded per-message goroutines
- bounded worker pools
- context propagation
- graceful shutdown
- race detector
- avoid global hot-path mutex
- safe concurrent maps
- batch writes

go test -race ./...
