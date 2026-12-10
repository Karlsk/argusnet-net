# spec 05 | 图引擎底座演进 — GraphDB 强类型接口升级与 PGMemoryGraph (PG17+内存图) 实现

- **状态**：`冻结待实施`
- **篇号顺序**：05（预估工时：`1.5 人天`）
- **对应 PR**：`V1-2A`（见 `changelog/v5/spec/README.md` §2.1，Wave 1 首篇）
- **上位契约**：`设计文档/网络运维基础平台/01_PG17与Go内存图替换Neo4j及四层VPN网业关联详细设计.md` §1；`P2_PRD` §3.2
- **前置依赖**：无（本篇为方案 A 全平台图引擎底座首篇）
- **下游消费者**：`P2_spec_06`、`P2_spec_07`、`P2_spec_02`、`P2_spec_09`、`P2_spec_10`、`P2_spec_11`、`P2_spec_20`

## 1. 背景与范围

现有 `main` 分支强依赖 JVM Neo4j 5 容器，增加了 1~2 人小团队的部署和内存维护负担。本篇在不引入 Cypher 解析器的前提下，为 `internal/graph/interface.go` 中的 `GraphDB` 增加 **5 个强类型语义查询方法**（`GetNodeByURI`、`ListNodes`、`GetNeighbors`、`GetFullGraph`、`DiffDBs`），创建 PG17 图持久化表（`000021`），并实现基于 **PostgreSQL 17 + Go `sync.RWMutex` 内存邻接表** 的 `PGMemoryGraph` 驱动（同时在 `neo4j.go` 补齐这 5 个方法保持向后兼容，支持通过配置 `graph.driver: pg_memory | neo4j` 一键切换，默认 `pg_memory`）。

本篇**不包含**改造上游 4 个业务调用方中的旧 Cypher 代码（留给 `spec_06` 与 `spec_07`）。

## 2. 本篇交付物表

| # | 交付物 | 落位 | 类型 |
|---|---|---|---|
| 1 | PG17 图节点/边/快照持久化迁移脚本 | `internal/repository/migrations/000021_pg_memory_graph.{up,down}.sql` | 新增 |
| 2 | `GraphDB` 接口扩展 5 个强类型语义方法及 `NeighborEdge`/`GraphDiff` 类型 | `internal/graph/interface.go` | 修改 |
| 3 | `PGMemoryGraph` 驱动实现（PG17 事务双写 + 内存邻接图 + 逻辑多 DB） | `internal/graph/pg_memory.go` | 新增 |
| 4 | `Neo4jClient` 补齐 5 个新接口方法（保证双驱动兼容） | `internal/graph/neo4j.go` | 修改 |
| 5 | 新增配置项 `graph.driver` (`pg_memory`/`neo4j`) 与 `GRAPH_DRIVER` env 覆盖、调整 `main.go` 启动顺序（`signal.NotifyContext`、`pgPool` 与 `RunMigrations` 前置至 `GraphDB` 之前） | `internal/config/config.go` + `configs/config.yaml` + `cmd/server/main.go` | 修改 |
| 6 | 同步补齐既有 5 个 `GraphDB` 测试 Mock 的新接口方法 | `internal/graph/interface_test.go` + `internal/graph/logical_db_test.go` + `internal/snapshot/mock_graphdb_test.go` + `internal/service/testhelper_test.go` + `internal/engine/engine_test.go` | 修改 |

## 3. 数据库设计

### 3.1 `graph_nodes`、`graph_relations` 与存量 `snapshots` 表扩展
- **迁移落位**：`internal/repository/migrations/000021_pg_memory_graph.up.sql` & `.down.sql`
- **`graph_nodes`**：`(db_name VARCHAR(64), uri VARCHAR(256))` 复合主键、`label VARCHAR(64)`、`labels TEXT[]`、`props_jsonb JSONB NOT NULL DEFAULT '{}'::jsonb`、`updated_at TIMESTAMPTZ(3)`；索引 `idx_graph_nodes_db_label` 与 `idx_graph_nodes_props_gin`；
- **`graph_relations`**：`(db_name, rel_type, from_uri, to_uri)` 复合主键、`props_jsonb JSONB NOT NULL DEFAULT '{}'::jsonb`、`updated_at TIMESTAMPTZ(3)`；索引 `idx_graph_rels_from`、`idx_graph_rels_to`；
- **复用存量 `snapshots` 表（`000001_init` 已建，不另建重复元数据表防双表割裂）**：
  - `ALTER TABLE snapshots ADD COLUMN IF NOT EXISTS graph_hash VARCHAR(64) NOT NULL DEFAULT ''`
  - `ALTER TABLE snapshots ADD COLUMN IF NOT EXISTS compressed_graph_blob BYTEA`
  - `.down.sql` 逆向删除 `graph_relations`、`graph_nodes` 并 `DROP COLUMN IF EXISTS` 上述 2 列。

