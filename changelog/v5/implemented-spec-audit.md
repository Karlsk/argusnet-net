# V5 已合入 Spec 问题与补测清单

审计日期：2026-12-18，2026-12-21 增补 ｜ 基线：本地 `main`，`648f75c` ｜ 来源：[V5 看板](spec/README.md) 与 [执行记录](../../specs/)

本记录不改变原始 Spec 的合入状态。9 篇已合入：05、06、07、01、02、04、04b、04c、16。Spec03 尚未实施，`cmd/server/main.go:482` 的解析器注入为 nil，不能用 04c 的终端命令摘要替代设备回显 JSON 解析。其余未合入项见看板。

**证据边界**：初次审计为只读静态审查，未重新构建、跑测试、执行迁移、连接真机或测量性能。未勾选的项目均待处理；“代码差异”表示能从代码读出行为，不代表已在生产复现；“待决策”表示需统一契约；“待验证”不是已确认缺陷。P0 优先核实数据、安全和审计风险，P1 补齐可靠性，P2 处理兼容性与体验。优先级不是线上事故评级。2026-12-21 增补的 05-5 至 05-15、06-4 至 06-8 以及 05-1~05-4、06-4、06-7 的“本地进展”均针对含这些修复的代码，即提交 `d23d308` 与 `3c8821c`（在本地 `main` 上，未推送），不是 `648f75c` 原样代码。05-12、05-15、06-5、06-9、06-10 的“本地进展”针对同日的后续提交 `e1b8126` 与 `56914b6`（同样在本地 `main` 上，未推送）。06-1 的 S2 修复对应提交 `fd6bea1`。提交 `1245580` 记录了验证结果及 06-11 的风险分析。两者均在本地 `main` 上，尚未推送。带测试、基准、探针或 lint 证据的条目在正文注明，含义见 Spec05 与 Spec06 小节说明。

## 1. 图、快照及分析

### [Spec05：图驱动](spec/v1/P2_spec_05_graphdb_typed_interface_and_pg_store.md)

