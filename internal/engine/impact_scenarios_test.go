package engine

import (
	"fmt"
	"slices"
	"testing"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

// 场景用例逐字段回答“这种拓扑下引擎到底报什么”，覆盖环网、双归、Link 模型并行链路、孤立节点、
// 跨层穿透与 mock_netbox 夹具。列表字段的内容按顺序无关比较（期望值按集合写），
// 输出顺序另由 requireSortedImpactLists 断言；details 属性快照不参与比较。
// 拓扑约定：A→B 表示一条 CONNECTS_TO 边，分析按无向处理。
// 现行为里不属于业务期望的部分（见 TestImpactEngine_KnownLimitations）在这些用例里按实际输出写死，并在出处处注明。

// 处置建议文案字面量，防止无意改动。
const (
	wantActionInterrupted = "【紧急】检测到 %d 个网络切片发生硬中断，请立即在网管控制器发起应急重路由调路 (SRv6 Policy Detour) 或业务隔离。"
	wantActionDegraded    = "【注意】%d 个业务切片已自动倒换至备用路径并失去保护，请密切监控备用链路丢包与拥塞情况。"
	wantActionSPOF        = "【预警】多台邻接设备已退化为单挂节点，请严禁在此期间进行相邻拓扑区的并行割接操作。"
	wantActionLowRisk     = "影响范围仅限于边缘节点或局部拓扑，控制面协议已完成收敛，建议在操作完成后创建快照做状态核验。"
)

// scenarioWant 是一份爆炸半径结果的逐字段期望。
type scenarioWant struct {
	label       string
	level       string
	score       int
	maxDepth    int
	affected    []string       // affected_nodes 的 URI
	dist        map[string]int // affected_nodes 里列出的 URI 的跳数，只比较给出的项
	rels        []string       // affected_rels，形如 TYPE:from->to
	devices     []string
	interfaces  []string
	links       []string
	isis        []string
	bgp         []string
	tunnels     []string
	vpns        []string
	interrupted []string // Label:URI
	degraded    []string // Label:URI
	spof        []string
	actions     []string // 有序
	summary     ImpactSummary
}

// assertScenario 在内存图上执行分析，并逐字段比较。
func assertScenario(t *testing.T, e *ImpactEngine, source string, depth int, want scenarioWant) {
	t.Helper()
	res := scenarioAnalyze(t, e, source, depth)

	if res.SourceNode != source || res.SourceLabel != want.label {
		t.Errorf("source = (%s, %s), want (%s, %s)", res.SourceNode, res.SourceLabel, source, want.label)
	}
	if res.BlastRadiusLevel != want.level || res.RiskScore != want.score {
		t.Errorf("risk = (%s, %d), want (%s, %d)", res.BlastRadiusLevel, res.RiskScore, want.level, want.score)
	}
	if res.MaxDepth != want.maxDepth {
		t.Errorf("max_depth = %d, want %d", res.MaxDepth, want.maxDepth)
	}
	if res.Summary != want.summary {
		t.Errorf("summary = %+v, want %+v", res.Summary, want.summary)
	}
	assertDistances(t, res.AffectedNodes, want.dist)
	requireSortedImpactLists(t, res)

	relKeys := make([]string, 0, len(res.AffectedRels))
	for _, r := range res.AffectedRels {
		relKeys = append(relKeys, r.Type+":"+r.From+"->"+r.To)
	}
	assertStringSet(t, "affected_nodes", affectedURIs(res.AffectedNodes), want.affected)
	assertStringSet(t, "affected_rels", relKeys, want.rels)
	assertStringSet(t, "devices", affectedURIs(res.PhysicalImpact.Devices), want.devices)
	assertStringSet(t, "interfaces", affectedURIs(res.PhysicalImpact.Interfaces), want.interfaces)
	assertStringSet(t, "links", affectedURIs(res.PhysicalImpact.Links), want.links)
	assertStringSet(t, "isis", affectedURIs(res.ProtocolImpact.ISIS), want.isis)
	assertStringSet(t, "bgp", affectedURIs(res.ProtocolImpact.BGP), want.bgp)
	assertStringSet(t, "tunnels", affectedURIs(res.ServiceImpact.AffectedTunnels), want.tunnels)
	assertStringSet(t, "vpns", affectedURIs(res.ServiceImpact.AffectedVPNs), want.vpns)
	// 切片条目带上标签比较：Network_Slice 是图里定义的切片，Tunnel_Service 是没有切片时由隧道回退出来的业务。
	assertStringSet(t, "interrupted_slices", labelledURIs(res.ServiceImpact.InterruptedSlices), want.interrupted)
	assertStringSet(t, "degraded_slices", labelledURIs(res.ServiceImpact.DegradedSlices), want.degraded)
	assertStringSet(t, "spof_risks", res.SPOFRisks, want.spof)
	if !slices.Equal(res.SuggestedActions, want.actions) {
		t.Errorf("suggested_actions = %v\nwant %v", res.SuggestedActions, want.actions)
	}
}

// labelledURIs 把节点列表变成“标签:URI”，用来区分图里定义的切片与由隧道回退出来的业务条目。
func labelledURIs(nodes []AffectedNode) []string {
	out := make([]string, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, n.Label+":"+n.URI)
	}
	return out
}

