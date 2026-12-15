# spec 16 | V3 资产通用化 — 手动 CMDB 设备纳管、CSV/JSON 批量导入与自动同步防覆盖合并

- **状态**：`冻结待实施`
- **篇号顺序**：16（预估工时：`1.5 人天`）
- **对应 PR**：`V3-1A`（见 `changelog/v5/spec/README.md` §2.3）
- **上位契约**：`设计文档/网络运维基础平台/00_P2_基于NetworkDigitalTwinPlatform演进总体技术架构设计.md` §4；`P2_PRD` §3.5 & §5
- **前置依赖**：`P2_spec_01_device_ext_and_ssh_credentials`（`V1-1A`）、`P2_spec_07_migrate_analysis_and_impact_engine`（`V1-2C`）、`P2_spec_02_ssh_pool_whitelist_and_readonly_cli`（迁移号承接 `000023`）
- **下游消费者**：`P2_spec_19`（无控制器 SSH LLDP/SNMP 发现连接器）

## 1. 背景与范围

在 V1 阶段，P2 深度耦合 SDN 控制器同步全网设备，仅在 `spec_01` 中通过 `device_ext_attrs` 补齐机房/机柜/责任人等扩展属性，不支持完全脱离控制器手工录入设备。当平台需要扩展纳管**非控制器托管设备**（如客户侧 CE 路由器、核心防火墙、园区汇聚交换机、第三方传输设备）或开展无控制器环境 POC 交付时，必须具备独立的手动 CMDB 资产录入与批量导入能力。

本篇在 PG17 新增手动纳管设备台账表 `manual_cmdb_devices`（`000024`，支持 `source_mode = MANUAL | CSV_IMPORT | JSON_IMPORT` 与字段级锁定标记 `locked_fields`），提供完整手动设备 CRUD、CSV/JSON 批量导入（含模板下载与逐行预检报告）API 及 React 录入页面，并升级 `SyncService.FullSync` 的合并策略：纯手工设备绝不被误删，双源重叠时默认以 `FullSync` 优先、仅在显式锁定时保护人工属性不被覆盖。

本篇**不包含**拓扑手动连线画布编辑（留给 `spec_17`）及基于 SSH/SNMP 的自动拓扑发现（留给 `spec_19`）。

## 2. 本篇交付物表

| # | 交付物 | 落位（基于 `NetworkDigitalTwinPlatform main` 真实目录） | 类型 |
|---|---|---|---|
| 1 | 手动 CMDB 设备台账 PG17 迁移脚本 + 扩充 `Device.device_type` 枚举 (`Firewall`/`Switch`) | `internal/repository/migrations/000024_manual_cmdb_devices.{up,down}.sql` + `ontology/device.yaml` | 新增/修改 |
| 2 | `ManualCMDBRepository` 接口与 PG17 实现 | `internal/repository/manual_cmdb_repo.go` | 新增 |
| 3 | CSV/JSON 批量导入解析校验器与 `SyncService` 防覆盖合入逻辑（`WithManualCMDBRepository` + Assemble 前按 URI 去重） | `internal/service/cmdb_import_service.go` + `internal/service/sync_service.go` | 新增/修改 |
| 4 | 手动 CMDB 设备 CRUD & 批量导入 Handler（含 `GraphLock` 写锁与融合视图）与错误码 `MM=06` | `internal/api/handlers/manual_cmdb.go` + `internal/api/response/response.go` + `internal/api/server.go` + `cmd/server/main.go` | 新增/修改 |
| 5 | 新增前端手动设备资产页、API 客户端、批量导入向导与侧边栏导航接入 | `web/src/pages/DeviceAssets.tsx` + `web/src/components/DeviceBatchImportModal.tsx` + `web/src/api/cmdb.ts` + `web/src/App.tsx` + `web/src/components/Layout/AppLayout.tsx` | 新增/修改 |

## 3. 数据库设计

### 3.1 `manual_cmdb_devices`
- **迁移落位**：`internal/repository/migrations/000024_manual_cmdb_devices.up.sql` & `.down.sql`（PostgreSQL 17 + `golang-migrate`）
- **列清单**：
  - `id BIGSERIAL PRIMARY KEY`
  - `device_uri VARCHAR(128) NOT NULL UNIQUE`（严格对齐 `ontology/device.yaml` `stableKeys: [serial_number]` 与 `spec_01` `device_ext_attrs.device_uid`，统一格式 `device:<serial_number>`）
  - `serial_number VARCHAR(128) NOT NULL UNIQUE`
  - `hostname VARCHAR(128) NOT NULL`
  - `management_ip VARCHAR(64) NOT NULL`
  - `vendor VARCHAR(64) NOT NULL DEFAULT ''`
  - `model VARCHAR(64) NOT NULL DEFAULT ''`
  - `device_type VARCHAR(32) NOT NULL DEFAULT 'Edge'`（同步扩展 `ontology/device.yaml` `device_type.enum` 为 `[Core, Edge, Access, Firewall, Switch]`，避免 `schema/validator.go` 拒收）
  - `os_version VARCHAR(64) NOT NULL DEFAULT ''`
  - `source_mode VARCHAR(24) NOT NULL DEFAULT 'MANUAL'`（`MANUAL` | `CSV_IMPORT` | `JSON_IMPORT`）
  - `is_manual_locked BOOLEAN NOT NULL DEFAULT FALSE`（默认 `FALSE`，即双源重叠时以 `FullSync` 权威数据优先覆盖；仅显式勾选锁定时开启人工优先保护）
  - `locked_fields JSONB NOT NULL DEFAULT '[]'::jsonb`（允许细粒度锁定如 `["management_ip","model"]`；仅当 `is_manual_locked=true` 或 `locked_fields` 非空时，对应字段不受 `FullSync` 覆盖）
  - `extra_props_jsonb JSONB NOT NULL DEFAULT '{}'::jsonb`
  - `created_by VARCHAR(64) NOT NULL DEFAULT ''`
  - `created_at TIMESTAMPTZ(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3)`
  - `updated_at TIMESTAMPTZ(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3)`
