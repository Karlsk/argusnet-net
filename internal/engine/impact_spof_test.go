package engine

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

// SPOF 告警文案只经 spof_risks 字符串数组对外暴露；测试用字面量钉住文案，防止无意改动。
const (
	wantSpofDegradedDirect = "设备 device:%s 失去主上行，当前剩余上行数仅为 1 条，存在单点故障 (SPOF) 风险"
	wantSpofIsolatedDirect = "设备 device:%s 已失去与故障源相连的全部链路，当前剩余可用链路为 0 条，将完全失联 (SPOF)"
	wantSpofDegradedLink   = "设备 device:%s 失去与故障源相连的 %d 条链路，当前剩余可用上行仅为 1 条，退化为单点故障 (SPOF)"
	wantSpofIsolatedLink   = "设备 device:%s 失去与故障源相连的 %d 条链路，当前已无剩余可用上行，将完全失联 (SPOF)"
)

// assertSPOFRisks 按顺序无关的方式比较 SPOF 告警列表（引擎按 map 迭代输出，顺序不保证）。
func assertSPOFRisks(t *testing.T, got, want []string) {
	t.Helper()
	if !slices.Equal(sortedCopy(got), sortedCopy(want)) {
		t.Errorf("SPOFRisks = %v\nwant %v", got, want)
	}
}

func TestImpactEngine_SPOF_ConnectsToOnly(t *testing.T) {
	// 所有设备都建进图里，只有关系随用例变化，避免“节点不存在”干扰判定
	allDevices := []assembler.Node{
		scenarioDevice("S"), scenarioDevice("A"), scenarioDevice("B"), scenarioDevice("C"),
		scenarioDevice("M"), scenarioDevice("E"), scenarioDevice("P"),
	}

	tests := []struct {
		name  string
		extra []assembler.Node
		rels  []assembler.Relation
		want  []string
	}{
		{
			name: "直连邻居再无其他设备边时报完全失联",
			rels: []assembler.Relation{scenarioEdge("S", "P")},
			want: []string{fmt.Sprintf(wantSpofIsolatedDirect, "P")},
		},
		{
			name: "入向边同样算作连向故障源的边",
			rels: []assembler.Relation{scenarioEdge("P", "S")},
			want: []string{fmt.Sprintf(wantSpofIsolatedDirect, "P")},
		},
		// 对端必须是图里真实存在、但标签不是 Device 的节点：URI 不存在的边两套实现都不会计入，杀不掉缺少标签判断的变异
		{
			name:  "对端不是 Device 的出向边不计入剩余上行",
			extra: []assembler.Node{{Labels: []string{"Link"}, URI: "link:L", Props: map[string]any{"name": "L"}}},
			rels:  []assembler.Relation{scenarioEdge("S", "P"), scenarioEdgeBetween("device:P", "link:L")},
			want:  []string{fmt.Sprintf(wantSpofIsolatedDirect, "P")},
		},
		{
			name:  "对端不是 Device 的入向边不计入剩余上行",
			extra: []assembler.Node{{Labels: []string{"Link"}, URI: "link:L", Props: map[string]any{"name": "L"}}},
			rels:  []assembler.Relation{scenarioEdge("S", "P"), scenarioEdgeBetween("link:L", "device:P")},
			want:  []string{fmt.Sprintf(wantSpofIsolatedDirect, "P")},
		},
		{
			name: "环网上两个直连邻居各剩 1 条报降级，对侧节点剩 2 条不报",
			rels: []assembler.Relation{
				scenarioEdge("S", "A"), scenarioEdge("A", "B"), scenarioEdge("B", "C"), scenarioEdge("C", "S"),
			},
			want: []string{fmt.Sprintf(wantSpofDegradedDirect, "A"), fmt.Sprintf(wantSpofDegradedDirect, "C")},
		},
		{
			name: "各设备剩余 2 条及以上时不报",
			rels: []assembler.Relation{
				scenarioEdge("S", "A"), scenarioEdge("A", "B"), scenarioEdge("A", "C"), scenarioEdge("B", "C"),
			},
			want: []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			nodes := append(slices.Clone(allDevices), tt.extra...)
			res := scenarioAnalyze(t, scenarioEngine(t, nodes, tt.rels), "device:S", 3)
			assertSPOFRisks(t, res.SPOFRisks, tt.want)
		})
	}
}

