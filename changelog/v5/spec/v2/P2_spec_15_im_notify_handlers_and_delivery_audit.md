# spec 15 | V2 告警通知与观测 — 飞书/钉钉/企微 IMNotifyHandler 实现与分发审计看板

- **状态**：`冻结待实施`
- **篇号顺序**：15（预估工时：`1.0 人天`）
- **对应 PR**：`V2-1C`（见 `changelog/v5/spec/README.md` §2.2）
- **上位契约**：`设计文档/网络运维基础平台/02_告警防抖静默_IncidentHandler多路分发与InfluxDB语义查询详细设计.md` §2；`P2_PRD` §3.3 & §5
- **前置依赖**：`P2_spec_14_handler_retry_outbox_and_dlq`（`V2-1B`）
- **下游消费者**：无（V2 告警治理闭环收官篇）

## 1. 背景与范围

在完成动态路由规则（`spec_13`）与 PG17 Outbox 可靠投递引擎（`spec_14`）之后，一线骨干网 NOC 值班团队还需要直接通过企业 IM 群机器人（飞书 / 钉钉 / 企业微信）秒级接收含受影响 VPN 与客户业务摘要的结构化告警卡片，并能在控制台追溯每一条 Incident 到底触发了哪些处理器、投递耗时多少、是否有死信失败待重放。

本篇基于统一 `IncidentHandler` 接口实现 **`IMNotifyHandler`**（同时适配飞书 Interactive Card、钉钉 Markdown+加签、企业微信 Markdown 三种主流企业 IM 协议），新增分发投递审计查询与成功率聚合统计 API，并在前端 `AlertHandlers.tsx` 中补齐分发审计日志、成功率指标卡及 DLQ 一键重放面板，正式收官 V2 阶段。

本篇**不包含**短信/语音外呼网关对接（如有需求可按 `IncidentHandler` 接口独立外挂）。

## 2. 本篇交付物表

| # | 交付物 | 落位（基于 `NetworkDigitalTwinPlatform main` 真实目录） | 类型 |
|---|---|---|---|
| 1 | 飞书/钉钉/企微三合一 `IMNotifyHandler` 与富文本卡片模板渲染器 | `internal/alert/handler_im_notify.go` | 新增 |
| 2 | `HandlerFactory` 注册 `im_notify` 类型 | `internal/alert/router.go` | 修改 |
| 3 | 分发审计日志查询、成功率/耗时统计接口与错误码 `MM=08` | `internal/api/handlers/incident_outbox.go` + `internal/repository/incident_outbox_repo.go` + `internal/api/response/response.go` + `internal/api/server.go` | 修改 |
| 4 | 前端投递审计列表、统计指标卡、API 客户端与 DLQ 一键重放面板 | `web/src/pages/AlertHandlers.tsx` + `web/src/api/alertHandlers.ts` | 修改 |

## 3. 数据库设计

本篇无新增或修改数据表（直接复用 `spec_14` 的 `incident_dispatch_outbox` 作为单一权威投递审计与统计数据源，零冗余存储）。

## 4. 冻结契约

### 4.1 导出符号（Go 接口与核心方法签名）
- `alert.IMProviderType` 枚举：`IMProviderFeishu = "feishu"`、`IMProviderDingTalk = "dingtalk"`、`IMProviderWeCom = "wecom"`
- `alert.IMNotifyConfig`：`Provider IMProviderType`、`WebhookURL string`、`SignSecret string`（可选，飞书/钉钉加签密钥）、`AtMobiles []string`、`PortalBaseURL string`（用于生成一键跳转拓扑/排障详情的深链接）、`TimeoutSeconds int`
- `alert.NewIMNotifyHandler(uid, name string, cfg IMNotifyConfig) (*IMNotifyHandler, error)`（实现 `IncidentHandler`）
- `alert.HandlerDeliveryStats` 模型定义在 `internal/alert`（延续 `spec_14` 零循环依赖原则），`repository.IncidentOutboxRepository` 新增审计统计方法：
  - `GetHandlerStats(ctx context.Context, since time.Time) ([]alert.HandlerDeliveryStats, error)`（返回各 `handler_uid` 的 `total`、`succeeded`、`dead_letter`、`retry_wait`、`success_rate_pct`、`avg_latency_ms`、`p95_latency_ms`）

### 4.2 路由契约与 MCP 工具契约
- `GET /api/v1/alerts/handlers/deliveries`：分页查询分发审计流水（支持 `?incident_id=`、`?handler_uid=`、`?status=`、`?start_time=`、`?end_time=`）
- `GET /api/v1/alerts/handlers/stats?range=24h`：查询各告警处理器在 `1h | 24h | 7d` 内的成功率、死信数、平均与 P95 投递耗时

### 4.3 错误语义
- 沿用 `internal/api/response` 6 位错误码（`MM=08 AlertHandler`），冻结 Go 常量名与边界（`400084` 专用于 IM 平台参数及统计范围校验，通用处理器 CRUD 仍走 `spec_13` 的 `400082`）：
  - `400084` (`CodeIMNotifyBadRequest`)：`IMProviderType` 不在 `feishu | dingtalk | wecom` 内、IM `WebhookURL` 非法或 `stats` 时间范围参数非法
- IM 平台返回 HTTP 200 但 JSON 业务错误码非 0（如飞书 `code != 0`、钉钉/企微 `errcode != 0`）时，必须精准解析错误码并返回非 nil `error`（其中凭证/签名无效类永久错误包装 `alert.ErrNonRetryable` 直接进 DLQ，限流/临时错误返回普通 error 驱动 Outbox 重试，严禁误判成功）。