// assertDistances 比较给出的 URI 的跳数；结果里没有的节点读作 0 跳，同样判为不符。
func assertDistances(t *testing.T, nodes []AffectedNode, want map[string]int) {
	t.Helper()
	if len(want) == 0 {
		return
	}
	got := make(map[string]int, len(nodes))
	for _, n := range nodes {
		got[n.URI] = n.Distance
	}
	for uri, wantDist := range want {
		if got[uri] != wantDist {
			t.Errorf("distance[%s] = %d, want %d", uri, got[uri], wantDist)
		}
	}
}

// assertStringSet 按集合比较两组字符串；长度不同（含重复项）直接判为不符。
func assertStringSet(t *testing.T, field string, got, want []string) {
	t.Helper()
	gotSorted, wantSorted := sortedCopy(got), sortedCopy(want)
	if len(gotSorted) != len(wantSorted) {
		t.Errorf("%s 共 %d 项，want %d 项（多出或重复）: %v", field, len(gotSorted), len(wantSorted), gotSorted)
		return
	}
	if slices.Equal(gotSorted, wantSorted) {
		return
	}
	var missing, extra []string
	for i := range gotSorted {
		if gotSorted[i] != wantSorted[i] {
			extra = append(extra, gotSorted[i])
			missing = append(missing, wantSorted[i])
		}
	}
	t.Errorf("%s 不符\n  缺少: %v\n  多出: %v", field, missing, extra)
}

// 环网 S→A→B→C→S：故障源两侧的直连邻居各剩 1 条上行报降级，对侧节点剩 2 条不报。
func TestImpactEngine_Scenario_Ring(t *testing.T) {
	rels := []assembler.Relation{scenarioEdge("S", "A"), scenarioEdge("A", "B"), scenarioEdge("B", "C"), scenarioEdge("C", "S")}
	assertScenario(t, scenarioEngine(t, scenarioDevices("S", "A", "B", "C"), rels), "device:S", 3, scenarioWant{
		label: "Device", level: "MEDIUM", score: 35, maxDepth: 3, // 3 台设备 ×5 + 2 条 SPOF ×10
		affected: []string{"device:A", "device:B", "device:C"},
		dist:     map[string]int{"device:A": 1, "device:B": 2, "device:C": 1},
		rels: []string{
			"CONNECTS_TO:device:S->device:A", "CONNECTS_TO:device:A->device:B",
			"CONNECTS_TO:device:B->device:C", "CONNECTS_TO:device:C->device:S",
		},
		devices: []string{"device:A", "device:B", "device:C"},
		spof:    []string{spofDegraded("A"), spofDegraded("C")},
		actions: []string{wantActionSPOF},
		summary: ImpactSummary{TotalDevices: 3},
	})
}

