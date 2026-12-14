# Tasks: 图引擎去 Cypher 收尾 — AnalysisService 与 ImpactEngine 强类型重构及无 Neo4j 启动验收

**Input**: Design documents from `/specs/005-p2-spec07-analysis-impact-typed/`  
**Prerequisites**: [plan.md](./plan.md), [spec.md](./spec.md), [research.md](./research.md), [data-model.md](./data-model.md), [contracts/analysis-impact-contract.md](./contracts/analysis-impact-contract.md)  
**Source PR Spec**: [P2_spec_07_migrate_analysis_and_impact_engine.md](../../changelog/v5/spec/v1/P2_spec_07_migrate_analysis_and_impact_engine.md) (`V1-2C`)

**Tests**: 本 PR 严格遵循 TDD（红→绿→重构），每个 User Story 均先编写/更新基于内存模式 `PGMemoryGraph` 的单测，再重构生产代码使其转绿。

---

## Phase 1: Setup & Test Helper Alignment

**Purpose**: 确保 `internal/service` 公共测试桩支持强类型 `GraphDB` 错误注入，不破坏同包其他单测。

- [X] T001 检查并按需扩展 `internal/service/testhelper_test.go` 中的 `mockGraphDB`，为 `ListNodes` 与 `GetNeighbors` 增加错误返回（复接 `queryErr` 或独立字段 `listNodesErr`/`getNeighborsErr`），保持 `SyncService` 等既有测试零破坏

---

## Phase 2: User Story 1 — `AnalysisService.QueryTopologyPaged` 强类型重构 (Priority: P1) 🎯 MVP

**Goal**: 彻底消除 `internal/service/analysis_service.go` 中的 Cypher 拼接，改用 `ListNodes` + `GetNeighbors(DirectionOut)` 实现节点级精确分页与出边属性注入。

**Independent Test**: `go test -race -cover -run 'TestAnalysisService|TestNewAnalysisService' ./internal/service/...`

### Tests for User Story 1 (TDD RED → GREEN)

- [X] T002 [US1] 更新 `internal/service/analysis_service_test.go`（对应原 Spec T1）：
  - 使用无 PG 池内存模式 `graph.NewPGMemoryGraph(nil, nil)` 构造多节点/多出边（含单目标边、多目标边、重复边、无属性节点）拓扑图；
  - 覆盖默认参数（`label=""` → `"Device"`、`limit<=0` → `100`、`offset<0` → `0`）、节点级精准分页与按 URI 升序（如 `offset=1, limit=2`）、`uri` 与 `_labels` 显式注入、单边 `string` 与多边去重 `[]string` 聚合、返回属性浅拷贝不污染内存图、非法 Label 拦截、`ListNodes`/`GetNeighbors` 错误包装、`EvaluateBlastRadius` 编排（含空 URI 报错与真实 `PGMemoryGraph` 正常调用）。

### Implementation for User Story 1

- [X] T003 [US1] 重构 `internal/service/analysis_service.go`（对应原 Spec T2）：
  - 移除 `QueryTopologyPaged` 中全部 Cypher 拼接、`s.graph.Query` 调用及不再使用的 `topologyNodeCollector` 类型；
  - 保持 `EnsureLoaded`、`s.lock.RLock()`、`isValidLabel` 与参数归一化语义；
  - 调用 `s.graph.ListNodes(ctx, dbName, label, offset, limit)` 获取页内节点；
  - 对每个节点执行 `maps.Clone(node.Props)`（nil 时新建 map），显式注入 `props["uri"] = node.URI` 与 `props["_labels"] = slices.Clone(node.Labels)`；
  - 调用 `s.graph.GetNeighbors(ctx, dbName, node.URI, nil, graph.DirectionOut)` 按 `RelType` 去重聚合出向 `Peer.URI`（单目标 `string`，多目标 `[]string`）。

**Checkpoint**: `AnalysisService` 零 Cypher，`internal/service` 全量测试通过（含 `-race`）。

---

## Phase 3: User Story 2 — `ImpactEngine` 单次 `GetFullGraph` 纯内存图重构 (Priority: P1) 🎯 MVP

**Goal**: 彻底消除 `internal/engine/impact.go` 全部 10 处 `e.gdb.Query` / 12 处 `MATCH`，改为单次 `GetFullGraph` + Go 内存索引算法，兼容 PG17 JSONB 类型漂移，实现 1,000 节点 `< 10ms`。

**Independent Test**: `go test -race -cover ./internal/engine/...`

### Tests for User Story 2 (TDD RED → GREEN)

