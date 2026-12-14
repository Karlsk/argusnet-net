// Package engine 实现分析引擎 (纯算法)
package engine

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

// impactGraphIndex 单次爆炸半径分析期间构建的只读内存图索引。
// 通过 1 次 GetFullGraph 拉取全图后 O(V+E) 建指针索引，消除原版 BFS 中的 N+1 Cypher 查询与结构体拷贝。
type impactGraphIndex struct {
	nodeByURI            map[string]*assembler.Node
	outRels              map[string][]*assembler.Relation
	inRels               map[string][]*assembler.Relation
	ifacesBySerial       map[string][]*assembler.Node
	ifacesPrefixFallback []*assembler.Node // 仅存放无 device_serial 或 URI 与 device_serial 前缀不一致的接口
	linksByEndpoint      map[string][]*assembler.Node
	devicesByAlias       map[string]*assembler.Node
	tunnels              []*assembler.Node
	segLists             []*assembler.Node
	slices               []*assembler.Node
}

// buildImpactIndex 从完整 GraphModel 线性扫描构建临时内存指针索引。
func buildImpactIndex(g *assembler.GraphModel) *impactGraphIndex {
	nodeCap := 0
	relCap := 0
	if g != nil {
		nodeCap = len(g.Nodes)
		relCap = len(g.Relations)
	}
	idx := &impactGraphIndex{
		nodeByURI:       make(map[string]*assembler.Node, nodeCap),
		outRels:         make(map[string][]*assembler.Relation, nodeCap/2+1),
		inRels:          make(map[string][]*assembler.Relation, nodeCap/2+1),
		ifacesBySerial:  make(map[string][]*assembler.Node, nodeCap/5+1),
		linksByEndpoint: make(map[string][]*assembler.Node, nodeCap/4+1),
		devicesByAlias:  make(map[string]*assembler.Node, nodeCap/2+1),
	}
	if g == nil {
		return idx
	}

	for i := range g.Nodes {
		n := &g.Nodes[i]
		idx.nodeByURI[n.URI] = n

		if hasLabel(n, "Interface") {
			serial := propString(n.Props, "device_serial")
			if serial != "" {
				idx.ifacesBySerial[serial] = append(idx.ifacesBySerial[serial], n)
			}
			if serial == "" || !strings.HasPrefix(n.URI, "iface:"+serial) {
				idx.ifacesPrefixFallback = append(idx.ifacesPrefixFallback, n)
			}
		}
		if hasLabel(n, "Link") {
			src := propString(n.Props, "source_node")
			dst := propString(n.Props, "dest_node")
			if src != "" {
				idx.linksByEndpoint[src] = append(idx.linksByEndpoint[src], n)
			}
			if dst != "" && dst != src {
				idx.linksByEndpoint[dst] = append(idx.linksByEndpoint[dst], n)
			}
		}
		if hasLabel(n, "Device") {
			idx.devicesByAlias[n.URI] = n
			for _, key := range []string{"serial_number", "hostname", "name"} {
				if alias := propString(n.Props, key); alias != "" {
					if _, exists := idx.devicesByAlias[alias]; !exists {
						idx.devicesByAlias[alias] = n
					}
				}
			}
		}
		if hasLabel(n, "Tunnel") {
			idx.tunnels = append(idx.tunnels, n)
		}
		if hasLabel(n, "SegmentList") {
			idx.segLists = append(idx.segLists, n)
		}
		if hasLabel(n, "Network_Slice") {
			idx.slices = append(idx.slices, n)
		}
	}

	// 两遍线性构建邻接表并共享连续 slab，避免按节点反复扩容产生数百次小切片分配
	if relCap > 0 {
		outDeg := make(map[string]int, nodeCap/2+1)
		inDeg := make(map[string]int, nodeCap/2+1)
		for i := range g.Relations {
			r := &g.Relations[i]
			outDeg[r.From]++
			inDeg[r.To]++
		}
		outSlab := make([]*assembler.Relation, relCap)
		outPos := 0
		for k, deg := range outDeg {
			idx.outRels[k] = outSlab[outPos : outPos : outPos+deg]
			outPos += deg
		}
		inSlab := make([]*assembler.Relation, relCap)
		inPos := 0
		for k, deg := range inDeg {
			idx.inRels[k] = inSlab[inPos : inPos : inPos+deg]
			inPos += deg
		}
		for i := range g.Relations {
			r := &g.Relations[i]
			idx.outRels[r.From] = append(idx.outRels[r.From], r)
			idx.inRels[r.To] = append(idx.inRels[r.To], r)
		}
	}

	return idx
}

// lookupNodeInfo 从内存索引读取指定 URI 节点的标签与属性副本。
func (idx *impactGraphIndex) lookupNodeInfo(dbName, uri string) (string, map[string]any, error) {
	node, ok := idx.nodeByURI[uri]
	if !ok {
		return "", nil, fmt.Errorf("%w: %q in db %q", ErrNodeNotFound, uri, dbName)
	}
	return nodeLabel(node), maps.Clone(node.Props), nil
}

// findDevice 按 URI 或别名（serial_number / hostname / name）解析对端设备。
func (idx *impactGraphIndex) findDevice(peerID, peerURI string) (*assembler.Node, bool) {
	if n, ok := idx.devicesByAlias[peerURI]; ok {
		return n, true
	}
	if n, ok := idx.devicesByAlias[peerID]; ok {
		return n, true
	}
	return nil, false
}

func hasLabel(n *assembler.Node, target string) bool {
	return slices.Contains(n.Labels, target)
}

func nodeLabel(n *assembler.Node) string {
	if l := n.MostSpecificLabel(); l != "" {
		return l
	}
	return "Node"
}

func propString(props map[string]any, key string) string {
	if props == nil {
		return ""
	}
	v, _ := props[key].(string)
	return v
}

func propBool(props map[string]any, key string) bool {
	if props == nil {
		return false
	}
	v, _ := props[key].(bool)
	return v
}

// propInt 兼容提取整数属性，防止 PG17 JSONB 反序列化将整型转为 float64。
func propInt(props map[string]any, key string) (int, bool) {
	if props == nil {
		return 0, false
	}
	switch v := props[key].(type) {
	case int:
		return v, true
	case int64:
		return int(v), true
	case float64:
		return int(v), true
	default:
		return 0, false
	}
}

// propStringSlice 兼容提取字符串切片属性，同时支持 []string 与 JSONB 反序列化的 []any。
func propStringSlice(props map[string]any, key string) []string {
	if props == nil {
		return nil
	}
	switch v := props[key].(type) {
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, it := range v {
			if s, ok := it.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

// cleanEntityID 剥离 URI 前缀，获取实体原始主键/名称。
func cleanEntityID(uri string) string {
	raw := uri
	for _, prefix := range []string{"device:", "link:", "iface:", "tunnel:", "vpn:", "slice:", "segment_list:"} {
		raw = strings.TrimPrefix(raw, prefix)
	}
	return raw
}
