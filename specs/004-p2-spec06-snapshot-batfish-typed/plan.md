# Implementation Plan: Migrate SnapshotManager & Batfish Exporter from Raw Cypher to Typed GraphDB (P2_spec_06 / PR V1-2B)

**Branch**: `004-p2-spec06-snapshot-batfish-typed` | **Date**: 2026-12-14 | **Spec**: [spec.md](./spec.md)

**Input**: Feature specification from `/specs/004-p2-spec06-snapshot-batfish-typed/spec.md` and frozen PR Spec [P2_spec_06_migrate_snapshot_and_batfish_from_cypher.md](../../changelog/v5/spec/v1/P2_spec_06_migrate_snapshot_and_batfish_from_cypher.md).

## Summary

Eliminate 100% of raw Cypher (`MATCH ` / `.Query(`) from `internal/snapshot/manager.go`, `internal/api/handlers/batfish_export.go`, and `internal/api/handlers/batfish_topology.go`, migrating them to the typed `GraphDB` interface (`GetFullGraph`, `DiffDBs`, `ListNodes`) introduced in `P2_spec_05`. Persist Gzip-compressed JSON `assembler.GraphModel` archives and SHA-256 `graph_hash` in existing `snapshots.{graph_hash,compressed_graph_blob}` columns (while prohibiting `SELECT compressed_graph_blob` in `pgSnapshotRepo.List()`), prioritize blob restoration in `EnsureLoaded` with YAML fallback, make `UpdateDescription` tolerate absent YAML files, and verify Golden-equivalent Batfish ZIP output under `PGMemoryGraph`.

## Technical Context

**Language/Version**: Go 1.26.1 (module `gitlab.com/pml/network-digital-twin`, `CGO_ENABLED=0` static compilation)

**Primary Dependencies**: Existing dependencies only (`github.com/gin-gonic/gin`, `github.com/jackc/pgx/v5`, `gopkg.in/yaml.v3`, stdlib `compress/gzip`, `crypto/sha256`, `encoding/json`, `archive/zip`). Zero new third-party dependencies (zero GPL/AGPL compliance).

**Storage**: Existing PostgreSQL 17 `snapshots` table (using `graph_hash` and `compressed_graph_blob` columns added by `000021_pg_memory_graph.up.sql`) + `GraphDB` dual driver (`PGMemoryGraph` / `Neo4jClient`) + optional local YAML directory (`snapDir`).

**Testing**: Go table-driven unit tests (`go test -race -cover`), pure-memory `PGMemoryGraph` (`pool=nil`), `NewMemSnapshotRepository()`, `NewMemDeviceConfigRepository()`, `httptest.NewRecorder()` for `BatfishExportHandler`, Golden ZIP equivalence verification across all 3 Layer-1 fallback tiers.

**Target Platform**: Linux/macOS server binary (`cmd/server`).

**Project Type**: Backend Go service refactor (`internal/repository`, `internal/snapshot`, `internal/api/handlers`).

**Performance Goals**:
- `SnapshotManager.Diff`: O(N) in-memory diff via `GraphDB.DiffDBs` (>50x faster than 6 nested Cypher queries).
- `SnapshotRepository.List`: zero `BYTEA` blob loading.
- `BatfishExportHandler.queryLayer1Topology`: single `GetFullGraph` call instead of 3 Cypher round-trips.

**Constraints**:
- Zero raw Cypher (`grep -rnE 'MATCH[[:space:]]|\.graph\.Query\(|gdb\.Query\(' internal/snapshot/ internal/api/handlers/batfish_*.go --exclude='*_test.go'` → empty output).
- 100% backward compatibility on all exported method signatures, HTTP routes, response envelopes, and error codes.
- Coverage must not regress below baseline (`internal/snapshot ≥ 83.3%`, `internal/api/handlers ≥ 46.0%`, `internal/repository ≥ 28.0%`).
- Out of scope: `internal/service/analysis_service.go` and `internal/engine/impact.go` (deferred to `P2_spec_07`).

**Scale/Scope**: Single atomic PR (`V1-2B`), ~1.0 person-day, 4 deliverable groups in `P2_spec_06 §2`.

## Constitution Check

