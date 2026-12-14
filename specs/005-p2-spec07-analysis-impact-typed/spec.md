# Feature Specification: 图引擎去 Cypher 收尾 — AnalysisService 与 ImpactEngine 强类型重构及无 Neo4j 启动验收

**Feature Branch**: `005-p2-spec07-analysis-impact-typed`  
**Created**: 2026-12-14  
**Status**: Draft  
**Source PR Spec**: [P2_spec_07_migrate_analysis_and_impact_engine.md](../../changelog/v5/spec/v1/P2_spec_07_migrate_analysis_and_impact_engine.md) (`V1-2C`)  
**Prerequisites**: `P2_spec_05` (`V1-2A`, merged on `main`) & `P2_spec_06` (`V1-2B`, merged on `main`)

---

## User Scenarios & Testing *(mandatory)*

### User Story 1 - 拓扑分页查询完全基于强类型 GraphDB 接口运行 (Priority: P1)

作为运维人员或外部 Agent，我希望在默认 `graph.driver=pg_memory`（不启动 Neo4j）及兼容的 `graph.driver=neo4j` 模式下调用拓扑查询（`GET /api/v1/topology`、MCP `query_topology`、`AnalysisService.QueryTopologyPaged`）时，能够按 `uri` 升序精确获取页内节点，且每个节点都完整携带 `uri`、`_labels` 以及去重后的出向关系属性（单目标为字符串、多目标为字符串数组），同时保持节点级分页不被边展开截断。

**Why this priority**: `AnalysisService.QueryTopologyPaged` 是前端拓扑页与 MCP 工具查询节点的主入口，是全仓仅存的 2 处业务层 Cypher 之一，必须先清零以解除对 Neo4j Cypher 的依赖。

**Independent Test**: 使用无 DB 依赖的内存模式 `PGMemoryGraph` 构造多节点多出边图，调用 `QueryTopologyPaged` 验证分页偏移、截断、排序、`uri`/`_labels` 注入、单/多目标出边聚合以及非法 Label 防护。

**Acceptance Scenarios**:

1. **Given** `PGMemoryGraph` 中存在 4 个 `Device` 节点（按 URI 升序）且节点具备单条与多条出向关系（含重复目标边），**When** 调用 `QueryTopologyPaged(ctx, "default", "Device", 2, 1)`，**Then** 精确返回第 2~3 个节点（按 URI 升序），`Count == 2`，每个节点 `map` 中均包含 `uri` 与 `_labels`，单目标出边为 `string`、多目标出边为去重后的 `[]string`。
2. **Given** 返回的节点属性 map 被调用方修改，**When** 再次从 `PGMemoryGraph` 查询同一节点，**Then** `PGMemoryGraph` 内部节点属性未被污染（调用前已浅拷贝 `maps.Clone`）。
3. **Given** 调用方传入非法标签（如 `"Device; DETACH DELETE n"`、`"Dev-ice"`），**When** 调用 `QueryTopologyPaged`，**Then** 立即返回 `invalid entity label` 错误而不访问图数据库。
4. **Given** `label == ""`、`limit <= 0` 或 `offset < 0`，**When** 调用 `QueryTopologyPaged`，**Then** 自动归一化为 `label="Device"`、`limit=100`、`offset=0`。

---

### User Story 2 - 爆炸半径与影响面分析单次拉图纯内存计算 (Priority: P1)

作为网络运维工程师或 AI 排障代理，我希望在停止 Neo4j 容器、使用 `PGMemoryGraph`（含 PG17 JSONB 反序列化后整数变 `float64`、数组变 `[]any` 的真实属性形态）时，调用爆炸半径分析（`GET /api/v1/topology/blast-radius`、MCP `evaluate_blast_radius`、`ImpactEngine.AnalyzeWithDB`）仍能输出与旧版完全等价的物理层、协议层、隧道/VPN、网络切片主备冗余（中断 vs 降级）、SPOF 单点风险、风险分值、风险等级与应急处置建议，且 1,000 节点规模分析耗时 `< 10ms`。

**Why this priority**: `ImpactEngine` 曾包含全仓最多的 10 处 `e.gdb.Query` / 12 处 `MATCH` 查询（在 BFS 循环内存在 N+1 RPC 瓶颈），将其改造为单次 `GetFullGraph` + Go 内存图遍历后，可一次性消除全仓最后一片业务 Cypher 并实现百倍级性能跃升。