// 双归接入：Leaf 双归到 U1、U2，两台上联汇接到 Core，Core 上行到 Super 再到 Peer。
// U1 故障后 Leaf 只剩经 U2 的一条上行报降级，其余设备都保有 2 条以上邻接不报。
// 深度取 2：3 跳外的 Peer 只有一条边，纳入后会被现行为误报（见 TestImpactEngine_KnownLimitations）。
func TestImpactEngine_Scenario_DualHoming(t *testing.T) {
	nodes := scenarioDevices("Leaf", "U1", "U2", "Core", "Super", "Peer")
	rels := []assembler.Relation{
		scenarioEdge("Leaf", "U1"), scenarioEdge("Leaf", "U2"), scenarioEdge("U1", "Core"), scenarioEdge("U2", "Core"),
		scenarioEdge("Core", "Super"), scenarioEdge("Super", "Peer"),
	}
	assertScenario(t, scenarioEngine(t, nodes, rels), "device:U1", 2, scenarioWant{
		label: "Device", level: "MEDIUM", score: 30, maxDepth: 2, // 4 台设备 ×5 + 1 条 SPOF ×10
		affected: []string{"device:Core", "device:Leaf", "device:Super", "device:U2"},
		dist:     map[string]int{"device:Core": 1, "device:Leaf": 1, "device:Super": 2, "device:U2": 2},
		rels: []string{
			"CONNECTS_TO:device:Leaf->device:U1", "CONNECTS_TO:device:Leaf->device:U2",
			"CONNECTS_TO:device:U1->device:Core", "CONNECTS_TO:device:U2->device:Core", "CONNECTS_TO:device:Core->device:Super",
		},
		devices: []string{"device:Core", "device:Leaf", "device:Super", "device:U2"},
		spof:    []string{spofDegraded("Leaf")},
		actions: []string{wantActionSPOF},
		summary: ImpactSummary{TotalDevices: 4},
	})
}

// Link 属性桥接模型：S 与 P 之间 2 条并行链路，P 另有到 U、R 各 1 条链路，不建图边。
func TestImpactEngine_Scenario_LinkModelParallelLinks(t *testing.T) {
	nodes := append(scenarioDevices("S", "P", "U", "R"),
		scenarioLink("L1", "S", "P"), scenarioLink("L2", "S", "P"), scenarioLink("L3", "P", "U"), scenarioLink("L4", "P", "R"))

	tests := []struct {
		name   string
		source string
		want   scenarioWant
	}{
		{
			name:   "对端还有 2 条其他链路时不报 SPOF",
			source: "device:S",
			want: scenarioWant{
				label: "Device", level: "LOW", score: 5, maxDepth: 1,
				affected: []string{"device:P", "link:L1", "link:L2"},
				dist:     map[string]int{"device:P": 1, "link:L1": 1, "link:L2": 1},
				devices:  []string{"device:P"},
				links:    []string{"link:L1", "link:L2"},
				actions:  []string{wantActionLowRisk},
				summary:  ImpactSummary{TotalDevices: 1, TotalLinks: 2},
			},
		},
		{
			name:   "对端的三台邻居全部失联，并行链路按失联条数计入",
			source: "device:P",
			want: scenarioWant{
				label: "Device", level: "HIGH", score: 45, maxDepth: 1, // 3 台设备 ×5 + 3 条 SPOF ×10
				affected: []string{"device:R", "device:S", "device:U", "link:L1", "link:L2", "link:L3", "link:L4"},
				dist:     map[string]int{"device:S": 1, "device:U": 1, "device:R": 1},
				devices:  []string{"device:R", "device:S", "device:U"},
				links:    []string{"link:L1", "link:L2", "link:L3", "link:L4"},
				spof:     []string{spofLinkIsolated("R", 1), spofLinkIsolated("S", 2), spofLinkIsolated("U", 1)},
				actions:  []string{wantActionSPOF},
				summary:  ImpactSummary{TotalDevices: 3, TotalLinks: 4},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertScenario(t, scenarioEngine(t, nodes, nil), tt.source, 1, tt.want)
		})
	}
}

