package engine

import (
	"fmt"
	"testing"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

// 星型单挂：S 的 5 台邻居各自只有连向 S 的一条边，故障后全部失联。
// 得分恰好落在 CRITICAL 的 75 分线上，用来钉住“无切片中断时按得分定级”的阈值。
func TestImpactEngine_Scenario_SingleHomedNeighbors(t *testing.T) {
	const neighbors = 5
	nodes, rels := scenarioDevices("S"), make([]assembler.Relation, 0, neighbors)
	want := scenarioWant{
		label: "Device", level: "CRITICAL", score: 75, maxDepth: 3, // 5 台设备 ×5 + 5 条 SPOF ×10
		actions: []string{wantActionSPOF},
		summary: ImpactSummary{TotalDevices: neighbors},
	}
	for i := 1; i <= neighbors; i++ {
		id := fmt.Sprintf("P%d", i)
		nodes = append(nodes, scenarioDevice(id))
		rels = append(rels, scenarioEdge("S", id))
		want.rels = append(want.rels, "CONNECTS_TO:device:S->device:"+id)
		want.affected = append(want.affected, "device:"+id)
		want.devices = append(want.devices, "device:"+id)
		want.spof = append(want.spof, spofIsolated(id))
	}
	assertScenario(t, scenarioEngine(t, nodes, rels), "device:S", 3, want)
}

// 邻居两侧都有冗余：S 只连 A、B，A、B 各自再连到 C、D，没有任何设备失去冗余。
// 得分 20 恰好落在 MEDIUM 线上，用来钉住阈值是“大于等于”。
func TestImpactEngine_Scenario_RedundantNeighbors(t *testing.T) {
	assertScenario(t, scenarioEngine(t, scenarioDevices("S", "A", "B", "C", "D"), []assembler.Relation{
		scenarioEdge("S", "A"), scenarioEdge("S", "B"),
		scenarioEdge("A", "C"), scenarioEdge("A", "D"), scenarioEdge("B", "C"), scenarioEdge("B", "D"),
	}), "device:S", 2, scenarioWant{
		label: "Device", level: "MEDIUM", score: 20, maxDepth: 2, // 4 台设备 ×5
		affected: []string{"device:A", "device:B", "device:C", "device:D"},
		dist:     map[string]int{"device:A": 1, "device:B": 1, "device:C": 2, "device:D": 2},
		rels: []string{
			"CONNECTS_TO:device:S->device:A", "CONNECTS_TO:device:S->device:B",
			"CONNECTS_TO:device:A->device:C", "CONNECTS_TO:device:A->device:D",
			"CONNECTS_TO:device:B->device:C", "CONNECTS_TO:device:B->device:D",
		},
		devices: []string{"device:A", "device:B", "device:C", "device:D"},
		actions: []string{wantActionLowRisk},
		summary: ImpactSummary{TotalDevices: 4},
	})
}

// 控制面：R 只带一个接口、接口上跑 ISIS、一个入向的 BGP 对等体，没有邻居设备。
// ISIS 与 BGP 各记 5 分，合计 10 分仍是 LOW。
func TestImpactEngine_Scenario_ControlPlaneOnly(t *testing.T) {
	nodes := []assembler.Node{
		scenarioDevice("R"),
		{Labels: []string{"Interface"}, URI: "iface:R_GE0/0/1", Props: map[string]any{"device_serial": "R"}},
		{Labels: []string{"ISIS"}, URI: "isis:R_GE0/0/1", Props: map[string]any{"process": "100"}},
		{Labels: []string{"BGP"}, URI: "bgp:10.0.0.1", Props: map[string]any{"peer_ip": "10.0.0.1"}},
	}
	rels := []assembler.Relation{
		{Type: "HAS_INTERFACE", From: "device:R", To: "iface:R_GE0/0/1"},
		{Type: "RUNS_ON", From: "iface:R_GE0/0/1", To: "isis:R_GE0/0/1"},
		{Type: "BGP_PEER", From: "bgp:10.0.0.1", To: "device:R"}, // 入向边
	}
	assertScenario(t, scenarioEngine(t, nodes, rels), "device:R", 3, scenarioWant{
		label: "Device", level: "LOW", score: 10, maxDepth: 3,
		affected: []string{"bgp:10.0.0.1", "iface:R_GE0/0/1", "isis:R_GE0/0/1"},
		dist:     map[string]int{"bgp:10.0.0.1": 1, "iface:R_GE0/0/1": 1, "isis:R_GE0/0/1": 2},
		rels: []string{
			"BGP_PEER:bgp:10.0.0.1->device:R", "HAS_INTERFACE:device:R->iface:R_GE0/0/1",
			"RUNS_ON:iface:R_GE0/0/1->isis:R_GE0/0/1",
		},
		interfaces: []string{"iface:R_GE0/0/1"},
		isis:       []string{"isis:R_GE0/0/1"},
		bgp:        []string{"bgp:10.0.0.1"},
		actions:    []string{wantActionLowRisk},
		summary:    ImpactSummary{TotalInterfaces: 1, TotalProtocols: 2},
	})
}

// 业务切片：隧道 T1 途经 SRC 并承载 V1，切片 S1 挂在 V1 上。得分不封顶，
// 中断 30 分、降级 15 分与 VPN 10 分的权重，以及“有中断切片即 CRITICAL、有降级切片即 HIGH”的定级都靠它钉住。
func TestImpactEngine_Scenario_SliceProtection(t *testing.T) {
	unprotected := scenarioWant{
		level: "CRITICAL", score: 40, // 30 + VPN 10
		interrupted: []string{"Network_Slice:slice:S1"},
		actions:     []string{fmt.Sprintf(wantActionInterrupted, 1)},
		summary:     ImpactSummary{TotalTunnels: 1, TotalVPNs: 1, TotalSlices: 1, InterruptedCount: 1},
	}
	protected := scenarioWant{
		level: "HIGH", score: 25, // 15 + VPN 10
		degraded: []string{"Network_Slice:slice:S1"},
		actions:  []string{fmt.Sprintf(wantActionDegraded, 1)},
		summary:  ImpactSummary{TotalTunnels: 1, TotalVPNs: 1, TotalSlices: 1, DegradedCount: 1},
	}

	tests := []struct {
		name       string
		tunnelProp map[string]any // 为 nil 时隧道以 src_device 命中 SRC
		sliceProp  map[string]any
		want       scenarioWant
	}{
		{
			name:      "无保护切片硬中断",
			sliceProp: map[string]any{"vpn_id": "V1", "has_protection": false},
			want:      unprotected,
		},
		{
			name:      "有保护切片降级",
			sliceProp: map[string]any{"vpn_id": "V1", "has_protection": true},
			want:      protected,
		},
		{
			name:      "路径数大于 1 视为有保护",
			sliceProp: map[string]any{"vpn_id": "V1", "path_count": float64(2)},
			want:      protected,
		},
		{
			name:      "路径数为 1 视为无保护",
			sliceProp: map[string]any{"vpn_id": "V1", "path_count": float64(1)},
			want:      unprotected,
		},
		{
			name:      "切片 vpn_id 带 vpn: 前缀也能挂到受影响的 VPN",
			sliceProp: map[string]any{"vpn_id": "vpn:V1"},
			want:      unprotected,
		},
		{
			name:       "隧道名含设备 ID 即视为途经故障源",
			tunnelProp: map[string]any{"name": "SRC-to-PEER"},
			sliceProp:  map[string]any{"vpn_id": "V1"},
			want:       unprotected,
		},
		{
			name:       "隧道起点以完整 URI 命中",
			tunnelProp: map[string]any{"src_device": "device:SRC"},
			sliceProp:  map[string]any{"vpn_id": "V1"},
			want:       unprotected,
		},
		{
			name:       "隧道终点命中",
			tunnelProp: map[string]any{"dst_device": "SRC"},
			sliceProp:  map[string]any{"vpn_id": "V1"},
			want:       unprotected,
		},
		{
			name:       "隧道终点以完整 URI 命中",
			tunnelProp: map[string]any{"dst_device": "device:SRC"},
			sliceProp:  map[string]any{"vpn_id": "V1"},
			want:       unprotected,
		},
		{
			name:       "隧道 ID 含设备 ID 即视为途经故障源",
			tunnelProp: map[string]any{"tunnel_id": "tun-SRC-01"},
			sliceProp:  map[string]any{"vpn_id": "V1"},
			want:       unprotected,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tunnelProp := tt.tunnelProp
			if tunnelProp == nil {
				tunnelProp = map[string]any{"src_device": "SRC"}
			}
			nodes := []assembler.Node{
				scenarioDevice("SRC"),
				{Labels: []string{"Tunnel"}, URI: "tunnel:T1", Props: tunnelProp},
				{Labels: []string{"VPN"}, URI: "vpn:V1", Props: map[string]any{"vpn_id": "V1"}},
				{Labels: []string{"Network_Slice"}, URI: "slice:S1", Props: tt.sliceProp},
			}
			rels := []assembler.Relation{{Type: "TUNNEL_FOR", From: "tunnel:T1", To: "vpn:V1"}}
			// 切片不进 affected_nodes，只出现在 interrupted_slices / degraded_slices 里。
			tt.want.label, tt.want.maxDepth = "Device", 3
			tt.want.affected = []string{"tunnel:T1", "vpn:V1"}
			tt.want.dist = map[string]int{"tunnel:T1": 2, "vpn:V1": 3}
			tt.want.rels = []string{"TUNNEL_FOR:tunnel:T1->vpn:V1"}
			tt.want.tunnels, tt.want.vpns = []string{"tunnel:T1"}, []string{"vpn:V1"}
			assertScenario(t, scenarioEngine(t, nodes, rels), "device:SRC", 3, tt.want)
		})
	}
}