**Independent Test**: 使用内存模式 `PGMemoryGraph` 构造覆盖 `Device`/`Interface`/`Link`/`ISIS`/`BGP`/`Tunnel`/`SegmentList`/`VPN`/`Network_Slice` 的全层拓扑（包含 `float64` `path_count` 与 `[]any` `hops`），直接执行 `ImpactEngine.AnalyzeWithDB` 校验所有分层结果、SPOF 风险、错误语义及 1,000 节点 `< 10ms` 性能基准。

**Acceptance Scenarios**:

1. **Given** `PGMemoryGraph` 中包含物理层（`Device`/`Interface`/`Link` + 直接关系与属性桥接）、协议层（`ISIS`/`BGP`）、传输与业务层（`Tunnel`/`SegmentList`/`VPN`/`Network_Slice`，其中 `SegmentList.hops` 为 `[]any`，`Network_Slice.path_count` 为 `float64(2)` 或 `has_protection: false`），**When** 调用 `AnalyzeWithDB(ctx, "default", "device:Core-R01", 3)`，**Then** 正确识别各层受影响节点与关系，准确区分 `InterruptedSlices`（硬中断）与 `DegradedSlices`（保护倒换/多路径降级），并计算正确的 `RiskScore`、`BlastRadiusLevel`、`Summary` 与 `SuggestedActions`。
2. **Given** 某受波及邻居设备在移除故障源连接后剩余有效上行 `CONNECTS_TO` 关系或 `Link` 数 `<= 1`，**When** 执行 `AnalyzeWithDB`，**Then** 在 `SPOFRisks` 中准确输出该设备的单点故障预警。
3. **Given** 目标 `nodeURI` 在指定逻辑 DB 中不存在，**When** 执行 `AnalyzeWithDB`，**Then** 返回包裹 `engine.ErrNodeNotFound` 的错误（保持 API 层映射 `404` / `404001` 不变）。
4. **Given** `PGMemoryGraph` 中存在 1,000 个节点的拓扑图，**When** 执行一次 `AnalyzeWithDB`，**Then** 单次执行耗时 `< 10ms`。
5. **Given** `Network_Slice` 实体未定义但存在受影响 `Tunnel`，**When** 执行 `AnalyzeWithDB`，**Then** 自动回退将受影响 `Tunnel` 按 `path_count > 1`（兼容 `int`/`int64`/`float64`）或名称含 `path1`/`backup` 归类为 `DegradedSlices` 或 `InterruptedSlices`（Label `"Tunnel_Service"`）。

---

### User Story 3 - 默认无 Neo4j 容器编排与全仓零业务 Cypher 门禁 (Priority: P2)

作为平台部署与研发人员，我希望 `deploy/docker-compose.yml` 默认仅启动 PostgreSQL 17 即可运行 `app`（`GRAPH_DRIVER=pg_memory`），Neo4j 退居可选 `profiles: ["neo4j"]`，同时整个业务代码仓库（`internal/` 排除 `internal/graph/neo4j.go` 与 `*_test.go`）不再存在任何原始 `MATCH ` 或 `.Query(` 调用，且相关文档同步更新。

**Why this priority**: 这是 Wave 1（`spec_05` → `spec_06` → `spec_07`）去 Neo4j 里程碑的收尾验收标准，为后续 Wave 2~5 奠定轻量化 PG17-only 底座。

**Independent Test**: 检查 `deploy/docker-compose.yml` 配置与静态门禁命令 `grep -rnE 'MATCH[[:space:]]|gdb\.Query\(|\.graph\.Query\(' internal/ --exclude='*_test.go'` 的输出。

**Acceptance Scenarios**:

1. **Given** `deploy/docker-compose.yml`，**When** 执行常规启动（不启用 `--profile neo4j`），**Then** `neo4j` 服务不启动，`app` 不依赖 `neo4j`，且环境变量注入 `GRAPH_DRIVER: "pg_memory"`。
2. **Given** 全仓 `internal/` 目录的非测试源码，**When** 运行静态 Cypher 扫描命令，**Then** 仅 `internal/graph/neo4j.go` 命中，业务层命中数为 0。
3. **Given** 项目文档 `AGENTS.md`、`CLAUDE.md` 与 `changelog/v5/spec/README.md`，**When** 检查部署说明与看板状态，**Then** `AGENTS.md` 与 `CLAUDE.md` 保持逐字节一致并注明本地开发默认仅需 PG17 无需 Neo4j，`V1-2C` 状态更新为 `[x]`。

