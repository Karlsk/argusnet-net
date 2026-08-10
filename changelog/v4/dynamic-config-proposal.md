# V4 动态系统配置与前端配置中心方案

> **背景**：随着项目演进到 V3 阶段，许多运维和系统核心参数（如同步频率、快照保留 TTL、数据源连接凭证等）
> 散落在配置文件 `configs/config.yaml` 和 `configs/connectors.yaml` 中。
> 为了方便非技术运维人员使用，需要提供一个**前端配置中心界面**，支持动态查看、修改并实时生效系统参数。

---

## 1. 整理：哪些参数最适合通过界面配置？

根据系统各模块特点，推荐将参数分为四大板块，在前端以 Tab 分页呈现：

### 1.1 同步控制参数 (Sync & Scheduler Settings)

| 参数项 | 数据类型 | 推荐编辑控件 | 作用描述 | 对应后端代码关联 |
|------|---------|------------|---------|----------------|
| **自动全量同步开关** | `boolean` | 开关 (Switch) | 是否在后台启动定时全量拉取同步 | 新增参数 |
| **定时同步周期** | `string` | 下拉/Cron 表达式 | 全量同步执行的周期（如每小时、每天、或自定义 Cron `0 0 * * *`） | V3-10 `FullSync 调度器` |
| **事件总线运行模式** | `enum` | 下拉框 (Select) | `channel`（内存，零开销）或 `kafka`（持久化） | `cfg.EventBus.Mode` ([config.go:78](file:///Users/tethrnet/Documents/workspace/NetworkDigitalTwinPlatform/internal/config/config.go#L78)) |
| **Webhook 缓冲容量** | `number` | 输入框 (Number) | 内存事件总线 Channel 的队列缓冲区上限 | `cfg.Channel.BufferSize` ([config.go:53](file:///Users/tethrnet/Documents/workspace/NetworkDigitalTwinPlatform/internal/config/config.go#L53)) |

### 1.2 快照生命周期管理 (Snapshot & TTL Settings)

| 参数项 | 数据类型 | 推荐编辑控件 | 作用描述 | 对应后端代码关联 |
|------|---------|------------|---------|----------------|
| **快照自动保留天数** | `number` | 输入框 (天数) | 超过此天数的快照会自动清理，`0` 表示永久保留 | `cfg.Snapshot.RetentionDays` ([config.go:44](file:///Users/tethrnet/Documents/workspace/NetworkDigitalTwinPlatform/internal/config/config.go#L44)) |
| **自动 Checkpoint 开关**| `boolean` | 开关 (Switch) | 全量同步成功后，是否自动创建基线快照 | V3-08 `auto_create_on_fullsync` |
| **最大活跃快照缓存数** | `number` | 输入框 (个) | Neo4j 逻辑 DB 最大加载活跃数限制，超出走 LRU 清除 | `cfg.Snapshot.MaxActive` ([config.go:43](file:///Users/tethrnet/Documents/workspace/NetworkDigitalTwinPlatform/internal/config/config.go#L43)) |

### 1.3 数据源连接器配置 (Connector Credentials)

> **注意**：此处配置配合前端提供 **「测试连接 (Test Connection)」** 按钮，验证联通性后方可保存。

| 参数项 | 推荐编辑控件 | 作用描述 | 对应后端代码关联 |
|------|------------|---------|----------------|
| **Netbox 配置** | JSON Form / 文本框 | Netbox API Base URL 和 API Token 凭证 | [netbox.go](file:///Users/tethrnet/Documents/workspace/NetworkDigitalTwinPlatform/internal/connector/netbox/netbox.go) |
| **CMDB 配置** | JSON Form / 文本框 | CMDB 基础访问 URL、Token/Basic Auth | [cmdb/](file:///Users/tethrnet/Documents/workspace/NetworkDigitalTwinPlatform/internal/connector/cmdb) |
| **Controller 凭证** | 文本框 / 密码框 | 真实设备控制器 IP、用户名、密码与对接协议类型 | [controller/](file:///Users/tethrnet/Documents/workspace/NetworkDigitalTwinPlatform/internal/connector/controller) |

### 1.4 API 限流与熔断策略 (Rate Limit & Circuit Breaker)

| 参数项 | 数据类型 | 推荐编辑控件 | 作用描述 | 对应后端代码关联 |
|------|---------|------------|---------|----------------|
| **API 最大令牌桶速率** | `number` | 输入框 (req/s) | 接口限流每秒生成的令牌数 | `RateLimit` 中间件 ([ratelimit.go](file:///Users/tethrnet/Documents/workspace/NetworkDigitalTwinPlatform/internal/api/middleware/ratelimit.go)) |
| **API 最大并发突发数** | `number` | 输入框 (个数) | 接口限流令牌桶最大容量 | `RateLimit` 中间件 ([ratelimit.go](file:///Users/tethrnet/Documents/workspace/NetworkDigitalTwinPlatform/internal/api/middleware/ratelimit.go)) |
| **熔断触发错误阀值** | `number` | 输入框 (次) | 连续 5xx 错误达到此次数时触发自动断路熔断 | `CircuitBreaker` 中间件 ([circuitbreaker.go](file:///Users/tethrnet/Documents/workspace/NetworkDigitalTwinPlatform/internal/api/middleware/circuitbreaker.go)) |
| **熔断冷却时间** | `number` | 输入框 (秒) | 熔断器进入 Half-Open 状态前的冷却睡眠秒数 | `CircuitBreaker` 中间件 ([circuitbreaker.go](file:///Users/tethrnet/Documents/workspace/NetworkDigitalTwinPlatform/internal/api/middleware/circuitbreaker.go)) |

---

## 2. 后端支撑架构设计

由于参数需要在运行期间动态调整，传统的 `config.yaml` 静态文件读取和 Viper 环境变量读取无法完美满足界面修改并动态热重载的需求。

### 方案设计：**Viper 热重载 + PostgreSQL 动态存储双轨制**

```
 ┌──────────────────────┐
 │ 前端配置中心表单提交 │
 └──────────┬───────────┘
            │
      [POST /api/v1/config]
            │
            ▼
 ┌──────────────────────┐
 │  PG 数据库保存 & 归档 │
 └──────────┬───────────┘
            │
            ├─────────────────────────────────────────────┐
            ▼ (立刻应用)                                    ▼ (同步备份)
 ┌────────────────────────────────────────┐    ┌──────────────────────────────────┐
 │      内存服务实例重载 (Dynamic Reload)   │    │  本地 yaml 文件回写备份 (Viper)  │
 ├────────────────────────────────────────┤    └──────────────────────────────────┘
 │  - 重启 Scheduled Ticker/Cron          │
 │  - 重置 RateLimit 令牌桶参数           │
 │  - 更新 ConnectorRegistry 句柄          │
 └────────────────────────────────────────┘
```

### 2.1 数据流设计
1. **获取配置 `GET /api/v1/config`**：
   * 后端优先从 PG 配置表读取最新行。如果 PG 无记录或未启用，读取 Viper 内存中的默认配置并返回给前端。
2. **保存配置 `POST /api/v1/config`**：
   * 前端提交最新的表单 JSON。
   * 后端拦截请求，先进行参数格式校验（例如 Cron 语法验证、IP 格式验证）。
   * 将参数写入 PG 配置表（保证系统重启后依然持久生效），并同步写入/回写本地 `configs/config.yaml` 文件。
   * 触发**内部通知机制（或直接在 Service 内更新）**，热重载内存中的运行实例。

### 2.2 如何实现动态热重载？
在 Go 后端，对于不需要重启进程的动态配置更新，按如下策略在服务运行时重写变量：

* **定时频率修改**：
  * 后端维护一个全局的配置管理器（`ConfigManager`），包含 `syncSvc` 和 `Scheduler` 引用。
  * 当同步 Cron 周期改变，调度器调用 `Stop()` 停止旧 Timer，解析新 Cron 表达式后重新调用 `Start()`。
* **限流中间件修改**：
  * 限流中间件的 Token Bucket 可以不硬编码限流值，而是将限流实例提取成指针或使用线程安全的 `atomic` 存储速率参数，每次请求时动态计算或重置 `rate.Limiter` 的 Limit。
* **快照保留 TTL**：
  * `SnapshotManager` 直接在其内部维护一个读写锁或并发安全的原子值 `retentionDays`，当配置变更时，调用 `snapMgr.SetRetentionDays(newVal)`（现已有接口，见 [manager.go](file:///Users/tethrnet/Documents/workspace/NetworkDigitalTwinPlatform/internal/snapshot/manager.go)）即可在下次 TTL 执行时动态生效。

---

## 3. 前端配置界面 UI 设计

推荐使用 Ant Design 的组件构建轻量级配置中心：

1. **框架结构**：
   * 左侧或顶部使用 `Tabs`：`同步调度`、`快照生命周期`、`Connector对接`、`安全与网关`。
2. **表单组件 (Form)**：
   * `Form` 组件绑定各个 API 返回的数据，使用 `Switch`（开关开关）、`InputNumber`（天数/缓存个数字段）、`Input`、`Password`（屏蔽 Token 敏感信息）。
3. **数据源管理 (Connector Card List)**：
   * 在 `Connector对接` 选项卡，展示所有 Connector 的状态卡片。
   * 支持展开编辑各 Connector 字段，提供「测试连接 (Test Connection)」功能，调用后端测试 API，联通成功后前端卡片边缘高亮绿框提示“连接成功”，否则提示错误红框。

---

## 4. 后续任务分解规划

* **[NEW] T-20 后端动态配置表设计与 PG 仓库** (PostgreSQL 迁移新增 `system_configs` 表)
* **[NEW] T-21 `ConfigManager` 系统参数热重载引擎** (实现调度器重启、限流重设等动态刷新接口)
* **[NEW] T-22 `GET/POST /api/v1/config` REST 路由设计与 API Handler**
* **[NEW] F-15 前端 Tabs 系统设置面板页面开发**
* **[NEW] F-16 对接后端 Config API，增加参数校验与连接测试动效**