// 孤立节点：没有任何边，风险为 LOW / 0，各层列表为空，只给默认的低风险建议。
func TestImpactEngine_Scenario_IsolatedNode(t *testing.T) {
	assertScenario(t, scenarioEngine(t, scenarioDevices("X"), nil), "device:X", 3, scenarioWant{
		label: "Device", level: "LOW", score: 0, maxDepth: 3, actions: []string{wantActionLowRisk},
	})
}

// 跨层穿透（见 crossLayerGraph）：设备、接口、链路、ISIS、BGP、隧道、VPN 与切片逐项到 URI。
// Core-R03 并不与故障源直连，只因自身只有一条边而被报降级，这是现行为（见 TestImpactEngine_KnownLimitations）。
func TestImpactEngine_Scenario_CrossLayer(t *testing.T) {
	nodes, rels := crossLayerGraph()
	assertScenario(t, scenarioEngine(t, nodes, rels), "device:Core-R01", 2, scenarioWant{
		label: "Device", level: "CRITICAL", score: 100, maxDepth: 2, // 30 + 2×15 + 2×10 + 5 + 5 + 2×10 + 2×5 = 120，封顶 100
		affected: []string{
			"bgp:192.168.1.2", "device:Core-R03", "device:Peer-R02", "iface:Core-R01_GE1/0/1", "isis:100_GE1/0/1",
			"link:Core-R01_GE1/0/1--Peer-R02_GE1/0/1", "tunnel:T1", "tunnel:T2", "vpn:V1", "vpn:V2",
		},
		dist: map[string]int{
			"device:Peer-R02": 1, "iface:Core-R01_GE1/0/1": 1, "bgp:192.168.1.2": 1,
			"device:Core-R03": 2, "isis:100_GE1/0/1": 2, "link:Core-R01_GE1/0/1--Peer-R02_GE1/0/1": 2,
			"tunnel:T1": 2, "tunnel:T2": 2, "vpn:V1": 3, "vpn:V2": 3,
		},
		rels: []string{
			"BGP_PEER:bgp:192.168.1.2->device:Core-R01",
			"CONNECTS_TO:device:Core-R01->device:Peer-R02", "CONNECTS_TO:device:Peer-R02->device:Core-R03",
			"ENDPOINT:link:Core-R01_GE1/0/1--Peer-R02_GE1/0/1->iface:Core-R01_GE1/0/1",
			"HAS_INTERFACE:device:Core-R01->iface:Core-R01_GE1/0/1",
			"RUNS_ISIS:iface:Core-R01_GE1/0/1->isis:100_GE1/0/1",
			"TUNNEL_FOR:tunnel:T1->vpn:V1", "TUNNEL_FOR:tunnel:T2->vpn:V2",
		},
		devices:     []string{"device:Core-R03", "device:Peer-R02"},
		interfaces:  []string{"iface:Core-R01_GE1/0/1"},
		links:       []string{"link:Core-R01_GE1/0/1--Peer-R02_GE1/0/1"},
		isis:        []string{"isis:100_GE1/0/1"},
		bgp:         []string{"bgp:192.168.1.2"},
		tunnels:     []string{"tunnel:T1", "tunnel:T2"},
		vpns:        []string{"vpn:V1", "vpn:V2"},
		interrupted: []string{"Network_Slice:slice:S1"},
		degraded:    []string{"Network_Slice:slice:S2", "Network_Slice:slice:S3"},
		spof:        []string{spofDegraded("Core-R03"), spofDegraded("Peer-R02")},
		actions:     []string{fmt.Sprintf(wantActionInterrupted, 1), fmt.Sprintf(wantActionDegraded, 2), wantActionSPOF},
		summary: ImpactSummary{
			TotalDevices: 2, TotalInterfaces: 1, TotalLinks: 1, TotalProtocols: 2,
			TotalTunnels: 2, TotalVPNs: 2, TotalSlices: 3, InterruptedCount: 1, DegradedCount: 2,
		},
	})
}

