# ClusterForge – development tasks. `make help` lists them.

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)
DEV_DATABASE_URL ?= postgres://clusterforge:clusterforge@localhost:5432/clusterforge?sslmode=disable
TEST_DATABASE_URL ?= postgres://clusterforge:clusterforge@localhost:5432/clusterforge_test?sslmode=disable
SQLC_VERSION := v1.29.0

.PHONY: help
help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  %-14s %s\n", $$1, $$2}'

.PHONY: dev-up
dev-up: ## Start PostgreSQL and VictoriaMetrics for development
	docker compose -f deploy/docker-compose.dev.yml up -d

.PHONY: dev-down
dev-down: ## Stop the development containers
	docker compose -f deploy/docker-compose.dev.yml down

.PHONY: dev-server
dev-server: ## Start the Go server on :8080 against the development database
	CF_DATABASE_URL="$(DEV_DATABASE_URL)" CF_SECURE_COOKIES=false CF_LOG_LEVEL=debug CF_AGENT_DIR=bin/agents CF_VICTORIAMETRICS_URL=http://127.0.0.1:8428 go run ./cmd/clusterforge-server serve

.PHONY: dev-web
dev-web: ## Start the Next.js dev server on :3000 (proxies /api to :8080)
	cd web && pnpm dev

.PHONY: dev-github
dev-github: ## Start a fake GitHub on :8098 that serves folder DIR as a repository, for GitOps
	go run ./cmd/ghfake-dev -dir $(or $(DIR),/tmp/cf-config)

.PHONY: dev-admin
dev-admin: ## Create an admin in the development database (USER=name)
	CF_DATABASE_URL="$(DEV_DATABASE_URL)" go run ./cmd/clusterforge-server admin create -username $(or $(USER),admin)

.PHONY: generate
generate: ## Regenerate sqlc, OpenAPI server and TypeScript code
	go run github.com/sqlc-dev/sqlc/cmd/sqlc@$(SQLC_VERSION) generate
	go generate ./...
	cd web && pnpm generate:api

.PHONY: web
web: ## Build the web interface and copy it to internal/webui/dist
	cd web && pnpm install --frozen-lockfile && pnpm build
	find internal/webui/dist -mindepth 1 ! -name .gitkeep -delete
	cp -r web/out/. internal/webui/dist/

.PHONY: build
build: web ## Build bin/clusterforge-server with the embedded web interface
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/clusterforge-server ./cmd/clusterforge-server

.PHONY: agent
agent: ## Build cf-agent for Linux amd64/arm64 and FreeBSD amd64 (OPNsense), and cf-monagent for Windows, in bin/agents
	mkdir -p bin/agents
	for target in linux-amd64 linux-arm64 freebsd-amd64; do \
		os=$$(echo $$target | cut -d- -f1); arch=$$(echo $$target | cut -d- -f2); \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -ldflags "$(LDFLAGS)" -o bin/agents/cf-agent-$$target ./cmd/cf-agent && \
		(cd bin/agents && sha256sum cf-agent-$$target > cf-agent-$$target.sha256) || exit 1; \
	done
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/agents/cf-monagent-windows-amd64.exe ./cmd/cf-monagent
	cd bin/agents && sha256sum cf-monagent-windows-amd64.exe > cf-monagent-windows-amd64.exe.sha256

.PHONY: test
test: ## Run all Go tests (integration tests against TEST_DATABASE_URL)
	CF_TEST_DATABASE_URL="$(TEST_DATABASE_URL)" go test -p 1 ./...

.PHONY: lint
lint: ## Lint Go and the web interface
	go vet ./...
	test -z "$$(gofmt -l .)" || (gofmt -l . && exit 1)
	cd web && pnpm lint && pnpm typecheck

.PHONY: docker
docker: ## Build the container image
	docker build -f deploy/Dockerfile --build-arg VERSION=$(VERSION) -t clusterforge-server:$(VERSION) .
