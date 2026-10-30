// Package engine 实现分析引擎 (纯算法)
package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"gitlab.com/pml/network-digital-twin/internal/graph"
)

// ErrNotImplemented 保留向后兼容。
var ErrNotImplemented = errors.New("engine: not implemented")

// ErrNodeNotFound 表示分析的目标根源节点在图数据库中不存在。
var ErrNodeNotFound = errors.New("engine: source node not found")

// ImpactResult 影响分析及爆炸半径评估结果。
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
	SPOFRisks        []string       `json:"spof_risks"`         // 失去冗余退化为单挂的设备/节点列表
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
	URI      string         `json:"uri"`                // 节点 URI
	Label    string         `json:"label"`              // 节点标签
	Distance int            `json:"distance"`           // 距源节点距离 (0 = 根节点, 1 = 直连, 2 = 间接)
	Details  map[string]any `json:"details,omitempty"`  // 额外属性快照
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

	// 1. 查询源节点基本信息与标签
	sourceLabel, sourceProps, err := e.queryNodeInfo(ctx, dbName, nodeURI)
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
		SuggestedActions: make([]string, 0),
	}

	nodeMap := make(map[string]*AffectedNode)
	relMap := make(map[string]AffectedRel)

	// 将源节点自身记录为 0 度影响
	sourceNodeItem := &AffectedNode{
		URI:      nodeURI,
		Label:    sourceLabel,
		Distance: 0,
		Details:  sourceProps,
	}
	nodeMap[nodeURI] = sourceNodeItem

	// 2. BFS 拓扑图关联遍历 (1 ~ depth 度)
	if err := e.traverseTopologyBFS(ctx, dbName, nodeURI, depth, nodeMap, relMap); err != nil {
		slog.Warn("engine: traverse topology BFS failed", "uri", nodeURI, "error", err)
	}

	// 3. 跨层穿透分析：检索途径该节点的 Tunnel、SegmentList 与关联 VPN
	if err := e.traverseTransportAndServices(ctx, dbName, nodeURI, nodeMap, relMap); err != nil {
		slog.Warn("engine: traverse transport and services failed", "uri", nodeURI, "error", err)
	}

	// 4. 将发现的受影响节点归类到物理层、协议层与业务层
	e.classifyAffectedNodes(res, nodeMap)

	// 5. 对业务切片进行主备冗余分析与断流判定（Interrupted vs Degraded）
	e.evaluateSliceRedundancy(ctx, dbName, nodeURI, res)

	// 6. 检测单点故障（SPOF）风险
	e.evaluateSPOFRisks(ctx, dbName, nodeURI, res)

	// 7. 将关系列表与节点列表扁平化（保持兼容）
	for _, n := range nodeMap {
		if n.URI != nodeURI { // 排除源节点自身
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

	slog.Info("blast radius analysis completed",
		"source", nodeURI,
		"level", res.BlastRadiusLevel,
		"score", res.RiskScore,
		"interrupted_slices", res.Summary.InterruptedCount,
		"affected_nodes", len(res.AffectedNodes),
	)

	return res, nil
}

// queryNodeInfo 查询指定 URI 节点的标签与属性。
func (e *ImpactEngine) queryNodeInfo(ctx context.Context, dbName, uri string) (string, map[string]any, error) {
	cypher := "MATCH (n {_db: $_db, uri: $uri}) RETURN labels(n) AS labels, properties(n) AS props LIMIT 1"
	rows, err := e.gdb.Query(ctx, dbName, cypher, map[string]any{
		"_db": dbName,
		"uri": uri,
	})
	if err != nil {
		return "", nil, fmt.Errorf("query source node: %w", err)
	}
	if len(rows) == 0 {
		return "", nil, fmt.Errorf("%w: %q in db %q", ErrNodeNotFound, uri, dbName)
	}

	var label string
	if l, ok := rows[0]["label"].(string); ok && l != "" {
		label = l
	} else if rawLabels, ok := rows[0]["labels"].([]any); ok && len(rawLabels) > 0 {
		label = fmt.Sprintf("%v", rawLabels[len(rawLabels)-1])
	} else if strLabels, ok := rows[0]["labels"].([]string); ok && len(strLabels) > 0 {
		label = strLabels[len(strLabels)-1]
	}
	if label == "" {
		label = "Node"
	}

	props, _ := rows[0]["props"].(map[string]any)
	return label, props, nil
}

// cleanEntityID 剥离 URI 前缀，获取实体原始主键/名称。
func cleanEntityID(uri string) string {
	raw := uri
	for _, prefix := range []string{"device:", "link:", "iface:", "tunnel:", "vpn:", "slice:", "segment_list:"} {
		raw = strings.TrimPrefix(raw, prefix)
	}
	return raw
}

// traverseTopologyBFS 执行通用 1~depth 度拓扑 BFS 关联路径查找。
// 既兼容标准图边遍历（MATCH [*1..n]），又兼容网络数字孪生体基于 Link/Interface 的拓扑桥接模型。
func (e *ImpactEngine) traverseTopologyBFS(
	ctx context.Context, dbName, uri string, depth int,
	nodeMap map[string]*AffectedNode, relMap map[string]AffectedRel,
) error {
	rawID := cleanEntityID(uri)

	// 1. 标准 Cypher 图边多跳查询（若图中存在直接 Relationship）
	cypher := fmt.Sprintf(
		"MATCH path = (src {_db: $_db, uri: $uri})-[*1..%d]-(dest {_db: $_db}) "+
			"RETURN dest.uri AS uri, labels(dest) AS labels, length(path) AS distance, properties(dest) AS props, "+
			"[r IN relationships(path) | {type: type(r), from: startNode(r).uri, to: endNode(r).uri}] AS rels",
		depth,
	)

	rows, err := e.gdb.Query(ctx, dbName, cypher, map[string]any{
		"_db": dbName,
		"uri": uri,
	})
	if err == nil {
		for _, row := range rows {
			destURI, _ := row["uri"].(string)
			if destURI == "" || destURI == uri {
				continue
			}

			dist := 1
			if d, ok := row["distance"].(int64); ok {
				dist = int(d)
			} else if d, ok := row["distance"].(int); ok {
				dist = d
			}

			var label string
			if rawLabels, ok := row["labels"].([]any); ok && len(rawLabels) > 0 {
				label = fmt.Sprintf("%v", rawLabels[len(rawLabels)-1])
			} else if strLabels, ok := row["labels"].([]string); ok && len(strLabels) > 0 {
				label = strLabels[len(strLabels)-1]
			}
			props, _ := row["props"].(map[string]any)

			existing, exists := nodeMap[destURI]
			if !exists || dist < existing.Distance {
				nodeMap[destURI] = &AffectedNode{
					URI:      destURI,
					Label:    label,
					Distance: dist,
					Details:  props,
				}
			}

			if rawRels, ok := row["rels"].([]any); ok {
				for _, item := range rawRels {
					if rMap, ok := item.(map[string]any); ok {
						rType, _ := rMap["type"].(string)
						rFrom, _ := rMap["from"].(string)
						rTo, _ := rMap["to"].(string)
						if rType != "" && rFrom != "" && rTo != "" {
							key := fmt.Sprintf("%s:%s->%s", rType, rFrom, rTo)
							relMap[key] = AffectedRel{
								Type: rType,
								From: rFrom,
								To:   rTo,
							}
						}
					}
				}
			}
		}
	}

	// 2. 增强：基于 Link 与 Interface 桥接关系的真实网络拓扑 BFS
	visitedDevices := make(map[string]bool)
	visitedLinks := make(map[string]bool)
	visitedDevices[rawID] = true
	visitedDevices[uri] = true

	type queueItem struct {
		id  string
		uri string
		hop int
	}
	queue := []queueItem{{id: rawID, uri: uri, hop: 0}}

	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		if curr.hop >= depth {
			continue
		}

		// A. 查询当前设备关联的所有接口 Interface
		ifaceCypher := "MATCH (i:Interface {_db: $_db}) " +
			"WHERE i.device_serial = $dev_id OR i.device_serial = $dev_uri OR i.uri STARTS WITH ('iface:' + $dev_id) " +
			"RETURN i.uri AS uri, properties(i) AS props"
		ifRows, _ := e.gdb.Query(ctx, dbName, ifaceCypher, map[string]any{
			"_db":     dbName,
			"dev_id":  curr.id,
			"dev_uri": curr.uri,
		})
		for _, r := range ifRows {
			ifURI, _ := r["uri"].(string)
			if ifURI != "" && ifURI != uri {
				if _, exists := nodeMap[ifURI]; !exists {
					props, _ := r["props"].(map[string]any)
					nodeMap[ifURI] = &AffectedNode{
						URI:      ifURI,
						Label:    "Interface",
						Distance: curr.hop + 1,
						Details:  props,
					}
				}
			}
		}

		// B. 查询与当前设备相连的所有 Link 及对端设备
		linkCypher := "MATCH (l:Link {_db: $_db}) " +
			"WHERE l.source_node = $dev_id OR l.dest_node = $dev_id " +
			"   OR l.source_node = $dev_uri OR l.dest_node = $dev_uri " +
			"RETURN l.uri AS uri, properties(l) AS props, l.source_node AS src_node, l.dest_node AS dst_node"
		linkRows, _ := e.gdb.Query(ctx, dbName, linkCypher, map[string]any{
			"_db":     dbName,
			"dev_id":  curr.id,
			"dev_uri": curr.uri,
		})

		for _, r := range linkRows {
			lURI, _ := r["uri"].(string)
			if lURI == "" {
				continue
			}
			if !visitedLinks[lURI] {
				visitedLinks[lURI] = true
				if _, exists := nodeMap[lURI]; !exists && lURI != uri {
					props, _ := r["props"].(map[string]any)
					nodeMap[lURI] = &AffectedNode{
						URI:      lURI,
						Label:    "Link",
						Distance: curr.hop + 1,
						Details:  props,
					}
				}
			}

			srcNode, _ := r["src_node"].(string)
			dstNode, _ := r["dst_node"].(string)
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

			// 查询对端设备的详细属性
			devCypher := "MATCH (d:Device {_db: $_db}) " +
				"WHERE d.serial_number = $peer_id OR d.hostname = $peer_id OR d.uri = $peer_uri OR d.name = $peer_id " +
				"RETURN d.uri AS uri, properties(d) AS props LIMIT 1"
			dRows, _ := e.gdb.Query(ctx, dbName, devCypher, map[string]any{
				"_db":      dbName,
				"peer_id":  peerID,
				"peer_uri": peerURI,
			})
			var devProps map[string]any
			if len(dRows) > 0 {
				devProps, _ = dRows[0]["props"].(map[string]any)
				if realURI, ok := dRows[0]["uri"].(string); ok && realURI != "" {
					peerURI = realURI
				}
			}
			if _, exists := nodeMap[peerURI]; !exists && peerURI != uri {
				nodeMap[peerURI] = &AffectedNode{
					URI:      peerURI,
					Label:    "Device",
					Distance: curr.hop + 1,
					Details:  devProps,
				}
			}

			// 下一层拓扑扩散
			queue = append(queue, queueItem{id: peerID, uri: peerURI, hop: curr.hop + 1})
		}
	}

	return nil
}

