# Implementation Plan: Graph Engine Typed Query Upgrade & PGMemoryGraph Driver (P2_spec_05 / PR V1-2A)

**Branch**: `003-p2-spec05-pg-memory-graph` | **Date**: 2026-12-10 | **Spec**: [spec.md](./spec.md)

**Input**: Feature specification from `/specs/003-p2-spec05-pg-memory-graph/spec.md` and frozen PR Spec [P2_spec_05_graphdb_typed_interface_and_pg_store.md](../../changelog/v5/spec/v1/P2_spec_05_graphdb_typed_interface_and_pg_store.md).

## Summary

Upgrade `internal/graph.GraphDB` with 5 strongly-typed semantic query/comparison methods (`GetNodeByURI`, `ListNodes`, `GetNeighbors`, `GetFullGraph`, `DiffDBs`) and frozen result types (`NeighborEdge`, `FieldDiff`, `NodeDiff`, `RelDiff`, `GraphDiff`), add reversible PostgreSQL 17 migration `000021_pg_memory_graph.{up,down}.sql`, implement `PGMemoryGraph` (PG17 tx-first persistence + `sync.RWMutex` in-memory adjacency graph with multi-label inverted index, defensive copy-on-read, LRU workspace eviction, and `pool=nil` pure-memory test mode), achieve parity in `Neo4jClient` (stripping `_db`), wire `graph.driver` (`pg_memory` default / `neo4j` optional) + `GRAPH_DRIVER` env override + fail-fast PG-before-GraphDB startup ordering in `cmd/server/main.go`, and update all 5 existing `GraphDB` test mocks.

## Technical Context

**Language/Version**: Go 1.26.1 (module `gitlab.com/pml/network-digital-twin`, `CGO_ENABLED=0` static compilation)

**Primary Dependencies**: `github.com/jackc/pgx/v5` (`pgxpool`, `pgx.CopyFrom`), `github.com/golang-migrate/migrate/v4`, `github.com/neo4j/neo4j-go-driver/v5`, `github.com/spf13/viper`, standard library (`maps`, `slices`, `sort`, `sync`, `log/slog`). Zero new third-party dependencies (strictly zero GPL/AGPL compliance).

**Storage**: PostgreSQL 17 (`graph_nodes`, `graph_relations`, additive columns on `snapshots` via migration `000021`) + Go `sync.RWMutex` in-memory adjacency maps; optional Neo4j CE compatibility via `Neo4jClient`.

**Testing**: Colocated Go table-driven unit tests (`go test -race -cover`), pure-memory `PGMemoryGraph` (`pool=nil`), concurrency race stress tests (50 readers + periodic writers), and PostgreSQL 17 integration tests (`-tags=integration` via `testcontainers-go`, verifying `000021` up/down reversibility and PG persistence).

**Target Platform**: Linux/macOS server binary (`cmd/server`).

**Project Type**: Backend Go service / internal graph driver module (`internal/graph`, `internal/repository/migrations`, `internal/config`, `cmd/server`).

**Performance Goals**:
- Single-node lookup (`GetNodeByURI`): `< 1ms` in `pg_memory`
- 1,000-node logical DB diff (`DiffDBs`): `< 5ms` in `pg_memory` (O(N) in-memory map diff)
- Concurrency: 50 concurrent readers + periodic writers with zero `-race` warnings

**Constraints**:
- Strict layered IR boundary: `GraphDB` consumes only `assembler.Node` / `assembler.Relation` / `assembler.GraphModel` and typed parameters — zero Schema awareness, zero business logic.
- No global mutable state, no `init()` functions; explicit dependency injection via `NewPGMemoryGraph(ctx, pool, maxActiveDBs)`.
- PG transaction commits BEFORE in-memory mutation on all writes.
- Copy-on-read (`maps.Clone` + `slices.Clone`) and copy-on-write to prevent data races.
- Out of scope: migrating the 4 existing business callers off raw Cypher (deferred to `P2_spec_06` and `P2_spec_07`).

**Scale/Scope**: Single atomic PR (`V1-2A`), ~1.5 person-days, touching 12 repository files (2 new SQL migrations, 1 new Go implementation + 1 new Go test file + 1 optional integration test file, 9 modified existing Go/YAML/doc files).

## Constitution Check

*GATE: Evaluated before Phase 0 and re-checked after Phase 1 design.*

