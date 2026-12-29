package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/graph"
)

// ---------------------------------------------------------------------------
// 输出顺序：爆炸半径的各个列表按固定顺序输出，同一请求每次返回的 JSON 逐字节相同。
// 引擎在分析过程中从 map 里收集节点和关系，这里钉住“返回之前统一排好序”。
// ---------------------------------------------------------------------------

const (
	// orderSource 和 orderDepth 是顺序用例的故障源与分析深度。
	orderSource = "device:SRC"
	orderDepth  = 2
	// orderRepeats 是重复分析的次数：map 的迭代顺序每次都不同，排好序之后每次的结果都应一样。
	orderRepeats = 20
)

// orderGraph 返回覆盖全部 12 个输出列表的图，约定以 device:SRC 为故障源、深度 2 分析。
// 每个列表至少两个元素；节点和关系故意不按 URI 顺序声明，
// 关系里同时有“同类型不同起点”“同类型同起点不同终点”“同类型不同起点同终点”三种组合。
func orderGraph() ([]assembler.Node, []assembler.Relation) {
	srcIface := func(name string) assembler.Node {
		return assembler.Node{Labels: []string{"Interface"}, URI: "iface:" + name, Props: map[string]any{"device_serial": "SRC"}}
	}
	nodes := []assembler.Node{
		scenarioDevice("SRC"),
		// 设备：Z-PEER、M-ISO、A-LEAF 经 Link 桥接到达，K-RED 经 CONNECTS_TO 图边到达，都在一跳上；
		// Q-OUT、UP1、UP2 在两跳上；R-OUT 在深度之外，不应出现在结果里。
		scenarioDevice("Z-PEER"),
		scenarioDevice("UP1"),
		scenarioDevice("M-ISO"),
		scenarioDevice("Q-OUT"),
		scenarioDevice("A-LEAF"),
		scenarioDevice("R-OUT"),
		scenarioDevice("K-RED"),
		scenarioDevice("UP2"),
		// 接口 ×3、ISIS ×2、BGP ×2
		srcIface("SRC_XGE0/0/2"),
		srcIface("SRC_GE1/0/1"),
		srcIface("SRC_XGE0/0/1"),
		{Labels: []string{"ISIS"}, URI: "isis:SRC-200", Props: map[string]any{"process": "200"}},
		{Labels: []string{"ISIS"}, URI: "isis:SRC-100", Props: map[string]any{"process": "100"}},
		{Labels: []string{"BGP"}, URI: "bgp:10.0.0.3", Props: map[string]any{"peer_ip": "10.0.0.3"}},
		{Labels: []string{"BGP"}, URI: "bgp:10.0.0.2", Props: map[string]any{"peer_ip": "10.0.0.2"}},
		// Link ×3 直连故障源；其余几条让 Z-PEER、A-LEAF、UP1、UP2 剩余的上行数各不相同
		scenarioLink("L-SRC-M", "SRC", "M-ISO"),
		scenarioLink("L-Z-UP1", "Z-PEER", "UP1"),
		scenarioLink("L-SRC-A", "SRC", "A-LEAF"),
		scenarioLink("L-A-UP2", "A-LEAF", "UP2"),
		scenarioLink("L-SRC-Z", "Z-PEER", "SRC"),
		scenarioLink("L-UP1-UP2", "UP1", "UP2"),
		scenarioLink("L-A-UP1", "A-LEAF", "UP1"),
		// Tunnel ×3：两条按端点命中故障源，一条经 SegmentList 命中
		{Labels: []string{"Tunnel"}, URI: "tunnel:T-C", Props: map[string]any{"name": "via-segment-list"}},
		{Labels: []string{"Tunnel"}, URI: "tunnel:T-A", Props: map[string]any{"src_device": "device:SRC"}},
		{Labels: []string{"Tunnel"}, URI: "tunnel:T-B", Props: map[string]any{"dst_device": "SRC"}},
		{Labels: []string{"SegmentList"}, URI: "segment_list:SL-C", Props: map[string]any{"hops": []any{"device:SRC", "device:Q-OUT"}}},
		{Labels: []string{"VPN"}, URI: "vpn:V-B", Props: map[string]any{"vpn_id": "V-B"}},
		{Labels: []string{"VPN"}, URI: "vpn:V-A", Props: map[string]any{"vpn_id": "V-A"}},
		// Network_Slice ×2 中断、×2 降级，另一个与受影响的 VPN 无关
		{Labels: []string{"Network_Slice"}, URI: "slice:S-DEG-2", Props: map[string]any{"vpn_id": "V-B", "path_count": float64(2)}},
		{Labels: []string{"Network_Slice"}, URI: "slice:S-OTHER", Props: map[string]any{"vpn_id": "V-Z"}},
		{Labels: []string{"Network_Slice"}, URI: "slice:S-INT-2", Props: map[string]any{"vpn_id": "V-B"}},
		{Labels: []string{"Network_Slice"}, URI: "slice:S-INT-1", Props: map[string]any{"vpn_id": "V-A", "has_protection": false}},
		{Labels: []string{"Network_Slice"}, URI: "slice:S-DEG-1", Props: map[string]any{"vpn_id": "V-A", "has_protection": true}},
	}
	rels := []assembler.Relation{
		{Type: "HAS_INTERFACE", From: "device:SRC", To: "iface:SRC_XGE0/0/1"},
		{Type: "BGP_PEER", From: "device:SRC", To: "bgp:10.0.0.3"},
		{Type: "HAS_INTERFACE", From: "device:SRC", To: "iface:SRC_XGE0/0/2"},
		{Type: "RUNS_ISIS", From: "iface:SRC_XGE0/0/1", To: "isis:SRC-100"},
		{Type: "CONNECTS_TO", From: "device:SRC", To: "device:K-RED"},
		{Type: "TUNNEL_FOR", From: "tunnel:T-C", To: "vpn:V-A"},
		{Type: "BGP_PEER", From: "bgp:10.0.0.2", To: "device:SRC"},
		{Type: "CONNECTS_TO", From: "device:K-RED", To: "device:Q-OUT"},
		{Type: "HAS_INTERFACE", From: "device:SRC", To: "iface:SRC_GE1/0/1"},
		{Type: "TUNNEL_FOR", From: "tunnel:T-A", To: "vpn:V-A"},
		{Type: "SEGMENT_LIST_OF", From: "segment_list:SL-C", To: "tunnel:T-C"},
		{Type: "RUNS_ISIS", From: "iface:SRC_XGE0/0/2", To: "isis:SRC-200"},
		{Type: "CONNECTS_TO", From: "device:Q-OUT", To: "device:R-OUT"},
		{Type: "TUNNEL_FOR", From: "tunnel:T-B", To: "vpn:V-B"},
	}
	return nodes, rels
}

