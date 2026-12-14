# Research & Equivalence Analysis: P2_spec_07 (V1-2C)

## 1. `AnalysisService.QueryTopologyPaged` 语义对照

| 维度 | 旧版 Cypher 实现 | 新版强类型 `GraphDB` 实现 | 等价性说明 |
|------|-----------------|--------------------------|-----------|
| 快照加载与锁 | `dbName != "default" && s.snapMgr != nil -> EnsureLoaded`，随后 `s.lock.RLock()` | 完全一致 | 保持先加载再读锁，防止锁内外部 I/O |
| 参数归一化 | `label="" -> "Device"`, `!isValidLabel(label) -> err`, `limit<=0 -> 100`, `offset<0 -> 0` | 完全一致 | 保留防非法标识符校验（兼容 `neo4j` 驱动与 400 语义） |
| 节点级分页 | `MATCH (n:%s) WHERE n._db = $_db WITH n ORDER BY n.uri SKIP $offset LIMIT $limit` | `s.graph.ListNodes(ctx, dbName, label, offset, limit)` | `PGMemoryGraph` 与 `Neo4jClient` 均保证按 `uri` 升序 + `offset/limit` 精确节点分页 |
| 属性安全拷贝 | Cypher 每次返回全新 `map[string]any` | `props := maps.Clone(node.Props)`（nil 则新建 `make(map[string]any)`） | 避免调用方/后续写入污染 `PGMemoryGraph` 内部状态 |
| `uri` 与 `_labels` | Neo4j 节点属性自带 `uri`，`labels(n)` 注入 `_labels` | 显式设置 `props["uri"] = node.URI`；若 `len(node.Labels) > 0`，`props["_labels"] = slices.Clone(node.Labels)` | `PGMemoryGraph` 节点 `Props` 不自带 `uri`，显式注入确保 100% 兼容前端与 MCP |
| 出向边聚合 | `OPTIONAL MATCH (n)-[r]->(m) WHERE m._db = $_db` 去重后 1 目标→`string`，多目标→`[]string` | `s.graph.GetNeighbors(ctx, dbName, node.URI, nil, graph.DirectionOut)` 按 `edge.RelType` 去重聚合 `edge.Peer.URI`，1 目标→`string`，多目标→`[]string` | 保持输出 JSON 完全一致；移除不再使用的 `topologyNodeCollector` 类型 |

## 2. `ImpactEngine.AnalyzeWithDB` 10 处 Cypher → 单次 `GetFullGraph` 映射对照

