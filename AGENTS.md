# 项目开发规范（v2.0.0）

> **版本**：`v2.0.0`（2026-12-10）| **同步对齐**：[.specify/memory/constitution.md](.specify/memory/constitution.md) (`v2.0.0`)、`AGENTS.md` 与 `CLAUDE.md` 保持完全同步。

## 项目概览

**项目名**: `network-digital-twin`（ArgusNet）— 基于本体论的网络数字孪生与运维基础平台

**解决的核心痛点**:
1. **数据孤岛**: 控制器、CMDB、监控/时序库与告警源割裂，多源数据无法统一建模
2. **缺乏语义认知**: 传统图库与台账无网络业务语义，无法跨层穿透物理→协议→隧道→VPN→客户业务分析
3. **高阶运维断层**: 爆炸半径评估、告警收敛、根因排查（RCA）与安全受控 CLI 执行缺乏自动化与合规审计底座

**核心价值**: 通过 YAML Schema Registry 定义网络与业务本体（K8s CRD 风格），经插件式 Connector 与两层 EventBus 采集归一化后构建统一图孪生体（支持 PG17 + 内存图 `PGMemoryGraph` 与 Neo4j 双驱动），同时沉淀 PostgreSQL 17 持久化台账、告警收敛/RCA 排障、时序遥测、Batfish 仿真导出与受控 SSH/WebSSH 能力，通过 Gin REST API、内嵌 React Web UI 与 Streamable HTTP MCP 暴露给运维人员和外部 Agent 平台。

**整体架构**: 分层 IR（中间表示）管线设计 — `Connector → Normalizer → GraphAssembler → GraphDB`，每层只关心自己的转换，通过显式接口契约解耦。

**Go Module**: `gitlab.com/pml/network-digital-twin`

---

## 技术栈

| 类别 | 选型 | 说明 |
|------|------|------|
| 后端语言 | Go 1.26.1 | 主开发语言，`CGO_ENABLED=0` 静态编译 |
| HTTP API | Gin v1.12 (`internal/api/`) | REST API + 中间件链（CORS/RequestID/Logger/Tracing/Metrics/RateLimit/CircuitBreaker/Auth）+ Swagger (`swaggo`) |
| 前端 UI | React 19 + TypeScript 6 + Vite 8 + Ant Design 6 + Cytoscape + Three.js + Zustand (`web/`) | `oxlint` 校验，生产构建产物由 `internal/webfs/` (`//go:embed all:dist`) 嵌入 Go 二进制 |
| 本体定义 | YAML Schema Registry (`ontology/`, `gopkg.in/yaml.v3`) | K8s CRD 风格单一数据源，支持 `Extends` 继承，新增实体/关系零代码 |
| 持久化与元数据 | PostgreSQL 17 (`jackc/pgx/v5` + `golang-migrate/migrate/v4`) | 主库存储快照/审计/同步日志/告警/事件/RCA/配置/用户/布局/Provider/设备配置，以及 v5 凭据/图持久化/业务台账（`000001`~`000026`+） |
| 图数据库引擎 | `GraphDB` 接口双驱动：`PGMemoryGraph`（默认 `graph.driver: pg_memory`，PG17 + Go `RWMutex` 内存邻接图）/ Neo4j CE（可选 `graph.driver: neo4j`，支持 `GRAPH_DRIVER` 覆盖） | 逻辑多 DB 隔离（`db_name` / `_db`），强类型 `GraphDB` 查询（`GetNodeByURI`/`ListNodes`/`GetNeighbors`/`GetFullGraph`/`DiffDBs`），v5 起业务代码零原始 Cypher |
| 事件总线 | 两层架构：DataSource (Webhook/Kafka) + EventBus (`channel` / `IBM/sarama` Kafka) | 支持 Kafka 不可用自动降级内存 Channel |
| 时序监控 | InfluxDB Provider (`internal/provider/`) | 动态数据接入与骨干语义模板查询 |
| 分析与仿真 | 纯算法引擎 (`internal/engine/`) + 外部 SOP/AIOps (`internal/sop/`) + Batfish ZIP 导出 | 爆炸半径（Impact/SPOF）、流式 RCA、Batfish 仿真快照导出 |
| MCP 协议 | `modelcontextprotocol/go-sdk` (`internal/mcp/`) | 统一挂载于 `/mcp/*path`（Streamable HTTP，共用 8080 端口，v5 强制 `middleware.Auth`）及 stdio 客户端 |
| 可观测性 | `log/slog` + Prometheus (`/metrics`) + OpenTelemetry (`otel`) | 结构化日志、指标采集与分布式追踪（未设 `OTelEndpoint` 时 Noop） |
| 配置与鉴权 | Viper (`internal/config/`) + JWT / OAuth2 / 静态 API Key (`pkg/auth/`, `internal/user/`) | 支持 YAML + 环境变量覆盖 + 数据库动态配置 |
| 质量与测试 | `gofmt` / `go vet` / `golangci-lint` (`.golangci.yml`) / `testify` / `testcontainers-go` | 单元测试（`-race`）、集成测试（`-tags=integration`）、E2E（`-tags=e2e`） |
| 开源协议合规 | MIT / BSD / Apache-2.0 / ISC | **严禁引入任何 GPL / AGPL 协议代码或依赖**（Go 与 npm 均须校验） |

