# spec 17 | V3 拓扑多模式扩展 — 标准化拓扑 JSON 导入导出与前端交互式手动画布连线编辑

- **状态**：`冻结待实施`
- **篇号顺序**：17（预估工时：`1.5 人天`）
- **对应 PR**：`V3-1B`（见 `changelog/v5/spec/README.md` §2.3）
- **上位契约**：`设计文档/网络运维基础平台/00_P2_基于NetworkDigitalTwinPlatform演进总体技术架构设计.md` §4；`P2_PRD` §3.5 & §5
- **前置依赖**：`P2_spec_07_migrate_analysis_and_impact_engine`（`V1-2C`）、`P2_spec_16_manual_cmdb_device_and_batch_import`（统一 `SyncService.FullSync` 4 阶段融合流水线）
- **下游消费者**：`P2_spec_19`（解耦控制器发现拓扑合入）

## 1. 背景与范围

现有 `main` 分支拓扑数据仅来自控制器自动同步，已具备节点画布坐标持久化表（`topology_layout_repo.go`），但不支持通过标准化 JSON 文件导入自定义拓扑或在画布上手动新增/修改/删除节点与连线。在实际科研实验网搭建、无控制器园区网建模以及补全控制器不可见的“PE ↔ 客户侧 CE 接入链路”场景下，急需**多模式拓扑融合能力（Controller 自动发现 + JSON 导入 + 前端画布手工绘制）**。

本篇基于 `PGMemoryGraph` 扩展节点与边的来源治理属性（`source_mode = CONTROLLER | JSON_IMPORT | MANUAL`、`is_locked = true/false`），实现标准化拓扑 JSON Schema 校验导入与全量导出 API、单条人工节点/连线 CRUD API，以及在现有 `web/src/pages/Topology.tsx` 中增加“编辑模式”（拖拽新增节点、连线绘制、属性编辑与锁定保护）。

本篇**不包含**基于 SSH LLDP 或 SNMP 自动发现拓扑连接器（留给 `spec_19`）。

## 2. 本篇交付物表

| # | 交付物 | 落位（基于 `NetworkDigitalTwinPlatform main` 真实目录） | 类型 |
|---|---|---|---|
| 1 | 拓扑 JSON Schema 校验、导入合并与导出服务 | `internal/service/topology_manual_service.go` | 新增 |
| 2 | `SyncService.FullSync` 保留 `JSON_IMPORT` / `MANUAL` 且 `is_locked=true` 的人工拓扑节点与连线 | `internal/service/sync_service.go` | 修改 |
| 3 | 拓扑 JSON 导入/导出与人工节点/连线 CRUD Handler 与错误码 `MM=07` | `internal/api/handlers/topology_manual.go` + `internal/api/response/response.go` + `internal/api/server.go` + `cmd/server/main.go` | 新增/修改 |
| 4 | 前端 Cytoscape 拓扑编辑模式（基于原生 Cytoscape 事件实现节点拖拽与源→目标连线，不引入额外 `cytoscape-edgehandles` 依赖；含导入 JSON 弹窗与 API 客户端） | `web/src/components/TopologyGraph/TopologyGraph.tsx` + `web/src/pages/Topology.tsx` + `web/src/components/TopoJsonImportModal.tsx` + `web/src/api/topology.ts` | 修改/新增 |

## 3. 数据库设计

本篇无新增独立数据表，直接复用 `spec_05` 建立的 `graph_nodes` 与 `graph_relations` 的 `props_jsonb` 字段及既有 `topology_layouts` 布局坐标表：
- 所有人工导入或画布绘制的节点与边在 `props_jsonb` 中写入统一治理元数据：`{"source_mode": "MANUAL" | "JSON_IMPORT", "is_locked": true, "created_by": "<user>", "updated_at": "<rfc3339>"}`；
- 利用 `graph_nodes` 既有 GIN 索引 `idx_graph_nodes_props_gin` 实现按 `source_mode` 极速过滤提取，无需额外迁移脚本。

## 4. 冻结契约