// TUNNEL_FOR 只认带 VPN 标签的目标：指向其他类型节点时，隧道本身受影响，但不产生受影响的 VPN 与关系。
// 图里没有 Network_Slice，这条隧道按既有的 Tunnel_Service 回退规则评估为中断。
func TestImpactEngine_Scenario_TunnelForNonVPN(t *testing.T) {
	nodes := []assembler.Node{
		scenarioDevice("SRC"),
		{Labels: []string{"Tunnel"}, URI: "tunnel:T1", Props: map[string]any{"src_device": "SRC"}},
		{Labels: []string{"Other"}, URI: "other:X"},
	}
	rels := []assembler.Relation{{Type: "TUNNEL_FOR", From: "tunnel:T1", To: "other:X"}}
	assertScenario(t, scenarioEngine(t, nodes, rels), "device:SRC", 3, scenarioWant{
		label: "Device", level: "CRITICAL", score: 30, maxDepth: 3, // 1 条 Tunnel_Service 中断 ×30
		affected:    []string{"tunnel:T1"},
		dist:        map[string]int{"tunnel:T1": 2},
		tunnels:     []string{"tunnel:T1"},
		interrupted: []string{"Tunnel_Service:tunnel:T1"},
		actions:     []string{fmt.Sprintf(wantActionInterrupted, 1)},
		summary:     ImpactSummary{TotalTunnels: 1, TotalSlices: 1, InterruptedCount: 1},
	})
}

