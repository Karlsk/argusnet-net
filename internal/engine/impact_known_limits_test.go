package engine

import (
	"slices"
	"testing"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

// TestImpactEngine_KnownLimitations 固定现行为的已知局限。这些不是期望的业务语义：
// 要改其中任何一条，先定规则并改实现，再把对应用例挪进 TestImpactEngine_Scenario_*。
func TestImpactEngine_KnownLimitations(t *testing.T) {
	spofFor := func(t *testing.T, nodes []assembler.Node, rels []assembler.Relation, source string, depth int) []string {
		t.Helper()
		return scenarioAnalyze(t, scenarioEngine(t, nodes, rels), source, depth).SPOFRisks
	}

	t.Run("两跳外只有一条边的设备被误报为失去主上行", func(t *testing.T) {
		// SPOF 判定只数设备自身除故障源以外的 CONNECTS_TO 边，不要求设备与故障源直连。
		// E 并不与 S 相连，却因为只有 M 这一条边被报“失去主上行”；真正失去一条上行的只有 M。
		rels := []assembler.Relation{scenarioEdge("S", "M"), scenarioEdge("M", "E")}
		assertSPOFRisks(t, spofFor(t, scenarioDevices("S", "M", "E"), rels, "device:S", 3),
			[]string{spofDegraded("M"), spofDegraded("E")})
	})

	t.Run("下行边被当作上行计数，环网节点带下挂设备时不报", func(t *testing.T) {
		// B 下挂 Leaf 后有 3 条边，下行的 Leaf 抵掉了一条上行，B 不被报；Leaf 本身又被上一条局限误报。
		rels := []assembler.Relation{
			scenarioEdge("S", "A"), scenarioEdge("A", "B"), scenarioEdge("B", "C"), scenarioEdge("C", "S"),
			scenarioEdge("B", "Leaf"),
		}
		assertSPOFRisks(t, spofFor(t, scenarioDevices("S", "A", "B", "C", "Leaf"), rels, "device:S", 3),
			[]string{spofDegraded("A"), spofDegraded("C"), spofDegraded("Leaf")})
	})

	t.Run("双归子树整体脱离核心时只报降级不报失联", func(t *testing.T) {
		// Core 故障后 Leaf、U1、U2 与核心侧完全断开，但三者内部仍互通，各剩 1 条边，最高只到“降级”。
		rels := []assembler.Relation{
			scenarioEdge("Leaf", "U1"), scenarioEdge("Leaf", "U2"), scenarioEdge("U1", "Core"), scenarioEdge("U2", "Core"),
		}
		assertSPOFRisks(t, spofFor(t, scenarioDevices("Leaf", "U1", "U2", "Core"), rels, "device:Core", 3),
			[]string{spofDegraded("U1"), spofDegraded("U2")})
	})

	t.Run("自环边被出向与入向各计一次，掩盖失联", func(t *testing.T) {
		// P→P 是非法拓扑里的自环边。统计在出向、入向两个循环里各数到它一次，
		// P 实际只剩故障源这一个邻居，却因为“剩余 2 条”不报。
		rels := []assembler.Relation{scenarioEdge("S", "P"), scenarioEdge("P", "P")}
		assertSPOFRisks(t, spofFor(t, scenarioDevices("S", "P"), rels, "device:S", 3), []string{})
	})

	t.Run("Link 模型下连向同一对端的并行链路按多条冗余计数", func(t *testing.T) {
		// P 离开 S 的去向只有 U 一处，两条到 U 的链路被算成 2 条剩余上行，不报 SPOF。
		nodes := append(scenarioDevices("S", "P", "U"),
			scenarioLink("L1", "S", "P"), scenarioLink("L2", "P", "U"), scenarioLink("L3", "P", "U"))
		assertSPOFRisks(t, spofFor(t, nodes, nil, "device:S", 1), []string{})
	})

	t.Run("共享物理路径的链路按独立冗余计数", func(t *testing.T) {
		// L 的两条上行带同一个 srlg_id，共纤故障时会同断；引擎不读 srlg_id，仍按“剩余 1 条”报降级。
		nodes := append(scenarioDevices("L", "U1", "U2"),
			scenarioSharedPathLink("SL1", "L", "U1", "F1"), scenarioSharedPathLink("SL2", "L", "U2", "F1"))
		assertSPOFRisks(t, spofFor(t, nodes, nil, "device:U1", 1), []string{spofLinkDegraded("L", 1)})
	})

	t.Run("Link 端点写别名时 SPOF 链路统计漏掉这台设备", func(t *testing.T) {
		// Link 的 source_node / dest_node 写的是序列号 SN9，设备 URI 却是 device:CHASSIS-9。
		// 桥接 BFS 能按别名找到对端，SPOF 链路统计只按 URI 里的 ID 查链路，CHASSIS-9 只剩这一条链路也不报。
		nodes := append(scenarioDevices("SRC"), scenarioAliasedDevice(9), scenarioLink("L9", "SRC", "SN9"))
		assertSPOFRisks(t, spofFor(t, nodes, nil, "device:SRC", 1), []string{})
	})

	t.Run("从 Link 端点写了别名的设备出发找不到自己的链路", func(t *testing.T) {
		// 同一张图换成从 device:CHASSIS-9 出发：它的链路登记在别名 SN9 名下，按 URI 里的 ID 一条也找不到。
		nodes := append(scenarioDevices("SRC"), scenarioAliasedDevice(9), scenarioLink("L9", "SRC", "SN9"))
		res := scenarioAnalyze(t, scenarioEngine(t, nodes, nil), "device:CHASSIS-9", 3)
		if len(res.AffectedNodes) != 0 {
			t.Errorf("affected_nodes = %v, want 空", affectedURIs(res.AffectedNodes))
		}
	})

	t.Run("设备 ID 是另一台设备 ID 的前缀时会被误命中", func(t *testing.T) {
		// 隧道的 tunnel_id / name 与 SegmentList 的 hops 都是按“包含设备 ID”匹配，R1 会命中写给 R10 的路径。
		nodes := []assembler.Node{
			scenarioDevice("R1"),
			{Labels: []string{"Tunnel"}, URI: "tunnel:T10", Props: map[string]any{"tunnel_id": "tun-R10-01"}},
			{Labels: []string{"SegmentList"}, URI: "segment_list:SL10", Props: map[string]any{"hops": []any{"device:R10"}}},
			{Labels: []string{"Tunnel"}, URI: "tunnel:T_SEG10", Props: map[string]any{"src_device": "OTHER"}},
		}
		rels := []assembler.Relation{{Type: "SEGMENT_LIST_OF", From: "segment_list:SL10", To: "tunnel:T_SEG10"}}
		res := scenarioAnalyze(t, scenarioEngine(t, nodes, rels), "device:R1", 3)
		assertStringSet(t, "tunnels", affectedURIs(res.ServiceImpact.AffectedTunnels), []string{"tunnel:T10", "tunnel:T_SEG10"})
	})

	t.Run("失联告警仍配“退化为单挂”的处置建议", func(t *testing.T) {
		// spof_risks 已分成降级与失联两种文案，suggested_actions 仍是同一条单挂预警。
		res := scenarioAnalyze(t, scenarioEngine(t, scenarioDevices("S", "P"), []assembler.Relation{scenarioEdge("S", "P")}),
			"device:S", 3)
		assertSPOFRisks(t, res.SPOFRisks, []string{spofIsolated("P")})
		if want := []string{wantActionSPOF}; !slices.Equal(res.SuggestedActions, want) {
			t.Errorf("suggested_actions = %v, want %v", res.SuggestedActions, want)
		}
	})
}
