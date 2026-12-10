# spec 12 | 时序遥测语义化 — InfluxDB 1.8 骨干网语义查询模板补全与 AI MCP 摘要工具

- **状态**：`冻结待实施`
- **篇号顺序**：12（预估工时：`1.0 人天`）
- **对应 PR**：`V1-4C`（见 `changelog/v5/spec/README.md` §2.1）
- **上位契约**：`设计文档/网络运维基础平台/02_告警防抖静默_IncidentHandler多路分发与InfluxDB语义查询详细设计.md` §3；`P2_PRD` §3.4
- **前置依赖**：`P2_spec_02_ssh_pool_whitelist_and_readonly_cli`（依赖 `circuitbreaker.go` `skip_global_cb` 与 `MCPOption`）
- **下游消费者**：P2 内置 RCA 引擎、P4 `CortexOps` 遥测取证子 Agent

## 1. 背景与范围

现有 `main` 分支的 `internal/provider/influxdb.go` 与 `internal/api/handlers/metrics.go` 已对接存量 InfluxDB 1.8/2.x 并映射了 `dev_cpu_monitor`、`dev_mem_monitor`、`dev_temp_monitor`、`xr_intf_stats`、`pe_link_stats`、`port_physical_stats`、`te_tunnel_stats`、`telemetry_twamp` 等真实骨干网表结构，但存在两大面向 AI 诊断的痛点：
1. 现有 `GET /api/v1/metrics/query` 一次仅查单个 metric 并返回全部原始时序数组，面对 6h/24h 查询易返回数百上千个采样点，直接撑爆 LLM 上下文窗口；
2. 缺乏骨干网高频排障场景的**多指标联合语义模板**（如光模块收发光功率 + 偏置电流劣化斜率、接口 CRC 错包 + 丢包增量 + 突发尖刺、SRv6 隧道时延/丢包/流量骤降检测）。

本篇在既有 `InfluxClient` 与 `MetricsHandler` 基础上扩展 4 个骨干网语义查询模板与统计摘要引擎，暴露 `POST /api/v1/metrics/semantic-query` 及 MCP 工具 `query_network_telemetry_metrics`，确保防 InfluxQL 注入与极简 Token 消耗。

本篇**不包含**主动 SNMP 采集器或阈值告警规则引擎（留给 V3 `spec_20`）。

## 2. 本篇交付物表

| # | 交付物 | 落位（基于 `NetworkDigitalTwinPlatform main` 真实目录） | 类型 |
|---|---|---|---|
| 1 | 4 个骨干网语义查询模板构建器（含严格白名单防注入）与统计摘要算法 | `internal/provider/influxdb_semantic.go` | 新增 |
| 2 | `InfluxClient` 扩展支持接口维度标签与多字段聚合查询 + 动态 Provider 桥接服务 `MetricsSemanticService` | `internal/provider/influxdb.go` + `internal/service/metrics_semantic_service.go` | 修改/新增 |
| 3 | `POST /api/v1/metrics/semantic-query` Handler、错误码 `MM=07`、字段映射配置结构体/覆写与路由挂载 | `internal/api/handlers/metrics.go` + `internal/api/response/response.go` + `internal/api/server.go` + `internal/config/config.go` + `configs/config.yaml` | 修改 |
| 4 | MCP 工具 `query_network_telemetry_metrics` 注册与前端工具目录同步（含两端单测更新） | `internal/mcp/tools.go` + `internal/mcp/registry.go` + `internal/mcp/mcp_test.go` + `internal/api/handlers/mcp.go` + `internal/api/handlers/mcp_test.go` + `cmd/server/main.go` | 修改 |

## 3. 数据库设计

本篇无新增或修改 PG17 数据表（只读查询存量 InfluxDB 1.8/2.x）。

## 4. 冻结契约

