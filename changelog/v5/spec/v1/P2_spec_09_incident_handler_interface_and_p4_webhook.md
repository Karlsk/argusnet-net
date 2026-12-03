# spec 09 | 统一告警处理器架构 — IncidentHandler 插件接口、保留内置简易 RCA 与 P4 Webhook 外发通道

- **状态**：`冻结待实施`
- **篇号顺序**：09（预估工时：`1.0 人天`）
- **对应 PR**：`V1-3B`（见 `spec/README.md` §2.1）
- **上位契约**：`设计文档/网络运维基础平台/02_告警防抖静默_IncidentHandler多路分发与InfluxDB语义查询详细设计.md` §2；`P2_PRD` §3.3
- **前置依赖**：`P2_spec_08_alert_flapping_and_maintenance_window`（`V1-3A`）
- **下游消费者**：`P2_spec_13`（V2 动态路由规则）、`P2_spec_14`（V2 Outbox 重试与 DLQ）、`P2_spec_15`（V2 IM 通知处理器）

## 1. 背景与范围

现有 `main` 分支的 `internal/service/alert_service.go` 仅通过一个单一回调字段 `onIncidentHook func(ctx, *alert.Incident)` 硬编码触发内置的 `rca_service`。这既无法满足向 P4 (`CortexOps`) 外发富化告警事件驱动群体智能的需求，也不能暴力删掉内置 AI 排障——因为 P2 独立交付客户时依然需要开箱即用的轻量级 AI 排障能力。

本篇引入统一的 **`IncidentHandler` 告警处理器插件接口** 与 **`IncidentDispatcher` 多路分发器**：
1. 将现有内置 AI 排障服务无损封装为 `BuiltInRCAHandler`（实现 `IncidentHandler`，完全保留 P2 独立排障能力）；
2. 新增 `P4WebhookHandler`（实现 `IncidentHandler`，支持通过内存图自动富化对端设备/关联 VPN 等上下文，附带 `X-ArgusNet-Signature` HMAC-SHA256 签名头异步推送至 P4）；
3. 支持在 `configs/config.yaml` 中灵活配置单开内置 RCA、单开外发 P4 或两者并发双开，同时为 V2 的动态路由规则、PG17 Outbox 可靠重试及 IM 通知处理器打下零破坏扩展接口。

本篇**不包含**基于数据库表的动态路由规则 UI、PG17 事务 Outbox 死信队列及飞书/钉钉处理器（留给 V2 `spec_13` ~ `spec_15`）。

## 2. 本篇交付物表

| # | 交付物 | 落位（基于 `NetworkDigitalTwinPlatform main` 真实目录） | 类型 |
|---|---|---|---|
| 1 | `IncidentEvent`、`IncidentHandler` 接口与 `IncidentDispatcher` 分发器 | `internal/alert/handler.go` | 新增 |
| 2 | 内置简易 AI 排障处理器适配器 `BuiltInRCAHandler` | `internal/alert/handler_builtin_rca.go` | 新增 |
| 3 | P4 外发 Webhook 处理器 `P4WebhookHandler`（含拓扑富化与 HMAC-SHA256 签名） | `internal/alert/handler_p4_webhook.go` | 新增 |
| 4 | `AlertService` 集成 `IncidentDispatcher`（兼容旧 `SetIncidentHook` 过渡） | `internal/service/alert_service.go` | 修改 |
| 5 | `configs/config.yaml` 与 `internal/config/config.go` 增加 `alert.handlers` 配置段并在 `cmd/server/main.go` 完成装配 | `configs/config.yaml` + `internal/config/config.go` + `cmd/server/main.go` | 修改 |

## 3. 数据库设计

本篇无新增或修改数据表（V1 采用配置文件注册处理器；动态持久化配置与 Outbox 留给 V2 `000026`/`000027`）。

## 4. 冻结契约