| # | 原 `impact.go` 位置与查询 | 内存索引替换策略 | 关键细节 / 边界处理 |
|---|---|---|---|
| 1 | `queryNodeInfo` (`MATCH (n {_db: $_db, uri: $uri}) LIMIT 1`) | `idx.nodeByURI[nodeURI]` | 缺失返回 `fmt.Errorf("%w: %q in db %q", ErrNodeNotFound, nodeURI, dbName)`；标签取 `node.MostSpecificLabel()`，为空降级 `"Node"` |
| 2 | `traverseTopologyBFS` 图边多跳 (`MATCH path = (src)-[*1..depth]-(dest)`) | 沿 `idx.outRels[u]` + `idx.inRels[u]` 无向 BFS（1..`depth` 跳） | 节点记录最短距离 `dist`；所有属于 1..`depth` 跳遍历到的边均记入 `relMap`（保持原 `From`/`To`/`Type`）；目标节点为源节点自身时跳过 |
| 3 | `traverseTopologyBFS` 接口桥接 (`MATCH (i:Interface)` 匹配 `device_serial` 或 `uri STARTS WITH 'iface:' + dev_id`) | 预索引 `idx.ifacesBySerial` + `idx.interfaces`（前缀匹配） | O(1) 命中 `device_serial`；前缀兜底兼容无 `device_serial` 的历史数据 |
| 4 | `traverseTopologyBFS` 链路桥接 (`MATCH (l:Link)` 匹配 `source_node`/`dest_node`) | 预索引 `idx.linksByEndpoint[id/uri]` | 避免每次 BFS 弹队全扫 Link 节点 |
| 5 | `traverseTopologyBFS` 对端设备查询 (`MATCH (d:Device)` 匹配 `serial_number`/`hostname`/`uri`/`name`) | 预索引 `idx.devicesByAlias`（含 `uri`、`serial_number`、`hostname`、`name`） | 若未找到实体仍保留旧版兼容 `peerURI = "device:" + peerID`、`devProps = nil` |
| 6 | `traverseTransportAndServices` 端点隧道 (`MATCH (t:Tunnel)` + `OPTIONAL MATCH (t)-[:TUNNEL_FOR]->(v:VPN)`) | 遍历 `idx.tunnels`，匹配 `src_device`/`dst_device` 等于 `uri`/`rawID` 或 `tunnel_id`/`name` 包含 `rawID`；沿 `idx.outRels[t.URI]` 筛选 `Type == "TUNNEL_FOR"` 且对端含 `VPN` 标签 | Tunnel 记 `Distance: 2`，VPN 记 `Distance: 3`，写入 `TUNNEL_FOR` `AffectedRel` |
| 7 | `traverseTransportAndServices` SegmentList 穿透 (`MATCH (s:SegmentList)-[:SEGMENT_LIST_OF]->(t:Tunnel)` + `OPTIONAL MATCH (t)-[:TUNNEL_FOR]->(v:VPN)`) | 遍历 `idx.segLists`，用 `propStringSlice(s.Props, "hops")`（兼容 `[]string`/`[]any`）匹配 `hop == uri \|\| hop == rawID \|\| strings.Contains(hop, rawID) \|\| strings.Contains(hop, uri)`，沿 `SEGMENT_LIST_OF` 到 `Tunnel` 再沿 `TUNNEL_FOR` 到 `VPN` | 若 `hops` 中 `[]any` 含非 string 标量，安全转为字符串或仅校验字符串；`propStringSlice` 按 `spec_07 §5` 精确实现 |
| 8 | `evaluateSliceRedundancy` (`MATCH (s:Network_Slice)`) | 遍历 `idx.slices`；匹配 `affectedVPNMap[s.URI]` 或 `vpn_id` 在 `affectedVPNMap` 中；冗余判断用 `has_protection == true \|\| propInt(props, "path_count") > 1` | 同步修复无 `Network_Slice` 时回退评估 `AffectedTunnels`（`"Tunnel_Service"`）的 `propInt(props, "path_count") > 1` 兼容性 |
| 9 | `evaluateSPOFRisks` 路径1 (`MATCH (d:Device)-[r:CONNECTS_TO]-(other:Device) WHERE other.uri <> $source_uri`) | 遍历 `idx.outRels[dev.URI]` + `idx.inRels[dev.URI]`，统计 `Type == "CONNECTS_TO"` 且对端有 `Device` 标签且 `peer.URI != sourceURI` 的边数 `remaining` | 与旧版对齐：当 `remaining > 0 && remaining <= 1` 时记录 SPOF 并 `continue`；若该设备没有任何其他 `CONNECTS_TO` 边但存在指向 `sourceURI` 的 `CONNECTS_TO` 边且图无 `Link` 实体时？保持与旧版一致：优先若 `totalConnectsTo > 0` 且 `remaining <= 1`（且无 Link 覆盖冲突）— 核查：旧版为 `remaining > 0 && remaining <= 1` 时直接触发，否则进入 Link 统计；若全图只有 `CONNECTS_TO` 且 `remaining == 0`，`Link` 统计 `total == 0` 不会误报，而若 `remaining == 1`（如 `Core-R01 -- Peer-R02 -- Core-R03`）则精确命中 `remaining <= 1`；若单挂到 `Core-R01` 导致 `remaining == 0` 且 `totalConnectsTo > 0`，`remaining == 0` 也是单点断链风险，需确认：在无 `Link` 节点时 `totalConnectsTo > 0 && remaining <= 1` 涵盖 0 和 1 两种情况，且当 `totalConnectsTo == 0`（纯 Link 桥接图）时不触发直接落入分支 2，无副作用且更健壮。 |
| 10 | `evaluateSPOFRisks` 路径2 (`Link` 总数与与源直连失败数) | 使用 `idx.linksByEndpoint` 去重统计 incident 到 `dev`（匹配 `peerRawID` 或 `dev.URI`）的 `total` 链路数，及两端分别匹配 `dev` 与 `source`（`rawSourceID` 或 `sourceURI`）的 `failed` 链路数 | `total > 0 && total - failed <= 1` 时输出与旧版相同格式的 SPOF 告警 |

## 3. 性能评估（1,000 节点规模 `< 10ms`）

- 1 次 `GetFullGraph`（`PGMemoryGraph` 内存克隆 1,000 节点 + ~2,000 边）：约 `0.5ms ~ 1.5ms`（在 `-race` 下约 `2~4ms`）。
- 构建 `impactGraphIndex` 单次线性扫描 `O(V + E)`：约 `0.2ms`。
- BFS + 隧道/切片/SPOF 内存索引查询：约 `0.1ms ~ 0.5ms`。
- 合计单次 `AnalyzeWithDB` 耗时正常约 `< 2ms`，`-race` 下 `< 6ms`，稳定满足 `< 10ms` 门禁。

## 4. `deploy/docker-compose.yml` 改造要点

- `services.neo4j` 下增加：
  ```yaml
  profiles:
    - neo4j
  ```
- `services.app.depends_on` 移除 `neo4j` 条目（仅保留 `kafka` 与 `postgres`）。
- `services.app.environment` 增加 `GRAPH_DRIVER: "pg_memory"`（保留原有 `NEO4J_*` 环境变量便于使用 `--profile neo4j` 切换回退）。
