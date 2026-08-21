# Keep 风格 Data Providers（多源数据接入中台）重构方案设计

## 1. 背景与重构动因

### 现状痛点
1. **配置僵化**：原系统在 `system_configs` 中仅支持单组 Kafka 配置，无法支持多集群、多 Topic 混合接入场景；
2. **职责混淆**：同一个配置项无法直观区分其数据流意图（是属于**网络拓扑变更**，还是**实时监控告警**，亦或是**性能指标**）；
3. **缺乏热插拔与可观测性**：修改数据源配置需手动重启后端服务，且无法直观监控每个数据源的实时连接状态、吞吐与错误。

### 借鉴开源 Keep (Keephq) Provider 架构
参考开源告警与运维平台 Keep 的 **Provider 模式**，将数据源抽象为可插拔、可动态启停、具备明确业务语义分类（Category）的独立 Provider 实例，实现：
- **专表持久化**：独立存储每个 Provider 的元数据与配置；
- **动态生命周期**：前端增删改查实时热生效，后台协程自动按需拉起/停止，无需重启进程；
- **业务流智能路由**：根据 Provider 的 `category` 自动将数据分流至拓扑图构建引擎（`SyncService`）或告警治理事件中心（`AlertService`）。

---

## 2. 核心架构设计

```
                         【前端 Data Providers 界面】
                         (支持 Kafka、Prometheus置灰等)
                                      │ (REST API CRUD)
                                      ▼
                        【ProviderRepository (PG)】
                               (data_providers 表)
                                      │
                                      ▼
                       【ProviderManager 动态调度器】
                 ┌────────────────────┴────────────────────┐
                 │                                         │
        Provider 1 (Kafka)                        Provider 2 (Kafka)
      Category: "topology"                       Category: "alert"
   Topic: external-sync-events                  Topic: network-alerts
                 │                                         │
                 ▼                                         ▼
   【SyncService.IncrementalSync】             【AlertService.IngestAlerts】
                 │                                         │
                 ▼                                         ▼
         [Neo4j 拓扑数字孪生]                    [PostgreSQL 事件中心]
```

---

## 3. 数据库专表设计 (`data_providers`)

新建迁移脚本 `000007_data_providers.up.sql`：

```sql
CREATE TABLE IF NOT EXISTS data_providers (
    id            VARCHAR(64) PRIMARY KEY,
    name          VARCHAR(128) NOT NULL,
    provider_type VARCHAR(32) NOT NULL,       -- 'kafka', 'prometheus', 'webhook', 'zabbix'
    category      VARCHAR(32) NOT NULL,       -- 'alert' (告警流), 'topology' (拓扑流), 'metric' (指标流)
    enabled       BOOLEAN NOT NULL DEFAULT TRUE,
    config        JSONB NOT NULL DEFAULT '{}',-- 特定技术配置 (如 brokers, topic, group_id 等)
    status        VARCHAR(32) NOT NULL DEFAULT 'IDLE', -- 'HEALTHY', 'ERROR', 'DISCONNECTED', 'IDLE'
    last_sync_at  TIMESTAMPTZ,
    last_error    TEXT,
    description   TEXT,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_data_providers_category ON data_providers(category);
CREATE INDEX IF NOT EXISTS idx_data_providers_enabled ON data_providers(enabled);
```

---

## 4. Provider 数据模型与路由契约

### 4.1 数据模型 (`internal/provider/types.go`)
```go
type ProviderType string
const (
    ProviderTypeKafka      ProviderType = "kafka"
    ProviderTypePrometheus ProviderType = "prometheus" // 预留
    ProviderTypeWebhook    ProviderType = "webhook"    // 预留
    ProviderTypeZabbix     ProviderType = "zabbix"     // 预留
)

type ProviderCategory string
const (
    CategoryAlert    ProviderCategory = "alert"    // 监控告警流
    CategoryTopology ProviderCategory = "topology" // 拓扑变更流
    CategoryMetric   ProviderCategory = "metric"   // 性能指标流 (预留)
)

type KafkaConfig struct {
    Brokers  string `json:"brokers"`
    Topic    string `json:"topic"`
    GroupID  string `json:"group_id"`
    SASLUser string `json:"sasl_user,omitempty"`
    SASLPass string `json:"sasl_pass,omitempty"`
}

type DataProvider struct {
    ID           string           `json:"id"`
    Name         string           `json:"name"`
    ProviderType ProviderType     `json:"provider_type"`
    Category     ProviderCategory `json:"category"`
    Enabled      bool             `json:"enabled"`
    Config       json.RawMessage  `json:"config"`
    Status       string           `json:"status"`
    LastSyncAt   *time.Time       `json:"last_sync_at,omitempty"`
    LastError    string           `json:"last_error,omitempty"`
    Description  string           `json:"description,omitempty"`
    CreatedAt    time.Time        `json:"created_at"`
    UpdatedAt    time.Time        `json:"updated_at"`
}
```

### 4.2 智能数据路由
- 当 `category == "alert"`：
  - 消费者接收消息字节流 ➔ 调用 `alert.ParseKafkaAlertMessage` ➔ 注入 `alertSvc.IngestAlerts` ➔ 触发过滤、去重与事件收敛；
- 当 `category == "topology"`：
  - 消费者接收消息字节流 ➔ 解析为 `SyncEvent` ➔ 校验合法性 ➔ 注入 `syncSvc.IncrementalSync` ➔ 写入 Neo4j。

---

## 5. 前端交互与页面设计

1. **独立菜单 / 独立 Tab**：
   - 增加 **「数据源集成 (Providers)」** 菜单与页面（`/providers`）；
2. **Provider 列表/网格卡片**：
   - 展示 Provider 名称、技术类型徽章（Kafka / Prometheus）、业务分类（`🚨 监控告警` / `🌐 网络拓扑`）；
   - 健康状态指示灯（🟢 运行正常 / 🔴 异常告警 / ⚪ 已停用）；
   - 快速启停 Switch 开关与操作按钮（编辑、测试连接、删除）。
3. **新增 / 编辑 Drawer 抽屉**：
   - **技术类型选择**：
     - `Kafka (已支持)`
     - `Prometheus (即将支持 - 禁用)`
     - `Zabbix (即将支持 - 禁用)`
     - `Webhook (即将支持 - 禁用)`
   - **数据业务分类**：
     - `🚨 监控告警流 (Alert Stream)`
     - `🌐 网络拓扑变更流 (Topology Sync Stream)`
   - **Kafka 专属配置项**：
     - Broker 地址（逗号分隔）、Topic、Consumer Group ID、可选 SASL。