### 4.1 导出符号（Go 接口与核心方法签名）
```go
// internal/provider/influxdb_semantic.go
type SemanticTemplateType string

const (
    TemplateIfOpticalPower   SemanticTemplateType = "IF_OPTICAL_POWER"
    TemplateIfCRCAndDiscards SemanticTemplateType = "IF_CRC_AND_DISCARDS"
    TemplateSRv6TunnelQuality SemanticTemplateType = "SRV6_TUNNEL_QUALITY"
    TemplateDeviceSystemHealth SemanticTemplateType = "DEVICE_SYSTEM_HEALTH"
)

type SemanticQueryRequest struct {
    TemplateType SemanticTemplateType `json:"template_type"`
    Device       string               `json:"device"`
    Interface    string               `json:"interface,omitempty"`
    TunnelName   string               `json:"tunnel_name,omitempty"`
    TimeRange    string               `json:"time_range"` // 仅允许 "15m"|"30m"|"1h"|"6h"|"12h"|"24h"|"7d"，默认 "1h"
    IncludeSeries bool                `json:"include_series,omitempty"` // 默认 false，省 AI Token
}

type AnomalyEvent struct {
    Timestamp time.Time `json:"timestamp"`
    Metric    string    `json:"metric"`
    Value     float64   `json:"value"`
    Reason    string    `json:"reason"`
}

type SemanticQueryResult struct {
    TemplateType SemanticTemplateType           `json:"template_type"`
    Target       string                         `json:"target"`
    TimeRange    string                         `json:"time_range"`
    Status       string                         `json:"status"` // "NORMAL" | "WARNING" | "CRITICAL" | "NO_DATA"
    SummaryText  string                         `json:"summary_text"` // 一句话中文诊断摘要
    Metrics      map[string]any                 `json:"metrics"`      // 强类型统计摘要（见 §5）
    Anomalies    []AnomalyEvent                 `json:"anomalies"`    // 最多保留 Top 5 异常时间点（空为 []）
    Warnings     []string                       `json:"warnings,omitempty"` // 辅助子字段缺失或局部降级提示
    Series       map[string][]MetricDataPoint   `json:"series,omitempty"` // 仅 IncludeSeries=true 时返回
}
```
- `(*InfluxClient).ExecuteSemanticQuery(ctx context.Context, req SemanticQueryRequest) (*SemanticQueryResult, error)`
- `service.NewMetricsSemanticService(providerRepo repository.ProviderRepository, overrides config.InfluxSemanticConfig) *MetricsSemanticService`（动态读取当前启用的 InfluxDB `DataProvider` 并构造 `InfluxClient`，同时供 `MetricsHandler` 与 `mcp.WithMetricsSemantic(svc)` 复用；`WithMetricsSemantic` 遵循非 nil 条件注册约定）。

### 4.2 路由契约与 MCP 工具契约
- `POST /api/v1/metrics/semantic-query`：接收 `SemanticQueryRequest`，通过 `response.OK(c, result)` 返回精简 `SemanticQueryResult`；
- **MCP 工具**：`query_network_telemetry_metrics`（通过 `mcp.WithMetricsSemantic(svc)` 选项注入 `NewNetworkTwinServer`，与 `spec_02`/`spec_11` 并行零冲突）
  - Input：`template_type`、`device`、`interface`、`tunnel_name`、`time_range`；
  - Output：精简 `SemanticQueryResult`（强制 `IncludeSeries = false`，单次输出控制在 `< 800 tokens`）。

### 4.3 错误语义
- 沿用 `internal/api/response` 6 位错误码（`MM=07 Graph/VPN & Telemetry`），冻结 Go 常量名：
  - `400073` (`CodeMetricsSemanticBadRequest`)：`template_type` 不在 4 个白名单内、`time_range` 非法，或 `device`/`interface`/`tunnel_name` 含非法字符（防 InfluxQL 注入）
  - `503073` (`CodeMetricsProviderUnavailable`)：未配置启用的 InfluxDB Provider 或 InfluxDB 实例不可达（返回前同步设置 `c.Set("skip_global_cb", true)`，避免外部 InfluxDB 抖动触发 P2 全站 `SharedCB` 熔断器导致拓扑与告警接口 503）

