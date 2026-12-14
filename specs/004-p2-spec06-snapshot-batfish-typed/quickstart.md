# Quickstart & Validation Guide: P2_spec_06 (Snapshot & Batfish Cypher Migration)

**Feature**: `004-p2-spec06-snapshot-batfish-typed` | **PR**: `V1-2B`

## 1. Zero-Cypher Static Scan Gate (`§9`)

```bash
grep -rnE 'MATCH[[:space:]]|\.graph\.Query\(|gdb\.Query\(' internal/snapshot/ internal/api/handlers/batfish_*.go --exclude='*_test.go'
```
Expected: empty output (exit code 1 / 0 matches).

## 2. Targeted Unit Tests & Coverage Gate (`§8` / `§9`)

```bash
go test -v -race -cover ./internal/snapshot/... ./internal/api/handlers/... ./internal/repository/...
```
Expected:
- All tests pass with `-race`.
- `internal/snapshot` coverage `≥ 83.3%` (baseline).
- `internal/api/handlers` coverage `≥ 46.0%` (baseline).
- `internal/repository` coverage `≥ 28.0%` (baseline).

Key scenarios verified without Neo4j (on `PGMemoryGraph`):
- `TestSnapshotManager_PGMemoryGraph_FullLifecycle`: `Create` → `Upsert` → `Create` → `Diff` → `ClearDB` → `EnsureLoaded` (from PG Gzip blob without YAML) → `UpdateDescription` (without YAML) → `Restore`.
- `TestBatfishExportHandler_ExportZip_PGMemoryGraph`: full HTTP ZIP export (`node.json`, `configs/*.cfg`, `batfish/layer1_topology.json`) and Golden equivalence across all 3 Layer-1 fallback tiers.

## 3. Formatting, Vet & Lint Gates

```bash
gofmt -l .
go vet ./internal/snapshot/... ./internal/api/handlers/... ./internal/repository/...
PATH="$(go env GOPATH)/bin:$PATH" golangci-lint run --new-from-rev=main --timeout=5m ./internal/snapshot/... ./internal/api/handlers/... ./internal/repository/...
```