- [x] **05-1 / P0 / 代码差异**：同一非空逻辑库重复 `BulkCreate`，PG 清理旧数据，内存复用旧图。第二批不再包含的节点、边和索引可能残留，热读与重载结果不同（`648f75c` 的 `BulkCreate`）。不要把此问题直接归因于 Spec16 使用的 `ReplaceGraph`。
  - 验收：先写 A/B/C 与 A-B、B-C，再仅写 A/B 和 A-B；核对 PG、热内存、重载后的完整节点、边、属性、标签及邻居。补空批、仅边变化、旧标签、批内重复、跨 DB、事务失败及并发读取。失败后旧图必须可用，读者不可看到半张图。
  - 本地进展（2026-12-21，提交 `d23d308`）：`BulkCreate` 改为经 [ReplaceGraph](../../internal/graph/pg_memory.go#L555) 整批重建，PG 事务提交后才替换内存图。验收各项均有用例：[索引与标签、空批、仅去边、批内重复、跨库](../../internal/graph/pg_memory_bulk_test.go#L14)、[提交期间的并发读](../../internal/graph/pg_memory_bulk_test.go#L71)、[事务失败保留旧图](../../internal/graph/pg_memory_bulk_test.go#L111)、[PG17 上热读与重载一致](../../internal/graph/pg_memory_bulk_integration_test.go#L17)。
- [ ] **05-2 / P1 / 待决策**：明确 `BulkCreate`、`Upsert`、`ReplaceGraph` 在非空库和空批上的语义及双驱动兼容边界。不要为修复局部问题改变增量合并行为。
  - 本地进展（2026-12-21，提交 `d23d308`）：PG 驱动现为 `BulkCreate` 整批重建、空批清空，`Upsert` 保持 `||` 增量合并，已写入[代码注释](../../internal/graph/pg_memory.go#L108)。仍待决策：Neo4j 驱动的 [BulkCreate](../../internal/graph/neo4j.go#L83) 是追加写入并要求调用方先 `ClearDB`，两个驱动同名不同义；`CloneDB` 见 05-12。
- [x] **05-3 / P1 / 待验证**：读写边界的嵌套 map、slice 是否与内部图共享引用；LRU 淘汰、并发加载及默认库保护；大图写入期间其他逻辑库的读等待。补调用方修改返回值、并发读写、淘汰后恢复和锁等待基准。
  - 本地进展（2026-12-21，提交 `d23d308`）：补验完成。复现的问题已在本地修复：嵌套属性共享引用（`648f75c` 的 `cloneProps` 只拷贝顶层 map）、读路径与淘汰的竞态、LRU 簿记残留、提交结果不确定时内存与 PG 不一致；新发现单列为 05-5 至 05-13。用例：[调用方修改返回值](../../internal/graph/props_clone_test.go#L73)、[默认库保护与淘汰后重载](../../internal/graph/pg_memory_lifecycle_test.go#L176)、[驱逐下的并发读](../../internal/graph/pg_memory_eviction_test.go#L100)、[PG17 上的驱逐与混合写](../../internal/graph/pg_memory_concurrency_integration_test.go#L57)、[慢提交期间的读](../../internal/graph/pg_memory_concurrency_test.go#L261)；读等待基准见 [BenchmarkPGMemoryReadLatency](../../internal/graph/pg_memory_bench_integration_test.go#L116)。
- [ ] **05-4 / P2 / 待决策与补验**：[Diff](../../internal/graph/diff.go#L99) 对差异结果排序，总成本约 O(N + K log K)，K 为差异数。确认稳定输出与原线性目标的取舍。补文件级 `pg_memory.go ≥85%`、非 race 性能和迁移回退/重放实测记录，不能用整包覆盖率替代。
  - 本地进展（2026-12-21，提交 `d23d308`）：三项补验已有记录。文件级覆盖率按单元测试统计，`pg_memory.go` 为 92.8%（293 条语句）；缓存辅助逻辑已拆到 `pg_memory_cache.go`，为 97.6%；同包 `neo4j_groups.go` 为 77.6%（既有文件，未改动）。非 race 性能见[基准](../../internal/graph/pg_memory_bench_integration_test.go#L27)。`000021` 的 up、down、up 在 PG17 容器上由 [TestPGMemoryGraph_Integration](../../internal/graph/pg_memory_integration_test.go#L49) 验证通过。排序取舍未变，仍待决策。

**Spec05 实测增补（2026-12-21，05-1 至 05-15）**：以下条目和“本地进展”来自对图驱动的补验，对象是含 Spec05 修复的代码，不是 `648f75c` 原样代码，合入后需复核。标“实测”的条目有[并发与故障用例](../../internal/graph/pg_memory_resilience_integration_test.go)或[基准](../../internal/graph/pg_memory_bench_integration_test.go)支撑，其余为读码结论。基准在真实 PG17 容器、非 race 模式下测得，当时本机高负载（load avg 6–8），只看相对关系。05-1~05-4 的状态和行号锚点已按提交 `d23d308` 更新：勾选表示在该提交里已处理并有测试或实测证据。提交在本地 `main` 上，尚未推送，修复版本即 `d23d308`。05-12、05-15 另按同日的后续提交 `e1b8126` 更新并勾选，修复版本即 `e1b8126`；依据写在各条正文里，合入后同样需复核。

- [ ] **05-5 / P1 / 实测·待决策**：全局写锁覆盖整个 PG 事务。[ReplaceGraph](../../internal/graph/pg_memory.go#L569)（BulkCreate 同）、[CloneDB](../../internal/graph/pg_memory.go#L220)、Upsert、ClearDB 都在持写锁期间提交事务，与“锁内不做外部 I/O”的约定冲突。1k/10k/50k 节点 ReplaceGraph 约 56 ms/585 ms/2.16 s，期间所有逻辑库的读写排队：他库批量写入时 `GetNeighbors` 最长等待 875 ms（空闲时 605 µs）。确认锁粒度、提交与发布的先后及验收指标。
- [ ] **05-6 / P2 / 实测·待决策**：[pgUpsert](../../internal/graph/pg_memory_store.go#L227) 对每个节点、每条关系各执行一条 SQL，约 0.2 ms/行：10/100/1000 行约 2 ms/18 ms/202 ms，全程持全局写锁。[pgDeleteRelations](../../internal/graph/pg_memory_store.go#L277) 同样逐行。评估批量写入方案及其对 `||` 浅合并语义的影响。
- [ ] **05-7 / P2 / 实测·待决策**：[GetFullGraph](../../internal/graph/pg_memory.go#L483) 每次深拷贝整张图，约 2 KB/节点：10k 节点耗时 25 ms、分配 20 MB、18 万次；按此外推 50k 节点单次读约 100 MB 临时内存。确认调用方是否都需要副本，或提供只读快照接口。
- [ ] **05-8 / P2 / 实测·待决策**：驱动 LRU 抖动。基准把上限设为 1 并交替访问两个 10k 节点快照，每次冷访问约 142 ms、108 MB（驻留时 25 ms），且[每次淘汰打一条 Info 日志](../../internal/graph/pg_memory_cache.go#L184)。确认容量默认值、日志级别，以及是否按内存占用而不是库数量淘汰。
- [ ] **05-9 / P2 / 待验证**：[ListNodes](../../internal/graph/pg_memory.go#L378) 每次分页请求都对全量 URI 排序后再切片，未测基准。补万级节点的分页延迟与分配数据，确认是否需要维护有序索引。
- [ ] **05-10 / P2 / 待决策**：空库和不存在的库不进缓存，[acquireRead](../../internal/graph/pg_memory_cache.go#L95) 每次未命中都取写锁并执行[两次 PG 查询](../../internal/graph/pg_memory_store.go#L70)。确认是否缓存空库或短路负查找。
- [ ] **05-11 / P2 / 待决策**：热视图与重载后的冷视图有表面差异：关系的 `FromLabel`/`ToLabel` 不落库；JSONB `||` 是浅合并，嵌套字段整体覆盖。确认哪些属于 Spec05 约定的持久化范围。
- [x] **05-12 / P1 / 待决策**：`648f75c` 的 `CloneDB` 跨驱动契约不一致：PG 驱动在单事务内替换目标库，Neo4j 驱动要求调用方先 `ClearDB`。与 05-2 一并明确接口契约，补双驱动一致性用例。
  - 本地进展（2026-12-21，提交 `e1b8126`）：契约已统一，随 06-5 一并落实。两个驱动现在都用 from 的完整副本替换 to，写在 [GraphDB 接口注释](../../internal/graph/interface.go#L121)：失败或取消时 to 保持不变，from 为空时 to 被清空，from 与 to 相同时为空操作。[PG 驱动](../../internal/graph/pg_memory.go#L219) 的行为没有变，只改了注释。[Neo4j 驱动](../../internal/graph/neo4j.go#L311) 改为先读出源库，再在单个写事务里调用 `ReplaceGraph`，不再要求调用方先 `ClearDB`。重写前的 Neo4j 实现按标签分组逐条自动提交，是追加而不是替换；读关系的语句没有取关系属性，克隆出的关系不带属性。后两点是读码结论，没有在旧代码上实测。
  - 用例：Neo4j 驱动用模拟会话和模拟写事务验证[单事务替换](../../internal/graph/neo4j_clone_test.go#L120)、[空源库清空目标](../../internal/graph/neo4j_clone_test.go#L149)、[同名不操作](../../internal/graph/neo4j_clone_test.go#L163)、[读失败不写](../../internal/graph/neo4j_clone_test.go#L174)、[写失败包装错误](../../internal/graph/neo4j_clone_test.go#L197)。[Neo4j 容器用例](../../internal/graph/neo4j_clone_integration_test.go#L88) 验证：目标与源一致且关系属性保留；删除目标后语句失败即回滚；删除目标后取消，目标不变；调用前已取消时报错且目标不变；空源库清空目标；以上之后连接池仍可用。PG 驱动没有新用例，沿用[克隆与库间隔离](../../internal/graph/pg_memory_test.go#L314)、[存储替身在各阶段注入失败](../../internal/graph/pg_memory_fault_test.go#L80)和 PG17 容器上的[克隆后重载一致](../../internal/graph/pg_memory_resilience_integration_test.go#L107)。两个驱动没有共用一份契约用例，一致性靠各自的用例保证。
  - 范围与遗留：`CloneDB` 在生产代码里只有 `Restore` 一个调用方，见 06-5。05-2（`BulkCreate`、`Upsert`、`ReplaceGraph` 的契约）仍待决策，本项没有改它们。Neo4j 驱动 v5.28.4 的取消错误不带 `Unwrap`，`errors.Is` 认不出 `context.Canceled`；仓库代码没有依赖这一判断。`internal/graph` 单元测试覆盖率 93.0%，`neo4j.go` 为 91.8%。
- [ ] **05-13 / P1 / 待确认**：提交 `d23d308` 的 Spec05 修复带来三处行为变更，合入前需确认：
  - 读慢路径（首次加载或被驱逐后重载）在写锁内完成加载和读取（[acquireRead](../../internal/graph/pg_memory_cache.go#L107)），期间其他库的读写排队。
  - COMMIT 返回无法归类的错误时（[commitTx](../../internal/graph/pg_memory_store.go#L42)），丢弃该库内存（含 `default`），下次访问从 PG 重载；PG 不可达时读取报错，不再提供旧内存。
  - 从 PG 重载的整数是 `int64` 而不是 `float64`（[unmarshalProps](../../internal/graph/pg_memory_store.go#L375)）；`1e400` 这类超出 float64 范围的字面量在加载时报错。JSON 输出不变。
  - 合入前整理：`pg_memory.go` 586 行，超过 400 行建议线。
- [ ] **05-14 / P2 / 验收证据不足**：本地修复的验证未覆盖：提交阶段的真实网络故障只用存储替身模拟；截止时间是否落在 commit 窗口内不可控，只断言了“全有或全无”；`repository` 包的集成测试与 `test/e2e` 未运行。
- [x] **05-15 / P2 / 代码差异**：`648f75c` 的 `groupCloneRelsByType`（`internal/graph/neo4j_groups.go`，本地已删除）没有任何引用，`golangci-lint` 报 unused，会使 `make lint` 不通过。该问题在 `648f75c` 就存在，不是 Spec05 修复引入的。删除或补上用途。
  - 本地进展（2026-12-21，提交 `e1b8126`）：随 06-5 重写 Neo4j 的 `CloneDB`（见 05-12），`groupCloneRelsByType` 连同只服务于旧克隆实现的三个函数（`groupCloneNodesByLabels`、`extractSpecificLabel`、`groupCloneRelsByLabels`）一并删除，没有保留用途。[neo4j_groups.go](../../internal/graph/neo4j_groups.go#L11) 现有 6 个函数，均仍有引用。`golangci-lint run ./internal/graph/... ./internal/snapshot/...` 没有任何报告，`neo4j_groups.go:138` 的 unused 已消失。
  - 范围与遗留：没有跑全仓 `make lint`。在跑过的四个包树里，`internal/service` 与 `internal/api/handlers` 还有 20 条报告，分布在 7 个未改动的文件中（`contextcheck` 12 条、`misspell` 3 条、`errorlint` 2 条，`nilerr`、`staticcheck`、`unused` 各 1 条），与 Spec05、Spec06 无关，未处理；`make lint` 因此仍不通过。`neo4j_groups.go` 的文件级覆盖率为 97.1%（33 条语句，单元测试统计）。

### [Spec06：Snapshot / Batfish](spec/v1/P2_spec_06_migrate_snapshot_and_batfish_from_cypher.md)

- [x] **06-1 / P0 / 实测**：`35ff46a` 中，创建快照先写 YAML 和缓存，PG 写失败只记告警。即使两个存储都未配置也返回成功。重名创建可能覆盖旧 YAML，描述更新和删除失败后，缓存、文件与 PG 记录可能不一致。
  - 本地进展（2026-12-21，S2，提交 `fd6bea1`）：[创建](../../internal/snapshot/persistence.go#L41)、[改描述](../../internal/snapshot/persistence.go#L109)和[删除](../../internal/snapshot/persistence.go#L162)以配置的仓储为准。PG 写失败返回错误，不先改缓存和 YAML。PG 提交后，YAML 副本写入或删除后的图库清理失败只告警。[列表](../../internal/snapshot/manager.go#L386)查询 PG 失败不再返回部分缓存。未配置仓储时，以 [YAML 原子发布](../../internal/snapshot/exporter.go#L60)为准，新建通过同目录临时文件和硬链接防止覆盖，更新使用重命名。两种存储都未配置时创建失败。
  - 接口与调用方：[重名返回 400 `400021`，恢复、改描述和 Diff 找不到快照返回 404 `404021`](../../internal/api/handlers/snapshot_name_test.go#L22)。[迁移工具重复执行](../../cmd/migrate-data/main_test.go#L195)仍跳过已有快照。[全量同步自动归档失败](../../internal/service/snapshot_service_test.go#L433)不回滚已发布图，设备配置备份不再关联失败的快照名。
  - 加载校验：[读取归档](../../internal/snapshot/persistence.go#L233)时优先使用非空 Blob。[解压](../../internal/snapshot/archive_blob.go#L79)读到 Gzip 末尾并按原始 JSON 字节核对 SHA-256，旧记录哈希为空时跳过比对。写入和加载时未压缩 JSON [上限为 256 MiB](../../internal/snapshot/archive_blob.go#L21)，存量超限 Blob 也会被拒绝。非空 Blob 损坏、超限、哈希不符或 PG 查询故障均不回退 YAML。空 Blob 可回退，PG 查无记录时仅兼容未标记为仓储副本的历史 YAML，见 06-11。
  - 失败与重试用例：[仓储故障、重试和重建管理器](../../internal/snapshot/persistence_test.go#L53)、[存储禁用与 YAML 写失败](../../internal/snapshot/persistence_test.go#L98)、[列表失败](../../internal/snapshot/coverage_test.go#L54)、[冷缓存改描述](../../internal/snapshot/persistence_test.go#L348)、[重名保留原归档](../../internal/snapshot/persistence_test.go#L122)、[纯 YAML 并发创建](../../internal/snapshot/persistence_test.go#L147)、[仓储并发创建](../../internal/snapshot/persistence_test.go#L323)。
  - 恢复与清理用例：[哈希不符、尾部截断、旧哈希与空 Blob](../../internal/snapshot/persistence_test.go#L183)、[解压超限（用 8 字节阈值验证）](../../internal/snapshot/persistence_test.go#L238)、[取消与缺失](../../internal/snapshot/persistence_test.go#L275)、[TTL 与同名残留](../../internal/snapshot/persistence_test.go#L217)、[纯 YAML 清图失败保留归档](../../internal/snapshot/persistence_test.go#L263)、[重复删除不重复扣减计数](../../internal/snapshot/persistence_test.go#L304)。并发恢复及克隆开始后的取消语义见 06-5。
  - 验证（2026-12-21）：构建、`go vet ./...`、全仓 `go test -race ./...`（33 个有测试的包）及增量 lint 通过。PG17 容器 11 个快照测试通过，含[重名约束](../../internal/repository/snapshot_repo_test.go#L206)和[复用同一 PG 仓储、重建管理器与内存图后恢复](../../internal/repository/snapshot_repo_test.go#L245)。隔离 Neo4j 容器的 [TestE2E_SnapshotLifecycle](../../test/e2e/e2e_test.go#L229) 通过。未执行完整 E2E 套件或真实服务进程重启。S2 覆盖率采样为 `snapshot` 91.5%、`repository` 86.9%、`api/handlers` 82.2%、`service` 80.7%、`cmd/migrate-data` 52.3%，全仓 75.1%，低于 80% 目标。相关包全量 lint 仍有 20 条既有报告。
- [ ] **06-2 / P1 / 待验证**：[生命周期测试](../../internal/snapshot/manager_test.go#L2425) 补节点及关系删除、属性变更、Diff、恢复及重启后的全图比对，不能只看计数和单个字段。
- [ ] **06-3 / P2 / 待验证**：补 Batfish ZIP 解包内容与稳定样本对比，覆盖多链路、去重、拓扑回退、特殊设备名、缺配置、空图。补 Diff 性能对照、相关包覆盖率及全量回归证据。
- [x] **06-4 / P1 / 待验证**：`648f75c` 的快照属性对比（`internal/snapshot/manager.go` 的 `valuesEqual`，本地已删除）把数值统一转成 float64 再比，2^53 以上仅末位不同的整数会被判为未变更；数值与其文本形式（`5` 与 `"5"`）也判为相等。图驱动侧的同类问题已在本地修复（[diff.go](../../internal/graph/diff.go#L182)）。补失败用例并统一两处比较口径。
  - 本地进展（2026-12-21，提交 `3c8821c`，图驱动侧在 `d23d308`）：已复现并修复，两处统一为一份判等实现。图驱动新增导出的 [PropValuesEqual](../../internal/graph/diff.go#L252)，快照侧的 [compareProps](../../internal/snapshot/manager.go#L762) 改为调用它，包内原有的 `valuesEqual`、`toFloat64` 及其 4 个用例已删除。用例：[判等口径，25 组值对，修复前 8 组失败](../../internal/snapshot/compare_props_test.go#L63)、[同一批值对与 `DiffDBs` 逐对一致](../../internal/snapshot/compare_props_test.go#L83)、[同一对 YAML 归档分别走 `LocalDiff` 与 `Diff`，修复前 5 个节点变更只报 2 个、1 个关系变更漏报](../../internal/snapshot/compare_props_test.go#L131)、[PropValuesEqual 契约](../../internal/graph/prop_values_equal_test.go#L7)。`internal/snapshot` 单元测试覆盖率 87.3%。
  - 范围与遗留：`compareProps` 只被 [LocalDiff](../../internal/snapshot/manager.go#L655) 使用，见 06-8；线上的 `Diff` 走图驱动的 `DiffDBs`，不受原问题影响。嵌套 map 与列表由比较打印文本改为递归判等，同类漏报一并修复。整数与 float64 混比仍按 float64，`int64(2^53+1)` 与 `float64(2^53)` 判为相同，这是图驱动的既有口径，归档解压的精度问题见 06-7。`manager.go` 在 `648f75c` 为 1045 行，`3c8821c` 为 1019 行，`56914b6` 为 1094 行。S2 将持久化和加载逻辑拆出后为 798 行。
- [x] **06-5 / P1 / 待决策**：`648f75c` 的 [Restore](../../internal/snapshot/manager.go#L505) 在写锁内先后执行 `ClearDB` 和 `CloneDB` 两个事务（本地已删掉先清库这一步）。进程在两者之间退出时 `default` 库为空，需要再次恢复或全量同步。确认是否改为单事务发布。
  - 本地进展（2026-12-21，提交 `56914b6`，驱动侧在 `e1b8126`）：已改为单事务发布。`Restore` 只调用一次 [`CloneDB`](../../internal/snapshot/manager.go#L544)，由驱动在一个事务里用快照替换在线图，失败或取消时在线图保持不变，驱动侧见 05-12。替换阶段使用 [restoreContext](../../internal/snapshot/manager.go#L554) 派生的上下文：不跟随请求取消，最长耗时由 [defaultRestoreTimeout](../../internal/snapshot/manager.go#L74) 限定，默认 2 分钟，可用 [WithRestoreTimeout](../../internal/snapshot/manager.go#L118) 调整。写锁仍覆盖整个恢复过程。CLAUDE.md、AGENTS.md 中 Restore 一行已改为单事务替换，在同一提交里。
  - 用例：先写失败用例再修复。[克隆失败时在线图不变，也不成为活动快照](../../internal/snapshot/manager_restore_test.go#L54)、[客户端在克隆开始后断开，恢复照常完成](../../internal/snapshot/manager_restore_test.go#L67)、[克隆卡住时在时限后返回超时错误，在线图不变](../../internal/snapshot/manager_restore_test.go#L94)、[并发恢复不同快照后在线图恰好等于其中一个](../../internal/snapshot/manager_restore_test.go#L113)，以及 [Restore 不再单独清库](../../internal/snapshot/coverage_test.go#L265)。反向验证：把实现改回“先清库再克隆”或“沿用请求上下文”时，`TestSnapshotManager_Restore`、[TestSnapshotService_Restore](../../internal/service/snapshot_service_test.go#L87) 和上述用例中的 `_NoSeparateClear`、`_CloneFailureKeepsLiveGraph`、`_IgnoresRequestCancel`、`_TimeoutIsBounded` 失败。Neo4j 驱动在容器里的回滚与取消用例见 05-12。
  - 行为变化：开始替换后，恢复不再随客户端断开而中止；超过时限报错，在线图不变。此前替换沿用请求上下文，没有独立时限，请求取消可能停在清库之后，留下空的在线图。`EnsureLoaded` 仍使用请求上下文。接口路径、请求与响应字段、错误码没有变化。
  - 范围与遗留：`docs/架构设计.md` 第 689、717、750–751 行仍写“先清空再克隆”的旧恢复流程，未改。同一文件把全量同步写成 `ClearDB + BulkCreate`（第 570、718、849、1105、1133 行），与现行的 `ReplaceGraph` 发布不符，属既有偏差，不在本次改动内。该提交未处理 06-1、06-6。06-1 的后续验证见 S2。该提交的 `internal/snapshot` 单元测试覆盖率 88.4%，`manager.go` 为 86.9%。E2E、`repository` 集成测试和前端没有运行。
- [ ] **06-6 / P1 / 待决策**：[cleanup](../../internal/snapshot/load.go#L95) 由 `EnsureLoaded` 触发（[加载后的调用点](../../internal/snapshot/load.go#L66)），内部不取 `GraphLock` 就对最旧的快照库执行 `ClearDB`。正在多步读取该快照的请求可能中途读到空库。确认清理与读的锁约定，补并发用例。
- [x] **06-7 / P2 / 待决策**：已提交版本（`648f75c`）的归档解压丢失整数精度。[decompressGraphModel](../../internal/snapshot/archive_blob.go#L75) 用默认的 JSON 解码，属性里的整数全部变成 `float64`。一次性探针经真实代码做压缩再解压：`9007199254740993` 变为 `9.007199254740992e+15`，纳秒时间戳 `1797652533680298123` 变为 `1.7976525336802982e+18`，与原值对比为 0 处修改。[Create](../../internal/snapshot/manager.go#L282) 只归档、不往图库里写快照，每个快照的图库都在首次访问时由 [EnsureLoaded](../../internal/snapshot/load.go#L21) 从 PG Blob 解压建立，所以每次 `Diff` 和 `Restore` 都受影响，不只是重启之后：`Diff` 会漏报 2^53 以上整数的变更，`Restore` 会把失真的值克隆进 `default`。YAML 归档经 yaml.v3 读写，整数精确。
  - 本地进展（2026-12-21，提交 `3c8821c`，图驱动侧在 `d23d308`）：已修复。解压改用 `json.Number` 读取原文，再按图驱动 [unmarshalProps](../../internal/graph/pg_memory_store.go#L375) 从 PG 重载属性的同一规则还原：int64 范围内的整数字面量为 `int64`，其余为 `float64`。规则从图驱动原样导出为 [DecodeJSONNumbers](../../internal/graph/json_numbers.go#L13)，PG 重载与归档解压共用，PG 重载的行为不变。压缩侧未改，Blob 字节与 `graph_hash` 不变，存量归档无需迁移，解出来即是精确值。用例：[压缩解压往返，15 组值，修复前 10 组不符，其中 7 组数值失真、3 组只是类型退成 `float64`](../../internal/snapshot/archive_blob_test.go#L55)、[超出 float64 范围的字面量报错并指出位置](../../internal/snapshot/archive_blob_test.go#L94)、[两个只从 Blob 加载的快照做 `Diff`，修复前相邻整数的变化漏报，`ChangedNodes = 0`](../../internal/snapshot/archive_blob_test.go#L183)、[从 Blob 加载再 `Restore`，修复前写回 `default` 的值失真](../../internal/snapshot/archive_blob_test.go#L223)、[数值还原规则契约](../../internal/graph/json_numbers_test.go#L16)。`decompressGraphModel`、两个还原函数和 `DecodeJSONNumbers` 的覆盖率均为 100%，`internal/snapshot` 单元测试覆盖率 88.0%。
  - 行为变化：从 Blob 加载的整数现在是 `int64`，不再是 `float64`，JSON 输出的类型不变，原先失真的值现在输出精确值。按数值类型分支的消费方只有 [propInt](../../internal/engine/impact_index.go#L171)，它已处理 `int64`。生命周期测试里写死 `float64(2000)` 的断言已改为 `int64`（[manager_test.go](../../internal/snapshot/manager_test.go#L2495)）。Docker 集成测试与 E2E 只做了编译检查，没有运行。
  - 遗留：超过 int64 的整数字面量按图驱动的既有规则仍还原为 `float64`，而 YAML 路径解出的是 `uint64`。三条路径要完全一致，需改图驱动的重载口径，未处理。
- [ ] **06-8 / P2 / 待决策**：[LocalDiff](../../internal/snapshot/manager.go#L655) 在生产代码中没有调用方，只有 `test/e2e` 在用（[e2e_test.go](../../test/e2e/e2e_test.go#L570)）；线上的快照差异全部走图驱动的 `DiffDBs`。确认是接入 API 或迁移工具，还是删除并同步调整 E2E。
- [x] **06-9 / P0 / 实测**（2026-12-21 增补）：快照名没有校验，`default` 是在线图所在的逻辑库名，却被当成普通快照名处理。用基线代码跑单元用例复现：`Create("default")` 登记成功；`Delete("default")` 和 `Restore("default")` 都先执行 `ClearDB("default")`，而随后的 `CloneDB("default", "default")` 是空操作，在线图被清空，`Restore` 仍返回成功；在线图为空时 `EnsureLoaded("default")` 把同名的遗留归档加载进在线图。触发只需已鉴权调用传入 `default`，MCP 的 `restore_snapshot` 同样可达。
  - 本地进展（2026-12-21，提交 `56914b6`）：先写失败用例再修复。新增 [validateSnapshotName](../../internal/snapshot/name.go#L30)，`Create`、`CreateFromData`、`Restore`、`UpdateDescription`、`LocalDiff` 在任何读写之前拒绝 `default` 并返回 `ErrInvalidSnapshotName`。`Diff` 仍允许 `default` 表示在线图，[EnsureLoaded](../../internal/snapshot/load.go#L21) 对它直接返回成功，不加载同名归档。[Delete](../../internal/snapshot/manager.go#L461) 不再清空 `default`，只清理修复前遗留的同名归档记录和文件。用例：[恢复](../../internal/snapshot/name_test.go#L301)、[删除](../../internal/snapshot/name_test.go#L246)、[加载](../../internal/snapshot/name_test.go#L318)。
  - 行为变化：创建、修改描述、恢复、对比四个接口对非法名称返回 400 `400021`（[failSnapshot](../../internal/api/handlers/snapshot.go#L41)）；此前 `Restore("default")` 返回 200 并清空在线图。拓扑、爆炸半径、Batfish 导出和 MCP 路径仍返回 500 和错误文本，未改。
- [x] **06-10 / P1 / 实测**（2026-12-21 增补）：快照名不经校验就拼进 YAML 路径。配置了本地快照目录时，用基线代码跑单元用例复现：`Create("../outside")` 把归档写到快照目录之外并覆盖同名文件，`Delete("../outside")` 删除该文件，`EnsureLoaded("../outside")` 把目录外的 YAML 加载进图。触发只需已鉴权调用。
  - 本地进展（2026-12-21，提交 `56914b6`）：与 06-9 共用同一套校验，另拒绝空名、超过 200 字节、非法 UTF-8、控制字符、`/`、`\`、`.`、`..`；拼接归档路径统一经 [yamlPath](../../internal/snapshot/name.go#L75)，名称不能安全用作文件名时不拼路径。校验错误只回显转义、截断后的名称（[describeName](../../internal/snapshot/name.go#L66)）。用例：[创建](../../internal/snapshot/name_test.go#L194)、[加载](../../internal/snapshot/name_test.go#L342)、[各入口](../../internal/snapshot/name_test.go#L360)、[接口状态码](../../internal/api/handlers/snapshot_name_test.go#L22)。
  - 遗留：规则是黑名单（读码结论，未实测）：只差大小写或 Unicode 归一化形式的两个名称在 PG 中是两条记录，在 macOS、Windows 上对应同一个 YAML 文件。`Delete` 为便于清理历史记录仍接受任意名称，含分隔符的历史名称只删记录和图数据，不删文件。
- [ ] **06-11 / P1 / 待验证**：旧版 YAML 删除失败后，重启可能重新加载已删除的快照（S2 审查发现，读码结论）。PG 已删除记录、本地旧文件删除失败时，[删除失败记录](../../internal/snapshot/persistence.go#L162)仅保存在当前管理器内。重启后，旧版 YAML 没有 `repository_replica` 标记，可能被当作[未登记的历史归档](../../internal/snapshot/importer.go#L135)再次加载。[新副本删除后不可恢复及同名重建](../../internal/snapshot/persistence_test.go#L245)和[保护旧归档不被覆盖](../../internal/snapshot/persistence_test.go#L289)已有用例，均未覆盖上述故障组合。
  - 验收：注入旧 YAML 删除失败，确认 PG 记录已删除，重建管理器后 `EnsureLoaded` 与 `Restore` 仍拒绝该快照，在线图不变。另验证未登记且从未删除的合法旧 YAML 仍能加载。持久化删除标记或迁移旧副本标识的方案待决策。

**Spec06 说明（2026-12-21）**：06-4、06-7 对应 `3c8821c`（图驱动侧 `d23d308`），06-5、06-9、06-10 对应 `56914b6`（06-5 驱动侧 `e1b8126`）。上述提交在本地 `main` 上，尚未推送。06-1 的勾选表示 S2 已在提交 `fd6bea1` 中修复原问题并通过列出的验证。代码和测试的行号锚点以 `fd6bea1` 为准。06-11 单独跟踪旧归档删除风险。06-7 最初的证据是一次性探针，用例现已留在仓库里。06-8 是修复 06-4 时的读码结论，尚未处理。06-2 的锚点因删除 `manager_test.go` 中的旧用例而行号前移，已重新指向该测试函数。

### [Spec07：Analysis / Impact](spec/v1/P2_spec_07_migrate_analysis_and_impact_engine.md)

- [ ] **07-1 / P1 / 待决策**：[SPOF 直接关系分支](../../internal/engine/impact.go#L597) 要求 `remaining > 0`，与原文 `≤1` 不完全一致。明确零路径失联与单路径冗余降级的区别，分别验证纯 CONNECTS_TO 和独立 Link 模型，避免重复计数或漏报。
- [ ] **07-2 / P1 / 待验证**：补环网、双归、并行链路、共享物理路径、孤立节点、跨层影响及旧版分数等价测试。区分千节点现有测试和万节点性能目标；记录延迟、分配与锁等待。
- [ ] **07-3 / P1 / 验收证据不足**：[历史任务](../../specs/005-p2-spec07-analysis-impact-typed/tasks.md#L92) 记录环境限制。补无 Neo4j 的健康检查、拓扑、快照 Diff、Batfish、爆炸半径五条 HTTP 链路，校验响应内容和状态。

## 2. 凭据、SSH 与审计

### [Spec01：扩展属性与凭据](spec/v1/P2_spec_01_device_ext_and_ssh_credentials.md)

- [ ] **01-1 / P2 / 代码差异**：[端口处理](../../internal/api/handlers/device_ext.go#L62) 将显式 0 当作默认 22。区分省略与非法值，覆盖 -1、0、1、65535、65536。
- [ ] **01-2 / P1 / 待决策**：[凭据更新](../../internal/api/handlers/device_ext.go#L207) 在不写 secret 时可绕过密钥存在性检查。明确无 AES Key 时允许的读、元数据更新、绑定及拒绝策略。验证错误密钥、密文篡改、绑定删除并发、空 secret 保留及 API、日志、图、快照脱敏。

### [Spec02：SSH Pool 与只读 CLI](spec/v1/P2_spec_02_ssh_pool_whitelist_and_readonly_cli.md)

- [ ] **02-1 / P0 / 待决策**：[白名单](../../internal/bastion/whitelist.go#L64) 与[允许用例](../../internal/bastion/whitelist_test.go#L20) 放行部分无过滤全表查询，与冻结 Spec 的大表保护不符。确认是否为已批准策略变更；将只读权限与设备负载保护分别验收，统一代码、测试与规范。
- [ ] **02-2 / P1 / 代码差异**：[池内分页退出](../../internal/bastion/pool.go#L281) 的状态未完整传给 [Gateway](../../internal/bastion/gateway.go#L450)，短输出可能返回 `truncated=false`。验证分页、长度截断、超时及完整空结果在 REST、MCP 和后续 Spec03 中可区分。
- [ ] **02-3 / P1 / 待验证**：[连接建立](../../internal/bastion/pool.go#L93) 的 SSH 握手、认证、Session 与 Shell 初始化缺少完整超时证明。用可控模拟端验证超时、取消、脏连接销毁及资源释放。
- [ ] **02-4 / P1 / 待验证**：复核 1+8 队列、排队取消、跨设备隔离、singleflight 独立取消、缓存到期、换凭据失效、空闲回收和优雅停止。验证上游异常不击穿全局熔断。

### [Spec04：WebSSH](spec/v1/P2_spec_04_webssh_terminal_and_cast_audit.md)

- [ ] **04-1 / P2 / 交付缺口**：[设备资产列表](../../web/src/pages/DeviceAssets.tsx#L132) 未见直接终端入口；已有拓扑及堡垒机入口。补资产页与复用终端抽屉的浏览器联测。
- [ ] **04-2 / P1 / 代码差异**：[活动计时](../../internal/api/handlers/webssh.go#L430) 在识别帧类型之前刷新，resize 或空帧可能延长会话。验证仅有效输入续期及 15 分钟空闲回收。
- [ ] **04-3 / P1 / 待验证**：[Origin 判断](../../internal/api/handlers/webssh.go#L543) 与可配置来源要求需对齐。补 Ticket 并发核销、过期、目标绑定、代理来源、浏览器断开、并发上限及异常退出时 VTY、录像、名额释放验证。

### [Spec04b：自动同步凭据](spec/v1/P2_spec_04b_fullsync_device_credential_sync.md)

- [ ] **04b-1 / P1 / 代码差异**：[控制器字段提取](../../internal/connector/controller/transform.go#L601) 对 secret 复用 TrimSpace，可能改变合法密码。验证带首尾空格的原值经采集、加密、解密后完全一致，区分标识和密钥格式。
- [ ] **04b-2 / P2 / 边界风险**：[自动名称生成](../../internal/service/sync_service.go#L636) 与 [64 字符字段](../../internal/repository/migrations/000022_device_ext_and_ssh_creds.up.sql#L5) 存在长度冲突。补长名称、多字节字符、稳定去重与冲突测试。
- [ ] **04b-3 / P1 / 待验证**：确认自动绑定与人工绑定在密码轮换、人工解绑、并发手改、双源融合、重复同步、密钥不可用时的行为。验证凭据同步失败不破坏已发布图。

### [Spec04c：命令摘要与录像治理](spec/v1/P2_spec_04c_webssh_cmd_parser_and_cast_storage.md)

- [ ] **04c-1 / P0 / 代码差异**：Spec 与提取器约定 16KB，但[仓储](../../internal/repository/bastion_audit_repo.go#L68) 截至 1024 字节，[数据库](../../internal/repository/migrations/000023_ssh_exec_audits.up.sql#L11) 为 VARCHAR(1024)。长会话后续命令可能丢失。明确字节/字符口径、截断标识及 AI 单命令与 WebSSH 摘要的不同限制。
  - 验收：覆盖 512B、1024B、1025B、4KB、8KB、16KB、超限及混合 UTF-8，贯通提取器、Handler、PG/内存仓储、查询 API。若扩列，须协调新迁移号，不改已部署历史迁移，不抢占后续规划号。
- [ ] **04c-2 / P1 / 待验证**：[配额清理](../../internal/bastion/cast_recorder.go#L361) 纳入 `.cast`，未见明确活动文件排除。验证活跃、压缩中、已完成、压缩失败、残留文件的处理，以及并发清理、下载与磁盘满。
- [ ] **04c-3 / P1 / 待验证**：[密码屏蔽状态](../../internal/bastion/cmd_extractor.go#L135) 在终端编辑后需专项验证。用合成标记覆盖分帧、取消重输、回显关闭、ANSI、多语言提示和异常断开，检查摘要、日志及录像不泄漏敏感输入。

## 3. Spec16 与联合回归

### [Spec16：手工 CMDB](spec/v3/P2_spec_16_manual_cmdb_device_and_batch_import.md)

- [ ] **16-1 / P2 / 待验证**：[导入服务](../../internal/service/cmdb_import_service.go#L140) 区分整批格式错误与可定位行错。验证缺表头、未知字段、类型错误、多行非法值的提示和整批拒绝；以[已确认契约](../../specs/011-p2-spec16-manual-cmdb/contracts/cmdb.md)为准。
- [ ] **16-2 / P1 / 待验证**：[跨存储补偿](../../internal/service/cmdb_device.go#L255) 在台账写入和补偿同时失败时存在不一致风险。验证故障可见、错误上报和恢复处理。`ReplaceGraph` 属于已确认设计，不回退到清库重建。

### 跨 Spec 验收清单

- [ ] 05/06/07/16：控制器采集 → CMDB 融合 → 原子发布 → 查询与影响分析 → 快照差异与恢复 → Batfish → 重启复核。双驱动分别验证。
- [ ] 01/02/04/04b/16：自动绑定 → AI 查询 → 人工改绑 → 再同步 → WebSSH → 审计 → 删除或解绑。检查身份、权限、隔离和脱敏。
- [ ] 04/04c：换票 → 终端 → 会话关闭 → 摘要落库 → 压缩 → 下载回放 → 配额清理。核对最终持久化内容。
- [ ] 故障注入：数据库、控制器、SSH、磁盘、超时、进程重启；检查失败语义、旧数据保护和资源回收。
- [ ] 文档同步：`CLAUDE.md`、`AGENTS.md` 的规划与已实现能力分开标注；Spec10/17 的旧发布示例与 [Spec16 当前原子发布](../../internal/service/sync_cmdb.go#L172) 对齐。

## 4. 收敛与关闭标准

建议按图与快照（05/06）、SSH 控制（02）、WebSSH 审计（04/04c）、凭据（01/04b）、分析（07）、联合回归（含 16）分别处理。每项关闭时补上决策依据、失败用例、修复版本和通过证据。已有测试优先复用；核心增改覆盖率至少 80%，原 Spec 更高门槛优先；分别记录 race、非 race 性能、集成、浏览器 E2E 和未执行项。此清单不代表已执行修复或已通过验收。
