# Network Digital Twin (ArgusNet) Constitution

## Core Principles

### I. Layered IR Pipeline Integrity
The system follows a strict layered intermediate representation (IR) pipeline: `Connector → Normalizer → GraphAssembler → GraphDB`. Each layer owns exactly one transformation and communicates only through explicit contracts (`connector.Resource`, `normalizer.NormalizedResource`, `assembler.GraphModel`). No layer may bypass its boundaries or read data it does not own.

**Enforcement**:
- Connector outputs `Resource` only — no field mapping, no schema validation
- Normalizer reads `EntityType` schema — outputs `NormalizedResource` only, no relation derivation
- GraphAssembler reads `EntityType.relationFields` + `RelationType` — outputs `GraphModel` only, no DB access
- GraphDB receives `GraphModel` and typed query parameters only — no schema awareness, no business logic
- Business/Service/Engine/Handler layers must invoke typed `GraphDB` methods (`GetNodeByURI`, `ListNodes`, `GetNeighbors`, `GetFullGraph`, `DiffDBs`, etc.); raw Cypher (`MATCH (`) is restricted exclusively to `internal/graph/neo4j.go` (v5 zero-Cypher business layer target)

### II. Interface-First Design & Explicit Dependency Injection
All cross-module dependencies must be defined through Go interfaces — never concrete types. Consumers depend on narrow interfaces; providers implement them. All dependencies are wired explicitly via `NewXxx(...)` constructors in `cmd/server/main.go`.

**Enforcement**:
- Service/Engine/Handler layers depend on interfaces (`graph.GraphDB`, `repository.*Repository`, `connector.Connector`, `events.EventPublisher/EventConsumer`, `bastion.DeviceLocator`), never concrete DB/driver structs
- HTTP Handlers receive dependencies via `api.HandlerDeps` and contain zero business logic
- MCP tools extend `NewNetworkTwinServer(..., opts ...MCPOption)` via functional options to preserve backward compatibility
- No global mutable state and no `init()` functions

### III. Schema-Driven Zero-Code Extension
New network and business entities/relations must be addable via YAML files in `ontology/` alone whenever possible — no normalizer/assembler Go changes required. The Schema Registry auto-loads all YAML definitions at startup (supporting `Extends` inheritance and multi-label resolution).

**Enforcement**:
- New entity: add YAML file to `ontology/` → Schema Registry auto-registers
- New relation: declare `relationFields` in entity YAML + add to `ontology/relations.yaml`
- Entity URIs are immutable and derived strictly from `identity.stableKeys` + `uriTemplate` (never mutable attributes like hostname/IP)
- Validation: `EntityType` schema drives `internal/schema/validator.go`; malformed schema fails fast at startup

### IV. Test-First Development (NON-NEGOTIABLE)
TDD is mandatory for all feature work: write tests first (`RED`), implement minimal code to pass (`GREEN`), then refactor under test protection (`REFACTOR`). Minimum 80% line coverage is required for new/modified core packages (or higher when specified by a PR Spec `§9`, e.g., ≥85% for `pg_memory.go` or ≥95% for critical sync/snapshot paths).

**Enforcement**:
- In Spec-Kit workflows, user approval at the `tasks.md` checkpoint covers the TDD test plan for the feature; implementation proceeds task-by-task via `RED → GREEN → REFACTOR`
- All Go tests must pass under `-race` (`go test -race ./...`)
- Anti-cheating: never delete assertions, weaken coverage thresholds, silence linters without justification, or abuse `t.Skip` (only allowed for external Docker/PG/Neo4j integration tests when infrastructure is unavailable)

### V. Concurrent Safety via GraphLock & Non-Blocking Reliability
All graph write operations (`FullSync`, `IncrementalSync`, `Restore`) are mutually exclusive through a shared `GraphLock` (`sync.RWMutex`). Read operations use shared read locks (`RLock`). No lock may be acquired without `defer` release.

**Enforcement**:
- Write ops: `lock.Lock()` + `defer lock.Unlock()` at entry
- Read ops: `lock.RLock()` + `defer lock.RUnlock()`
- Two-layer EventBus (`channel` or `kafka` mode with automatic fallback to `channel`): ingestion endpoints publish non-blockingly and return `202 Accepted` (or `503` when channel full); single consumer serializes writes
- Global HTTP circuit breaker (`SharedCB`) must not be tripped by single external device/target 5xx failures (handlers set `c.Set("skip_global_cb", true)` before returning external upstream errors)

### VI. Error Handling, API Envelope & Storage Consistency
Every error must be handled explicitly — never silently swallowed. All REST APIs share one response envelope and 6-digit error code taxonomy. Storage layers maintain strict isolation and reversible migrations.

