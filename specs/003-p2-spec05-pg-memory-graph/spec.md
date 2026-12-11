# Feature Specification: Graph Engine Typed Query Upgrade & Embedded In-Memory Persistent Graph Driver (P2_spec_05 / PR V1-2A)

**Feature Branch**: `003-p2-spec05-pg-memory-graph`

**Created**: 2026-12-10

**Status**: Draft

**Input**: PR Spec `changelog/v5/spec/v1/P2_spec_05_graphdb_typed_interface_and_pg_store.md` — GraphDB typed semantic query upgrade and dual-driver embedded persistent graph storage (`pg_memory` default, `neo4j` optional compatibility).

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Operate Network Twin Without a Dedicated Graph Database Service (Priority: P1)

Platform operators deploy ArgusNet with only the primary relational database enabled and the default graph storage driver selected. On startup, the platform prepares storage schemas first, preloads the active topology graph into memory, and serves topology lookups, neighbor traversals, full-graph reads, and snapshot diffs without requiring an external Neo4j server.

**Why this priority**: Eliminating the mandatory Neo4j JVM container is the primary operational goal of Wave 1 (`V1-2A`), cutting deployment footprint and operational overhead for small teams while establishing the foundation for downstream specs (`spec_06`, `spec_07`, `spec_09`, `spec_10`, `spec_11`).

**Independent Test**: Start the platform (or initialize the graph storage driver) with default graph driver configuration and no Neo4j instance running; populate a topology graph via bulk create and incremental upsert, verify single-node lookup, filtered paginated listing, directional neighbor traversal, full-graph retrieval, and logical workspace isolation.

**Acceptance Scenarios**:

1. **Given** the primary relational store is configured and reachable and no external Neo4j service exists, **When** the platform starts with the default graph driver, **Then** schema migrations complete before graph initialization, the default logical graph loads into memory, and the platform starts cleanly and reports healthy.
2. **Given** a topology graph populated in the default logical workspace, **When** a consumer queries a node by URI, lists nodes by base or concrete label (with pagination or full retrieval), traverses outgoing/incoming/bidirectional neighbors filtered by relationship types, or retrieves the full graph, **Then** accurate results are returned without using raw graph query strings.
3. **Given** incremental updates arrive with partial attributes for an existing node or relationship, **When** an incremental upsert executes, **Then** unspecified existing attributes are preserved while supplied attributes are updated or added, and deleting nodes automatically removes all incident incoming and outgoing relationships.

---

### User Story 2 - Fast, Accurate Property-Level Graph Diff Across Logical Workspaces (Priority: P1)

Downstream snapshot and analysis workflows compare two logical graph workspaces (such as `default` and a point-in-time snapshot workspace) to detect added/removed nodes, added/removed relationships, and property-level changes on both nodes and relationships.

**Why this priority**: Accurate and fast graph comparison is required by snapshot diffing, change auditing, and AI/MCP diagnostic workflows (`spec_06` and existing snapshot consumers).

**Independent Test**: Populate two logical workspaces (`dbA` and `dbB`) with 1,000+ nodes and relationships including added, removed, and property-modified elements (including numeric values reloaded from persistent storage); invoke workspace diff and verify exact change detection and latency target.

**Acceptance Scenarios**:

1. **Given** two logical workspaces `dbA` and `dbB` with added, removed, and attribute-modified nodes and relationships, **When** a diff is requested between `dbA` and `dbB`, **Then** all added nodes, removed nodes, changed nodes (added/removed/modified fields), added relationships, removed relationships, and changed relationships are reported accurately.
2. **Given** numeric attribute values that were persisted and reloaded across integer and floating-point representations (e.g., `42` vs `42.0`), **When** a diff is computed, **Then** numerically equal values are treated as unchanged and do not trigger false modifications.
3. **Given** two logical workspaces containing 1,000 nodes each, **When** a diff is computed in memory, **Then** the diff completes accurately in under 5 milliseconds.

---

### User Story 3 - Switch Between Default Embedded Driver and Legacy Neo4j Driver Seamlessly (Priority: P2)

Platform administrators can switch the graph backend between the default embedded persistent driver and the legacy Neo4j driver via configuration file or environment variable override, while both drivers expose identical typed query semantics and strip internal storage metadata from returned properties.

**Why this priority**: Preserving dual-driver compatibility enables gradual migration of existing business callers in subsequent PRs (`spec_06`, `spec_07`) and supports rollback to Neo4j if required during transition.

**Independent Test**: Verify configuration loading and environment variable override select the intended driver; verify both driver implementations satisfy the upgraded typed query contract and return equivalent results (excluding internal isolation fields) for all 5 typed query operations.

**Acceptance Scenarios**:

1. **Given** a configuration file specifying the graph driver (or leaving it unspecified to use the default), **When** the configuration loads, **Then** the default driver is selected unless overridden by configuration or the environment override variable.
2. **Given** the default embedded driver is active and the primary relational store is disabled, unreachable, or fails migration, **When** the platform starts, **Then** startup fails fast with a clear error rather than silently degrading to volatile memory.
3. **Given** the legacy Neo4j driver is configured, **When** any of the 5 typed query operations is invoked, **Then** the driver returns results semantically equivalent to the embedded driver with internal workspace isolation metadata stripped from returned properties.

---

### User Story 4 - Concurrency Safety, Persistence Consistency & Workspace LRU Management (Priority: P2)

Multiple concurrent readers (topology queries, blast-radius analysis, MCP queries) and serialized writers (sync, snapshot clone/clear) operate concurrently on the graph store without data races, partial in-memory corruption on storage failure, or unbounded memory growth from inactive snapshot workspaces.

**Why this priority**: Production stability requires zero race conditions, atomic persistence consistency, and bounded memory usage when many historical snapshots are queried.

**Independent Test**: Execute concurrent read/write stress tests (50 concurrent readers plus periodic writers) under race detection, verify returned attribute maps cannot mutate internal state, verify write failures leave memory untouched, and verify lazy loading plus LRU eviction of non-default workspaces.

**Acceptance Scenarios**:

1. **Given** 50 concurrent readers executing typed queries while periodic write operations update nodes and edges, **When** executed under race detection, **Then** zero data races occur and mutating returned node/relationship property maps never affects stored graph state.
2. **Given** a persistent write operation fails during database transaction execution, **When** the error is returned, **Then** the in-memory graph state remains unchanged and consistent with persistent storage.
3. **Given** more non-default snapshot workspaces are accessed than the configured active workspace limit, **When** an additional snapshot workspace is queried, **Then** it is lazily loaded from persistent storage and the least-recently-used non-default workspace is evicted from memory while the default workspace remains resident and persistent data remains intact.

---

### Edge Cases

- **Missing node lookup**: Looking up a non-existent URI returns no node and no error (`nil, nil`).
- **Missing or empty logical workspace**: Listing nodes, querying neighbors, or retrieving the full graph on an empty or non-existent logical workspace returns empty slices/models without error.
- **Unbounded listing**: Listing nodes with `limit <= 0` returns all matching nodes after applying `offset` (sorted deterministically by URI ascending), supporting full exports without truncation; `offset` beyond total returns an empty list with the accurate total count.
- **Multi-label inheritance queries**: Nodes carrying an inheritance chain of labels (e.g., base label `Resource` and concrete label `Device`) are discoverable when listing by any label in their chain, and listing with an empty label returns all nodes in the workspace.
- **Neighbor traversal defaults**: Omitting direction defaults to bidirectional traversal (`BOTH`); omitting relationship type filter matches all relationship types; self-loops and parallel relationships of different types are handled without dropping edges.
- **Legacy raw query call on embedded driver**: Invoking the legacy raw query method on the embedded driver returns a dedicated, identifiable unsupported error rather than silently returning empty data.
- **Cascading node deletion**: Deleting a set of URIs removes all nodes matching those URIs along with every incoming and outgoing edge incident to them, leaving zero dangling edges; deleting unknown URIs succeeds idempotently.
- **Pure in-memory test mode**: Constructing the embedded driver without a persistent database pool supports fast isolated unit testing while still enforcing full concurrency safety, copy-on-read isolation, and logical workspace semantics.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: The graph storage contract MUST expose five typed semantic read/comparison operations across logical workspaces: single-node lookup by URI, deterministic paginated or unbounded node listing by label, directional neighbor traversal with optional relationship-type filtering, full-graph retrieval, and property-level workspace diffing.
- **FR-002**: Single-node lookup MUST return the matching node (with its labels, URI, and a defensive copy of its properties) or `(nil, nil)` when not found.
- **FR-003**: Node listing MUST support filtering by any label present in a node's full inheritance chain (or all nodes when label is empty), sort results deterministically by URI ascending, return total matching count alongside the slice, and return all remaining matching nodes without truncation when `limit <= 0`.
- **FR-004**: Neighbor traversal MUST support outgoing (`OUT`), incoming (`IN`), and bidirectional (`BOTH`, default when empty) directions, filter by optional relationship types, and return each neighbor with direction, relationship type, defensive copy of relationship properties, and defensive copy of the peer node.
- **FR-005**: Workspace diffing MUST compare two logical workspaces (`dbA` as baseline, `dbB` as target) and report added nodes, removed nodes, property-changed nodes (added, removed, and modified fields), added relationships, removed relationships, and property-changed relationships (added, removed, and modified fields), normalizing equivalent numeric representations so persisted/reloaded integers and floats do not produce false diffs.
- **FR-006**: The embedded persistent graph driver MUST persist nodes and relationships per logical workspace in durable storage with reversible schema migrations, and extend the existing snapshot metadata table with graph hash and compressed graph blob columns without creating duplicate snapshot metadata tables.
- **FR-007**: All write operations on the embedded persistent driver (bulk create, incremental upsert, delete by URIs, delete relations, clear workspace, clone workspace) MUST commit durable storage transactions before mutating in-memory graph structures so storage failures never leave dirty in-memory state.
- **FR-008**: Incremental upsert MUST merge incoming node and relationship properties with existing stored properties (preserving omitted attributes and overwriting supplied ones) and update multi-label indices accurately.
- **FR-009**: Deleting nodes by URI MUST cascade-remove all incident outgoing and incoming edges in both persistent storage and in-memory adjacency structures so zero dangling edges remain.
- **FR-010**: On initialization with a durable store, the embedded driver MUST preload the `default` logical workspace into memory, lazily load non-default snapshot workspaces on demand, and enforce LRU eviction of non-default in-memory workspaces based on the configured maximum active workspace count.
- **FR-011**: All read operations MUST return defensive copies of mutable property maps and label slices to guarantee concurrency safety under simultaneous readers and writers, and MUST exclude internal workspace-isolation keys from returned properties.
- **FR-012**: Invoking the legacy raw query entry point on the embedded driver MUST return a dedicated sentinel error (`ErrCypherUnsupportedInPGMemory`) to prevent accidental raw query usage.
- **FR-013**: The legacy Neo4j driver MUST implement all five new typed query operations with equivalent semantics (including stripping internal `_db` isolation keys and defensive property copying) to maintain dual-driver compatibility.
- **FR-014**: System configuration MUST support selecting the graph driver (`pg_memory` by default, or `neo4j`) via configuration file and environment variable override (`GRAPH_DRIVER`).
- **FR-015**: Server startup MUST initialize graceful shutdown context, relational database connection pool, and schema migrations BEFORE initializing the graph driver; when the `pg_memory` driver is active, disabled/unreachable relational storage or failed migrations MUST fail fast and exit immediately without silent fallback. When `pg_memory` is active, Neo4j connection initialization MUST be skipped completely.
- **FR-016**: All existing test doubles implementing the graph storage contract across the repository MUST be updated to satisfy the upgraded interface without breaking existing regression suites.

