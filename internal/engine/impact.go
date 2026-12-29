// Package engine 实现分析引擎 (纯算法)
package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/graph"
)

// ErrNotImplemented 保留向后兼容。
var ErrNotImplemented = errors.New("engine: not implemented")

// ErrNodeNotFound 表示分析的目标根源节点在图数据库中不存在。
var ErrNodeNotFound = errors.New("engine: source node not found")

// ImpactResult 影响分析及爆炸半径评估结果。
// 列表的输出顺序是固定的，同一请求每次返回的内容都相同：节点类列表按 URI 升序，
// AffectedRels 依次按类型、起点、终点排序，SPOFRisks 按告警里的设备 URI 升序，
// SPOFDevices 按 URI 升序且与 SPOFRisks 逐项对应；SuggestedActions 例外，它按紧急程度排列。
type ImpactResult struct {
	SourceNode       string         `json:"source_node"`        // 故障根源节点 URI
	SourceLabel      string         `json:"source_label"`       // 根源节点标签 (Device / Interface / Link 等)
	BlastRadiusLevel string         `json:"blast_radius_level"` // 爆炸半径风险级别: "CRITICAL" | "HIGH" | "MEDIUM" | "LOW"
	RiskScore        int            `json:"risk_score"`         // 0~100 综合风险指数
	MaxDepth         int            `json:"max_depth"`          // 分析深度
	Summary          ImpactSummary  `json:"summary"`            // 影响概览统计
	PhysicalImpact   PhysicalImpact `json:"physical_impact"`    // 物理层波及 (设备、接口、链路)
	ProtocolImpact   ProtocolImpact `json:"protocol_impact"`    // 路由协议层波及 (ISIS会话、BGP对等体)
	ServiceImpact    ServiceImpact  `json:"service_layer"`      // 业务层波及 (完全中断业务 vs 降级切换业务)
	SPOFRisks        []string       `json:"spof_risks"`         // 失去冗余退化为单挂或完全失联的邻居设备告警（给人看的文案）
	SPOFDevices      []string       `json:"spof_devices"`       // SPOFRisks 各条告警对应的设备 URI，下标相同；页面按它定位节点
	SuggestedActions []string       `json:"suggested_actions"`  // 算法给出的应急处置建议
	AffectedNodes    []AffectedNode `json:"affected_nodes"`     // 受影响节点扁平列表 (保持向后兼容)
	AffectedRels     []AffectedRel  `json:"affected_rels"`      // 受影响关系列表 (保持向后兼容)
}

// ImpactSummary 影响面数量摘要统计。
type ImpactSummary struct {
	TotalDevices     int `json:"total_devices"`
	TotalInterfaces  int `json:"total_interfaces"`
	TotalLinks       int `json:"total_links"`
	TotalProtocols   int `json:"total_protocols"`
	TotalTunnels     int `json:"total_tunnels"`
	TotalVPNs        int `json:"total_vpns"`
	TotalSlices      int `json:"total_slices"`
	InterruptedCount int `json:"interrupted_services"`
	DegradedCount    int `json:"degraded_services"`
}

// PhysicalImpact 物理与基础链路层受影响实体。
type PhysicalImpact struct {
	Devices    []AffectedNode `json:"devices"`
	Interfaces []AffectedNode `json:"interfaces"`
	Links      []AffectedNode `json:"links"`
}

// ProtocolImpact 控制面与路由协议层受影响实体。
type ProtocolImpact struct {
	ISIS []AffectedNode `json:"isis"`
	BGP  []AffectedNode `json:"bgp"`
}

// ServiceImpact 传输隧道与网络切片业务层受影响实体。
type ServiceImpact struct {
	InterruptedSlices []AffectedNode `json:"interrupted_slices"` // 完全中断的网络切片
	DegradedSlices    []AffectedNode `json:"degraded_slices"`    // 发生主备倒换但未断流的网络切片
	AffectedTunnels   []AffectedNode `json:"affected_tunnels"`   // 受波及的隧道
	AffectedVPNs      []AffectedNode `json:"affected_vpns"`      // 受波及的 VPN 实例
}

// AffectedNode 受影响节点。
type AffectedNode struct {
	URI      string         `json:"uri"`               // 节点 URI
	Label    string         `json:"label"`             // 节点标签
	Distance int            `json:"distance"`          // 距源节点距离 (0 = 根节点, 1 = 直连, 2 = 间接)
	Details  map[string]any `json:"details,omitempty"` // 额外属性快照
}