- **索引**：`idx_manual_cmdb_ip ON manual_cmdb_devices (management_ip)`、`idx_manual_cmdb_vendor ON manual_cmdb_devices (vendor, device_type)`。

## 4. 冻结契约

### 4.1 导出符号（Go 接口与核心方法签名）
- `repository.ManualCMDBDevice` 模型与 `repository.ManualCMDBRepository`：
  - `List(ctx context.Context, filter ManualCMDBFilter) ([]ManualCMDBDevice, int, error)`
  - `GetByURI(ctx context.Context, uri string) (*ManualCMDBDevice, error)`
  - `Upsert(ctx context.Context, dev *ManualCMDBDevice) error`
  - `BatchUpsert(ctx context.Context, devs []ManualCMDBDevice) (inserted int, updated int, err error)`
  - `Delete(ctx context.Context, uri string) error`
- `service.CMDBImportService`：
  - `ParseAndValidateCSV(r io.Reader) (*BatchImportPreview, error)`
  - `CommitImport(ctx context.Context, items []ManualCMDBDevice, operator string) (*BatchImportResult, error)`
- **注入与防重复 URI 融合骨架**：
  - `SyncService` 沿用既有选项模式：`service.WithManualCMDBRepository(repo repository.ManualCMDBRepository)`；
  - `HandlerDeps` 注入 `ManualCMDBRepo`、`BastionRepo`、`GraphDB`、`GraphLock`；`POST/PUT/DELETE` 写图必须持 `GraphLock.Lock()` + `defer Unlock()`；`created_by` 经 `currentUsername(c)` 提取；前端路由冻结为 `/cmdb/devices`（挂载于 `AppLayout.tsx`）；
  - **Assemble 前按 URI 去重融合**（避免 `GraphAssembler` 产出重复 URI 触发 PG17 `23505` 主键冲突）：
```go
// internal/service/sync_service.go (Phase 2)
// normalizedByURI := map[string]*normalizer.NormalizedResource{...} // 来自自动发现 Connector
// for _, m := range manualDevs {
//     if existing, ok := normalizedByURI[m.DeviceURI]; ok {
//         // 双源重叠：默认以 FullSync 控制器数据优先；仅当 m.IsManualLocked==true 或 len(m.LockedFields)>0 时，按 locked_fields（若空且 is_manual_locked=true 默认 ["management_ip","hostname","vendor","model"]）用人工锁定值覆盖对应字段
//     } else {
//         // 纯手动设备：转 connector.Resource -> s.normalizer.Normalize -> 标 source_mode="MANUAL" 写入 normalizedByURI[m.DeviceURI]
//     }
// }
```

### 4.2 路由契约与 MCP 工具契约
- `GET /api/v1/cmdb/devices`：查询手动纳管设备列表（支持与控制器设备融合视图 `?source_mode=ALL|CONTROLLER|MANUAL`）
- `POST /api/v1/cmdb/devices`：手动新增单台设备并立即 Upsert 至 `PGMemoryGraph`（联动支持同时绑定 `spec_01` 的 `device_ext_attrs` 与 `ssh_credential_id`）
- `PUT /api/v1/cmdb/devices/:device_uid`：更新手动纳管设备及锁定策略（路径参数统一经 `utils.NormalizeDeviceUID` 去 `device:` 前缀，避免冒号编码差异）
- `DELETE /api/v1/cmdb/devices/:device_uid`：删除手动纳管设备（仅允许删除 `source_mode != CONTROLLER` 的资产）
- `GET /api/v1/cmdb/devices/import-template`：下载标准 CSV 模板
- `POST /api/v1/cmdb/devices/import`：支持 `multipart/form-data`（CSV）或 `application/json` 批量导入，支持 `?dry_run=true` 仅做校验预览不落库

