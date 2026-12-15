# spec 08 | 告警治理增强 — 端口震荡防抖 (Flapping) 与割接维护期静默窗口

- **状态**：`冻结待实施`
- **篇号顺序**：08（预估工时：`1.5 人天`）
- **对应 PR**：`V1-3A`（见 `changelog/v5/spec/README.md` §2.1）
- **上位契约**：`设计文档/网络运维基础平台/02_告警防抖静默_IncidentHandler多路分发与InfluxDB语义查询详细设计.md` §1；`P2_PRD` §3.3
- **前置依赖**：`P2_spec_07_migrate_analysis_and_impact_engine`（`V1-2C`）、`P2_spec_16_manual_cmdb_device_and_batch_import`（按方案 1 迁移号承接 `000024`）
- **下游消费者**：`P2_spec_09`、`P2_spec_13`、`P2_spec_18`、`P2_spec_20`

## 1. 背景与范围

现有 `main` 分支的 `internal/alert/aggregator.go` 已具备指纹去重、静态规则过滤（Drop/Silence）及 Incident 收敛聚类能力，但面对真实骨干网运维中的两类高频噪声仍缺乏工程级兜底：
1. **光模块接触不良/BFD 闪断震荡（Flapping）**：同一端口 60 秒内反复 `Down -> Up -> Down`，现有逻辑仅递增 `FlapCount` 却不拦截中间的 `resolved` 恢复事件，导致告警列表与下游 AI 排障/P4 平台反复新建与关闭事件，造成 Token 与算力风暴；
2. **计划内割接/维护窗口静默（Maintenance Window）**：夜间设备割接或升级期间会产生大量预期告警，现有静态 `FilterRule` 缺乏按 `[start_time, end_time]` 自动启停的维护窗口管理能力。

本篇实现内存滑动窗口震荡防抖器 `FlappingSuppressor`、PG17 维护期静默表（`000025`）及维护期匹配器 `MaintenanceMatcher`、完整 CRUD API 与 React 维护窗口配置页面。

本篇**不包含**下游 `IncidentHandler` 插件化多路分发及外发 P4 Webhook（留给 `spec_09`）。

## 2. 本篇交付物表

| # | 交付物 | 落位（基于 `NetworkDigitalTwinPlatform main` 真实目录） | 类型 |
|---|---|---|---|
| 1 | 维护期静默窗口建表 + `incident_alerts` 扩展列 PG17 迁移脚本 | `internal/repository/migrations/000025_maintenance_windows.{up,down}.sql` | 新增 |
| 2 | 维护窗口仓储与 `AlertRepository` 新字段持久化读写（同步更新 `PGAlertRepository` 全部 6 处 SQL 与 `MemAlertRepository`） | `internal/repository/maintenance_repo.go` + `internal/repository/alert_repo.go` | 新增/修改 |
| 3 | 滑动窗口震荡防抖引擎 `FlappingSuppressor` 与 `FlappingConfig` 配置项 | `internal/alert/flapping.go` + `internal/config/config.go` + `configs/config.yaml` | 新增/修改 |
| 4 | 维护期窗口内存缓存与通配符匹配器 `MaintenanceMatcher` | `internal/alert/maintenance.go` | 新增 |
| 5 | `RawAlert/NormalizedAlert` 补齐 `Status`/`IsFlapping`/`Muted`、`Kafka` 解析、统一 `IncidentEventType` 与 `IngestWithEvents` 流水线 | `internal/alert/aggregator.go` + `internal/alert/types.go` + `internal/alert/adapter.go` | 修改 |
| 6 | 维护窗口 CRUD Gin Handler（变更同步触发 `MaintenanceMatcher.Refresh`）、错误码 `MM=08` 与路由注册 | `internal/api/handlers/maintenance.go` + `internal/api/response/response.go` + `internal/api/server.go` + `cmd/server/main.go` | 新增/修改 |
| 7 | 维护窗口管理前端页面、API 客户端与侧边栏导航接入 | `web/src/pages/MaintenanceWindows.tsx` + `web/src/api/maintenance.ts` + `web/src/App.tsx` + `web/src/components/Layout/AppLayout.tsx` | 新增/修改 |

## 3. 数据库设计