// orderWant 是 orderGraph 在 device:SRC、深度 2 下每个列表应有的内容，按引擎约定的输出顺序写。
// 期望值是按分析规则手工推出来的，不是从引擎输出抄回来的。
type orderWant struct {
	rels        []string
	devices     []string
	interfaces  []string
	links       []string
	isis        []string
	bgp         []string
	tunnels     []string
	vpns        []string
	interrupted []string
	degraded    []string
	spof        []string
	actions     []string
}

var orderExpected = orderWant{
	// 三条 HAS_INTERFACE 同类型同起点，只靠终点分先后；三条 TUNNEL_FOR 两条同终点，只靠起点分先后。
	// SegmentList 只是找到隧道的途径，引擎不把它和 SEGMENT_LIST_OF 关系记进结果。
	rels: []string{
		"BGP_PEER:bgp:10.0.0.2->device:SRC",
		"BGP_PEER:device:SRC->bgp:10.0.0.3",
		"CONNECTS_TO:device:K-RED->device:Q-OUT",
		"CONNECTS_TO:device:SRC->device:K-RED",
		"HAS_INTERFACE:device:SRC->iface:SRC_GE1/0/1",
		"HAS_INTERFACE:device:SRC->iface:SRC_XGE0/0/1",
		"HAS_INTERFACE:device:SRC->iface:SRC_XGE0/0/2",
		"RUNS_ISIS:iface:SRC_XGE0/0/1->isis:SRC-100",
		"RUNS_ISIS:iface:SRC_XGE0/0/2->isis:SRC-200",
		"TUNNEL_FOR:tunnel:T-A->vpn:V-A",
		"TUNNEL_FOR:tunnel:T-B->vpn:V-B",
		"TUNNEL_FOR:tunnel:T-C->vpn:V-A",
	},
	devices: []string{
		"device:A-LEAF", "device:K-RED", "device:M-ISO", "device:Q-OUT", "device:UP1", "device:UP2", "device:Z-PEER",
	},
	interfaces: []string{"iface:SRC_GE1/0/1", "iface:SRC_XGE0/0/1", "iface:SRC_XGE0/0/2"},
	// L-UP1-UP2 的两端都在两跳上，桥接 BFS 走到它们时已经到深度上限，所以不在结果里。
	links:   []string{"link:L-A-UP1", "link:L-A-UP2", "link:L-SRC-A", "link:L-SRC-M", "link:L-SRC-Z", "link:L-Z-UP1"},
	isis:    []string{"isis:SRC-100", "isis:SRC-200"},
	bgp:     []string{"bgp:10.0.0.2", "bgp:10.0.0.3"},
	tunnels: []string{"tunnel:T-A", "tunnel:T-B", "tunnel:T-C"},
	vpns:    []string{"vpn:V-A", "vpn:V-B"},
	// 切片不在扁平列表里；S-INT-2 既没有 has_protection 也没有 path_count，按中断算。
	interrupted: []string{"slice:S-INT-1", "slice:S-INT-2"},
	degraded:    []string{"slice:S-DEG-1", "slice:S-DEG-2"},
	// 三台设备各触发一种告警：M-ISO 只剩 0 条链路（失联），Z-PEER 只剩 1 条链路（降级），K-RED 只剩 1 条图边（降级）。
	spof: []string{
		spofDegraded("K-RED"),
		spofLinkIsolated("M-ISO", 1),
		spofLinkDegraded("Z-PEER", 1),
	},
	// 处置建议不参与排序，按紧急程度排：2 个中断切片给“紧急”，2 个降级切片给“注意”，3 条 SPOF 告警给“预警”。
	// 这个顺序不是字符串升序（“注”的码位比“紧”小）。
	actions: []string{
		fmt.Sprintf(wantActionInterrupted, 2),
		fmt.Sprintf(wantActionDegraded, 2),
		wantActionSPOF,
	},
}

