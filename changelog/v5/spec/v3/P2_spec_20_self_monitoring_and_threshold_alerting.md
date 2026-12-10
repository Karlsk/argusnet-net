# spec 20 | V3 主动监控与自观测 — 主动 SNMP/Telemetry 指标采集、动态阈值告警引擎与平台自监控看板

- **状态**：`冻结待实施`
- **篇号顺序**：20（预估工时：`1.5 人天`）
- **对应 PR**：`V3-1E`（见 `changelog/v5/spec/README.md` §2.3）
- **上位契约**：`设计文档/网络运维基础平台/00_P2_基于NetworkDigitalTwinPlatform演进总体技术架构设计.md` §4；`P2_PRD` §3.5 & §5
- **前置依赖**：`P2_spec_02_ssh_pool_whitelist_and_readonly_cli`（`bastion/pool.go`）、`P2_spec_05_graphdb_typed_interface_and_pg_store`（`PGMemoryGraph`）、`P2_spec_08_alert_flapping_and_maintenance_window`（`alert.RawAlert.Status`）、`P2_spec_14_handler_retry_outbox_and_dlq`（`IncidentOutboxRepository.CountByStatus`）、`P2_spec_19_controller_decouple_lldp_and_snmp_connector`（`V3-1D`）
- **下游消费者**：无（P2 V3 阶段收官篇）

## 1. 背景与范围

在 V1/V2 阶段，P2 被动消费存量 Kafka/控制器告警并只读查询既有 InfluxDB 1.8。在脱离原控制器环境独立部署（如高校科研网、华为园区网、客户 POC 机房）时，客户往往没有现成的网络性能采集器与阈值告警引擎，同时运维团队也需要监控 **P2 平台自身健康状态**（PGMemoryGraph 内存/节点数、同步任务延迟、SSH 连接池占用、Outbox 积压与死信数、采集器成功率）。

本篇补齐 P2 独立闭环的最后一块拼图：
1. 在 PG17 新增阈值告警规则表 `alert_threshold_rules`（`000029`）；
2. 实现轻量级主动 SNMP 周期性能采集器（采集 CPU、内存、接口速率、错包/丢包与光功率）及可选回写 InfluxDB/内存环形缓冲，并通过**连续 N 次超限评估引擎**生成标准 `alert.RawAlert` 注入现有 `AlertService` 流水线（无缝复用防抖、静默、聚合、内置 RCA、P4 外发与 IM 通知）；
3. 暴露 Prometheus 标准格式 `/metrics` 端点（或受鉴权保护的 `/api/v1/system/self-health` JSON 端点）与前端 P2 平台自监控健康看板。

本篇**不包含**自研时序数据库存储引擎（复用既有 InfluxDB 或仅保留最近 24h 轻量化内存/PG 聚合摘要）。

## 2. 本篇交付物表

| # | 交付物 | 落位（基于 `NetworkDigitalTwinPlatform main` 真实目录） | 类型 |
|---|---|---|---|
| 1 | 动态阈值告警规则 PG17 迁移脚本 | `internal/repository/migrations/000029_alert_threshold_rules.{up,down}.sql` | 新增 |
| 2 | `ThresholdRuleRepository` 接口与 PG17 实现 | `internal/repository/threshold_rule_repo.go` | 新增 |
| 3 | 主动 SNMP 指标轮询器与连续超限阈值评估引擎（含自动恢复 `resolved` 生成） | `internal/monitor/poller.go` + `internal/monitor/evaluator.go` | 新增 |
| 4 | P2 平台自监控指标收集器（向既有 Prometheus `/metrics` 注册自定义 Collector + 补齐 `bastion` 连接池指标方法） | `internal/monitor/self_metrics.go` + `internal/bastion/pool.go` | 新增/修改 |
| 5 | 阈值规则 CRUD 与自监控健康 API Handler、配置项 (`monitor.active_poller`)、错误码 `MM=08` 与路由挂载 | `internal/api/handlers/monitor.go` + `internal/api/response/response.go` + `internal/api/server.go` + `internal/config/config.go` + `configs/config.yaml` + `cmd/server/main.go` | 新增/修改 |
| 6 | 前端阈值规则管理、平台自监控健康看板页面、API 客户端与侧边栏导航接入 | `web/src/pages/SystemSelfMonitor.tsx` + `web/src/api/monitor.ts` + `web/src/App.tsx` + `web/src/components/Layout/AppLayout.tsx` | 新增/修改 |