---

## 核心功能模块（`main` 现网 + v5 演进）

| # | 模块 | 包路径 | 职责 |
|---|------|--------|------|
| 1 | Schema Registry | `internal/schema/` | YAML 本体定义加载、EntityType/RelationType 注册与查询、校验、`Extends` 继承与多标签解析 |
| 2 | Connector 框架 | `internal/connector/` | 插件式数据源接口 + Registry + `ConnectorFactory` + 公共 `httpclient`（Auth/Retry/RateLimit/Pagination）+ `mock`/`netbox`/`cmdb`/`controller` |
| 3 | 归一化与组装 IR | `internal/normalizer/`, `internal/assembler/` | 字段标准化与不可变 URI 生成；节点转换、关系推导、多 Label 组装与孤儿边校验 |
| 4 | 图数据库驱动 | `internal/graph/` | `GraphDB` 强类型接口 + 双驱动（v5 默认 `PGMemoryGraph` + `Neo4jClient` 兼容）、逻辑多 DB 隔离与属性级 Diff |
| 5 | 快照管理与并发锁 | `internal/snapshot/` | 快照创建/恢复/列表/删除/属性级对比（基于强类型 `GetFullGraph`/`DiffDBs`）、PG17 Gzip Blob + `graph_hash` 与 YAML 双源归档、MetaCache、AuditLog 与 `GraphLock` (`sync.RWMutex`) |
| 6 | 事件总线 | `internal/events/` | 两层事件架构：Webhook/Kafka DataSource 与 Channel/Kafka EventBus（含自动降级） |
| 7 | PostgreSQL 仓储 | `internal/repository/` | `pgxpool`、`golang-migrate` 迁移（`migrations/000001~000026`+）及各领域 PG/内存仓储实现 |
| 8 | 分析与仿真引擎 | `internal/engine/` | 只读图分析：爆炸半径（`ImpactEngine`）、SPOF 与主备冗余评估、RCA/Simulation 扩展 |
| 9 | 告警与根因排障 | `internal/alert/`, `internal/sop/` | 告警归一化/去重/聚合/关联/静默防抖、事件收敛（Incident）、外部 SOP 流式 RCA 与 v5 `IncidentHandler`/Outbox |
| 10 | 数据源与遥测 | `internal/provider/` | 外部数据源管理与 InfluxDB 时序指标查询 |
| 11 | 认证与用户 | `internal/user/`, `pkg/auth/` | JWT、OAuth2、静态 API Key 与 RBAC 角色管理 |
| 12 | 业务编排层 | `internal/service/` | `SyncService`（含手工 CMDB 台账融合、CSV/JSON 导入及 `FullSync` 释放 `GraphLock` 后的可选 `DeviceCredentialFetcher` 凭据指纹去重同步与人工覆盖保护）/`SnapshotService`/`AnalysisService`/`DeviceService`/`AlertService`/`RCAService`/`AuthService`/`ConfigManager`/`ConnectorService`/`ProviderManager`/`Scheduler` |
| 13 | MCP Server | `internal/mcp/` | 8+ 个 MCP 工具注册（`NewNetworkTwinServer(..., opts ...MCPOption)`）与执行层，与 `internal/api/handlers/mcp.go` 元数据双端同步 |
| 14 | Gin HTTP API | `internal/api/` | 路由注册、中间件链、`response` 统一信封与 6 位 `HHHMMX` 错误码、Batfish 导出与 SPA 路由兜底 |
| 15 | 内嵌前端与 Web UI | `internal/webfs/`, `web/` | React 19 管理台与大屏可视化（含 `/cmdb/devices` 设备资产页与批量导入、 `/bastion` 堡垒机凭据/审计与 `asciinema-player` 录像回放页、可复用 `<WebSSHTerminalDrawer />` 终端抽屉及拓扑详情“打开终端”入口）；`webfs` 内嵌 `all:dist` |
| 16 | 可观测与配置 | `internal/observability/`, `internal/config/` | 彩色 slog、Prometheus 指标、OTel Tracing、Viper 配置加载与 env 覆盖 |
| 17 | 受控 SSH 网关（v5） | `internal/bastion/` | 设备扩展属性、AES-256-GCM SSH 凭据（支持 `FullSync` 无侵入自动同步去重且绝不覆盖运维手工绑定）、AI 专属只读 SSH 池（`1+8` 串行队列/白名单/脏 Shell 销毁）、独立直连 WebSSH + 一次性 Ticket + `.cast.gz` 录像审计 |