// nodes 返回扁平列表应有的 URI。扁平列表就是各层节点合在一起，URI 前缀的字典序恰好是
// bgp < device < iface < isis < link < tunnel < vpn，所以直接按层拼接。
func (w orderWant) nodes() []string {
	out := append([]string{}, w.bgp...)
	out = append(out, w.devices...)
	out = append(out, w.interfaces...)
	out = append(out, w.isis...)
	out = append(out, w.links...)
	out = append(out, w.tunnels...)
	return append(out, w.vpns...)
}

// urisInOrder 按输出顺序取出 URI。
func urisInOrder(nodes []AffectedNode) []string {
	out := make([]string, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, n.URI)
	}
	return out
}

// relKeysInOrder 按输出顺序把关系写成 TYPE:from->to。
func relKeysInOrder(rels []AffectedRel) []string {
	out := make([]string, 0, len(rels))
	for _, r := range rels {
		out = append(out, r.Type+":"+r.From+"->"+r.To)
	}
	return out
}

// requireOrderWant 逐项比较 12 个列表和处置建议的内容与顺序。
func requireOrderWant(t *testing.T, res *ImpactResult) {
	t.Helper()
	requireActionsStayUnsorted(t, orderExpected.actions)
	for _, list := range []struct {
		name string
		got  []string
		want []string
	}{
		{"affected_nodes", urisInOrder(res.AffectedNodes), orderExpected.nodes()},
		{"affected_rels", relKeysInOrder(res.AffectedRels), orderExpected.rels},
		{"devices", urisInOrder(res.PhysicalImpact.Devices), orderExpected.devices},
		{"interfaces", urisInOrder(res.PhysicalImpact.Interfaces), orderExpected.interfaces},
		{"links", urisInOrder(res.PhysicalImpact.Links), orderExpected.links},
		{"isis", urisInOrder(res.ProtocolImpact.ISIS), orderExpected.isis},
		{"bgp", urisInOrder(res.ProtocolImpact.BGP), orderExpected.bgp},
		{"interrupted_slices", urisInOrder(res.ServiceImpact.InterruptedSlices), orderExpected.interrupted},
		{"degraded_slices", urisInOrder(res.ServiceImpact.DegradedSlices), orderExpected.degraded},
		{"affected_tunnels", urisInOrder(res.ServiceImpact.AffectedTunnels), orderExpected.tunnels},
		{"affected_vpns", urisInOrder(res.ServiceImpact.AffectedVPNs), orderExpected.vpns},
		{"spof_risks", res.SPOFRisks, orderExpected.spof},
		{"suggested_actions（按紧急程度，不排序）", res.SuggestedActions, orderExpected.actions},
	} {
		if !slices.Equal(list.got, list.want) {
			t.Errorf("%s 按输出顺序 = %v\nwant %v", list.name, list.got, list.want)
		}
	}
}