## 3. 数据库设计

### 3.1 `alert_threshold_rules`
- **迁移落位**：`internal/repository/migrations/000029_alert_threshold_rules.up.sql` & `.down.sql`（PostgreSQL 17 + `golang-migrate`）
- **列清单**：
  - `id BIGSERIAL PRIMARY KEY`
  - `rule_uid VARCHAR(64) NOT NULL UNIQUE`
  - `name VARCHAR(128) NOT NULL`
  - `metric_key VARCHAR(64) NOT NULL`（枚举：`cpu_usage_pct` | `mem_usage_pct` | `if_util_pct` | `if_crc_delta` | `if_discard_delta` | `optical_rx_dbm` | `device_unreachable`）
  - `device_pattern VARCHAR(128) NOT NULL DEFAULT '*'`（设备通配符）
  - `interface_pattern VARCHAR(128) NOT NULL DEFAULT '*'`
  - `operator VARCHAR(8) NOT NULL`（`>` | `>=` | `<` | `<=`）
  - `threshold_value DOUBLE PRECISION NOT NULL`
  - `for_consecutive_polls INT NOT NULL DEFAULT 3`（连续 N 个采集周期超限才触发，防瞬时毛刺）
  - `severity VARCHAR(16) NOT NULL DEFAULT 'major'`（枚举对齐 `alert.Severity` 全小写：`'critical'` | `'major'` | `'minor'` | `'warning'`）
  - `enabled BOOLEAN NOT NULL DEFAULT TRUE`
  - `created_by VARCHAR(64) NOT NULL DEFAULT ''`
  - `created_at TIMESTAMPTZ(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3)`
  - `updated_at TIMESTAMPTZ(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3)`
- **索引**：`idx_threshold_rules_metric_enabled ON alert_threshold_rules (metric_key, enabled)`。

## 4. 冻结契约

### 4.1 导出符号（Go 接口与核心方法签名）
- `monitor.MetricSample`：`DeviceURI string`、`InterfaceName string`、`MetricKey string`、`Value float64`、`CollectedAt time.Time`
- `monitor.NewThresholdEvaluator(rules []repository.ThresholdRule) *ThresholdEvaluator`
  - `Evaluate(sample MetricSample) []alert.RawAlert`（内部按 `(rule_uid, device_uri, interface)` 维护连续超限计数与 firing 状态；达标触发 `firing` 告警，恢复正常时自动产出 `resolved` 恢复事件）
  - `ReloadRules(rules []repository.ThresholdRule)`
- `monitor.AlertIngester` 薄接口：`IngestAlerts(ctx context.Context, alerts []alert.RawAlert) ([]*alert.Incident, error)`（由 `*service.AlertService` 隐式满足，避免 `internal/monitor` 直接依赖 `internal/service` 引发循环导入）
- `monitor.NewActivePoller(cfg PollerConfig, collector SampleCollector, evaluator *ThresholdEvaluator, ingester AlertIngester) *ActivePoller`
  - `Start(ctx context.Context)` / `Stop(ctx context.Context) error`