---

## 代码组织规范

### 包结构

```
network-digital-twin/
├── cmd/
│   ├── server/main.go               # 主服务入口 (Gin HTTP + /mcp/*path + Web UI)
│   ├── migrate-data/                # 数据迁移工具
│   ├── mcp-client/                  # MCP 调试客户端
│   └── *-test / pipeline-demo/      # 联调与演示工具
├── internal/                        # 私有业务代码，禁止外部导入
│   ├── config/                      # Viper 全局配置与环境变量覆盖
│   ├── schema/                      # Schema Registry (ontology 加载/继承/校验)
│   ├── connector/                   # Connector 接口/工厂/HTTP 公共层 + netbox/cmdb/controller/mock
│   ├── normalizer/                  # 归一化引擎 (Resource → NormalizedResource)
│   ├── assembler/                   # GraphAssembler IR 层 (NormalizedResource → GraphModel)
│   ├── graph/                       # GraphDB 强类型接口 + PGMemoryGraph (v5) / Neo4j 实现
│   ├── snapshot/                    # 快照生命周期/导出导入/AuditLog/GraphLock
│   ├── events/                      # 两层事件总线 (Channel / Kafka)
│   ├── engine/                      # 只读分析引擎 (ImpactEngine / RCA / Simulation)
│   ├── alert/                       # 告警归一化、去重、关联聚合与事件管理
│   ├── sop/                         # 外部 AIOps / SOP 流式诊断客户端
│   ├── provider/                    # 外部时序/数据源适配器 (InfluxDB 等)
│   ├── user/                        # 用户与角色领域模型
│   ├── bastion/                     # [v5] AES 凭据、AI 只读 SSH 池、VRPv8 解析器、WebSSH Ticket & .cast
│   ├── repository/                  # PG17 连接池、migrations/000001~000026+ 与各域 PG/Mem Repository（含 bastion_repo.go 和 manual_cmdb_repo.go）
│   ├── service/                     # 业务编排 Service 层
│   ├── mcp/                         # MCP Server 注册中心与工具实现
│   ├── api/                         # Gin HTTP API (server.go, response/, middleware/, handlers/)
│   ├── observability/               # slog 彩色 Handler、Prometheus 指标、OTel Tracing
│   └── webfs/                       # 内嵌前端静态资源 (//go:embed all:dist)
├── pkg/                             # 跨包复用的无状态工具 (auth/, crypto/, utils/)
├── ontology/                        # YAML 本体定义 (device/interface/link/vpn/tunnel/... + relations.yaml)
├── configs/                         # 运行配置文件 (config.yaml, connectors.yaml)
├── web/                             # React 19 + TS 6 + Vite 8 + AntD 6 前端工程
├── docs/                            # 架构文档、API 集成指导、swagger/、spec-kit-execution-guide.md
├── changelog/                       # 演进记录与 v5 PR Spec 看板 (changelog/v5/spec/)
├── specs/                           # Spec-Kit 执行留痕目录 (specs/NNN-slug/)
├── test/e2e/                        # E2E 测试套件
├── testdata/                        # 测试 Fixtures 与 Golden Files
└── deploy/                          # Dockerfile 与 docker-compose.yml
```

**包命名规则**:
- `internal/` 下的包禁止被外部项目导入
- 包名 = 目录名，使用小写单词，不用下划线（如 `normalizer`、`bastion` 而非 `norm_engine`）
- 每个包只暴露必要的接口和类型，实现细节不导出（小写开头）
- 单文件建议 ≤ 400 行、硬上限 800 行，超出应按职责拆分
- `internal/snapshot/` 按职责分文件（生产源文件均不超过 400 行）：`manager.go`（管理器本体、构造函数与当前生效快照）、`lifecycle.go`（创建、列表与缓存预热、删除）、`restore.go`（恢复）、`diff.go`（对比及结果类型）、`load.go`（冷加载、持锁读取、钉住与淘汰）、`persistence.go`（归档提交、描述更新、移除与读取）、`retention.go`（TTL 清理）、`archive_lock.go`（归档锁）、`archive_blob.go`（Gzip Blob 编解码）、`graphlock.go`（图锁）、`name.go`（快照名校验）、`audit.go`（审计日志）、`exporter.go` / `importer.go`（YAML 归档导出与导入）