## 4. 冻结契约

### 4.1 导出符号
- `graph.NewPGMemoryGraph(ctx context.Context, pool *pgxpool.Pool, maxActiveDBs int) (GraphDB, error)`
- `GraphDB` 新增 5 方法签名与核心结构冻结（防下游 `spec_06`/`07`/`09`/`11` 字段偏移）：

```go
const (
    DirectionOut  = "OUT"
    DirectionIn   = "IN"
    DirectionBoth = "BOTH"
)

type NeighborEdge struct {
    Direction string         `json:"direction"` // "OUT" | "IN"
    RelType   string         `json:"rel_type"`
    RelProps  map[string]any `json:"rel_props,omitempty"`
    Peer      assembler.Node `json:"peer"`
}

type FieldDiff struct {
    Old any
    New any
}

type NodeDiff struct {
    URI            string
    Label          string
    AddedFields    map[string]any
    RemovedFields  map[string]any
    ModifiedFields map[string]FieldDiff
}

type RelDiff struct {
    Type, From, To string
    AddedFields    map[string]any
    RemovedFields  map[string]any
    ModifiedFields map[string]FieldDiff
}

type GraphDiff struct {
    AddedNodes, RemovedNodes []assembler.Node
    ChangedNodes             []NodeDiff
    AddedRels, RemovedRels   []assembler.Relation
    ChangedRels              []RelDiff
}

// GraphDB 新增 5 方法语义约束：
// 1. GetNodeByURI(ctx, db, uri) (*assembler.Node, error)：未找到返回 (nil, nil)
// 2. ListNodes(ctx, db, label, offset, limit) ([]assembler.Node, int, error)：
//    按 URI 升序排序；limit <= 0 表示返回全量不截断（供 Batfish 导出等调用）
// 3. GetNeighbors(ctx, db, uri, relTypes, direction) ([]NeighborEdge, error)：
//    direction 取值 DirectionOut/DirectionIn/DirectionBoth（默认 DirectionBoth）
// 4. GetFullGraph(ctx, db) (*assembler.GraphModel, error)
// 5. DiffDBs(ctx, dbA, dbB) (*GraphDiff, error)
// 内存安全红线：上述只读方法返回的 Node.Props 与 Rel.Props 必须返回副本（maps.Clone），严禁暴露内部 map 引用引发 -race。
```

### 4.2 路由契约
- 本篇不新增 HTTP 路由；`graph.driver=pg_memory` 模式下 `cmd/server/main.go` 启动阶段跳过 Neo4j 建连（无 Neo4j 容器即可成功启动），既有静态 `GET /health` 保持 200 OK 兼容（可选在响应中附加 `graph_driver` 字段便于运维自检）。

### 4.3 错误语义
- `PGMemoryGraph.Query(...)`（遗留原始 Cypher 入口）返回明确哨兵错误 `ErrCypherUnsupportedInPGMemory`，倒逼 `spec_06`/`spec_07` 彻底清零 Cypher 耦合。

### 4.4 SQL 契约
- `BulkCreate` 使用 `pgx.CopyFrom` 或单事务批量 `INSERT`；`Upsert` 对节点使用 `ON CONFLICT (db_name, uri) DO UPDATE SET props_jsonb = graph_nodes.props_jsonb || EXCLUDED.props_jsonb, updated_at = CURRENT_TIMESTAMP(3)`，对关系使用 `ON CONFLICT (db_name, rel_type, from_uri, to_uri) DO UPDATE SET props_jsonb = graph_relations.props_jsonb || EXCLUDED.props_jsonb, updated_at = CURRENT_TIMESTAMP(3)`（空 `props` 序列化为 `'{}'::jsonb`），实现与 Neo4j `SET +=` 等价的属性增量合并。

## 5. 行为语义

