# 基于告警事件化与图拓扑因果链的 RCA 根因分析方案 (V4-Proposal)

> **设计概述**：本方案吸收开源 AIOps 告警治理平台（Keep）的核心思想，在 Go 体系内内置轻量级告警接入、指纹去重、时间窗口聚合与拓扑感知收敛引擎（Alert-to-Incident），并结合 Neo4j 语义图本体与 PostgreSQL `topology_events` 时态变更流，构建**确定性、可解释、毫秒级**的网络故障 RCA 根因分析闭环。

---

## 1. 背景与核心痛点

网络运维领域面临典型的**“告警风暴”**与**“因果断层”**难题：
1. **告警风暴与噪音繁杂**：底层单点故障（如骨干链路光纤切断、PE 端口震荡）会在数秒内引发衍生告警激增（ISIS 邻居中断、BGP 会话 Flap、SRv6 业务切片降级、应用连通性探测超时）。
2. **缺乏拓扑关联与因果时序**：现有监控系统将告警视为孤立事件，缺乏数字孪生图的依赖路径推导；且无法快速比对故障前窗口内发生的配置下发与网络状态变更。

---

## 2. 方案核心思路：Keep 思想吸纳 + 图数字孪生联动

吸纳 Keep 的 **Alert Normalization → Fingerprinting → Grouping → Incident** 流程，与本项目既有能力深度融合，构建 RCA 黄金三角：

$$\text{RCA 根因定位} = \underbrace{\text{聚合事件 (Incident)}}_{\text{告警接入与去重降噪}} + \underbrace{\text{拓扑语义依赖 (Graph Dependency)}}_{\text{Neo4j 图本体回溯}} + \underbrace{\text{时态变更链 (Change Chain)}}_{\text{PG topology\_events 历史检索}}$$

```
                      【多源监控告警输入】
            (Prometheus / Zabbix / Syslog / Controller)
                             │
                             ▼
 ┌─────────────────────────────────────────────────────────────┐
 │  Phase 1: 轻量告警治理引擎 (Alert Ingestion & Aggregation)   │
 │                                                             │
 │  1. Normalizer       : 提取 labels, 映射生成实体 URI        │
 │  2. Fingerprinting   : 计算告警指纹 (SHA256 of key labels)  │
 │  3. Deduplication    : 抑制重复告警与状态震荡 (Flap 计数)     │
 │  4. Window Grouping  : 时间窗口与拓扑邻域聚合为 Incident     │
 └─────────────────────────────┬───────────────────────────────┘
                               │ 输出 Incident (收敛事件)
                               ▼
 ┌─────────────────────────────────────────────────────────────┐
 │  Phase 2: 图拓扑与时态因果 RCA 引擎 (RCA Engine)            │
 │                                                             │
 │  1. 拓扑锚定与回溯 (Neo4j Graph Traversal):                 │
 │     从告警受影响的节点/接口向上游基础设施层追溯共同依赖节点 │
 │                                                             │
 │  2. 时态变更链检索 (PG topology_events Window Query):       │
 │     查询 `[t_incident - Δt, t_incident]` 内的配置下发与变更  │
 │                                                             │
 │  3. 确定性因果打分 (Deterministic Scoring Algorithm):       │
 │     结合拓扑距离、变更时间差、Flap 震荡频次计算根因置信度    │
 └─────────────────────────────┬───────────────────────────────┘
                               │ 输出 RCAResult (因果证据链)
                               ▼
               【外部消费与可视化】
        ├── 1. MCP 工具: `query_root_cause` (供 Agent 平台调用)
        ├── 2. REST API: `/api/v1/analysis/rca`
        └── 3. 前端界面: RCA 故障因果链可视化视图
```

---

## 3. 核心数据结构与契约设计 (Go 契约)

### 3.1 告警与聚合事件模型 (`internal/alert/types.go`)

