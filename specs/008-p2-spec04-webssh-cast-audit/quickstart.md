# Quickstart & Verification Guide: P2_spec_04 (V1-1D)

## 1. 后端单元测试与竞态检查

```bash
go test -race -cover ./internal/bastion/... ./internal/api/response/... ./internal/api/middleware/... ./internal/api/handlers/...
```

## 2. 前端依赖安装、Lint 与生产构建

```bash
cd web
npm install
npm run lint
npm run build
```

## 3. 全仓静态检查、构建与竞态测试

```bash
gofmt -l .
PATH="$(go env GOPATH)/bin:$PATH" golangci-lint run --new-from-rev=main --timeout=5m ./internal/bastion/... ./internal/api/response/... ./internal/api/middleware/... ./internal/api/handlers/...
grep -rnE 'MATCH[[:space:]]|gdb\.Query\(|\.graph\.Query\(' internal/ --exclude='*_test.go'
diff -q AGENTS.md CLAUDE.md
```
