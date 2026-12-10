# spec 07 | 图引擎去 Cypher 收尾 — AnalysisService 与 ImpactEngine 强类型重构及无 Neo4j 启动验收

- **状态**：`冻结待实施`
- **篇号顺序**：07（预估工时：`1.0 人天`）
- **对应 PR**：`V1-2C`（见 `changelog/v5/spec/README.md` §2.1）
- **上位契约**：`设计文档/网络运维基础平台/01_PG17与Go内存图替换Neo4j及四层VPN网业关联详细设计.md` §1.1；`P2_PRD` §3.2
- **前置依赖**：`P2_spec_05_graphdb_typed_interface_and_pg_store`（`V1-2A`）
- **下游消费者**：`P2_spec_10`、`P2_spec_16`、`P2_spec_17`

## 1. 背景与范围

经全仓审计，`NetworkDigitalTwinPlatform main` 分支除 `spec_06` 处理的 `snapshot/manager.go` 与 `batfish_export.go`/`batfish_topology.go` 外，剩余所有直接拼接 Cypher 字符串的业务逻辑仅存在于 **`internal/service/analysis_service.go`**（`QueryTopologyPaged`）和 **`internal/engine/impact.go`**（`queryNodeInfo`、`traverseTopologyBFS`、`traverseTransportAndServices`、`evaluateSliceRedundancy`、`evaluateSPOFRisks` 共 10 处 `e.gdb.Query` / 12 处 `MATCH` 查询，含 `impact.go:276` 的 `MATCH path = (`）。

本篇将上述 2 个文件彻底改造为调用 `GraphDB` 强类型接口（`GetNodeByURI`、`ListNodes`、`GetNeighbors`、`GetFullGraph`）在 Go 内存中完成节点分页、多跳 BFS、跨层隧道穿透、切片主备冗余评估及 SPOF 单点风险检测，达成 **“彻底停掉 Neo4j 容器后 P2 全功能 100% 正常启动与运行”** 的 Step 2 终极里程碑。

本篇**不包含**四层 VPN 接入网 (`VPN_AC`) 与客户业务 (`BizService`) 本体引入（留给 `spec_10` 与 `spec_11`）。

## 2. 本篇交付物表

| # | 交付物 | 落位（基于 `NetworkDigitalTwinPlatform main` 真实目录） | 类型 |
|---|---|---|---|
| 1 | `AnalysisService.QueryTopologyPaged` 去 Cypher 改造 | `internal/service/analysis_service.go` | 修改 |
| 2 | `ImpactEngine` 10 处 Cypher 查询替换为 Go 内存图遍历算法（兼容 JSONB `float64`/`[]any`） | `internal/engine/impact.go` | 修改 |
| 3 | `deploy/docker-compose.yml` 将 Neo4j 移入 `profiles: ["neo4j"]` 可选组、移除 `app.depends_on.neo4j` 并注入 `GRAPH_DRIVER: pg_memory` | `deploy/docker-compose.yml` | 修改 |
| 4 | 无 Neo4j 环境下 `AnalysisService` 与 `ImpactEngine` 等价性单测（更新既有 `engine_test.go` 与 `analysis_service_test.go`） | `internal/service/analysis_service_test.go` + `internal/engine/engine_test.go` | 修改 |

## 3. 数据库设计

本篇无新增或修改数据表（完全复用 `spec_05` 创建的 `graph_nodes` / `graph_relations` 及 `PGMemoryGraph` 内存图）。

## 4. 冻结契约

### 4.1 导出符号（Go 接口与核心方法签名）
- 严格保持 `service.AnalysisService` 既有对外方法签名零破坏：
  - `QueryTopology(ctx context.Context, label string, limit int) (*TopologyResult, error)`
  - `QueryTopologyWithSnapshot(ctx context.Context, snapshotName, label string, limit int) (*TopologyResult, error)`
  - `QueryTopologyPaged(ctx context.Context, snapshotName, label string, limit, offset int) (*TopologyResult, error)`
  - `EvaluateBlastRadius(ctx context.Context, snapshotName, nodeURI string, depth int) (*engine.ImpactResult, error)`
