---
description: "Task list for P2_spec_06 (PR V1-2B): Migrate SnapshotManager & Batfish Exporter from Raw Cypher to Typed GraphDB"
---

# Tasks: Migrate SnapshotManager & Batfish Exporter from Raw Cypher to Typed GraphDB (P2_spec_06 / PR V1-2B)

**Input**: Design documents from `specs/004-p2-spec06-snapshot-batfish-typed/` (`spec.md`, `plan.md`, `research.md`, `data-model.md`, `contracts/snapshot-batfish-contract.md`, `quickstart.md`) and frozen PR Spec `changelog/v5/spec/v1/P2_spec_06_migrate_snapshot_and_batfish_from_cypher.md`.

**Tests**: Mandatory TDD (`RED → GREEN → REFACTOR`) per `.specify/memory/constitution.md` Principle IV and `P2_spec_06 §6/§8/§9` (coverage must not regress below baseline: `internal/snapshot ≥ 83.3%`, `internal/api/handlers ≥ 46.0%`, `internal/repository ≥ 28.0%`).

**Organization**: Grouped by Foundational Repository Layer + User Stories (US1 SnapshotManager, US2 Batfish Exporter, US3 Repo Blob Safety) + Polish/Gates.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependencies on incomplete tasks)
- **[Story]**: User Story traceability (`[US1]`, `[US2]`, `[US3]`)
- Exact file paths included in every task

---

## Phase 1: Foundational / US3 — SnapshotRepository Gzip Blob & Hash Support (Priority: P2, Prerequisite for US1)

**Goal**: Extend `SnapshotRecord` with `GraphHash` and `CompressedGraphBlob`, update `pgSnapshotRepo` and `memSnapshotRepository` so `Create` / `GetByName` persist and return them, while `List()` strictly omits `compressed_graph_blob` (`P2_spec_06 §2 #1`, `§3`, `§4.4`).

**Independent Test**: `go test -race -cover ./internal/repository/...` passes with assertions proving `List()` never selects/returns `compressed_graph_blob`, `Create()` writes `graph_hash` + `compressed_graph_blob` (and `""` for `file_path` when YAML disabled), and `GetByName()` returns both fields accurately.

### Tests for Repository Blob Support (TDD RED) ⚠️

- [X] T001 [P] [US3] Update `internal/repository/pg_mock_test.go` (TDD RED) to assert `pgSnapshotRepo.Create` passes `GraphHash` and `CompressedGraphBlob`, `pgSnapshotRepo.GetByName` scans 10 columns including `GraphHash` and `CompressedGraphBlob`, and `pgSnapshotRepo.List` SQL does NOT select `compressed_graph_blob` per `data-model.md#snapshotrecord` and `contracts/snapshot-batfish-contract.md`
- [X] T002 [P] [US3] Update `internal/repository/snapshot_repo_unit_test.go` (TDD RED) to verify `memSnapshotRepository` persists `GraphHash` and `CompressedGraphBlob` on `Create`, returns defensive blob copy on `GetByName`, and omits `CompressedGraphBlob` on `List`

### Implementation for Repository Blob Support (TDD GREEN)

- [X] T003 [US3] Update `SnapshotRecord` (`GraphHash`, `CompressedGraphBlob`, `FilePath` per `data-model.md#snapshotrecord`), `pgSnapshotRepo` (`Create`/`GetByName`/`List` SQL per `contracts/snapshot-batfish-contract.md`), and `memSnapshotRepository` in `internal/repository/snapshot_repo.go`

**Checkpoint**: `go test -race ./internal/repository/...` green and coverage `≥ 28.0%`.

---

## Phase 2: User Story 1 — `SnapshotManager` Zero-Cypher Refactor & Gzip Blob Archiving (Priority: P1) 🎯 MVP

**Goal**: Eliminate all `MATCH (` and `sm.graph.Query(` from `internal/snapshot/manager.go`, unify `Create` / `CreateFromData` Gzip JSON + SHA-256 archiving (`graph_hash` + `compressed_graph_blob` + optional YAML), load from PG blob first in `EnsureLoaded` with YAML fallback, allow `UpdateDescription` without YAML file on disk, and migrate `Diff` to `GraphDB.DiffDBs` (`P2_spec_06 §2 #1, #4`, `§6 T1, T3`, `§8 #1`).

**Independent Test**: `go test -race -cover ./internal/snapshot/...` passes including full lifecycle test on `PGMemoryGraph` (`Create` → `Upsert` → `Create` → `Diff` → `ClearDB` → `EnsureLoaded` from blob without YAML → `UpdateDescription` without YAML → `Restore`), zero `MATCH ` / `.graph.Query(` matches in `internal/snapshot/`.

### Tests for User Story 1 (TDD RED) ⚠️

- [X] T004 [P] [US1] Enhance `mockGraphDB` in `internal/snapshot/mock_graphdb_test.go` with configurable `getFullGraphResult`/`getFullGraphErr`, `diffDBsResult`/`diffDBsErr`, and call trackers (`getFullGraphCalls`, `diffDBsCalls`)
- [X] T005 [US1] Update Cypher-mock tests and add `PGMemoryGraph` full-lifecycle tests (`Create` → `Upsert` → `Diff` → `EnsureLoaded` from PG Gzip blob without YAML → `UpdateDescription` without YAML → `Restore`, plus `snapDir == ""` `FilePath: ""` archiving) in `internal/snapshot/manager_test.go` and `internal/snapshot/coverage_test.go`

### Implementation for User Story 1 (TDD GREEN)

