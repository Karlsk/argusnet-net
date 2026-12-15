# spec 10 | 四层网业关联底座 — VPN_AC 与 BizService 本体扩展、控制器 VPN 接入解析与客户业务台账

- **状态**：`冻结待实施`
- **篇号顺序**：10（预估工时：`1.5 人天`）
- **对应 PR**：`V1-4A`（见 `changelog/v5/spec/README.md` §2.1）
- **上位契约**：`设计文档/网络运维基础平台/01_PG17与Go内存图替换Neo4j及四层VPN网业关联详细设计.md` §2.1-§2.2；`P2_PRD` §3.4
- **前置依赖**：`P2_spec_07_migrate_analysis_and_impact_engine`（`V1-2C`）、`P2_spec_08_alert_flapping_and_maintenance_window`（迁移号承接 `000025`）
- **下游消费者**：`P2_spec_11`（VPN 正向拓扑与端口反向影响查询）

## 1. 背景与范围

现有 `main` 分支的 `ontology/` 目录已有 13 个实体定义（含 `VPN`、`Tunnel`、`SegmentList`、`Device`、`Interface`、`Link` 等）与 8 条关系定义（`relations.yaml`），但在 `VPN` 与 `Device`/`Interface` 之间存在核心断链：
- 仅表达了 `Tunnel -[TUNNEL_FOR]-> VPN`（骨干隧道到 VPN），缺少 **“PE 设备 VRF 绑定了哪个客户侧接入接口 (AC) 与接入链路”** 的表达；
- 缺少 **“该 VPN 承载了哪家客户的哪条两站点业务专线（站点 A ↔ 站点 Z、SLA 等级）”** 的业务台账模型。

本篇补齐骨干网四层网业关联的数据与本体底座：
1. 新增 `ontology/vpn_ac.yaml`（`VPN_AC` 实体）、`ontology/biz_service.yaml`（`BizService` 实体）并在 `ontology/relations.yaml` 追加 `AC_BELONGS_TO`、`MOUNTED_ON`、`CARRIES_BIZ` 三条语义边；
2. 创建 PG17 客户两站点业务台账表 `biz_services`（`000026`）及完整 CRUD API；
3. 扩展 `internal/connector/controller/transform.go` 与全量同步流水线 `SyncService`，从控制器 L3VPN / `FetchVPNConfig` 数据中提取 `VPN_AC` 资源，并将 PG17 `biz_services` 同步合入 `PGMemoryGraph` 构建完整四层连通图。

本篇**不包含**高频内存正反查索引与端口反向影响 API/MCP/前端视图（留给 `spec_11`）。

## 2. 本篇交付物表

| # | 交付物 | 落位（基于 `NetworkDigitalTwinPlatform main` 真实目录） | 类型 |
|---|---|---|---|
| 1 | `VPN_AC`、`BizService` 本体及 3 条关系定义（同步更新 `loader_test.go` 与 `registry_test.go` 实体/关系数量断言 `13→15`, `8→11`） | `ontology/vpn_ac.yaml` + `ontology/biz_service.yaml` + `ontology/relations.yaml` + `internal/schema/loader_test.go` + `internal/schema/registry_test.go` | 新增/修改 |
| 2 | 客户两站点业务台账建表 + 存量控制器 `entity_types` 幂等追加 `VPN_AC` 迁移脚本 | `internal/repository/migrations/000026_biz_services.{up,down}.sql` | 新增 |
| 3 | `BizServiceRepository` 接口与 PG17 实现 | `internal/repository/biz_service_repo.go` | 新增 |
| 4 | 控制器 L3VPN-NTW 与 PE `vpn-config` 双源解析提取 `VPN_AC` 及配置更新 | `internal/connector/controller/transform.go` + `internal/connector/controller/controller.go` + `configs/connectors.yaml` | 修改 |
| 5 | `SyncService.FullSync` 合入 `biz_services` 生成 `BizService` 节点与 `CARRIES_BIZ` 边 | `internal/service/sync_service.go` | 修改 |
| 6 | 客户业务台账 CRUD Gin Handler、错误码 `MM=07` 与路由注册 | `internal/api/handlers/biz_service.go` + `internal/api/response/response.go` + `internal/api/server.go` + `cmd/server/main.go` | 新增/修改 |