### 4.1 导出符号（Go 接口、结构体与 `FullSync` 4 阶段防偏骨架）
- `service.TopologyJSONPayload` 标准化拓扑交换契约（复用既有 `repository.Position`，不重复定义坐标结构）：
  ```go
  type ManualTopoNode struct {
      URI        string         `json:"uri"`                  // 如 "device:CE-01"
      Label      string         `json:"label"`                // "Device" | "Interface" | ...
      Properties map[string]any `json:"properties,omitempty"` // 必填项受 SchemaRegistry 校验
      IsLocked   bool           `json:"is_locked"`
  }

  type ManualTopoLink struct {
      LinkID       string         `json:"link_id"`       // 唯一链路 ID，空则按两端字典序生成
      SourceDevice string         `json:"source_device"` // 设备 serial_number（去 device: 前缀）
      SourcePort   string         `json:"source_port"`   // 源接口名，如 "100GE1/0/5"
      DestDevice   string         `json:"dest_device"`   // 对端设备 serial_number
      DestPort     string         `json:"dest_port"`     // 对端接口名
      Properties   map[string]any `json:"properties,omitempty"`
      IsLocked     bool           `json:"is_locked"`
  }

  type TopologyJSONPayload struct {
      SchemaVersion string                         `json:"schema_version"` // 固定 "argusnet.topo/v1"
      Mode          string                         `json:"mode"`           // "merge" | "replace_imported"
      Nodes         []ManualTopoNode               `json:"nodes"`
      Links         []ManualTopoLink               `json:"links"`
      Layouts       map[string]repository.Position `json:"layouts,omitempty"`
  }
  ```
- `service.NewTopologyManualService(gdb graph.GraphDB, lock *snapshot.GraphLock, layoutRepo repository.TopologyLayoutRepository, reg schema.SchemaRegistry) *TopologyManualService`（注入 `SchemaRegistry` 以派生完整继承链 `Labels` 如 `["Resource","Device"]` 供 `PGMemoryGraph` `byLabel` 索引查询）
  - `ImportJSON(ctx context.Context, payload TopologyJSONPayload, operator string) (*TopoImportSummary, error)`
  - `ExportJSON(ctx context.Context, snapshotName string, sourceFilter string) (*TopologyJSONPayload, error)`
  - `UpsertManualNode(ctx context.Context, node ManualTopoNode, operator string) (*assembler.Node, error)`
  - `DeleteManualNode(ctx context.Context, uri string) error`
  - `UpsertManualLink(ctx context.Context, link ManualTopoLink, operator string) (*assembler.Node, error)`
  - `DeleteManualLink(ctx context.Context, linkURI string) error`
- **前端 Cytoscape 渲染与 `SyncService.FullSync` 4 阶段融合红线**：
  ```go
  // 1) Link 节点必写属性（web/src/components/TopologyGraph/TopologyGraph.tsx:340-343 严格读取 source_node/dest_node 绘边！）
  linkProps["source_node"] = srcSerial
  linkProps["source_tp"]   = link.SourcePort
  linkProps["dest_node"]   = dstSerial
  linkProps["dest_tp"]     = link.DestPort

  // 2) SyncService.FullSync 4 阶段顺序（必须在 ClearDB 之前抢救手动锁定图层，绝不可沿用旧版先 ClearDB 后 Collect 的顺序！）
  // Phase 0: snapshotManualOverlay(ctx) 提取 default 图中 is_locked=true / source_mode IN (MANUAL,JSON_IMPORT) 的节点与边
  // Phase 1: 采集全部 Connector -> Normalizer，按 URI 建 map 去重
  // Phase 2: 融合 manual_cmdb_devices (spec_16)
  // Phase 3: Assembler.Assemble -> 合并 Phase 0 手动节点/边 + biz_services (spec_10)
  // Phase 4: ClearDB("default") -> BulkCreate("default", finalNodes, finalRels) -> CreateFromData 快照
  ```

### 4.2 路由契约与 MCP 工具契约
- `POST /api/v1/topology/import-json`：校验并导入标准拓扑 JSON（支持 `mode=merge` 增量合入或 `mode=replace_imported` 仅替换历史 JSON 导入图层，不破坏控制器自动拓扑与画布手动锁定边）
- `GET /api/v1/topology/export-json?snapshot=default&source=ALL|MANUAL|JSON_IMPORT`：导出标准化拓扑 JSON（可直接用于实验网复现、备份或分享）
- `POST /api/v1/topology/manual/nodes` & `DELETE /api/v1/topology/manual/nodes?uri=<encoded_uri>`：手动画布增删节点（采用 Query 参数传 `uri`，彻底规避华为接口/链路名含斜杠 `/` 放进路径参数被 Gin 拆段报 404 的问题）
- `POST /api/v1/topology/manual/links` & `DELETE /api/v1/topology/manual/links?uri=<encoded_uri>`：手动画布增删物理连线（自动派生两端 `Interface` 若缺失、创建 `Link` 节点及 `ENDPOINT`/`CONNECTS_TO` 关系边）

### 4.3 错误语义
- 沿用 `internal/api/response` 6 位错误码（`MM=07 Graph/VPN & Topology`），冻结 Go 常量名：
  - `400074` (`CodeTopoManualBadRequest`)：`schema_version` 不受支持、节点 URI 非法、连线端点不存在或自环连线非法
  - `403074` (`CodeTopoManualForbidden`)：尝试通过人工删除接口删除 `source_mode = CONTROLLER` 的自动同步节点/连线
  - `404074` (`CodeTopoManualNotFound`)：待删除的人工节点或连线不存在

