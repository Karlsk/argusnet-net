# spec 11 | 四层网业关联查询 — VPN 正向全景拓扑、端口反向爆炸面秒查、MCP 工具与前端视角

- **状态**：`冻结待实施`
- **篇号顺序**：11（预估工时：`1.0 人天`）
- **对应 PR**：`V1-4B`（见 `changelog/v5/spec/README.md` §2.1）
- **上位契约**：`设计文档/网络运维基础平台/01_PG17与Go内存图替换Neo4j及四层VPN网业关联详细设计.md` §2.3；`P2_PRD` §3.4
- **前置依赖**：`P2_spec_10_vpn_ac_and_biz_service_ontology`（`V1-4A`）
- **下游消费者**：P4 `CortexOps` 业务影响面分析 Agent、P2 `IncidentDispatcher` 拓扑富化器

## 1. 背景与范围

在 `spec_10` 补齐 `VPN_AC` 与 `BizService` 本体与同步合入后，面向骨干网 SRE 排障与 P1/P4 AI Agent 诊断，最核心的两类高频查询是：
1. **正向全景查询（“看某个 VPN 经过哪些 PE/AC/骨干隧道，承载了哪些客户两站点业务”）**：用于客户报障后秒级定位整条四层链路；
2. **端口反向影响查询（“某台设备的某个端口光衰/闪断，会影响哪些 VRF、SRv6 隧道、VPN 与客户业务”）**：同时覆盖 **PE 客户接入侧 AC 口** 与 **骨干网 P/PE 100GE NNI 中继口** 两类端口。

本篇基于 `PGMemoryGraph` 实现毫秒级双向内存索引查询服务 `VPNImpactIndex`，暴露 REST API 与标准 MCP 工具 `query_vpn_and_customer_impact`，并新增前端 `VpnServiceExplorer.tsx` 视图及拓扑页节点/端口右键影响面抽屉。

本篇**不包含**实时遥测时序指标查询（留给 `spec_12`）。

## 2. 本篇交付物表

| # | 交付物 | 落位（基于 `NetworkDigitalTwinPlatform main` 真实目录） | 类型 |
|---|---|---|---|
| 1 | 双向网业关联内存索引与正反查引擎 | `internal/graph/vpn_index.go` | 新增 |
| 2 | VPN 正向拓扑与端口反向影响 REST Handler、错误码 `MM=07` 与路由注册 | `internal/api/handlers/vpn_impact.go` + `internal/api/response/response.go` + `internal/api/server.go` + `cmd/server/main.go` | 新增/修改 |
| 3 | MCP 工具 `query_vpn_and_customer_impact` 注册与前端工具目录同步（同步更新两端工具数单测） | `internal/mcp/tools.go` + `internal/mcp/registry.go` + `internal/mcp/mcp_test.go` + `internal/api/handlers/mcp.go` + `internal/api/handlers/mcp_test.go` | 修改 |
| 4 | 前端 VPN 网业关联浏览器、API 客户端、侧边栏导航与拓扑右键端口影响抽屉 | `web/src/pages/VpnServiceExplorer.tsx` + `web/src/api/vpn.ts` + `web/src/pages/Topology.tsx` + `web/src/App.tsx` + `web/src/components/Layout/AppLayout.tsx` | 新增/修改 |

## 3. 数据库设计

本篇无新增或修改数据表（完全基于 `PGMemoryGraph` 内存图计算）。

## 4. 冻结契约

### 4.1 导出符号（Go 接口与核心方法签名）
- `graph.NewVPNImpactQuery(gdb GraphDB) *VPNImpactQuery`
  - `QueryVPNTopology(ctx context.Context, dbName, vpnID string) (*VPNTopologyResult, error)`
    - 返回结构包含：`VPN` 详情、`AccessPoints []VPNACDetail`（所属 PE、VRF、AC 接口、VLAN、对端 CE/客户站点）、`Tunnels []TunnelPathDetail`（关联 SRv6/TE 隧道及 `SegmentList.hops` 展开后的物理路径节点/链路）、`BizServices []BizServiceSummary`（客户名、两站点 A/Z、SLA 等级）；
  - `QueryPortImpact(ctx context.Context, dbName, device, iface string) (*PortImpactResult, error)`
    - 返回结构包含：`PortRole`（`"PE_AC_PORT"` | `"CORE_NNI_TRUNK"` | `"HYBRID"` | `"UNUSED"`）、`DirectVPNACs []VPNACDetail`、`TransitTunnels []TunnelPathDetail`、`AffectedVPNs []VPNSummary`、`AffectedBizServices []BizServiceSummary`、`HighestSLALevel string`（`PLATINUM > GOLD > SILVER > NONE`）、`QueryDurationMs int64`。
