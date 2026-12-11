# Quickstart & Validation Guide: P2_spec_05 (PGMemoryGraph & Typed GraphDB)

**Feature**: `003-p2-spec05-pg-memory-graph` | **PR**: `V1-2A`

## Prerequisites

- Go 1.26.1
- `golangci-lint` in `$(go env GOPATH)/bin`
- Optional (for PG17 integration tests): Docker daemon or reachable PostgreSQL 17 instance
- Optional (for full `go build ./...` including `cmd/server`): `internal/webfs/dist/` populated from `web/dist`

## 1. Unit Tests, Race Detection & Coverage Gate

Run `internal/graph` and `internal/config` tests with race detector and coverage check (`pg_memory.go` target: `≥ 85%`):

```bash
go test -race -coverprofile=coverage_graph.out ./internal/graph/...
go tool cover -func=coverage_graph.out | grep pg_memory.go
rm -f coverage_graph.out
```

Run performance & concurrency assertions:

```bash
go test -v -race -run "TestPGMemoryGraph_(UpsertMerge|DeleteByURIsCascade|DiffDBs1000NodesPerf|ConcurrentReadWriteRace)" ./internal/graph/...
```

## 2. Config & Driver Switch Verification

```bash
go test -v -race ./internal/config/...
```

Verify `GRAPH_DRIVER=neo4j` and `GRAPH_DRIVER=pg_memory` overrides and default `"pg_memory"`.

## 3. Full Regression & Static Quality Gates

```bash
gofmt -l internal/graph internal/config internal/snapshot internal/service internal/engine cmd/server
go vet ./internal/graph/... ./internal/config/... ./internal/snapshot/... ./internal/service/... ./internal/engine/... ./internal/repository/...
PATH="$(go env GOPATH)/bin:$PATH" golangci-lint run --timeout=5m ./internal/graph/... ./internal/config/... ./internal/snapshot/... ./internal/service/... ./internal/engine/... ./internal/repository/...
```

When `internal/webfs/dist` is populated, run full-repo gates:

```bash
go build ./...
go vet ./...
go test -race ./...
PATH="$(go env GOPATH)/bin:$PATH" golangci-lint run --timeout=5m
```

## 4. PostgreSQL 17 Integration & Migration Reversibility (Requires Docker)

```bash
go test -v -tags=integration -run "TestPGMemoryGraph_Integration|TestMigration000021Reversible" ./internal/graph/... ./internal/repository/...
```

Expected outcomes:
- Migration `000021` applies `up` cleanly, creating `graph_nodes`, `graph_relations`, and `snapshots.{graph_hash,compressed_graph_blob}`.
- `PGMemoryGraph` persists data to PG17, reloads `default` on restart, lazily loads snapshot DBs with LRU eviction, merges JSONB props via `||`, and keeps memory clean on tx error.
- Migration `000021` reverses cleanly (`down`) leaving no `graph_nodes`/`graph_relations` tables or added columns on `snapshots`.
