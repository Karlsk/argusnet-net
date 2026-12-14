package handlers

import (
	"context"
	"log/slog"
	"slices"
	"sort"
	"strings"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

// layer1Topology 对应 batfish/layer1_topology.json。
type layer1Topology struct {
	Edges []layer1Edge `json:"edges"`
}

type layer1Edge struct {
	Node1 layer1Endpoint `json:"node1"`
	Node2 layer1Endpoint `json:"node2"`
}

type layer1Endpoint struct {
	Hostname      string `json:"hostname"`
	InterfaceName string `json:"interfaceName"`
}

// ─── hostname 解析 ────────────────────────────────────────────────────────────

// layer1HostResolver 将数据源中的设备标识映射为 node.json 里的 hostname。
// 数据源侧常用 serial_number（如 Netbox 的 SN12345）或设备名（如控制器返回的 PE-A）
// 标识接口归属设备；Batfish 只认 node.json 中的 hostname，必须先做一次归并，
// 否则生成出来的边会指向不存在的主机。
type layer1HostResolver map[string]string

// newLayer1HostResolver 由已导出的设备列表构建解析表。
// 同时登记 serial_number、hostname 与 device URI 后缀三种写法，命中任意一种即可。
func newLayer1HostResolver(devices []deviceInfo) layer1HostResolver {
	r := make(layer1HostResolver, len(devices)*3)
	for _, d := range devices {
		if d.Hostname == "" {
			continue
		}
		if d.SerialNumber != "" {
			r[d.SerialNumber] = d.Hostname
		}
		r[d.Hostname] = d.Hostname
		if name, ok := strings.CutPrefix(d.URI, "device:"); ok && name != "" {
			r[name] = d.Hostname
		}
	}
	return r
}

// resolve 返回 hostname；无法解析时原样返回（此时数据源标识本身就是 hostname）。
func (r layer1HostResolver) resolve(host string) string {
	if mapped, ok := r[host]; ok {
		return mapped
	}
	return host
}

// ─── 边收集与去重 ──────────────────────────────────────────────────────────────

// layer1EdgeCollector 负责规范化、去重并累积 layer1 边。
// 同一条物理链路在数据源中通常会以 A>B 和 B>A 两个方向各出现一次，
// 因此以「无序端点对」为 key 去重，保证每条物理链路只产出一条 edge。
type layer1EdgeCollector struct {
	resolver layer1HostResolver
	seen     map[string]struct{}
	edges    []layer1Edge
}

func newLayer1EdgeCollector(resolver layer1HostResolver) *layer1EdgeCollector {
	return &layer1EdgeCollector{
		resolver: resolver,
		seen:     make(map[string]struct{}),
	}
}

// add 追加一条边；端点信息不完整（缺 hostname 或接口名）的样本直接跳过，
// 因为 Batfish 的 layer1 edges 必须指向已存在的设备与接口。
// 返回是否实际追加。
func (c *layer1EdgeCollector) add(host1, iface1, host2, iface2 string) bool {
	if host1 == "" || iface1 == "" || host2 == "" || iface2 == "" {
		return false
	}

	h1 := c.resolver.resolve(host1)
	h2 := c.resolver.resolve(host2)

	key := layer1EdgeKey(h1, iface1, h2, iface2)
	if _, exists := c.seen[key]; exists {
		return false
	}
	c.seen[key] = struct{}{}

	c.edges = append(c.edges, layer1Edge{
		Node1: layer1Endpoint{Hostname: h1, InterfaceName: iface1},
		Node2: layer1Endpoint{Hostname: h2, InterfaceName: iface2},
	})
	return true
}

// layer1EdgeKey 生成与方向无关的端点对 key（字典序归一化）。
func layer1EdgeKey(host1, iface1, host2, iface2 string) string {
	a := host1 + "|" + iface1
	b := host2 + "|" + iface2
	if a > b {
		a, b = b, a
	}
	return a + "->" + b
}

// layer1FirstString 返回 row 中第一个非空字符串字段，用于兼容不同数据源的字段命名。
func layer1FirstString(row map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := row[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

// ─── 拓扑推导 ─────────────────────────────────────────────────────────────────

// queryLayer1Topology 通过单次强类型 GetFullGraph 推导物理层（Layer1）连接，按可靠性依次尝试三种数据来源：
//
//  1. Link 节点属性（source_node/source_tp/dest_node/dest_tp）——
//     Link 节点自身携带两端端点，不依赖任何关系是否已落库，是最可靠来源
//  2. Link-[ENDPOINT]->Interface 关系（恰好 2 个端点）—— 适用于端点信息只存在于关系中的数据集
//  3. Device-[CONNECTS_TO]->Device 关系 —— 最后兜底，仅在关系上带接口名时可用
//
// devices 用于把数据源设备标识解析成 node.json 中的 hostname。
func (h *BatfishExportHandler) queryLayer1Topology(
	ctx context.Context,
	dbName string,
	devices []deviceInfo,
) (*layer1Topology, error) {
	model, err := h.gdb.GetFullGraph(ctx, dbName)
	if err != nil {
		return nil, err
	}
	if model == nil {
		return &layer1Topology{Edges: []layer1Edge{}}, nil
	}

	resolver := newLayer1HostResolver(devices)

	if edges := layer1FromLinkProps(model, dbName, resolver); len(edges) > 0 {
		return &layer1Topology{Edges: edges}, nil
	}

	if edges := layer1FromEndpointRels(model, dbName, resolver); len(edges) > 0 {
		return &layer1Topology{Edges: edges}, nil
	}

	return layer1FromDeviceRels(model, dbName, resolver), nil
}

// layer1FromLinkProps 从 Link 节点属性推导物理连接。
// 兼容 source_node/source_tp 与 src_device/src_port 两套字段命名。
func layer1FromLinkProps(
	model *assembler.GraphModel,
	dbName string,
	resolver layer1HostResolver,
) []layer1Edge {
	collector := newLayer1EdgeCollector(resolver)
	links := 0
	for _, n := range model.Nodes {
		if !slices.Contains(n.Labels, "Link") {
			continue
		}
		links++
		collector.add(
			layer1FirstString(n.Props, "source_node", "src_device"),
			layer1FirstString(n.Props, "source_tp", "src_port"),
			layer1FirstString(n.Props, "dest_node", "dst_device"),
			layer1FirstString(n.Props, "dest_tp", "dst_port"),
		)
	}

	slog.Debug("layer1 topology from link properties",
		"db", dbName, "links", links, "edges", len(collector.edges))
	return collector.edges
}

// layer1FromEndpointRels 通过 Link-[ENDPOINT]->Interface 关系推导物理连接。
// 每条 Link 聚合其 ENDPOINT 端点，恰好 2 个端点的 Link 视为一条物理链路。
func layer1FromEndpointRels(
	model *assembler.GraphModel,
	dbName string,
	resolver layer1HostResolver,
) []layer1Edge {
	linkSet := make(map[string]struct{})
	ifaceByURI := make(map[string]assembler.Node)
	for _, n := range model.Nodes {
		if slices.Contains(n.Labels, "Link") {
			linkSet[n.URI] = struct{}{}
		}
		if slices.Contains(n.Labels, "Interface") {
			ifaceByURI[n.URI] = n
		}
	}

	endpointsByLink := make(map[string][]assembler.Node)
	for _, r := range model.Relations {
		if r.Type != "ENDPOINT" {
			continue
		}
		if _, isLink := linkSet[r.From]; !isLink {
			continue
		}
		iface, isIface := ifaceByURI[r.To]
		if !isIface {
			continue
		}
		endpointsByLink[r.From] = append(endpointsByLink[r.From], iface)
	}

	linkURIs := make([]string, 0, len(endpointsByLink))
	for uri := range endpointsByLink {
		linkURIs = append(linkURIs, uri)
	}
	sort.Strings(linkURIs)

	collector := newLayer1EdgeCollector(resolver)
	matchedLinks := 0
	for _, linkURI := range linkURIs {
		eps := endpointsByLink[linkURI]
		if len(eps) != 2 {
			continue
		}
		matchedLinks++
		sort.Slice(eps, func(i, j int) bool { return eps[i].URI < eps[j].URI })
		collector.add(
			layer1FirstString(eps[0].Props, "device_serial"),
			layer1FirstString(eps[0].Props, "if_name"),
			layer1FirstString(eps[1].Props, "device_serial"),
			layer1FirstString(eps[1].Props, "if_name"),
		)
	}

	slog.Debug("layer1 topology from endpoint relations",
		"db", dbName, "links", matchedLinks, "edges", len(collector.edges))
	return collector.edges
}

// layer1FromDeviceRels 通过 Device-[CONNECTS_TO]->Device 关系兜底推导。
// 该关系通常不带接口名，缺少接口信息时无法产出合法 layer1 边，会直接跳过。
func layer1FromDeviceRels(
	model *assembler.GraphModel,
	dbName string,
	resolver layer1HostResolver,
) *layer1Topology {
	devByURI := make(map[string]assembler.Node)
	for _, n := range model.Nodes {
		if slices.Contains(n.Labels, "Device") {
			devByURI[n.URI] = n
		}
	}

	collector := newLayer1EdgeCollector(resolver)
	skipped := 0
	for _, r := range model.Relations {
		if r.Type != "CONNECTS_TO" {
			continue
		}
		devA, okA := devByURI[r.From]
		devB, okB := devByURI[r.To]
		if !okA || !okB {
			continue
		}
		iface1 := layer1FirstString(r.Props, "local_interface")
		iface2 := layer1FirstString(r.Props, "remote_interface")
		// CONNECTS_TO 关系通常没有接口名，缺少接口无法产出合法的 layer1 边
		if iface1 == "" || iface2 == "" {
			skipped++
			continue
		}
		collector.add(
			layer1FirstString(devA.Props, "hostname"), iface1,
			layer1FirstString(devB.Props, "hostname"), iface2,
		)
	}

	if skipped > 0 {
		slog.Warn("layer1 topology: CONNECTS_TO relations without interface names skipped",
			"db", dbName, "skipped", skipped)
	}

	return &layer1Topology{Edges: collector.edges}
}