- 哨兵错误冻结：`graph.ErrVPNNotFound`、`graph.ErrDeviceNotFound`（供 Handler 精准映射至 `404071`）；
- **快照懒加载 + `GraphLock` 读锁与设备名/子接口/`hops` 兼容防偏骨架**：

```go
// internal/api/handlers/vpn_impact.go（Handler 必须注入 snapMgr 与 graphLock）
dbName := cmp.Or(c.Query("snapshot"), "default")
if dbName != "default" && h.snapMgr != nil {
    if err := h.snapMgr.EnsureLoaded(ctx, dbName); err != nil { ... }
}
h.lock.RLock()
defer h.lock.RUnlock()

// internal/graph/vpn_index.go 关键兼容规则：
// 1. 设备定位：入参 device 可能是 hostname / serial_number / device:<serial>，须先在 Device 节点中反查出 device_serial，再拼 iface:<serial>_<normIf>
// 2. 子接口兜底：若精确 iface:<serial>_100GE1/0/1.100 未命中，剥离 .vlan 后缀回退匹配父物理口 iface:<serial>_100GE1/0/1
// 3. SegmentList.hops 真实格式为 "STRICT(NJ-P-01:link-123)"，且 PG JSONB 读回为 []any，须统一转 []string 后做 link_id 子串或节点匹配
```
- 前端页面路由冻结为 `/vpn-services`，在 `AppLayout.tsx` 侧边栏注册入口；`WithVPNImpactQuery(q)` 遵循条件注册约定（仅 `q != nil` 时注册 MCP 工具）。

### 4.2 路由契约与 MCP 工具契约
- `GET /api/v1/vpn/:vpn_id/topology`（可选 `?snapshot=default`）：正向查询 VPN 四层全景拓扑；
- `GET /api/v1/topology/port-impact?device=<hostname>&interface=<if_name>`（可选 `&snapshot=default`）：反向查询单端口影响面；
- **MCP 工具**：`query_vpn_and_customer_impact`（通过 `mcp.WithVPNImpactQuery(q)` 选项注入 `NewNetworkTwinServer`，与 `spec_02`/`spec_12` 并行零冲突）
  - Input：`mode`（`"vpn_forward"` | `"port_reverse"`）、`vpn_id`、`device`、`interface`、`snapshot`；
  - Output：直接返回结构化 `VPNTopologyResult` 或 `PortImpactResult` JSON。

### 4.3 错误语义
- 沿用 `internal/api/response` 6 位错误码（`MM=07 Graph/VPN`），冻结 Go 常量名：
  - `400071` (`CodeVPNImpactBadRequest`)：`port-impact` 缺少 `device` 或 `interface` 参数，或 MCP `mode` 非法
  - `404071` (`CodeVPNImpactNotFound`)：指定 `vpn_id` 在图中不存在，或指定 `device` 在图中不存在

### 4.4 SQL 契约
- 本篇不直接执行 SQL，全部通过 `GraphDB.GetFullGraph` / `GetNodeByURI` / `GetNeighbors` 在内存中 O(N) 计算。

## 5. 行为语义

- **正向查询逻辑（`QueryVPNTopology`）**：
  1. 定位节点 `vpn:<vpn_id>`（兼容传入带或不带 `vpn:` 前缀），不存在则返回 `ErrVPNNotFound`（`404071`）；
  2. 沿 `AC_BELONGS_TO` 入边收集全部 `VPN_AC` 节点，并关联其 `MOUNTED_ON` 目标 `Interface` 状态；
  3. 沿 `TUNNEL_FOR` 入边收集全部 `Tunnel`，并沿 `SEGMENT_LIST_OF` 入边收集每条隧道对应的 `SegmentList` 主备路径；
  4. 沿 `CARRIES_BIZ` 出边收集全部 `BizService`，按 `PLATINUM -> GOLD -> SILVER` 排序返回；