- 严格保持 `engine.ImpactEngine` 与 `ImpactResult` JSON 输出结构 100% 向后兼容：
  - `Analyze(ctx context.Context, nodeURI string, depth int) (*ImpactResult, error)`
  - `AnalyzeWithDB(ctx context.Context, dbName, nodeURI string, depth int) (*ImpactResult, error)`

### 4.2 路由契约与 MCP 工具契约
- 既有路由 `GET /api/v1/topology`、`GET /api/v1/topology/blast-radius` 与既有 MCP 工具 `query_topology`、`evaluate_blast_radius` 的入参和出参 JSON 结构保持 100% 兼容，仅底层驱动由 Neo4j Cypher 切换为 `PGMemoryGraph`（且切回 `graph.driver=neo4j` 时亦通过强类型方法无缝运行）。

### 4.3 错误语义
- 节点不存在仍返回 `engine.ErrNodeNotFound`（`TopologyHandler.EvaluateBlastRadius` 严格沿用既有 `response.CodeNotFound (404001)`，确保前端零破坏兼容）；
- 非法 Label 校验继续保留 `isValidLabel(label)` 校验，返回 `400` 参数错误。

### 4.4 SQL 契约
- 本篇不直接编写 SQL，全部通过 `graph.GraphDB` 强类型方法执行（`PGMemoryGraph` 内存命中，零 SQL I/O）。

## 5. 行为语义

- **`AnalysisService.QueryTopologyPaged` 节点级精确分页**：
  1. 调用 `s.graph.ListNodes(ctx, dbName, label, offset, limit)` 获取按 `uri` 升序排序的精确页内节点切片（彻底保持原有的节点级分页行为，避免边展开截断节点）；
  2. 对页内每个节点必须先浅拷贝 `props := maps.Clone(node.Props)`（禁止直接修改 `PGMemoryGraph` 内部 map），显式注入 `props["uri"] = node.URI` 与 `props["_labels"] = node.Labels`（`PGMemoryGraph` 的 `Node.Props` 不自带 `"uri"`），再调用 `s.graph.GetNeighbors(ctx, dbName, node.URI, nil, graph.DirectionOut)` 将出向边按 `relType` 去重聚合并注入属性（单目标赋 `string`、多目标赋 `[]string`）；
- **`ImpactEngine.AnalyzeWithDB` 单次快照拉取 + 纯内存图计算（含 JSONB 类型兼容防偏骨架）**：
  1. 在函数入口调用 1 次 `fullGraph, err := e.gdb.GetFullGraph(ctx, dbName)`，在本地构建临时索引（`nodeByURI`、`outRels`、`inRels`、`ifacesByDevice`、`linksByDevice`、`tunnels`、`segLists`、`slices`），彻底消除原版 BFS 循环内嵌套上百次 Cypher RPC 的 N+1 性能瓶颈；
  2. `queryNodeInfo` 直接查 `nodeByURI[nodeURI]`，不存在则返回 `ErrNodeNotFound`；
  3. `traverseTopologyBFS`（对应旧版无向 `-[*1..depth]-`）与 `evaluateSPOFRisks`（对应旧版无向 `CONNECTS_TO`）均须同时沿 `outRels` + `inRels` 双向遍历，并与基于 `Interface.device_serial` / `Link.(source_node, dest_node)` 的拓扑桥接 BFS 合并去重；
  4. `traverseTransportAndServices` 与 `evaluateSliceRedundancy` 必须兼容 PG17 JSONB 反序列化类型漂移（`path_count` 同时支持 `int`/`int64`/`float64`；`SegmentList.hops` 同时支持 `[]string`/`[]any`）：

```go
func propInt(props map[string]any, key string) (int, bool) {
    switch v := props[key].(type) {
    case int:     return v, true
    case int64:   return int(v), true
    case float64: return int(v), true
    default:      return 0, false
    }
}
func propStringSlice(props map[string]any, key string) []string {
    switch v := props[key].(type) {
    case []string: return v
    case []any:
        out := make([]string, 0, len(v))
        for _, it := range v { if s, ok := it.(string); ok { out = append(out, s) } }
        return out
    default: return nil
    }
}
```
  5. `evaluateSliceRedundancy` 与 `evaluateSPOFRisks` 均在内存索引上直接 O(N) 判定主备冗余与单挂风险，万节点规模单次爆炸半径评估耗时目标 `< 10ms`；
