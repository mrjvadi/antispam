.PHONY: all build build-all test test-v lint clean dev help check-k8s-secrets check-k8s-manifest

SERVICES := gateway dispatcher message-analyzer command-handler events-manager \
            sybil-detection nsfw-scanner nsfw-model utility-market data-fetcher action-worker \
            locale-service behavior-analyzer group-intelligence userbot-pool userbot-login \
            orchestrator

VERSION := $(shell git describe --tags --always 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)
REGISTRY := ghcr.io/yourorg/tg-moderation

# ── Build ──────────────────────────────────────────────────────────────────────

# Build همه binary ها
build-all:
	@mkdir -p bin
	@set -e; \
	for svc in $(SERVICES); do \
		go build -ldflags="$(LDFLAGS)" \
			-o bin/$$svc ./services/$$svc/cmd/; \
		echo "  ✓ bin/$$svc  ($$(du -sh bin/$$svc | cut -f1))"; \
	done

# Build یه سرویس خاص: make build-gateway
build-%:
	@mkdir -p bin
	go build -ldflags="$(LDFLAGS)" \
		-o bin/$* ./services/$*/cmd/
	@echo "✓ bin/$* ($$(du -sh bin/$* | cut -f1))"

# Build monolithic worker (همه سرویس‌ها در یه binary)
worker:
	go build -ldflags="$(LDFLAGS)" -o bin/worker ./work.go
	@echo "✓ bin/worker ($$(du -sh bin/worker | cut -f1))"

# build همه service packages (بدون binary)
build:
	@set -e; for svc in $(SERVICES); do \
		(cd services/$$svc && go build ./...); \
		echo "  ✓ $$svc"; \
	done
	@(cd shared && go build ./...) && echo "  ✓ shared"
	@(cd db && go build ./...)     && echo "  ✓ db"

# ── Test ───────────────────────────────────────────────────────────────────────

# Runs every Go module's own tests, not just tests/unit — this is a
# go.work multi-module workspace, so a plain `go test ./...` from the repo
# root is a silent no-op (the root module has no test files of its own and
# does not descend into sibling modules with their own go.mod). Without
# this, the 40+ in-package tests living alongside their own package (e.g.
# services/command-handler/cmdhandler/*_test.go) never run in CI or via
# `make test` — they only run if someone happens to `cd` into that exact
# module and run `go test` by hand. See plans/006 and plans/README.md.
test:
	@set -e; for d in . shared db services/* tests; do \
		if [ -f "$$d/go.mod" ]; then \
			echo "── $$d ──"; \
			(cd "$$d" && go test ./... -race -timeout 120s); \
		fi; \
	done
	@echo "✓ all tests passed (every module)"

test-v:
	@set -e; for d in . shared db services/* tests; do \
		if [ -f "$$d/go.mod" ]; then \
			echo "── $$d ──"; \
			(cd "$$d" && go test ./... -race -v -timeout 120s); \
		fi; \
	done

test-cover:
	(cd tests && go test ./unit/... -race -coverprofile=../coverage.out -covermode=atomic)
	go tool cover -html=coverage.out -o coverage.html
	@echo "✓ coverage.html"

test-integration:
	(cd tests && go test ./integration/... -race -timeout 120s -v)

check-k8s-secrets:
	sh scripts/check-k8s-secrets.sh k8s/base/deployments.yaml
	sh scripts/test-check-k8s-secrets.sh scripts/check-k8s-secrets.sh

check-k8s-manifest:
	sh scripts/check-k8s-manifest.sh k8s/base/deployments.yaml

# ── Lint ───────────────────────────────────────────────────────────────────────

lint:
	golangci-lint run --timeout 5m \
		./shared/... \
		$(foreach svc,$(SERVICES),./services/$(svc)/...)

vet:
	@for svc in $(SERVICES); do \
		(cd services/$$svc && go vet ./...); \
	done
	@(cd shared && go vet ./...)

# ── Dev ────────────────────────────────────────────────────────────────────────

infra:
	docker compose up -d nats redis postgres jaeger prometheus grafana
	@echo "✓ infra running"

# اجرای همه سرویس‌ها با monolithic binary
dev: infra worker
	LOG_LEVEL=debug ./bin/worker

# اجرای یه سرویس با binary مستقل: make run-gateway
run-%: infra build-%
	LOG_LEVEL=debug ./bin/$*

# اجرای یه سرویس بدون build: make go-run-gateway
go-run-%: infra
	LOG_LEVEL=debug go run ./services/$*/cmd/