- **端口反向查询逻辑（`QueryPortImpact`）**：
  1. 兼容接口短名与全名归一化匹配（如 `100GE1/0/1`、`100GE 1/0/1`、`HundredGigE1/0/1` 忽略大小写空格归一）；
  2. **情况 A（PE 客户接入侧 AC 口）**：从 `iface:<device>_<iface>` 沿 `MOUNTED_ON` 入边找到所有 `VPN_AC`，再沿 `AC_BELONGS_TO -> VPN -> CARRIES_BIZ` 汇总受影响客户业务；
  3. **情况 B（骨干网 P/PE 中继 NNI 口）**：先通过该接口关联的 `Link` 找到对应的 `link_id` 与对端节点，再扫描所有 `SegmentList.hops`（匹配包含 `link_id` 或 `(device, iface)` 的路径），顺 `SEGMENT_LIST_OF -> Tunnel -> TUNNEL_FOR -> VPN -> CARRIES_BIZ` 汇总所有穿行隧道与客户两站点业务；
  4. 若某端口同时命中情况 A 与 B 则标记 `PortRole = "HYBRID"` 并去重合并全部受影响 `VPN` 与 `BizService`；
- **性能要求**：1000 节点 + 500 VPN + 2000 业务规模下，单次正/反查响应 `< 15ms`。

## 6. 任务清单（TDD 粒度）

- [ ] T1: 编写 `internal/graph/vpn_index_test.go`，构造覆盖 PE AC 口、骨干 100GE 中继口及混合口的完整四层内存图测试用例
- [ ] T2: 实现 `internal/graph/vpn_index.go` 正向与反向查询算法及接口名归一化工具函数
- [ ] T3: 实现 `internal/api/handlers/vpn_impact.go` 并挂载 `/api/v1/vpn/:vpn_id/topology` 与 `/api/v1/topology/port-impact` 路由
- [ ] T4: 在 `internal/mcp/tools.go`、`internal/mcp/registry.go` 与 `internal/api/handlers/mcp.go` 注册 `query_vpn_and_customer_impact` 工具并补充单测
- [ ] T5: 开发 `web/src/pages/VpnServiceExplorer.tsx` 并在 `Topology.tsx` 增加端口右键“查看影响业务”抽屉

## 7. 文档同步

- [ ] `AGENTS.md` & `CLAUDE.md`：更新 MCP 工具清单（新增 `query_vpn_and_customer_impact`）
- [ ] Swagger 注解更新
- [ ] `changelog/v5/spec/README.md`：`V1-4B` 勾选 `[x]`

## 8. 测试清单

| 测试点 | 落位 | 关键断言 |
|---|---|---|
| VPN 正向四层全景查询 | `internal/graph/vpn_index_test.go` | 返回完整 `AccessPoints`、`Tunnels`（含主备 `SegmentList`）与按 SLA 排序的 `BizServices` |
| PE AC 端口反向影响查询 | `internal/graph/vpn_index_test.go` | `PortRole == "PE_AC_PORT"`，精确命中挂载该接口的 VRF/VPN/客户两站点业务 |
| 骨干 100GE NNI 中继口反向影响查询 | `internal/graph/vpn_index_test.go` | `PortRole == "CORE_NNI_TRUNK"`，精确筛出穿行该链路的 SRv6 隧道、VPN 与客户列表且无误报 |
| MCP 工具 `query_vpn_and_customer_impact` 参数校验与调用 | `internal/mcp/mcp_test.go` | `vpn_forward` 与 `port_reverse` 均返回正确结构化 JSON；非法 mode 返回错误 |
| 缺失参数 (`400071`) 与不存在 VPN (`404071`) | `internal/api/handlers/vpn_impact_test.go` | HTTP 状态码与 `code` 严格对齐契约 |

## 9. 验收门

- [ ] `go build ./... && go test -race ./internal/graph/... ./internal/api/handlers/... ./internal/mcp/...` 全绿
- [ ] `cd web && npm run lint && npm run build` 前端校验与构建零报错
- [ ] `golangci-lint run` 零新增告警
- [ ] §2 交付物逐项核对无遗漏，新增核心代码单测覆盖率 `≥ 80%`
- [ ] 1000 节点规模基准测试下，单次端口反向查询耗时 `< 15ms`
- [ ] 严禁引入任何 GPL / AGPL 协议代码或依赖

## 10. 可提交节点

- 建议 commit：`feat(vpn): implement VPN forward topology, port reverse impact query and MCP tool（spec 11，PR V1-4B）`