## 3. 数据库设计

### 3.1 `biz_services`
- **迁移落位**：`internal/repository/migrations/000026_biz_services.up.sql` & `.down.sql`（PostgreSQL 17 + `golang-migrate`）
- **列清单**：
  - `id BIGSERIAL PRIMARY KEY`
  - `service_uid VARCHAR(64) NOT NULL UNIQUE`（业务唯一编码，如 `BIZ-FIN-SH-BJ-001`）
  - `service_name VARCHAR(128) NOT NULL`
  - `customer_name VARCHAR(128) NOT NULL`
  - `sla_level VARCHAR(16) NOT NULL DEFAULT 'GOLD'`（枚举：`PLATINUM` / `GOLD` / `SILVER`）
  - `vpn_id VARCHAR(128) NOT NULL`（关联骨干 `VPN.vpn_id`）
  - `site_a_name VARCHAR(128) NOT NULL`
  - `site_a_pe_hostname VARCHAR(128) NOT NULL`
  - `site_a_ac_if VARCHAR(128) NOT NULL`
  - `site_z_name VARCHAR(128) NOT NULL`
  - `site_z_pe_hostname VARCHAR(128) NOT NULL`
  - `site_z_ac_if VARCHAR(128) NOT NULL`
  - `bandwidth_mbps INT NOT NULL DEFAULT 1000`
  - `contact_person VARCHAR(64) NOT NULL DEFAULT ''`
  - `created_by VARCHAR(64) NOT NULL DEFAULT ''`
  - `created_at TIMESTAMPTZ(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3)`
  - `updated_at TIMESTAMPTZ(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3)`
- **索引**：`idx_biz_services_vpn ON biz_services (vpn_id)`、`idx_biz_services_customer ON biz_services (customer_name)`。

## 4. 冻结契约

### 4.1 导出符号（Go 接口与核心方法签名）
- **Ontology URI 与校验契约**：
  - `VPN_AC`：`stableKeys: [pe_device_serial, ac_if_name, vpn_id]`（3 个 `stableKeys` 在 `spec.properties` 中均须声明 `required: true`，满足 `internal/schema/loader_test.go` 校验规则），`uriTemplate: "vpn_ac:{pe_device_serial}_{ac_if_name}_{vpn_id}"`（同时保留 `pe_hostname` 展示属性，严格对齐 `ontology/interface.yaml` 的 `iface:{device_serial}_{if_name}` 模板）；关系字段 `for_vpn -> AC_BELONGS_TO (vpn:{vpn_id})`、`mounted_interface -> MOUNTED_ON (iface:{pe_device_serial}_{ac_if_name})`；**子接口孤儿边兜底**：若 `ac_if_name` 为子接口（如 `100GE1/0/1.100`）而控制器仅采集了物理口 `100GE1/0/1`，在提取 `mounted_interface` 时优先匹配全名、否则剥离 `.vlan` 后缀挂载到父物理接口，同时在属性 `sub_if_name` 保留原值；
  - `BizService`：`stableKeys: [service_uid]`（`required: true`），`uriTemplate: "biz:{service_uid}"`（`biz_service.yaml` 中 `relationFields: {}` 留空，**不走** `GraphAssembler` 反向出边推导，而是由 `SyncService.FullSync` 与 `BizServiceHandler` 显式构造 `assembler.Relation{Type: "CARRIES_BIZ", From: "vpn:"+vpnID, To: "biz:"+uid}`，确保 `VPN -[CARRIES_BIZ]-> BizService` 边方向与 `spec_11` 100% 对齐）；
