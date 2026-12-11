---
description: "Task list for P2_spec_05 (PR V1-2A): GraphDB Typed Interface Upgrade & PGMemoryGraph Driver"
---

# Tasks: GraphDB Typed Interface Upgrade & PGMemoryGraph Driver (P2_spec_05 / PR V1-2A)

**Input**: Design documents from `specs/003-p2-spec05-pg-memory-graph/` (`spec.md`, `plan.md`, `research.md`, `data-model.md`, `contracts/graphdb-contract.md`, `quickstart.md`) and frozen PR Spec `changelog/v5/spec/v1/P2_spec_05_graphdb_typed_interface_and_pg_store.md`.

**Tests**: Mandatory TDD (`RED → GREEN → REFACTOR`) per `.specify/memory/constitution.md` Principle IV and `P2_spec_05 §6/§8/§9` (coverage gate: `internal/graph/pg_memory.go ≥ 85%`, zero `-race` warnings).

**Organization**: Tasks are grouped by Phase / User Story to enable independent incremental verification.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependencies on incomplete tasks)
- **[Story]**: User Story traceability (`[US1]`, `[US2]`, `[US3]`, `[US4]`)
- Exact file paths included in every task

---

## Phase 1: Setup (Schema Migration Foundation)

**Purpose**: Create paired reversible PostgreSQL 17 migration `000021` for graph persistence and snapshot table extension (`P2_spec_05 §2 #1`, `§6 T1`).

- [X] T001 Create forward migration `internal/repository/migrations/000021_pg_memory_graph.up.sql` defining `graph_nodes` (`db_name`, `uri`, `label`, `labels`, `props_jsonb`, `updated_at` and indexes `idx_graph_nodes_db_label`, `idx_graph_nodes_props_gin` per `data-model.md#table-graph_nodes`), `graph_relations` (`db_name`, `rel_type`, `from_uri`, `to_uri`, `props_jsonb`, `updated_at` and indexes `idx_graph_rels_from`, `idx_graph_rels_to` per `data-model.md#table-graph_relations`), and additive columns on `snapshots` (`graph_hash`, `compressed_graph_blob` per `data-model.md#table-extension-snapshots`)
- [X] T002 Create reversible down migration `internal/repository/migrations/000021_pg_memory_graph.down.sql` dropping `graph_relations`, `graph_nodes`, and `snapshots.compressed_graph_blob` / `snapshots.graph_hash` per `data-model.md#table-extension-snapshots`

**Checkpoint**: Migration pair `000021` exists, is strictly greater than `000020`, uses `TIMESTAMPTZ(3)` and `JSONB NOT NULL DEFAULT '{}'::jsonb`, and is syntactically reversible.

---

## Phase 2: Foundational (Typed `GraphDB` Contract & Test Mock Alignment)

**Purpose**: Upgrade `GraphDB` interface with frozen types/constants/sentinel error and update all 5 existing test mocks (`P2_spec_05 §2 #2, #6`, `§6 T2`).

**⚠️ CRITICAL**: Blocks all driver implementations (`US1`–`US4`).

- [X] T003 Update `internal/graph/interface_test.go` (TDD RED) to assert 18 `GraphDB` methods including `GetNodeByURI`, `ListNodes`, `GetNeighbors`, `GetFullGraph`, `DiffDBs`, frozen constants `DirectionOut`/`DirectionIn`/`DirectionBoth`, `NeighborEdge`/`FieldDiff`/`NodeDiff`/`RelDiff`/`GraphDiff` structs, and `ErrCypherUnsupportedInPGMemory`
- [X] T004 Upgrade `internal/graph/interface.go` (TDD GREEN) adding `ErrCypherUnsupportedInPGMemory`, `DirectionOut`/`DirectionIn`/`DirectionBoth`, `NeighborEdge` (`Direction`, `RelType`, `RelProps`, `Peer` per `data-model.md#neighboredge`), `FieldDiff` (`Old`, `New` per `data-model.md#fielddiff`), `NodeDiff` (`URI`, `Label`, `AddedFields`, `RemovedFields`, `ModifiedFields` per `data-model.md#nodediff`), `RelDiff` (`Type`, `From`, `To`, `AddedFields`, `RemovedFields`, `ModifiedFields` per `data-model.md#reldiff`), `GraphDiff` (`AddedNodes`, `RemovedNodes`, `ChangedNodes`, `AddedRels`, `RemovedRels`, `ChangedRels` per `data-model.md#graphdiff`), and the 5 typed methods on `GraphDB` per `contracts/graphdb-contract.md`
- [X] T005 [P] Sync `mockLogicalDB` in `internal/graph/logical_db_test.go` with the 5 new `GraphDB` interface methods
- [X] T006 [P] Sync `mockGraphDB` in `internal/snapshot/mock_graphdb_test.go` with the 5 new `GraphDB` interface methods
- [X] T007 [P] Sync `mockGraphDB` in `internal/service/testhelper_test.go` with the 5 new `GraphDB` interface methods
- [X] T008 [P] Sync `mockEngineGraphDB` in `internal/engine/engine_test.go` with the 5 new `GraphDB` interface methods

