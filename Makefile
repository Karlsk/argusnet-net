.PHONY: lint test test-integration test-e2e test-race build docker clean run coverage swagger \
	docker-build docker-up docker-up-pg docker-up-neo4j docker-switch-pg docker-down docker-down-v docker-logs docker-ps \
	pipeline-demo mcp-server mcp-client verify-all test-coverage

COMPOSE := docker compose -f deploy/docker-compose.yml
# 本地 Docker 联调默认参数（生产部署务必通过环境变量覆盖 BASTION_AES_KEY 与 AUTH_DEV_MODE=false）
BASTION_AES_KEY ?= 12345678901234567890123456789012
AUTH_DEV_MODE ?= true
SOP_ENABLED ?= false
export BASTION_AES_KEY AUTH_DEV_MODE SOP_ENABLED

# Lint
lint:
	golangci-lint run --timeout=5m

# Unit tests
test:
	go test -v -race -coverprofile=coverage.out ./...

# Integration tests (需要 Docker)
test-integration:
	go test -v -tags=integration -timeout=10m ./...

# E2E tests
test-e2e:
	go test -tags=e2e -v -count=1 ./test/e2e/...

# Race detection
test-race:
	go test -race ./...

# Build
build:
	CGO_ENABLED=0 go build -ldflags="-s -w" -o bin/server ./cmd/server
	CGO_ENABLED=0 go build -ldflags="-s -w" -o bin/migrate-data ./cmd/migrate-data

# Docker build
docker: docker-build

docker-build:
	docker build -f deploy/Dockerfile -t network-twin-app:latest .

# Run locally
run:
	go run ./cmd/server

# Clean build artifacts
clean:
	rm -rf bin/ coverage.out coverage.html

# Coverage report
coverage:
	go test -coverprofile=coverage.out ./...
	go tool cover -html=coverage.out -o coverage.html

# Swagger doc generation
swagger:
	swag init --parseDependencyLevel 1 --parseInternal -g cmd/server/main.go -o docs/swagger

# Docker compose 编排（默认 PG17 + Go 内存图，可选 Neo4j 回退对比）
docker-up: docker-up-pg

# 启动 PG17 + Go 内存图模式（默认，无需 Neo4j）
docker-up-pg:
	GRAPH_DRIVER=pg_memory $(COMPOSE) up -d --build

# 启动 Neo4j 模式（先拉起基础设施并等 Neo4j healthy，再以 GRAPH_DRIVER=neo4j 启动 app）
docker-up-neo4j:
	$(COMPOSE) --profile neo4j up -d postgres kafka neo4j
	@echo "Waiting for neo4j-twin to become healthy..."
	@for i in $$(seq 1 40); do \
		status=$$(docker inspect -f '{{.State.Health.Status}}' neo4j-twin 2>/dev/null || echo "starting"); \
		if [ "$$status" = "healthy" ]; then echo "neo4j-twin is healthy"; break; fi; \
		sleep 2; \
	done
	GRAPH_DRIVER=neo4j $(COMPOSE) --profile neo4j up -d --build --force-recreate app

# 从 Neo4j 一键切回 PG17 + Go 内存图（停删 Neo4j 容器，保留 PG17 数据卷）
docker-switch-pg:
	-$(COMPOSE) --profile neo4j stop neo4j
	-$(COMPOSE) --profile neo4j rm -f neo4j
	GRAPH_DRIVER=pg_memory $(COMPOSE) up -d --force-recreate app

docker-logs:
	$(COMPOSE) logs -f app

docker-ps:
	$(COMPOSE) --profile neo4j ps

docker-down:
	$(COMPOSE) --profile neo4j down

docker-down-v:
	$(COMPOSE) --profile neo4j down -v

# Pipeline demo
pipeline-demo:
	go run cmd/pipeline-demo/main.go

# MCP server/client
mcp-server:
	go run cmd/server/main.go

mcp-client:
	go run cmd/mcp-client/main.go

# Test coverage (simple)
test-coverage:
	go test -cover ./...

# Full verification
verify-all: build lint test test-race test-e2e
	@echo "=== All checks passed ==="