// traverseTransportAndServices 穿透检索基于属性或路径跳转关联的 Tunnel 与 VPN。
func (e *ImpactEngine) traverseTransportAndServices(
	ctx context.Context, dbName, uri string,
	nodeMap map[string]*AffectedNode, relMap map[string]AffectedRel,
) error {
	rawID := cleanEntityID(uri)

	// 查询以该节点为端点的 Tunnel（支持原始 ID 与带前缀 URI）
	tunnelCypher := "MATCH (t:Tunnel {_db: $_db}) " +
		"WHERE t.src_device = $uri OR t.dst_device = $uri OR t.src_device = $raw_id OR t.dst_device = $raw_id " +
		"   OR (t.tunnel_id IS NOT NULL AND t.tunnel_id CONTAINS $raw_id) " +
		"   OR (t.name IS NOT NULL AND t.name CONTAINS $raw_id) " +
		"OPTIONAL MATCH (t)-[r:TUNNEL_FOR]->(v:VPN {_db: $_db}) " +
		"RETURN t.uri AS tunnel_uri, properties(t) AS tunnel_props, v.uri AS vpn_uri, properties(v) AS vpn_props"

	rows, err := e.gdb.Query(ctx, dbName, tunnelCypher, map[string]any{
		"_db":    dbName,
		"uri":    uri,
		"raw_id": rawID,
	})
	if err == nil {
		for _, row := range rows {
			tURI, _ := row["tunnel_uri"].(string)
			if tURI != "" {
				if _, ok := nodeMap[tURI]; !ok {
					tProps, _ := row["tunnel_props"].(map[string]any)
					nodeMap[tURI] = &AffectedNode{
						URI:      tURI,
						Label:    "Tunnel",
						Distance: 2,
						Details:  tProps,
					}
				}
				vURI, _ := row["vpn_uri"].(string)
				if vURI != "" {
					if _, ok := nodeMap[vURI]; !ok {
						vProps, _ := row["vpn_props"].(map[string]any)
						nodeMap[vURI] = &AffectedNode{
							URI:      vURI,
							Label:    "VPN",
							Distance: 3,
							Details:  vProps,
						}
					}
					key := fmt.Sprintf("TUNNEL_FOR:%s->%s", tURI, vURI)
					relMap[key] = AffectedRel{
						Type: "TUNNEL_FOR",
						From: tURI,
						To:   vURI,
					}
				}
			}
		}
	}

	// 查询 SegmentList 途径包含此节点的 Tunnel
	segCypher := "MATCH (s:SegmentList {_db: $_db})-[r1:SEGMENT_LIST_OF]->(t:Tunnel {_db: $_db}) " +
		"WHERE any(hop IN s.hops WHERE hop = $uri OR hop = $raw_id OR toString(hop) CONTAINS $raw_id OR toString(hop) CONTAINS $uri) " +
		"OPTIONAL MATCH (t)-[r2:TUNNEL_FOR]->(v:VPN {_db: $_db}) " +
		"RETURN t.uri AS tunnel_uri, properties(t) AS tunnel_props, v.uri AS vpn_uri, properties(v) AS vpn_props, s.uri AS seg_uri"

	segRows, err := e.gdb.Query(ctx, dbName, segCypher, map[string]any{
		"_db":    dbName,
		"uri":    uri,
		"raw_id": rawID,
	})
	if err == nil {
		for _, row := range segRows {
			tURI, _ := row["tunnel_uri"].(string)
			if tURI != "" {
				if _, ok := nodeMap[tURI]; !ok {
					tProps, _ := row["tunnel_props"].(map[string]any)
					nodeMap[tURI] = &AffectedNode{
						URI:      tURI,
						Label:    "Tunnel",
						Distance: 2,
						Details:  tProps,
					}
				}
				vURI, _ := row["vpn_uri"].(string)
				if vURI != "" {
					if _, ok := nodeMap[vURI]; !ok {
						vProps, _ := row["vpn_props"].(map[string]any)
						nodeMap[vURI] = &AffectedNode{
							URI:      vURI,
							Label:    "VPN",
							Distance: 3,
							Details:  vProps,
						}
					}
					key := fmt.Sprintf("TUNNEL_FOR:%s->%s", tURI, vURI)
					relMap[key] = AffectedRel{
						Type: "TUNNEL_FOR",
						From: tURI,
						To:   vURI,
					}
				}
			}
		}
	}

	return nil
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
func (e *ImpactEngine) evaluateSliceRedundancy(
	ctx context.Context, dbName, sourceURI string, res *ImpactResult,
) {
	affectedVPNMap := make(map[string]bool)
	for _, v := range res.ServiceImpact.AffectedVPNs {
		affectedVPNMap[v.URI] = true
		affectedVPNMap[cleanEntityID(v.URI)] = true
	}

	// 1. 若图中定义了 Network_Slice 实体，优先评估切片
	sliceCypher := "MATCH (s:Network_Slice {_db: $_db}) RETURN s.uri AS uri, properties(s) AS props"
	rows, err := e.gdb.Query(ctx, dbName, sliceCypher, map[string]any{"_db": dbName})
	if err == nil && len(rows) > 0 {
		for _, row := range rows {
			sliceURI, _ := row["uri"].(string)
			props, _ := row["props"].(map[string]any)

			vpnID, _ := props["vpn_id"].(string)
			isRelated := affectedVPNMap[sliceURI] || (vpnID != "" && (affectedVPNMap[vpnID] || affectedVPNMap["vpn:"+vpnID]))

			if isRelated {
				hasProtection := false
				if prot, ok := props["has_protection"].(bool); ok && prot {
					hasProtection = true
				} else if pt, ok := props["path_count"].(int64); ok && pt > 1 {
					hasProtection = true
				} else if pt, ok := props["path_count"].(int); ok && pt > 1 {
					hasProtection = true
				}

				item := AffectedNode{
					URI:      sliceURI,
					Label:    "Network_Slice",
					Distance: 3,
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

	// 2. 真实承载业务分析：若图中未显式定义 Network_Slice，则将受影响的 Tunnel 专线作为业务承载切片评估
	if len(res.ServiceImpact.InterruptedSlices)+len(res.ServiceImpact.DegradedSlices) == 0 {
		for _, tun := range res.ServiceImpact.AffectedTunnels {
			props := tun.Details
			hasProtection := false
			if pt, ok := props["path_count"].(int64); ok && pt > 1 {
				hasProtection = true
			} else if pt, ok := props["path_count"].(int); ok && pt > 1 {
				hasProtection = true
			} else if name, ok := props["name"].(string); ok && (strings.Contains(name, "path1") || strings.Contains(name, "backup")) {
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

// evaluateSPOFRisks 检测失去冗余退化为单挂（Single Point of Failure）的邻居节点。
func (e *ImpactEngine) evaluateSPOFRisks(
	ctx context.Context, dbName, sourceURI string, res *ImpactResult,
) {
	rawSourceID := cleanEntityID(sourceURI)

	// 针对每个受波及的 Device，检查其剩余有效互联链路
	for _, dev := range res.PhysicalImpact.Devices {
		peerRawID := cleanEntityID(dev.URI)

		// 1. 尝试直接图边统计
		cypher := "MATCH (d:Device {_db: $_db, uri: $dev_uri})-[r:CONNECTS_TO]-(other:Device {_db: $_db}) " +
			"WHERE other.uri <> $source_uri " +
			"RETURN count(r) AS remaining_links"

		rows, err := e.gdb.Query(ctx, dbName, cypher, map[string]any{
			"_db":        dbName,
			"dev_uri":    dev.URI,
			"source_uri": sourceURI,
		})
		if err == nil && len(rows) > 0 {
			var remaining int64
			if cnt, ok := rows[0]["remaining_links"].(int64); ok && cnt > 0 {
				remaining = cnt
				if remaining <= 1 {
					res.SPOFRisks = append(res.SPOFRisks, fmt.Sprintf(
						"设备 %s 失去主上行，当前剩余上行数仅为 %d 条，存在单点故障 (SPOF) 风险",
						dev.URI, remaining,
					))
					continue
				}
			}
		}

		// 2. 现实 Link 桥接统计
		linkCypher := "MATCH (l:Link {_db: $_db}) " +
			"WHERE l.source_node = $peer_id OR l.dest_node = $peer_id " +
			"   OR l.source_node = $peer_uri OR l.dest_node = $peer_uri " +
			"RETURN count(l) AS total_links"
		lRows, err := e.gdb.Query(ctx, dbName, linkCypher, map[string]any{
			"_db":      dbName,
			"peer_id":  peerRawID,
			"peer_uri": dev.URI,
		})
		if err != nil || len(lRows) == 0 {
			continue
		}

		var total int64
		if cnt, ok := lRows[0]["total_links"].(int64); ok {
			total = cnt
		} else if cnt, ok := lRows[0]["total_links"].(int); ok {
			total = int64(cnt)
		}

		// 统计该邻居与故障设备直连的链路数
		failedCypher := "MATCH (l:Link {_db: $_db}) " +
			"WHERE ((l.source_node = $peer_id AND l.dest_node = $src_id) " +
			"    OR (l.source_node = $src_id AND l.dest_node = $peer_id) " +
			"    OR (l.source_node = $peer_uri AND l.dest_node = $src_uri) " +
			"    OR (l.source_node = $src_uri AND l.dest_node = $peer_uri)) " +
			"RETURN count(l) AS failed_links"
		fRows, _ := e.gdb.Query(ctx, dbName, failedCypher, map[string]any{
			"_db":      dbName,
			"peer_id":  peerRawID,
			"src_id":   rawSourceID,
			"peer_uri": dev.URI,
			"src_uri":  sourceURI,
		})

		var failed int64
		if len(fRows) > 0 {
			if cnt, ok := fRows[0]["failed_links"].(int64); ok {
				failed = cnt
			} else if cnt, ok := fRows[0]["failed_links"].(int); ok {
				failed = int64(cnt)
			}
		}

		remaining := total - failed
		if total > 0 && remaining <= 1 {
			res.SPOFRisks = append(res.SPOFRisks, fmt.Sprintf(
				"设备 %s 失去与故障源相连的 %d 条链路，当前剩余可用上行仅为 %d 条，退化为单点故障 (SPOF)",
				dev.URI, failed, remaining,
			))
		}
	}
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