### 各层职责边界

| 层 | 输入 | 输出 | 依赖 Schema? | 职责 | 禁止事项 |
|---|------|------|-------------|------|---------|
| **Connector** | 外部数据源 | `Resource` | ❌ | 采集原始数据 | 不做字段映射、不做校验 |
| **Normalizer** | `Resource` | `NormalizedResource` | ✅ EntityType | 字段标准化、URI 生成（**只处理节点**） | 不处理关系推导 |
| **GraphAssembler** | `NormalizedResource` | `GraphModel` | ✅ EntityType.relationFields + RelationType | 节点转换 + 关系推导 + 孤儿边校验 | 不操作数据库 |
| **GraphDB** | `GraphModel` / 强类型查询 | 存储读写与遍历 | ❌ | PG17+内存图双写 / Neo4j 读写与逻辑 DB 隔离 | 不读 Schema、不做业务判断 |

**数据流管线**:
```
Connector → Resource → Normalizer → NormalizedResource → GraphAssembler → GraphModel → GraphDB
```

### 跨模块调用规则

```
HTTP API (Gin) / MCP Server (/mcp/*path) → Service 层 → Engine / GraphDB / SnapshotManager / Repository / Bastion
                                               ↓
                                   SchemaRegistry ← Normalizer ← Connector
                                               ↓
                                   GraphAssembler → GraphDB
```

**调用规则**:
1. **HTTP API / MCP → Service**: Handler 与 MCP 层只做参数解析、鉴权上下文提取与响应封装，**不包含业务逻辑**，统一通过 `HandlerDeps` 或 `MCPOption` 注入 Service/Gateway
2. **Service → 下层**: Service 是编排层，组合 Connector、Normalizer、Assembler、GraphDB、SnapshotManager、Repository 等接口
3. **共享 GraphLock**: `SyncService`、`SnapshotManager`、`AnalysisService` 与 Batfish 导出共享同一个 `GraphLock` 实例，保证 `FullSync` 发布、`IncrementalSync`、`Restore`、手工设备写图，以及快照加载、淘汰、删除和 TTL 清理互斥
4. **Connector 不调用 Normalizer**: Connector 只输出 `Resource`，由 `SyncService` 串联管线
5. **GraphDB 不知道 Schema**: GraphDB 只接收 `GraphModel` 与强类型查询参数；**除 `internal/graph/neo4j.go` 内部外，v5 业务代码严禁拼接原始 `MATCH (` Cypher 字符串**
6. **Engine 层只读**: `ImpactEngine`/分析引擎只通过 `GraphDB` 强类型只读方法读取图，不写入
7. **显式依赖注入**: 所有依赖通过 `NewXxx(...)` 构造函数注入，**禁止全局变量与 `init()`**
8. **MCP 工具双端同步**: 新增 MCP 工具须同步更新 `internal/mcp/registry.go`（`tools.go`）与 `internal/api/handlers/mcp.go` 元数据清单

**MCP 工具分类（当前 9 个工具：7 只读 + 2 写操作）**:

| 类型 | 工具 | 说明 |
|------|------|------|
| 只读 | `query_topology`, `evaluate_blast_radius`, `query_snapshot`, `query_monitor`, `query_device_info`, `query_topology_live`, `run_huawei_readonly_cli` | 无副作用，安全可重试，统一经 `/mcp` + `/mcp/*path` `middleware.Auth` 鉴权（`run_huawei_readonly_cli` 由 `WithBastionGateway` 条件注册） |
| 写操作 | `sync_data`, `restore_snapshot` | 有副作用，明确标记并记录审计日志 |

---

## 规范（并发、超时、重试、容错与安全）

### 并发保护 — GraphLock

```go
type GraphLock struct {
    mu sync.RWMutex
}
```

