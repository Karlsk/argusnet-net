package engine

import (
	"strconv"
	"testing"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

// tunnelSourceGraph 是以隧道为分析源的最小跨层图：SegmentList SL1 经 SEGMENT_LIST_OF 连到隧道 T1，
// T1 经 TUNNEL_FOR 连到 VPN V1。隧道的 tunnel_id 与源 URI 的后半段相同，以 T1 为源时会被端点匹配命中；
// SL1 的 hops 里写着 T1 的 URI，T1 还会经 hops 再命中一次。
func tunnelSourceGraph() ([]assembler.Node, []assembler.Relation) {
	return []assembler.Node{
			{Labels: []string{"Tunnel"}, URI: "tunnel:T1", Props: map[string]any{"name": "tun-1", "tunnel_id": "T1"}},
			{Labels: []string{"VPN"}, URI: "vpn:V1", Props: map[string]any{"name": "vpn-1", "vpn_id": "V1"}},
			{Labels: []string{"SegmentList"}, URI: "segment_list:SL1", Props: map[string]any{"hops": []any{"tunnel:T1"}}},
		}, []assembler.Relation{
			{Type: "SEGMENT_LIST_OF", From: "segment_list:SL1", To: "tunnel:T1"},
			{Type: "TUNNEL_FOR", From: "tunnel:T1", To: "vpn:V1"},
		}
}

// TestImpactEngine_Scenario_TunnelSource 以隧道为分析源（07-9）。
// 同一条 TUNNEL_FOR 会被登记三次：广度优先遍历沿图边走到 V1 一次，T1 被端点匹配命中后补记一次，
// 经 SL1 的 hops 命中后再补记一次。三处写的是同一个键，结果里只有一条，没有重复项；
// 任何一处写错，affected_rels 就会多出一条。
// 隧道自身是分析源，不列进 affected_tunnels，也不回退成 Tunnel_Service 业务条目，这一条按现状固定。
func TestImpactEngine_Scenario_TunnelSource(t *testing.T) {
	nodes, rels := tunnelSourceGraph()
	for _, depth := range []int{1, 2, 3} {
		t.Run("depth-"+strconv.Itoa(depth), func(t *testing.T) {
			assertScenario(t, scenarioEngine(t, nodes, rels), "tunnel:T1", depth, scenarioWant{
				label: "Tunnel", level: "LOW", score: 10, maxDepth: depth, // 1 个 VPN ×10
				affected: []string{"segment_list:SL1", "vpn:V1"},
				dist:     map[string]int{"segment_list:SL1": 1, "vpn:V1": 1},
				rels: []string{
					"SEGMENT_LIST_OF:segment_list:SL1->tunnel:T1",
					"TUNNEL_FOR:tunnel:T1->vpn:V1",
				},
				vpns:    []string{"vpn:V1"},
				actions: []string{wantActionLowRisk},
				summary: ImpactSummary{TotalVPNs: 1},
			})
		})
	}
}

// TestAffectedRelKey 去重键由类型、起点、终点三段组成：三段里任何一段不同都是另一条关系，
// 必须得到不同的键。字段相同的关系得到同一个键，由隧道为源的场景用例钉住。
// 现有本体里没有两对端点相同而类型不同的关系，端点互换也总是成对出现，
// 这两条性质只能在键函数这一层钉住，端到端的用例碰不到。
// 已知局限：类型名自己带冒号时，类型与起点分不开（"A" 配 "B:c" 与 "A:B" 配 "c" 同键）。
// 本体里的关系类型名都是不带冒号的标识符，现有数据碰不到，这里不把它当契约。
func TestAffectedRelKey(t *testing.T) {
	base := AffectedRel{Type: "CONNECTS_TO", From: "device:a", To: "device:b"}

	cases := []struct {
		name string
		a, b AffectedRel
	}{
		{"type", base, AffectedRel{Type: "HAS_BGP_PEER", From: "device:a", To: "device:b"}},
		{"from", base, AffectedRel{Type: "CONNECTS_TO", From: "device:c", To: "device:b"}},
		{"to", base, AffectedRel{Type: "CONNECTS_TO", From: "device:a", To: "device:c"}},
		{"swapped endpoints", base, AffectedRel{Type: "CONNECTS_TO", From: "device:b", To: "device:a"}},
		// 起点与终点之间的箭头不能省：省掉之后这两对拼成同一个字符串 A:b:c。
		{"from/to boundary",
			AffectedRel{Type: "A", From: "b", To: ":c"},
			AffectedRel{Type: "A", From: "b:", To: "c"}},
	}
	for _, tc := range cases {
		if affectedRelKey(tc.a) == affectedRelKey(tc.b) {
			t.Errorf("%s: different relations share one key: %+v and %+v", tc.name, tc.a, tc.b)
		}
	}
}