func TestImpactEngine_SPOF_NonConnectsRelationIsNotIsolation(t *testing.T) {
	// P 只通过非 CONNECTS_TO 关系进入影响面：没有失去任何 CONNECTS_TO 边，不得按失联告警。
	// 两个方向都测，出向与入向边循环里的类型过滤各有用例盯着
	rels := []assembler.Relation{
		{Type: "PEER_OF", From: "device:S", To: "device:P"},
		{Type: "PEER_OF", From: "device:P", To: "device:S"},
	}

	for _, rel := range rels {
		t.Run(rel.From+"->"+rel.To, func(t *testing.T) {
			e := scenarioEngine(t, []assembler.Node{scenarioDevice("S"), scenarioDevice("P")}, []assembler.Relation{rel})
			res := scenarioAnalyze(t, e, "device:S", 3)
			assertSPOFRisks(t, res.SPOFRisks, []string{})
		})
	}
}

func TestImpactEngine_SPOF_LinkModelOnly(t *testing.T) {
	// 只建 Link 节点、不建图边；深度取 1，让影响面里只有直连邻居 P
	allDevices := []assembler.Node{
		scenarioDevice("S"), scenarioDevice("P"), scenarioDevice("U"), scenarioDevice("U1"), scenarioDevice("U2"),
	}

	tests := []struct {
		name  string
		links []assembler.Node
		want  []string
	}{
		{
			name:  "唯一链路连向故障源时报完全失联",
			links: []assembler.Node{scenarioLink("L1", "S", "P")},
			want:  []string{fmt.Sprintf(wantSpofIsolatedLink, "P", 1)},
		},
		{
			name:  "并行链路全部连向故障源时同样报完全失联",
			links: []assembler.Node{scenarioLink("L1", "S", "P"), scenarioLink("L2", "S", "P")},
			want:  []string{fmt.Sprintf(wantSpofIsolatedLink, "P", 2)},
		},
		{
			name:  "失去一条后剩余 1 条报降级",
			links: []assembler.Node{scenarioLink("L1", "S", "P"), scenarioLink("L2", "P", "U")},
			want:  []string{fmt.Sprintf(wantSpofDegradedLink, "P", 1)},
		},
		{
			name:  "失去一条后剩余 2 条不报",
			links: []assembler.Node{scenarioLink("L1", "S", "P"), scenarioLink("L2", "P", "U1"), scenarioLink("L3", "P", "U2")},
			want:  []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			nodes := append(slices.Clone(allDevices), tt.links...)
			res := scenarioAnalyze(t, scenarioEngine(t, nodes, nil), "device:S", 1)
			assertSPOFRisks(t, res.SPOFRisks, tt.want)
		})
	}
}

func TestImpactEngine_SPOF_DualModel(t *testing.T) {
	// 同一对设备同时建了 CONNECTS_TO 图边和 Link 节点；深度取 1，影响面里只有直连邻居 X
	allDevices := []assembler.Node{
		scenarioDevice("S"), scenarioDevice("X"), scenarioDevice("Y"), scenarioDevice("Y1"), scenarioDevice("Y2"),
	}

	tests := []struct {
		name  string
		rels  []assembler.Relation
		links []assembler.Node
		want  []string
	}{
		{
			name:  "两套模型一致且剩余 0 条时只出一条失联告警",
			rels:  []assembler.Relation{scenarioEdge("X", "S")},
			links: []assembler.Node{scenarioLink("LX", "X", "S")},
			want:  []string{fmt.Sprintf(wantSpofIsolatedLink, "X", 1)},
		},
		{
			name:  "两套模型一致且剩余 1 条时只出一条降级告警",
			rels:  []assembler.Relation{scenarioEdge("X", "S"), scenarioEdge("X", "Y")},
			links: []assembler.Node{scenarioLink("LX", "X", "S"), scenarioLink("LY", "X", "Y")},
			want:  []string{fmt.Sprintf(wantSpofDegradedDirect, "X")},
		},
		{
			name:  "两套模型矛盾（图边指向失联而链路显示有余量）时不报",
			rels:  []assembler.Relation{scenarioEdge("X", "S")},
			links: []assembler.Node{scenarioLink("LY1", "X", "Y1"), scenarioLink("LY2", "X", "Y2")},
			want:  []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			nodes := append(slices.Clone(allDevices), tt.links...)
			res := scenarioAnalyze(t, scenarioEngine(t, nodes, tt.rels), "device:S", 1)
			assertSPOFRisks(t, res.SPOFRisks, tt.want)
			for uri, n := range spofCountByDevice(res.SPOFRisks) {
				if n > 1 {
					t.Errorf("device %s reported %d times, want at most 1: %v", uri, n, res.SPOFRisks)
				}
			}
		})
	}
}