// Link 属性桥接图（见 linkBridgeGraph）：没有图边，靠 source_node/dest_node 与接口 URI 前缀找到受影响对象；
// 图中没有 Network_Slice，隧道按 Tunnel_Service 回退评估。SEGMENT_LIST_OF 不进入 affected_rels。
func TestImpactEngine_Scenario_LinkBridgeAndTunnelFallback(t *testing.T) {
	nodes, rels := linkBridgeGraph()
	assertScenario(t, scenarioEngine(t, nodes, rels), "device:SRC", 1, scenarioWant{
		label: "Device", level: "CRITICAL", score: 100, maxDepth: 1, // 2×30 + 2×15 + 1×10 + 2×5 = 110，封顶 100
		affected: []string{
			"device:PEER_SAFE", "device:PEER_SPOF", "iface:SRC_GE0/0/1", "link:SRC--PEER_SAFE", "link:SRC--PEER_SPOF",
			"tunnel:T_BACKUP", "tunnel:T_FLOAT", "tunnel:T_SEG", "tunnel:T_SINGLE",
		},
		dist: map[string]int{
			"device:PEER_SPOF": 1, "device:PEER_SAFE": 1, "iface:SRC_GE0/0/1": 1,
			"link:SRC--PEER_SPOF": 1, "link:SRC--PEER_SAFE": 1,
			"tunnel:T_BACKUP": 2, "tunnel:T_FLOAT": 2, "tunnel:T_SEG": 2, "tunnel:T_SINGLE": 2,
		},
		devices:     []string{"device:PEER_SAFE", "device:PEER_SPOF"},
		interfaces:  []string{"iface:SRC_GE0/0/1"},
		links:       []string{"link:SRC--PEER_SAFE", "link:SRC--PEER_SPOF"},
		tunnels:     []string{"tunnel:T_BACKUP", "tunnel:T_FLOAT", "tunnel:T_SEG", "tunnel:T_SINGLE"},
		interrupted: []string{"Tunnel_Service:tunnel:T_SEG", "Tunnel_Service:tunnel:T_SINGLE"},
		degraded:    []string{"Tunnel_Service:tunnel:T_BACKUP", "Tunnel_Service:tunnel:T_FLOAT"},
		spof:        []string{spofLinkDegraded("PEER_SPOF", 1)},
		actions:     []string{fmt.Sprintf(wantActionInterrupted, 2), fmt.Sprintf(wantActionDegraded, 2), wantActionSPOF},
		summary: ImpactSummary{
			TotalDevices: 2, TotalInterfaces: 1, TotalLinks: 2, TotalTunnels: 4,
			TotalSlices: 4, InterruptedCount: 2, DegradedCount: 2,
		},
	})
}