### 4.1 导出符号（Go 接口与核心方法签名）
```go
// internal/alert/handler.go
type IncidentEventType string

const (
    EventIncidentCreated  IncidentEventType = "INCIDENT_CREATED"
    EventIncidentUpdated  IncidentEventType = "INCIDENT_UPDATED"
    EventIncidentResolved IncidentEventType = "INCIDENT_RESOLVED"
)

type IncidentEvent struct {
    EventID    string            `json:"event_id"`
    EventType  IncidentEventType `json:"event_type"`
    Incident   *Incident         `json:"incident"`
    TopoEnrich map[string]any    `json:"topo_enrich"`
    OccurredAt time.Time         `json:"occurred_at"`
}

type IncidentHandler interface {
    Name() string
    Type() string // "builtin_rca" | "p4_webhook" | "im_notify"
    Enabled() bool
    Match(evt IncidentEvent) bool
    Handle(ctx context.Context, evt IncidentEvent) error
}
```
- `alert.NewIncidentDispatcher(enricher TopoEnricher, handlers ...IncidentHandler) *IncidentDispatcher`
  - `Register(h IncidentHandler)`
  - `Dispatch(ctx context.Context, evt IncidentEvent)`（按 `Enabled() && Match(evt)` 并发异步分发，单处理器失败或 panic 严格隔离）
  - `ListHandlers() []HandlerMeta`
- `alert.NewBuiltInRCAHandler(policyFn func() (enabled bool, minSeverity Severity), trigger func(ctx context.Context, inc *Incident) error) *BuiltInRCAHandler`（`policyFn` 优先动态读取现有 `configMgr.Get()` 的 `RCAAutoAnalyze` 与 `RCATriggerSeverity`，未注入时回退 `configs/config.yaml`，确保前端 `Settings.tsx` 既有动态开关 100% 生效不退化）
- `alert.NewP4WebhookHandler(cfg P4WebhookConfig) *P4WebhookHandler`

### 4.2 路由契约与 MCP 工具契约
- 新增只读查询端点 `GET /api/v1/alerts/handlers`：返回当前已注册的 `IncidentHandler` 列表及其类型、启用状态和最近分发统计（供前端展示与 V2 平滑接管）；
- **P4 Webhook 出站契约**（`POST <p4_endpoint>`，默认 `/api/v1/cortexops/alerts/ingest`）：
  - Headers：`Content-Type: application/json`、`X-ArgusNet-Event-ID: <event_id>`、`X-ArgusNet-Timestamp: <unix_sec>`、`X-ArgusNet-Signature: sha256=<hmac_hex>`；
  - Body：序列化后的 `IncidentEvent` JSON（含 `topo_enrich` 拓扑上下文）。

### 4.3 错误语义
- 任一 `IncidentHandler.Handle` 返回错误或触发 panic 时，严禁中断 `AlertService.IngestAlerts` 主流程，仅记录带 `handler_name`/`incident_id`/`event_id` 的结构化 `slog.Error` 并累加失败计数器；
- `P4WebhookHandler` 配置 `enabled: true` 但 `endpoint` 或 `hmac_secret` 为空时，启动阶段返回明确配置校验错误并阻断启动。

### 4.4 SQL 契约
- 本篇无新增 SQL 语句。

## 5. 行为语义

- **向后兼容内置 AI 排障与既有动态设置**：`BuiltInRCAHandler` 通过 `policyFn` 实时读取现有 `configMgr.Get()` 的 `RCAAutoAnalyze` / `RCATriggerSeverity`（映射 `"critical_only"` → `critical`、`"major_critical"` → `major`），未注入 `configMgr` 时回退 `configs/config.yaml` 默认值，确保既有 `Settings.tsx` 系统设置页开关与 P2 独立排障体验零退化；
- **防抖/静默与事件类型联动**：`AlertService.IngestAlerts` 改调 `spec_08` 暴露的 `aggregator.IngestWithEvents(alerts)` 获取 `[]IncidentDispatchItem`，仅对 `item.ShouldDispatch == true` 的事件按 `item.EventType`（`INCIDENT_CREATED` / `INCIDENT_UPDATED`）调用 `IncidentDispatcher.Dispatch`；被静默（`Muted=true`）或处于震荡节流期（`ShouldDispatch=false`）的告警自动跳过下游派发；
- **Severity 枚举大小写统一**：严格对齐既有 `internal/alert/types.go` 的全小写常量（`"critical"` / `"major"` / `"minor"` / `"warning"` / `"info"`），配置加载与匹配入口统一做 `strings.ToLower` 归一化容错；
- **拓扑富化容错**：`TopoEnricher` 在派发前通过 `GraphDB.GetNeighbors` 查询 `PrimaryURI` 的直连对端设备与关联 VPN，若图查询超时（硬限制 `500ms`）或失败，自动降级为空对象 `{}` 并继续派发，绝不阻塞告警外发；
- **V1 轻量重试**：`P4WebhookHandler` 对 5xx 或网络超时执行进程内最多 3 次指数退避重试（`1s -> 2s -> 4s`，单次 HTTP 超时 `5s`），完整持久化 Outbox 与 DLQ 留待 V2 `spec_14` 接管；
- **安全签名算法**：HMAC-SHA256 签名输入统一为 `fmt.Sprintf("%s.%s", timestamp, rawBody)`，防止重放与篡改。

