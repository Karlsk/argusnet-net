# Quickstart & Verification: `P2_spec_04b` (`V1-1E`)

```bash
# 1. Unit tests with race detector & coverage
go test -race -cover ./internal/connector/... ./internal/repository/... ./internal/service/...

# 2. Static & lint gates
gofmt -l .
go vet ./...
PATH="$(go env GOPATH)/bin:$PATH" golangci-lint run --new-from-rev=main --timeout=5m

# 3. Full build & short race tests (with temporary web/dist in internal/webfs/dist)
rm -rf internal/webfs/dist && cp -R web/dist internal/webfs/dist
go build ./... && go test -race -short ./...
rm -rf internal/webfs/dist
```