- [X] T006 [P] [US1] Implement Gzip-compressed JSON `assembler.GraphModel` encode/decode and deterministic SHA-256 hash helpers (`compressGraphModel`, `decompressGraphModel`) in `internal/snapshot/archive_blob.go` per `data-model.md#2-gzip-json-archive-payload`
- [X] T007 [US1] Refactor `internal/snapshot/manager.go` removing all `MATCH (` / `sm.graph.Query(` calls: switch `Create` to `sm.graph.GetFullGraph(ctx, "default")`, unify `Create`/`CreateFromData` archiving (Gzip blob + `graph_hash` + optional YAML with `FilePath: ""` when `snapDir == ""`), make `EnsureLoaded` prefer PG `compressed_graph_blob` before YAML fallback, allow `UpdateDescription` without local YAML file, and switch `Diff` to `sm.graph.DiffDBs(ctx, a, b)` with 1:1 `SnapshotDiff` mapping per `data-model.md#3-graphdiff--snapshotdiff-11-mapping`

**Checkpoint**: `go test -race -cover ./internal/snapshot/...` green (`≥ 83.3%` coverage) and zero Cypher in `internal/snapshot/`.

---

## Phase 3: User Story 2 — Batfish Exporter & Layer-1 Topology Zero-Cypher Refactor (Priority: P1)

**Goal**: Upgrade `batfishGraphQuerier` to `{ ListNodes; GetFullGraph }`, migrate `BatfishExportHandler.queryDevices` to `ListNodes(ctx, db, "Device", 0, 0)`, migrate `batfish_topology.go` to single `GetFullGraph` preserving exact 3-tier fallback (`Link` props → `Link -[ENDPOINT]-> Interface` 2 endpoints → `Device -[CONNECTS_TO]-> Device`), and verify Golden ZIP equivalence under `PGMemoryGraph` (`P2_spec_06 §2 #2, #3, #4`, `§6 T2, T3, T4`, `§8 #2`).

**Independent Test**: `go test -race -cover ./internal/api/handlers/...` passes with zero Neo4j dependency, verifying `ExportBatfishZip` ZIP contents (`node.json`, `configs/*.cfg`, `batfish/layer1_topology.json`) and Golden equivalence across all 3 Layer-1 fallback tiers on `PGMemoryGraph`.

### Tests for User Story 2 (TDD RED) ⚠️

- [X] T008 [P] [US2] Migrate `stubGraphQuerier` and Layer-1 3-tier fallback / dedup / error tests in `internal/api/handlers/batfish_topology_test.go` to typed `batfishGraphQuerier` (`ListNodes` + `GetFullGraph`) and `PGMemoryGraph`
- [X] T009 [P] [US2] Create `internal/api/handlers/batfish_export_test.go` (TDD RED) testing end-to-end `ExportBatfishZip` on `PGMemoryGraph` (`node.json`, `configs/*.cfg`, `batfish/layer1_topology.json`, Golden equivalence across all 3 Layer-1 tiers, empty-device 404, missing snapshot name 400, `EnsureLoaded` snapshot load, and error propagation)

### Implementation for User Story 2 (TDD GREEN)

- [X] T010 [US2] Upgrade `batfishGraphQuerier` (`ListNodes`, `GetFullGraph` per `data-model.md#batfishgraphquerier`) and rewrite `queryDevices` to call `h.gdb.ListNodes(ctx, dbName, "Device", 0, 0)` in `internal/api/handlers/batfish_export.go`
- [X] T011 [US2] Rewrite `queryLayer1Topology` and 3-tier helpers (`layer1FromLinkProps`, `layer1FromEndpointRels`, `layer1FromDeviceRels`) to consume a single `h.gdb.GetFullGraph(ctx, dbName)` call with deterministic ordering in `internal/api/handlers/batfish_topology.go` per `data-model.md#layer-1-topology-json`

**Checkpoint**: `go test -race -cover ./internal/api/handlers/...` green (`≥ 46.0%` coverage) and zero Cypher in `internal/api/handlers/batfish_*.go`.

---

## Phase 4: Polish, Documentation Sync & Full Verification Gates

**Purpose**: Sync docs (`P2_spec_06 §7`), run `§9` zero-Cypher static scan & full regression/lint/coverage gates, and compile Step 7 acceptance report (no auto-commit).

- [X] T012 [P] Sync snapshot Gzip Blob persistence documentation (`snapshots.graph_hash` / `compressed_graph_blob`, `EnsureLoaded` blob-first fallback, zero-Cypher Snapshot & Batfish) in `AGENTS.md` and `CLAUDE.md` per `P2_spec_06 §7`
- [X] T013 [P] Mark `V1-2B` (`spec_06`) as `[x]` in `changelog/v5/spec/README.md` per `P2_spec_06 §7`
- [X] T014 Run all hard gates: `§9` zero-Cypher `grep`, `gofmt -l .`, `go vet`, `go build`, `go test -race` across all non-`webfs` packages, `golangci-lint run --new-from-rev=main --timeout=5m`, and verify coverage ≥ baseline (`internal/snapshot ≥ 83.3%`, `internal/api/handlers ≥ 46.0%`, `internal/repository ≥ 28.0%`)

---

## Dependencies & Execution Order

- **Phase 1 (Repository / US3)**: [T001, T002] in parallel → T003
- **Phase 2 (SnapshotManager / US1)**: Depends on Phase 1; [T004, T006] + T005 → T007
- **Phase 3 (Batfish / US2)**: Independent of Phase 1–2 (can run right after Phase 1 or in parallel with Phase 2); [T008, T009] in parallel → [T010, T011] in parallel
- **Phase 4 (Polish & Gates)**: Depends on Phases 1–3; [T012, T013] in parallel → T014