### 3.1 `maintenance_windows`
- **迁移落位**：`internal/repository/migrations/000025_maintenance_windows.up.sql` & `.down.sql`（PostgreSQL 17 + `golang-migrate`）
- **列清单**：
  - `id BIGSERIAL PRIMARY KEY`
  - `window_uid VARCHAR(64) NOT NULL UNIQUE`（格式 `mw_<uuid_short>`）
  - `title VARCHAR(128) NOT NULL`
  - `match_devices JSONB NOT NULL DEFAULT '[]'::jsonb`（设备主机名/序列号通配符数组，如 `["NJ-PE-*"]`）
  - `match_interfaces JSONB NOT NULL DEFAULT '[]'::jsonb`（接口名通配符数组，空数组表示整机静默）
  - `match_alert_names JSONB NOT NULL DEFAULT '[]'::jsonb`（告警名称通配符数组，空数组表示全部告警类型）
  - `start_time TIMESTAMPTZ(3) NOT NULL`
  - `end_time TIMESTAMPTZ(3) NOT NULL`（表级约束 `CHECK (end_time > start_time)`）
  - `enabled BOOLEAN NOT NULL DEFAULT TRUE`
  - `created_by VARCHAR(64) NOT NULL DEFAULT ''`
  - `created_at TIMESTAMPTZ(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3)`
  - `updated_at TIMESTAMPTZ(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3)`
- **索引**：`idx_maint_win_active ON maintenance_windows (enabled, start_time, end_time)`。

### 3.2 `incident_alerts` 扩展列（同属 `000025` 迁移）
- 为保障防抖与维护期静默状态在服务重启 `InitFromRepo` 预热后不丢失，`000025` 同步执行：
  - `ALTER TABLE incident_alerts ADD COLUMN IF NOT EXISTS status VARCHAR(16) NOT NULL DEFAULT 'firing'`；
  - `ALTER TABLE incident_alerts ADD COLUMN IF NOT EXISTS is_flapping BOOLEAN NOT NULL DEFAULT FALSE`；
  - `ALTER TABLE incident_alerts ADD COLUMN IF NOT EXISTS muted BOOLEAN NOT NULL DEFAULT FALSE`；
  - `ALTER TABLE incident_alerts ADD COLUMN IF NOT EXISTS muted_by_window VARCHAR(64) NOT NULL DEFAULT ''`；
- `.down.sql` 逆向安全 `DROP COLUMN IF EXISTS` 上述 4 列并 `DROP TABLE IF EXISTS maintenance_windows`。

## 4. 冻结契约

### 4.1 导出符号（Go 接口与核心方法签名）
- `alert.FlappingConfig`：`Enabled bool`、`WindowSeconds int`（默认 `60`）、`FlipThreshold int`（默认 `3`）、`CooldownSeconds int`（默认 `120`）
- `alert.NewFlappingSuppressor(cfg FlappingConfig) *FlappingSuppressor`
  - `Evaluate(fingerprint, status string, ts time.Time) FlappingDecision`（返回 `IsFlapping bool`、`FlapCount int`、`SuppressRecovery bool`、`ShouldTriggerDownstream bool`）
- `alert.MaintenanceWindow` 模型、`alert.MaintenanceWindowStore` 本地薄接口（由 `repository.MaintenanceRepository` 隐式实现，**严禁 `internal/alert` 导入 `internal/repository` 防止 Go 循环依赖**）及 `alert.NewMaintenanceMatcher(store MaintenanceWindowStore) *MaintenanceMatcher`
  - `Refresh(ctx context.Context) error`
  - `Match(norm *NormalizedAlert, ts time.Time) (matched bool, windowUID string)`
- `RawAlert`（`internal/alert/types.go`）新增字段：`Status string` (`json:"status,omitempty"`，留空默认 `"firing"`，支持 `"resolved"` 恢复事件；同步更新 `ParseKafkaAlertMessage` 识别恢复标识)；
- `NormalizedAlert`（`internal/alert/types.go`）新增字段（保持 JSON 向后兼容）：
  - `Status string` (`json:"status"`)
  - `IsFlapping bool` (`json:"is_flapping"`)
  - `Muted bool` (`json:"muted"`)
  - `MutedByWindow string` (`json:"muted_by_window,omitempty"`)
- `AlertAggregator` 新增方法（保留原 `Ingest` 签名兼容既有调用）与统一事件类型骨架（与 `spec_09` 共用，防类型偏移）：