**Checkpoint**: `GraphDB` contract frozen and all 5 existing mock suites compile against the upgraded interface (once `neo4jClient` also implements the 5 methods in US3 or stubbed—note: T016 in US3 completes `neo4j.go` before full `internal/graph` package compiles).

---

## Phase 3: User Story 1 - Embedded Persistent Graph Driver Core CRUD & Typed Queries (Priority: P1) 🎯 MVP

**Goal**: Implement `PGMemoryGraph` with core CRUD (`BulkCreate`, `Upsert` with `jsonb ||` incremental merge, `DeleteByURIs` with cascading edge cleanup, `DeleteRelations`, `ClearDB`, `CloneDB`, `ListDBs`, `HasDB`, `Ping`, `Close`, `EnsureIndexes`, `Query` returning `ErrCypherUnsupportedInPGMemory`, `BuildCypher`) and 4 typed read methods (`GetNodeByURI`, `ListNodes` with multi-label inheritance & `limit <= 0`, `GetNeighbors` with `OUT`/`IN`/`BOTH`, `GetFullGraph`), supporting both pure-memory (`pool=nil`) and PG17 tx-first persistence (`P2_spec_05 §2 #3`, `§6 T3, T4`).

**Independent Test**: Run `go test -race ./internal/graph/...` verifying `PGMemoryGraph` CRUD, `Upsert` property merge, `DeleteByURIs` cascading edge cleanup, multi-label `ListNodes` (including `limit <= 0`), directional `GetNeighbors`, `GetFullGraph`, `CloneDB`, logical DB isolation, and `ErrCypherUnsupportedInPGMemory`.

### Tests for User Story 1 (TDD RED) ⚠️

- [X] T009 [US1] Write unit tests in `internal/graph/pg_memory_test.go` covering `NewPGMemoryGraph(ctx, nil, 5)`, `BulkCreate`, `Upsert` incremental property merge (`§8 #1`), `DeleteByURIs` cascading out/in edge cleanup (`§8 #2`), `DeleteRelations`, `GetNodeByURI` (found & `(nil, nil)` miss), `ListNodes` (multi-label inheritance, empty label, URI ascending sort, offset/limit, `limit <= 0` unbounded), `GetNeighbors` (`OUT`/`IN`/`BOTH`/default empty direction, `relTypes` filtering), `GetFullGraph`, `ClearDB`, `CloneDB`, `ListDBs`, `HasDB`, `Ping`, `Close`, `EnsureIndexes`, `BuildCypher`, and `Query` returning `ErrCypherUnsupportedInPGMemory`

### Implementation for User Story 1 (TDD GREEN)

- [X] T010 [US1] Implement `PGMemoryGraph` (`NewPGMemoryGraph`, `memDB` adjacency & multi-label `byLabel` indexes, defensive copy helpers `cloneProps`/`cloneNode`/`cloneRelation`, PG17 tx-first SQL helpers using `pgx.CopyFrom` / `ON CONFLICT ... DO UPDATE` `jsonb ||` parameterized `$1,$2` per `contracts/graphdb-contract.md` and `data-model.md#table-graph_nodes` / `data-model.md#table-graph_relations`, and all CRUD + 4 typed read methods) in `internal/graph/pg_memory.go`

**Checkpoint**: Core `PGMemoryGraph` operations and 4 typed read queries pass unit tests in pure-memory mode.

---

## Phase 4: User Story 2 - Fast, Accurate Property-Level `DiffDBs` Across Logical Workspaces (Priority: P1)

**Goal**: Implement O(N) in-memory `DiffDBs` with numeric normalization (`int`/`int64`/`float64`), `_db` exclusion, and full `AddedNodes`/`RemovedNodes`/`ChangedNodes`/`AddedRels`/`RemovedRels`/`ChangedRels` parity with `SnapshotDiff` (`P2_spec_05 §4.1, §5, §8`).

**Independent Test**: Run `go test -v -race -run TestPGMemoryGraph_DiffDBs ./internal/graph/...` verifying exact node/relation property diffs, numeric normalization (`int(42)` vs `float64(42.0)` → zero false diff), and 1,000-node diff latency `< 5ms`.