// spofCountByDevice 统计每台设备出现在 SPOF 告警里的次数。
func spofCountByDevice(spofs []string) map[string]int {
	counts := make(map[string]int)
	for _, s := range spofs {
		start := strings.Index(s, "device:")
		if start < 0 {
			continue
		}
		rest := s[start:]
		if end := strings.IndexByte(rest, ' '); end > 0 {
			rest = rest[:end]
		}
		counts[rest]++
	}
	return counts
}

func TestImpactEngine_SPOF_IsolationKeepsWeightsAndLevel(t *testing.T) {
	// 两台设备直连：一台故障后另一台完全失联。权重与等级规则不变：1 台设备 × 5 + 1 条 SPOF × 10 = 15，仍为 LOW
	e := scenarioEngine(t,
		[]assembler.Node{scenarioDevice("S"), scenarioDevice("P")},
		[]assembler.Relation{scenarioEdge("S", "P")},
	)

	res := scenarioAnalyze(t, e, "device:S", 3)
	assertSPOFRisks(t, res.SPOFRisks, []string{fmt.Sprintf(wantSpofIsolatedDirect, "P")})
	if res.RiskScore != 15 {
		t.Errorf("RiskScore = %d, want 15", res.RiskScore)
	}
	if res.BlastRadiusLevel != "LOW" {
		t.Errorf("BlastRadiusLevel = %q, want LOW", res.BlastRadiusLevel)
	}
	wantActions := []string{"【预警】多台邻接设备已退化为单挂节点，请严禁在此期间进行相邻拓扑区的并行割接操作。"}
	if !slices.Equal(res.SuggestedActions, wantActions) {
		t.Errorf("SuggestedActions = %v, want %v", res.SuggestedActions, wantActions)
	}
}

func TestImpactEngine_SPOF_MockNetboxFixture(t *testing.T) {
	e := newMockNetboxEngine(t)

	tests := []struct {
		source    string
		wantLevel string
		wantScore int
		wantSpof  []string
	}{
		{
			// 核心故障：下联两台设备各剩 1 条上行
			source:    "device:SN12345",
			wantLevel: "HIGH",
			wantScore: 45,
			wantSpof: []string{
				fmt.Sprintf(wantSpofDegradedDirect, "SN12346"),
				fmt.Sprintf(wantSpofDegradedDirect, "SN12347"),
			},
		},
		{
			// 汇聚故障：核心失去唯一一条上行，下联接入设备只剩连接故障源的一条边，两台都完全失联。
			// 夹具的 Link 节点不带 source_node/dest_node，Link 统计为空，所以两台都走图边失联文案
			source:    "device:SN12346",
			wantLevel: "HIGH",
			wantScore: 45,
			wantSpof: []string{
				fmt.Sprintf(wantSpofIsolatedDirect, "SN12345"),
				fmt.Sprintf(wantSpofIsolatedDirect, "SN12347"),
			},
		},
		{
			// 接入故障：上联两台设备各剩 1 条
			source:    "device:SN12347",
			wantLevel: "MEDIUM",
			wantScore: 35,
			wantSpof: []string{
				fmt.Sprintf(wantSpofDegradedDirect, "SN12345"),
				fmt.Sprintf(wantSpofDegradedDirect, "SN12346"),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.source, func(t *testing.T) {
			res := scenarioAnalyze(t, e, tt.source, 3)
			assertSPOFRisks(t, res.SPOFRisks, tt.wantSpof)
			if res.BlastRadiusLevel != tt.wantLevel || res.RiskScore != tt.wantScore {
				t.Errorf("level/score = %s/%d, want %s/%d", res.BlastRadiusLevel, res.RiskScore, tt.wantLevel, tt.wantScore)
			}
		})
	}
}