// 三角环 S—A—X：X 既与故障源直连，又经 A 一跳可达，跳数取最短的一条。
// S 故障后 A 与 X 之间只剩彼此这一条边，两台都按“剩余 1 条”报降级。
func TestImpactEngine_Scenario_Triangle(t *testing.T) {
	assertScenario(t, scenarioEngine(t, scenarioDevices("S", "A", "X"), []assembler.Relation{
		scenarioEdge("S", "A"), scenarioEdge("S", "X"), scenarioEdge("A", "X"),
	}), "device:S", 3, scenarioWant{
		label: "Device", level: "MEDIUM", score: 30, maxDepth: 3, // 2 台设备 ×5 + 2 条 SPOF ×10
		affected: []string{"device:A", "device:X"},
		dist:     map[string]int{"device:A": 1, "device:X": 1},
		rels: []string{
			"CONNECTS_TO:device:S->device:A", "CONNECTS_TO:device:S->device:X", "CONNECTS_TO:device:A->device:X",
		},
		devices: []string{"device:A", "device:X"},
		spof:    []string{spofDegraded("A"), spofDegraded("X")},
		actions: []string{wantActionSPOF},
		summary: ImpactSummary{TotalDevices: 2},
	})
}

// SegmentList：某一跳等于设备 URI、等于设备 ID，或者只是包含设备 ID，都算这条隧道途经故障源。
func TestImpactEngine_Scenario_SegmentListHops(t *testing.T) {
	tests := []struct {
		name string
		hops []any
		hit  bool
	}{
		{name: "某一跳是设备 URI", hops: []any{"device:SRC", "device:PEER"}, hit: true},
		{name: "某一跳是设备 ID", hops: []any{"SRC", "PEER"}, hit: true},
		{name: "某一跳只是包含设备 ID", hops: []any{"via-SRC-egress"}, hit: true},
		{name: "各跳都与设备无关", hops: []any{"device:PEER", "via-PEER-egress"}, hit: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			nodes := []assembler.Node{
				scenarioDevice("SRC"),
				{Labels: []string{"SegmentList"}, URI: "segment_list:SL", Props: map[string]any{"hops": tt.hops}},
				{Labels: []string{"Tunnel"}, URI: "tunnel:T1", Props: map[string]any{"src_device": "OTHER"}},
				{Labels: []string{"VPN"}, URI: "vpn:V1"},
			}
			rels := []assembler.Relation{
				{Type: "SEGMENT_LIST_OF", From: "segment_list:SL", To: "tunnel:T1"},
				{Type: "TUNNEL_FOR", From: "tunnel:T1", To: "vpn:V1"},
			}
			want := scenarioWant{label: "Device", level: "LOW", score: 0, maxDepth: 3, actions: []string{wantActionLowRisk}}
			if tt.hit {
				// 命中后隧道与 VPN 进入结果；图中没有切片，隧道按 Tunnel_Service 回退评估为中断。
				want.level, want.score = "CRITICAL", 40 // 30 + VPN 10
				want.affected = []string{"tunnel:T1", "vpn:V1"}
				want.dist = map[string]int{"tunnel:T1": 2, "vpn:V1": 3}
				want.rels = []string{"TUNNEL_FOR:tunnel:T1->vpn:V1"}
				want.tunnels, want.vpns = []string{"tunnel:T1"}, []string{"vpn:V1"}
				want.interrupted = []string{"Tunnel_Service:tunnel:T1"}
				want.actions = []string{fmt.Sprintf(wantActionInterrupted, 1)}
				want.summary = ImpactSummary{TotalTunnels: 1, TotalVPNs: 1, TotalSlices: 1, InterruptedCount: 1}
			}
			assertScenario(t, scenarioEngine(t, nodes, rels), "device:SRC", 3, want)
		})
	}
}