| 操作 | 锁类型 | 说明 |
|------|--------|------|
| `Restore` | 写锁 `Lock()` | 单事务 `CloneDB` 原子替换 default 期间禁止其他写入；失败或超时时 default 保持不变 |
| `FullSync` | 写锁 `Lock()` | 锁外采集，锁内校验基准、合并台账、组装并调用 ReplaceGraph 原子替换 |
| 手工 CMDB 变更 | 写锁 `Lock()` | 锁内复核图和台账，写入失败时补偿恢复 |
| `IncrementalSync` | 写锁 `Lock()` | Upsert/DeleteByURIs 期间禁止其他写入 |
| 在线图拓扑查询 / 爆炸半径 / MCP 只读查询 | 读锁 `RLock()` | 允许并发读，阻塞写 |
| 快照冷加载、LRU 淘汰、删除、修改描述和 TTL 清理 | 写锁 `Lock()` | 写锁内复核并加载，再淘汰最旧的快照库。多步读读完之前，所读快照库不会被清空 |
| `Snapshot.Create` | 读锁 `RLock()` | 只覆盖读取 `default` 全图。归档和随后的 TTL 清理在锁外执行。`FullSync` 释放写锁后才调用 `CreateFromData` |
| 快照拓扑分页、爆炸半径、Batfish 导出 | 读锁 `RLock()` | 经 `AcquireRead` 先加载、再持读锁复核，返回的一律是读锁。Batfish 读完图即释放，配置查询和 ZIP 生成在锁外 |
| `Snapshot.Diff` | 读锁或写锁 | 容量不小于 2 时持读锁比较两端，否则持写锁补载并比较。两端都比较完才淘汰 |

`GraphLock` 不可重入，持锁期间不得调用 `EnsureLoaded` 或 `AcquireRead`。`AcquireRead` 成功后必须执行返回的 `release()`，它只返回读锁：读锁复核连续未命中时，改为持写锁加载并钉住该快照，取得读锁后解钉，钉住期间不淘汰。冷加载、删除、修改描述和 TTL 清理在图写锁内访问归档存储，因此都限时 30s（`archiveTimeout`），时限从拿到图写锁之后起算。同时需要多把锁时，依次获取 `GraphLock`、`archiveMu` 和元数据锁。

**规则**: 必须使用 `defer lock.Unlock()` / `defer lock.RUnlock()`，禁止在锁内执行不可控外部网络阻塞 I/O。

### V3 手工 CMDB 与同步合并（Spec16）

- `000024_manual_cmdb_devices` 保存人工台账。控制器沿用 `name → serial_number`，与手工设备仅按完整 `device:<serial_number>` 融合。禁止根据 IP 或展示名猜测身份。CSV 和 JSON 单批至多 2000 行，预检不写库，错误整批拒绝。
- `FullSync` 在锁外采集。控制器采集失败或图基准过期时保留当前图。锁内读取最新台账，手工设备通过 Normalizer 进入组装管线。双源以控制器为准，`locked_fields` 指定人工优先字段。仅启用整机锁时保护管理 IP、主机名、厂商及型号，状态仍由控制器更新。
- 当前合并顺序为设备去重和字段保护 → Assemble → 双驱动单次 ReplaceGraph。后续在组装后、发布前依次接入 Spec10 业务融合和 Spec17 锁定拓扑层。两者尚未实现。
- 两类设备共用 `device_ext_attrs` 绑定已有 SSH 凭据，键为去前缀 UID。Spec04b 自动同步在图锁外执行，保留非空人工绑定。双源撤销人工记录保留控制器及扩展，纯手工删除同时移除扩展和绑定，凭据实体及审计保留。

### 事件总线防丢

```
DataSource (Webhook/Kafka) → publisher.Publish(event) → [EventBus: Channel / Kafka] → consumer.Consume(handler) → GraphLock → IncrementalSync
```

- Webhook 写入 EventBus 后**立即返回 202 Accepted**；Channel 满时非阻塞返回 `503 Service Unavailable`（`503011`）
- 单协程串行消费保证顺序；`event_bus.mode=kafka` 且 Kafka 不可用时自动降级到内存 Channel

### 超时、重试与容错

| 场景 | 策略 |
|------|------|
| 数据库/外部调用 | 所有外部操作必传 `context.Context` 首参，通过 `ctx` 控制超时与取消 |
| HTTP Server | `ReadHeaderTimeout: 10s`，优雅停机 `Shutdown(5s)` + EventBus 先停 consumer 再停 publisher (`10s`) |
| 孤儿边 | 跳过 + `Warn` 日志，不阻断整批同步，`SyncResult.OrphanEdgesSkipped++` |
| Schema 校验失败 | 启动加载失败则 fail-fast 退出；单条 Resource 校验失败跳过 + `Error` 日志不阻断整批 |
| 外部设备 5xx 防误熔断 | 外部设备 SSH / Webhook / IM 失败返回 5xx 前调用 `c.Set("skip_global_cb", true)`，避免击穿全局熔断器导致全站 503 |