- **全仓 Cypher 清零约束**：除 `internal/graph/neo4j.go` 驱动内部外，业务代码禁止出现任何 `MATCH ` 或 `.Query(` 调用。

## 6. 任务清单（TDD 粒度）

- [ ] T1: 编写 `internal/service/analysis_service_test.go`，使用内存模式 `PGMemoryGraph` 构造多节点/多边拓扑，覆盖 `QueryTopologyPaged` 排序、分页与出边属性注入断言
- [ ] T2: 重构 `internal/service/analysis_service.go`，移除 Cypher 拼接并改用 `ListNodes` + `GetNeighbors`
- [ ] T3: 重写/补充 `internal/engine/engine_test.go`，使用内存模式 `PGMemoryGraph` 构造包含 `Device`/`Interface`/`Link`/`Tunnel`/`SegmentList`/`VPN`/`Network_Slice` 的全层测试图（含 `float64` `path_count` 与 `[]any` `hops` 回归用例），覆盖正常影响面、主备降级 vs 中断判定、SPOF 预警及 `ErrNodeNotFound`
- [ ] T4: 重构 `internal/engine/impact.go`，用单次 `GetFullGraph` + 纯内存索引替换全部 10 处 Cypher 查询
- [ ] T5: 更新 `deploy/docker-compose.yml`（Neo4j 放入 `profiles: ["neo4j"]`，移除 `app.depends_on.neo4j` 并配置 `GRAPH_DRIVER: pg_memory`），在未启动 Neo4j 容器的环境下执行完整端到端启动与回归测试

## 7. 文档同步

- [ ] `AGENTS.md` & `CLAUDE.md`：更新“本地开发默认仅依赖 PostgreSQL 17，无需启动 Neo4j”的部署说明
- [ ] `changelog/v5/spec/README.md`：将 `V1-2C` 状态由 `[ ]` 更新为 `[x]`

## 8. 测试清单

| 测试点 | 落位 | 关键断言 |
|---|---|---|
| `QueryTopologyPaged` 节点级分页与多边属性注入 | `internal/service/analysis_service_test.go` | `offset=1, limit=2` 精确返回按 URI 排序的 2 个节点；包含 `uri` 与 `_labels`；单边为 string、多边为 `[]string` |
| `ImpactEngine` 物理+协议+隧道+VPN+切片全层扩散 | `internal/engine/engine_test.go` | `RiskScore`、`BlastRadiusLevel`、`InterruptedSlices`、`DegradedSlices` 与旧版输出完全一致；兼容 JSONB `float64`/`[]any` |
| `ImpactEngine` SPOF 单点故障判定 | `internal/engine/engine_test.go` | 邻居失去主链后仅剩 `<=1` 条链路时准确输出 `SPOFRisks` 告警 |
| `ImpactEngine` 性能基准测试（1000 节点图） | `internal/engine/engine_test.go` | `AnalyzeWithDB` 单次耗时 `< 10ms` |
| 全仓无 Neo4j 依赖静态门禁扫描 | CI / Shell 命令 | `grep -rnE 'MATCH[[:space:]]|gdb\.Query\(|\.graph\.Query\(' internal/ --exclude='*_test.go'` 仅命中 `internal/graph/neo4j.go` |

## 9. 验收门

- [ ] `go build ./... && go test -race ./...` 全绿
- [ ] `grep -rnE 'MATCH[[:space:]]|gdb\.Query\(|\.graph\.Query\(' internal/ --exclude='*_test.go'` 仅返回 `internal/graph/neo4j.go`
- [ ] 停止 Neo4j 容器后，`graph.driver=pg_memory` 模式启动 `cmd/server` 成功，`/health`、拓扑查询、快照 Diff、Batfish 导出、爆炸半径评估全链路返回 HTTP 200
- [ ] `golangci-lint run` 零新增告警
- [ ] §2 交付物逐项核对无遗漏，新增/修改代码单测覆盖率 `≥ 80%`
- [ ] 严禁引入任何 GPL / AGPL 协议代码或依赖

## 10. 可提交节点

- 建议 commit：`refactor(graph): eliminate Cypher in analysis_service and impact engine to complete Neo4j decoupling（spec 07，PR V1-2C）`