// AffectedRel 受影响关系。
type AffectedRel struct {
	Type string `json:"type"` // 关系类型
	From string `json:"from"` // 起始节点 URI
	To   string `json:"to"`   // 终止节点 URI
}

// ImpactEngine 影响分析与爆炸半径评估引擎。
type ImpactEngine struct {
	gdb graph.GraphDB
}

// NewImpactEngine 创建 ImpactEngine 实例。
// 支持注入 graph.GraphDB，无参数时内部 gdb 为 nil（需通过后续配置或调用带 DB 的接口）。
func NewImpactEngine(gdbs ...graph.GraphDB) *ImpactEngine {
	var gdb graph.GraphDB
	if len(gdbs) > 0 {
		gdb = gdbs[0]
	}
	return &ImpactEngine{gdb: gdb}
}

// Analyze 分析指定节点的影响范围（默认在 "default" 实时数据库中分析）。
// nodeURI: 源节点 URI，depth: 分析深度（默认 3）。
func (e *ImpactEngine) Analyze(ctx context.Context, nodeURI string, depth int) (*ImpactResult, error) {
	return e.AnalyzeWithDB(ctx, "default", nodeURI, depth)
}

// AnalyzeWithDB 在指定的逻辑数据库中执行影响面与爆炸半径分析。
func (e *ImpactEngine) AnalyzeWithDB(ctx context.Context, dbName string, nodeURI string, depth int) (*ImpactResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(nodeURI) == "" {
		return nil, errors.New("engine: node URI must not be empty")
	}
	if e.gdb == nil {
		return nil, errors.New("engine: graph db not configured")
	}
	if dbName == "" {
		dbName = "default"
	}
	if depth <= 0 {
		depth = 3
	}
	if depth > 5 {
		depth = 5
	}

	// 单次全图拉取并在 Go 内存中建索引，彻底避免 N+1 查询与 Cypher 依赖
	fullGraph, err := e.gdb.GetFullGraph(ctx, dbName)
	if err != nil {
		return nil, fmt.Errorf("load full graph %q: %w", dbName, err)
	}
	idx := buildImpactIndex(fullGraph)

	// 1. 查找源节点基本信息与标签
	sourceLabel, sourceProps, err := idx.lookupNodeInfo(dbName, nodeURI)
	if err != nil {
		return nil, err
	}

	res := &ImpactResult{
		SourceNode:    nodeURI,
		SourceLabel:   sourceLabel,
		MaxDepth:      depth,
		AffectedNodes: make([]AffectedNode, 0),
		AffectedRels:  make([]AffectedRel, 0),
		PhysicalImpact: PhysicalImpact{
			Devices:    make([]AffectedNode, 0),
			Interfaces: make([]AffectedNode, 0),
			Links:      make([]AffectedNode, 0),
		},
		ProtocolImpact: ProtocolImpact{
			ISIS: make([]AffectedNode, 0),
			BGP:  make([]AffectedNode, 0),
		},
		ServiceImpact: ServiceImpact{
			InterruptedSlices: make([]AffectedNode, 0),
			DegradedSlices:    make([]AffectedNode, 0),
			AffectedTunnels:   make([]AffectedNode, 0),
			AffectedVPNs:      make([]AffectedNode, 0),
		},
		SPOFRisks:        make([]string, 0),
		SPOFDevices:      make([]string, 0),
		SuggestedActions: make([]string, 0),
	}

	nodeMap := make(map[string]*AffectedNode)
	relMap := make(map[string]AffectedRel)

	// 将源节点自身记录为 0 度影响
	nodeMap[nodeURI] = &AffectedNode{
		URI:      nodeURI,
		Label:    sourceLabel,
		Distance: 0,
		Details:  sourceProps,
	}

	// 2. BFS 拓扑图关联遍历 (1 ~ depth 度)
	e.traverseTopologyBFS(idx, nodeURI, depth, nodeMap, relMap)

	// 3. 跨层穿透分析：检索途径该节点的 Tunnel、SegmentList 与关联 VPN
	e.traverseTransportAndServices(idx, nodeURI, nodeMap, relMap)

	// 4. 将发现的受影响节点归类到物理层、协议层与业务层
	e.classifyAffectedNodes(res, nodeMap)

	// 5. 对业务切片进行主备冗余分析与断流判定（Interrupted vs Degraded）
	e.evaluateSliceRedundancy(idx, res)

	// 6. 检测单点故障（SPOF）风险
	e.evaluateSPOFRisks(idx, nodeURI, res)

	// 7. 将关系列表与节点列表扁平化（保持兼容）
	for _, n := range nodeMap {
		if n.URI != nodeURI {
			res.AffectedNodes = append(res.AffectedNodes, *n)
		}
	}
	for _, r := range relMap {
		res.AffectedRels = append(res.AffectedRels, r)
	}

	// 8. 汇总指标统计
	res.Summary = ImpactSummary{
		TotalDevices:     len(res.PhysicalImpact.Devices),
		TotalInterfaces:  len(res.PhysicalImpact.Interfaces),
		TotalLinks:       len(res.PhysicalImpact.Links),
		TotalProtocols:   len(res.ProtocolImpact.ISIS) + len(res.ProtocolImpact.BGP),
		TotalTunnels:     len(res.ServiceImpact.AffectedTunnels),
		TotalVPNs:        len(res.ServiceImpact.AffectedVPNs),
		TotalSlices:      len(res.ServiceImpact.InterruptedSlices) + len(res.ServiceImpact.DegradedSlices),
		InterruptedCount: len(res.ServiceImpact.InterruptedSlices),
		DegradedCount:    len(res.ServiceImpact.DegradedSlices),
	}

	// 9. 计算综合风险指数与爆炸半径等级
	e.calculateRiskAndRecommendations(res)

	// 10. 各个列表按固定顺序输出：上面几步是从 map 里收集的，不排的话每次的顺序都可能不同
	sortImpactResult(res)

	slog.Info("blast radius analysis completed",
		"source", nodeURI,
		"level", res.BlastRadiusLevel,
		"score", res.RiskScore,
		"interrupted_slices", res.Summary.InterruptedCount,
		"affected_nodes", len(res.AffectedNodes),
	)

	return res, nil
}