### 安全、脱敏与鉴权红线

1. **认证与路由白名单**（`internal/api/middleware/auth.go`）：`/api/v1/*` 与（v5 起）`/mcp/*path` 均受 `middleware.Auth` 保护（支持 JWT 与静态 API Key）；仅显式白名单路径（`/health`、`/metrics`、`/swagger/*`、`/api/v1/auth/{config,login-url,login,callback,dev-login}`）及 `GET /api/v1/webssh/*` WS 升级路径放行（交由 `WebSSHHandler` 原子核销 30s 一次性 Ticket，而 `POST /api/v1/webssh/tickets` 仍严格走 JWT / API Key 鉴权）。
2. **凭据加密与强制脱敏**：SSH 密码/私钥等凭据使用 AES-256-GCM 密文落盘；Go 响应结构体密文字段标注 `json:"-"`，仅返回 `has_secret: bool`；**任何 API 与日志严禁打印明文密码、私钥、Token 或连接串密码**。
3. **AI SSH 池与 WebSSH 物理隔离**：AI 只读执行走专属连接池（单设备 `1+8` 有界串行队列、15s 缓存、`singleflight.DoChan` 独立取消隔离、10s/15s 两段超时、180s 空闲回收、华为 VRPv8 白名单/大表/发包硬拦截、超时或异常提示符脏 Shell 立即 `Close()` 销毁，失败返回 `500061` 前设置 `skip_global_cb=true` 且熔断器 `ReleaseHalfOpen` 防永久 503 死锁）；人类 WebSSH（`internal/bastion/webssh_dialer.go` + `internal/api/handlers/webssh.go`）先经 `POST /api/v1/webssh/tickets` 换取 30s 一次性防重放票据，再按需独立直连新建 `*ssh.Client` + PTY（单设备并发上限 3、`15min` 空闲自动断连、基于 `stdout` 虚拟单行缓冲的 `PTYCommandExtractor` 精准提取 Tab 补全/退格/历史命令并屏蔽 `---- More ----` 翻页与密码提示行、Asciinema v2 `.cast` 按日落盘且单文件 50MB 止写、`Close()` 后原子流式压缩为 `.cast.gz` + 90 天清理 + `cast_max_total_mb` 默认 5GB LRU 磁盘配额治理，下载接口透明解压兼容 `.cast`/`.cast.gz`），**绝不借用 AI 池、绝不占 AI 队列**，会话断开立即 `Close()` 释放 VTY。
4. **参数化查询与路径防穿越**：SQL 统一 `$1, $2` 占位符，Cypher 统一 `$param` 绑定；文件下载（如 `GET /api/v1/bastion/audits/:id/cast`）必须做路径穿越与符号链接越界校验（越界返回 `403063`），前端通过 `fetch` 携带 `Authorization` Header 构造 Blob URL 传入 `asciinema-player` 并在卸载时 `URL.revokeObjectURL`。

### HTTP API 可靠性

#### 统一 JSON 响应格式（`internal/api/response`）

所有标准 REST API 必须使用 `internal/api/response`：

```go
type Response struct {
    Code    ErrorCode `json:"code"`             // 业务错误码，0 = 成功
    Message string    `json:"message"`          // 人类可读描述
    Data    any       `json:"data,omitempty"`   // 业务数据
}
```

- 成功：`response.OK(c, data)`（200）/ `response.Created(c, data)`（201）/ `response.PageResponse`
- 失败：`response.Fail(c, httpCode, errCode, msg)`
- 协议例外：SSE 流（`/api/v1/rca/analyze/stream`）、WebSocket（`/api/v1/webssh/:device_uid`）、二进制/文本流下载（Batfish ZIP、`.cast` 录像）、`/metrics` 与 `/mcp/*path`

#### 错误码规范（6 位 `HHHMMX` 格式）

- `HHH` = HTTP 状态码类别（`400/401/403/404/429/500/501/503`）
- `MM`  = 模块编号：
  - `00` 通用 | `01` Sync | `02` Snapshot | `03` Topology | `04` Device | `05` Monitor
  - **v5 扩展模块段**：`06` Bastion/WebSSH/手动 CMDB | `07` Graph/VPN/BizService/Influx | `08` 告警治理/IncidentHandler/Outbox/自监控
- `X`   = 模块内序号（`0-9`）

#### 限流与熔断

