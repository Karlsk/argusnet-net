# spec 13 | V2 告警治理 — IncidentHandler 动态路由规则引擎与可视化配置管理

- **状态**：`冻结待实施`
- **篇号顺序**：13（预估工时：`1.5 人天`）
- **对应 PR**：`V2-1A`（见 `changelog/v5/spec/README.md` §2.2）
- **上位契约**：`设计文档/网络运维基础平台/02_告警防抖静默_IncidentHandler多路分发与InfluxDB语义查询详细设计.md` §2；`P2_PRD` §3.3 & §5
- **前置依赖**：`P2_spec_01_device_ext_and_ssh_credentials`（复用 `pkg/crypto.EncryptAESGCM` 与 `bastion.aes_key`）、`P2_spec_09_incident_handler_interface_and_p4_webhook`（`V1-3B`）、`P2_spec_10_vpn_ac_and_biz_service_ontology`（迁移号承接 `000025`）
- **下游消费者**：`P2_spec_14`（PG17 Outbox 重试与 DLQ）、`P2_spec_15`（IM 通知与分发审计）

## 1. 背景与范围

在 V1 `spec_09` 中，`IncidentHandler`（`BuiltInRCAHandler` 与 `P4WebhookHandler`）已抽象为统一插件接口，但处理器实例和路由条件仍依赖 `configs/config.yaml` 静态配置，运维人员无法在不重启服务的前提下按故障级别、网络域、设备分组或告警名称动态调整流向（例如：`Critical/Major` 核心骨干故障直送 P4 触发多智能体群体协作，`Minor/Warning` 边缘告警走 P2 内置简易 RCA 即可，免去 P4 算力开销）。

本篇在 PostgreSQL 17 中引入动态处理器与路由规则持久化表 `incident_handler_configs`（`000026`），将 `IncidentDispatcher` 升级为支持数据库热加载与规则表达式匹配的动态路由引擎，提供完整 CRUD + 连通性测试 API 及 React 可视化治理页面。

本篇**不包含**异步持久化 Outbox 重试与死信队列 DLQ（留给 `spec_14`）以及飞书/钉钉/企微通知卡片具体实现（留给 `spec_15`）。

## 2. 本篇交付物表

| # | 交付物 | 落位（基于 `NetworkDigitalTwinPlatform main` 真实目录） | 类型 |
|---|---|---|---|
| 1 | 告警处理器与路由规则 PG17 迁移脚本 | `internal/repository/migrations/000026_incident_handler_configs.{up,down}.sql` | 新增 |
| 2 | `IncidentHandlerConfigRepository` 接口与 PG17 实现（通过无循环依赖的 `pkg/crypto.EncryptAESGCM` 加密落库，**严禁导入 `internal/bastion`**） | `internal/repository/incident_handler_repo.go` | 新增 |
| 3 | 动态路由规则评估器与 `IncidentDispatcher` 热重载/包装器升级 | `internal/alert/router.go` + `internal/alert/handler.go` | 新增/修改 |
| 4 | 处理器配置 CRUD + Dry-Run 匹配测试 + 连通性拨测 Handler（接管并移除 `spec_09` 的 `GET /api/v1/alerts/handlers` 防 Gin 路由冲突）、错误码 `MM=08` | `internal/api/handlers/incident_handler.go` + `internal/api/response/response.go` + `internal/api/server.go` + `cmd/server/main.go` | 新增/修改 |
| 5 | 告警处理器路由治理前端页面、API 客户端与侧边栏导航接入 | `web/src/pages/AlertHandlers.tsx` + `web/src/api/alertHandlers.ts` + `web/src/App.tsx` + `web/src/components/Layout/AppLayout.tsx` | 新增/修改 |

## 3. 数据库设计