### 4.4 SQL 契约
- 复用 `PGMemoryGraph` 的 `Upsert`/`DeleteByURIs`/`DeleteRelations` 事务双写，严禁绕过 `GraphLock` 写锁直接修改 PG 表或内存 Map。

## 5. 行为语义

- **图层隔离与 `FullSync` 融合保护**：
  1. `SyncService.FullSync` 执行清库重载前，自动从 `PGMemoryGraph` 中摘取所有 `props["is_locked"] == true` 或 `props["source_mode"] IN ("MANUAL", "JSON_IMPORT")` 的节点与关系边暂存；
  2. 严格遵循与 `spec_16` 统一的 `FullSync` 合并顺序：`自动发现` → `合并 manual_cmdb_devices` → `合入 biz_services` → `叠加暂存的 MANUAL/JSON_IMPORT 锁定图层` → 原子 `BulkCreate`（节点存在冲突时，以控制器/CMDB 基础节点为底座仅合并人工连线，避免产生重复节点）；
- **连线双端点自动补齐**：用户在画布手动连接 `PE-01 (100GE1/0/5)` 到 `CE-Bank-01 (100GE0/0/1)` 时，系统自动检查并按需补齐缺失的 `Interface` 节点、创建 `Link` 实体及 `HAS_INTERFACE` / `ENDPOINT` / `CONNECTS_TO` 边，使其无缝参与 `ImpactEngine` 爆炸半径计算与 Batfish 拓扑导出；
- **导入原子性**：`ImportJSON` 先在内存中对全部节点、连线端点引用与必填属性做完整 Dry-Run 校验，发现任何悬空引用即整批拒绝并返回详细错误清单，确保不产生半成品脏拓扑。

## 6. 任务清单（TDD 粒度）

- [ ] T1: 编写 `internal/service/topology_manual_service_test.go`，覆盖 JSON 导入校验、悬空边拒收、自动补齐接口与 `replace_imported` 图层替换
- [ ] T2: 实现 `internal/service/topology_manual_service.go` 并在 `internal/service/sync_service.go` 集成人工锁定图层防清除保护
- [ ] T3: 实现 `internal/api/handlers/topology_manual.go` 并挂载全部路由与鉴权中间件
- [ ] T4: 升级 `web/src/pages/Topology.tsx` 新增顶部“进入编辑模式”切换按钮、节点面板拖拽添加、Shift+拖拽画布连线及手动边虚线/锁图标样式区分
- [ ] T5: 新增 `web/src/components/TopoJsonImportModal.tsx` 支持 JSON 粘贴/文件上传导入与一键导出下载

## 7. 文档同步

- [ ] `AGENTS.md` & `CLAUDE.md`：补充 `argusnet.topo/v1` 标准 JSON 拓扑格式示例与多模式融合规则
- [ ] Swagger 注解更新
- [ ] `changelog/v5/spec/README.md`：`V3-1B` 勾选 `[x]`

## 8. 测试清单

| 测试点 | 落位 | 关键断言 |
|---|---|---|
| 标准拓扑 JSON 合法导入与导出往返一致性 | `internal/service/topology_manual_service_test.go` | 导入 10 节点 12 链路后再 `ExportJSON`，节点数、连线与坐标 100% 一致 |
| 悬空端点引用整批拒绝 (`400074`) | `internal/service/topology_manual_service_test.go` | 连线引用不存在的设备 URI 时返回错误且原图零变更 |
| 控制器 `FullSync` 保留手动画布连线 | `internal/service/sync_service_test.go` | 手动补画的 PE↔CE 链路在 `FullSync` 刷新后依然完整存在并参与爆炸半径分析 |
| 禁止通过手动接口误删控制器同步节点 (`403074`) | `internal/api/handlers/topology_manual_test.go` | 删除 `source_mode=CONTROLLER` 节点返回 HTTP 403 且 `code == 403074` |

## 9. 验收门

- [ ] `go build ./... && go test -race ./internal/service/... ./internal/api/handlers/...` 全绿
- [ ] `cd web && npm run lint && npm run build` 前端校验与构建零报错
- [ ] `golangci-lint run` 零新增告警
- [ ] §2 交付物逐项核对无遗漏，新增核心包覆盖率 `≥ 80%`
- [ ] 响应信封与 `400074`/`403074`/`404074` 错误码严格遵循 `internal/api/response`
- [ ] 严禁引入任何 GPL / AGPL 协议代码或依赖

## 10. 可提交节点

- 建议 commit：`feat(topology): support standardized JSON topology import/export and manual canvas editing（spec 17，PR V3-1B）`