### 4.3 错误语义
- 沿用 `internal/api/response` 6 位错误码（`MM=06` 资产域），冻结 Go 常量名：
  - `400065` (`CodeManualCMDBBadRequest`)：CSV/JSON 格式非法、IP 格式不合法或单次导入超出上限（最大 2000 条）
  - `404065` (`CodeManualCMDBNotFound`)：指定手动设备不存在
  - `409065` (`CodeManualCMDBConflict`)：与已有设备序列号冲突且未开启 `overwrite=true`

### 4.4 SQL 契约
- 批量导入在单事务内执行 `INSERT INTO manual_cmdb_devices ... ON CONFLICT (device_uri) DO UPDATE`；`dry_run=true` 全程零写入数据库。

## 5. 行为语义

- **自动同步防覆盖合并协议（`SyncService.FullSync` 统一合入顺序）**：
  1. 与 `spec_10`/`spec_17` 对齐统一 `FullSync` 单次 `BulkCreate` 合并流水线顺序：`自动发现资源 (Controller/LLDP/SNMP)` → `合并 manual_cmdb_devices（受 locked_fields 保护）` → `合入 biz_services (CARRIES_BIZ)` → `叠加 MANUAL/JSON_IMPORT 锁定图层` → 原子 `BulkCreate`；
  2. 控制器同步出的 `Device` 集合与 `manual_cmdb_devices` 在 `SyncService` 层执行合并：
     - **纯手动设备**（控制器中不存在）：在 `FullSync` 清库重建时自动合并回 `PGMemoryGraph`，标记节点属性 `source_mode = "MANUAL"`，绝不被控制器全量同步抹除；
     - **双源重叠设备**（同一 `device_uri` 同时存在于控制器与手动表）：**默认以 `FullSync` 控制器权威数据优先**（`is_manual_locked` 默认 `FALSE`，全量刷新设备基础与动态字段）；仅当运维显式开启 `is_manual_locked = true` 或配置 `locked_fields`（如锁定 `["management_ip"]`）时，被锁定字段才以人工值为准不被覆盖；`device_ext_attrs`（机房/责任人/凭据绑定）保持独立侧表永不被 `FullSync` 冲掉；
- **批量导入逐行报错**：CSV/JSON 解析遇到非法 IP 或缺失必填列时，不直接中断首行报错，而是收集全部行级错误列表 `RowErrors: [{row, field, message}]` 一次性返回给前端高亮修正。

## 6. 任务清单（TDD 粒度）

- [ ] T1: 编写 `000024_manual_cmdb_devices.{up,down}.sql` 及 `internal/repository/manual_cmdb_repo.go` 与单测
- [ ] T2: 实现 `internal/service/cmdb_import_service.go`（CSV UTF-8 BOM 兼容、IP 校验、Dry-Run 预览）与单测
- [ ] T3: 修改 `internal/service/sync_service.go` 实现控制器数据与手动 CMDB 设备的防覆盖合并逻辑与单测
- [ ] T4: 实现 `internal/api/handlers/manual_cmdb.go` CRUD/导入/模板下载端点并挂载路由
- [ ] T5: 开发前端手动录入表单与批量导入向导组件（支持预览错误行后一键确认导入）

## 7. 文档同步

- [ ] `AGENTS.md` & `CLAUDE.md`：更新 V3 手动 CMDB 资产纳管与同步合并策略文档
- [ ] Swagger 注解（`@Router /api/v1/cmdb/devices`）更新
- [ ] `changelog/v5/spec/README.md`：`V3-1A` 勾选 `[x]`

## 8. 测试清单

| 测试点 | 落位 | 关键断言 |
|---|---|---|
| 手动设备在控制器 `FullSync` 后零丢失 | `internal/service/sync_service_test.go` | 控制器仅返回 2 台设备，手动表有 1 台 CE，全量同步后图中完整保留 3 台设备 |
| `locked_fields` 防覆盖保护 | `internal/service/sync_service_test.go` | 锁定 `management_ip` 后，控制器同步不同 IP 时仍保留人工锁定 IP，同时 `status` 正常更新 |
| CSV/JSON 批量导入 Dry-Run 与逐行错误聚合 | `internal/service/cmdb_import_service_test.go` | 含 2 行非法 IP + 3 行合法记录的 CSV 返回精确行号错误且 `dry_run=true` 时库表零写入 |
| 手动设备创建后实时同步至 `PGMemoryGraph` | `internal/api/handlers/manual_cmdb_test.go` | `POST /api/v1/cmdb/devices` 成功后立即 `GetNodeByURI` 命中 |

## 9. 验收门

- [ ] `go build ./... && go test -race ./internal/repository/... ./internal/service/... ./internal/api/handlers/...` 全绿
- [ ] `cd web && npm run lint && npm run build` 前端校验与构建零报错
- [ ] `000024` 迁移 up/down 可逆通过
- [ ] `golangci-lint run` 零新增告警
- [ ] §2 交付物逐项核对无遗漏，新增核心包覆盖率 `≥ 80%`
- [ ] 严禁引入任何 GPL / AGPL 协议代码或依赖

## 10. 可提交节点

- 建议 commit：`feat(cmdb): add manual device onboarding, CSV/JSON batch import and sync lock merge（spec 16，PR V3-1A）`