### 3.1 `incident_handler_configs`
- **迁移落位**：`internal/repository/migrations/000026_incident_handler_configs.up.sql` & `.down.sql`（PostgreSQL 17 + `golang-migrate`）
- **列清单**：
  - `id BIGSERIAL PRIMARY KEY`
  - `handler_uid VARCHAR(64) NOT NULL UNIQUE`（如 `hdl_builtin_rca`、`hdl_p4_prod`）
  - `name VARCHAR(128) NOT NULL`
  - `handler_type VARCHAR(32) NOT NULL`（枚举：`builtin_rca` | `p4_webhook` | `im_notify`）
  - `enabled BOOLEAN NOT NULL DEFAULT TRUE`
  - `priority INT NOT NULL DEFAULT 100`（数字越小越优先评估）
  - `stop_on_match BOOLEAN NOT NULL DEFAULT FALSE`（命中后是否阻断后续低优先级处理器，默认 `false` 支持多路并发）
  - `match_rules_jsonb JSONB NOT NULL DEFAULT '{}'::jsonb`（如 `{"severities":["critical","major"],"domains":["CORE"],"device_patterns":["NJ-*"],"alert_name_patterns":["*LinkDown*"],"event_types":["INCIDENT_CREATED","INCIDENT_UPDATED"]}`；`severities` 统一对齐 `alert.Severity` 全小写常量并匹配时 `strings.ToLower` 容错）
  - `config_jsonb JSONB NOT NULL DEFAULT '{}'::jsonb`（非敏感参数：endpoint、timeout_ms、min_severity 等）
  - `encrypted_secret TEXT NOT NULL DEFAULT ''`（直接复用 `spec_01` 下沉至叶子包的 `pkg/crypto.EncryptAESGCM` 输出 `base64(nonce|ciphertext)` 存储 `hmac_secret` / IM Webhook Token，彻底消除 `repository ↔ bastion` 循环导入，出口 API 严格脱敏）
  - `created_by VARCHAR(64) NOT NULL DEFAULT ''`
  - `created_at TIMESTAMPTZ(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3)`
  - `updated_at TIMESTAMPTZ(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3)`
- **索引**：`idx_handler_cfg_type_enabled ON incident_handler_configs (handler_type, enabled, priority)`。

## 4. 冻结契约

### 4.1 导出符号（Go 接口与核心方法签名）
- `alert.MatchRules` 结构体：`Severities []Severity`、`EventTypes []IncidentEventType`、`Domains []string`（从 `evt.TopoEnrich["device_type"]` 或 `evt.Incident.Alerts[*].Labels["domain"]` 提取并忽略大小写匹配）、`DevicePatterns []string`、`AlertNamePatterns []string`、`TagEquals map[string]string`
- `alert.EvaluateMatchRules(rules MatchRules, evt IncidentEvent) bool`
- **零循环依赖契约**：在 `internal/alert` 定义本地模型 `alert.HandlerConfig` 与薄接口 `alert.HandlerConfigStore`（由 `repository.IncidentHandlerConfigRepository` 隐式实现，严禁 `internal/alert` 导入 `internal/repository`）
- `alert.HandlerFactory` 注册表接口：`Build(cfg alert.HandlerConfig, plainSecret string) (IncidentHandler, error)`（在 `cmd/server/main.go` 注册 `"builtin_rca"` 构造闭包捕获 `policyFn` 与 `rcaSvc.StartAutoAnalysis`，注册 `"p4_webhook"` 构造器）
- `(*IncidentDispatcher).ReloadFromRepo(ctx context.Context) error`（支持启动自动预热与 API 变更后原位原子替换，零中断）
- `(*IncidentDispatcher).DryRun(evt IncidentEvent) []DryRunMatchResult`（返回每个处理器是否命中及未命中原因）
- **不破坏 `spec_09` `IncidentHandler` 接口的包装器骨架**：

```go
// internal/alert/router.go — 包装器承载 UID/Priority/StopOnMatch/MatchRules，零破坏 spec_09 接口
type routedHandler struct {
    cfg     HandlerConfig
    handler IncidentHandler
}
// 前端路由冻结为 /alerts/handlers，挂载至 AppLayout.tsx alerts-group 菜单；created_by 经 currentUsername(c) 提取
```

### 4.2 路由契约与 MCP 工具契约
- `GET /api/v1/alerts/handlers`：返回 PG17 中所有处理器配置（接管 V1 只读端点，**须同步移除 `internal/api/server.go` 中 `spec_09` 在 `AlertHandler` 上的同名路由注册防 Gin 启动 panic**，敏感字段仅返回 `has_secret: true`）
- `POST /api/v1/alerts/handlers`：新增处理器及路由规则并即时热重载
- `PUT /api/v1/alerts/handlers/:handler_uid`：更新处理器配置/启停/优先级并即时热重载
- `DELETE /api/v1/alerts/handlers/:handler_uid`：删除处理器配置并即时热重载
- `POST /api/v1/alerts/handlers/dry-run`：输入模拟告警事件，预览会被路由到哪些处理器（供运维上线前核验）
- `POST /api/v1/alerts/handlers/:handler_uid/test`：发送一条测试事件检验目标端点连通性（外部拨测失败返回 5xx 前必须调用 `c.Set("skip_global_cb", true)` 防击穿全局熔断器）