### Tests for User Story 2 (TDD RED) ⚠️

- [X] T011 [US2] Write `DiffDBs` unit & performance tests in `internal/graph/pg_memory_test.go` covering added/removed/changed nodes (added/removed/modified fields), added/removed/changed relations (added/removed/modified fields), numeric normalization (`int`/`int64`/`float64` equivalence), `_db` key exclusion, empty/missing DB handling, and 1,000-node diff accuracy + latency `< 5ms` (`§8 #3`)

### Implementation for User Story 2 (TDD GREEN)

- [X] T012 [US2] Implement `DiffDBs` and shared `diffGraphModels` / `compareProps` / `valuesEqual` (numeric normalization) helpers in `internal/graph/pg_memory.go` per `data-model.md#graphdiff` and `contracts/graphdb-contract.md`

**Checkpoint**: `PGMemoryGraph.DiffDBs` passes accuracy, numeric normalization, and `< 5ms` 1,000-node performance tests.

---

## Phase 5: User Story 3 - Dual-Driver Neo4j Parity, Config Switch & Server Startup Ordering (Priority: P2)

**Goal**: Implement the 5 typed query methods on `Neo4jClient` (stripping `_db` and cloning props), add `graph.driver` config (`pg_memory` default / `neo4j` optional) with `GRAPH_DRIVER` env override, and reorder `cmd/server/main.go` so `signal.NotifyContext` + `pgPool` + `RunMigrations` precede `GraphDB` with fail-fast PG checks in `pg_memory` mode (`P2_spec_05 §2 #4, #5`, `§6 T2, T5`).

**Independent Test**: Run `go test -race ./internal/graph/... ./internal/config/...` verifying `Neo4jClient` 5 typed methods + `_db` stripping, `config.Load` default/YAML/`GRAPH_DRIVER` env override, and verify `cmd/server/main.go` compiles (when `webfs/dist` is available or via `go vet ./cmd/server`) with fail-fast PG startup ordering.

### Tests for User Story 3 (TDD RED) ⚠️

- [X] T013 [P] [US3] Write unit tests in `internal/graph/neo4j_test.go` for `neo4jClient` 5 new methods (`GetNodeByURI`, `ListNodes` with label & `limit <= 0`, `GetNeighbors` with `OUT`/`IN`/`BOTH` & `relTypes`, `GetFullGraph`, `DiffDBs`) asserting `_db` property stripping, defensive copy, and invalid label rejection
- [X] T014 [P] [US3] Write unit tests in `internal/config/config_test.go` verifying `Graph.Driver` default (`"pg_memory"`), YAML loading (`graph.driver`), and `GRAPH_DRIVER` environment variable override per `data-model.md#graphconfig`

### Implementation for User Story 3 (TDD GREEN)

- [X] T015 [US3] Implement `GetNodeByURI`, `ListNodes`, `GetNeighbors`, `GetFullGraph`, and `DiffDBs` on `neo4jClient` in `internal/graph/neo4j.go` (reusing `diffGraphModels`, stripping `_db`, validating label identifiers, cloning returned props)
- [X] T016 [P] [US3] Add `GraphConfig` (`Driver` per `data-model.md#graphconfig`), Viper default `graph.driver = "pg_memory"`, and `GRAPH_DRIVER` override in `applyEnvOverrides` in `internal/config/config.go`, and add `graph:\n  driver: "pg_memory"` section in `configs/config.yaml`
- [X] T017 [US3] Reorder startup in `cmd/server/main.go` moving `signal.NotifyContext`, `repository.NewPGPool`, and `repository.RunMigrations` BEFORE `GraphDB` initialization; add `cfg.Graph.Driver` factory switch (`pg_memory` default with fail-fast `os.Exit(1)` if `!cfg.Postgres.Enabled` or `NewPGPool`/`RunMigrations` fails and skipping Neo4j; `neo4j` optional compatibility with `NewNeo4jClient` + `EnsureIndexes`; unknown driver fail-fast)

**Checkpoint**: Both `PGMemoryGraph` and `Neo4jClient` pass full `internal/graph` unit tests; `internal/config` passes driver/env tests; `cmd/server/main.go` startup ordering matches `P2_spec_05 §5`.

---

## Phase 6: User Story 4 - Concurrency Safety, LRU Workspace Eviction & PG17 Integration Tests (Priority: P2)

**Goal**: Verify zero `-race` data races under 50 concurrent readers + periodic writers, verify copy-on-read isolation, verify LRU eviction of non-default workspaces, and provide PG17 `testcontainers-go` integration tests validating `000021` up/down reversibility and durable PG17 persistence (`P2_spec_05 §5, §6 T4, §8, §9`).

