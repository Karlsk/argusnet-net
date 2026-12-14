# Data Model: Snapshot Gzip Blob Archiving & Batfish Typed Queries (P2_spec_06)

**Feature**: `004-p2-spec06-snapshot-batfish-typed` | **Date**: 2026-12-14

## 1. Repository Record Extension (`internal/repository/snapshot_repo.go`)

### `SnapshotRecord`
Reuses existing `snapshots` table (including `000021_pg_memory_graph.up.sql` columns):

| Field | Go Type | DB Column | Constraints / Behavior |
|---|---|---|---|
| `ID` | `int64` | `id` | `BIGSERIAL PRIMARY KEY` |
| `Name` | `string` | `name` | `VARCHAR(255) NOT NULL UNIQUE` |
| `Description` | `string` | `description` | `TEXT` (`COALESCE(description, '')`) |
| `CreatedAt` | `time.Time` | `created_at` | `TIMESTAMPTZ NOT NULL` |
| `NodeCount` | `int` | `node_count` | `INTEGER NOT NULL DEFAULT 0` |
| `RelCount` | `int` | `rel_count` | `INTEGER NOT NULL DEFAULT 0` |
| `FilePath` | `string` | `file_path` | `VARCHAR(1024) NOT NULL`; stores `""` when YAML archiving is disabled (`snapDir == ""`) |
| `Status` | `string` | `status` | `VARCHAR(32) NOT NULL DEFAULT 'active'` |
| `GraphHash` | `string` | `graph_hash` | `VARCHAR(64) NOT NULL DEFAULT ''`; lowercase hex SHA-256 of canonical `GraphModel` JSON |
| `CompressedGraphBlob` | `[]byte` | `compressed_graph_blob` | `BYTEA` nullable; Gzip-compressed `GraphModel` JSON. **NEVER selected by `List()`**, read only in `GetByName()` |

## 2. Gzip JSON Archive Payload (`internal/snapshot/archive_blob.go`)

- Payload struct: `assembler.GraphModel` (`Nodes []assembler.Node`, `Relations []assembler.Relation`)
- Encoding: canonical sort (nodes by `URI` ASC, relations by `(Type, From, To)` ASC) → `json.Marshal` → `sha256.Sum256` hex (`GraphHash`) → `gzip.NewWriter` (`CompressedGraphBlob`).
- Decoding: `gzip.NewReader` → `json.NewDecoder` into `assembler.GraphModel`.

## 3. `GraphDiff` → `SnapshotDiff` 1:1 Mapping (`internal/snapshot/manager.go`)

| `graph.GraphDiff` field | `snapshot.SnapshotDiff` field | Notes |
|---|---|---|
| `AddedNodes` (`[]assembler.Node`) | `AddedNodes` (`added_nodes_detail`) | Direct slice mapping |
| `RemovedNodes` (`[]assembler.Node`) | `RemovedNodes` (`removed_nodes_detail`) | Direct slice mapping |
| `AddedRels` (`[]assembler.Relation`) | `AddedRels` (`added_rels_detail`) | Direct slice mapping |
| `RemovedRels` (`[]assembler.Relation`) | `RemovedRels` (`removed_rels_detail`) | Direct slice mapping |
| `ChangedNodes` (`[]graph.NodeDiff`) | `ChangedNodes` (`[]NodeChange`, `changed_nodes_detail`) | Maps `FieldDiff{Old, New}` → `FieldChange{OldValue, NewValue}` |
| `ChangedRels` (`[]graph.RelDiff`) | `ChangedRels` (`[]RelChange`, `changed_rels_detail`) | Maps `FieldDiff{Old, New}` → `FieldChange{OldValue, NewValue}` |

## 4. Batfish Narrow Interface & Layer-1 Output (`internal/api/handlers/batfish_*.go`)

### `batfishGraphQuerier`
- `ListNodes(ctx context.Context, db string, label string, offset, limit int) ([]assembler.Node, int, error)`
- `GetFullGraph(ctx context.Context, db string) (*assembler.GraphModel, error)`

### Layer-1 Topology JSON (`batfish/layer1_topology.json`)
- `layer1Topology.Edges`: `[]layer1Edge` (never JSON `null`, empty slice `[]` when no edges)
- `layer1Edge`: `{ "node1": { "hostname", "interfaceName" }, "node2": { "hostname", "interfaceName" } }`
- `node.json`: `{ "schema_version": 2, "scope": "network", "mode": "replace", "devices": [...] }`
