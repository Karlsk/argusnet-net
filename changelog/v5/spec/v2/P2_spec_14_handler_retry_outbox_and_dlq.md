# spec 14 | V2 告警可靠投递 — PG17 事务 Outbox 异步重试引擎、处理器熔断隔离与死信队列 DLQ 重放

- **状态**：`冻结待实施`
- **篇号顺序**：14（预估工时：`1.5 人天`）
- **对应 PR**：`V2-1B`（见 `changelog/v5/spec/README.md` §2.2）
- **上位契约**：`设计文档/网络运维基础平台/02_告警防抖静默_IncidentHandler多路分发与InfluxDB语义查询详细设计.md` §2；`P2_PRD` §3.3 & §5
- **前置依赖**：`P2_spec_13_incident_handler_routing_rules`（`V2-1A`）
- **下游消费者**：`P2_spec_15`（IM 通知处理器与分发审计看板）、`P2_spec_20`（自监控 DLQ/积压统计）

## 1. 背景与范围

V1 `spec_09` 中 `IncidentDispatcher` 采用进程内 goroutine 内存重试（最多 3 次），在真实生产环境中存在两类可靠性隐患：
1. 若 P4 (`CortexOps`) 或企业 IM 网关发生数分钟短时抖动、或 P2 进程重启，内存中的待重试事件会直接丢失，导致核心骨干 P0 故障漏派发；
2. 若单个下游处理器持续超时，无熔断隔离时会堆积大量 goroutine 消耗连接池。

本篇基于 PostgreSQL 17 实现轻量、零额外中间件（无需引入 RabbitMQ/RocketMQ）的 **Transactional Outbox 可靠投递与 DLQ 死信队列体系**（`000027`）：事件命中路由后先落盘 `incident_dispatch_outbox`，后台 Worker 通过 `SELECT ... FOR UPDATE SKIP LOCKED` 并发拉取、指数退避重试、单处理器连续失败自动半开熔断，耗尽重试后转入 `DEAD_LETTER` 状态并支持人工单条/批量重放。

本篇**不包含**飞书/钉钉/企微通知处理器具体适配及完整审计统计页面（留给 `spec_15`）。

## 2. 本篇交付物表

| # | 交付物 | 落位（基于 `NetworkDigitalTwinPlatform main` 真实目录） | 类型 |
|---|---|---|---|
| 1 | 告警分发 Outbox 与死信队列表 PG17 迁移脚本 | `internal/repository/migrations/000027_incident_dispatch_outbox.{up,down}.sql` | 新增 |
| 2 | `IncidentOutboxRepository` 接口与 PG17 实现（`FOR UPDATE SKIP LOCKED`） | `internal/repository/incident_outbox_repo.go` | 新增 |
| 3 | Outbox 后台调度 Worker 与单处理器熔断器 | `internal/alert/outbox_worker.go` | 新增 |
| 4 | `IncidentDispatcher` 接入 Outbox 模式（可配置同步内存模式用于纯单测） | `internal/alert/handler.go` | 修改 |
| 5 | DLQ 死信队列查询、人工单条/批量重放 API Handler 与错误码 `MM=08` | `internal/api/handlers/incident_outbox.go` + `internal/api/response/response.go` + `internal/api/server.go` + `cmd/server/main.go` | 新增/修改 |

## 3. 数据库设计

### 3.1 `incident_dispatch_outbox`
- **迁移落位**：`internal/repository/migrations/000027_incident_dispatch_outbox.up.sql` & `.down.sql`（PostgreSQL 17 + `golang-migrate`）
- **列清单**：
  - `id BIGSERIAL PRIMARY KEY`
  - `event_id VARCHAR(64) NOT NULL`
  - `incident_id VARCHAR(64) NOT NULL`
  - `handler_uid VARCHAR(64) NOT NULL`
  - `handler_type VARCHAR(32) NOT NULL`
  - `event_type VARCHAR(32) NOT NULL`
  - `payload_jsonb JSONB NOT NULL DEFAULT '{}'::jsonb`（完整 `IncidentEvent` 快照，含 `topo_enrich`）
  - `status VARCHAR(24) NOT NULL DEFAULT 'PENDING'`（枚举：`PENDING` | `PROCESSING` | `SUCCEEDED` | `RETRY_WAIT` | `DEAD_LETTER`）
  - `retry_count INT NOT NULL DEFAULT 0`
  - `max_retries INT NOT NULL DEFAULT 5`
  - `next_retry_at TIMESTAMPTZ(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3)`
  - `last_error TEXT NOT NULL DEFAULT ''`
  - `latency_ms INT NOT NULL DEFAULT 0`
  - `locked_by VARCHAR(64) NOT NULL DEFAULT ''`
  - `locked_at TIMESTAMPTZ(3)`
  - `completed_at TIMESTAMPTZ(3)`
  - `created_at TIMESTAMPTZ(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3)`
  - `updated_at TIMESTAMPTZ(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3)`