**Independent Test**: Run `go test -race -cover ./internal/graph/...` (50-goroutine stress + LRU + copy-on-read tests, `pg_memory.go ≥ 85%` coverage) and, when Docker is available, `go test -v -tags=integration ./internal/graph/...`.

### Tests & Verification for User Story 4

- [X] T018 [US4] Add concurrency stress test (50 concurrent readers + periodic writers under `-race`, `§8 #4`), copy-on-read mutation isolation test, and non-default workspace LRU eviction test (`default` never evicted) in `internal/graph/pg_memory_test.go`
- [X] T019 [P] [US4] Write PostgreSQL 17 integration test file `internal/graph/pg_memory_integration_test.go` (`//go:build integration`) using `testcontainers-go` verifying `000021` up/down migration reversibility, PG17 restart reload of `default`, lazy load & LRU reload of snapshot DBs, `Upsert` JSONB `||` merge + numeric reload parity in `DiffDBs`, `DeleteByURIs` cascade, `CloneDB`, and tx-failure memory consistency

**Checkpoint**: `internal/graph/pg_memory.go` coverage `≥ 85%`, zero `-race` warnings, and PG integration test suite ready for Docker/CI verification.

---

## Phase 7: Polish, Documentation Sync & Full Verification Gates

**Purpose**: Sync project docs (`P2_spec_05 §7`), run full static/lint/regression gates (`P2_spec_05 §9`), and prepare acceptance report without auto-committing.

- [X] T020 [P] Sync dual-driver graph storage documentation (default `pg_memory`, optional `neo4j`, `GRAPH_DRIVER`, migration `000021`) in `AGENTS.md` and `CLAUDE.md` per `P2_spec_05 §7`
- [X] T021 [P] Mark `V1-2A` (`spec_05`) as `[x]` in `changelog/v5/spec/README.md` per `P2_spec_05 §7`
- [X] T022 Run all hard gates (`gofmt -l`, `go vet`, `go build`, `go test -race`, `golangci-lint run --timeout=5m`, `pg_memory.go` coverage `≥ 85%`, and `quickstart.md` checks), verify zero GPL/AGPL deps, and compile Step 7 acceptance report (do NOT run `git commit`)

---

## Dependencies & Execution Order

### Phase Dependencies

- **Phase 1 (Setup / Migration)**: T001 → T002 (no dependencies)
- **Phase 2 (Foundational / Interface & Mocks)**: T003 → T004 → [T005, T006, T007, T008] in parallel
- **Phase 3 (US1 - PGMemoryGraph Core)**: Depends on Phase 2; T009 (RED) → T010 (GREEN)
- **Phase 4 (US2 - DiffDBs)**: Depends on Phase 3; T011 (RED) → T012 (GREEN)
- **Phase 5 (US3 - Neo4j Parity, Config & `main.go`)**: Depends on Phase 2 (T015 reuses `diffGraphModels` from T012); [T013, T014] in parallel → T015, T016 → T017
- **Phase 6 (US4 - Concurrency, LRU & PG Integration)**: Depends on Phases 3 & 4; T018, T019 in parallel
- **Phase 7 (Polish & Gates)**: Depends on Phases 1–6; [T020, T021] in parallel → T022

### Parallel Opportunities

- **Phase 2**: T005, T006, T007, T008 modify 4 separate test mock files and can run in parallel.
- **Phase 5**: T013 (`neo4j_test.go`) and T014 (`config_test.go`) can run in parallel; T015 (`neo4j.go`) and T016 (`config.go` + `config.yaml`) can run in parallel.
- **Phase 6**: T018 (`pg_memory_test.go`) and T019 (`pg_memory_integration_test.go`) can run in parallel.
- **Phase 7**: T020 (`AGENTS.md` + `CLAUDE.md`) and T021 (`changelog/v5/spec/README.md`) can run in parallel.

### Implementation Strategy

1. **Foundation + MVP (Phases 1–4)**: Land migration `000021`, upgraded `GraphDB` interface + 5 mocks, and full `PGMemoryGraph` + `DiffDBs`.
2. **Dual-Driver Parity & Boot Integration (Phase 5)**: Land `Neo4jClient` 5 typed methods, `graph.driver` config + `GRAPH_DRIVER` env override, and fail-fast `main.go` boot ordering.
3. **Hardening & Gates (Phases 6–7)**: Land 50-reader concurrency stress + LRU + PG17 integration tests, sync docs, and verify all hard gates (`≥ 85%` coverage on `pg_memory.go`, `-race`, `golangci-lint`).