// Link 端点写的是设备的序列号而不是 URI 里的 ID：桥接 BFS 仍按别名（serial_number / hostname / name）把对端解析到真实 URI。
// 这里让别名设备另有 2 条去往别处的链路，深度取 1，结果里只出现与故障源相连的那一条。
func TestImpactEngine_Scenario_LinkEndpointByAlias(t *testing.T) {
	nodes := append(scenarioDevices("SRC"), scenarioAliasedDevice(9),
		scenarioLink("L9", "SRC", "SN9"), scenarioLink("L8", "SN9", "U8"), scenarioLink("L7", "SN9", "U7"))
	assertScenario(t, scenarioEngine(t, nodes, nil), "device:SRC", 1, scenarioWant{
		label: "Device", level: "LOW", score: 5, maxDepth: 1, // 1 台设备 ×5
		affected: []string{"device:CHASSIS-9", "link:L9"},
		dist:     map[string]int{"device:CHASSIS-9": 1, "link:L9": 1},
		devices:  []string{"device:CHASSIS-9"},
		links:    []string{"link:L9"},
		actions:  []string{wantActionLowRisk},
		summary:  ImpactSummary{TotalDevices: 1, TotalLinks: 1},
	})
}

// 链路端点方向反过来写：故障源写在 dest_node 上。桥接 BFS 两端都要认，不能只把 source_node 当作本端。
// 对端只有这一条链路，按 Link 模型记失联：失去 1 条、剩余 0 条。
func TestImpactEngine_Scenario_LinkEndpointReversed(t *testing.T) {
	nodes := append(scenarioDevices("SRC", "PEER"), scenarioLink("L1", "PEER", "SRC"))
	assertScenario(t, scenarioEngine(t, nodes, nil), "device:SRC", 1, scenarioWant{
		label: "Device", level: "LOW", score: 15, maxDepth: 1, // 1 台设备 ×5 + 1 条 SPOF ×10
		affected: []string{"device:PEER", "link:L1"},
		dist:     map[string]int{"device:PEER": 1, "link:L1": 1},
		devices:  []string{"device:PEER"},
		links:    []string{"link:L1"},
		spof:     []string{spofLinkIsolated("PEER", 1)},
		actions:  []string{wantActionSPOF},
		summary:  ImpactSummary{TotalDevices: 1, TotalLinks: 1},
	})
}