---

### Edge Cases

- `ImpactEngine.AnalyzeWithDB`：
  - `ctx` 已取消 → 立即返回 `ctx.Err()`。
  - `nodeURI` 为空或纯空白 → 返回 `engine: node URI must not be empty`。
  - `e.gdb == nil` → 返回 `engine: graph db not configured`。
  - `dbName == ""` → 默认 `"default"`；`depth <= 0` → 默认 `3`；`depth > 5` → 截断为 `5`。
  - `GetFullGraph` 返回错误 → 包装并返回错误（不静默吞掉）。
  - 节点 `Labels` 为空 → 降级为 `"Node"`；多标签（如 `["Resource", "Device"]`）取最具体标签 `MostSpecificLabel()`（最后一个元素）。
  - 源节点与自身相连或无出边/入边、或 Link 指向未知/缺省 Device → 不产生死循环、不崩溃，仍保留旧版 `peerURI = "device:" + peerID` 兼容行为。
  - `SegmentList.hops` 含非字符串元素（如数字或嵌套结构）→ 安全格式化/跳过，不 panic；兼容 `[]string` 与 `[]any`。
  - `path_count` 为 `int`、`int64`、`float64`、`nil` 或非数字 → 统一通过 `propInt` 安全提取，不 panic。
- `AnalysisService.QueryTopologyPaged`：
  - `node.Props == nil` → 初始化空 `map[string]any` 后再写入 `uri`、`_labels` 及出边属性。
  - `s.graph.ListNodes` 返回错误 → 返回 `fmt.Errorf("query topology: %w", err)`，保持旧错误包装语义。
  - `s.graph.GetNeighbors` 返回错误 → 返回 `fmt.Errorf("query topology neighbors for %s: %w", node.URI, err)`，不静默吞错。
  - 出边存在同一 `(relType, peer.URI)` 重复边 → 按首次出现顺序去重。
  - 指定非 `"default"` 快照且注入了 `snapMgr` → 保持先 `EnsureLoaded` 再 `RLock()` 查询的并发锁顺序。

---

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: `AnalysisService.QueryTopologyPaged` MUST 保持既有方法签名与参数归一化规则（`dbName` 默认 `"default"`、`label` 默认 `"Device"`、`isValidLabel` 校验、`limit <= 0 -> 100`、`offset < 0 -> 0`、`EnsureLoaded` 与 `RLock` 锁保护），且 MUST 移除全部 Cypher 拼接与 `s.graph.Query` 调用。
- **FR-002**: `AnalysisService.QueryTopologyPaged` MUST 调用 `s.graph.ListNodes(ctx, dbName, label, offset, limit)` 实现按 URI 升序的节点级分页；对每个返回节点 MUST 浅拷贝 `Props`（`maps.Clone`，nil 时新建），显式设置 `props["uri"] = node.URI` 与 `props["_labels"] = node.Labels`，并调用 `s.graph.GetNeighbors(ctx, dbName, node.URI, nil, graph.DirectionOut)` 按 `relType` 去重聚合出向目标 URI（1 个目标赋 `string`，多个目标赋 `[]string`）。
- **FR-003**: `ImpactEngine.AnalyzeWithDB` MUST 保持既有方法签名、`ImpactResult` JSON 结构及所有输入/错误校验语义，且 MUST 在入口仅调用 1 次 `e.gdb.GetFullGraph(ctx, dbName)`，并在 Go 内存中构建临时索引完成全部后续分析，移除全部 10 处 `e.gdb.Query` / 12 处 `MATCH` 语句。
- **FR-004**: 内存图索引与分析算法 MUST 完整覆盖原有 5 步行为语义：
  1. 源节点查找（不存在返回 `%w` 包装的 `ErrNodeNotFound`）；
  2. 1~`depth` 跳无向图边 BFS（同时沿 `outRels` + `inRels`）并与 `Interface.device_serial`/`iface:<id>` 前缀和 `Link.(source_node, dest_node)` 拓扑桥接 BFS 合并去重；
  3. `Tunnel`（匹配 `src_device`/`dst_device`/`tunnel_id`/`name`）与 `SegmentList`（匹配 `hops` → `SEGMENT_LIST_OF` → `Tunnel`）经 `TUNNEL_FOR` 穿透至 `VPN`；
  4. `Network_Slice`（按 `sliceURI` 或 `vpn_id` 关联）及无切片时的 `Tunnel_Service` 回退冗余评估（`has_protection == true` / `path_count > 1` / `name` 含 `path1`|`backup`）；
  5. `SPOFRisks` 评估（优先检查无向 `CONNECTS_TO` 邻接设备剩余边数 `>0 && <=1`，否则按 `Link` 总数减去与源节点直连失败链路数判定 `total > 0 && remaining <= 1`）。