```go
// internal/alert/types.go（统一事件类型，供 spec_08/09/13/14 复用）
type IncidentEventType string

const (
    EventIncidentCreated  IncidentEventType = "INCIDENT_CREATED"
    EventIncidentUpdated  IncidentEventType = "INCIDENT_UPDATED"
    EventIncidentResolved IncidentEventType = "INCIDENT_RESOLVED"
)

type IncidentDispatchItem struct {
    Incident       *Incident
    EventType      IncidentEventType // EventIncidentCreated | EventIncidentUpdated
    ShouldDispatch bool              // 同一批次命中同一 Incident 时：CREATED 优先覆盖 UPDATED，ShouldDispatch 做逻辑 OR 合并
}
```
  - `SetFlappingSuppressor(*FlappingSuppressor)`、`SetMaintenanceMatcher(*MaintenanceMatcher)`
  - `IngestWithEvents(rawAlerts []RawAlert) ([]*NormalizedAlert, []IncidentDispatchItem, error)`
- `FlappingSuppressor` 支持注入 `nowFn func() time.Time` 便于单测确定性推进时钟；维护窗口 CRUD 的 `created_by` 统一经 `currentUsername(c)`（`c.Get("currentUser")`）提取；前端路由冻结为 `/alerts/maintenance-windows` 并在 `AppLayout.tsx` `alerts-group` 菜单挂载。

### 4.2 路由契约与 MCP 工具契约
- `GET /api/v1/alerts/maintenance-windows`：分页查询维护窗口（支持 `?active_only=true`、`?keyword=`）
- `POST /api/v1/alerts/maintenance-windows`：创建维护窗口（返回 `201 Created`）
- `PUT /api/v1/alerts/maintenance-windows/:window_uid`：更新维护窗口（含启停与时间延期）
- `DELETE /api/v1/alerts/maintenance-windows/:window_uid`：删除维护窗口
- 响应信封统一使用 `response.OK` / `response.Created` / `response.Fail`。

### 4.3 错误语义
- 沿用 `internal/api/response` 6 位错误码（`MM=08 AlertHandler/Maintenance`），冻结 Go 常量名：
  - `400081` (`CodeMaintenanceBadRequest`)：维护窗口参数非法（`end_time <= start_time`、空标题或通配符语法错误）
  - `404081` (`CodeMaintenanceNotFound`)：指定 `window_uid` 的维护窗口不存在
  - `500081` (`CodeMaintenanceInternal`)：维护窗口持久化或缓存刷新失败

### 4.4 SQL 契约
- 使用 `pgx/v5` 参数化查询 `$1, $2...`；活跃窗口预热查询：`SELECT ... FROM maintenance_windows WHERE enabled = TRUE AND end_time > NOW() ORDER BY start_time ASC`；JSONB 空切片统一序列化为 `'[]'::jsonb`，出口严禁返回 `null`；
- **`alert_repo.go` 6 处 SQL 全覆盖**：`SaveIncidentsBatch`、`SaveAlertsBatch`（含 `incident_id` 非空与为空两段 SQL）、`ListAlertsPaged`（`FlappingOnly` 改为 `ia.is_flapping = TRUE OR ia.flap_count > 0`）、`GetIncident`、`ListIncidentsPaged` 及 `MemAlertRepository` 均须同步读写新增 4 列。

## 5. 行为语义

- **震荡防抖状态机（`FlappingSuppressor`）**：
  1. 按 `fingerprint` 维护滑动时间窗内的状态变更时间戳队列，每次 `Evaluate` 自动剔除早于 `ts - WindowSeconds` 的历史记录；
  2. **严格界定状态翻转（杜绝把持续硬中断误判为震荡）**：仅当同一 `fingerprint` 在 60 秒滑动窗口内发生实际状态跳变（`firing -> resolved` 或 `resolved -> firing`，或严重度跳变）累计达到 `>= 3` 次时进入 `isFlapping = true`；同态连续重复触发（`firing -> firing -> firing`）仅走去重计数 `Count++`，**绝不计入翻转次数**；
  3. **吞掉中间恢复抖动 & 非震荡 `resolved` 告警语义（已拍板）**：
     - 处于 `isFlapping == true` 态时，收到 `resolved` 恢复事件置 `SuppressRecovery = true`，不更新原告警为已恢复，也不影响关联 Incident；
     - **非震荡（`isFlapping == false`）的正常 `resolved` 告警到达时**：仅更新已有 `activeAlerts[fp].Status = "resolved"` 并持久化至 `incident_alerts`，**不新建 Incident、不自动关闭（Resolve）处于开启状态的 Incident**（Incident 统一等待人工或 SOP 确认后显式调用 Resolve 关闭）；
     - 协调既有 `aggregator.go:360-384`：由 `FlappingSuppressor` 统一驱动 `FlapCount` 与 `IsFlapping`，避免与旧去重分支重复自增 `FlapCount`；
  4. **升级节流**：首次进入震荡态时设置 `ShouldTriggerDownstream = true` 并在告警 `Labels` 写入 `flapping=true, flapping_count=N`；后续在 `WindowSeconds` 期内仅递增计数并落库，置 `ShouldTriggerDownstream = false` 防止风暴级联下游；直到连续超过 `CooldownSeconds`（默认 120s）无新翻转且收到恢复事件时自动退出震荡态；
