# V3.1 研发计划 — 增量事件流 + 定时全量同步

> **V3 分阶段实现的第一阶段**。完整架构、四项核心决策、数据流、Schema 与一致性模型见
> [V3 总纲 README](../README.md)（保留，作为权威设计文档）。第二阶段（时态回放 / diff / RCA）见
> [V3.2 README](../v3.2/README.md)。
>
> 本阶段只解决一件事：**把 PG 变成权威源，把 `default` 变成可重建的物化投影，并用定时 FullSync 产 checkpoint**。
> 时态回放 / 任意 T 重建 / diff / FlapCount / RCA 全部推迟到 V3.2——本阶段不交付任何"按时间重建"能力。

---

## 阶段目标

1. **PG `topology_events` 成为权威历史源**（append-only WAL，按天分区 + 滑动保留 + 压实联动）
2. **`default` 降级为物化投影**：webhook/kafka 两入口 → `Ingest` 落 PG+outbox → relay 投 bus → consumer 投影 + `MarkApplied`
3. **定时 FullSync 产 checkpoint**（V3-10 调度器 + FullSync 后自动建快照，回放有界性的前提）
4. **RebuildDefault 手动自愈**：证明 `default` 非权威、可随时从 PG 再生
5. **PG 备份/DR + 部署 SPOF 上线基线**（PG 在本阶段成为权威源，单点风险必须先治理）

> **本阶段不承诺"自动最终一致"**：`applied=false`（consumer crash 欠报态、发布窗口假阳性）在本阶段仅靠**手动** `RebuildDefault` 补齐；自动对账作业（default vs Reconstruct 发散自愈）在 V3.2（依赖 Reconstruct）。本阶段文档与告警须按"告警自动 + 人工补齐"描述，不得写"最终一致"。

---

## 范围（本阶段交付 vs 推迟到 V3.2）

| master 任务 | 归属 | 说明 |
|---|---|---|
| V3-01 PG 事件表 Schema + 分区 + 迁移 | **V3.1** | 事件存储地基 |
| V3-02 TopologyEventRepository CRUD + 查询 + 分页 | **V3.1** | 含 RebuildDefault 用的键集分页 |
| V3-03 保留策略 + 压实作业 | **V3.1** | DROP + 联动淘汰 + origin/applied 校验 |
| V3-04 EventSink + Ingest + 扇出 + payload + WithTx | **V3.1** | 统一接入 |
| V3-05 Outbox + relay + partition-by-uri + 幂等 | **V3.1** | 唯一投递方 |
| V3-06 StartConsumer + default 物化投影 + MarkApplied | **V3.1** | 修复 V2 缺口（consumer 未接 main.go） |
| V3-07 RebuildDefault（手动 自愈/灾备） | **V3.1** | `cmd`/MCP 工具，手动触发 |
| V3-10 周期 FullSync 调度器 | **V3.1** | TryLock + 跳过 + 告警 |
| V3-08 自动 checkpoint 快照子项 | **V3.1（提前）** | `WithPostFullSyncHook` + `auto_create_on_fullsync` + `origin='fullsync'` + `AsOfEventTime` 水位。原属 master V3-08，因是 FullSync 闭环 + V3-03 压实解锁前提，提前到本阶段 |
| V3-08 时态部分（Reconstruct/diff/FlapCount/对账/PreWarm/ErrSnapshotEvicted） | **V3.2** | 见 [V3.2](../v3.2/README.md) |
| V3-09 验收 | 拆分 | V3.1 验收子集（本阶段）+ V3.2 验收子集 |

---

## FullSync 生产化设计（V3.1 强化）

> V2 FullSync 是"唯一数据入口、手动触发、破坏性无历史"（现码 [`sync_service.go:102`](../../../internal/service/sync_service.go:102)）。
> V3.1 把它改造为**周期性地面真相重置 + checkpoint**，且与持续事件流安全共存。以下 4 项决策是相对 V2 现状的强化，V3-10 落地时必须遵循。

### 决策 1：Collect/Normalize/Assemble 移出写锁（问题 1）

现码 FullSync 把**整个函数体（含耗时的 Collect 外部 HTTP 拉取）都包在写锁内**（[`sync_service.go:113-139`](../../../internal/service/sync_service.go:113)）。写锁 `Lock()` 阻塞所有 `RLock()` 读（MCP query、分析引擎），导致每次 FullSync 系统读不可用数分钟——V3.1 每小时一次就是每小时一次小停服。