| Principle | Status | Verification |
|---|---|---|
| **I. Layered IR Pipeline Integrity** | PASS | Removes all Cypher from `internal/snapshot` and `internal/api/handlers/batfish_*.go`; consumers use typed `GraphDB` (`GetFullGraph`, `DiffDBs`, `ListNodes`) and `assembler.GraphModel` only. |
| **II. Interface-First & Explicit DI** | PASS | `batfishGraphQuerier` narrowed to `{ ListNodes; GetFullGraph }`; `SnapshotManager` continues depending on `graph.GraphDB` and `repository.SnapshotRepository`; no globals or `init()`. |
| **III. Schema-Driven Zero-Code Extension** | PASS | `BatfishExportHandler` and `SnapshotManager` operate on dynamic `Node.Labels` / `Node.Props` / `Relation.Type` / `Relation.Props`. |
| **IV. Test-First Development (TDD)** | PASS | RED → GREEN → REFACTOR per task; `-race` mandatory; coverage ≥ baseline (`83.3%` / `46.0%` / `28.0%`). |
| **V. Concurrent Safety via GraphLock & Non-Blocking Reliability** | PASS | `SnapshotManager.Create` keeps `RLock()`, `Restore`/`UpdateDescription` keep `Lock()`, `BatfishExportHandler` keeps `RLock()`. |
| **VI. Error Handling, API Envelope & Storage Consistency** | PASS | `%w` wrapped lowercase errors; `pgSnapshotRepo` parameterized `$1..$9`; `List()` never selects `compressed_graph_blob`; `file_path` stores `""` (not NULL) when YAML disabled; existing error codes preserved. |
| **VII. Security, Secret Hygiene & Open-Source License Compliance** | PASS | Zero new dependencies (zero GPL/AGPL); no secret logging; parameterized SQL only. |

**Post-Design Gate Re-check**: PASS — Zero violations.

## Project Structure

### Documentation (this feature)

```text
specs/004-p2-spec06-snapshot-batfish-typed/
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/
│   └── snapshot-batfish-contract.md
├── checklists/
│   └── requirements.md
└── tasks.md
```

### Source Code (repository root)

Mapping 1:1 to `P2_spec_06 §2`:

```text
internal/
├── repository/
│   ├── snapshot_repo.go                           # [MOD] Add GraphHash & CompressedGraphBlob to SnapshotRecord; Create/GetByName read/write them; List MUST NOT select compressed_graph_blob
│   ├── pg_mock_test.go                            # [MOD] Update pgSnapshotRepo mock tests + assert List SQL omits compressed_graph_blob
│   └── snapshot_repo_unit_test.go                 # [MOD] Add memSnapshotRepository blob/hash & List-no-blob tests
├── snapshot/
│   ├── manager.go                                 # [MOD] Replace Cypher with GetFullGraph & DiffDBs; unified Gzip+SHA256 archiving; blob-first EnsureLoaded; YAML-optional UpdateDescription
│   ├── archive_blob.go                            # [NEW, pkg-private] Gzip JSON encode/decode + SHA-256 hash helpers (keeps manager.go clean & modular)
│   ├── mock_graphdb_test.go                       # [MOD] Support configurable getFullGraphResult/err and diffDBsResult/err for existing unit tests
│   ├── manager_test.go                            # [MOD] Migrate Cypher mock tests to typed GraphDB / PGMemoryGraph + full lifecycle test (Create→Upsert→Diff→EnsureLoaded(blob)→UpdateDescription(no YAML)→Restore)
│   └── coverage_test.go                           # [MOD] Migrate remaining Cypher mock assertions to typed GraphDB
└── api/
    └── handlers/
        ├── batfish_export.go                      # [MOD] Upgrade batfishGraphQuerier to ListNodes+GetFullGraph; rewrite queryDevices using ListNodes(ctx, db, "Device", 0, 0)
        ├── batfish_topology.go                    # [MOD] Rewrite queryLayer1Topology using single GetFullGraph + 3-tier fallback (Link props → ENDPOINT 2-endpoint → CONNECTS_TO)
        ├── batfish_topology_test.go               # [MOD] Migrate stubGraphQuerier & tests to typed GraphDB / PGMemoryGraph
        └── batfish_export_test.go                 # [NEW] End-to-end Batfish ZIP export tests (PGMemoryGraph, configs/*.cfg, node.json, layer1_topology.json, Golden equivalence across all 3 tiers)

# Docs synced in Step 7 (per P2_spec_06 §7):
AGENTS.md                                          # [MOD] Add snapshot Gzip Blob persistence note
CLAUDE.md                                          # [MOD] Add snapshot Gzip Blob persistence note
changelog/v5/spec/README.md                        # [MOD] Check [x] for V1-2B
```

**Structure Decision**: Keeping `compressGraphModel` / `decompressGraphModel` in a small package-private `internal/snapshot/archive_blob.go` (~80 lines) avoids inflating `manager.go` (which will actually shrink from 1135 lines to ~800 lines after removing the 6 Cypher queries!). Zero new exported symbols beyond `SnapshotRecord.GraphHash` and `SnapshotRecord.CompressedGraphBlob` required by `§2/#1` and `§3`.

## Complexity Tracking

No constitution violations.
