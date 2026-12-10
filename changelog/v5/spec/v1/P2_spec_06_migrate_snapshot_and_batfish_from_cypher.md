# spec 06 | 去 Cypher 改造 (上) — SnapshotManager 与 Batfish 导出器迁移至强类型 GraphDB

- **状态**：`冻结待实施`
- **篇号顺序**：06（预估工时：`1.0 人天`）
- **对应 PR**：`V1-2B`（见 `changelog/v5/spec/README.md` §2.1）
- **上位契约**：`设计文档/网络运维基础平台/01_PG17与Go内存图替换Neo4j及四层VPN网业关联详细设计.md` §1；`P2_PRD` §3.2
- **前置依赖**：`P2_spec_05_graphdb_typed_interface_and_pg_store`
- **下游消费者**：`P2_spec_07`（完成全库彻底去 Neo4j 强依赖）、P3 `VeriTwin` 消费 Batfish ZIP 导出

## 1. 背景与范围

在 `spec_05` 完成 `PGMemoryGraph` 驱动后，需要将依赖原始 Cypher 的上游业务模块切换为强类型 `GraphDB` 接口调用。本篇率先完成 **快照管理器 (`internal/snapshot/manager.go`)** 与 **Batfish 导出器 (`internal/api/handlers/batfish_export.go`, `batfish_topology.go`)** 的去 Cypher 改造，同时让快照归档支持直接写入存量 PG17 `snapshots` 表的 `graph_hash` / `compressed_graph_blob` 扩展列（单一真相源，兼容原 YAML 文件导出）。

本篇**不包含** `analysis_service.go` 与 `engine/impact.go` 的去 Cypher 改造（留给 `spec_07`）。

## 2. 本篇交付物表

| # | 交付物 | 落位 | 类型 |
|---|---|---|---|
| 1 | `SnapshotManager` 导出（`Create`/`CreateFromData`）、懒加载（`EnsureLoaded`）、描述更新与双快照 Diff 全面改用 `GetFullGraph` / `DiffDBs` | `internal/snapshot/manager.go` + `internal/repository/snapshot_repo.go` | 修改 |
| 2 | `BatfishExportHandler` 改用 `ListNodes(ctx, db, "Device", 0, 0)` 替代 Cypher 查询全量 Device | `internal/api/handlers/batfish_export.go` | 修改 |
| 3 | `batfish_topology.go` 改用 `GetFullGraph` 构造 `layer1_topology.json` | `internal/api/handlers/batfish_topology.go` | 修改 |
| 4 | 更新对应单元测试适配 `PGMemoryGraph`（含新增 `batfish_export_test.go`） | `internal/snapshot/manager_test.go` + `internal/api/handlers/batfish_topology_test.go` + `internal/api/handlers/batfish_export_test.go` | 修改/新增 |

## 3. 数据库设计

本篇无新增数据表（复用 `spec_05` 在存量 `snapshots` 表扩展的 `graph_hash` 与 `compressed_graph_blob` 列存储 Gzip 二进制，同步更新 `internal/repository/snapshot_repo.go`，保持兼容原本地 YAML 归档开关）。

## 4. 冻结契约

### 4.1 导出符号
- `snapshot.SnapshotManager` 与 `handlers.BatfishExportHandler` 的所有对外方法签名及 JSON 结构体字段**100% 保持向后兼容**；
- `batfishGraphQuerier` 内部窄接口从 `Query(cypher)` 升级为 `ListNodes` + `GetFullGraph`。

### 4.2 路由契约
- `GET/POST/PUT/DELETE /api/v1/snapshot*`、`GET /api/v1/snapshot/:name/batfish-export` 路径与返回格式保持 100% 不变。

### 4.3 错误语义
- 沿用既有 `CodeSnapshotNotFound`、`CodeSnapshotBadRequest` 与 `404001`。

### 4.4 SQL 契约
- 在本篇修改的 3 个业务文件中，`grep -rnE 'MATCH[[:space:]]|\.graph\.Query\(|gdb\.Query\('` 数量必须清零为 `0`；
- `pgSnapshotRepo.List()` 严禁 `SELECT compressed_graph_blob`（避免列表接口内存膨胀），仅在 `GetByName` / `GetBlob` 时读取二进制列；未落盘本地 YAML 时 `snapshots.file_path` 写入空串 `""`（遵守 `000001_init` `NOT NULL` 约束）。