**根因**：Collect 只写本地 `allResources` 切片，不碰 default，根本不需要写锁。

**修复**：Collect → Normalize → Assemble 全在**锁外**执行；只在 ClearDB + BulkCreate（真正写 default）时持写锁。写锁窗口从"分钟级（含网络）"压到"秒级（纯 Neo4j 写）"。

> 若采用决策 2（staging 换库），本决策**自动满足**——build-to-staging 全程不持 default 写锁，只在换库瞬间持锁。

### 决策 2：build-to-staging + 原子换库（问题 2，推荐）

现码 `ClearDB → BulkCreate` 不原子（[`sync_service.go:117-164`](../../../internal/service/sync_service.go:117)）：ClearDB 成功后 BulkCreate 中途失败/panic → **default 残缺或为空**，且无 checkpoint，直到下次成功 FullSync 才恢复。V3.1 无人值守定时触发，必须失败安全。

**方案**：FullSync 改为两阶段——
1. **锁外构建 staging**：`ClearDB("default_staging") + BulkCreate("default_staging", ...)` 全程不持 default 写锁（Collect 也在锁外，满足决策 1）。失败直接丢弃 staging，**default 完全不受影响**。
2. **锁内原子换库**：持写锁执行 `ClearDB("default") + CloneDB("default_staging", "default") + ClearDB("default_staging")`（[`CloneDB`](../../../internal/graph/interface.go:55) 已存在）。读阻塞从"分钟"降到换库耗时（纯 Neo4j 批量拷贝，无网络）。

**收益**：① 读阻塞最小化（含决策 1 收益）；② 失败安全（staging 失败 default 完好）；③ 换库失败也可回退。

> **Neo4j CE 限制**：CE 无原生 DB rename，"换库"用 `ClearDB + CloneDB` 实现，换库期间 default 有毫秒~秒级空窗（持写锁，读阻塞）。真原子换库需 Enterprise 的 DB rename——记为未来优化，不阻塞 V3.1。
> **换库失败兜底**：若 `CloneDB` 失败（default 已被 ClearDB），触发 RebuildDefault 从最近 checkpoint 恢复（V3-07），**不得留 default 为空**。

### 决策 3：FullSync ↔ 事件流不变量（问题 3，必须写进注释 + 测试）

FullSync 的 BulkCreate 写入的是 **Collect 时刻（T0）的控制器全量**，期间到达的增量事件（T1）会被 BulkCreate 的旧值"覆盖"。设计自洽的前提是 **GraphLock 让 FullSync 与 consumer 严格互斥**：

- FullSync 持写锁期间，consumer 阻塞，T1 事件停在 PG（`applied=false`）。
- FullSync 释放锁后，consumer 恢复，把 T1 Upsert 到 default 上 → 最终一致。
- checkpoint 的 `AsOfEventTime = max(applied=true 事件)` 自然排除未应用的 T1；`Reconstruct` 重放 `> AsOfEventTime` 的事件会把 T1 补回。

**三条不变量（V3-10 必须保证 + 写进 FullSync 注释 + 加测试）**：
1. FullSync 与 consumer（IncrementalSync）严格互斥（共享 GraphLock 写锁）；
2. checkpoint 的 `AsOfEventTime` 严格 = `max(applied=true 的 event_time)`（排除未应用事件）；
3. 事件能幂等叠加在 FullSync 基线上（applyEvent 走 MERGE）。

> 任何一条被破坏（如将来把 consumer 改为不持锁、或 FullSync 换库失去原子性），过窗口一致性即失效。**V3-10 验收（V3.1 可测部分）：FullSync 期间注入增量事件 → consumer 恢复后 default 反映该事件、`applied` 正确翻转。** 与 `Reconstruct(watermark)` 的一致性验证留 V3.2 验收 #17（Reconstruct 本身在 V3.2 落地）。

### 决策 4：checkpoint 从内存 GraphModel 导出（问题 4）

现码 `SnapshotManager.Create` 持 RLock 后**重新分页 Query default**（[`manager.go:199-253`](../../../internal/snapshot/manager.go:199)）拿 nodes/rels。但 FullSync 刚把 `model.Nodes/Relations` 写进 default，**这份数据 FullSync 内存里就有**——Hook 再查一遍是冗余往返，且引入"FullSync 释放写锁 → consumer 抢锁改 default → Create 读到不一致态"的小竞态。