# ── Docker ────────────────────────────────────────────────────────────────────

# Build یه image per service
docker-build-%:
	docker build \
		--build-arg SERVICE=$* \
		--build-arg VERSION=$(VERSION) \
		-t $(REGISTRY)/$*:$(VERSION) \
		-t $(REGISTRY)/$*:latest \
		-f services/$*/Dockerfile . 2>/dev/null || \
	docker build \
		--build-arg SERVICE=$* \
		--build-arg VERSION=$(VERSION) \
		-t $(REGISTRY)/$*:$(VERSION) \
		-t $(REGISTRY)/$*:latest \
		-f Dockerfile.svc .

# Build همه images
docker-build-all:
	@for svc in $(SERVICES); do \
		$(MAKE) docker-build-$$svc; \
	done

docker-push-%:
	docker push $(REGISTRY)/$*:$(VERSION)
	docker push $(REGISTRY)/$*:latest

# ── go.work ────────────────────────────────────────────────────────────────────

work-sync:
	GONOSUMDB=* go work sync

setup: work-sync
	@echo "✓ workspace dependencies synchronized"

work-vendor:
	go work vendor
	@echo "✓ vendor directory generated from go.work"

work-info:
	@echo "=== Workspace file ==="
	@go env GOWORK
	@echo ""
	@echo "=== Modules ==="
	@grep "^\t\." go.work | sed 's/\t/  /'
	@echo ""
	@echo "=== go.mod files ==="
	@find . -name "go.mod" -not -path "*/vendor/*" | sort | sed 's/^/  /'

# ── DB ────────────────────────────────────────────────────────────────────────

migrate: infra
	go run ./db/cmd/migrate/

migrate-new:
	@read -p "Migration name: " name; \
	num=$$(ls db/migrations/*.sql 2>/dev/null | wc -l | tr -d ' '); \
	num=$$(printf "%03d" $$((num + 1))); \
	touch "db/migrations/$${num}_$${name}.sql"; \
	echo "✓ db/migrations/$${num}_$${name}.sql"

# ── K8s ───────────────────────────────────────────────────────────────────────

k8s-apply:
	kubectl apply -f k8s/base/deployments.yaml

k8s-status:
	kubectl get pods -n tg-moderation -o wide

k8s-logs-%:
	kubectl logs -n tg-moderation -l app=$* -f --tail=100

k8s-rollout-%:
	kubectl rollout status deployment/$* -n tg-moderation

# ── Clean ─────────────────────────────────────────────────────────────────────

clean:
	rm -rf bin/ coverage.out coverage.html

# ── Help ──────────────────────────────────────────────────────────────────────

help:
	@echo ""
	@echo "  Build:"
	@echo "    make build-all          Build all service binaries → bin/"
	@echo "    make build-gateway      Build single service binary"
	@echo "    make worker             Build monolithic binary"
	@echo "    make build              Compile-check all packages"
	@echo ""
	@echo "  Run:"
	@echo "    make dev                Start all services (monolithic)"
	@echo "    make run-gateway        Build + run single service"
	@echo "    make go-run-gateway     Run single service without pre-build"
	@echo ""
	@echo "  Test:"
	@echo "    make test               Unit tests with race detector"
	@echo "    make test-v             Verbose tests"
	@echo "    make test-cover         HTML coverage report"
	@echo "    make test-integration   Integration tests (needs infra)"
	@echo "    make check-k8s-secrets  Validate external Kubernetes Secret contract"
	@echo "    make check-k8s-manifest Validate Kubernetes deployment markers"
	@echo ""
	@echo "  Docker:"
	@echo "    make docker-build-gateway   Build gateway image"
	@echo "    make docker-build-all       Build all images"
	@echo ""
	@echo "  Services: $(SERVICES)"
	@echo ""
