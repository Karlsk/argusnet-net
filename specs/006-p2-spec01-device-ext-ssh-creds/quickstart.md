# Quickstart & Verification Guide: P2_spec_01 (V1-1A)

## 1. 单元测试、竞态与覆盖率

```bash
go test -race -cover ./pkg/crypto/... ./pkg/utils/... ./internal/config/... ./internal/repository/... ./internal/api/response/... ./internal/api/handlers/... ./internal/service/...
```

## 2. 全仓非 webfs 包静态检查、编译与竞态测试

```bash
PKGS=( $(go list -e ./internal/... ./pkg/... ./cmd/... | grep -v '/internal/webfs' | grep -v '/internal/api$' | grep -v '/cmd/server') )
go vet "${PKGS[@]}"
go build "${PKGS[@]}"
go test -race -short "${PKGS[@]}"
```

## 3. 代码质量与文档一致性

```bash
gofmt -l .
PATH="$(go env GOPATH)/bin:$PATH" golangci-lint run --new-from-rev=main --timeout=5m ./pkg/crypto/... ./pkg/utils/... ./internal/config/... ./internal/repository/... ./internal/api/response/... ./internal/api/handlers/... ./internal/service/...
diff -q AGENTS.md CLAUDE.md
git diff go.mod go.sum
```

## 4. PG17 迁移可逆性验证（需运行中 PostgreSQL 17）

```bash
# up -> down -> up 验证 000022 可逆
psql "$POSTGRES_URL" -f internal/repository/migrations/000022_device_ext_and_ssh_creds.up.sql
psql "$POSTGRES_URL" -f internal/repository/migrations/000022_device_ext_and_ssh_creds.down.sql
psql "$POSTGRES_URL" -f internal/repository/migrations/000022_device_ext_and_ssh_creds.up.sql
```