**Enforcement**:
- Errors wrapped with `fmt.Errorf("...: %w", err)` carrying operation context; lowercase, no trailing period; sentinel errors branched with `errors.Is` / `errors.As`
- HTTP responses strictly use `internal/api/response` (`response.OK`, `response.Created`, `response.Fail`) with `{"code": <ErrorCode>, "message": "...", "data": ...}` and 6-digit `HHHMMX` error codes (`MM=00`~`08`)
- Dual-driver GraphDB (`pg_memory` default in v5+, `neo4j` optional compatibility): logical DB isolation via `db_name` / `$_db` injected by driver layer only; `Upsert` merges properties incrementally (`jsonb ||` / `SET +=`)
- PostgreSQL 17 (`jackc/pgx/v5` + `golang-migrate/migrate/v4`): paired reversible `0000NN_<name>.{up,down}.sql`, parameterized `$1, $2` queries, `ON CONFLICT` idempotent upserts, `TIMESTAMPTZ(3)`, and `JSONB NOT NULL DEFAULT '{}'::jsonb` or `'[]'::jsonb` (never `null` on API output)

### VII. Security, Secret Hygiene & Open-Source License Compliance
Credentials, device access, and external protocol boundaries must be fail-closed and auditable. Open-source license hygiene is non-negotiable.

**Enforcement**:
- Stored credentials (SSH passwords, private keys, tokens) encrypted at rest with AES-256-GCM; Go structs mark secret fields `json:"-"` and expose only `has_secret: bool`; zero plaintext secrets in API responses or `log/slog` logs
- All `/api/v1/*` and `/mcp/*path` endpoints guarded by `middleware.Auth` (JWT / static API Key); explicit allowlist only for `/health`, `/metrics`, `/swagger/*`, `/api/v1/auth/{config,login-url,login,callback,dev-login}`, and WebSSH WS upgrade (validated via single-use 30s Ticket)
- AI read-only SSH connection pool (`1+8` per-device bounded serial queue, strict whitelist, dirty-shell immediate close) must remain 100% physically isolated from interactive human WebSSH sessions
- Cypher/SQL parameters always bound (`$param` / `$1`), never string-concatenated
- **Zero GPL / AGPL code or dependencies** in both Go (`go.mod`) and Frontend (`web/package.json`) — only permissive licenses (MIT, BSD, Apache-2.0, ISC) are allowed

---

## Code Quality Standards

### Naming & Style (Effective Go)
- Package names: lowercase single words matching directory (`normalizer`, `bastion`, not `norm_engine`)
- Interfaces: verb+er for single-method (`Reader`), noun for multi-method (`GraphDB`, `BastionRepository`)
- Exported symbols: MixedCaps, uppercase start; receivers 1–2 char type abbreviation (`a *GraphAssembler`, not `self`)
- Formatting & Lint: `gofmt -l .` zero output, `go vet ./...` zero warnings, `golangci-lint run --timeout=5m` clean (`.golangci.yml` targeting Go 1.26)

### File Organization
- Target ≤ 400 lines per file, 800 hard max — extract cohesive sub-modules beyond this
- Feature/domain-based packages under `internal/` (`schema`, `connector`, `normalizer`, `assembler`, `graph`, `snapshot`, `engine`, `events`, `alert`, `provider`, `repository`, `sop`, `user`, `service`, `mcp`, `api`, `observability`, `webfs`, and v5 `bastion`)
- Frontend under `web/` (React 19 + TypeScript 6 + Vite 8 + Ant Design 6 + Cytoscape + Three.js + Zustand + oxlint), embedded into Go binary via `internal/webfs/` (`//go:embed all:dist`)

### Structured Logging & Observability
- Use `log/slog` exclusively — no `fmt.Println` or `log.Printf` in production code
- Levels: `Debug` (per-item trace), `Info` (lifecycle & business milestones), `Warn` (recoverable skip/degrade), `Error` (non-recoverable failure)
- Log identifiers and counts only — never dump full payloads or credentials
- Metrics exposed at `/metrics` (Prometheus) and distributed tracing via OpenTelemetry (`OTelEndpoint`, Noop when unset)

---

## Testing Standards

### Test Types
1. **Unit Tests**: Colocated `*_test.go` files using table-driven tests and interface mocks (`PGMemoryGraph` with `pool=nil`, `Mem*Repository`, `MockConnector`, `httptest`)
2. **Integration Tests** (`-tags=integration`): PostgreSQL 17 / Kafka / Neo4j via `testcontainers-go` and migration `up`/`down` reversibility checks
3. **E2E Tests** (`-tags=e2e`): `./test/e2e/...` covering sync, snapshot, MCP, and API workflows
4. **Frontend Checks** (when `web/` changes): `cd web && npm run lint && npm run build`

### Coverage & Build Gates
- Minimum 80% coverage across new/modified core packages; critical paths (sync, snapshot, schema, `pg_memory.go`) ≥ 85%–95% per Spec `§9`
- Note on `internal/webfs`: `internal/webfs/webfs.go` embeds `all:dist`; full `go build ./...` / `go test -race ./...` requires `internal/webfs/dist` to be present (populated from `web/dist` during Docker/release builds)
- Golden files stored in `testdata/golden/`, updated explicitly with `UPDATE_GOLDEN=true go test ./...`

---

## API & MCP Interface Consistency