## 6. 任务清单（TDD 粒度）

- [ ] T1: 编写 `internal/alert/handler.go` 及 `handler_test.go`（覆盖并发分发、panic 隔离、Match 过滤、富化降级）
- [ ] T2: 实现 `internal/alert/handler_builtin_rca.go` 并编写单测验证级别过滤与非 Resolved 事件触发语义
- [ ] T3: 实现 `internal/alert/handler_p4_webhook.go` 并通过 `httptest.NewServer` 验证 HMAC-SHA256 签名、超时重试与 4xx 不重试逻辑
- [ ] T4: 改造 `internal/service/alert_service.go` 接入 `IncidentDispatcher`（在 `IngestAlerts` 和 `ResolveIncident` 派发对应 `IncidentEventType`）
- [ ] T5: 更新 `internal/config/config.go`、`configs/config.yaml`、`cmd/server/main.go` 及新增只读 `GET /api/v1/alerts/handlers` 路由

## 7. 文档同步

- [ ] `configs/config.yaml`：补充 `alert.handlers.builtin_rca` 与 `alert.handlers.p4_webhook` 示例注释
- [ ] `CLAUDE.md`：记录 `IncidentHandler` 插件化扩展机制
- [ ] `spec/README.md`：`V1-3B` 勾选 `[x]`

## 8. 测试清单

| 测试点 | 落位 | 关键断言 |
|---|---|---|
| 多路处理器并发分发与单点 Panic 隔离 | `internal/alert/handler_test.go` | Handler A panic 不影响 Handler B 正常执行完成；`-race` 零竞态 |
| `BuiltInRCAHandler` 严重级别与已解决状态过滤 | `internal/alert/handler_test.go` | `INCIDENT_RESOLVED` 不触发 RCA；低于阈值的告警跳过触发 |
| `P4WebhookHandler` HMAC-SHA256 验签与重试 | `internal/alert/handler_p4_webhook_test.go` | 接收端校验 `X-ArgusNet-Signature` 100% 匹配；前 2 次返回 503 后第 3 次成功 |
| 拓扑富化超时降级 | `internal/alert/handler_test.go` | Enricher 超时时 `TopoEnrich` 降级为空 map，Webhook 仍在 SLA 内成功发出 |
| `GET /api/v1/alerts/handlers` 返回已注册清单 | `internal/api/handlers/alert_test.go` | 返回 JSON 含 `builtin_rca` 与 `p4_webhook` 元数据且无敏感密钥字段 |

## 9. 验收门

- [ ] `go build ./... && go test -race ./internal/alert/... ./internal/service/... ./internal/api/handlers/...` 全绿
- [ ] `golangci-lint run` 零新增告警
- [ ] §2 交付物逐项核对无遗漏，新增核心包覆盖率 `≥ 80%`
- [ ] 验证仅开 `builtin_rca`、仅开 `p4_webhook`、双开三种配置模式均正常工作
- [ ] 确认 Webhook 响应或日志中绝不泄露 `hmac_secret` 明文
- [ ] 严禁引入任何 GPL / AGPL 协议代码或依赖

## 10. 可提交节点

- 建议 commit：`feat(alert): introduce pluggable IncidentHandler dispatcher with BuiltInRCA and P4Webhook（spec 09，PR V1-3B）`