- `bastion.PoolStats` 与 `(*Gateway).Stats() PoolStats`（由 `internal/bastion/pool.go` 暴露），`monitor.NewSelfHealthCollector(gdb graph.GraphDB, pgPool PGPoolStatProvider, bastionStats bastion.PoolStatsProvider, outboxRepo OutboxCountProvider, syncLogRepo repository.SyncLogRepository, poller PollerHealthProvider) *SelfHealthCollector`（补齐 PG 连接池与 ActivePoller 心跳提供者，并使用 `spec_14` 新增的轻量 `CountByStatus(ctx)` 严守 2s SLA）
  - `Collect(ctx context.Context) *SelfHealthSnapshot`（JSON 冻结顶层字段：`overall_status` (`HEALTHY|DEGRADED|UNHEALTHY`)、`collected_at`、`runtime` (`goroutines`/`heap_mb`)、`pg_pool`、`graph`、`bastion_pool`、`outbox` (`pending`/`retry_wait`/`dead_letter`)、`sync`、`poller`、`components`）
  - `RegisterPrometheusMetrics(reg prometheus.Registerer)`（沿用既有 `internal/observability/metrics.go` 的 `ndt_*` 前缀规范，复用既有 `ndt_pg_pool_connections` 与 `ndt_snapshot_active_count` 不重复注册，新增 `ndt_graph_nodes_total`、`ndt_graph_relations_total`、`ndt_bastion_pool_active`、`ndt_outbox_dlq_total`；**严禁重复在 Gin 上注册 `GET /metrics` 防止与既有 `server.go:55` 冲突 Panic**）
- 前端路由冻结为 `/system/self-monitor`（挂载于 `AppLayout.tsx`）；规则 `created_by` 经 `currentUsername(c)` 提取。

### 4.2 路由契约与 MCP 工具契约
- `GET /api/v1/alerts/threshold-rules`、`POST /api/v1/alerts/threshold-rules`、`PUT /api/v1/alerts/threshold-rules/:rule_uid`、`DELETE /api/v1/alerts/threshold-rules/:rule_uid`：阈值告警规则管理（统一归入 `/api/v1/alerts/` 域，彻底避开既有 `GET /api/v1/monitor/:connector/:query_type` 路由前缀冲突；变更后即时热加载至 `ThresholdEvaluator`）
- `GET /api/v1/system/self-health`：返回 P2 平台自监控结构化 JSON（含 Go 运行时 Goroutines/HeapMB、PG17 连接池状态、`PGMemoryGraph` 节点/边/活跃快照数、SSH 池活跃连接与拒绝数、Outbox 待发/死信积压数、最近同步状态与耗时、主动采集器心跳）
- **既有 `GET /metrics` 复用**：直接通过 `prometheus.DefaultRegisterer` 输出新增的 `ndt_graph_nodes_total`、`ndt_graph_relations_total`、`ndt_bastion_pool_active`、`ndt_outbox_dlq_total` 等自监控指标（沿用既有 `ndt_*` 前缀并避免与 `ndt_pg_pool_connections`/`ndt_snapshot_active_count` 重复注册），不新增重复 HTTP 路由。

### 4.3 错误语义
- 沿用 `internal/api/response` 6 位错误码（`MM=08 AlertHandler/Monitor`），冻结 Go 常量名：
  - `400085` (`CodeThresholdRuleBadRequest`)：`metric_key` 不在允许枚举内、`operator` 非法或 `for_consecutive_polls < 1`
  - `404085` (`CodeThresholdRuleNotFound`)：`rule_uid` 不存在

### 4.4 SQL 契约
- 使用 `pgx/v5` 参数化查询；`SelfHealthCollector` 对 Outbox 积压与同步状态查询设置 `2s` 子超时，单个统计项查询异常时降级标注 `component_status: "DEGRADED"`，不导致整页 500 报错。

## 5. 行为语义

- **防毛刺与自动恢复闭环**：
  1. 对同一 `(rule_uid, device_uri, interface)`，仅当连续 `for_consecutive_polls` 次采样满足 `value <op> threshold_value` 时才从 `OK -> FIRING` 并产出告警送入 `AlertService`；
  2. 一旦中间出现正常值则清零连续计数；若之前处于 `FIRING` 状态且连续 2 次恢复正常（回滞防抖），则自动产出 `Status = "resolved"` 恢复告警送入 `AlertService`（严格遵循 `spec_08` 已拍板语义：更新对应 `incident_alerts.status = "resolved"`，保留 Incident 等待人工/SOP 确认后再 Resolve）；
  3. 针对接口速率/错包等 64-bit Counter（`ifHCInOctets` / `ifInErrors`），在采集器内存中保存上次样本自动计算差值与速率，并正确处理设备重启导致的计数器回绕（counter reset）；
