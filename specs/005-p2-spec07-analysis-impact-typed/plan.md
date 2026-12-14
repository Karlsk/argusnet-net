# Implementation Plan: 图引擎去 Cypher 收尾 — AnalysisService 与 ImpactEngine 强类型重构及无 Neo4j 启动验收

**Branch**: `005-p2-spec07-analysis-impact-typed` | **Date**: 2026-12-14 | **Spec**: [spec.md](./spec.md)  
**Source PR Spec**: [P2_spec_07_migrate_analysis_and_impact_engine.md](../../changelog/v5/spec/v1/P2_spec_07_migrate_analysis_and_impact_engine.md) (`V1-2C`)

## Summary

将全仓最后 2 处业务层 Cypher 查询（`internal/service/analysis_service.go` 中的 `QueryTopologyPaged` 与 `internal/engine/impact.go` 中的 10 处 `e.gdb.Query` / 12 处 `MATCH`）彻底重构为基于 `graph.GraphDB` 强类型语义查询（`ListNodes`、`GetNeighbors`、`GetFullGraph`）的 Go 纯内存遍历算法，同步更新 `deploy/docker-compose.yml` 将 Neo4j 迁入 `profiles: ["neo4j"]` 并注入 `GRAPH_DRIVER: pg_memory`，完善基于内存模式 `PGMemoryGraph` 的等价性与 1,000 节点 `< 10ms` 性能单测，最终达成 Wave 1 全仓业务代码零 Cypher、无 Neo4j 启动验收里程碑。

## Technical Context

- **Language/Version**: Go 1.26.1（`CGO_ENABLED=0`）
- **Primary Dependencies**: 标准库（`context`、`errors`、`fmt`、`log/slog`、`maps`、`slices`、`strings`）+ 仓库内 `internal/graph`、`internal/assembler`、`internal/snapshot`、`internal/engine`。**零新增外部依赖**。
- **Storage**: 复用 `spec_05` 引入的 `graph.GraphDB` 双驱动（默认 `PGMemoryGraph`，兼容 `Neo4jClient`）；无新增或变更数据库迁移。
- **Testing**: `go test -race -cover`，使用无 PG 池内存模式 `graph.NewPGMemoryGraph(nil, nil)` 验证等价性、JSONB 类型兼容、SPOF、错误语义与 1,000 节点 `< 10ms` 性能基准。
- **Target Platform**: macOS / Linux 服务进程与 Docker Compose 编排环境。
- **Project Type**: 后端 Go 单体服务（内嵌前端）+ Docker Compose 部署清单。
- **Performance Goals**: 1,000 节点图单次 `ImpactEngine.AnalyzeWithDB` 耗时 `< 10ms`（纯内存索引 O(V+E)，消除原版 N+1 Cypher RPC）。
- **Constraints**:
  - 严格遵守 `AGENTS.md` / `CLAUDE.md` / `constitution.md` (`v2.0.0`)：业务层零原始 Cypher、显式依赖注入、单文件 ≤ 800 行、零 GPL/AGPL、零破坏性 API/MCP 契约变更。
  - 环境边界：本地冷克隆无 `internal/webfs/dist`（构建与全包测试使用排除 `webfs`/`api`/`cmd/server` 的包列表并明示）；本地无 Docker daemon（无 Neo4j 容器联调与 `docker compose up` 留作手工/CI 验收项）。

## Constitution Check

| 原则 | 门禁要求 | 符合性评估 |
|------|----------|-----------|
| I. 分层 IR 架构与单向依赖边界 | `Service → Engine / GraphDB`，`Engine` 只读且不依赖 Schema，`GraphDB` 强类型方法隔离驱动差异 | **PASS** — `AnalysisService` 与 `ImpactEngine` 仅消费 `GraphDB` 强类型方法，不反向依赖上层或驱动实现 |
| II. 本体驱动（YAML Schema） | 不硬编码绕过 Schema；不提前引入 `VPN_AC`/`BizService` | **PASS** — 仅重构已有标签查询语义，`VPN_AC`/`BizService` 严格留给 `spec_10`/`spec_11` |
| III. 双图驱动兼容与零业务 Cypher | 除 `internal/graph/neo4j.go` 外禁止任何 `MATCH ` 或 `.Query(` | **PASS** — 改造后静态 grep 门禁仅命中 `internal/graph/neo4j.go` |
| IV. 并发安全与锁纪律 | `AnalysisService` 保持 `EnsureLoaded` + `RLock`/`defer RUnlock`；不修改 `PGMemoryGraph` 内部 map | **PASS** — 节点属性使用 `maps.Clone` 浅拷贝，`Labels` 使用 `slices.Clone` |
| V. 安全、脱敏与零破坏契约 | 保留 `isValidLabel`、`ErrNodeNotFound` 及既有 REST/MCP 契约；无凭据暴露 | **PASS** — 零契约破坏 |
| VI. 质量、TDD 与开源协议合规 | TDD 先测后写、`-race`、`≥ 80%` 覆盖、`golangci-lint` 零新增告警、零 GPL/AGPL | **PASS** — 遵循全门禁 |

## Project Structure

### Documentation (this feature)

```text
specs/005-p2-spec07-analysis-impact-typed/
├── spec.md                              # 需求与验收规范
├── plan.md                              # 本实现规划
├── research.md                          # 等价语义对照与性能/边界研究
├── data-model.md                        # 内存图索引结构与数据转换规则
├── quickstart.md                        # 验证命令与手工验收步骤
├── contracts/
│   └── analysis-impact-contract.md      # 冻结接口、行为与错误契约
├── checklists/
│   └── requirements.md                  # 规范质量清单 (16/16)
└── tasks.md                             # TDD 粒度任务清单（Step 5 生成）
```

### Source Code (repository root)

```text
internal/
├── service/
│   ├── analysis_service.go              # [修改] QueryTopologyPaged 改用 ListNodes + GetNeighbors(DirectionOut)
│   ├── analysis_service_test.go         # [修改] PGMemoryGraph 节点分页/排序/属性注入/错误测试
│   └── testhelper_test.go               # [按需小改] mockGraphDB 支持 ListNodes/GetNeighbors 错误注入与记录
├── engine/
│   ├── impact.go                        # [修改] 单次 GetFullGraph + impactGraphIndex 纯内存遍历 + propInt/propStringSlice
│   └── engine_test.go                   # [修改] PGMemoryGraph 全层图/JSONB/SPOF/ErrNodeNotFound/1000节点<10ms基准
deploy/
└── docker-compose.yml                   # [修改] neo4j 移入 profiles: ["neo4j"]，移除 app.depends_on.neo4j，注入 GRAPH_DRIVER: pg_memory
AGENTS.md                                # [同步] 更新默认 PG17-only 本地开发/部署说明
CLAUDE.md                                # [同步] 与 AGENTS.md 保持逐字节一致
changelog/v5/spec/README.md              # [同步] V1-2C 勾选 [x]
```

**Structure Decision**: 严格落在既有包与交付物目录，不新增顶层包或导出符号，重构后 `internal/service/analysis_service.go` 约 310 行、`internal/engine/impact.go` 约 620 行，均远低于 800 行硬上限。

## Complexity Tracking

无宪法违例，无需额外复杂度豁免说明。
