package engine

import (
	"fmt"
	"slices"
	"testing"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

// ---------------------------------------------------------------------------
// 旧版 golden 对比的场景定义。
// legacyScenarios 是场景的唯一出处：testdata/legacy/scenarios/*.json 由它导出（见 impact_legacy_export_test.go），
// 旧版引擎和当前引擎读同一份 JSON。
// 每个请求里的 SPOF 声明只描述 SPOF 规则修订 (07-1) 带来的差异，其余输出必须与旧版 golden 一致。
// 带继承链标签的场景另配一份单标签对照图（TwinOf）：旧版引擎在多标签节点上取错标签，它在这类图上的输出不能当基线。
// ---------------------------------------------------------------------------

// legacySpofLinkRemainingZero 是旧版引擎在 Link 模型剩余 0 条时的措辞：
// 与剩余 1 条同样报“退化为单点故障”，没有区分完全失联。
const legacySpofLinkRemainingZero = "设备 device:%s 失去与故障源相连的 %d 条链路，当前剩余可用上行仅为 0 条，退化为单点故障 (SPOF)"

// legacySpofLinkZero 返回旧版 Link 模型剩余 0 条告警的文案，lost 为失去的链路数。
func legacySpofLinkZero(id string, lost int) string {
	return fmt.Sprintf(legacySpofLinkRemainingZero, id, lost)
}

// legacyDevice 构造带完整标签链的设备节点，URI 与 serial_number 同为传入的 ID。
func legacyDevice(id string, labels ...string) assembler.Node {
	return assembler.Node{
		Labels: labels,
		URI:    "device:" + id,
		Props:  map[string]any{"name": id, "serial_number": id},
	}
}

// legacyRel 构造任意类型、任意两个 URI 之间的关系。
func legacyRel(relType, fromURI, toURI string) assembler.Relation {
	return assembler.Relation{Type: relType, From: fromURI, To: toURI}
}

// legacyRing 返回四节点环网 S→A→B→C→S，节点标签由 labels 决定。
func legacyRing(labels ...string) legacyGraph {
	return legacyGraph{
		Nodes: []assembler.Node{
			legacyDevice("S", labels...), legacyDevice("A", labels...),
			legacyDevice("B", labels...), legacyDevice("C", labels...),
		},
		Relations: []assembler.Relation{
			scenarioEdge("S", "A"), scenarioEdge("A", "B"), scenarioEdge("B", "C"), scenarioEdge("C", "S"),
		},
	}
}

// legacyQueries 返回对 sources 逐个做指定深度分析的请求，不带 SPOF 声明。
func legacyQueries(depth int, sources ...string) []legacyQuery {
	out := make([]legacyQuery, 0, len(sources))
	for _, src := range sources {
		out = append(out, legacyQuery{Source: src, Depth: depth})
	}
	return out
}

// legacySingleLabel 返回图的副本：每个节点的标签只留最具体的一个，其余不变。
func legacySingleLabel(g legacyGraph) legacyGraph {
	out := legacyGraph{Relations: g.Relations, Nodes: make([]assembler.Node, len(g.Nodes))}
	for i, n := range g.Nodes {
		out.Nodes[i] = n
		out.Nodes[i].Labels = []string{n.MostSpecificLabel()}
	}
	return out
}

// legacyTwin 返回 base 的单标签对照场景：图只差标签，请求连同 SPOF 声明一起复制。
// base 与对照图共用同一份 golden 当基线，所以声明在 base 的请求上写。
func legacyTwin(name, description string, base legacyScenario) legacyScenario {
	return legacyScenario{
		Name:        name,
		Description: description,
		Graph:       legacySingleLabel(base.Graph),
		Queries:     slices.Clone(base.Queries),
		TwinOf:      base.Name,
	}
}

// legacyScenarios 返回全部旧版对比场景，顺序即导出与比对顺序。
// mock_netbox 依赖测试夹具与本体文件，所以需要 t 来组装。
func legacyScenarios(t testing.TB) []legacyScenario {
	chainNodes, chainRels := scenarioDeviceChain()
	bridgeNodes, bridgeRels := linkBridgeGraph()
	mock := newMockNetboxModel(t)

	ring := legacyScenario{
		Name:        "ring4",
		Description: "四节点环网。故障源两侧的直连邻居各剩 1 条环内链路，降级但不失联；对侧节点剩 2 条不告警。同时是 multi_label 的单标签对照图。",
		Graph:       legacyRing("Device"),
		TwinOf:      "multi_label",
		Queries: []legacyQuery{
			{Source: "device:S", Depth: 3},
			{Source: "device:A", Depth: 1},
			{Source: "device:S", Depth: 2},
		},
	}
	multiLabel := legacyScenario{
		Name:        "multi_label",
		Description: "继承链多标签节点（Resource + Device）组成的环网：标签取最具体的一个，设备仍要归入物理层并参与 SPOF 判断。旧版在这份图上取错标签，对比基线是 ring4 的 golden。",
		Graph:       legacyRing("Resource", "Device"),
		Queries:     []legacyQuery{{Source: "device:S", Depth: 2}},
	}

	crossNodes, crossRels := crossLayerGraph()
	crossLayer := legacyScenario{
		Name:        "cross_layer",
		Description: "跨层穿透图（与 crossLayerGraph 夹具同源）：物理、协议、隧道、SegmentList、VPN、Network_Slice 与 SPOF 全部涉及；另以接口为故障源查一次。两台设备带继承链标签，旧版在这份图上取错标签，对比基线是 cross_layer_single_label 的 golden。",
		Graph:       legacyGraph{Nodes: crossNodes, Relations: crossRels},
		Queries: []legacyQuery{
			{Source: "device:Core-R01", Depth: 2},
			{Source: "iface:Core-R01_GE1/0/1", Depth: 2},
		},
	}
	crossTwin := legacyTwin("cross_layer_single_label",
		"cross_layer 的单标签对照图：节点、关系与请求完全相同，只把继承链标签换成最具体的一个。", crossLayer)

	mockGraph := legacyGraph{Nodes: mock.Nodes, Relations: mock.Relations}
	mockSources := []string{"device:SN12345", "device:SN12346", "device:SN12347"}
	mockNetbox := legacyScenario{
		Name:        "mock_netbox",
		Description: "testdata/mock_netbox 夹具经采集管线组装出的图，三台设备各作一次故障源。管线产出的节点都带继承链标签，旧版在这份图上取错标签，三台设备的爆炸半径都是空的；对比基线是 mock_netbox_single_label 的 golden。",
		Graph:       mockGraph,
		Queries:     legacyQueries(3, mockSources...),
	}
	// SN12346 在中间：它故障后两侧的设备都只剩 0 条上行，旧版不告警，当前按完全失联告警。
	mockNetbox.Queries[1].SPOFAdded = []string{spofIsolated("SN12345"), spofIsolated("SN12347")}
	mockTwin := legacyTwin("mock_netbox_single_label",
		"mock_netbox 的单标签对照图：节点、关系与请求完全相同，只把继承链标签换成最具体的一个。", mockNetbox)

	return []legacyScenario{
		ring,
		{
			Name:        "dual_homing",
			Description: "双归上行：Leaf 双挂 U1/U2，U1/U2 汇聚到 Core，Core 经 Super 到 Peer。",
			Graph: legacyGraph{
				Nodes: scenarioDevices("Leaf", "U1", "U2", "Core", "Super", "Peer"),
				Relations: []assembler.Relation{
					scenarioEdge("Leaf", "U1"), scenarioEdge("Leaf", "U2"),
					scenarioEdge("U1", "Core"), scenarioEdge("U2", "Core"),
					scenarioEdge("Core", "Super"), scenarioEdge("Super", "Peer"),
				},
			},
			Queries: []legacyQuery{
				{Source: "device:U1", Depth: 2},
				{Source: "device:U1", Depth: 3},
				{Source: "device:Leaf", Depth: 3},
			},
		},
		{
			Name:        "star_single_homed",
			Description: "单挂星型：五台邻居都只有一条连向故障源的图边。旧版不输出 SPOF，当前按完全失联逐台告警，评分与级别随之变化。",
			Graph: legacyGraph{
				Nodes: scenarioDevices("S", "P1", "P2", "P3", "P4", "P5"),
				Relations: []assembler.Relation{
					scenarioEdge("S", "P1"), scenarioEdge("S", "P2"), scenarioEdge("S", "P3"),
					scenarioEdge("S", "P4"), scenarioEdge("S", "P5"),
				},
			},
			Queries: []legacyQuery{{
				Source: "device:S", Depth: 2,
				SPOFAdded: []string{
					spofIsolated("P1"), spofIsolated("P2"), spofIsolated("P3"),
					spofIsolated("P4"), spofIsolated("P5"),
				},
			}},
		},
		{
			Name:        "chain",
			Description: "六台设备首尾相连的链路（与 scenarioDeviceChain 夹具同源），相邻两台之间既有 CONNECTS_TO 图边也有 Link 节点；深度 1、2、3、5 各查一次。",
			Graph:       legacyGraph{Nodes: chainNodes, Relations: chainRels},
			Queries: []legacyQuery{
				{Source: "device:D0", Depth: 1},
				{Source: "device:D0", Depth: 2},
				{Source: "device:D0", Depth: 3},
				{Source: "device:D0", Depth: 5},
			},
		},
		{
			Name:        "link_parallel",
			Description: "Link 属性桥接：S 与 P 之间两条并行链路，P 另带两条下行。P 为故障源时三台邻居剩余 0 条，旧版写“退化为单点故障”，当前写“完全失联”。",
			Graph: legacyGraph{
				Nodes: append(scenarioDevices("S", "P", "U", "R"),
					scenarioLink("L1", "S", "P"), scenarioLink("L2", "S", "P"),
					scenarioLink("L3", "P", "U"), scenarioLink("L4", "P", "R")),
			},
			Queries: []legacyQuery{
				{Source: "device:S", Depth: 1},
				{
					Source: "device:P", Depth: 1,
					SPOFRemoved: []string{legacySpofLinkZero("S", 2), legacySpofLinkZero("U", 1), legacySpofLinkZero("R", 1)},
					SPOFAdded:   []string{spofLinkIsolated("S", 2), spofLinkIsolated("U", 1), spofLinkIsolated("R", 1)},
				},
			},
		},
		{
			Name:        "link_srlg",
			Description: "共享物理路径：L 到 U1、U2 的两条链路同属 srlg_id=F1。两个引擎都只按链路条数判断，不识别共享风险，U1、U2 各自按单条链路处理。",
			Graph: legacyGraph{
				Nodes: append(scenarioDevices("L", "U1", "U2"),
					scenarioSharedPathLink("SL1", "L", "U1", "F1"), scenarioSharedPathLink("SL2", "L", "U2", "F1")),
			},
			Queries: []legacyQuery{{
				Source: "device:L", Depth: 1,
				SPOFRemoved: []string{legacySpofLinkZero("U1", 1), legacySpofLinkZero("U2", 1)},
				SPOFAdded:   []string{spofLinkIsolated("U1", 1), spofLinkIsolated("U2", 1)},
			}},
		},
		{
			Name:        "isolated",
			Description: "孤立的设备：没有任何邻居，结果为空，走低风险默认建议。",
			Graph:       legacyGraph{Nodes: scenarioDevices("N")},
			Queries:     []legacyQuery{{Source: "device:N", Depth: 3}},
		},
		{
			Name:        "triangle",
			Description: "三节点三角环，带环路的路径枚举：两台邻居都还剩 1 条环内链路，降级但不失联。",
			Graph: legacyGraph{
				Nodes: scenarioDevices("A", "B", "C"),
				Relations: []assembler.Relation{
					scenarioEdge("A", "B"), scenarioEdge("B", "C"), scenarioEdge("C", "A"),
				},
			},
			Queries: []legacyQuery{{Source: "device:A", Depth: 2}},
		},
		{
			Name:        "control_plane",
			Description: "带接口与控制面会话的单挂邻居：HAS_INTERFACE、RUNS_ISIS、入向的 BGP_PEER 与 CONNECTS_TO 混合。旧版对只连着故障源的 D2 不输出 SPOF，当前按完全失联告警。",
			Graph: legacyGraph{
				Nodes: append(scenarioDevices("D1", "D2"),
					assembler.Node{Labels: []string{"Interface"}, URI: "iface:D1_GE0/0/1", Props: map[string]any{"name": "GE0/0/1", "device_serial": "D1"}},
					assembler.Node{Labels: []string{"ISIS"}, URI: "isis:100", Props: map[string]any{"process": "100"}},
					assembler.Node{Labels: []string{"BGP"}, URI: "bgp:10.0.0.2", Props: map[string]any{"peer_ip": "10.0.0.2"}},
				),
				Relations: []assembler.Relation{
					scenarioEdge("D1", "D2"),
					legacyRel("HAS_INTERFACE", "device:D1", "iface:D1_GE0/0/1"),
					legacyRel("RUNS_ISIS", "iface:D1_GE0/0/1", "isis:100"),
					legacyRel("BGP_PEER", "bgp:10.0.0.2", "device:D1"),
				},
			},
			Queries: []legacyQuery{{
				Source: "device:D1", Depth: 2,
				SPOFAdded: []string{spofIsolated("D2")},
			}},
		},
		{
			Name:        "slice_protection",
			Description: "传输与业务层：隧道分别经端点（完整 URI / 设备 ID）、名称、tunnel_id、SegmentList.hops 命中故障源；VPN 与切片分成硬中断和降级；TUNNEL_FOR 指向非 VPN 节点、隧道与切片关联不到故障源的都不出现。",
			Graph: legacyGraph{
				Nodes: append(scenarioDevices("PE1", "PE2", "PE3", "CE1"),
					assembler.Node{Labels: []string{"Tunnel"}, URI: "tunnel:T1", Props: map[string]any{"src_device": "device:PE1"}},
					assembler.Node{Labels: []string{"Tunnel"}, URI: "tunnel:T2", Props: map[string]any{"dst_device": "PE1"}},
					assembler.Node{Labels: []string{"Tunnel"}, URI: "tunnel:T3", Props: map[string]any{"name": "tun-PE1-primary"}},
					assembler.Node{Labels: []string{"Tunnel"}, URI: "tunnel:T4", Props: map[string]any{"tunnel_id": "tid-PE1-777"}},
					assembler.Node{Labels: []string{"Tunnel"}, URI: "tunnel:T5", Props: map[string]any{"src_device": "device:PE2"}},
					assembler.Node{Labels: []string{"Tunnel"}, URI: "tunnel:T6", Props: map[string]any{"src_device": "device:PE1"}},
					assembler.Node{Labels: []string{"Tunnel"}, URI: "tunnel:T7", Props: map[string]any{"src_device": "device:PE2"}},
					assembler.Node{Labels: []string{"SegmentList"}, URI: "segment_list:SL1", Props: map[string]any{"hops": []string{"device:PE2", "PE1", "device:PE3"}}},
					assembler.Node{Labels: []string{"VPN"}, URI: "vpn:V1", Props: map[string]any{"vpn_id": "V1"}},
					assembler.Node{Labels: []string{"VPN"}, URI: "vpn:V2", Props: map[string]any{"vpn_id": "V2"}},
					assembler.Node{Labels: []string{"VPN"}, URI: "vpn:V3", Props: map[string]any{"vpn_id": "V3"}},
					assembler.Node{Labels: []string{"Service"}, URI: "svc:OTHER", Props: map[string]any{"name": "other"}},
					assembler.Node{Labels: []string{"Network_Slice"}, URI: "slice:A", Props: map[string]any{"vpn_id": "V1", "has_protection": false}},
					assembler.Node{Labels: []string{"Network_Slice"}, URI: "slice:B", Props: map[string]any{"vpn_id": "vpn:V1", "path_count": 2}},
					assembler.Node{Labels: []string{"Network_Slice"}, URI: "slice:C", Props: map[string]any{"vpn_id": "V2", "has_protection": true}},
					assembler.Node{Labels: []string{"Network_Slice"}, URI: "slice:D", Props: map[string]any{"vpn_id": "V3", "path_count": 1}},
					assembler.Node{Labels: []string{"Network_Slice"}, URI: "slice:E", Props: map[string]any{"vpn_id": "V9"}},
				),
				Relations: []assembler.Relation{
					scenarioEdge("PE1", "PE2"), scenarioEdge("PE1", "PE3"),
					scenarioEdge("PE2", "PE3"), scenarioEdge("CE1", "PE2"),
					legacyRel("TUNNEL_FOR", "tunnel:T1", "vpn:V1"),
					legacyRel("TUNNEL_FOR", "tunnel:T2", "vpn:V2"),
					legacyRel("TUNNEL_FOR", "tunnel:T3", "vpn:V2"),
					legacyRel("TUNNEL_FOR", "tunnel:T4", "vpn:V1"),
					legacyRel("SEGMENT_LIST_OF", "segment_list:SL1", "tunnel:T5"),
					legacyRel("TUNNEL_FOR", "tunnel:T5", "vpn:V3"),
					legacyRel("TUNNEL_FOR", "tunnel:T6", "svc:OTHER"),
					legacyRel("TUNNEL_FOR", "tunnel:T7", "vpn:V1"),
				},
			},
			Queries: []legacyQuery{{Source: "device:PE1", Depth: 1}},
		},
		multiLabel,
		crossLayer,
		crossTwin,
		{
			Name:        "link_bridge",
			Description: "纯 Link 属性桥接图（与 linkBridgeGraph 夹具同源），没有 CONNECTS_TO 图边：别名解析、Link 级 SPOF，以及没有 Network_Slice 时的 Tunnel_Service 回退。",
			Graph:       legacyGraph{Nodes: bridgeNodes, Relations: bridgeRels},
			Queries:     []legacyQuery{{Source: "device:SRC", Depth: 1}},
		},
		mockNetbox,
		mockTwin,
	}
}
