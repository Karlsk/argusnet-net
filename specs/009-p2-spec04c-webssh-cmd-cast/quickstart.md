# Quickstart & Verification: `P2_spec_04c` (`V1-1F`)

```bash
# 1. Unit tests with race detector & coverage (>= 85% on new/modified code)
go test -race -cover -v ./internal/bastion/... ./internal/config/...
go test -race -cover -v -run 'TestWebSSH' ./internal/api/handlers/...

# 2. Static & lint gates
gofmt -l .
go vet ./...
PATH="$(go env GOPATH)/bin:$PATH" golangci-lint run --new-from-rev=main --timeout=5m

# 3. Full build & short race test (with temporary web/dist embedded into internal/webfs/dist)
rm -rf internal/webfs/dist && cp -R web/dist internal/webfs/dist
go build ./... && go test -race -short ./...
rm -rf internal/webfs/dist
```