### 4.3 错误语义
- 沿用 `internal/api/response` 6 位错误码（`MM=08 AlertHandler`），冻结 Go 常量名：
  - `400082` (`CodeAlertHandlerBadRequest`)：`handler_type` 非法、`match_rules_jsonb` 通配符语法错误或 Webhook URL 非法（防 SSRF 仅允许 http/https 且可配内网白名单）
  - `404082` (`CodeAlertHandlerNotFound`)：`handler_uid` 不存在
  - `409082` (`CodeAlertHandlerConflict`)：`handler_uid` 冲突已存在

### 4.4 SQL 契约
- 使用 `pgx/v5` 参数化查询；若 `incident_handler_configs` 首次启动为空，自动将 `configs/config.yaml` 中配置的 V1 处理器种子数据幂等写入（`ON CONFLICT (handler_uid) DO NOTHING`），确保 V1 → V2 零痛平滑升级。

## 5. 行为语义

- **空条件默认通配**：`MatchRules` 中任一维度切片为空代表该维度不限制；多维度之间为逻辑 `AND`，同一维度内多个值之间为逻辑 `OR`；
- **`stop_on_match` 互斥路由与多路并发共存**：按 `priority ASC` 依次匹配，命中处理器后记录至目标列表；若该处理器 `stop_on_match == true`，停止继续向下评估低优先级处理器，实现“P0 直达 P4 独占处理，P2 仅走内置 RCA”或“P0 同时并发 P4 + 飞书通知”两种灵活编排；
- **密钥零泄露原则**：创建/更新时经 AES-256-GCM 加密写入 `encrypted_secret`；更新时若前端未传 `secret` 字段则保留原密文不清空；列表和详情响应绝不返回明文密钥；
- **原子热重载**：`ReloadFromRepo` 先在锁外构建并校验全部新处理器切片，校验全通过后才在 `sync.RWMutex` 写锁内单指针替换，防止错误配置破坏线上分发器。

## 6. 任务清单（TDD 粒度）

- [ ] T1: 编写 `000026_incident_handler_configs.{up,down}.sql` 及 `internal/repository/incident_handler_repo.go` 与单测
- [ ] T2: 实现 `internal/alert/router.go` 规则匹配引擎、`HandlerFactory` 及 `DryRun` 单元测试
- [ ] T3: 升级 `internal/alert/handler.go` 支持 `ReloadFromRepo` 与从 V1 `config.yaml` 幂等种子迁移
- [ ] T4: 实现 `internal/api/handlers/incident_handler.go` CRUD/Dry-Run/Test 端点并挂载路由
- [ ] T5: 开发 `web/src/pages/AlertHandlers.tsx` 可视化规则表单与 Dry-Run 演练抽屉

## 7. 文档同步

- [ ] `AGENTS.md` & `CLAUDE.md`：更新 V2 告警处理器动态路由架构说明
- [ ] Swagger 注解更新
- [ ] `changelog/v5/spec/README.md`：`V2-1A` 勾选 `[x]`

## 8. 测试清单

| 测试点 | 落位 | 关键断言 |
|---|---|---|
| 多维 `MatchRules` AND/OR 与通配符匹配 | `internal/alert/router_test.go` | `Critical + NJ-PE-*` 准确命中；`Minor` 不命中；空维度全匹配 |
| `priority` 排序与 `stop_on_match` 短路语义 | `internal/alert/router_test.go` | 高优先级 `stop_on_match=true` 命中后低优先级不再触发；`false` 时并发多路触发 |
| 密钥 AES-256-GCM 落库与更新留空不覆盖 | `internal/repository/incident_handler_repo_test.go` | 数据库字节非明文；更新其他字段且 `secret=""` 时原密钥保持完整 |
| `ReloadFromRepo` 并发读写零竞态与热生效 | `internal/alert/router_test.go` | `-race` 下 20 并发 Dispatch + 热 Reload 无数据竞争且立即按新规则路由 |
| Dry-Run 端点与非法 `handler_type` (`400082`) | `internal/api/handlers/incident_handler_test.go` | 返回逐处理器命中/跳过原因；非法类型返 HTTP 400 + `400082` |

## 9. 验收门

- [ ] `go build ./... && go test -race ./internal/alert/... ./internal/repository/... ./internal/api/handlers/...` 全绿
- [ ] `cd web && npm run lint && npm run build` 前端校验与构建零报错
- [ ] `000026` 迁移 up/down 可逆通过
- [ ] `golangci-lint run` 零新增告警
- [ ] §2 交付物逐项核对无遗漏，新增核心包覆盖率 `≥ 80%`
- [ ] V1 配置升级至 V2 启动后自动种子入库，既有行为零回归
- [ ] 严禁引入任何 GPL / AGPL 协议代码或依赖

## 10. 可提交节点

- 建议 commit：`feat(alert): add dynamic IncidentHandler routing rules, encrypted config store and UI（spec 13，PR V2-1A）`