- **索引**：
  - `uk_outbox_event_handler UNIQUE (event_id, handler_uid)`（严格保证同一事件对同一处理器幂等入队不重复）
  - `idx_outbox_poll ON incident_dispatch_outbox (status, next_retry_at) WHERE status IN ('PENDING', 'RETRY_WAIT')`（PG17 部分索引，极速扫描待投递任务）
  - `idx_outbox_dlq ON incident_dispatch_outbox (handler_uid, created_at DESC) WHERE status = 'DEAD_LETTER'`
  - `idx_outbox_incident ON incident_dispatch_outbox (incident_id, created_at DESC)`。

## 4. 冻结契约

### 4.1 导出符号（Go 接口与核心方法签名）
- **零循环依赖契约**：在 `internal/alert` 定义本地模型 `alert.OutboxRecord`、`alert.OutboxFilter` 与薄接口 `alert.OutboxStore`（由 `repository.IncidentOutboxRepository` 隐式实现，严禁 `internal/alert` 导入 `internal/repository`）：
  - `EnqueueBatch(ctx context.Context, records []OutboxRecord) error`
  - `ClaimPendingBatch(ctx context.Context, workerID string, limit int, staleLockTimeout time.Duration) ([]OutboxRecord, error)`
  - `MarkSucceeded(ctx context.Context, id int64, latencyMs int) error`
  - `MarkRetryOrDLQ(ctx context.Context, id int64, errMsg string, nextRetryAt *time.Time, toDLQ bool, latencyMs int) error`
  - `ListRecords(ctx context.Context, filter OutboxFilter) ([]OutboxRecord, int, error)`
  - `ReplayDLQ(ctx context.Context, ids []int64) (int64, error)`
  - `PurgeSucceededBefore(ctx context.Context, cutoff time.Time) (int64, error)`（供每日 30 天保洁调用）
  - `CountByStatus(ctx context.Context) (map[string]int64, error)`（轻量聚合计数，供 `spec_20` 自监控 2s SLA 复用）
- **定点执行与不可重试错误契约（防偏移骨架）**：

```go
// internal/alert/handler.go — 供 OutboxWorker 按 handler_uid 定点执行
var ErrNonRetryable = errors.New("non-retryable handler error") // 400/401/403 经 fmt.Errorf("%w: ...", ErrNonRetryable) 包装，Worker 用 errors.Is 直接转 DLQ
func (d *IncidentDispatcher) ExecuteByUID(ctx context.Context, handlerUID string, evt IncidentEvent) error
// 若 handlerUID 已被删除或禁用：返回包装 ErrNonRetryable 的明确错误，Worker 立即转 DEAD_LETTER 避免无意义重试 5 次。
// 优雅停机红线（cmd/server/main.go）：须在 pgPool.Close() 之前执行 outboxWorker.Stop(shutdownCtx)。
```
- `alert.NewOutboxWorker(store OutboxStore, dispatcher *IncidentDispatcher, cfg OutboxWorkerConfig) *OutboxWorker`
  - `Start(ctx context.Context)` / `Stop(ctx context.Context) error`

### 4.2 路由契约与 MCP 工具契约
- `GET /api/v1/alerts/handlers/dlq`：分页查询死信队列记录（支持 `?handler_uid=`、`?incident_id=`、`?start_time=`、`?end_time=`）
- `POST /api/v1/alerts/handlers/dlq/:id/replay`：人工重放单条死信（状态重置为 `PENDING`，`retry_count = 0`，`next_retry_at = NOW()`）
- `POST /api/v1/alerts/handlers/dlq/replay-batch`：批量重放死信（接收 `{"ids":[...]}`，单次上限 100 条）

### 4.3 错误语义
- 沿用 `internal/api/response` 6 位错误码（`MM=08 AlertHandler`），冻结 Go 常量名：
  - `400083` (`CodeOutboxReplayBadRequest`)：重放 ID 列表为空或超过单批 100 条上限
  - `404083` (`CodeOutboxRecordNotFound`)：指定死信记录不存在或当前不处于 `DEAD_LETTER` 状态

### 4.4 SQL 契约
- `EnqueueBatch` 使用 `INSERT INTO incident_dispatch_outbox (...) VALUES (...) ON CONFLICT (event_id, handler_uid) DO NOTHING` 保证严格幂等入队；
- 任务抢占使用 PG17 原生原子 CTE（使用 `make_interval(secs => $1)` 传入 `staleLockTimeout.Seconds()`，避免 `pgx/v5` 直接绑定 `time.Duration` 到 `$1::interval` 的类型坑）：
```sql
WITH cte AS (
    SELECT id FROM incident_dispatch_outbox
    WHERE (status IN ('PENDING','RETRY_WAIT') AND next_retry_at <= NOW())
       OR (status = 'PROCESSING' AND locked_at < NOW() - make_interval(secs => $1))
    ORDER BY next_retry_at ASC
    LIMIT $2
    FOR UPDATE SKIP LOCKED
)
UPDATE incident_dispatch_outbox o
SET status = 'PROCESSING', locked_by = $3, locked_at = NOW(), updated_at = NOW()
FROM cte WHERE o.id = cte.id
RETURNING o.*;
```