// mock_netbox 夹具经 Connector → Normalizer → GraphAssembler 管线进图，三个源点各按默认深度分析。
// 拓扑 SN12347 → SN12346 → SN12345；2 条 Link 只带 ENDPOINT 关系、不带 source_node/dest_node（不参与 SPOF 链路统计）；
// ISIS-001/002 挂在 SN12345 的接口上，ISIS-003 挂在 SN12346 的接口上。
// 以 SN12345 为源时的 SN12347、以 SN12347 为源时的 SN12345 都是两跳外只有一条边的设备，按现行为被报降级
// （见 TestImpactEngine_KnownLimitations）。
func TestImpactEngine_Scenario_MockNetboxFixture(t *testing.T) {
	const (
		s45, s46, s47 = "SN12345", "SN12346", "SN12347"
	)
	devices := []string{s45, s46, s47}
	ifaces := make([]string, 0, 12)
	baseRels := []string{
		"CONNECTS_TO:device:" + s46 + "->device:" + s45,
		"CONNECTS_TO:device:" + s47 + "->device:" + s46,
	}
	for _, dev := range devices {
		for i := 1; i <= 4; i++ {
			ifaces = append(ifaces, fmt.Sprintf("iface:%s_GE1/0/%d", dev, i))
			baseRels = append(baseRels, fmt.Sprintf("HAS_INTERFACE:device:%s->iface:%s_GE1/0/%d", dev, dev, i))
		}
	}
	links := []string{"link:LINK-001", "link:LINK-002"}
	allISIS := []string{"isis:ISIS-001", "isis:ISIS-002", "isis:ISIS-003"}
	// 两条 Link 都接在 SN12345 与 SN12346 的接口上
	endpointsOn46 := []string{
		"ENDPOINT:link:LINK-001->iface:SN12346_GE1/0/1", "ENDPOINT:link:LINK-002->iface:SN12346_GE1/0/2",
	}
	endpoints := slices.Concat([]string{
		"ENDPOINT:link:LINK-001->iface:SN12345_GE1/0/1", "ENDPOINT:link:LINK-002->iface:SN12345_GE1/0/2",
	}, endpointsOn46)
	runsOn := []string{
		"RUNS_ON:isis:ISIS-001->iface:SN12345_GE1/0/1", "RUNS_ON:isis:ISIS-002->iface:SN12345_GE1/0/2",
		"RUNS_ON:isis:ISIS-003->iface:SN12346_GE1/0/2",
	}
	commonSummary := ImpactSummary{TotalDevices: 2, TotalInterfaces: 12, TotalLinks: 2, TotalProtocols: 3}

	tests := []struct {
		name    string
		source  string
		devices []string
		isis    []string
		spof    []string
		level   string
		score   int
		rels    []string
		summary ImpactSummary
	}{
		{
			name: "边缘设备 SN12345 故障", source: "device:" + s45,
			devices: []string{"device:" + s46, "device:" + s47}, isis: allISIS,
			spof: []string{spofDegraded(s46), spofDegraded(s47)},
			// 2 台设备 ×5 + 3 个 ISIS ×5 + 2 条 SPOF ×10
			level: "HIGH", score: 45,
			rels:    slices.Concat(baseRels, endpoints, runsOn),
			summary: commonSummary,
		},
		{
			name: "中间设备 SN12346 故障，两侧邻居完全失联", source: "device:" + s46,
			devices: []string{"device:" + s45, "device:" + s47}, isis: allISIS,
			spof:  []string{spofIsolated(s45), spofIsolated(s47)},
			level: "HIGH", score: 45,
			rels:    slices.Concat(baseRels, endpoints, runsOn),
			summary: commonSummary,
		},
		{
			// SN12345 的接口在 3 跳上，不再向外展开：只记到接口本身，其上的 ISIS 与 Link 端点不进入结果
			name: "中间设备 SN12347 故障，3 跳接口不再展开", source: "device:" + s47,
			devices: []string{"device:" + s45, "device:" + s46}, isis: []string{"isis:ISIS-003"},
			spof: []string{spofDegraded(s45), spofDegraded(s46)},
			// 2 台设备 ×5 + 1 个 ISIS ×5 + 2 条 SPOF ×10
			level: "MEDIUM", score: 35,
			rels:    slices.Concat(baseRels, endpointsOn46, runsOn[2:3]),
			summary: ImpactSummary{TotalDevices: 2, TotalInterfaces: 12, TotalLinks: 2, TotalProtocols: 1},
		},
	}

	e := newMockNetboxEngine(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertScenario(t, e, tt.source, 3, scenarioWant{
				label: "Device", level: tt.level, score: tt.score, maxDepth: 3,
				affected:   slices.Concat(tt.devices, ifaces, links, tt.isis),
				rels:       tt.rels,
				devices:    tt.devices,
				interfaces: ifaces,
				links:      links,
				isis:       tt.isis,
				spof:       tt.spof,
				actions:    []string{wantActionSPOF},
				summary:    tt.summary,
			})
		})
	}
}
