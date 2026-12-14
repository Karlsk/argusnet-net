# Data Model: 图引擎去 Cypher 收尾 (`P2_spec_07`)

## 1. 持久化数据模型

本篇**无新增或修改 PostgreSQL 表结构**，完全复用 `P2_spec_05` (`000021_pg_memory_graph.{up,down}.sql`) 的 `graph_nodes` 与 `graph_relations` 表及 `PGMemoryGraph` 内存图。

## 2. 内存图分析索引（`internal/engine/impact.go` 私有）

```go
type impactGraphIndex struct {
	nodeByURI       map[string]assembler.Node
	outRels         map[string][]assembler.Relation
	inRels          map[string][]assembler.Relation
	interfaces      []assembler.Node
	ifacesBySerial  map[string][]assembler.Node
	linksByEndpoint map[string][]assembler.Node
	devicesByAlias  map[string]assembler.Node
	tunnels         []assembler.Node
	segLists        []assembler.Node
	slices          []assembler.Node
}
```

### 构建规则（单次 O(V + E) 扫描）

1. 遍历 `fullGraph.Nodes`：
   - 写入 `nodeByURI[n.URI] = n`。
   - 按 `hasLabel(n, label)`（基于 `slices.Contains(n.Labels, label)`，支持完整继承链如 `["Resource", "Device"]`）分类入索引：
     - `Interface`: 加入 `interfaces`；若 `device_serial` 非空字符串，加入 `ifacesBySerial[serial]`。
     - `Link`: 读取 `source_node`、`dest_node` 字符串，分别写入 `linksByEndpoint[src]` 与 `linksByEndpoint[dst]`（两者相同时不重复追加）。
     - `Device`: 将 `n.URI` 以及非空 `serial_number`、`hostname`、`name` 写入 `devicesByAlias`（不覆盖已存在的 URI 精确键）。
     - `Tunnel`: 加入 `tunnels`。
     - `SegmentList`: 加入 `segLists`。
     - `Network_Slice`: 加入 `slices`。
2. 遍历 `fullGraph.Relations`：
   - 写入 `outRels[r.From] = append(outRels[r.From], r)`。
   - 写入 `inRels[r.To] = append(inRels[r.To], r)`。

## 3. 属性类型兼容工具（JSONB 防偏）

- `propInt(props map[string]any, key string) (int, bool)`：支持 `int`、`int64`、`float64`。
- `propStringSlice(props map[string]any, key string) []string`：支持 `[]string`、`[]any`（提取其中 `string` 元素）。
- `propString(props map[string]any, key string) string`：安全读取字符串属性。

## 4. `AnalysisService.QueryTopologyPaged` 节点投影结构

每个输出元素为独立 `map[string]any`：
- 浅拷贝自 `node.Props`（`maps.Clone`，nil 时初始化空 map）；
- `props["uri"] = node.URI`；
- `props["_labels"] = slices.Clone(node.Labels)`（当 `len(node.Labels) > 0`）；
- 每个去重后的出向关系类型 `relType`：
  - `len(targets) == 1` → `props[relType] = targets[0]` (`string`)
  - `len(targets) > 1` → `props[relType] = targets` (`[]string`)