- **维护期静默（`MaintenanceMatcher`）**：
  1. 匹配条件：`enabled == true` 且 `start_time <= ts <= end_time`，且 `match_devices`（使用 `path.Match` 大小写不敏感通配符）命中告警设备、`match_interfaces`（为空则全匹配）命中接口、`match_alert_names`（为空则全匹配）命中告警名；
  2. **留档但不外发**：命中维护窗口的告警标记 `norm.Muted = true`、`norm.MutedByWindow = window_uid` 及 `Labels["muted"]="true"`，仍完整持久化到 `incident_alerts` 供审计回溯，但**不触发 Incident 聚合与下游通知/RCA**；
  3. 维护窗口 CRUD 变更成功后立即同步触发 `MaintenanceMatcher.Refresh(ctx)` 使内存缓存秒级生效。

## 6. 任务清单（TDD 粒度）

- [ ] T1: 编写 `000025_maintenance_windows.{up,down}.sql` 及 `internal/repository/maintenance_repo.go` 与单测
- [ ] T2: 实现 `internal/alert/flapping.go` 及状态机边界单测（含时间注入 mock clock，避免 `time.Sleep`）
- [ ] T3: 实现 `internal/alert/maintenance.go` 通配符匹配器与单测
- [ ] T4: 改造 `internal/alert/aggregator.go`，将防抖与维护期静默嵌入 `Ingest` 流水线并确保向后兼容
- [ ] T5: 实现 `internal/api/handlers/maintenance.go`、挂载路由、完成 `cmd/server/main.go` 注入，并开发 `web/src/pages/MaintenanceWindows.tsx`

## 7. 文档同步

- [ ] `AGENTS.md` & `CLAUDE.md`：记录告警流水线新增的防抖与维护窗口阶段
- [ ] Swagger 注解（`@Router /api/v1/alerts/maintenance-windows`）更新
- [ ] `changelog/v5/spec/README.md`：`V1-3A` 勾选 `[x]`

## 8. 测试清单

| 测试点 | 落位 | 关键断言 |
|---|---|---|
| 60s 内 3 次 Down/Up 触发防抖与恢复抑制 | `internal/alert/flapping_test.go` | 第 3 次翻转进入 `IsFlapping=true`；随后到达的 `resolved` 被抑制且 `SuppressRecovery=true` |
| 震荡期升级节流与冷却恢复 | `internal/alert/flapping_test.go` | 震荡期间后续告警 `ShouldTriggerDownstream=false`；静默 120s 后收到 `resolved` 恢复正常态 |
| 维护窗口时间边界与通配符匹配 | `internal/alert/maintenance_test.go` | 设备 `NJ-PE-*` 匹配生效；未开始/已过期/禁用窗口不匹配；空接口列表匹配整机 |
| 静默告警留档但跳过 Incident 创建 | `internal/alert/aggregator_test.go` | `Ingest` 返回的 `normList` 包含该告警且 `Muted=true`，`incidents` 为空 |
| 维护窗口非法时间校验 (`400081`) | `internal/api/handlers/maintenance_test.go` | `end_time <= start_time` 返回 HTTP 400 且 `code == 400081` |

## 9. 验收门

- [ ] `go build ./... && go test -race ./internal/alert/... ./internal/repository/... ./internal/api/handlers/...` 全绿
- [ ] `cd web && npm run lint && npm run build` 前端校验与构建零报错
- [ ] `000025` 迁移 up/down 可逆通过
- [ ] `golangci-lint run` 零新增告警
- [ ] §2 交付物逐项核对无遗漏，新增核心包覆盖率 `≥ 80%`
- [ ] 响应信封与 `400081`/`404081` 错误码严格遵循 `internal/api/response`
- [ ] 严禁引入任何 GPL / AGPL 协议代码或依赖

## 10. 可提交节点

- 建议 commit：`feat(alert): add flapping suppressor and maintenance window muting（spec 08，PR V1-3A）`