- **FR-005**: `ImpactEngine` MUST 提供并应用 `propInt`（兼容 `int`/`int64`/`float64`）与 `propStringSlice`（兼容 `[]string`/`[]any`），防止 PG17 JSONB 反序列化类型漂移导致冗余误判或切片穿透失效。
- **FR-006**: `deploy/docker-compose.yml` MUST 将 `neo4j` 移入 `profiles: ["neo4j"]`，从 `app.depends_on` 移除 `neo4j`，并在 `app.environment` 中注入 `GRAPH_DRIVER: "pg_memory"`。
- **FR-007**: `internal/service/analysis_service_test.go` 与 `internal/engine/engine_test.go` MUST 使用内存模式 `PGMemoryGraph` 覆盖分页排序、属性注入、全层影响面扩散、JSONB `float64`/`[]any` 回归、SPOF 判定、`ErrNodeNotFound` 与 1,000 节点 `< 10ms` 性能测试。
- **FR-008**: 文档同步 MUST 更新 `AGENTS.md` 与 `CLAUDE.md`（保持逐字节一致）明确本地开发默认仅依赖 PostgreSQL 17 无需启动 Neo4j，并在 `changelog/v5/spec/README.md` 将 `V1-2C` 勾选为 `[x]`。
- **FR-009**: 严禁引入任何新第三方依赖（尤其严禁 GPL/AGPL 协议代码），且不修改 `internal/api/` 路由契约或 `internal/mcp/` 工具签名。

### Key Entities *(include if feature involves data)*

- **`impactGraphIndex`（`internal/engine` 包内临时只读索引）**: 单次 `AnalyzeWithDB` 调用期间从 `assembler.GraphModel` 构建的无状态内存索引，包含：
  - `nodeByURI map[string]assembler.Node`
  - `outRels map[string][]assembler.Relation` / `inRels map[string][]assembler.Relation`
  - `interfaces []assembler.Node`（或按 `device_serial` 索引 + 全量前缀匹配辅助）
  - `links []assembler.Node` 及 `linksByEndpoint map[string][]assembler.Node`
  - `devicesByAlias map[string]assembler.Node`（`serial_number`/`hostname`/`name`/`uri` 映射）
  - `tunnels []assembler.Node`、`segLists []assembler.Node`、`slices []assembler.Node`
- **`TopologyResult`（既有导出模型，无变更）**: `Nodes []map[string]any`、`Count int`。
- **`ImpactResult`（既有导出模型，无变更）**: 物理/协议/业务影响面、SPOF、风险评分、处置建议及扁平节点/关系列表。

---

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001（零业务 Cypher 静态门禁）**: `grep -rnE 'MATCH[[:space:]]|gdb\.Query\(|\.graph\.Query\(' internal/ --exclude='*_test.go'` 仅命中 `internal/graph/neo4j.go`。
- **SC-002（全仓测试与竞态安全）**: 所有非 `webfs` Go 包通过 `go vet`、`go build` 与 `go test -race`（记录因冷克隆缺 `internal/webfs/dist` 的环境边界）。
- **SC-003（覆盖率达标）**: `internal/engine` 与 `internal/service` 新增/修改代码覆盖率 ≥ 80%，且两包总体覆盖率均不低于改造前基线（`internal/engine` ≥ 64.6%、`internal/service` ≥ 25.6%）。
- **SC-004（性能达标）**: `ImpactEngine.AnalyzeWithDB` 在 1,000 节点拓扑图上单次耗时 `< 10ms`。
- **SC-005（静态代码质量与合规）**: `golangci-lint run --new-from-rev=main --timeout=5m` 零新增告警；`gofmt -l .` 无输出；`git diff go.mod go.sum` 为空；`diff -q AGENTS.md CLAUDE.md` 无差异。