### HTTP REST API Contract (`internal/api/response`)
All REST endpoints under `/api/v1/*` return the unified JSON envelope:
- **Success**: `{"code": 0, "message": "success", "data": <payload>}` (`response.OK` / `response.Created`)
- **Paginated**: `{"code": 0, "message": "success", "data": <items>, "total": <N>}` (`response.PageResponse`)
- **Error**: `{"code": <HHHMMX>, "message": "<human-readable>"}` (`response.Fail`)
- **Streaming / Binary Exceptions**: SSE (`GET /api/v1/rca/analyze/stream`), WebSocket (`GET /api/v1/webssh/:device_uid`), Batfish ZIP download (`GET /api/v1/snapshot/:name/batfish-export`), and `.cast` playback stream (`GET /api/v1/bastion/audits/:id/cast`)

**6-Digit Error Code Modules (`HHHMMX`)**:
- `MM=00` Common | `MM=01` Sync | `MM=02` Snapshot | `MM=03` Topology | `MM=04` Device | `MM=05` Monitor
- v5 Extensions: `MM=06` Bastion / WebSSH / Manual CMDB | `MM=07` Graph / VPN / BizService / Influx | `MM=08` Alert Governance / IncidentHandler / Outbox / Self-Monitor

### MCP Tool Interface Contract
MCP tools are exposed via Streamable HTTP (`/mcp/*path`, unified on port 8080, guarded by `middleware.Auth` from v5) and stdio (`cmd/mcp-client`):
- **Tool naming**: `snake_case` verbs (`query_topology`, `evaluate_blast_radius`, `query_snapshot`, `sync_data`, `restore_snapshot`, `query_monitor`, `query_device_info`, `query_topology_live`, plus v5 tools such as `run_huawei_readonly_cli`, etc.)
- **Dual Registration**: Every new MCP tool must be registered in **both** `internal/mcp/registry.go` (`internal/mcp/tools.go`) and the UI metadata catalog in `internal/api/handlers/mcp.go`
- **Read-only vs Write**: Read-only tools have zero side effects and are safe to retry; write tools are explicitly marked and audited

---

## Performance & Storage Strategy

| Operation | Target | Strategy |
|-----------|--------|----------|
| Single node lookup (`GetNodeByURI`) | < 1ms (`pg_memory`) / < 10ms (`neo4j`) | In-memory map index / Neo4j `(_db, uri)` composite index |
| FullSync (1000 nodes) | < 30s | PG17 single-tx batch `CopyFrom`/batch insert + memory swap / Neo4j `UNWIND` (500/batch) |
| IncrementalSync (`Upsert`) | < 500ms | PG17 `ON CONFLICT DO UPDATE` (`jsonb \|\|`) + in-memory update / Neo4j `MERGE` + `SET +=` |
| Snapshot Diff (`DiffDBs`) | < 5ms (`pg_memory`, 1000 nodes) | O(N) in-memory map diff across nodes & relations (property-level) |
| Blast Radius (`ImpactEngine`) | < 10ms (1000 nodes) | Single `GetFullGraph` + pure Go in-memory BFS & redundancy traversal |
| Webhook ingest | < 10ms | Non-blocking EventBus publish → `202 Accepted` (buffer 100, `503` when full) |

- **Storage Defaults**: PostgreSQL 17 is the primary metadata, audit, alert/RCA, config, user, and (from v5 `spec_05`) graph persistence store (`graph.driver: pg_memory` default, `neo4j` optional profile in Docker Compose).
- **Logical DB Eviction**: LRU eviction at `snapshot.max_active` (default 5); YAML/Gzip snapshot archives preserved independently of active logical DB eviction.

---

## Governance

This constitution supersedes ad-hoc practices for the Network Digital Twin (ArgusNet) platform. All PR Specs, implementation plans, code reviews, and CI checks must verify compliance with these principles.

**Amendment Process**:
1. Document proposed change with rationale and migration impact
2. Update `.specify/memory/constitution.md`, `AGENTS.md`, and `CLAUDE.md` simultaneously to keep single-source alignment
3. Bump semantic version (`MAJOR.MINOR.PATCH`) and record amendment summary below

**Amendment History**:
- **v2.0.0 (2026-12-10)**: Aligned constitution with `main` (Go 1.26.1, Gin REST API `HHHMMX` envelope, PostgreSQL 17 + `golang-migrate`, 8+ Streamable HTTP MCP tools, Alert/RCA/SOP/Provider/Auth/Batfish, React 19 `web/` + `internal/webfs`) and v5 evolution (`PGMemoryGraph`/Neo4j dual driver on typed `GraphDB`, zero raw Cypher in business code, Bastion AES-256-GCM + isolated WebSSH, `MM=06/07/08` error codes, zero GPL/AGPL compliance). Replaced outdated MVP-only Neo4j-mandated and `{success: bool}` HTTP envelope clauses.
- **v1.0.0 (2026-06-15)**: Initial MVP constitution.

**Version**: 2.0.0 | **Ratified**: 2026-06-15 | **Last Amended**: 2026-12-10