```go
package alert

import (
	"time"
)

// Severity 告警级别
type Severity string

const (
	SeverityCritical Severity = "critical"
	SeverityMajor    Severity = "major"
	SeverityMinor    Severity = "minor"
	SeverityWarning  Severity = "warning"
	SeverityInfo     Severity = "info"
)

// RawAlert 原始告警输入 (来自 Prometheus / Controller / Webhook)
type RawAlert struct {
	Source      string            `json:"source"`       // 数据源标识: prometheus / controller / zabbix
	Name        string            `json:"name"`         // 告警名称: LinkDown / BGPNeighborLoss / HighDropRate
	Severity    Severity          `json:"severity"`     // 告警严重级别
	EntityName  string            `json:"entity_name"`  // 设备/接口名: Router-01 / GigabitEthernet0/0/1
	EntityType  string            `json:"entity_type"`  // 对应本体标签: Device / Interface / Link
	StartedAt   time.Time         `json:"started_at"`   // 告警产生时间
	Labels      map[string]string `json:"labels"`       // 原始标签集
	Description string            `json:"description"`  // 详细描述
}

// NormalizedAlert 归一化后的告警
type NormalizedAlert struct {
	Fingerprint string            `json:"fingerprint"`  // SHA256 指纹 (由 source+name+entity_uri 派生)
	EntityURI   string            `json:"entity_uri"`   // 映射生成的统一图节点 URI (如 device:pe-01)
	Name        string            `json:"name"`
	Severity    Severity          `json:"severity"`
	StartedAt   time.Time         `json:"started_at"`
	LastSeenAt  time.Time         `json:"last_seen_at"`
	Count       int               `json:"count"`        // 连续收到次数
	Labels      map[string]string `json:"labels"`
}

// Incident 聚合后的运维事件
type Incident struct {
	ID             string            `json:"id"`               // 事件 UUID
	Title          string            `json:"title"`            // 事件摘要 (如: "PE-01 核心骨干链路中断与衍生协议失步")
	PrimaryURI     string            `json:"primary_uri"`      // 核心疑似故障源 URI
	AffectedURIs   []string          `json:"affected_uris"`    // 受波及的节点与链路 URI 集合
	Alerts         []NormalizedAlert `json:"alerts"`           // 聚合收敛的告警明细
	CreatedAt      time.Time         `json:"created_at"`       // 聚合生成时间
	WindowStart    time.Time         `json:"window_start"`     // 聚合窗口起始时间
	WindowEnd      time.Time         `json:"window_end"`       // 聚合窗口结束时间
	Status         string            `json:"status"`           // open / analyzing / resolved
}
```

---

### 3.2 RCA 诊断分析输出模型 (`internal/engine/rca.go`)

```go
package engine

import "time"

// RCAResult RCA 根因分析最终输出
type RCAResult struct {
	IncidentID    string            `json:"incident_id"`    // 关联的聚合事件 ID
	RootCause     RootCauseEntity   `json:"root_cause"`     // 判定的首要根因节点/变更
	Confidence    float64           `json:"confidence"`     // 置信度 (0.0 ~ 1.0)
	CausalChain   []CausalStep      `json:"causal_chain"`   // 故障传播推导链 (从根因到业务受损)
	RelatedEvents []ChangeEventSummary `json:"related_events"` // 时间窗内匹配到的拓扑配置变更
	SuggestedFix  string            `json:"suggested_fix"`  // 建议恢复策略 (如回滚快照、接口重置)
	AnalyzedAt    time.Time         `json:"analyzed_at"`
}

// RootCauseEntity 根因实体信息
type RootCauseEntity struct {
	URI         string    `json:"uri"`
	EntityType  string    `json:"entity_type"`
	CauseType   string    `json:"cause_type"` // config_change (配置修改) | link_flap (链路震荡) | hardware_down (物理宕机)
	TriggerTime time.Time `json:"trigger_time"`
	Detail      string    `json:"detail"`
}

// CausalStep 故障因果推导步骤
type CausalStep struct {
	StepIndex   int       `json:"step_index"`
	FromURI     string    `json:"from_uri"`
	Relation    string    `json:"relation"`     // RUNS_ON, CONNECTED_TO, HAS_INTERFACE
	ToURI       string    `json:"to_uri"`
	ImpactDesc  string    `json:"impact_desc"`  // 影响描述 (如 "接口 Down 导致其承载的 ISIS 邻居关系中断")
}

// ChangeEventSummary 匹配到的变更事件摘要
type ChangeEventSummary struct {
	EventID    int64     `json:"event_id"`
	EventTime  time.Time `json:"event_time"`
	URI        string    `json:"uri"`
	Action     string    `json:"action"`       // upsert, delete
	Source     string    `json:"source"`       // controller, netbox
	Difference string    `json:"difference"`
}
```

---

## 4. 关键算法与处理流程

### 4.1 告警指纹与窗口去重（吸纳 Keep 算法）
1. **指纹生成算法**：
   $$\text{Fingerprint} = \text{SHA256}(\text{source} + \text{alert\_name} + \text{Normalizer.BuildURI}(\text{entity\_type}, \text{stableKeys}))$$