- **`SyncService` 注入沿用函数式选项**：`service.WithBizServiceRepository(repo repository.BizServiceRepository)`；`BizServiceHandler` 写图时必须持 `GraphLock.Lock()` + `defer Unlock()`，且 `PUT /api/v1/biz-services/:service_uid` 若变更了 `vpn_id` 必须先调 `GraphDB.DeleteRelations` 清理旧 `vpn:<oldVPNID> -[CARRIES_BIZ]-> biz:<uid>` 悬空边；`created_by` 统一经 `currentUsername(c)` 提取。
- **`repository.BizServiceRepository`**：
  - `List(ctx context.Context, filter BizServiceFilter) ([]BizService, int, error)`
  - `GetByUID(ctx context.Context, uid string) (*BizService, error)`
  - `Create(ctx context.Context, svc *BizService) error`
  - `Update(ctx context.Context, svc *BizService) error`
  - `Delete(ctx context.Context, uid string) error`
- **控制器提取函数**（`internal/connector/controller/transform.go`）：
  - `extractVPNACs(rawVPNs []map[string]any) []connector.Resource`

### 4.2 路由契约与 MCP 工具契约
- `GET /api/v1/biz-services`：分页查询客户两站点业务台账（支持 `?customer=`、`?vpn_id=`、`?sla_level=`、`?keyword=`）
- `POST /api/v1/biz-services`：新增客户两站点业务（同时实时 Upsert 图节点 `BizService` 与 `CARRIES_BIZ` 边，无需等待全量同步）
- `PUT /api/v1/biz-services/:service_uid`：更新客户业务并刷新图节点/边
- `DELETE /api/v1/biz-services/:service_uid`：删除客户业务并清理图中对应节点/边

### 4.3 错误语义
- 沿用 `internal/api/response` 6 位错误码（`MM=07 Graph/VPN`），冻结 Go 常量名：
  - `400072` (`CodeBizServiceBadRequest`)：业务台账必填字段缺失或 `sla_level` 非法（非 `PLATINUM/GOLD/SILVER`）
  - `404072` (`CodeBizServiceNotFound`)：`service_uid` 不存在
  - `409072` (`CodeBizServiceConflict`)：`service_uid` 冲突已存在

### 4.4 SQL 契约
- 使用 `pgx/v5` 参数化查询；`service_uid` 唯一约束冲突（PG error code `23505`）精准映射为 `ErrBizServiceConflict`（`409072`）；
- **存量连接器升级补齐（`000026` 迁移同步执行）**：由于 `cmd/server/main.go` 仅在数据库无记录时导入 `connectors.yaml`，`000026.up.sql` 必须幂等执行 `UPDATE connector_configs SET entity_types = entity_types || '["VPN_AC"]'::jsonb WHERE type = 'controller' AND NOT (entity_types @> '["VPN_AC"]'::jsonb)`，`.down.sql` 同步逆向执行 `UPDATE connector_configs SET entity_types = entity_types - 'VPN_AC' WHERE type = 'controller'` 保证完全可逆。

## 5. 行为语义

- **控制器 L3VPN-NTW 与 `vpn-config` 双源兼容提取**：
  1. 优先解析控制器 `/api/no/config/ietf-l3vpn-ntw:l3vpn-ntw/page`（RFC 9182 模型中的 `vpn-nodes[].vpn-node[]` → `vpn-network-accesses[]`）及兼容 `sites[] / site-network-accesses[]`，提取 `pe_device_serial`（控制器侧 `pe-name`）、`ac_if_name`、`vrf_name`、`rd`、`vlan_id`、`ce_name`、`site_name`；
  2. 若现网分页列表仅返回摘要字段（不含 `vpn-nodes` 明细），`collectVPNACs` 自动并发调用既有 `ControllerClient.FetchVPNConfig` / `FetchCurrentConfig` 解析设备配置中的 `ip vpn-instance <vrf>` 与接口下 `ip binding vpn-instance <vrf>` 兜底生成 `VPN_AC`（与 `collectISIS`/`collectBGP` 同样的 5 并发限流模式，单机失败优雅跳过不阻断同步）；
