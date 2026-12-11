# Frozen Contracts: P2_spec_05 (GraphDB Typed Interface & PGMemoryGraph)

> Aligned verbatim with `changelog/v5/spec/v1/P2_spec_05_graphdb_typed_interface_and_pg_store.md §4`.

## 1. Go Exported Interface & Types (`internal/graph/interface.go`)

### Sentinel Error
```go
var ErrCypherUnsupportedInPGMemory = errors.New("cypher query unsupported in pg_memory driver")
```

### Direction Constants
```go
const (
    DirectionOut  = "OUT"
    DirectionIn   = "IN"
    DirectionBoth = "BOTH"
)
```

### Types
```go
type NeighborEdge struct {
    Direction string         `json:"direction"` // "OUT" | "IN"
    RelType   string         `json:"rel_type"`
    RelProps  map[string]any `json:"rel_props,omitempty"`
    Peer      assembler.Node `json:"peer"`
}

type FieldDiff struct {
    Old any
    New any
}

type NodeDiff struct {
    URI            string
    Label          string
    AddedFields    map[string]any
    RemovedFields  map[string]any
    ModifiedFields map[string]FieldDiff
}

type RelDiff struct {
    Type, From, To string
    AddedFields    map[string]any
    RemovedFields  map[string]any
    ModifiedFields map[string]FieldDiff
}

type GraphDiff struct {
    AddedNodes, RemovedNodes []assembler.Node
    ChangedNodes             []NodeDiff
    AddedRels, RemovedRels   []assembler.Relation
    ChangedRels              []RelDiff
}
```

### Constructor
```go
func NewPGMemoryGraph(ctx context.Context, pool *pgxpool.Pool, maxActiveDBs int) (GraphDB, error)
```

### 5 New Methods on `GraphDB`
```go
GetNodeByURI(ctx context.Context, db string, uri string) (*assembler.Node, error)
ListNodes(ctx context.Context, db string, label string, offset, limit int) ([]assembler.Node, int, error)
GetNeighbors(ctx context.Context, db string, uri string, relTypes []string, direction string) ([]NeighborEdge, error)
GetFullGraph(ctx context.Context, db string) (*assembler.GraphModel, error)
DiffDBs(ctx context.Context, dbA, dbB string) (*GraphDiff, error)
```

### Behavioral Contract Rules
1. `GetNodeByURI`: returns `(nil, nil)` if URI does not exist in `db`.
2. `ListNodes`: sorts by `URI` ascending; `label == ""` matches all nodes; non-empty `label` matches any node whose `Labels` slice contains `label` (multi-label inheritance); `limit <= 0` returns all remaining nodes from `offset` without truncation; returns `(slice, totalMatchingCount, nil)`.
3. `GetNeighbors`: `direction` accepts `DirectionOut`, `DirectionIn`, `DirectionBoth` (empty string defaults to `DirectionBoth`); empty/nil `relTypes` matches all relationship types; each returned `NeighborEdge.Direction` is `"OUT"` or `"IN"`.
4. `GetFullGraph`: returns `&assembler.GraphModel{Nodes: ..., Relations: ...}` for `db` (empty slices if `db` has no data).
5. `DiffDBs`: `dbA` is old/baseline, `dbB` is new/target; normalizes numeric types (`int`/`int64`/`float64` etc.) before comparing; ignores internal `_db` key; returns property-level `ChangedNodes` and `ChangedRels`.
6. Memory safety: all read methods MUST return defensive copies of `Node.Props` (`maps.Clone`), `Node.Labels`, and `Relation.Props` (`maps.Clone`).
7. `Neo4jClient`: all 5 new methods MUST strip internal `_db` key from returned `Props`.
8. `PGMemoryGraph.Query`: MUST return `nil, ErrCypherUnsupportedInPGMemory`.

## 2. SQL Contracts (`internal/graph/pg_memory.go` & `000021_pg_memory_graph.{up,down}.sql`)

- All queries strictly parameterized (`$1, $2, ...`).
- `BulkCreate`: `pgx.CopyFrom` or single-transaction batch `INSERT`; empty `Props` marshaled as `{}`.
- `Upsert` nodes:
  ```sql
  INSERT INTO graph_nodes (db_name, uri, label, labels, props_jsonb, updated_at)
  VALUES ($1, $2, $3, $4, $5::jsonb, CURRENT_TIMESTAMP(3))
  ON CONFLICT (db_name, uri) DO UPDATE
  SET label = CASE WHEN EXCLUDED.label <> '' THEN EXCLUDED.label ELSE graph_nodes.label END,
      labels = CASE WHEN cardinality(EXCLUDED.labels) > 0 THEN EXCLUDED.labels ELSE graph_nodes.labels END,
      props_jsonb = graph_nodes.props_jsonb || EXCLUDED.props_jsonb,
      updated_at = CURRENT_TIMESTAMP(3)
  ```
- `Upsert` relations:
  ```sql
  INSERT INTO graph_relations (db_name, rel_type, from_uri, to_uri, props_jsonb, updated_at)
  VALUES ($1, $2, $3, $4, $5::jsonb, CURRENT_TIMESTAMP(3))
  ON CONFLICT (db_name, rel_type, from_uri, to_uri) DO UPDATE
  SET props_jsonb = graph_relations.props_jsonb || EXCLUDED.props_jsonb,
      updated_at = CURRENT_TIMESTAMP(3)
  ```

## 3. Configuration & Startup Contract (`internal/config/config.go`, `configs/config.yaml`, `cmd/server/main.go`)

- YAML key: `graph.driver` (`"pg_memory"` | `"neo4j"`), Viper default `"pg_memory"`.
- Environment override: `GRAPH_DRIVER` in `applyEnvOverrides`.
- Startup sequence in `cmd/server/main.go`:
  1. `signal.NotifyContext` initialized BEFORE PG & GraphDB.
  2. `pgPool` created and `repository.RunMigrations(pgPool)` executed BEFORE GraphDB.
  3. When `cfg.Graph.Driver == "pg_memory"` (or empty):
     - If `!cfg.Postgres.Enabled` or `NewPGPool` fails or `RunMigrations` fails → log `slog.Error` and `os.Exit(1)` (fail-fast, no fallback).
     - Skip Neo4j client creation completely.
     - Initialize `graph.NewPGMemoryGraph(ctx, pgPool, cfg.Snapshot.MaxActive)`.
  4. When `cfg.Graph.Driver == "neo4j"`:
     - Keep existing PG optional fallback behavior.
     - Initialize `graph.NewNeo4jClient(cfg.Neo4J)` + `gdb.EnsureIndexes(ctx, allLabels)`.
  5. Unknown driver → log `slog.Error` and `os.Exit(1)`.
- HTTP `/health`: retains `200 OK` without requiring Neo4j.
