# Quickstart & Verification Guide: P2_spec_07 (V1-2C)

## 1. 单元测试与竞态检查（无 Neo4j / 无 Docker）

```bash
# 针对本篇修改包运行竞态 + 覆盖率测试
go test -race -cover ./internal/service/... ./internal/engine/... ./internal/mcp/...

# 全仓非 webfs 包静态检查、构建与竞态测试（冷克隆缺少 internal/webfs/dist 时）
PKGS=( $(go list -e ./internal/... ./pkg/... ./cmd/... | grep -v '/internal/webfs' | grep -v '/internal/api$' | grep -v '/cmd/server') )
go vet "${PKGS[@]}"
go build "${PKGS[@]}"
go test -race "${PKGS[@]}"
```

## 2. 全仓零业务 Cypher 静态门禁

```bash
grep -rnE 'MATCH[[:space:]]|gdb\.Query\(|\.graph\.Query\(' internal/ --exclude='*_test.go'
# 预期：仅输出 internal/graph/neo4j.go 中的行
```

## 3. 代码质量与文档一致性检查

```bash
gofmt -l .
PATH="$(go env GOPATH)/bin:$PATH" golangci-lint run --new-from-rev=main --timeout=5m
diff -q AGENTS.md CLAUDE.md
git diff go.mod go.sum
```

## 4. 容器与实机无 Neo4j 启动验收（需 Docker 与前端构建产物）

```bash
# 默认仅启动 postgres + kafka + app（不启动 neo4j）
docker compose -f deploy/docker-compose.yml up -d --build

# 验证仅在需要回退 Neo4j 时才显式开启 profile
docker compose -f deploy/docker-compose.yml --profile neo4j config --services

# 实机冒烟（全链路返回 HTTP 200）
curl -sf http://localhost:8080/health
curl -sf "http://localhost:8080/api/v1/topology?label=Device&limit=10"
curl -sf "http://localhost:8080/api/v1/topology/blast-radius?node_uri=device:Core-R01&depth=3"
```