### Key Entities

- **Graph Node**: A logical workspace member uniquely identified by `(db_name, uri)`, carrying a primary concrete label, an ordered inheritance label chain, a key-value property map, and an update timestamp.
- **Graph Relationship**: A directed edge within a logical workspace uniquely identified by `(db_name, rel_type, from_uri, to_uri)`, carrying a key-value property map and an update timestamp.
- **Neighbor Edge**: A read projection combining traversal direction (`OUT` or `IN`), relationship type, copied relationship properties, and the adjacent peer graph node.
- **Graph Diff**: A structured comparison output capturing added/removed nodes, property-level node diffs (added/removed/modified fields), added/removed relationships, and property-level relationship diffs across two logical workspaces.
- **Snapshot Record Extension**: Two additive columns (`graph_hash` and `compressed_graph_blob`) on the existing `snapshots` table to support downstream snapshot integrity and binary archive workflows without duplicating snapshot metadata tables.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: The platform boots and passes health checks using the default graph driver with zero Neo4j containers running.
- **SC-002**: Comparing two logical workspaces of 1,000 nodes each completes accurately in under 5 milliseconds with zero false property diffs across numeric types.
- **SC-003**: Stress testing with 50 concurrent readers and periodic concurrent writers completes with zero data races and zero dangling edges after cascading deletions.
- **SC-004**: Schema migration applies cleanly forward (`up`) and reverses cleanly backward (`down`) with zero leftover tables or added columns.
- **SC-005**: Automated unit test coverage on the embedded graph driver implementation reaches at least 85%, and 100% of existing repository tests pass without regression.

## Assumptions

- **Out of scope for this feature**: Migrating the 4 existing business callers (`SnapshotManager`, `BatfishExportHandler`, `AnalysisService`, `ImpactEngine`) off legacy raw Cypher queries is explicitly deferred to `P2_spec_06` and `P2_spec_07`.
- **Logical workspace naming**: `"default"` is the canonical live workspace name; non-default workspace names correspond to snapshots managed by `SnapshotManager`.
- **Single-driver runtime**: One graph driver (`pg_memory` or `neo4j`) is active per server process as configured at startup.
- **Unit vs. integration test isolation**: Pure unit tests execute the embedded driver in memory-only mode (`pool=nil`) without external infrastructure; durable persistence and migration reversibility are verified via PostgreSQL integration tests (requiring Docker/PostgreSQL when available in local or CI environments).
- **Frontend asset embedding**: Full-repository builds including `cmd/server` require `internal/webfs/dist` to be populated (per repository build convention); backend package checks and tests can run independently when frontend build artifacts are absent.