- **启动初始化顺序与配置覆盖红线（`cmd/server/main.go` & `internal/config/config.go`）**：现有 `main.go` 先初始化 `GraphDB` 再初始化 `signal.NotifyContext` 与 `pgPool`，必须将 **`signal.NotifyContext` + `pgPool` 创建 + `repository.RunMigrations(pool)` 提前至 `GraphDB` 初始化之前**，确保 `000021` 迁移完成后再构造 `NewPGMemoryGraph(ctx, pgPool, ...)` 并预热 `default` 逻辑库；`graph.driver == "pg_memory"` 时若 `postgres.enabled == false`、`NewPGPool` 失败或 `RunMigrations` 失败均须 **fail-fast (`os.Exit(1)`)** 不可降级继续（仅单测可显式传 `pool=nil` 跑纯内存模式）；`config.go` 的 `applyEnvOverrides` 须显式支持 `GRAPH_DRIVER` 环境变量覆盖；
- **PG JSONB 数值归一化与只读副本隔离**：`DiffDBs` 对比属性键值时必须将 `int`/`int64`/`float64` 统一按数值比较（避免 PG JSONB 重载后整数变 `float64` 触发假 Diff）；`Neo4jClient` 实现的 5 个新方法返回属性前须剥离内部 `_db` 键；所有只读方法返回 `Props` 副本防并发 `-race`；
- **写事务强一致**：所有写操作（`BulkCreate`/`Upsert`/`DeleteByURIs`/`DeleteRelations`/`ClearDB`/`CloneDB`）先在 PG17 事务中提交成功，再更新内存图，防止数据库失败导致内存脏数据；
- **启动预热与逻辑 DB 隔离**：启动时从 PG17 加载 `default` 逻辑库进内存；查询其他快照逻辑 DB 时按需从 PG17 懒加载并受 `maxActiveDBs` LRU 管控；
- **纯内存 O(N) 属性级 Diff**：`DiffDBs` 直接对比两张内存 Map，输出精确的 `AddedNodes`、`RemovedNodes`、`ChangedNodes`（精确到属性键值变更）、`AddedRels`、`RemovedRels` 与 **`ChangedRels`（关系属性级变更）**，确保与 `snapshot.SnapshotDiff` 及 `mcp/tools.go` 100% 兼容；
- **多标签继承查询语义**：`assembler.Node.Labels` 含完整继承链（如 `["Resource", "Device"]`），`PGMemoryGraph` 内存倒排索引 `byLabel` 必须为节点 `Labels` 中的**所有标签**建索引，使 `ListNodes(ctx, db, label, offset, limit)` 语义严格等价于 Neo4j `MATCH (n:<label>)`（支持按父类 `Resource` 查询）。

## 6. 任务清单（TDD 粒度）

- [ ] T1: 编写 `000021_pg_memory_graph.{up,down}.sql`
- [ ] T2: 扩展 `internal/graph/interface.go`，补齐 `internal/graph/neo4j.go` 及 5 个既有测试 Mock 的新方法
- [ ] T3: 实现 `internal/graph/pg_memory.go`（支持纯内存模式 `pool=nil` 便于极速单测 + PG17 持久化模式；只读返回 `Props` 副本、`DiffDBs` 数值归一化）
- [ ] T4: 编写完整单测与 PG 集成测试，验证 `BulkCreate`/`Upsert` 属性合并/`CloneDB`/`DiffDBs`/`GetNeighbors`/`ListNodes(limit<=0)` 行为与 Neo4j 100% 等价
- [ ] T5: 更新 `config.go`（含 `GRAPH_DRIVER` env 覆盖）与 `cmd/server/main.go` 驱动工厂开关及启动顺序

## 7. 文档同步

- [ ] `AGENTS.md` & `CLAUDE.md`：更新图存储双驱动说明（默认 `pg_memory`，可选 `neo4j`）
- [ ] `changelog/v5/spec/README.md`：`V1-2A` 勾选 `[x]`

## 8. 测试清单

| 测试点 | 落位 | 关键断言 |
|---|---|---|
| `Upsert` 属性增量合并 (`jsonb \|\|`) | `internal/graph/pg_memory_test.go` | 未传入的旧属性完好保留，传入属性准确覆盖 |
| `DeleteByURIs` 级联清理关联出/入边 | `internal/graph/pg_memory_test.go` | 删除节点后 `outEdges` 与 `inEdges` 无残留悬空边 |
| `DiffDBs` 属性级变更检测与耗时 | `internal/graph/pg_memory_test.go` | 1000 节点图 Diff 准确且耗时 `< 5ms` |
| 并发读写竞态压测 (`-race`) | `internal/graph/pg_memory_test.go` | 50 协程并发读 + 定时写零竞态报警 |

## 9. 验收门

- [ ] `go build ./... && go test -race ./internal/graph/...` 全绿
- [ ] `000021` 迁移 up/down 可逆通过
- [ ] `internal/graph/pg_memory.go` 覆盖率 `≥ 85%`
- [ ] 验证既有全量测试套件回归零破坏

## 10. 可提交节点

- 建议 commit：`feat(graph): add typed GraphDB query methods and PGMemoryGraph driver（spec 05，PR V1-2A）`