// traverseTopologyBFS 执行通用 1~depth 度无向图边 BFS 与基于 Link/Interface 属性的拓扑桥接 BFS。
func (e *ImpactEngine) traverseTopologyBFS(
	idx *impactGraphIndex, uri string, depth int,
	nodeMap map[string]*AffectedNode, relMap map[string]AffectedRel,
) {
	rawID := cleanEntityID(uri)

	// 1. 无向图边多跳 BFS（同时沿 outRels 与 inRels 遍历，等价于旧版 -[*1..depth]-）
	type edgeHop struct {
		uri  string
		dist int
	}
	edgeQueue := []edgeHop{{uri: uri, dist: 0}}
	visitedDist := map[string]int{uri: 0}

	visitEdge := func(currDist int, r *assembler.Relation, peerURI string) {
		if peerURI == "" || peerURI == uri {
			return
		}
		peerNode, ok := idx.nodeByURI[peerURI]
		if !ok {
			return
		}
		rel := AffectedRel{Type: r.Type, From: r.From, To: r.To}
		relMap[affectedRelKey(rel)] = rel
		nextDist := currDist + 1
		if existing, exists := nodeMap[peerURI]; !exists || nextDist < existing.Distance {
			nodeMap[peerURI] = &AffectedNode{
				URI:      peerURI,
				Label:    nodeLabel(peerNode),
				Distance: nextDist,
				Details:  peerNode.Props,
			}
		}
		if prev, seen := visitedDist[peerURI]; !seen || nextDist < prev {
			visitedDist[peerURI] = nextDist
			if nextDist < depth {
				edgeQueue = append(edgeQueue, edgeHop{uri: peerURI, dist: nextDist})
			}
		}
	}

	for head := 0; head < len(edgeQueue); head++ {
		curr := edgeQueue[head]
		if curr.dist >= depth {
			continue
		}
		for _, r := range idx.outRels[curr.uri] {
			visitEdge(curr.dist, r, r.To)
		}
		for _, r := range idx.inRels[curr.uri] {
			visitEdge(curr.dist, r, r.From)
		}
	}

	// 2. 基于 Link 与 Interface 桥接关系的网络拓扑 BFS
	visitedDevices := map[string]bool{
		rawID: true,
		uri:   true,
	}
	visitedLinks := make(map[string]bool)

	type deviceHop struct {
		id  string
		uri string
		hop int
	}
	devQueue := []deviceHop{{id: rawID, uri: uri, hop: 0}}

	for head := 0; head < len(devQueue); head++ {
		curr := devQueue[head]
		if curr.hop >= depth {
			continue
		}

		// A. 关联接口：优先通过 device_serial 索引命中，再对无匹配前缀的兜底切片执行前缀扫描
		addInterface := func(iface *assembler.Node) {
			if iface.URI == "" || iface.URI == uri {
				return
			}
			if _, exists := nodeMap[iface.URI]; !exists {
				nodeMap[iface.URI] = &AffectedNode{
					URI:      iface.URI,
					Label:    "Interface",
					Distance: curr.hop + 1,
					Details:  iface.Props,
				}
			}
		}
		for _, iface := range idx.ifacesBySerial[curr.id] {
			addInterface(iface)
		}
		if curr.uri != curr.id {
			for _, iface := range idx.ifacesBySerial[curr.uri] {
				addInterface(iface)
			}
		}
		if curr.id != "" && len(idx.ifacesPrefixFallback) > 0 {
			prefix := "iface:" + curr.id
			for _, iface := range idx.ifacesPrefixFallback {
				if strings.HasPrefix(iface.URI, prefix) {
					addInterface(iface)
				}
			}
		}

		// B. 关联 Link 及对端设备
		processLinks := func(links []*assembler.Node) {
			for _, linkNode := range links {
				lURI := linkNode.URI
				if lURI == "" {
					continue
				}
				if !visitedLinks[lURI] {
					visitedLinks[lURI] = true
					if _, exists := nodeMap[lURI]; !exists && lURI != uri {
						nodeMap[lURI] = &AffectedNode{
							URI:      lURI,
							Label:    "Link",
							Distance: curr.hop + 1,
							Details:  linkNode.Props,
						}
					}
				}

				srcNode := propString(linkNode.Props, "source_node")
				dstNode := propString(linkNode.Props, "dest_node")
				var peerID string
				if srcNode == curr.id || srcNode == curr.uri {
					peerID = dstNode
				} else {
					peerID = srcNode
				}
				peerID = cleanEntityID(peerID)
				if peerID == "" || visitedDevices[peerID] {
					continue
				}
				visitedDevices[peerID] = true

				peerURI := "device:" + peerID
				var devProps map[string]any
				if devNode, found := idx.findDevice(peerID, peerURI); found {
					peerURI = devNode.URI
					devProps = devNode.Props
				}
				visitedDevices[peerURI] = true

				if _, exists := nodeMap[peerURI]; !exists && peerURI != uri {
					nodeMap[peerURI] = &AffectedNode{
						URI:      peerURI,
						Label:    "Device",
						Distance: curr.hop + 1,
						Details:  devProps,
					}
				}

				devQueue = append(devQueue, deviceHop{id: peerID, uri: peerURI, hop: curr.hop + 1})
			}
		}
		processLinks(idx.linksByEndpoint[curr.id])
		if curr.uri != curr.id {
			processLinks(idx.linksByEndpoint[curr.uri])
		}
	}
}