- **全量同步防丢失**：`SyncService.FullSync` 在 `s.assembler.Assemble` 之后、`s.graph.BulkCreate` 与 `CreateFromData` 之前，从 `BizServiceRepository` 读取全部客户两站点业务记录注入 `model.Nodes`，仅当 `"vpn:"+svc.VPNID` 存在于当前 `model.Nodes` 时追加 `CARRIES_BIZ` 边（否则记录孤立边告警但不删除台账记录）；
- **增删改实时同步图引擎（持 `GraphLock`）**：通过 API 创建/更新/删除 `BizService` 后，持有 `GraphLock.Lock()` 同步调用 `GraphDB.Upsert` / `DeleteRelations`（变更 `vpn_id` 时清理旧边）/ `DeleteByURIs` 刷新 `default` 内存图，确保新增业务秒级可查且无竞态。

## 6. 任务清单（TDD 粒度）

- [ ] T1: 新增 `ontology/vpn_ac.yaml`、`ontology/biz_service.yaml`，更新 `ontology/relations.yaml` 并验证现有 `internal/schema` 加载测试全绿
- [ ] T2: 编写 `000026_biz_services.{up,down}.sql` 及 `internal/repository/biz_service_repo.go` 与单测
- [ ] T3: 在 `internal/connector/controller/transform.go` 实现 `extractVPNACs` 并在 `controller.go` 增加 `"VPN_AC"` 采集分支（同步更新 `configs/connectors.yaml`），编写真实样例单测
- [ ] T4: 修改 `internal/service/sync_service.go` 注入 `BizServiceRepository` 并在 `FullSync` 合入 `BizService` 与 `CARRIES_BIZ` 边
- [ ] T5: 实现 `internal/api/handlers/biz_service.go` CRUD Handler、挂载路由并补充集成测试

## 7. 文档同步

- [ ] `AGENTS.md` & `CLAUDE.md`：补充 `VPN_AC` 与 `BizService` 实体及 3 条关系说明
- [ ] Swagger 注解（`@Router /api/v1/biz-services`）更新
- [ ] `changelog/v5/spec/README.md`：`V1-4A` 勾选 `[x]`

## 8. 测试清单

| 测试点 | 落位 | 关键断言 |
|---|---|---|
| SchemaRegistry 加载全部 15 个本体与 11 条关系 | `internal/schema/loader_test.go` + `internal/schema/registry_test.go` | `VPN_AC`、`BizService` 与 `AC_BELONGS_TO`/`MOUNTED_ON`/`CARRIES_BIZ` 校验无报错 |
| `extractVPNACs` 解析控制器 L3VPN 嵌套站点与 AC 接口 | `internal/connector/controller/transform_test.go` | 准确产出 `VPN_AC` 资源且 `for_vpn` / `mounted_interface` URI 格式严格对齐 |
| `FullSync` 合成四层连通图（含 `BizService`） | `internal/service/sync_service_test.go` | 同步后内存中同时存在 `Interface <-[MOUNTED_ON]- VPN_AC -[AC_BELONGS_TO]-> VPN -[CARRIES_BIZ]-> BizService` |
| `biz_services` CRUD 与 `409072` 唯一冲突拦截 | `internal/api/handlers/biz_service_test.go` | 重复 `service_uid` 返回 HTTP 409 且 `code == 409072`；创建后内存图立即可见 |

## 9. 验收门

- [ ] `go build ./... && go test -race ./internal/schema/... ./internal/connector/controller/... ./internal/repository/... ./internal/service/...` 全绿
- [ ] `000026` 迁移 up/down 可逆通过
- [ ] `golangci-lint run` 零新增告警
- [ ] §2 交付物逐项核对无遗漏，新增核心包覆盖率 `≥ 80%`
- [ ] 响应信封与 `400072`/`404072`/`409072` 错误码严格遵循 `internal/api/response`
- [ ] 严禁引入任何 GPL / AGPL 协议代码或依赖

## 10. 可提交节点

- 建议 commit：`feat(topology): add VPN_AC and BizService ontology, controller extraction and CRUD（spec 10，PR V1-4A）`
