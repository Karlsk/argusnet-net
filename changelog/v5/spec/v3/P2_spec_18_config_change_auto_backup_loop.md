# spec 18 | V3 配置治理闭环 — 定时全网配置备份、SSH/Syslog 变更检测与配置漂移 Diff 告警

- **状态**：`冻结待实施`
- **篇号顺序**：18（预估工时：`1.0 人天`）
- **对应 PR**：`V3-1C`（见 `changelog/v5/spec/README.md` §2.3）
- **上位契约**：`设计文档/网络运维基础平台/00_P2_基于NetworkDigitalTwinPlatform演进总体技术架构设计.md` §4；`P2_PRD` §3.5 & §5
- **前置依赖**：`P2_spec_02_ssh_pool_whitelist_and_readonly_cli`（`V1-1B`）、`P2_spec_05_graphdb_typed_interface_and_pg_store`（强类型 `GraphDB`）、`P2_spec_08_alert_flapping_and_maintenance_window`（`alert.RawAlert.Status` 与维护窗静默）、`P2_spec_09_incident_handler_interface_and_p4_webhook`（`IncidentHandler`）
- **下游消费者**：P3 `VeriTwin` 离线基线配置拉取、P4 变更溯源排障

## 1. 背景与范围

现有 `main` 分支的 `internal/repository/device_config_repo.go` 已具备基于 SHA-256 内容哈希去重的配置版本库（`device_config_blobs` + `device_config_history`）以及配置 Diff 对比 API，但当前配置拉取仅挂靠在全量同步或控制器 `FetchCurrentConfig` 接口上。由于现网 SDN 控制器暂不支持实时推送配置变更事件，V1 阶段将该需求延后至 V3 实现。

本篇构建**不强依赖控制器事件推送的配置自动备份与漂移检测闭环**：
1. 优先复用控制器 `DeviceConfigFetcher`，并在无控制器或控制器未覆盖的设备上自动回退至 `spec_02` 的受控 SSH 网关执行只读 `display current-configuration` 拉取；
2. 提供定时全网配置基线轮询调度器（可配置 Cron/间隔与并发度限流）及轻量级 Syslog/Webhook 配置变更触发接收器（捕获华为 `SHELL/5/CMDRECORD` / `CFGMAN/5/CFGMAN_CFGCHANGED` 日志自动触发单机秒级增量备份）；
3. 当新拉取配置的 SHA-256 哈希与最新历史版本不一致时，自动落盘新版本、生成 Unified Diff 摘要并向 `AlertService` 投递一条 `ConfigDriftDetected` 事件，补齐配置审计闭环。

本篇**不包含**配置自动下发或一键回滚（严守 P2 变更写操作隔离与高危审批红线）。

## 2. 本篇交付物表

| # | 交付物 | 落位（基于 `NetworkDigitalTwinPlatform main` 真实目录） | 类型 |
|---|---|---|---|
| 1 | 双源配置采集器（Controller 优先 + `internal/bastion` 完整配置直拉模式）、降噪归一化器与 `SyncService.syncDeviceConfigsAsync` 哈希算法统一 | `internal/service/config_backup_service.go` + `internal/service/sync_service.go` + `internal/bastion/gateway.go` + `internal/bastion/whitelist.go` | 新增/修改 |
| 2 | 定时全网配置备份调度器 + 配置漂移 Diff 检测与告警注入 | `internal/service/config_backup_scheduler.go` | 新增 |
| 3 | 配置变更触发 Webhook（对接 Syslog 转发）、手动备份触发 API 与错误码 `MM=06` | `internal/api/handlers/config_backup.go` + `internal/api/response/response.go` + `internal/api/server.go` + `cmd/server/main.go` | 新增/修改 |
| 4 | 配置文件增加 `config_backup` 定时与漂移告警配置项 | `configs/config.yaml` + `internal/config/config.go` | 修改 |

## 3. 数据库设计

本篇无新增或修改数据表，完全复用既有 `device_config_blobs` 与 `device_config_history` 表（基于 SHA-256 哈希天然去重，配置无变更时仅更新采集心跳或零冗余写入）。

## 4. 冻结契约

