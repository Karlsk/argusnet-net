# Frozen Contracts: P2_spec_06 (SnapshotManager & Batfish Typed GraphDB Migration)

> Aligned verbatim with `changelog/v5/spec/v1/P2_spec_06_migrate_snapshot_and_batfish_from_cypher.md §4`.

## 1. Exported Symbol Backward Compatibility
- All exported methods and struct JSON tags of `snapshot.SnapshotManager`, `snapshot.SnapshotMeta`, `snapshot.SnapshotDiff`, `snapshot.NodeChange`, `snapshot.RelChange`, `snapshot.FieldChange`, and `handlers.BatfishExportHandler` remain **100% unchanged**.
- `repository.SnapshotRecord` adds additive fields `GraphHash string` and `CompressedGraphBlob []byte`; `repository.SnapshotRepository` method signatures remain unchanged.
- Internal narrow interface `batfishGraphQuerier`:
  ```go
  type batfishGraphQuerier interface {
      ListNodes(ctx context.Context, db string, label string, offset, limit int) ([]assembler.Node, int, error)
      GetFullGraph(ctx context.Context, db string) (*assembler.GraphModel, error)
  }
  ```

## 2. HTTP Route & Error Contracts
- `GET/POST/PUT/DELETE /api/v1/snapshot*` and `GET /api/v1/snapshot/:name/batfish-export` retain exact paths, response envelopes, and status/error codes (`CodeSnapshotNotFound`, `CodeSnapshotBadRequest`, `CodeNotFound` / `404001`, `CodeBadRequest`, `CodeInternalError`).

## 3. SQL & Zero-Cypher Gate Contracts
- **Zero Cypher static scan** (hard gate):
  ```bash
  grep -rnE 'MATCH[[:space:]]|\.graph\.Query\(|gdb\.Query\(' internal/snapshot/ internal/api/handlers/batfish_*.go --exclude='*_test.go'
  ```
  Must return empty output (0 matches).
- **`pgSnapshotRepo.List()` SQL**:
  MUST NOT contain `compressed_graph_blob`:
  ```sql
  SELECT id, name, COALESCE(description, ''), created_at, node_count, rel_count, file_path, status, COALESCE(graph_hash, '')
  FROM snapshots ORDER BY created_at DESC
  ```
- **`pgSnapshotRepo.Create()` SQL**:
  ```sql
  INSERT INTO snapshots (name, description, created_at, node_count, rel_count, file_path, status, graph_hash, compressed_graph_blob)
  VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
  RETURNING id
  ```
  When YAML archiving is disabled (`snapDir == ""`), `file_path` is passed as `""` (empty string, satisfying `NOT NULL`).
- **`pgSnapshotRepo.GetByName()` SQL**:
  ```sql
  SELECT id, name, COALESCE(description, ''), created_at, node_count, rel_count, file_path, status, COALESCE(graph_hash, ''), compressed_graph_blob
  FROM snapshots WHERE name = $1
  ```
