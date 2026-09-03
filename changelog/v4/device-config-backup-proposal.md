# 更新日志 (CHANGELOG)

本文档记录 `network-digital-twin`（网络智能运维平台 / 数字孪生系统）的版本迭代、近期修复与未来演进技术设计提案。

---

## [Unreleased / RFC] - 设备全量配置备份与版本化管理设计提案

### 1. 背景与目标
在网络数字孪生平台中，设备全量配置（Running-Config）是网络运行态的重要孪生维度。引入设备配置管理能够支撑：
- **故障根因分析 (RCA)**：排查是否由近期配置变更（ACL、路由策略、接口关闭等）引发告警。
- **快照配置追溯**：回溯任意历史网络快照时刻的设备真实配置。
- **配置一致性比对 (Config Diff)**：对比两期快照或两个时间点之间的设备配置差异。
- **意图与离线仿真**：为后续接入 Batfish / 意图验证引擎提供原始配置源。

---

### 2. 核心架构：图-文解耦 (Graph & Blob Decoupling)

为了避免全量配置大文本（几十 KB 至数 MB）污染 Neo4j 图数据库的 PageCache，并防止拓扑全量同步因拉取配置而发生严重时延与写锁阻塞，系统采用 **「图元数据 + 关系型内容寻址存储」** 的解耦架构：

```
┌─────────────────────────────────────────────────────────────┐
│                 全量拓扑同步管线 (秒级响应)                 │
└──────────────────────────────┬──────────────────────────────┘
                               │
            ┌──────────────────┴──────────────────┐
            ▼                                     ▼
┌───────────────────────────────┐   ┌───────────────────────────┐
│     Neo4j 图孪生 (轻量结构化)   │   │  PostgreSQL 配置版本库    │
├───────────────────────────────┤   ├───────────────────────────┤
│ Device 节点包含：             │   │ • 关联表: 记录每次快照/同步│
│ • uri: device:NJ-SCT-R01      │   │   引用的 config_hash      │
│ • config_hash: "8f4a1c..."    │◄──┼─• 内容表: 基于 Hash 去重  │
│ • last_config_time: 178825... │   │   全库相同配置只存 1 份   │
└───────────────────────────────┘   └───────────────────────────┘
```

---

### 3. PostgreSQL 数据表设计 (基于内容 Hash 去重)

借鉴 Git / CAS（Content-Addressed Storage）设计，消除 99% 的冗余重复配置：

#### ① 配置内容表 (`device_config_blobs`) — 全局单实例存储
```sql
CREATE TABLE IF NOT EXISTS device_config_blobs (
    config_hash     VARCHAR(64) PRIMARY KEY,        -- SHA-256 内容哈希
    content         TEXT NOT NULL,                  -- 原始配置文本（或 gzip 压缩文本）
    content_size    INT NOT NULL,                   -- 原始字节大小
    line_count      INT NOT NULL,                   -- 配置行数
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_config_blobs_created_at ON device_config_blobs (created_at);
```

#### ② 设备配置同步引用历史表 (`device_config_history`) — 关联拓扑与快照
```sql
CREATE TABLE IF NOT EXISTS device_config_history (
    id              BIGSERIAL PRIMARY KEY,
    device_uri      VARCHAR(255) NOT NULL,          -- 设备 URI (如 device:NJ-SCT-R01)
    device_name     VARCHAR(128) NOT NULL,          -- 设备名
    snapshot_name   VARCHAR(128),                   -- 关联快照名称 (可选)
    sync_id         VARCHAR(64),                    -- 关联同步批次 ID
    config_hash     VARCHAR(64) NOT NULL REFERENCES device_config_blobs(config_hash),
    collected_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_config_history_device_uri ON device_config_history (device_uri);
CREATE INDEX IF NOT EXISTS idx_config_history_snapshot ON device_config_history (snapshot_name);
CREATE INDEX IF NOT EXISTS idx_config_history_collected_at ON device_config_history (collected_at DESC);
```

---

### 4. 采集与同步流程编排

1. **异步解耦拉取**：
   - 拓扑结构同步（节点、端口、链路、VPN）完成后立即释放图数据库写锁（GraphLock），不阻塞拓扑界面渲染；
   - 后台 Worker 池（并发数限制 5~10）异步通过控制器/CLI/RESTCONF 批量读取设备配置。
2. **Hash 判定与落盘**：
   - 计算配置文本的 `sha256(config)`；
   - 若 `device_config_blobs` 中已存在该 Hash，说明配置未发生变化，仅在 `device_config_history` 记录轻量引用；
   - 若不存在，将新配置插入 `device_config_blobs`，并更新 Neo4j 对应 Device 节点的 `config_hash` 属性。
3. **快照与 Diff 联动**：
   - 创建快照时，在快照元数据中记录当前设备关联的 `config_hash`；
   - 快照 Diff 时，仅需比较两个快照中各设备的 `config_hash` 是否相等（O(1) 毫秒级判断）；
   - 前端点击「查看配置差异」时，按需请求后端 `GET /api/v1/devices/:uri/config-diff?a=snap1&b=snap2` 获取逐行文本 Diff。

---

## [2026-09-02] - 近期功能与稳定性更新

### 新增与优化
- **快照属性级明细对比面板**：
  - 前端 `Snapshots.tsx` 升级支持折叠卡片与 Git 风格属性对比表（旧值标红删除、新值标绿新增）。
  - 支持按实体 URI、类型 Label、属性名进行全局实时过滤搜索。
  - 分类呈现：属性变更节点 (Changed Nodes)、新增节点 (Added Nodes)、删除节点 (Removed Nodes)、关系变更 (Relationships)。
- **底图隔离标识过滤**：
  - 在 Cypher 查询、Go 内存属性对比（`compareProps`）及前端 Tag 渲染中全面排除底层逻辑 DB 隔离标记 `_db`，避免误报为属性变更。
- **SRv6 SegmentList 多路径唯一性加固**：
  - 修复 `ControllerConnector` 中同一 Tunnel Policy 下主备路径使用相同 `tunnel-name` 和 `tunnel-id` 引发的 URI 冲突问题。
  - 引入 `pathIndex` 生成唯一 `segment_list_id`，彻底解决同快照内节点笛卡尔积对比导致的 `hops`/`hop_count` 误报问题。
- **事件级联物理删除**：
  - 实现从告警聚合器（内存缓存）、PostgreSQL 存储到 Gin API、前端界面的物理删除全链路，依赖数据库外键 `ON DELETE CASCADE` 自动级联清理关联的 `incident_alerts`、`rca_reports` 与 `rca_steps`。
- **白名单精准告警指纹去重**：
  - 重构告警指纹计算引擎，严格按照去重规则配置的 `fingerprint_fields` 维度进行白名单 Hash，丢弃时间戳、序列号等动态噪声字段。
- **RCA 全程耗时追踪与评分持久化修复**：
  - 修复 RCA 报告初次插入时评分约束报错的问题，前端接入秒表实时计时与报告总耗时持久化展示。