- [X] T004 [US2] 重写/补充 `internal/engine/engine_test.go`（对应原 Spec T3）：
  - 使用无 PG 池内存模式 `graph.NewPGMemoryGraph(nil, nil)` 构造覆盖 `Device`/`Interface`/`Link`/`ISIS`/`BGP`/`Tunnel`/`SegmentList`/`VPN`/`Network_Slice` 的全层测试图；
  - 显式包含 PG17 JSONB 反序列化类型回归用例：`path_count: float64(2)`、`SegmentList.hops: []any{"device:Core-R01", "device:Peer-R02"}` 与 `[]string`；
  - 覆盖完整影响面分层校验（`PhysicalImpact`、`ProtocolImpact`、`ServiceImpact`、`InterruptedSlices` vs `DegradedSlices`、`Tunnel_Service` 回退、`RiskScore`、`BlastRadiusLevel`、`Summary`、`SuggestedActions`）；
  - 覆盖两种 SPOF 判定路径（无向 `CONNECTS_TO` 边剩余 `<= 1` 与 `Link` 桥接 `total - failed <= 1`）及多链路不误报；
  - 覆盖 `ErrNodeNotFound`、空 URI、无 DB、Context 取消、`GetFullGraph` 错误传播、边界深度截断（`depth<=0 -> 3`, `depth>5 -> 5`）；
  - 新增 1,000 节点图性能测试，断言单次 `AnalyzeWithDB` 耗时 `< 10ms`（并同时提供 `BenchmarkImpactEngine_Analyze1000Nodes`）。

### Implementation for User Story 2

- [X] T005 [US2] 重构 `internal/engine/impact.go`（对应原 Spec T4）：
  - 新增私有结构体 `impactGraphIndex` 与构造函数 `buildImpactIndex(g *assembler.GraphModel) *impactGraphIndex`（单次 O(V+E) 构建 `nodeByURI`、`outRels`、`inRels`、`interfaces`/`ifacesBySerial`、`linksByEndpoint`、`devicesByAlias`、`tunnels`、`segLists`、`slices`）；
  - 新增 `propInt`（兼容 `int`/`int64`/`float64`）、`propStringSlice`（兼容 `[]string`/`[]any`）、`propString`、`hasLabel` 辅助函数；
  - `AnalyzeWithDB` 入口执行单次 `fullGraph, err := e.gdb.GetFullGraph(ctx, dbName)` 后构建 `idx`；
  - 重构 `queryNodeInfo`、`traverseTopologyBFS`（无向图边 BFS + `Interface`/`Link` 拓扑桥接 BFS）、`traverseTransportAndServices`（`Tunnel` + `SegmentList.hops` → `TUNNEL_FOR` → `VPN`）、`evaluateSliceRedundancy`（`Network_Slice` + `Tunnel_Service` 回退）、`evaluateSPOFRisks`（无向 `CONNECTS_TO` + `Link` 桥接计数）全部基于 `idx` 内存计算，彻底清零 10 处 `e.gdb.Query` / 12 处 `MATCH`；
  - 控制单文件行数 ≤ 800 行（目标 ≤ 650 行）。

**Checkpoint**: `ImpactEngine` 零 Cypher，`internal/engine` 全量测试通过且 1,000 节点 `< 10ms`。

---

## Phase 4: User Story 3 — 容器编排去 Neo4j 默认依赖与文档同步 (Priority: P2)

**Goal**: 默认编排不启动 Neo4j，业务层 Cypher 清零，项目文档与看板同步。

- [X] T006 [P] [US3] 更新 `deploy/docker-compose.yml`（对应原 Spec T5）：
  - 在 `services.neo4j` 下添加 `profiles: ["neo4j"]`；
  - 从 `services.app.depends_on` 移除 `neo4j` 条目；
  - 在 `services.app.environment` 注入 `GRAPH_DRIVER: "pg_memory"`。
- [X] T007 [P] [US3] 同步文档（对应原 Spec §7）：
  - 更新 `AGENTS.md` 与 `CLAUDE.md`（保持逐字节一致），在构建/测试与部署说明中明确“本地开发与默认部署仅依赖 PostgreSQL 17，无需启动 Neo4j（Neo4j 位于 `profiles: ["neo4j"]` 可选组）”；
  - 更新 `changelog/v5/spec/README.md`，将 `V1-2C`（篇号 07）状态从 `[ ]` 更新为 `[x]`。

---

## Phase 5: Polish, Convergence & Full Acceptance Gates

**Purpose**: 运行 `/speckit-converge` 核查与 `P2_spec_07 §9` 全部自动化验收门禁。

- [X] T008 运行全仓零业务 Cypher 静态门禁：`grep -rnE 'MATCH[[:space:]]|gdb\.Query\(|\.graph\.Query\(' internal/ --exclude='*_test.go'` 确认仅命中 `internal/graph/neo4j.go`
- [X] T009 运行全量静态检查与竞态测试：`gofmt -l .`、`go vet`、`go build`、`go test -race -cover`（验证 `internal/engine` 与 `internal/service` 覆盖率 ≥ 基线且新增/修改代码 ≥ 80%）、`golangci-lint run --new-from-rev=main --timeout=5m`、`diff -q AGENTS.md CLAUDE.md`、`git diff go.mod go.sum`
- [X] T010 输出 Spec 级验收报告（明确标注因冷克隆缺 `internal/webfs/dist` 与本地无 Docker daemon 需留待 CI/实机补验的无 Neo4j 容器端到端启动项）

---

## Dependencies & Execution Order

- **Phase 1 (T001)** → **Phase 2 (T002 → T003)** → **Phase 3 (T004 → T005)** → **Phase 4 (T006, T007 并行)** → **Phase 5 (T008 → T009 → T010)**
- T002 与 T004 严格先于对应实现 T003 与 T005（TDD 红→绿）。
- T006、T007 无代码耦合，可在 Phase 3 完成后并行实施。