- **限流**（`internal/api/middleware/ratelimit.go`）：令牌桶，超限返回 `429` + `429001`
- **熔断器**（`internal/api/middleware/circuitbreaker.go`）：三态模型（Closed → Open → HalfOpen），触发后返回 `503` + `503001`；带 `skip_global_cb` 标记的外部上游错误不计入全局熔断计数

---

## 数据库与存储规范

### PostgreSQL 17 规范（主持久化库）

- 驱动与迁移：`jackc/pgx/v5`（`pgxpool`）+ `golang-migrate/migrate/v4`
- 迁移脚本落位：`internal/repository/migrations/0000NN_<name>.{up,down}.sql`（当前已有 `000001` ~ `000026`），**必须成对编写且可逆执行**
- 字段约定：时间列统一 `TIMESTAMPTZ(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3)`；JSON 结构使用 `JSONB NOT NULL DEFAULT '{}'::jsonb` 或 `'[]'::jsonb`（API 出口严禁 `null`）
- 写入约定：参数化 `$1, $2...`，幂等写入采用 `ON CONFLICT (...) DO UPDATE`；图属性增量合并采用 `props_jsonb = graph_nodes.props_jsonb || EXCLUDED.props_jsonb`；快照归档在 `snapshots.{graph_hash,compressed_graph_blob}` 持久化 Gzip 压缩 JSON（`pgSnapshotRepo.List()` 严禁 `SELECT compressed_graph_blob`，仅 `GetByName` 读取；`EnsureLoaded` 优先从 PG Blob 解压恢复，空时回退本地 YAML）
- 装配顺序红线（v5 `spec_05` 起）：`pgPool` 初始化与 `RunMigrations` 须前置至 `GraphDB` 初始化之前，确保 `PGMemoryGraph` 启动即可预热 `default` 逻辑库

### 图数据库驱动规范（双驱动兼容）

- **逻辑 DB 隔离**：所有 `GraphDB` 方法显式携带 `db` 参数（默认 `"default"`，快照名为对应逻辑 DB）。通过配置 `graph.driver`（默认 `"pg_memory"`，可选 `"neo4j"`，支持 `GRAPH_DRIVER` 环境变量覆盖）一键切换。`PGMemoryGraph` 按 `db_name` 隔离并先提交 PG 事务再更新内存图；`Neo4jClient` 由驱动层强制注入 `$_db`，所有内部 Cypher 必须带 `WHERE n._db = $_db` 且维护 `(_db, uri)` 复合索引。
- **强类型演进**：v5 起业务层（`SnapshotManager`、`BatfishExportHandler`、`AnalysisService`、`ImpactEngine`）统一调用 `GetNodeByURI` / `ListNodes` / `GetNeighbors` / `GetFullGraph` / `DiffDBs`，`PGMemoryGraph.Query` 返回 `ErrCypherUnsupportedInPGMemory` 防止 Cypher 耦合回流。
- **多标签索引**：节点 `Labels` 含完整继承链（如 `["Resource", "Device"]`），驱动层须为所有标签建索引以保证按基类查询语义一致。

---

## 构建、测试与部署说明

- **前端嵌入注意事项（`internal/webfs`）**：`internal/webfs/webfs.go` 使用 `//go:embed all:dist`，仓库不提交构建产物；在冷克隆工作区执行全仓 `go build ./...` / `go test -race ./...` 前，需确保 `internal/webfs/dist/` 存在（生产/Docker 由 `deploy/Dockerfile` 复制 `web/dist` 注入）。
- **常用命令**：
  - 格式化与静态检查：`gofmt -l .`、`go vet ./...`、`golangci-lint run --timeout=5m`（`make lint`）
  - 单元测试与竞态检测：`go test -race ./...`、`go test -race -cover ./internal/<pkg>/...`
  - 集成测试与 E2E：`make test-integration`（`-tags=integration`，需 Docker）、`make test-e2e`（`-tags=e2e`）
  - Swagger 文档更新：`make swagger`（`swag init --parseDependencyLevel 1 --parseInternal -g cmd/server/main.go -o docs/swagger`）
  - 前端检查与构建：`cd web && npm run lint && npm run build`
- **部署架构**：`deploy/docker-compose.yml` 默认以 `GRAPH_DRIVER=pg_memory` 运行（Go 单二进制内嵌前端 + PostgreSQL 17 + Kafka），**本地开发与默认部署仅依赖 PostgreSQL 17，无需启动 Neo4j**；Neo4j 已迁入 `profiles: ["neo4j"]` 可选组，仅在需要回退 Neo4j 驱动时通过 `--profile neo4j` 按需启用。

---

