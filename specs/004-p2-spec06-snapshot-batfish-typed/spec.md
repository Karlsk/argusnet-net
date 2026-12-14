# Feature Specification: Migrate SnapshotManager & Batfish Exporter from Raw Cypher to Typed GraphDB (P2_spec_06 / PR V1-2B)

**Feature Branch**: `004-p2-spec06-snapshot-batfish-typed`

**Created**: 2026-12-14

**Status**: Draft

**Input**: PR Spec `changelog/v5/spec/v1/P2_spec_06_migrate_snapshot_and_batfish_from_cypher.md` — Eliminate raw Cypher queries in `SnapshotManager` and `BatfishExportHandler` / `batfish_topology`, persist Gzip-compressed snapshot blobs in the existing `snapshots` table, and achieve 100% behavioral parity under `PGMemoryGraph` and `Neo4jClient`.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Create, Lazy-Load, Update, Restore & Diff Snapshots Without Neo4j (Priority: P1)

Platform operators and automated sync workflows create snapshots from the active topology graph (or directly from in-memory sync data), update snapshot descriptions, lazily reload evicted snapshots, compare any two snapshots at property granularity, and restore a snapshot back to `default` — all running smoothly on the default embedded `PGMemoryGraph` driver without issuing any raw Cypher queries.

**Why this priority**: `SnapshotManager` currently relies on raw Cypher `Query(...)` calls that return `ErrCypherUnsupportedInPGMemory` on the default `pg_memory` driver. Migrating snapshot lifecycle operations to typed `GraphDB` methods (`GetFullGraph`, `DiffDBs`) and Gzip-compressed relational blob storage unblocks full snapshot management on `PGMemoryGraph` and accelerates snapshot diffing by >50x.

**Independent Test**: Initialize `SnapshotManager` backed by `PGMemoryGraph` (`pool=nil`) and a `SnapshotRepository`; execute `Create` → `Upsert` mutations → `Create` second snapshot → `Diff` → `Delete` / evict logical DB → `EnsureLoaded` (from compressed blob without YAML file) → `UpdateDescription` (with and without YAML file) → `Restore`, asserting exact graph state and property-level diff results.

**Acceptance Scenarios**:

1. **Given** a populated `default` graph on `PGMemoryGraph`, **When** a snapshot is created via `Create` or `CreateFromData`, **Then** the full graph model is retrieved via typed API (or provided data), serialized into a Gzip-compressed JSON archive with a SHA-256 hash stored in `snapshots` (`graph_hash`, `compressed_graph_blob`), and optionally also written as a YAML archive when a snapshot directory is configured (otherwise storing `""` for `file_path`).
2. **Given** a snapshot whose logical DB has been evicted or cleared from the graph store and whose local YAML file is absent, **When** `EnsureLoaded` is invoked, **Then** the snapshot is restored into the logical DB from the persisted compressed blob in the snapshot repository; if no blob is stored, it falls back seamlessly to the local YAML archive.
3. **Given** two snapshots `snapA` and `snapB` with added/removed/property-modified nodes and relationships, **When** `Diff` is invoked, **Then** `SnapshotManager` delegates to typed `DiffDBs` and returns an exact `SnapshotDiff` (`AddedNodes`, `RemovedNodes`, `ChangedNodes`, `AddedRels`, `RemovedRels`, `ChangedRels`) without executing any raw Cypher queries.
4. **Given** a snapshot persisted in metadata storage without a local YAML file on disk, **When** `UpdateDescription` is called, **Then** it succeeds without error by updating repository metadata and in-memory cache (and only rewrites YAML when the local file exists).

---

### User Story 2 - Export Batfish Simulation ZIP Packages Without Neo4j (Priority: P1)

Network engineers and downstream verification tools (`VeriTwin`) call `GET /api/v1/snapshot/:name/batfish-export` on a `PGMemoryGraph`-backed deployment to download a complete Batfish ZIP bundle (`node.json`, `configs/<hostname>.cfg`, `batfish/layer1_topology.json`) whose contents are identical to the legacy Neo4j-backed export.

**Why this priority**: Batfish simulation export currently issues 4 raw Cypher queries (`Device` listing + 3 Layer-1 topology fallback queries), failing immediately under `PGMemoryGraph`. Migrating it to typed `ListNodes` and `GetFullGraph` restores end-to-end simulation export without Neo4j.

**Independent Test**: Seed a `PGMemoryGraph` instance with devices, interfaces, links (testing all 3 fallback tiers), and device configurations; invoke `ExportBatfishZip` via HTTP test recorder; unzip the response and assert valid `node.json`, `configs/*.cfg`, and `batfish/layer1_topology.json` matching the legacy output format.

**Acceptance Scenarios**:

1. **Given** a logical DB containing multiple `Device` nodes and configurations on `PGMemoryGraph`, **When** `GET /api/v1/snapshot/:name/batfish-export` is called, **Then** all `Device` nodes are fetched via `ListNodes(ctx, db, "Device", 0, 0)` without truncation and packaged into `node.json` and `configs/<hostname>.cfg` with accurate SHA-256 digests.
2. **Given** a topology graph using any of the 3 Layer-1 representations — (a) `Link` node properties (`source_node`/`src_device`, `source_tp`/`src_port`, `dest_node`/`dst_device`, `dest_tp`/`dst_port`), (b) `Link -[ENDPOINT]-> Interface` (exactly 2 endpoints), or (c) `Device -[CONNECTS_TO]-> Device` (with `local_interface`/`remote_interface`) — **When** Layer-1 topology is derived via `GetFullGraph`, **Then** the 3-tier fallback precedence, hostname resolution (`serial_number`/URI suffix → `hostname`), and bidirectional deduplication produce the exact same `layer1_topology.json` as the legacy Cypher implementation.
3. **Given** a snapshot with zero `Device` nodes, **When** `GET /api/v1/snapshot/:name/batfish-export` is called, **Then** the endpoint preserves existing error semantics (`404` / `CodeNotFound`).

---

### User Story 3 - Keep Snapshot List Memory-Safe While Supporting Compressed Blob Persistence (Priority: P2)

Operators listing historical snapshots (`GET /api/v1/snapshot`) experience fast, low-memory responses because listing queries fetch only snapshot metadata and never load binary graph blobs from PostgreSQL.

**Why this priority**: Reading `BYTEA` `compressed_graph_blob` columns during `List()` would cause severe memory bloat as snapshot history grows; binary blobs must only be read on targeted single-snapshot fetches (`GetByName`).

**Independent Test**: Verify `pgSnapshotRepo.List()` SQL never selects `compressed_graph_blob`, while `Create()` writes `graph_hash` + `compressed_graph_blob` and `GetByName()` reads them back accurately.

**Acceptance Scenarios**:

1. **Given** snapshots saved with `graph_hash` and `compressed_graph_blob`, **When** `SnapshotRepository.List()` executes, **Then** `compressed_graph_blob` is never queried or populated in list results.
2. **Given** a snapshot created without a local YAML directory configured, **When** `SnapshotRepository.Create()` persists the record, **Then** `file_path` is stored as empty string `""` (satisfying the `NOT NULL` column constraint) while `graph_hash` and `compressed_graph_blob` hold the archive content.

---

### Edge Cases