### 4.4 SQL / InfluxQL 契约（含华为接口 `/` 安全转义骨架）
- **严格防注入白名单**：`time_range` 仅允许 `^(15m|30m|1h|6h|12h|24h|7d)$`；华为接口名合法包含 `/`（如 `100GE1/0/1`），`sanitizeInfluxTagValue` 必须放行 `[A-Za-z0-9._:/-]` 并严禁 `'`/`"`/`\`/`;`/空白/控制字符，拼接 `=~ /(?i).../` 正则子句时必须将 `/` 转义为 `\/`：

```go
var safeInfluxTagRe = regexp.MustCompile(`^[A-Za-z0-9._:/-]+$`)
func sanitizeInfluxTagValue(v string) (string, error) {
    if v == "" || !safeInfluxTagRe.MatchString(v) { return "", ErrInvalidTagValue }
    return v, nil
}
func escapeInfluxRegex(v string) (string, error) {
    s, err := sanitizeInfluxTagValue(v)
    if err != nil { return "", err }
    return strings.ReplaceAll(s, "/", `\/`), nil
}
```
- 保留既有 `telemetry_twamp` 溢出哨兵值（`>= 100000000` 或 `< 0`）过滤逻辑与微秒转毫秒（`> 100` 除以 `1000.0`）、字节转 Mbps（`val * 8 / 1e6`）换算规则（与 `handlers/metrics.go:207-213` 保持一致）。

## 5. 行为语义

4 个骨干网语义模板的计算与判定规则：
1. **`IF_OPTICAL_POWER`**（查 `port_physical_stats` 的 `rx_power`、`tx_power`、`bias_current`）：
   - 返回 `latest_rx_dbm`、`min_rx_dbm`、`avg_rx_dbm`、`latest_tx_dbm`、`is_below_alarm_threshold`（默认 `< -18.0 dBm` 为告警，`< -24.0 dBm` 为严重）、`degradation_slope_per_hour`（线性回归估算每小时劣化 dB 数）；
2. **`IF_CRC_AND_DISCARDS`**（查 `xr_intf_stats` 的 `in_crc_errors`、`in_discards`、`out_discards`、`byte_in`、`byte_out`）：
   - 返回 `crc_delta_total`（窗内增量而非原始累积计数器，自动处理计数器归零翻转）、`discard_delta_total`、`peak_in_mbps`、`peak_out_mbps`、`burst_spike_detected`（峰值 `> 3 * avg`）；
3. **`SRV6_TUNNEL_QUALITY`**（查 `te_tunnel_stats` 与 `pe_link_stats`/`telemetry_twamp`）：
   - 返回 `avg_delay_ms`、`max_delay_ms`、`packet_loss_pct`、`latest_bps_mbps`、`traffic_drop_detected`（最新值较窗内均值骤降 `> 60%`）、`drop_start_time`；
4. **`DEVICE_SYSTEM_HEALTH`**（联合查 `dev_cpu_monitor`、`dev_mem_monitor`、`dev_temp_monitor`）：
   - 返回 `latest_cpu_pct`、`peak_cpu_pct`、`latest_mem_pct`、`max_temp_c`，任一超阈值自动设置 `Status = "WARNING" / "CRITICAL"`；
- **字段映射可配置覆写与子字段缺失局部降级**：支持在 `configs/config.yaml` 中按模板覆写 `measurement`/`field` 名（适配现网 Telegraf/采集器版本差异）；当同一模板内某个辅助子字段（如 `bias_current`、`in_crc_errors`）在 InfluxDB 返回 `field not found` 时，仅跳过该子指标并在返回体 `warnings[]` 记录缺失提示，绝不导致整个模板查询报错失败；
- **无数据优雅降级**：若目标在 InfluxDB 无采样点，不回退假数据（Mock），准确返回 `Status = "NO_DATA"` 与空 `Anomalies: []`。

## 6. 任务清单（TDD 粒度）

- [ ] T1: 编写 `internal/provider/influxdb_semantic_test.go`（使用 `httptest.NewServer` 模拟 InfluxDB 1.8 JSON 响应），覆盖 4 大模板数学统计、溢出哨兵过滤、计数器翻转与注入攻击拦截
- [ ] T2: 实现 `internal/provider/influxdb_semantic.go` 与 `internal/provider/influxdb.go` 接口标签过滤增强
- [ ] T3: 在 `internal/api/handlers/metrics.go` 新增 `SemanticQuery` Handler 并在 `internal/api/server.go` 挂载 `POST /api/v1/metrics/semantic-query`
- [ ] T4: 在 `internal/mcp/tools.go`、`internal/mcp/registry.go` 与 `internal/api/handlers/mcp.go` 注册 `query_network_telemetry_metrics` 工具并补充单测
- [ ] T5: 运行 `go build ./... && go test -race ./... && golangci-lint run` 验收

## 7. 文档同步

- [ ] `AGENTS.md` & `CLAUDE.md`：更新 MCP 工具清单（新增 `query_network_telemetry_metrics`）及 InfluxDB 语义模板表
- [ ] Swagger 注解（`@Router /api/v1/metrics/semantic-query`）更新
- [ ] `changelog/v5/spec/README.md`：`V1-4C` 勾选 `[x]`

## 8. 测试清单

| 测试点 | 落位 | 关键断言 |
|---|---|---|
| `IF_OPTICAL_POWER` 光衰斜率与阈值判定 | `internal/provider/influxdb_semantic_test.go` | 持续下降序列准确检出 `degradation_slope_per_hour < 0` 且低于 `-18 dBm` 触发 `WARNING` |
| `IF_CRC_AND_DISCARDS` 计数器增量与翻转处理 | `internal/provider/influxdb_semantic_test.go` | 正确计算增量总和并检出 `burst_spike_detected = true` |
| `SRV6_TUNNEL_QUALITY` 流量骤降与 TWAMP 哨兵过滤 | `internal/provider/influxdb_semantic_test.go` | 忽略 `18446744073709552000` 哨兵值；流量跌落 70% 时准确输出 `drop_start_time` |
| InfluxQL 注入攻击拦截 | `internal/provider/influxdb_semantic_test.go` | `device: "R01'; DROP DATABASE telegraf;--"` 被直接拒返错误，不发出 HTTP 请求 |
| MCP 工具与 REST 端点联合测试 | `internal/api/handlers/metrics_test.go` + `internal/mcp/mcp_test.go` | `IncludeSeries=false` 时不返回原始点数组；非法模板返 `400073` |

## 9. 验收门

- [ ] `go build ./... && go test -race ./internal/provider/... ./internal/api/handlers/... ./internal/mcp/...` 全绿
- [ ] `golangci-lint run` 零新增告警
- [ ] §2 交付物逐项核对无遗漏，新增核心包覆盖率 `≥ 80%`
- [ ] 响应信封与 `400073`/`503073` 错误码严格遵循 `internal/api/response`
- [ ] 严禁引入任何 GPL / AGPL 协议代码或依赖

## 10. 可提交节点

- 建议 commit：`feat(metrics): add InfluxDB 1.8 backbone semantic query templates and MCP tool（spec 12，PR V1-4C）`