## 编码规范（基于 Effective Go 提炼的 20 条核心规范）

### 命名规范

**1. 包名小写短词，与目录名一致**
```go
// ✅ package normalizer / package bastion
// ❌ package Normalizer / package norm_engine
```

**2. 接口用方法名 + er 后缀命名，多方法接口用名词**
```go
type Reader interface { Read(p []byte) (n int, err error) }
type GraphDB interface { ... }
type Connector interface { ... }
```

**3. 导出用大写开头，不导出用小写开头，getter 通常不加 Get 前缀**（`SchemaRegistry.GetEntityType` 等既有方法为例外）

**4. 使用 MixedCaps 而非下划线**（`GraphAssembler`, `NormalizedResource`, `SyncEvent`）

**5. 接收者用类型缩写，1–2 个字符**（`func (a *GraphAssembler) Assemble(...)`，不用 `self`/`this`）

### 错误处理

**6. 错误必须处理，不允许静默吞掉**（禁止无理由 `result, _ := ...`）

**7. 使用 `fmt.Errorf` + `%w` 包装错误，携带操作上下文**
```go
return fmt.Errorf("normalize resource %s/%s: %w", resource.Kind, resource.ID, err)
```

**8. 错误信息小写开头，不加句号**

**9. 用 `errors.Is` / `errors.As` 做错误判断，不用字符串比较**

**10. 定义哨兵错误用于业务判断**（如 `ErrSchemaNotFound`、`ErrConnectorNotFound`、`ErrEventQueueFull`、`ErrDBNotExists`、`ErrCypherUnsupportedInPGMemory`）

### 日志规范

**11. 使用结构化日志（`log/slog`），不用 `fmt.Println` / `log.Printf`**

**12. 日志级别规范**：`Debug`（单条处理详情）、`Info`（关键业务里程碑）、`Warn`（可恢复跳过/降级）、`Error`（不可恢复错误）

**13. 日志中不输出完整大对象与任何敏感凭据，只输出关键标识与计数**

### 并发编程

**14. 用 `context.Context` 作为首参传递取消信号和超时，不放入 struct，不用全局超时变量**

**15. 用 channel + goroutine 做异步解耦，不用深层回调**（EventBus Publisher/Consumer 模式）

**16. 用 `sync.RWMutex` 区分读写锁**（`GraphLock` 模式）

**17. `defer` 释放锁和资源，确保异常路径也能释放**

**18. 关闭 EventBus 与后台协程前确保发送方已通过 `context` 停止，先停 consumer 再停 publisher**

### 架构与注入

**19. 用 `interface` 做跨模块依赖注入，不依赖具体实现结构体**

**20. 构造函数统一用 `NewXxx(...)` 命名，返回接口或指针，禁止全局变量与 `init()`**

---

## 关键约束速查

| 约束 | 说明 |
|------|------|
| URI 不可变 | 由 `identity.stableKeys` + `uriTemplate` 生成，禁止使用 hostname/IP 等可变属性 |
| 新增实体/关系零代码 | 优先通过 `ontology/*.yaml` + `relations.yaml` 扩展 |
| GraphDB 不读 Schema | 只接收 `GraphModel` 与强类型查询参数；v5 业务层禁写原始 `MATCH (` Cypher |
| 写操作互斥 | `FullSync` / `IncrementalSync` / `Restore` / 手工设备写图，以及快照加载、淘汰、删除和 TTL 清理，共享 `GraphLock` 写锁互斥 |
| 统一响应与错误码 | REST API 统一走 `internal/api/response` + 6 位 `HHHMMX`（`MM=00`~`08`） |
| 凭据强制脱敏 | AES-256-GCM 密文落盘、`json:"-"`、日志与响应零明文 |
| WebSSH 与 AI SSH 隔离 | AI 专属连接池（`1+8` 队列 + 脏 Shell 销毁）与人工 WebSSH 独立直连 100% 物理隔离 |
| MCP 双端同步与鉴权 | 新增 MCP 工具同步登记 `registry.go` 与 `handlers/mcp.go`；`/mcp/*path` 走 `middleware.Auth` |
| PG17 可逆迁移 | `0000NN_*.{up,down}.sql` 成对可逆，JSONB 非 `null`，SQL 参数化 `$1, $2` |
| 孤儿边不阻断 | 跳过 + `Warn`，不阻断整批同步 |
| 快照归档保留 | 清理活跃逻辑 DB 不删除 YAML/Gzip 快照归档 |
| 开源协议红线 | 严禁引入任何 GPL / AGPL 协议代码或依赖 |
