# Research & Architectural Decisions: P2_spec_05 (PGMemoryGraph & Typed GraphDB)

**Feature**: `003-p2-spec05-pg-memory-graph` | **Date**: 2026-12-10

## 1. Write Consistency & Lock Ordering (PG17 First, Memory Second)

- **Decision**: For every write operation (`BulkCreate`, `Upsert`, `DeleteByURIs`, `DeleteRelations`, `ClearDB`, `CloneDB`), acquire `g.mu.Lock()` (serializing writers against the same `PGMemoryGraph` instance), execute and commit the PostgreSQL transaction FIRST when `g.pool != nil`, and mutate the in-memory `memDB` ONLY after `tx.Commit(ctx)` succeeds.
- **Rationale**: Acquiring `g.mu.Lock()` ensures two concurrent writers cannot interleave PG commits and memory updates in opposite orders (which would cause PG/memory divergence), while committing PG before touching memory ensures any PG error or rollback leaves memory 100% untouched. Since `GraphLock` at the service layer already serializes `FullSync`/`IncrementalSync`/`Restore`, write-lock contention is minimal and readers remain fast under `RLock()`.
- **Alternatives considered**: Optimistic memory update with rollback on PG failure (rejected: error-prone to reverse incremental `jsonb ||` merges and cascading edge deletions cleanly).

## 2. Shared `*pgxpool.Pool` Lifecycle Ownership

- **Decision**: `PGMemoryGraph.Close()` does NOT call `g.pool.Close()`. Instead, `cmd/server/main.go` owns `defer pool.Close()` because `pgPool` is shared across all PG repositories (`SnapshotRepository`, `SyncLogRepository`, `AlertRepository`, etc.) and `PGMemoryGraph`.
- **Rationale**: In `main.go`, `pgPool` is initialized before `GraphDB`, so `defer gdb.Close()` runs BEFORE `defer pool.Close()` (LIFO). If `PGMemoryGraph.Close()` closed `pgPool`, downstream shutdown hooks or repositories still flushing would fail on a closed pool.
- **Alternatives considered**: Reference-counted pool wrapper (rejected: unnecessary complexity when `main.go` already owns pool lifecycle).

## 3. Lazy Loading & LRU Eviction for Non-Default Logical DBs

- **Decision**:
  - Startup (`NewPGMemoryGraph`) preloads `"default"` from PG17 if `pool != nil`.
  - `"default"` is pinned and never evicted by LRU.
  - Non-default logical DBs (snapshots) are lazily loaded from PG17 on first read/diff/clone if not resident in memory (`ensureLoaded`).
  - Access timestamps (`lastAccess map[string]time.Time`) are updated on access; when the count of resident non-default DBs exceeds `maxActiveDBs` (defaulting to `5` if `<= 0`), the least-recently-used non-default DBs (tie-broken lexicographically by DB name for determinism) are evicted from memory only (PG17 rows remain intact for future reload).
  - Double-checked locking pattern: check resident under `RLock()`; if missing and `pool != nil`, upgrade to `Lock()`, re-check, load from PG17, insert into `g.dbs`, and run `evictLRULocked(excludeDBs...)` (excluding the DBs actively needed by the current call, e.g., both `dbA` and `dbB` in `DiffDBs`).
- **Rationale**: Prevents `DiffDBs(dbA, dbB)` from accidentally evicting `dbA` while loading `dbB` when `maxActiveDBs == 1`, and avoids holding a write lock on the hot path when DBs are already resident.
- **Alternatives considered**: Always taking `Lock()` on reads to update LRU timestamp (rejected: would degrade 50-goroutine concurrent read throughput; instead, track `lastAccess` with a lightweight `sync.Mutex` or only update on non-default DB access).

## 4. BulkCreate & Upsert SQL Semantics

- **Decision**:
  - `BulkCreate`: In a single PG transaction, use `pgx.CopyFrom` into `graph_nodes` (`db_name, uri, label, labels, props_jsonb`) and `graph_relations` (`db_name, rel_type, from_uri, to_uri, props_jsonb`). Empty/nil `Props` serialize as `[]byte("{}")`.
  - `Upsert`: In a single PG transaction, execute parameterized `INSERT ... ON CONFLICT (db_name, uri) DO UPDATE SET label = CASE WHEN EXCLUDED.label <> '' THEN EXCLUDED.label ELSE graph_nodes.label END, labels = CASE WHEN cardinality(EXCLUDED.labels) > 0 THEN EXCLUDED.labels ELSE graph_nodes.labels END, props_jsonb = graph_nodes.props_jsonb || EXCLUDED.props_jsonb, updated_at = CURRENT_TIMESTAMP(3)` for nodes, and `INSERT ... ON CONFLICT (db_name, rel_type, from_uri, to_uri) DO UPDATE SET props_jsonb = graph_relations.props_jsonb || EXCLUDED.props_jsonb, updated_at = CURRENT_TIMESTAMP(3)` for relations.
  - `DeleteByURIs`: `DELETE FROM graph_relations WHERE db_name = $1 AND (from_uri = ANY($2) OR to_uri = ANY($2))` followed by `DELETE FROM graph_nodes WHERE db_name = $1 AND uri = ANY($2)`.
  - `CloneDB(from, to)`: Ensure `from` is loaded, then in PG tx delete existing `to` rows (`graph_relations`, `graph_nodes`), `INSERT INTO graph_nodes ... SELECT $2, uri, label, labels, props_jsonb, CURRENT_TIMESTAMP(3) FROM graph_nodes WHERE db_name = $1`, and same for `graph_relations`; then replace in-memory `to` with deep clone of `from`.