### 4.1 导出符号（Go 接口与核心方法签名）
- `service.ConfigBackupConfig`：`Enabled bool`、`IntervalMinutes int`（默认 `360` 即每 6 小时）、`MaxConcurrency int`（默认 `10`）、`EmitDriftAlert bool`（默认 `true`）、`DriftAlertSeverity alert.Severity`（默认 `alert.SeverityWarning` 即 `"warning"`）
- `bastion.ExecRequest` 扩展**仅限 Go 进程内部调用的完整输出选项（必须标注 `json:"-"` 彻底禁止 HTTP/MCP 反序列化注入）**：`BypassExcerptTruncation bool` (`json:"-"`)、`OverrideExecTimeout time.Duration` (`json:"-"`)、`MaxReadBytes int` (`json:"-"`)，确保 `display current-configuration` 拉取 `30KB~200KB` 完整配置不被 `spec_02` 的 `8KB` AI Token 截断规则截断；超时放宽至 `30s`、读取上限放宽至 `2MB`；
- `service.readonlyCLIExecutor` 本地薄接口：`ExecReadonlyCLI(ctx context.Context, req bastion.ExecRequest) (*bastion.ExecResponse, error)`（由 `*bastion.Gateway` 隐式满足）
- `service.AlertIngester` 本地薄接口：`IngestAlerts(ctx context.Context, alerts []alert.RawAlert) ([]*alert.Incident, error)`（由 `*AlertService` 隐式满足，遵循 Interface-First 规范）
- `service.NewConfigBackupService(cfgRepo repository.DeviceConfigRepository, bastionExec readonlyCLIExecutor, registry *connector.ConnectorRegistry, gdb graph.GraphDB, ingester AlertIngester, cfg ConfigBackupConfig) *ConfigBackupService`
  - `BackupDevice(ctx context.Context, deviceURI, triggerReason string) (*ConfigBackupResult, error)`（内部基于既有 `github.com/pmezard/go-difflib/difflib` 生成 Unified Diff 摘要，返回 `Changed bool`、`OldHash`、`NewHash`、`DiffLinesAdded`、`DiffLinesRemoved`、`DiffPreview string`；若入参为 `management_ip` 则先查 `GraphDB.ListNodes(ctx, "default", "Device", 0, 0)` 反查出 `deviceURI` 与控制器 `peName`）
  - `BackupAll(ctx context.Context, triggerReason string) (*BatchBackupSummary, error)`
- `service.NormalizeConfigForHash(rawConfig string) string`（剔除设备动态时间戳头如 `!Last configuration was updated at ...`、页码提示与尾部空白；**哈希一致性红线**：同步改造 `SyncService.syncDeviceConfigsAsync` 使用同一 `NormalizeConfigForHash` 算哈希，且比对存量旧记录时若 `latest.Content != ""` 也对 `latest.Content` 归一化后比对，彻底杜绝全量同步与配置备份交替运行产生 100% 假漂移告警）。

### 4.2 路由契约与 MCP 工具契约
- `POST /api/v1/configs/backup/trigger`：手工触发全网或指定设备列表（`{"device_uris":[...]}`）立即执行配置备份与漂移比对（外部 SSH/控制器 5xx 返回前必须调用 `c.Set("skip_global_cb", true)` 防击穿全局熔断器）
- `POST /api/v1/configs/change-event`：接收来自外部 Syslog Collector（如 Vector/FluentBit 过滤 `CFGMAN_CFGCHANGED`，经 `X-API-Key` 通过既有 `middleware.Auth` 认证）或未来控制器的配置变更通知，按设备做 30s 防抖合并后异步触发单机增量备份
- `GET /api/v1/configs/backup/status`：返回最近一次全网备份任务统计（成功数、失败数、发生配置变更的设备清单与耗时）

### 4.3 错误语义
- 沿用 `internal/api/response` 6 位错误码（`MM=06` 资产/配置域），冻结 Go 常量名：
  - `400066` (`CodeConfigBackupBadRequest`)：变更事件缺少 `device_uri`/`management_ip` 或目标设备不在资产库中
  - `409066` (`CodeConfigBackupRunning`)：全网备份任务正在执行中（防止并发重复触发压垮设备控制面）

### 4.4 SQL 契约
- 复用 `repository.DeviceConfigRepository.GetLatestConfig` 与 `SaveConfig`；仅当归一化哈希与 `latest.ConfigHash` 不一致（或设备尚无历史基线）时才调用 `SaveConfig` 写入新历史记录，彻底防止历史表被无变更定时任务刷爆。

## 5. 行为语义