// reversedGraphDB 包住真实驱动，把 GetFullGraph 返回的节点、关系顺序整体倒过来。
// pg_memory 驱动读全图时自己按 URI 排好了序，结果里顺着驱动顺序带下来的列表（切片）碰巧就是有序的，
// 测不出引擎有没有自己排；这里模拟“驱动按别的顺序返回”。
type reversedGraphDB struct {
	graph.GraphDB
}

func (g reversedGraphDB) GetFullGraph(ctx context.Context, db string) (*assembler.GraphModel, error) {
	model, err := g.GraphDB.GetFullGraph(ctx, db)
	if err != nil {
		return nil, err
	}
	slices.Reverse(model.Nodes)
	slices.Reverse(model.Relations)
	return model, nil
}

// orderEngines 返回装着同一份图的两个引擎：uri_ordered 读到的图按 URI 有序（pg_memory 驱动的实际行为），
// reversed 读到的图顺序整体颠倒。按分析规则，两者只是发现节点的先后不同，结果的内容和顺序都应相同。
func orderEngines(t *testing.T) []struct {
	name   string
	engine *ImpactEngine
} {
	t.Helper()
	nodes, rels := orderGraph()
	return []struct {
		name   string
		engine *ImpactEngine
	}{
		{name: "uri_ordered", engine: scenarioEngine(t, nodes, rels)},
		{name: "reversed", engine: NewImpactEngine(reversedGraphDB{GraphDB: newTestEnginePGMemoryGraph(t, "default", nodes, rels)})},
	}
}

// TestImpactEngine_OutputListsAreOrdered 同一个请求重复 20 次，每次每个列表的内容和顺序都逐项等于手工推出的期望值。
func TestImpactEngine_OutputListsAreOrdered(t *testing.T) {
	for _, tc := range orderEngines(t) {
		t.Run(tc.name, func(t *testing.T) {
			for range orderRepeats {
				requireOrderWant(t, scenarioAnalyze(t, tc.engine, orderSource, orderDepth))
			}
		})
	}
}

// marshalOrderResult 把结果序列化成 JSON，用于逐字节比较。
func marshalOrderResult(t *testing.T, res *ImpactResult) []byte {
	t.Helper()
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	return raw
}

// TestImpactEngine_OutputJSONIsStable 同一个请求在两个引擎上交替重复分析 20 次，结果的 JSON 每次都逐字节相同：
// 输出既不随 map 的迭代顺序变化，也不随驱动返回节点、关系的顺序变化。
func TestImpactEngine_OutputJSONIsStable(t *testing.T) {
	engines := orderEngines(t)

	first := marshalOrderResult(t, scenarioAnalyze(t, engines[0].engine, orderSource, orderDepth))
	for i := range orderRepeats {
		res := scenarioAnalyze(t, engines[i%len(engines)].engine, orderSource, orderDepth)
		if got := marshalOrderResult(t, res); !slices.Equal(first, got) {
			t.Fatalf("analysis #%d (%s) differs from the first one\n got %s\nwant %s",
				i+1, engines[i%len(engines)].name, got, first)
		}
	}
}