2. **去重与计数**：
   - 内存维护滑动时间窗口桶（默认 3 分钟）。
   - 相同指纹在窗口期内仅累加 `count` 并更新 `last_seen_at`，防止重复告警刷屏。

### 4.2 拓扑感知聚合 (Topology-Aware Grouping)
- **非单纯按标签分类**，而是利用 Neo4j 拓扑距离计算聚合：
  - 当收到多条不同主机的告警时，查询 Neo4j 计算它们之间的最短拓扑距离。
  - 若距离 $\le 2$ 跳，且时间差在 $\Delta t \le 60s$ 内，判定属于**同一物理/逻辑故障域**，自动聚合进同一个 `Incident`。

### 4.3 确定性根因推导与打分模型 (RCA Deterministic Scoring)

对于给定的 `Incident`：
1. **候选集筛选**：
   - 在 Neo4j 中以所有受影响节点为终点，沿拓扑反向遍历寻找**支配节点（Dominator Node）**或上游物理基础设施。
2. **变更时序匹配**：
   - 在 PostgreSQL `topology_events` 表中查询故障发生前 `[t - 5m, t]` 窗口内发生在候选节点上的所有 `SyncEvent`。
3. **置信度公式**：
   $$Score = W_{\text{time}} \cdot e^{-\lambda \Delta t} + W_{\text{topo}} \cdot \frac{1}{\text{Hop} + 1} + W_{\text{flap}} \cdot \min\left(\frac{\text{FlapCount}}{5}, 1.0\right)$$
   - $\Delta t$：变更事件发生时间距离首条告警的时间差（越接近权重越高）。
   - $\text{Hop}$：候选根因节点到业务受损节点的最短拓扑跳数（越接近底层物理层权重越高）。
   - $\text{FlapCount}$：窗口期内的翻转频次。

---

## 5. API 与 MCP 接口扩展

### 5.1 MCP 工具新增
在 [`internal/mcp/registry.go`](file:///Users/tethrnet/Documents/workspace/NetworkDigitalTwinPlatform/internal/mcp/registry.go) 中注册只读根因分析工具：

```go
mcpsdk.AddTool(s, &mcpsdk.Tool{
    Name:        "query_root_cause",
    Description: "根据告警事件或节点 URI 进行拓扑回溯与变更链因果分析，定位故障根本原因",
}, h.handleQueryRootCause)
```

**输入参数 (`QueryRootCauseInput`)**：
- `incident_id` (string, 可选): 聚合事件 ID。
- `target_uri` (string, 可选): 受影响的目标节点或接口 URI。
- `time_window` (string, 可选): 回溯时间窗口（如 `5m`, `15m`, `1h`，默认 `10m`）。

### 5.2 HTTP RESTful 端点
- `POST /api/v1/alerts/ingest`：接收外部监控系统投递的原始告警 Webhook。
- `GET /api/v1/incidents`：获取当前活动及历史聚合事件列表。
- `POST /api/v1/analysis/rca`：触发指定 Incident 或 URI 的根因分析。

---

## 6. 分阶段实施路线图 (Milestones)

| 阶段 | 周期 | 核心交付物 | 依赖与目标 |
|------|------|------------|------------|
| **Phase 1** | 3 天 | 告警接入与归一化管道 (`internal/alert/`)，指纹去重与内存滑动窗口聚合 | 建立统一的 Incident 事件抽象 |
| **Phase 2** | 4 天 | 拓扑反向遍历算法 + PG `topology_events` 变更链时序检索 (`internal/engine/rca.go`) | 实现确定性 RCA 打分与证据链组装 |
| **Phase 3** | 2 天 | MCP `query_root_cause` 工具注册 + REST API 端点 + 单元测试与 E2E 验证 | 完成能力暴露与 Agent 协同对接 |
| **Phase 4** | 3 天 | Web 前端 `/analysis/rca` 告警流聚合看板与因果拓扑链路回溯可视化 | 人机交互体验落地 |

---

## 7. 方案优势总结

1. **架构极简**：纯 Go 原生实现，不引入多余的外部重型微服务，依赖维持现有的 Neo4j + PG/文件存储。
2. **确定性与可解释**：彻底杜绝 AI 大模型黑盒推测，每一步因果推导均有 Neo4j 拓扑路径和 PG 变更日志作为硬证据支撑。
3. **性能极致**：利用 PG `(uri, event_time)` 索引和内存指纹桶，单次 RCA 分析在毫秒级（< 50ms）内完成。