## 5. 行为语义

- **快照创建与双源归档（`Create` 与 `CreateFromData` 统一）**：调用 `gdb.GetFullGraph(ctx, "default")`（或使用 `CreateFromData` 传入模型），统一序列化为 **Gzip 压缩的 JSON (`assembler.GraphModel`)** 并计算 SHA256 写入 `snapshots.graph_hash` 与 `snapshots.compressed_graph_blob`（若配置保留 YAML 目录则同步落盘 YAML 归档）；
- **快照懒加载与描述更新**：`EnsureLoaded` 优先从 PG `compressed_graph_blob` 解压恢复逻辑 DB，若为空再回退至 `importFromYAML(filePath)`；`UpdateDescription` 当本地 YAML 文件不存在时不报错，仅更新 PG 元数据与内存缓存；
- **快照对比 (`Diff`)**：优先直接调用 `gdb.DiffDBs(ctx, snapA, snapB)`，并将 `AddedNodes`/`RemovedNodes`/`ChangedNodes`/`AddedRels`/`RemovedRels`/`ChangedRels` 1:1 映射回 `snapshot.SnapshotDiff`，消除旧版 6 条嵌套 `NOT EXISTS` Cypher，性能提升 50 倍以上；
- **Batfish Layer1 拓扑导出**：调用 `ListNodes(ctx, db, "Device", 0, 0)`（全量不截断）与 `GetFullGraph`，严格保持既有 3 级回退优先级：`Link` 自身属性 (`source_node`/`src_device` 等) → `Link -[ENDPOINT]-> Interface`（恰好 2 端点）→ `Device -[CONNECTS_TO]-> Device`（含 `local_interface`/`remote_interface` 属性），确保生成的 `batfish_*.zip` 中 `layer1_topology.json` 与 `node.json` 与旧 Neo4j 版完全等价。

## 6. 任务清单（TDD 粒度）

- [ ] T1: 改造 `internal/snapshot/manager.go` 移除全部 `MATCH (` Cypher，改用 `GetFullGraph` / `DiffDBs`
- [ ] T2: 改造 `batfish_export.go` 与 `batfish_topology.go` 移除全部 `MATCH (` Cypher
- [ ] T3: 在 `PGMemoryGraph` 驱动下运行快照创建/恢复/对比与 Batfish ZIP 导出全套单元测试
- [ ] T4: Golden 比对验证重构前后导出的 `batfish_*.zip` 内容完全等价

## 7. 文档同步

- [ ] `AGENTS.md` & `CLAUDE.md`：更新快照 Gzip Blob 持久化说明
- [ ] `changelog/v5/spec/README.md`：`V1-2B` 勾选 `[x]`

## 8. 测试清单

| 测试点 | 落位 | 关键断言 |
|---|---|---|
| 快照 Create → Upsert → Diff → Restore 全生命周期 (PGMemoryGraph) | `internal/snapshot/manager_test.go` | Diff 准确捕获增删改节点与边；Restore 后图状态完全回滚 |
| Batfish ZIP 导出 (`configs/*.cfg` + `layer1_topology.json`) | `internal/api/handlers/batfish_export_test.go` | 无 Neo4j 环境下成功导出合法 ZIP 且接口链路配对准确 |

## 9. 验收门

- [ ] `grep -rnE 'MATCH[[:space:]]|\.graph\.Query\(|gdb\.Query\(' internal/snapshot/ internal/api/handlers/batfish_*.go --exclude='*_test.go'` 输出为空（0 处 Cypher）
- [ ] `go build ./... && go test -race ./internal/snapshot/... ./internal/api/handlers/...` 全绿
- [ ] 覆盖率不低于重构前基线

## 10. 可提交节点

- 建议 commit：`refactor(snapshot,batfish): migrate from raw Cypher to typed GraphDB interface（spec 06，PR V1-2B）`