**方案**：V3-08a 自动 checkpoint 新增一个**从内存 `GraphModel` 直接导出 YAML** 的入口（不走 default 查询），由 `WithPostFullSyncHook` 把 FullSync 的 `model` 传进去。快照内容严格等于 FullSync 写入的基线，无竞态、无往返。

> 手动 `Create(name)`（从 default 查）保留，服务非 FullSync 场景；两个入口共用底层 YAML 导出。

### 技术债：FullSync 上游内存峰值（问题 5，V3.1 不解决）

现码 Collect 把所有 connector × entityType 的 Resource 全攒进 `allResources`，再全量 Normalize / Assemble / BulkCreate，内存峰值 ≈ 全图 ×3 份；`BulkCreate` 内部分批（500/批），但**上游累积不分批**。MVP 图小无碍，生产规模（百万节点）有 OOM 风险。

**处置**：记为技术债，V3.1 之后按需做 Collect → Normalize → Assemble 流式/分批改造。V3.1 先保证正确性与生产化（决策 1~4），不阻塞交付。

---

## 任务分解

### V3.1-M1：事件存储（V3-01 ~ V3-03）

| 任务 | 工时 | 前置 | 交付物 |
|---|---|---|---|
| V3-01 | 2天 | 无 | `migrations/000002_topology_events.up.sql`（表+首个分区+DEFAULT 分区）+ `000003_snapshots_add_as_of_and_origin.up.sql`（快照加 `as_of_event_time` + `origin` 列）+ 次日分区预建作业 |
| V3-02 | 1.5天 | V3-01 | `internal/repository/topology_event_repo.go`（按 uri/时间窗查询 + **键集分页** `WHERE id > $last ORDER BY id LIMIT`，供 RebuildDefault 用） |
| V3-03 | 1.5天 | V3-01, V3-02 | 过期分区 DROP + 联动淘汰（[总纲 §6.3](../README.md#63-压实规则条件性) 算法：applied/origin 校验、dispatched=false 不 DROP、grace） |

- [ ] V3-01 `migrate up` 建表 + 首个分区；次日预建作业工作；DEFAULT 分区有数据时告警
- [ ] V3-02 按 uri / 时间窗查询正确；键集分页支持 RebuildDefault 批处理
- [ ] V3-03 旧快照淘汰时连带淘汰其之前事件分区（grace 内不删；applied 积压/origin 校验生效）

### V3.1-M2：统一接入（V3-04 ~ V3-05）

| 任务 | 工时 | 前置 | 交付物 |
|---|---|---|---|
| V3-04 | 2天 | V3-02 | `SyncService.Ingest` + `normalizeToTopologyEvent` 扇出（1→N 行，relations 按 from-uri 切分）+ payload JSONB schema 文档化 + `WithTx(ctx, fn)` 跨表事务封装；webhook/kafka 两入口改走 Ingest |
| V3-05 | 2天 | V3-04 | `event_outbox` + relay（唯一投递方；标 `dispatched=true` on Publish 成功、不待 applied）+ 生产者按 uri 设 Key/HashPartitioner + 批量事件拆单 uri 行 + outbox→bus envelope 含单值 `event_id` + `version` |

- [ ] V3-04 两入口都走 Ingest；批量 delete 的 N 个 uri 各落 1 行；`WithTx` 包裹 topology_events + event_outbox 同事务
- [ ] V3-05 PG 写成功后 bus 投递失败 → relay 重投成功；同 uri 同分区有序；envelope 含单值 `event_id` + `version`；relay 标 `dispatched=true` 不待 applied

### V3.1-M3：投影 + 手动自愈（V3-06 ~ V3-07）

| 任务 | 工时 | 前置 | 交付物 |
|---|---|---|---|
| V3-06 | 1天 | V3-05 | main.go 接 StartConsumer（修复 V2 缺口）；consumer 改 per-row apply（复用 [总纲 §4.4 applyEvent](../README.md#44-回放路径核心新能力) 派生 `assembler.Node`，绕开 `service.SyncEvent`/`toServiceEvent`）+ 批量聚合 N envelope 一次 graph 写 + `MarkApplied([N ids])`（非原子跨库，幂等兜底）；投影积压水位指标 |
| V3-07 | 1.5天 | V3-06 | RebuildDefault（`cmd`/MCP 工具，手动）：`ClearDB(default) + loadSnapshot(最近) + 重放其后事件`（[总纲 §4.6](../README.md#46-自愈重建-defaultrebuilddefault)，键集分页 + 冻结上界，500/批，MarkApplied 共用） |

- [ ] V3-06 webhook → PG → bus → default 全链路贯通；consumer per-row apply + 批量；`applied` 正确翻转（仅经 MarkApplied helper）；consumer 失败时 `dispatched` 不被回退
- [ ] V3-07 清空 default 后能从 PG 事件完整重建；与 V3-06 共用 `MarkApplied`

### V3.1-M4：定时全量 + 自动 checkpoint（V3-10 + V3-08 子项）

| 任务 | 工时 | 前置 | 交付物 |
|---|---|---|---|
| V3-10 | 1.5天 | V3-06 | 后台 ticker（`event.fullsync_interval`，默认 1h，0 禁用）触发 FullSync；**非阻塞 TryLock**——锁被 IncrementalSync/上一轮 FullSync 占用时跳过本次 tick 并告警；失败重试 + SLO 告警。**FullSync 按「FullSync 生产化设计」四决策实现**：Collect 出锁 + staging 换库（决策 1/2）、FullSync↔事件流不变量写进注释 + 集成测试（决策 3） |
| V3-08a 自动 checkpoint | 0.5天 | V3-10 | `SyncService.WithPostFullSyncHook` + `snapshot.auto_create_on_fullsync` 默认 true，命名 `auto-{RFC3339}`，**自动快照写 `origin='fullsync'`**（[总纲 §6.3](../README.md#63-压实规则条件性) 压实解锁前提），记录 `AsOfEventTime` 水位（= `max(applied=true 的 event_time)`）；**从内存 GraphModel 直接导出 YAML**（决策 4，不走 default 重查）；hook 内 Create 失败短路 PreWarm + 独立告警 |

- [ ] V3-10 每 `fullsync_interval` 自动触发 FullSync 并建 checkpoint；锁占用时跳过+告警；连续失败 N 次告警；FullSync 按 staging 换库实现（Collect 出锁 + 换库失败 RebuildDefault 兜底）；FullSync 期间注入增量事件的集成测试通过
- [ ] V3-08a FullSync 后自动产 `origin=fullsync` 快照并记录 AsOfEventTime；Create 失败短路且不致 FullSync 失败、触发独立告警

### V3.1 验收

| 任务 | 工时 | 前置 | 交付物 |
|---|---|---|---|
| V3-09a | 1天 | V3-01~07, V3-10, V3-08a | V3.1 验收报告 + CLAUDE.md 更新（事件流章节） |

- [ ] V3-09a 本阶段验收清单（见下）全部通过

---

## 依赖关系

```
V3.1-M1 (事件存储)
V3-01 (Schema+预建) → V3-02 (Repo+键集分页) → V3-03 (压实+DROP+联动)

V3.1-M2 (统一接入)
V3-02 → V3-04 (Ingest+扇出+WithTx) → V3-05 (Outbox+relay)

V3.1-M3 (投影+自愈)
V3-05 → V3-06 (StartConsumer+MarkApplied) → V3-07 (RebuildDefault 手动)

V3.1-M4 (定时全量+checkpoint)
V3-06 → V3-10 (周期 FullSync, TryLock) → V3-08a (自动 checkpoint, origin=fullsync)

验收: V3-01~07, V3-10, V3-08a → V3-09a
```

---

## 工时汇总

| 里程碑 | 任务范围 | 任务数 | 预估工时 |
|---|---|---|---|
| M1: 事件存储 | V3-01 ~ V3-03 | 3 | 5 天 |
| M2: 统一接入 | V3-04 ~ V3-05 | 2 | 4 天 |
| M3: 投影+自愈 | V3-06 ~ V3-07 | 2 | 2.5 天 |
| M4: 定时全量+checkpoint | V3-10, V3-08a | 2 | 2 天 |
| 验收 | V3-09a | 1 | 1 天 |
| **V3.1 合计** | | **10** | **14.5 天** |

> 工时拆分自 [总纲 §11](../README.md#11-工时汇总)（master 18.5 天 = V3.1 14.5 + V3.2 4）。加 20% 缓冲约 **~17.5 天**（1人）。

---

## 验收清单（V3.1 子集，编号对应 [总纲 §12](../README.md#12-验收清单)）

| # | 验收项 | 通过标准 |
|---|---|---|
| 1 | 编译 + lint | `go build ./... && golangci-lint run` 无错误 |
| 2 | 事件持久化 | 发 webhook 事件 → PG `topology_events` 有记录 |
| 3 | 统一接入 + 扇出 | webhook/kafka 两来源 × 两总线模式；批量 delete N uri → 每个各 1 行；Channel 总线模式同样落 PG |
| 4 | Outbox 不丢 | PG 写成功后 Publish 失败 → relay 重投成功，default 最终一致 |
| 5 | 增量链路接通 | 发 webhook → default 物化投影更新；`applied` 翻转（修复 V2 缺口） |
| 6 | 自愈重建（手动） | 清空 default 后触发 RebuildDefault → 从最近快照 + 其后事件完整还原 |
| 8 | FullSync SLO + 自动快照 | 调度器周期触发；锁占用时跳过+告警；连续失败 N 次告警；hook 关闭时不产快照；自动快照 `origin=fullsync` + 从内存 GraphModel 导出（决策 4） |
| 9 | 压实有界 | 跑过 TTL → 旧快照 + 其前事件分区连带淘汰；grace 内保留；applied 积压/origin 校验生效 |
| 10a | 投影延迟 | 投影延迟（PG 落盘 → default applied）< 5s |
| 16 | 向后兼容 | MCP 工具 + 现有 API 功能不受影响 |
| 18 | FullSync 生产化（决策 1~4） | Collect 出锁 + staging 换库落地；**staging 构建失败 → default 完好不动**；**换库 CloneDB 失败 → 触发 RebuildDefault 兜底、default 不留空**；**FullSync 期间注入增量事件 → consumer 恢复后 default 反映该事件、`applied` 正确翻转**（决策 3 不变量，V3.1 内可测；与 Reconstruct 的一致性留 V3.2 验收 #17） |

> 验收 #7（时态回放）/ #10b（回放 P95）/ #11~15 / #17 属 V3.2。

---

## 风险（V3.1 子集，编号对应 [总纲 §13](../README.md#13-风险评估)）

| 风险 | 概率 | 影响 | 应对 |
|---|---|---|---|
| PG 数据丢失（卷损坏/实例丢失）→ 历史永久消失 | 低 | **灾难** | [§15](#15-pg-备份与容灾强制项) 备份/DR：基础备份 + WAL 归档 PITR + 流复制；快照 YAML 卷独立备份；RTO/RPO |
| PG 单点（单机 docker-compose）→ 整宿主失效 = 历史全丢 | 中 | 高 | [§16](#16-部署与-spof-边界) 部署：PG 独立部署 + 主备/自动故障切换；定义 SPOF 边界 |
| 事件表爆炸 | 高 | 高 | 只记变更 + 分区 + 压实联动（[总纲 §6](../README.md#6-容量与保留策略)） |
| FullSync 停摆 → 回放窗口无界 + checkpoint 耗尽 | 中 | 高 | V3-10 调度器 + SLO 监控告警；`ErrSnapshotEvicted` 明确报错（哨兵本身在 V3.2 落地，本阶段压实淘汰返回临时错误） |
| FullSync 换库空窗（Neo4j CE 无原生 DB rename）→ 换库期间读阻塞；CloneDB 失败留空 default | 中 | 中 | staging 换库（决策 2）：换库仅 ClearDB+CloneDB，持写锁、空窗毫秒~秒级；CloneDB 失败触发 RebuildDefault 兜底，default 不留空；真原子换库（Enterprise rename）记为未来优化 |
| Outbox relay 瓶颈 | 中 | 中 | 批量投递 + 并发 relay；监控 outbox 积压深度 |
| 双写发散（PG 与 default） | 中 | 高 | Outbox + `applied` 水位 + **本阶段手动 RebuildDefault**（自动对账作业在 V3.2）；投影积压告警 |
| 事件乱序（partition-by-uri 未落地） | 高 | 中 | V3-05 交付 partition-by-uri；落地前 flap/RCA 时序按"尽力而为"（RCA 本身在 V3.2） |
| 迁移期数据缺口 | 中 | 中 | [总纲 §6.4](../README.md#64-迁移--cutoverv2--v3) cutover 基线快照 B0；不假定事件覆盖全部历史 |
| Kafka 去重失效 | 低 | 中 | Partial Unique Index（ingest 去重）+ 应用层 offset 校验 |

---

## 15. PG 备份与容灾（强制项）

> 内容与 [总纲 §15](../README.md#15-pg-备份与容灾强制项) 一致；**PG 在 V3.1 成为权威源，本节是 V3.1 上线前必须满足的运维基线**。

**PG 是事件历史的唯一权威源，PG 丢失 = 历史、RCA、回放能力全部永久消失**（RCA/回放在 V3.2 落地，但其数据基础在 V3.1 建立，故备份基线必须在 V3.1 上线前就位）。

| 项 | 要求 | 验收 |
|----|------|------|
| **基础备份** | 每日全量 `pg_dump` 或 `pg_basebackup`，至少保留 7 天滚动 | V3-09a 中跑一次完整 backup/restore 演练 |
| **WAL 归档 + PITR** | 开启 `archive_mode=on`，WAL 流到独立归档目录；可在任意时间点恢复 | 注入"误删 30 分钟前数据"场景，验证 `pg_restore --target-time` 成功 |
| **流复制副本** | 至少 1 个异步 hot-standby；同步副本用于 RPO≈0 场景 | 注入"primary 挂"场景，副本 30s 内可升主 |
| **快照 YAML 卷** | 与 PG 独立备份（不同故障域），至少 7 天滚动 | 注入 PG 卷损坏 + YAML 卷完好场景，可从 YAML + PG 事件副本恢复 |
| **RTO / RPO 目标** | RTO ≤ 30 分钟；RPO ≤ 5 分钟 | runbook 中显式声明 |
| **定期演练** | 季度一次完整故障切换 + 数据恢复演练 | 演练报告归档 |

> 「事件不可重建」的真正兜底不是 RebuildDefault（它只能从 PG 重建 default，不能重建 PG 自身），而是上述备份链路。

---

## 16. 部署与 SPOF 边界

> 内容与 [总纲 §16](../README.md#16-部署与-spof-边界) 一致；**V3.1 把 PG 提升为权威源，单机部署使 PG 成为整条历史链路的单点故障，部署拓扑升级必须在 V3.1 上线前完成**。

CLAUDE.md 当前部署为单机 docker-compose（neo4j + kafka + postgres + app 四服务同宿主）。

**强制要求**（V3.1 上线前）：

| 项 | 状态 | 备注 |
|----|------|------|
| PG 独立部署（脱离 docker-compose 单一宿主） | 待办 | 推荐托管 PG（RDS/Cloud SQL）或独立 VM |
| PG 主备 + 自动故障切换 | 待办 | Patroni / 云厂商托管方案 |
| Neo4j 独立部署（推荐独立宿主） | 待办 | 当前 MVP 可暂缓但需纳入 roadmap |
| 多可用区 / 多区域容灾 | 待办 | 视业务 RTO/RPO 决定；至少同城双活 |
| 监控：PG 复制延迟、磁盘空间、WAL 积压 | 待办 | 接入 Prometheus（V2-15） |
| 告警：复制断流、磁盘满、WAL 归档失败 | 待办 | P1 告警 |

> 当前 `deploy/docker-compose.yml` 不满足 V3.1 上线条件；需先完成部署拓扑升级，再上线 V3.1。

---

## 与 V3.2 的衔接

V3.1 是 V3.2 的**前置依赖**，二者衔接点：

1. **事件存储 + checkpoint 是时态回放的地基**：V3.2 的 `Reconstruct(T)` = V3.1 产出的快照 + 重放 PG 事件窗口。V3.1 不交付则 V3.2 无数据基础。
2. **`applied=false` 收敛分两步**：V3.1 仅手动 RebuildDefault（"告警自动 + 人工补齐"）；V3.2 加后台对账作业（default vs `Reconstruct(watermark)` 发散自动触发 RebuildDefault）→ 真正"最终一致"。
3. **`origin='fullsync'` 快照解锁压实**：V3.1 产的 fullsync 快照让 V3.2 的压实能安全 DROP 旧分区（`origin` 校验，[总纲 §6.3](../README.md#63-压实规则条件性)）。
4. **`AsOfEventTime` 水位**：V3.1 自动快照记录 `max(applied=true event_time)`；V3.2 `Reconstruct` 用它作回放下界。
5. **`ErrSnapshotEvicted` 哨兵**：归属 `internal/temporal` 包，随 V3.2 TemporalService 落地；V3.1 压实淘汰越界返回临时错误。
6. **partition-by-uri**：V3.1 交付（V3-05）；V3.2 的 flap/RCA 时序正确性依赖它。

> V3.1 上线后系统已具备"权威历史 + 可重建当前态 + 定时 checkpoint"，即便 V3.2 延期，增量同步与全量同步的正常运维不受影响。
