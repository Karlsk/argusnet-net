# V3.2 研发计划 — 时态回放 + diff + RCA

> **V3 分阶段实现的第二阶段**。完整架构、四项核心决策、数据流、Schema 与一致性模型见
> [V3 总纲 README](../README.md)（保留，作为权威设计文档）。第一阶段（增量事件流 + 定时全量同步）见
> [V3.1 README](../v3.1/README.md)。
>
> 本阶段在 V3.1 的权威事件存储 + checkpoint 之上，交付**按时间重建拓扑、任意时刻 diff、flap 指标、RCA 变更链**
> 以及 **default 自动收敛**——把 V3.1"告警自动 + 人工补齐"升级为真正的"最终一致"。

---

## 阶段目标

1. **时态回放 `Reconstruct(T)`**：任意历史时刻拓扑重建（最近快照 + 重放其后事件窗口）；越界返回 `ErrSnapshotEvicted`
2. **任意时刻 diff**：`Diff(a,b)` 快照点 diff、`DiffAt(snap,T)` 快照 vs 任意 T、`DiffRange(Ta,Tb)` 任意两时刻；flap 由端态比对吸收
3. **FlapCount / RCA 变更链**：按 uri 查窗口内事件链（毫秒级 PG 索引查询，不做全图重建）；flap 翻转次数作独立 RCA 指标
4. **default 自动收敛**：后台对账作业周期抽样比对 `default` vs `Reconstruct(watermark)`，发散自动触发 `RebuildDefault`
5. **预热 + 降级 + 结果缓存**：`PreWarm` 冷快照、`isNeo4jUnavailable` 降级 LocalDiff、结果缓存兜底

> **本阶段把 V3.1 的"最终一致"补齐为自动化**：`applied=false`（consumer crash 欠报态、滚动发布假阳性）由对账作业自愈，不再依赖人工 RebuildDefault。

---

## 前置依赖（V3.1 必须先完成）

V3.2 全部建立在 V3.1 交付物之上，**不可先行**：

| 依赖的 V3.1 交付物 | V3.2 用途 |
|---|---|
| `topology_events` 分区表（V3-01/02） | `Reconstruct` 重放、RCA `queryEvents(uri,window)` |
| 压实 + origin/applied 校验（V3-03） | 保证回放窗口内事件未被 DROP |
| `MarkApplied` + `applied` 水位（V3-06） | 对账作业的比对基准 |
| RebuildDefault 手动工具（V3-07） | 对账发散时的自愈动作（V3.2 自动触发它） |
| 自动 checkpoint 快照 + `origin='fullsync'` + `AsOfEventTime`（V3-08a） | `Reconstruct` 的回放起点 + 下界水位；压实解锁 |
| partition-by-uri（V3-05） | flap / RCA 变更链的时序正确性 |

---

## 范围（本阶段交付）

| master 任务 | 归属 | 说明 |
|---|---|---|
| V3-08 时态部分 | **V3.2** | 见下任务分解（V3-08 的自动快照子项已提前到 V3.1） |
| V3-09b 验收 | **V3.2** | V3.2 验收子集 |

> V3.1 的 V3-01~07、V3-10、V3-08a 已交付，本阶段不重复。

---

## 任务分解

### V3.2-M1：时态回放（V3-08a ~ V3-08b）