- **Rationale**: Matches `P2_spec_05 §4.4` verbatim, handles empty `Props` safely without SQL NULL, guarantees Neo4j `SET +=` equivalence, and keeps `CloneDB` idempotent and atomic.
- **Alternatives considered**: Separate round-trip per node without tx (rejected: non-atomic and slow).

## 5. `DiffDBs` Shared Algorithm & Numeric Normalization

- **Decision**: Implement a shared internal `diffGraphModels(a, b *assembler.GraphModel) *GraphDiff` helper (alongside `compareProps` and `valuesEqual` supporting `int`, `int8`, `int16`, `int32`, `int64`, `uint`, `uint8`, `uint16`, `uint32`, `uint64`, `float32`, `float64` normalized to `float64`, plus `reflect.DeepEqual` for slices/maps and ignoring `_db`).
  - `PGMemoryGraph.DiffDBs` runs directly over the two in-memory `memDB` maps (O(N), zero extra full-graph copies except for diff output, `< 5ms` for 1,000 nodes).
  - `Neo4jClient.DiffDBs` calls `GetFullGraph(ctx, dbA)` + `GetFullGraph(ctx, dbB)` and delegates to `diffGraphModels`, keeping `neo4j.go` concise and guaranteeing 100% semantic equivalence between both drivers.
- **Rationale**: Eliminates duplicate diff logic, prevents numeric drift after JSONB unmarshaling (`int(42)` → `float64(42)`), and produces deterministic sorted slices (`AddedNodes`, `RemovedNodes`, `ChangedNodes`, `AddedRels`, `RemovedRels`, `ChangedRels`).
- **Alternatives considered**: Six separate Cypher queries inside `Neo4jClient.DiffDBs` (rejected: duplicates `SnapshotManager.Diff` complexity and bloats `neo4j.go` well over 800 lines).

## 6. Copy-on-Read & Copy-on-Write Memory Safety

- **Decision**: Helper functions `cloneProps(m map[string]any) map[string]any` (using `maps.Clone` while stripping `_db`, and deep-cloning nested maps/slices if needed or cloning top-level map per `§4.1` `maps.Clone`) and `cloneNode(n assembler.Node) assembler.Node` / `cloneRelation(r assembler.Relation) assembler.Relation` are applied on every read return and every write ingress.
- **Rationale**: Satisfies `P2_spec_05 §4.1` ("上述只读方法返回的 Node.Props 与 Rel.Props 必须返回副本（maps.Clone），严禁暴露内部 map 引用引发 -race") and prevents external caller mutations from racing with concurrent readers or corrupting internal maps.

## 7. `Neo4jClient` 5 Typed Methods & `_db` Stripping

- **Decision**: Implement the 5 new methods in `internal/graph/neo4j.go` using existing `c.Query(...)` with parameterized Cypher (`$_db`, `$uri`, `$offset`, `$limit`, `$relTypes`), always stripping `_db` from returned node/relation property maps via `stripInternalProps`.
  - `GetNodeByURI`: `MATCH (n {_db: $_db, uri: $uri}) RETURN labels(n) AS labels, n.uri AS uri, properties(n) AS props LIMIT 1`
  - `ListNodes`: count query + data query ordered by `n.uri ASC` (with `SKIP $offset` and optional `LIMIT $limit` when `limit > 0`); when `label != ""`, filter `MATCH (n:<validatedLabel> {_db: $_db})` (validating label identifier against `^[A-Za-z_][A-Za-z0-9_]*$` to prevent Cypher injection).
  - `GetNeighbors`: query outgoing (`(n {_db: $_db, uri: $uri})-[r]->(peer {_db: $_db})`) and/or incoming (`(peer {_db: $_db})-[r]->(n {_db: $_db, uri: $uri})`) based on `direction` (default `DirectionBoth`), filtering `WHERE size($relTypes) = 0 OR type(r) IN $relTypes`.
  - `GetFullGraph`: node query + rel query (reusing the same pattern as `CloneDB`), stripping `_db`.
  - `DiffDBs`: `GetFullGraph(dbA)` + `GetFullGraph(dbB)` + `diffGraphModels`.
- **Rationale**: Keeps all Cypher strictly inside `internal/graph/neo4j.go`, prevents Cypher injection on dynamic `label`, and guarantees 100% behavioral parity with `PGMemoryGraph`.