// 深度边界：D0→D1→…→D5 一条链，图边与 Link 节点各铺一份，两条 BFS 都必须停在第 depth 跳。
// 每台设备在链上的前后两台各算一条上行，只有 D1 的一条边通向故障源，所以各深度下都只有 D1 降级。
// 链路不参与计分，得分只随设备数变化：15 是 LOW，20 与 25 是 MEDIUM。
func TestImpactEngine_Scenario_DepthBoundary(t *testing.T) {
	chainNodes, chainRels := scenarioDeviceChain()
	e := scenarioEngine(t, chainNodes, chainRels)
	for _, tt := range []struct {
		depth int
		level string
		score int
	}{
		{depth: 1, level: "LOW", score: 15},
		{depth: 2, level: "MEDIUM", score: 20},
		{depth: 3, level: "MEDIUM", score: 25},
	} {
		t.Run(fmt.Sprintf("深度_%d", tt.depth), func(t *testing.T) {
			want := scenarioWant{
				label: "Device", level: tt.level, score: tt.score, maxDepth: tt.depth,
				spof:    []string{spofDegraded("D1")},
				actions: []string{wantActionSPOF},
				dist:    map[string]int{},
				summary: ImpactSummary{TotalDevices: tt.depth, TotalLinks: tt.depth},
			}
			for i := 1; i <= tt.depth; i++ {
				id, link := fmt.Sprintf("D%d", i), fmt.Sprintf("L%d", i)
				want.affected = append(want.affected, "device:"+id, "link:"+link)
				want.dist["device:"+id], want.dist["link:"+link] = i, i
				want.devices = append(want.devices, "device:"+id)
				want.links = append(want.links, "link:"+link)
				want.rels = append(want.rels, fmt.Sprintf("CONNECTS_TO:device:D%d->device:%s", i-1, id))
			}
			assertScenario(t, e, "device:D0", tt.depth, want)
		})
	}
}

// chainLength 是 scenarioDeviceChain 里故障源之外的设备数。
const chainLength = 5

// scenarioDeviceChain 构造 chainLength+1 台设备的首尾相连链路 D0→D1→…→D<chainLength>，
// 相邻两台之间既有 CONNECTS_TO 图边，也有一条端点写作设备 ID 的 Link 节点。
func scenarioDeviceChain() ([]assembler.Node, []assembler.Relation) {
	ids := make([]string, 0, chainLength+1)
	for i := 0; i <= chainLength; i++ {
		ids = append(ids, fmt.Sprintf("D%d", i))
	}
	nodes := scenarioDevices(ids...)
	rels := make([]assembler.Relation, 0, chainLength)
	for i := 1; i <= chainLength; i++ {
		rels = append(rels, scenarioEdge(ids[i-1], ids[i]))
		nodes = append(nodes, scenarioLink(fmt.Sprintf("L%d", i), ids[i-1], ids[i]))
	}
	return nodes, rels
}

// 接口归属的识别路径：device_serial 索引（写设备 ID 或设备完整 URI 都行），
// 以及接口 URI 以 iface:<设备 ID> 开头时的前缀兜底。每条路径单独成立时都要能把接口挂到设备上，
// 前缀对不上的接口则不能被兜底误挂。
func TestImpactEngine_Scenario_InterfaceAttachment(t *testing.T) {
	for _, tt := range []struct {
		name   string
		ifaces []assembler.Node // 除 R 之外的节点，依次是各接口
		owned  []string         // 应当挂到 R 上的接口 URI
	}{
		{
			name:   "接口 URI 不带 iface: 前缀，只靠 device_serial 归属",
			ifaces: []assembler.Node{{Labels: []string{"Interface"}, URI: "port:R-GE0/0/1", Props: map[string]any{"device_serial": "R"}}},
			owned:  []string{"port:R-GE0/0/1"},
		},
		{
			name:   "device_serial 写的是设备完整 URI",
			ifaces: []assembler.Node{{Labels: []string{"Interface"}, URI: "port:R-GE0/0/3", Props: map[string]any{"device_serial": "device:R"}}},
			owned:  []string{"port:R-GE0/0/3"},
		},
		{
			name:   "接口没有 device_serial，靠 iface:<设备 ID> 前缀兜底",
			ifaces: []assembler.Node{{Labels: []string{"Interface"}, URI: "iface:R_GE0/0/2"}},
			owned:  []string{"iface:R_GE0/0/2"},
		},
		{
			name: "别的设备的接口没有 device_serial、URI 前缀也对不上，不会挂到 R 上",
			ifaces: []assembler.Node{
				{Labels: []string{"Interface"}, URI: "iface:OTHER_GE0/0/4"},
				{Labels: []string{"Interface"}, URI: "port:R2-GE0/0/5"},
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			want := scenarioWant{
				label: "Device", level: "LOW", score: 0, maxDepth: 3,
				interfaces: tt.owned,
				dist:       map[string]int{},
				actions:    []string{wantActionLowRisk},
				summary:    ImpactSummary{TotalInterfaces: len(tt.owned)},
			}
			for _, uri := range tt.owned {
				want.affected = append(want.affected, uri)
				want.dist[uri] = 1
			}
			nodes := append(scenarioDevices("R"), tt.ifaces...)
			assertScenario(t, scenarioEngine(t, nodes, nil), "device:R", 3, want)
		})
	}
}