| 任务 | 工时 | 前置 | 交付物 |
|---|---|---|---|
| V3-08a TemporalService + Reconstruct | 1天 | V3.1 全部 | 新建 `internal/temporal` 包（`TemporalService` + `ErrSnapshotEvicted`）；`Reconstruct(ctx, T)`：`latestSnapshotBefore(T) + loadSnapshot + queryEvents(> AsOfEventTime, ≤ T) + applyEvent`（[总纲 §4.4](../README.md#44-回放路径核心新能力)）；`applyEvent`（upsert/delete/delete_relation，labels 从 `entity_type` 经 `registry.GetLabels` 派生，re-creation-after-delete 全新态） |
| V3-08b 水位与边界 | （含上） | — | `AsOfEventTime = max(applied=true event_time)`；查询严格 `> watermark AND ≤ T`；空窗口返回快照原样；首次启动无快照返回 `ErrSnapshotEvicted`（附 Hint） |

- [ ] V3-08a `Reconstruct(T)` 任意历史时刻拓扑正确；T 早于最旧快照返回 `ErrSnapshotEvicted`
- [ ] V3-08a 回放窗口内新建节点 Label 正确（多 Label + extends 继承，经 `registry.GetLabels`）

### V3.2-M2：时态 diff + FlapCount（V3-08c ~ V3-08e）

| 任务 | 工时 | 前置 | 交付物 |
|---|---|---|---|
| V3-08c diffArbitrary + FlapCount | 1天 | V3-08a | `diffArbitrary(Ta,Tb)`（`Reconstruct(Ta)` + 折叠 `(Ta,Tb]` 事件比对端态，flap 被端态吸收）；`FlapCount(uri,field,window)`（基线对比 window.start 重建态、field 缺失跳过、相邻值翻转计数）+ `FlapCountRel(type,from,to,window)`（关系 flap 独立签名） |
| V3-08d Diff 编排 + 时间签名 | 0.5天 | V3-08c | `SnapshotService.Diff(DiffOptions)`（Cypher 主路径 + LocalDiff 降级）；`DiffAt(ctx,snap,T)` + `DiffRange(ctx,Ta,Tb)`（补 [总纲 §8.4](../README.md#84-diff-路径决策表) 时间场景） |

- [ ] V3-08c 任意 T1/T2 diff：flap 窗口内端态净零；`FlapCount` / `FlapCountRel` 正确
- [ ] V3-08d `Diff` / `DiffAt` / `DiffRange` 三签名覆盖 §8.4 全部场景

### V3.2-M3：自动收敛 + 预热 + 降级 + 缓存（V3-08f ~ V3-08h）

| 任务 | 工时 | 前置 | 交付物 |
|---|---|---|---|
| V3-08f 后台对账作业 | 0.5天 | V3-08a, V3.1-V3-07 | 周期抽样比对 `default` vs `Reconstruct(currentWatermark)`，发散自动触发 `RebuildDefault`（[总纲 §4.3](../README.md#43-一致性模型outbox-模式--投影水位) 投影一致性与自动对账）；`applied=false` 自愈不再依赖人工 |
| V3-08g PreWarm + 结果缓存 | 0.5天 | V3-08d | `SnapshotService.PreWarm`（建快照后 EnsureLoaded）；结果缓存（`result_cache.*`，key=`Reconstruct(T)`/`Diff(a,b)`，TTL ≤ 保留窗口，压实时按覆盖区间失效） |
| V3-08h Neo4j 健康判定 + 降级 | （含上） | — | `isNeo4jUnavailable`：连接错误/驱动关闭/瞬态 → 降级；`ctx.DeadlineExceeded`/`Canceled` → fail-fast；Cypher 语法/数据错误 → 不降级。**实现前用 `errors.As` 验证 `neo4j-go-driver/v5` 实际错误类型** |

- [ ] V3-08f 注入 applied 欠报态 → 对账自动发现发散并触发 RebuildDefault 补齐，无需人工
- [ ] V3-08g PreWarm 后冷快照零加载 diff；结果缓存第二次命中 LRU
- [ ] V3-08h Diff `Auto` 在 Neo4j 不可用时降级 LocalDiff 成功；`NoDegrade` 时不降级；isNeo4jUnavailable 类型注入测试通过（含 ctx 超时 fail-fast）

### V3.2 验收

| 任务 | 工时 | 前置 | 交付物 |
|---|---|---|---|
| V3-09b | 0.5天 | V3-08a~h | V3.2 验收报告 + CLAUDE.md 更新（时态/RCA 章节） |

- [ ] V3-09b 本阶段验收清单（见下）全部通过

---

## 依赖关系

```
V3.2 前置: V3.1 全部完成（事件存储 + checkpoint + RebuildDefault + partition-by-uri）

V3.2-M1 (时态回放)
V3.1 → V3-08a (TemporalService + Reconstruct + ErrSnapshotEvicted + applyEvent)

V3.2-M2 (diff + FlapCount)
V3-08a → V3-08c (diffArbitrary + FlapCount/FlapCountRel) → V3-08d (Diff 编排 + DiffAt/DiffRange)

V3.2-M3 (自动收敛 + 预热 + 降级)
V3-08a + V3.1-V3-07 → V3-08f (对账作业 → 自动触发 RebuildDefault)
V3-08d → V3-08g (PreWarm + 结果缓存) → V3-08h (isNeo4jUnavailable 降级)

验收: V3-08a~h → V3-09b
```

---

## 工时汇总

| 里程碑 | 任务范围 | 任务数 | 预估工时 |
|---|---|---|---|
| M1: 时态回放 | V3-08a/b | 1 | 1 天 |
| M2: diff + FlapCount | V3-08c/d | 2 | 1.5 天 |
| M3: 自动收敛+预热+降级 | V3-08f/g/h | 2 | 1 天 |
| 验收 | V3-09b | 1 | 0.5 天 |
| **V3.2 合计** | | **6** | **4 天** |

> 工时拆分自 [总纲 §11](../README.md#11-工时汇总)：master V3-08（4 天）拆为 V3.1 自动 checkpoint（0.5）+ V3.2 时态（3.5）；V3-09 拆为 V3.1（1）+ V3.2（0.5）。V3.2 时态 + 验收合计 **4 天**；加 20% 缓冲约 **~5 天**（1人）。
>
> **V3 总计** = V3.1 14.5 + V3.2 4 = **18.5 天**（与 master §11 一致）。

---

## 验收清单（V3.2 子集，编号对应 [总纲 §12](../README.md#12-验收清单)）

| # | 验收项 | 通过标准 |
|---|---|---|
| 1 | 编译 + lint | `go build ./... && golangci-lint run` 无错误 |
| 7 | 时态回放 | `Reconstruct(T)` 任意历史时刻拓扑正确；T 早于最旧快照返回 `ErrSnapshotEvicted` |
| 10b | 回放性能（分热/冷） | 热快照回放 P95 < 2s；冷快照回放 P95 < SLA（含 import） |
| 11 | 任意 T1/T2 diff | flap 场景端态净零 diff 正确；`FlapCount` / `FlapCountRel` 正确 |
| 12 | Diff 降级 | Neo4j 不可用（Auto）→ 降级 LocalDiff；`NoDegrade` 不降级；isNeo4jUnavailable 类型注入测试（含 ctx 超时 fail-fast） |
| 13 | PreWarm | 建快照后预热 → 冷快照零加载 diff |
| 14 | RCA 就绪 | 按节点查变更链 `queryEvents(uri,window)` / `FlapCount` 返回正确结果 |
| 15 | 结果缓存 | 重复 `Reconstruct(T)` / `Diff(a,b)` 同参 → 第二次命中 LRU；`result_cache.enabled=false` 直通 |
| 16 | 向后兼容 | MCP 工具 + 现有 API 功能不受影响 |
| 17 | 自动对账自愈 | 注入 applied 欠报态 → 对账作业周期内发现 default 与 Reconstruct(watermark) 发散，自动触发 RebuildDefault 补齐，无需人工 |

> 验收 #2~6 / #8 / #9 / #10a 属 V3.1。

---

## 风险（V3.2 子集，编号对应 [总纲 §13](../README.md#13-风险评估)）

| 风险 | 概率 | 影响 | 应对 |
|---|---|---|---|
| 回放计算量（冷大图） | 中 | 中 | 预热（§8.3）；超大图拒绝任意 T 重建、降级快照点 diff；验收分热/冷（#10b） |
| 双写发散（PG 与 default） | 中 | 高 | Outbox + `applied` 水位 + **本阶段后台对账作业自动检测发散并触发 RebuildDefault**（补齐 V3.1 的手动缺口） |
| FlapCount / RCA 时序（partition-by-uri 落地前） | 高 | 中 | 依赖 V3.1 已交付的 partition-by-uri；落地前按"尽力而为"（[总纲 §4.5](../README.md#45-顺序与幂等)） |
| 结果缓存返回陈旧（压实后） | 低 | 中 | `result_cache.ttl` ≤ 保留窗口；压实时按覆盖区间失效（V3-08g） |

> PG 数据丢失 / PG 单点 / 事件表爆炸 / FullSync 停摆 / Outbox 瓶颈 / 迁移缺口 / Kafka 去重 等风险已在 V3.1 治理，本阶段继承其基线（[总纲 §13](../README.md#13-风险评估)）。

---

## 与 V3.1 的关系

1. **V3.1 是地基，V3.2 是上层**：V3.2 的所有时态能力都建在 V3.1 的事件存储 + checkpoint 之上。
2. **`applied` 收敛的闭环**：V3.1 手动 RebuildDefault（告警 + 人工）→ V3.2 对账作业自动触发 RebuildDefault（最终一致）。
3. **`ErrSnapshotEvicted` 落地**：V3.1 压实淘汰用临时错误；V3.2 随 `internal/temporal` 包交付正式哨兵，V3.1 的压实越界路径切换为返回它。
4. **`origin='fullsync'` 快照**：V3.1 产出，V3.2 的压实校验（`Reconstruct` 安全 DROP 旧分区）依赖它。
5. **即便 V3.2 延期**：V3.1 已能独立支撑增量/全量同步运维；V3.2 解锁的是高阶运维分析（RCA/Simulation/时态 diff）——对应 CLAUDE.md 痛点 3。

---

## 对高级引擎的赋能（CLAUDE.md 痛点 3）

本阶段完成后，`internal/engine/`（目前 `ErrNotImplemented` 骨架）具备落地数据基础：

| 引擎 | V3.2 解锁 |
|---|---|
| **Diff** | 任意 T1/T2 时态 diff，不依赖是否拍过快照 |
| **RCA** | `queryEvents(uri, [t-window, t])` 直接拿变更链（毫秒级 PG 索引查询，不做全图重建） |
| **Simulation** | 从任意历史时刻 fork（沙盒 `CloneDB` 已具备，补历史基态即可） |

> 详见 [总纲 §7](../README.md#7-对高级引擎的赋能)。
