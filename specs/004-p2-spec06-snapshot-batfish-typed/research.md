# Research & Architectural Decisions: P2_spec_06 (Snapshot & Batfish Cypher Migration)

**Feature**: `004-p2-spec06-snapshot-batfish-typed` | **Date**: 2026-12-14

## 1. Snapshot Gzip Blob Format & Deterministic SHA-256 Hash

- **Decision**: Serialize `assembler.GraphModel` (with nodes sorted by `URI` ascending and relations sorted by `(Type, From, To)` ascending) via `encoding/json.Marshal`, compute `sha256.Sum256(jsonBytes)` hex string as `GraphHash`, and Gzip-compress `jsonBytes` via `compress/gzip` into `CompressedGraphBlob`.
- **Rationale**: Computing SHA-256 over the canonical JSON payload makes `GraphHash` deterministic independent of Gzip header timestamps/compression levels, and `assembler.GraphModel` already carries clean JSON tags on `Node` and `Relation`.
- **Alternatives considered**: Hashing the gzipped bytes (rejected: gzip headers/library versions can vary across environments).

## 2. `SnapshotRepository` Interface Compatibility & Memory-Safe `List`

- **Decision**: Add `GraphHash string` and `CompressedGraphBlob []byte` fields directly to `repository.SnapshotRecord` without adding new required methods to `repository.SnapshotRepository`:
  - `pgSnapshotRepo.Create`: writes all 9 columns (`name, description, created_at, node_count, rel_count, file_path, status, graph_hash, compressed_graph_blob`).
  - `pgSnapshotRepo.GetByName`: reads all 10 columns including `COALESCE(graph_hash, '')` and `compressed_graph_blob`.
  - `pgSnapshotRepo.List`: reads 9 metadata columns ONLY (`id, name, COALESCE(description, ''), created_at, node_count, rel_count, file_path, status, COALESCE(graph_hash, '')`) — explicitly omits `compressed_graph_blob`.
  - `memSnapshotRepository.List`: clears `CompressedGraphBlob` on returned copies; `GetByName` returns a defensive `slices.Clone` copy of `CompressedGraphBlob`.
- **Rationale**: Satisfies `P2_spec_06 §4.4` ("`pgSnapshotRepo.List()` 严禁 `SELECT compressed_graph_blob`，仅在 `GetByName` / `GetBlob` 时读取二进制列") with zero breaking changes to any existing `SnapshotRepository` callers or mocks.

## 3. `SnapshotManager` Dual-Source Archiving & `UpdateDescription` Without YAML

- **Decision**:
  - `Create` calls `sm.graph.GetFullGraph(ctx, "default")` and delegates to shared `sm.persistSnapshot(ctx, name, desc, nodes, rels)`.
  - `CreateFromData` delegates to the exact same `sm.persistSnapshot(...)`.
  - When `sm.snapDir != ""`, `persistSnapshot` writes the YAML file to `filepath.Join(sm.snapDir, name+".yaml")` and sets `FilePath` accordingly. When `sm.snapDir == ""`, it skips YAML export and stores `FilePath: ""` (avoiding NULL violation on `snapshots.file_path NOT NULL`).
  - `EnsureLoaded`: checks `HasDB`; if not loaded, first tries `sm.repo.GetByName(ctx, name)` and if `len(rec.CompressedGraphBlob) > 0` decompresses it; otherwise falls back to `importFromYAML(filepath.Join(sm.snapDir, name+".yaml"))`.
  - `UpdateDescription`: if `sm.snapDir != ""`, attempts `importFromYAML`; if file exists, rewrites YAML; if `errors.Is(err, os.ErrNotExist)` (or `sm.snapDir == ""`), does NOT error — instead updates `metaCache` and `sm.repo.UpdateDescription(ctx, name, description)` (returning an error only if the snapshot exists in neither YAML, repo, nor cache).
- **Rationale**: Satisfies `P2_spec_06 §5` verbatim while keeping 100% compatibility with existing YAML-only tests (`sm.repo == nil`).

## 4. `SnapshotManager.Diff` 1:1 Mapping From `graph.GraphDiff`

- **Decision**: Replace all 6 nested Cypher queries in `SnapshotManager.Diff` with a single `gDiff, err := sm.graph.DiffDBs(ctx, a, b)` call (after `EnsureLoaded(ctx, a)` and `EnsureLoaded(ctx, b)`), mapping `graph.NodeDiff` → `snapshot.NodeChange`, `graph.RelDiff` → `snapshot.RelChange`, and `graph.FieldDiff{Old, New}` → `snapshot.FieldChange{OldValue, NewValue}`.
- **Rationale**: Preserves exact `SnapshotDiff` JSON serialization tags (`added_nodes_detail`, `removed_nodes_detail`, `changed_nodes_detail`, `added_rels_detail`, `removed_rels_detail`, `changed_rels_detail`, `old_value`/`new_value`) and delivers >50x performance gain on `PGMemoryGraph`.

## 5. Batfish Layer-1 3-Tier Derivation via Single `GetFullGraph`

- **Decision**: Upgrade `batfishGraphQuerier` to `{ ListNodes(...); GetFullGraph(...) }`:
  - `queryDevices`: calls `h.gdb.ListNodes(ctx, dbName, "Device", 0, 0)` (URI-sorted, unbounded).
  - `queryLayer1Topology`: calls `h.gdb.GetFullGraph(ctx, dbName)` ONCE and executes the 3 tiers purely in memory:
    1. **Tier 1 (`Link` node properties)**: for every node with `"Link"` in `n.Labels` (sorted by URI), extract `source_node`/`src_device`, `source_tp`/`src_port`, `dest_node`/`dst_device`, `dest_tp`/`dst_port`.
    2. **Tier 2 (`Link -[ENDPOINT]-> Interface`)**: build `linkSet` (nodes with `"Link"` label) and `ifaceByURI` (nodes with `"Interface"` label); group `ENDPOINT` relations (`r.From` in `linkSet`, `r.To` in `ifaceByURI`) by `r.From`; iterate sorted Link URIs where `len(endpoints) == 2`, extract `device_serial` and `if_name` from both endpoints.
    3. **Tier 3 (`Device -[CONNECTS_TO]-> Device`)**: build `devByURI` (nodes with `"Device"` label); iterate `CONNECTS_TO` relations where both endpoints are in `devByURI`, extract `dA.Props["hostname"]`, `r.Props["local_interface"]`, `dB.Props["hostname"]`, `r.Props["remote_interface"]`; skip and warn if interface names missing.
- **Rationale**: Deterministic sorting guarantees Golden ZIP equivalence with legacy Neo4j exports, works identically on `PGMemoryGraph` and `Neo4jClient`, and reduces DB round-trips from 3 to 1.
