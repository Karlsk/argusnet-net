# Quickstart & Verification Guide: P2_spec_02 (V1-1B)

## 1. 核心包竞态与覆盖率测试

```bash
go test -race -cover ./internal/bastion/... ./internal/repository/... ./internal/api/middleware/... ./internal/api/handlers/... ./internal/mcp/...
```

## 2. 全仓非 webfs 包静态检查、编译与竞态测试

```bash
PKGS=( $(go list -e ./internal/... ./pkg/... ./cmd/... | grep -v '/internal/webfs' | grep -v '/internal/api$' | grep -v '/cmd/server') )
go vet "${PKGS[@]}"
go build "${PKGS[@]}"
go test -race -short "${PKGS[@]}"
```

## 3. 代码质量、合规与零 Cypher 静态门禁

```bash
gofmt -l .
PATH="$(go env GOPATH)/bin:$PATH" golangci-lint run --new-from-rev=main --timeout=5m ./internal/bastion/... ./internal/repository/... ./internal/api/response/... ./internal/api/middleware/... ./internal/api/handlers/... ./internal/mcp/...
grep -rnE 'MATCH[[:space:]]|gdb\.Query\(|\.graph\.Query\(' internal/ --exclude='*_test.go'
diff -q AGENTS.md CLAUDE.md
```

## 4. PG17 迁移 000023 可逆验证（需运行中 PostgreSQL 17）

```bash
psql "$POSTGRES_URL" -f internal/repository/migrations/000023_ssh_exec_audits.up.sql
psql "$POSTGRES_URL" -f internal/repository/migrations/000023_ssh_exec_audits.down.sql
psql "$POSTGRES_URL" -f internal/repository/migrations/000023_ssh_exec_audits.up.sql
```