// traverseTransportAndServices 穿透检索基于属性或 SegmentList.hops 关联的 Tunnel 与 VPN。
func (e *ImpactEngine) traverseTransportAndServices(
	idx *impactGraphIndex, uri string,
	nodeMap map[string]*AffectedNode, relMap map[string]AffectedRel,
) {
	rawID := cleanEntityID(uri)

	recordTunnelAndVPNs := func(t *assembler.Node) {
		if t.URI == "" {
			return
		}
		if _, ok := nodeMap[t.URI]; !ok {
			nodeMap[t.URI] = &AffectedNode{
				URI:      t.URI,
				Label:    "Tunnel",
				Distance: 2,
				Details:  t.Props,
			}
		}
		for _, r := range idx.outRels[t.URI] {
			if r.Type != "TUNNEL_FOR" {
				continue
			}
			v, ok := idx.nodeByURI[r.To]
			if !ok || !hasLabel(v, "VPN") {
				continue
			}
			if _, exists := nodeMap[v.URI]; !exists {
				nodeMap[v.URI] = &AffectedNode{
					URI:      v.URI,
					Label:    "VPN",
					Distance: 3,
					Details:  v.Props,
				}
			}
			rel := AffectedRel{Type: "TUNNEL_FOR", From: t.URI, To: v.URI}
			relMap[affectedRelKey(rel)] = rel
		}
	}

	// 1. 端点或名称/ID 匹配目标节点的 Tunnel
	for _, t := range idx.tunnels {
		src := propString(t.Props, "src_device")
		dst := propString(t.Props, "dst_device")
		tunID := propString(t.Props, "tunnel_id")
		name := propString(t.Props, "name")

		matched := src == uri || dst == uri || src == rawID || dst == rawID ||
			(rawID != "" && (strings.Contains(tunID, rawID) || strings.Contains(name, rawID)))
		if matched {
			recordTunnelAndVPNs(t)
		}
	}

	// 2. SegmentList.hops（兼容 []string 与 JSONB []any）穿透至 Tunnel 与 VPN
	for _, seg := range idx.segLists {
		hops := propStringSlice(seg.Props, "hops")
		hit := false
		for _, hop := range hops {
			if hop == uri || hop == rawID ||
				(rawID != "" && strings.Contains(hop, rawID)) ||
				strings.Contains(hop, uri) {
				hit = true
				break
			}
		}
		if !hit {
			continue
		}
		for _, r := range idx.outRels[seg.URI] {
			if r.Type != "SEGMENT_LIST_OF" {
				continue
			}
			if t, ok := idx.nodeByURI[r.To]; ok && hasLabel(t, "Tunnel") {
				recordTunnelAndVPNs(t)
			}
		}
	}
}