| Principle | Status | Verification |
|---|---|---|
| **I. Layered IR Pipeline Integrity** | PASS | `GraphDB` stays strictly at the storage layer using `assembler.Node`/`Relation`/`GraphModel`; zero imports of `internal/schema`, `internal/normalizer`, or `internal/service`; raw Cypher remains confined to `internal/graph/neo4j.go` while `PGMemoryGraph.Query` returns `ErrCypherUnsupportedInPGMemory`. |
| **II. Interface-First & Explicit DI** | PASS | All consumers continue depending on `graph.GraphDB` interface; `NewPGMemoryGraph(ctx, pool, maxActiveDBs)` injects `*pgxpool.Pool` explicitly in `cmd/server/main.go`; no globals or `init()`. |
| **III. Schema-Driven Zero-Code Extension** | PASS | `byLabel` indexes all labels in `assembler.Node.Labels` dynamically without hardcoding any entity type names. |
| **IV. Test-First Development (TDD)** | PASS | Strict RED → GREEN → REFACTOR per task; `-race` mandatory; coverage gate `≥ 85%` on `internal/graph/pg_memory.go` (exceeds general 80% minimum). |
| **V. Concurrent Safety via GraphLock & Non-Blocking Reliability** | PASS | `PGMemoryGraph` internally protects its DB map & adjacency structures with `sync.RWMutex` + `defer Unlock()/RUnlock()` in addition to external `GraphLock`; defensive cloning eliminates shared-map races. |
| **VI. Error Handling, API Envelope & Storage Consistency** | PASS | `fmt.Errorf("...: %w", err)` lowercase without trailing period; sentinel `ErrCypherUnsupportedInPGMemory`; paired reversible `000021.{up,down}.sql`; `$1,$2` parameterized SQL; `TIMESTAMPTZ(3)`; `JSONB NOT NULL DEFAULT '{}'::jsonb`; `ON CONFLICT ... DO UPDATE` with `jsonb \|\|`. |
| **VII. Security, Secret Hygiene & Open-Source License Compliance** | PASS | Zero new dependencies (zero GPL/AGPL); all SQL/Cypher queries strictly parameterized (`$1` / `$param`); no secrets logged. |

**Post-Design Gate Re-check**: PASS — Zero constitution violations.

## Project Structure

### Documentation (this feature)

```text
specs/003-p2-spec05-pg-memory-graph/
├── plan.md                        # This implementation plan
├── research.md                    # Phase 0 architecture & edge-case decisions
├── data-model.md                  # Phase 1 PostgreSQL & in-memory data models
├── quickstart.md                  # Phase 1 runnable validation & test commands
├── contracts/
│   └── graphdb-contract.md        # Phase 1 frozen Go, SQL, Config & Startup contracts
├── checklists/
│   └── requirements.md            # Spec quality checklist
└── tasks.md                       # Phase 2 output (/speckit-tasks)
```

### Source Code (repository root)

Mapping directly to `P2_spec_05 §2` deliverables:

```text
internal/
├── repository/
│   └── migrations/
│       ├── 000021_pg_memory_graph.up.sql          # [NEW] graph_nodes, graph_relations, snapshots ALTER
│       └── 000021_pg_memory_graph.down.sql        # [NEW] reversible DROP TABLE / DROP COLUMN
├── graph/
│   ├── interface.go                               # [MOD] 5 typed GraphDB methods, Direction*, NeighborEdge, GraphDiff, ErrCypherUnsupportedInPGMemory
│   ├── pg_memory.go                               # [NEW] PGMemoryGraph driver (PG17 tx-first + RWMutex adjacency + LRU + DiffDBs)
│   ├── pg_memory_test.go                          # [NEW] Unit, benchmark/perf, concurrency -race tests (≥85% coverage)
│   ├── pg_memory_integration_test.go              # [NEW] PG17 testcontainers persistence & 000021 up/down test (-tags=integration)
│   ├── neo4j.go                                   # [MOD] Implement 5 typed methods on neo4jClient (stripping _db)
│   ├── neo4j_test.go                              # [MOD] Unit tests for Neo4j 5 typed methods
│   ├── interface_test.go                          # [MOD] Update stubGraphDB & method-count test (13 → 18)
│   └── logical_db_test.go                         # [MOD] Update mockLogicalDB with 5 new methods
├── snapshot/
│   └── mock_graphdb_test.go                       # [MOD] Update mockGraphDB with 5 new methods
├── service/
│   └── testhelper_test.go                         # [MOD] Update mockGraphDB with 5 new methods
├── engine/
│   └── engine_test.go                             # [MOD] Update mockEngineGraphDB with 5 new methods
└── config/
    ├── config.go                                  # [MOD] Add GraphConfig (driver default "pg_memory") + GRAPH_DRIVER env override
    └── config_test.go                             # [MOD] Unit tests for graph.driver default, YAML, and GRAPH_DRIVER env override

configs/
└── config.yaml                                    # [MOD] Add graph.driver: "pg_memory"

cmd/
└── server/
    └── main.go                                    # [MOD] Move signal.NotifyContext + pgPool + RunMigrations before GraphDB; driver switch + fail-fast

# Docs synced in Step 7 (per P2_spec_05 §7):
AGENTS.md                                          # [MOD] Verify/update dual-driver graph note
CLAUDE.md                                          # [MOD] Verify/update dual-driver graph note
changelog/v5/spec/README.md                        # [MOD] Check [x] for V1-2A
```

**Structure Decision**: All changes fit directly into the existing Go package hierarchy under `internal/` and `cmd/server/` with zero new packages and zero new third-party dependencies, matching `P2_spec_05 §2` 1:1.

## Complexity Tracking

No constitution violations — section intentionally empty.