## 5. 行为语义

- **关闭处理器重复重试（单一重试源原则）**：启用 Outbox 模式后，构造 `P4WebhookHandler` 等外部 HTTP 处理器时强制将进程内重试次数置为 `0`（由 Outbox 统一调度指数退避与熔断），避免 `Outbox 5 次 × 进程内 3 次 = 15 次` 重试叠加阻塞 Worker；
- **指数退避与死信流转**：失败重试间隔依次为 `5s -> 15s -> 45s -> 135s -> 300s`（加 `±10%` 随机抖动防惊群）；`retry_count + 1 >= max_retries` 或目标返回不可重试的 `400/401/403` 客户端错误时，直接转入 `DEAD_LETTER` 并记录完整 `last_error`；
- **单处理器熔断隔离（Circuit Breaker）**：针对单个 `handler_uid`，若连续失败达到 5 次，熔断器打开 `60s`（期间跳过该处理器的网络请求并将待发记录延后至熔断窗口后，不影响其他健康处理器如 `BuiltInRCAHandler` 正常执行）；`60s` 后放行 1 条探测消息（Half-Open），成功即恢复闭合；
- **优雅停机与数据保洁**：服务收到 `SIGTERM` 时停止新任务拉取，等待正在执行的投递完成（上限 `10s`）；内置每日清理策略归档/删除超过 30 天的 `SUCCEEDED` 历史记录防止表膨胀。

## 6. 任务清单（TDD 粒度）

- [ ] T1: 编写 `000027_incident_dispatch_outbox.{up,down}.sql` 及 `internal/repository/incident_outbox_repo.go` 与并发抢占集成测试
- [ ] T2: 实现 `internal/alert/outbox_worker.go`（指数退避、僵尸锁回收、单处理器熔断器）与完整单元测试
- [ ] T3: 改造 `IncidentDispatcher.Dispatch` 写入 Outbox（保留无 DB 场景直接异步降级）
- [ ] T4: 实现 `internal/api/handlers/incident_outbox.go` 死信查询与单条/批量重放端点并挂载路由
- [ ] T5: 在 `cmd/server/main.go` 接入 `OutboxWorker` 生命周期启停与优雅停机钩子

## 7. 文档同步

- [ ] `AGENTS.md` & `CLAUDE.md`：更新 PG17 Outbox 可靠投递与 DLQ 运维说明
- [ ] Swagger 注解（`@Router /api/v1/alerts/handlers/dlq`）更新
- [ ] `changelog/v5/spec/README.md`：`V2-1B` 勾选 `[x]`

## 8. 测试清单

| 测试点 | 落位 | 关键断言 |
|---|---|---|
| `FOR UPDATE SKIP LOCKED` 多 Worker 并发抢占 | `internal/repository/incident_outbox_repo_test.go` | 5 个并发 Worker 抢占 20 条任务，每条严格仅被消费 1 次，零重复零遗漏 |
| 指数退避重试与耗尽转 `DEAD_LETTER` | `internal/alert/outbox_worker_test.go` | 第 1~4 次进入 `RETRY_WAIT` 且 `next_retry_at` 递增；第 5 次失败转 `DEAD_LETTER` |
| 单处理器熔断不影响其他健康处理器 | `internal/alert/outbox_worker_test.go` | Handler A 连续 5 次超时触发熔断期间，Handler B 依然毫秒级 `SUCCEEDED` |
| 僵尸锁超时自动回收 | `internal/repository/incident_outbox_repo_test.go` | 模拟 `PROCESSING` 超时 5 分钟的记录可被健康 Worker 重新抢占 |
| DLQ 人工重放 API | `internal/api/handlers/incident_outbox_test.go` | 重放后状态恢复 `PENDING`、`retry_count=0`，并被 Worker 成功投递 |

## 9. 验收门

- [ ] `go build ./... && go test -race ./internal/alert/... ./internal/repository/... ./internal/api/handlers/...` 全绿
- [ ] `000027` 迁移 up/down 可逆通过
- [ ] `golangci-lint run` 零新增告警
- [ ] §2 交付物逐项核对无遗漏，新增核心包覆盖率 `≥ 80%`
- [ ] 模拟 P4 宕机 2 分钟再恢复场景，压测验证 0 告警事件丢失
- [ ] 严禁引入任何 GPL / AGPL 协议代码或依赖

## 10. 可提交节点

- 建议 commit：`feat(alert): add PG17 transactional outbox worker, circuit isolation and DLQ replay（spec 14，PR V2-1B）`