// classifyAffectedNodes 将节点按层级细分归类。
func (e *ImpactEngine) classifyAffectedNodes(res *ImpactResult, nodeMap map[string]*AffectedNode) {
	for _, n := range nodeMap {
		if n.URI == res.SourceNode {
			continue
		}
		switch n.Label {
		case "Device":
			res.PhysicalImpact.Devices = append(res.PhysicalImpact.Devices, *n)
		case "Interface":
			res.PhysicalImpact.Interfaces = append(res.PhysicalImpact.Interfaces, *n)
		case "Link":
			res.PhysicalImpact.Links = append(res.PhysicalImpact.Links, *n)
		case "ISIS":
			res.ProtocolImpact.ISIS = append(res.ProtocolImpact.ISIS, *n)
		case "BGP":
			res.ProtocolImpact.BGP = append(res.ProtocolImpact.BGP, *n)
		case "Tunnel":
			res.ServiceImpact.AffectedTunnels = append(res.ServiceImpact.AffectedTunnels, *n)
		case "VPN":
			res.ServiceImpact.AffectedVPNs = append(res.ServiceImpact.AffectedVPNs, *n)
		}
	}
}

// evaluateSliceRedundancy 评估网络切片与业务的主备冗余情况，区分完全中断与降级倒换。
func (e *ImpactEngine) evaluateSliceRedundancy(idx *impactGraphIndex, res *ImpactResult) {
	affectedVPNMap := make(map[string]bool, len(res.ServiceImpact.AffectedVPNs)*2)
	for _, v := range res.ServiceImpact.AffectedVPNs {
		affectedVPNMap[v.URI] = true
		affectedVPNMap[cleanEntityID(v.URI)] = true
	}

	// 1. 若图中定义了 Network_Slice 实体，优先评估切片
	for _, s := range idx.slices {
		vpnID := propString(s.Props, "vpn_id")
		isRelated := affectedVPNMap[s.URI] ||
			(vpnID != "" && (affectedVPNMap[vpnID] || affectedVPNMap["vpn:"+vpnID]))
		if !isRelated {
			continue
		}

		hasProtection := propBool(s.Props, "has_protection")
		if !hasProtection {
			if pt, ok := propInt(s.Props, "path_count"); ok && pt > 1 {
				hasProtection = true
			}
		}

		item := AffectedNode{
			URI:      s.URI,
			Label:    "Network_Slice",
			Distance: 3,
			Details:  s.Props,
		}
		if hasProtection {
			res.ServiceImpact.DegradedSlices = append(res.ServiceImpact.DegradedSlices, item)
		} else {
			res.ServiceImpact.InterruptedSlices = append(res.ServiceImpact.InterruptedSlices, item)
		}
	}

	// 2. 真实承载业务分析：若图中未显式定义 Network_Slice，则将受影响的 Tunnel 专线作为业务承载切片评估
	if len(res.ServiceImpact.InterruptedSlices)+len(res.ServiceImpact.DegradedSlices) == 0 {
		for _, tun := range res.ServiceImpact.AffectedTunnels {
			props := tun.Details
			hasProtection := false
			if pt, ok := propInt(props, "path_count"); ok && pt > 1 {
				hasProtection = true
			} else if name := propString(props, "name"); strings.Contains(name, "path1") || strings.Contains(name, "backup") {
				hasProtection = true
			}

			item := AffectedNode{
				URI:      tun.URI,
				Label:    "Tunnel_Service",
				Distance: tun.Distance,
				Details:  props,
			}
			if hasProtection {
				res.ServiceImpact.DegradedSlices = append(res.ServiceImpact.DegradedSlices, item)
			} else {
				res.ServiceImpact.InterruptedSlices = append(res.ServiceImpact.InterruptedSlices, item)
			}
		}
	}
}

