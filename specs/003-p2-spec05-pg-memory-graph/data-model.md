# Data Model: Graph Engine Typed Query Upgrade & PGMemoryGraph (P2_spec_05)

**Feature**: `003-p2-spec05-pg-memory-graph` | **Date**: 2026-12-10

## 1. PostgreSQL 17 Schema (`000021_pg_memory_graph.{up,down}.sql`)

### Table: `graph_nodes`

Persists graph nodes isolated by logical workspace (`db_name`).

| Column | Type | Constraints | Description |
|---|---|---|---|
| `db_name` | `VARCHAR(64)` | `NOT NULL`, composite PK `(db_name, uri)` | Logical DB / snapshot name (e.g., `"default"`, `"snap-20261210"`) |
| `uri` | `VARCHAR(256)` | `NOT NULL`, composite PK `(db_name, uri)` | Immutable entity URI from Normalizer |
| `label` | `VARCHAR(64)` | `NOT NULL DEFAULT ''` | Most specific entity label (`Node.MostSpecificLabel()`) |
| `labels` | `TEXT[]` | `NOT NULL DEFAULT '{}'` | Full inheritance label chain (e.g., `ARRAY['Resource','Device']`) |
| `props_jsonb` | `JSONB` | `NOT NULL DEFAULT '{}'::jsonb` | Node attribute map (never SQL NULL) |
| `updated_at` | `TIMESTAMPTZ(3)` | `NOT NULL DEFAULT CURRENT_TIMESTAMP(3)` | Last write timestamp |

**Indexes**:
- `PRIMARY KEY (db_name, uri)`
- `idx_graph_nodes_db_label ON graph_nodes (db_name, label)`
- `idx_graph_nodes_props_gin ON graph_nodes USING GIN (props_jsonb)`

### Table: `graph_relations`

Persists directed graph relationships isolated by logical workspace (`db_name`).

| Column | Type | Constraints | Description |
|---|---|---|---|
| `db_name` | `VARCHAR(64)` | `NOT NULL`, composite PK `(db_name, rel_type, from_uri, to_uri)` | Logical DB / snapshot name |
| `rel_type` | `VARCHAR(64)` | `NOT NULL`, composite PK | Relationship type (e.g., `"HAS_INTERFACE"`, `"CONNECTED_TO"`) |
| `from_uri` | `VARCHAR(256)` | `NOT NULL`, composite PK | Source node URI |
| `to_uri` | `VARCHAR(256)` | `NOT NULL`, composite PK | Target node URI |
| `props_jsonb` | `JSONB` | `NOT NULL DEFAULT '{}'::jsonb` | Relationship attribute map (never SQL NULL) |
| `updated_at` | `TIMESTAMPTZ(3)` | `NOT NULL DEFAULT CURRENT_TIMESTAMP(3)` | Last write timestamp |

**Indexes**:
- `PRIMARY KEY (db_name, rel_type, from_uri, to_uri)`
- `idx_graph_rels_from ON graph_relations (db_name, from_uri)`
- `idx_graph_rels_to ON graph_relations (db_name, to_uri)`

### Table Extension: `snapshots` (existing table from `000001_init.up.sql`)

| Column | Type | Constraints | Description |
|---|---|---|---|
| `graph_hash` | `VARCHAR(64)` | `NOT NULL DEFAULT ''` | SHA-256 content hash of snapshot graph (for downstream `spec_06`) |
| `compressed_graph_blob` | `BYTEA` | nullable | Optional compressed binary graph archive (for downstream `spec_06`) |

**Reversibility (`.down.sql`)**:
- `DROP TABLE IF EXISTS graph_relations;`
- `DROP TABLE IF EXISTS graph_nodes;`
- `ALTER TABLE snapshots DROP COLUMN IF EXISTS compressed_graph_blob;`
- `ALTER TABLE snapshots DROP COLUMN IF EXISTS graph_hash;`

---

## 2. Exported Go Domain Types (`internal/graph/interface.go`)