### 4.4 SQL 契约（修正补齐 `retry_wait` 与 `COALESCE` 防空表 `NULL` 扫描错误）
```sql
SELECT handler_uid,
       handler_type,
       COUNT(*) AS total,
       COUNT(*) FILTER (WHERE status = 'SUCCEEDED')   AS succeeded,
       COUNT(*) FILTER (WHERE status = 'RETRY_WAIT')  AS retry_wait,
       COUNT(*) FILTER (WHERE status = 'DEAD_LETTER') AS dead_letter,
       COALESCE(ROUND(AVG(latency_ms)), 0)::int AS avg_latency_ms,
       COALESCE(ROUND(PERCENTILE_CONT(0.95) WITHIN GROUP (ORDER BY latency_ms)), 0)::int AS p95_latency_ms
FROM incident_dispatch_outbox
WHERE created_at >= $1
GROUP BY handler_uid, handler_type;
```

## 5. 行为语义

- **告警卡片富化内容**：IM 通知消息统一包含以下核心运维要素：
  1. 级别颜色标识（`critical` 红色、`major` 橙色、`warning` 黄色、`INCIDENT_RESOLVED` 绿色恢复卡片，严格对齐 `alert.Severity` 全小写常量）；
  2. 故障标题、主设备/接口 `PrimaryURI`、聚合原始告警数、是否处于震荡态（`flapping`）；
  3. 来自 `TopoEnrich` 的受影响对端设备、受影响 VPN 及客户业务摘要（无数据则自动隐藏该区块）；
  4. 跳转 P2 拓扑定位与排障详情页的点击按钮（当配置 `PortalBaseURL` 时）；
- **平台原生签名与 `@` 提醒规范**：
  - 飞书：当 `SignSecret != ""` 时用 Unix **秒**字符串计算 `Base64(HMAC-SHA256(key = timestampSec + "\n" + secret, data = ""))` 并附带 `timestamp` 与 `sign` 字段；
  - 钉钉：当 `SignSecret != ""` 时用 Unix **毫秒**（`time.Now().UnixMilli()`）计算 `URLEncode(Base64(HMAC-SHA256(secret, timestampMs + "\n" + secret)))` 并追加至 URL Query；
  - 企业微信：按官方 Markdown 消息体结构发送（注：企微 `markdown` 消息体不支持 `mentioned_mobile_list`，当配置 `AtMobiles` 时以 `<@userid>` 或文本尾注手机号方式提示，不报错）；
- **脱敏与 UTF-8 安全截断保护**：单条消息文本上限 `4000` 字节，截断时必须按合法 UTF-8 Rune 边界截断（严禁直接 `s[:4000]` 切碎中文多字节字符导致 JSON 解析拒收）并追加 `...(详情见平台)`。

## 6. 任务清单（TDD 粒度）

- [ ] T1: 实现 `internal/alert/handler_im_notify.go` 及飞书/钉钉/企微三平台请求体/签名/非零业务码判错单元测试
- [ ] T2: 在 `internal/alert/router.go` 注册 `im_notify` 工厂构造器
- [ ] T3: 在 `internal/repository/incident_outbox_repo.go` 实现 `GetHandlerStats` 聚合查询并补齐单测
- [ ] T4: 在 `internal/api/handlers/incident_outbox.go` 暴露 `/deliveries` 与 `/stats` 路由并挂载
- [ ] T5: 完善 `web/src/pages/AlertHandlers.tsx`：新增处理器类型选择（含飞书/钉钉/企微）、投递成功率看板、审计明细表格及 DLQ 单条/批量重放按钮

## 7. 文档同步

- [ ] `AGENTS.md` & `CLAUDE.md`：更新 V2 告警治理全能力清单（动态路由 + Outbox/DLQ + 三大 IM 通知 + 投递审计）
- [ ] Swagger 注解更新
- [ ] `changelog/v5/spec/README.md`：`V2-1C` 勾选 `[x]`

## 8. 测试清单

| 测试点 | 落位 | 关键断言 |
|---|---|---|
| 飞书卡片结构与 HMAC 加签校验 | `internal/alert/handler_im_notify_test.go` | `httptest` 验证 `timestamp`/`sign` 及 `msg_type=interactive` 卡片含级别与业务摘要 |
| 钉钉加签 URL 与企微 Markdown 格式校验 | `internal/alert/handler_im_notify_test.go` | 验证钉钉 Query 含 `timestamp`/`sign`；企微 `msgtype=markdown` 字段完整 |
| IM 平台 HTTP 200 但业务 `errcode != 0` 识别为失败 | `internal/alert/handler_im_notify_test.go` | 返回明确错误触发 Outbox 重试，绝不误标 `SUCCEEDED` |
| `GetHandlerStats` 成功率与 P95 延迟计算 | `internal/repository/incident_outbox_repo_test.go` | 精确返回按 `handler_uid` 分组的计数、成功率与 P95 延迟 |
| 分发审计 API 过滤与分页 | `internal/api/handlers/incident_outbox_test.go` | 按 `incident_id` 与 `status=DEAD_LETTER` 精确过滤 |

## 9. 验收门

- [ ] `go build ./... && go test -race ./internal/alert/... ./internal/repository/... ./internal/api/handlers/...` 全绿
- [ ] `cd web && npm run lint && npm run build` 前端校验与构建零报错
- [ ] `golangci-lint run` 零新增告警
- [ ] §2 交付物逐项核对无遗漏，新增核心包覆盖率 `≥ 80%`
- [ ] 响应信封与 `400084` 错误码严格遵循 `internal/api/response`
- [ ] 严禁引入任何 GPL / AGPL 协议代码或依赖

## 10. 可提交节点

- 建议 commit：`feat(alert): add Feishu/DingTalk/WeCom IMNotifyHandler and delivery audit dashboard（spec 15，PR V2-1C）`