- **Snapshot directory disabled (`snapDir == ""`)**: `Create` and `CreateFromData` skip YAML file writes, store `FilePath: ""`, persist Gzip blob to repository, and `UpdateDescription` updates repository + cache without error.
- **Corrupt or missing blob during `EnsureLoaded`**: If `GetByName` returns a non-empty blob that fails Gzip/JSON decompression, return a wrapped error; if blob is empty or repo returns not found, fall back to YAML file import.
- **Incomplete or invalid endpoints in Batfish Layer-1 derivation**: Links missing any of `(host1, iface1, host2, iface2)`, `Link` nodes with `!= 2` `ENDPOINT` interfaces, or `CONNECTS_TO` relations missing interface names are safely skipped without aborting export.
- **Deterministic Batfish output**: Multi-edge and multi-device outputs are ordered deterministically (sorted by URI / edge key) so Golden comparisons between legacy and refactored outputs match reliably.
- **Zero legacy Cypher leakage**: Static scanning across `internal/snapshot/` and `internal/api/handlers/batfish_*.go` (excluding `*_test.go`) finds zero `MATCH ` or `.Query(` calls.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: `SnapshotManager.Create` MUST retrieve the live topology via typed `GraphDB.GetFullGraph(ctx, "default")` instead of raw Cypher `Query` calls.
- **FR-002**: `SnapshotManager.Create` and `SnapshotManager.CreateFromData` MUST share a unified archiving flow that serializes the `GraphModel` to Gzip-compressed JSON, computes its SHA-256 hex hash, and persists `graph_hash` and `compressed_graph_blob` via `SnapshotRepository.Create`, while still exporting local YAML when `snapDir != ""` (and storing `FilePath: ""` when YAML export is skipped).
- **FR-003**: `SnapshotManager.EnsureLoaded` MUST prefer loading snapshot graph data from the repository's `compressed_graph_blob` (decompressing and calling `BulkCreate`) before falling back to local YAML import (`importFromYAML`).
- **FR-004**: `SnapshotManager.UpdateDescription` MUST NOT fail when the local YAML file does not exist on disk; when YAML is absent, it MUST update repository metadata and `metaCache` (returning an error only if the snapshot does not exist in YAML, repository, or cache).
- **FR-005**: `SnapshotManager.Diff` MUST call typed `GraphDB.DiffDBs(ctx, a, b)` after `EnsureLoaded` for both snapshots and map `AddedNodes`, `RemovedNodes`, `ChangedNodes`, `AddedRels`, `RemovedRels`, and `ChangedRels` 1:1 into `snapshot.SnapshotDiff`.
- **FR-006**: `SnapshotRepository` (`SnapshotRecord`, `pgSnapshotRepo`, `memSnapshotRepository`) MUST persist and return `GraphHash` and `CompressedGraphBlob` on `Create` and `GetByName`, while `List` MUST NOT select or populate `compressed_graph_blob`.
- **FR-007**: `batfishGraphQuerier` MUST be upgraded from `Query(cypher)` to the typed narrow interface `{ ListNodes(...); GetFullGraph(...) }`.
- **FR-008**: `BatfishExportHandler.queryDevices` MUST call `ListNodes(ctx, dbName, "Device", 0, 0)` (unbounded full retrieval) and preserve existing URI deduplication and `hostname` fallback to `serial_number`.
- **FR-009**: `BatfishExportHandler.queryLayer1Topology` MUST call `GetFullGraph(ctx, dbName)` and preserve the exact 3-tier fallback priority: `Link` node attributes → `Link -[ENDPOINT]-> Interface` (exactly 2 endpoints) → `Device -[CONNECTS_TO]-> Device` (with `local_interface`/`remote_interface`), preserving hostname resolution and bidirectional deduplication.
- **FR-010**: All exported method signatures, HTTP routes (`/api/v1/snapshot*`, `/api/v1/snapshot/:name/batfish-export`), JSON response structures, and error codes (`CodeSnapshotNotFound`, `CodeSnapshotBadRequest`, `CodeNotFound`) MUST remain 100% backward-compatible.
- **FR-011**: Unit tests MUST be updated and expanded (including new `batfish_export_test.go` and Golden equivalence verification for `batfish_*.zip`) to run against `PGMemoryGraph` with zero Neo4j dependency.

### Key Entities

- **Snapshot Archive Blob**: Gzip-compressed JSON payload representing `assembler.GraphModel` (`Nodes` + `Relations`), accompanied by its SHA-256 hex digest (`GraphHash`), persisted in existing `snapshots.compressed_graph_blob` and `snapshots.graph_hash`.
- **SnapshotDiff Mapping**: 1:1 translation between `graph.GraphDiff` (`NodeDiff`/`RelDiff`/`FieldDiff`) and `snapshot.SnapshotDiff` (`NodeChange`/`RelChange`/`FieldChange`).
- **Batfish Layer-1 Topology**: Deduplicated undirected physical edge list (`node1.{hostname,interfaceName}` ↔ `node2.{hostname,interfaceName}`) derived from `GraphModel` via 3-tier fallback.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: Static scan `grep -rnE 'MATCH[[:space:]]|\.graph\.Query\(|gdb\.Query\(' internal/snapshot/ internal/api/handlers/batfish_*.go --exclude='*_test.go'` produces zero matches.
- **SC-002**: Full snapshot lifecycle (`Create` → `Upsert` → `Diff` → `EnsureLoaded` from Gzip blob → `UpdateDescription` without YAML → `Restore`) passes end-to-end under `PGMemoryGraph` with `-race` and zero Neo4j dependency.
- **SC-003**: Batfish ZIP export (`node.json`, `configs/*.cfg`, `batfish/layer1_topology.json`) passes end-to-end under `PGMemoryGraph` and matches Golden output across all 3 Layer-1 topology fallback tiers.
- **SC-004**: Package test coverage for `internal/snapshot` (`≥ 83.3%`), `internal/api/handlers` (`≥ 46.0%`), and `internal/repository` (`≥ 28.0%`) does not regress below pre-refactor baseline, and all existing tests pass with `-race`.

## Assumptions

- **Out of scope**: Migrating `internal/service/analysis_service.go` and `internal/engine/impact.go` off raw Cypher is explicitly deferred to `P2_spec_07`.
- **Database schema**: No new SQL migration is required; `000021_pg_memory_graph` from `P2_spec_05` already added `snapshots.graph_hash` and `snapshots.compressed_graph_blob`.
- **YAML compatibility**: Local YAML export/import remains supported whenever `snapDir != ""` to guarantee smooth migration for existing snapshot archives.
- **Repository interface compatibility**: Extending `SnapshotRecord` with `GraphHash` and `CompressedGraphBlob` and reading them in existing `GetByName` avoids breaking changes to `SnapshotRepository` consumers and mocks.