- **双通道采集与安全降噪**：
  1. 优先尝试从已注册的 `connector.DeviceConfigFetcher` 拉取配置；若未配置控制器或单台设备不在控制器范围内，自动通过 `internal/bastion` 完整配置直拉模式（`BypassExcerptTruncation = true, OverrideExecTimeout = 30s, MaxReadBytes = 2MB`）执行 `display current-configuration`（华为）或按厂商扩展白名单放行的 `show running-config`（Cisco/H3C）；
  2. 拉取完成后先经 `NormalizeConfigForHash` 剔除动态时钟/登录时间戳行再计算 SHA-256；同时对配置中的明文/可逆弱密码字段（如 `cipher %^%#...` 保留密文、若遇 `simple` 明文密码脱敏为 `***REDACTED***`）做安全脱敏后入库；
- **30 秒变更事件防抖**：工程师在设备 CLI 连续敲多条配置命令会产生多条 `CFGMAN_CFGCHANGED` Syslog，`POST /api/v1/configs/change-event` 对同一设备按 30s 防抖窗口合并为 1 次拉取，避免瞬间高频 SSH 冲击设备 CPU；
- **漂移自动联动告警总线**：检测到非首次基线的配置哈希变化且 `EmitDriftAlert == true` 时，按既有 `alert.RawAlert` 真实结构体字段构造 `alert.RawAlert{Source: "config_backup", Name: "ConfigDriftDetected", EntityName: deviceUID, EntityType: "Device", Severity: cfg.DriftAlertSeverity, Status: "firing", Description: diffSummary}` 送入 `AlertService.IngestAlerts`，自动享受维护期静默（割接窗口内的合法配置变更自动静默不误报！）与 `IncidentHandler` 多路通知。

## 6. 任务清单（TDD 粒度）

- [ ] T1: 编写 `internal/service/config_backup_service_test.go`，覆盖降噪归一化、哈希去重零冗余写入、双源回退与配置漂移触发 `AlertService`
- [ ] T2: 实现 `internal/service/config_backup_service.go` 与 `config_backup_scheduler.go`（带 semaphore 并发限流与 30s 防抖队列）
- [ ] T3: 实现 `internal/api/handlers/config_backup.go`、挂载路由并更新 `configs/config.yaml` 与 `cmd/server/main.go`
- [ ] T4: 补充与维护期静默联动的集成单测（割接窗口内配置漂移自动标 `Muted=true`）
- [ ] T5: 运行全量测试与 lint 验收

## 7. 文档同步

- [ ] `AGENTS.md` & `CLAUDE.md`：更新配置自动备份调度器与 Syslog 变更事件接入指南
- [ ] Swagger 注解更新
- [ ] `changelog/v5/spec/README.md`：`V3-1C` 勾选 `[x]`

## 8. 测试清单

| 测试点 | 落位 | 关键断言 |
|---|---|---|
| 动态时间戳行降噪归一化 | `internal/service/config_backup_service_test.go` | 仅 `!Last configuration was updated at` 时间变化时计算出的 SHA-256 完全相同，不产生新版本 |
| 真实配置变更触发落库与 `ConfigDriftDetected` 告警 | `internal/service/config_backup_service_test.go` | 新增一条静态路由后 `Changed=true`，写入新历史记录并产出带 Diff 摘要的告警 |
| 控制器失败自动回退至 `bastion` SSH 采集 | `internal/service/config_backup_service_test.go` | Mock Controller 返回不支持时无缝回退 SSH 拉取并成功保存 |
| 30s 变更事件防抖合并 | `internal/service/config_backup_scheduler_test.go` | 5 秒内连续上报 5 次同设备变更事件，仅触发 1 次 SSH 拉取 |
| 并发全网备份冲突保护 (`409066`) | `internal/api/handlers/config_backup_test.go` | 正在执行全网备份时再次调用返回 HTTP 409 且 `code == 409066` |

## 9. 验收门

- [ ] `go build ./... && go test -race ./internal/service/... ./internal/api/handlers/...` 全绿
- [ ] `golangci-lint run` 零新增告警
- [ ] §2 交付物逐项核对无遗漏，新增核心包覆盖率 `≥ 80%`
- [ ] 确认只读配置采集完全复用 `spec_02` 只读白名单，未引入任何写配置命令
- [ ] 严禁引入任何 GPL / AGPL 协议代码或依赖

## 10. 可提交节点

- 建议 commit：`feat(config): add scheduled and event-driven config backup loop with drift detection（spec 18，PR V3-1C）`