### Constants
- `DirectionOut = "OUT"`
- `DirectionIn = "IN"`
- `DirectionBoth = "BOTH"`

### `NeighborEdge`
- `Direction string` (`json:"direction"`) — `"OUT"` or `"IN"`
- `RelType string` (`json:"rel_type"`) — relationship type
- `RelProps map[string]any` (`json:"rel_props,omitempty"`) — defensive copy of edge properties
- `Peer assembler.Node` (`json:"peer"`) — defensive copy of adjacent node

### `FieldDiff`
- `Old any` — value in `dbA`
- `New any` — value in `dbB`

### `NodeDiff`
- `URI string` — node URI
- `Label string` — `MostSpecificLabel()` of the node
- `AddedFields map[string]any` — keys present in `dbB` only
- `RemovedFields map[string]any` — keys present in `dbA` only
- `ModifiedFields map[string]FieldDiff` — keys present in both with unequal normalized values

### `RelDiff`
- `Type string` — relationship type
- `From string` — source node URI
- `To string` — target node URI
- `AddedFields map[string]any` — keys present in `dbB` only
- `RemovedFields map[string]any` — keys present in `dbA` only
- `ModifiedFields map[string]FieldDiff` — keys present in both with unequal normalized values

### `GraphDiff`
- `AddedNodes []assembler.Node` — nodes in `dbB` not in `dbA` (sorted by URI)
- `RemovedNodes []assembler.Node` — nodes in `dbA` not in `dbB` (sorted by URI)
- `ChangedNodes []NodeDiff` — nodes in both with property differences (sorted by URI)
- `AddedRels []assembler.Relation` — relations in `dbB` not in `dbA` (sorted by `(Type, From, To)`)
- `RemovedRels []assembler.Relation` — relations in `dbA` not in `dbB` (sorted by `(Type, From, To)`)
- `ChangedRels []RelDiff` — relations in both with property differences (sorted by `(Type, From, To)`)

### Configuration (`internal/config/config.go`)

### `GraphConfig`
- `Driver string` (`mapstructure:"driver"`) — allowed values: `"pg_memory"` (default), `"neo4j"`; overridden by env `GRAPH_DRIVER`.

---

## 3. In-Memory Adjacency Structure (`internal/graph/pg_memory.go`)

```text
PGMemoryGraph
├── pool         *pgxpool.Pool       (nil allowed for pure-memory unit tests)
├── maxActiveDBs int                 (default 5 when <= 0; excludes "default")
├── mu           sync.RWMutex        (protects dbs and all memDB structures)
├── dbs          map[string]*memDB   (resident logical DBs; "default" never evicted)
├── lruMu        sync.Mutex          (protects lastAccess for lightweight read updates)
└── lastAccess   map[string]time.Time

memDB
├── nodes    map[string]*assembler.Node           (uri -> Node)
├── byLabel  map[string]map[string]struct{}       (every label in Node.Labels -> set of URIs)
├── rels     map[relKey]*assembler.Relation       ((Type, From, To) -> Relation)
├── outEdges map[string]map[relKey]*assembler.Relation  (fromURI -> outgoing rels)
└── inEdges  map[string]map[relKey]*assembler.Relation  (toURI -> incoming rels)
```

**Invariants**:
1. Every node in `nodes` is indexed in `byLabel[l]` for ALL `l` in `node.Labels`.
2. Every relation `r` in `rels` with key `k = relKey{r.Type, r.From, r.To}` exists in BOTH `outEdges[r.From][k]` and `inEdges[r.To][k]`.
3. Deleting a URI removes it from `nodes`, removes it from every `byLabel[l]`, removes all incident outgoing edges (from `rels`, `outEdges[uri]`, and peers' `inEdges`), and removes all incident incoming edges (from `rels`, `inEdges[uri]`, and peers' `outEdges`), leaving zero dangling edges.
4. No returned `Node.Props`, `Node.Labels`, or `Relation.Props` aliases internal memory.