// SPOF 告警文案。剩余 1 条是失去冗余后的降级，剩余 0 条是完全失联，两者分开表述。
const (
	// spofMsgDegradedDirect：图边模型下邻居失去连向故障源的边后只剩 1 条上行。
	spofMsgDegradedDirect = "设备 %s 失去主上行，当前剩余上行数仅为 %d 条，存在单点故障 (SPOF) 风险"
	// spofMsgIsolatedDirect：图边模型下邻居与故障源直连且再无其他设备边。
	spofMsgIsolatedDirect = "设备 %s 已失去与故障源相连的全部链路，当前剩余可用链路为 0 条，将完全失联 (SPOF)"
	// spofMsgDegradedLink：Link 模型下邻居失去连向故障源的链路后只剩 1 条上行。
	spofMsgDegradedLink = "设备 %s 失去与故障源相连的 %d 条链路，当前剩余可用上行仅为 %d 条，退化为单点故障 (SPOF)"
	// spofMsgIsolatedLink：Link 模型下邻居失去连向故障源的链路后已无剩余上行。
	spofMsgIsolatedLink = "设备 %s 失去与故障源相连的 %d 条链路，当前已无剩余可用上行，将完全失联 (SPOF)"
)

// connectsWith 设备之间承载拓扑邻接的图边类型。
const connectsWith = "CONNECTS_TO"

// spofEdgeCount 设备的无向 CONNECTS_TO 图边统计。
type spofEdgeCount struct {
	lost      int // 连向故障源的边数
	remaining int // 其余对端为 Device 的边数
}

// spofLinkCount 设备参与的现实 Link 统计。
type spofLinkCount struct {
	total  int // 去重后的链路总数
	failed int // 其中一端是故障源的链路数
}

// evaluateSPOFRisks 检测失去冗余退化为单挂（Single Point of Failure）或完全失联的邻居设备。
// 每台设备最多输出一条告警：剩余 1 条按降级告警，与故障源直连且剩余 0 条按完全失联告警。
// 设备同时建模了 Link 节点时，剩余 0 条的场景以 Link 统计为准，避免重复告警或在链路仍有冗余时误报。
func (e *ImpactEngine) evaluateSPOFRisks(idx *impactGraphIndex, sourceURI string, res *ImpactResult) {
	// 告警文案与设备 URI 成对追加，保证 SPOFDevices 与 SPOFRisks 逐项对应
	report := func(devURI, format string, args ...any) {
		res.SPOFRisks = append(res.SPOFRisks, fmt.Sprintf(format, append([]any{devURI}, args...)...))
		res.SPOFDevices = append(res.SPOFDevices, devURI)
	}
	for _, dev := range res.PhysicalImpact.Devices {
		edges := countDeviceEdges(idx, dev.URI, sourceURI)
		if edges.remaining == 1 {
			report(dev.URI, spofMsgDegradedDirect, edges.remaining)
			continue
		}

		links := countPeerLinks(idx, dev.URI, sourceURI)
		linkRemaining := links.total - links.failed
		switch {
		case links.total > 0 && linkRemaining <= 0:
			report(dev.URI, spofMsgIsolatedLink, links.failed)
		case links.total > 0 && linkRemaining == 1:
			report(dev.URI, spofMsgDegradedLink, links.failed, linkRemaining)
		case links.total == 0 && edges.remaining == 0 && edges.lost > 0:
			report(dev.URI, spofMsgIsolatedDirect)
		}
	}
}