- **默认关闭可控启停**：在已有存量 InfluxDB + 外部监控体系的骨干网环境中，可通过 `configs/config.yaml` 设置 `monitor.active_poller.enabled: false` 零开销关闭主动轮询，而**平台自监控看板（`/api/v1/system/self-health`）默认始终开启**；
- **组件级健康判定**：若 PG17 不可达或 Outbox 死信数持续上涨或最近 3 次全量同步均失败，自监控摘要自动标记 `overall_status = "DEGRADED" / "UNHEALTHY"`。

## 6. 任务清单（TDD 粒度）

- [ ] T1: 编写 `000029_alert_threshold_rules.{up,down}.sql` 及 `internal/repository/threshold_rule_repo.go` 与单测
- [ ] T2: 实现 `internal/monitor/evaluator.go`（连续 N 次判定、恢复回滞、规则热更新）与完整边界单测
- [ ] T3: 实现 `internal/monitor/poller.go`（SNMP 周期采集 + 计数器差值速率计算）与 `internal/monitor/self_metrics.go`
- [ ] T4: 实现 `internal/api/handlers/monitor.go`、挂载 `/api/v1/alerts/threshold-rules` 与 `/api/v1/system/self-health`，并向既有 Prometheus 注册表注册自监控指标（不重复注册 `/metrics`）
- [ ] T5: 开发 `web/src/pages/SystemSelfMonitor.tsx` 平台自监控仪表盘与阈值告警规则配置页

## 7. 文档同步

- [ ] `AGENTS.md` & `CLAUDE.md`：更新 V3 主动阈值监控与平台自监控运维手册
- [ ] Swagger 注解更新
- [ ] `changelog/v5/spec/README.md`：`V3-1E` 勾选 `[x]`

## 8. 测试清单

| 测试点 | 落位 | 关键断言 |
|---|---|---|
| 连续 N 次超限触发与毛刺过滤 | `internal/monitor/evaluator_test.go` | `for_consecutive_polls=3` 时，连续 2 次超限 + 1 次正常不触发；连续 3 次超限准确产出 1 条 `firing` |
| 自动恢复与防抖回滞 | `internal/monitor/evaluator_test.go` | `FIRING` 态连续 2 次正常后产出 1 条 `resolved` 告警并复位状态 |
| 64-bit Counter 速率计算与设备重启归零容错 | `internal/monitor/poller_test.go` | 当前计数小于上次计数时丢弃该周期差值而不产生负数或超大尖刺 |
| `SelfHealthCollector` 聚合与单组件降级 | `internal/monitor/self_metrics_test.go` | 正常时返回 `HEALTHY` 与完整图/池/Outbox 指标；Outbox 超时时返回 `DEGRADED` 不崩溃 |
| 阈值规则非法参数 (`400085`) 与热更新 | `internal/api/handlers/monitor_test.go` | 非法 `metric_key` 返回 HTTP 400 + `400085`；更新阈值后立即按新值评估 |

## 9. 验收门

- [ ] `go build ./... && go test -race ./internal/monitor/... ./internal/repository/... ./internal/api/handlers/...` 全绿
- [ ] `cd web && npm run lint && npm run build` 前端校验与构建零报错
- [ ] `000029` 迁移 up/down 可逆通过
- [ ] `golangci-lint run` 零新增告警
- [ ] §2 交付物逐项核对无遗漏，新增核心包覆盖率 `≥ 80%`
- [ ] 响应信封与 `400085`/`404085` 错误码严格遵循 `internal/api/response`
- [ ] 严禁引入任何 GPL / AGPL 协议代码或依赖

## 10. 可提交节点

- 建议 commit：`feat(monitor): add active SNMP threshold alerting engine and platform self-health dashboard（spec 20，PR V3-1E）`