// countDeviceEdges 统计设备的无向 CONNECTS_TO 图边（同时遍历出向与入向）。
func countDeviceEdges(idx *impactGraphIndex, devURI, sourceURI string) spofEdgeCount {
	count := spofEdgeCount{}
	countPeer := func(peerURI string) {
		if peerURI == sourceURI {
			count.lost++
			return
		}
		if other, ok := idx.nodeByURI[peerURI]; ok && hasLabel(other, "Device") {
			count.remaining++
		}
	}
	for _, r := range idx.outRels[devURI] {
		if r.Type == connectsWith {
			countPeer(r.To)
		}
	}
	for _, r := range idx.inRels[devURI] {
		if r.Type == connectsWith {
			countPeer(r.From)
		}
	}
	return count
}

// countPeerLinks 统计设备参与的现实 Link，按 URI 去重。
func countPeerLinks(idx *impactGraphIndex, devURI, sourceURI string) spofLinkCount {
	peerRawID := cleanEntityID(devURI)
	rawSourceID := cleanEntityID(sourceURI)
	count := spofLinkCount{}
	seen := make(map[string]struct{})

	countLinks := func(links []*assembler.Node) {
		for _, l := range links {
			if _, dup := seen[l.URI]; dup {
				continue
			}
			seen[l.URI] = struct{}{}
			count.total++
			src := propString(l.Props, "source_node")
			dst := propString(l.Props, "dest_node")
			peerAtSrc := src == peerRawID || src == devURI
			peerAtDst := dst == peerRawID || dst == devURI
			sourceAtSrc := src == rawSourceID || src == sourceURI
			sourceAtDst := dst == rawSourceID || dst == sourceURI
			if (peerAtSrc && sourceAtDst) || (sourceAtSrc && peerAtDst) {
				count.failed++
			}
		}
	}

	countLinks(idx.linksByEndpoint[peerRawID])
	if devURI != peerRawID {
		countLinks(idx.linksByEndpoint[devURI])
	}
	return count
}

// calculateRiskAndRecommendations 计算综合风险得分并输出处置建议。
func (e *ImpactEngine) calculateRiskAndRecommendations(res *ImpactResult) {
	score := 0

	// 权重计算
	score += len(res.ServiceImpact.InterruptedSlices) * 30 // 中断切片权重最高
	score += len(res.ServiceImpact.DegradedSlices) * 15    // 降级切片
	score += len(res.ServiceImpact.AffectedVPNs) * 10
	score += len(res.ProtocolImpact.ISIS) * 5
	score += len(res.ProtocolImpact.BGP) * 5
	score += len(res.SPOFRisks) * 10
	score += len(res.PhysicalImpact.Devices) * 5

	if score > 100 {
		score = 100
	}
	res.RiskScore = score

	// 判定风险级别
	switch {
	case len(res.ServiceImpact.InterruptedSlices) > 0 || score >= 75:
		res.BlastRadiusLevel = "CRITICAL"
	case len(res.ServiceImpact.DegradedSlices) > 0 || score >= 45:
		res.BlastRadiusLevel = "HIGH"
	case score >= 20:
		res.BlastRadiusLevel = "MEDIUM"
	default:
		res.BlastRadiusLevel = "LOW"
	}

	// 自动化应急处置建议
	if len(res.ServiceImpact.InterruptedSlices) > 0 {
		res.SuggestedActions = append(res.SuggestedActions, fmt.Sprintf(
			"【紧急】检测到 %d 个网络切片发生硬中断，请立即在网管控制器发起应急重路由调路 (SRv6 Policy Detour) 或业务隔离。",
			len(res.ServiceImpact.InterruptedSlices),
		))
	}
	if len(res.ServiceImpact.DegradedSlices) > 0 {
		res.SuggestedActions = append(res.SuggestedActions, fmt.Sprintf(
			"【注意】%d 个业务切片已自动倒换至备用路径并失去保护，请密切监控备用链路丢包与拥塞情况。",
			len(res.ServiceImpact.DegradedSlices),
		))
	}
	if len(res.SPOFRisks) > 0 {
		res.SuggestedActions = append(res.SuggestedActions,
			"【预警】多台邻接设备已退化为单挂节点，请严禁在此期间进行相邻拓扑区的并行割接操作。",
		)
	}
	if len(res.SuggestedActions) == 0 {
		res.SuggestedActions = append(res.SuggestedActions,
			"影响范围仅限于边缘节点或局部拓扑，控制面协议已完成收敛，建议在操作完成后创建快照做状态核验。",
		)
	}
}
