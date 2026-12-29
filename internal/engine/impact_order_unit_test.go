package engine

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// sortImpactResult 本身：13 个列表全部乱序的结果排成约定顺序，SuggestedActions 原样保留。
// ---------------------------------------------------------------------------

// orderNode 造一个受影响节点，标签、距离和属性都由 URI 决定，用来核对排序时元素是整体移动的。
func orderNode(uri string) AffectedNode {
	return AffectedNode{URI: uri, Label: "Label-" + uri, Distance: len(uri), Details: map[string]any{"uri": uri}}
}

// orderActions 是三类告警同时出现时引擎给出的处置建议原文，按紧急程度排列：紧急 → 注意 → 预警。
// 这个顺序不是字符串升序（“注”的码位比“紧”小），排一下就会变，所以它必须原样保留。
var orderActions = []string{
	fmt.Sprintf(wantActionInterrupted, 1),
	fmt.Sprintf(wantActionDegraded, 1),
	wantActionSPOF,
}

// requireActionsStayUnsorted 断言处置建议的期望值确实不是字符串升序：
// 要是本来就升序，“建议原样保留”的断言就抓不住“把建议也排了序”。
func requireActionsStayUnsorted(t *testing.T, actions []string) {
	t.Helper()
	if slices.IsSorted(actions) {
		t.Fatal("夹具有误：处置建议按紧急程度排列，期望值必须不是字符串升序")
	}
}

// scrambledOrderResult 返回一份 13 个列表全部乱序的结果：节点类列表各 3 个元素，关系 6 个，都不按约定顺序写。
// SuggestedActions 是 orderActions 的一份拷贝：它按紧急程度排列，不是字符串升序，不该被排。
// 要拷贝是因为排序是原地的，和期望值共用底层数组的话排过之后两边一起变，就比不出差别。
func scrambledOrderResult() *ImpactResult {
	return &ImpactResult{
		AffectedNodes: []AffectedNode{orderNode("c"), orderNode("a"), orderNode("b")},
		AffectedRels: []AffectedRel{
			{Type: "TUNNEL_FOR", From: "t-a", To: "v-1"},
			{Type: "BGP_PEER", From: "b-2", To: "s"},
			{Type: "BGP_PEER", From: "b-1", To: "z"},
			{Type: "HAS_INTERFACE", From: "s", To: "if-b"},
			{Type: "BGP_PEER", From: "b-2", To: "a"},
			{Type: "HAS_INTERFACE", From: "s", To: "if-a"},
		},
		PhysicalImpact: PhysicalImpact{
			Devices:    []AffectedNode{orderNode("dev-c"), orderNode("dev-a"), orderNode("dev-b")},
			Interfaces: []AffectedNode{orderNode("if-3"), orderNode("if-1"), orderNode("if-2")},
			Links:      []AffectedNode{orderNode("lk-z"), orderNode("lk-x"), orderNode("lk-y")},
		},
		ProtocolImpact: ProtocolImpact{
			ISIS: []AffectedNode{orderNode("isis-30"), orderNode("isis-10"), orderNode("isis-20")},
			BGP:  []AffectedNode{orderNode("bgp-9"), orderNode("bgp-1"), orderNode("bgp-5")},
		},
		ServiceImpact: ServiceImpact{
			InterruptedSlices: []AffectedNode{orderNode("sl-c"), orderNode("sl-a"), orderNode("sl-b")},
			DegradedSlices:    []AffectedNode{orderNode("sl-33"), orderNode("sl-11"), orderNode("sl-22")},
			AffectedTunnels:   []AffectedNode{orderNode("tu-3"), orderNode("tu-1"), orderNode("tu-2")},
			AffectedVPNs:      []AffectedNode{orderNode("vp-c"), orderNode("vp-a"), orderNode("vp-b")},
		},
		SPOFRisks: []string{
			fmt.Sprintf(spofMsgIsolatedLink, "device:Z-3", 1),
			fmt.Sprintf(spofMsgDegradedDirect, "device:A-1", 1),
			fmt.Sprintf(spofMsgDegradedLink, "device:M-2", 1, 1),
		},
		// 与上面的告警同一顺序：两项一组，说的是同一台设备
		SPOFDevices:      []string{"device:Z-3", "device:A-1", "device:M-2"},
		SuggestedActions: slices.Clone(orderActions),
	}
}

// TestSortImpactResultOrdersEveryList 13 个列表都排成约定顺序；元素整体移动，属性跟着走；SuggestedActions 原样保留。
func TestSortImpactResultOrdersEveryList(t *testing.T) {
	res := scrambledOrderResult()

	sortImpactResult(res)

	for _, list := range []struct {
		name string
		got  []string
		want []string
	}{
		{"affected_nodes", urisInOrder(res.AffectedNodes), []string{"a", "b", "c"}},
		{"affected_rels", relKeysInOrder(res.AffectedRels), []string{
			"BGP_PEER:b-1->z", "BGP_PEER:b-2->a", "BGP_PEER:b-2->s",
			"HAS_INTERFACE:s->if-a", "HAS_INTERFACE:s->if-b",
			"TUNNEL_FOR:t-a->v-1",
		}},
		{"devices", urisInOrder(res.PhysicalImpact.Devices), []string{"dev-a", "dev-b", "dev-c"}},
		{"interfaces", urisInOrder(res.PhysicalImpact.Interfaces), []string{"if-1", "if-2", "if-3"}},
		{"links", urisInOrder(res.PhysicalImpact.Links), []string{"lk-x", "lk-y", "lk-z"}},
		{"isis", urisInOrder(res.ProtocolImpact.ISIS), []string{"isis-10", "isis-20", "isis-30"}},
		{"bgp", urisInOrder(res.ProtocolImpact.BGP), []string{"bgp-1", "bgp-5", "bgp-9"}},
		{"interrupted_slices", urisInOrder(res.ServiceImpact.InterruptedSlices), []string{"sl-a", "sl-b", "sl-c"}},
		{"degraded_slices", urisInOrder(res.ServiceImpact.DegradedSlices), []string{"sl-11", "sl-22", "sl-33"}},
		{"affected_tunnels", urisInOrder(res.ServiceImpact.AffectedTunnels), []string{"tu-1", "tu-2", "tu-3"}},
		{"affected_vpns", urisInOrder(res.ServiceImpact.AffectedVPNs), []string{"vp-a", "vp-b", "vp-c"}},
		{"spof_risks", res.SPOFRisks, []string{
			fmt.Sprintf(spofMsgDegradedDirect, "device:A-1", 1),
			fmt.Sprintf(spofMsgDegradedLink, "device:M-2", 1, 1),
			fmt.Sprintf(spofMsgIsolatedLink, "device:Z-3", 1),
		}},
		{"spof_devices", res.SPOFDevices, []string{"device:A-1", "device:M-2", "device:Z-3"}},
	} {
		if !slices.Equal(list.got, list.want) {
			t.Errorf("%s 排序后 = %v\nwant %v", list.name, list.got, list.want)
		}
	}
	// 两个 SPOF 列表各排各的，排完之后下标相同的两项仍须是同一台设备
	for i, risk := range res.SPOFRisks {
		if !strings.HasPrefix(risk, "设备 "+res.SPOFDevices[i]+" ") {
			t.Errorf("排序后第 %d 项对不上：告警 %q 不是设备 %s 的", i, risk, res.SPOFDevices[i])
		}
	}
	for _, n := range res.AffectedNodes {
		if n.Details["uri"] != n.URI || n.Label != "Label-"+n.URI || n.Distance != len(n.URI) {
			t.Errorf("受影响节点 %q 的属性在排序中错位了: %+v", n.URI, n)
		}
	}
	requireActionsStayUnsorted(t, orderActions)
	if !slices.Equal(res.SuggestedActions, orderActions) {
		t.Errorf("SuggestedActions 按紧急程度排列，不应参与排序: got %v\nwant %v", res.SuggestedActions, orderActions)
	}
}

// TestSortImpactResultHandlesEmptyWithoutAllocating 排好序的结果再排一次不分配内存（排序在每次分析的返回路径上）；
// 空切片还是空切片，nil 还是 nil，不改写结果里列表的“有没有”。
func TestSortImpactResultHandlesEmptyWithoutAllocating(t *testing.T) {
	res := scrambledOrderResult()
	sortImpactResult(res)
	if allocs := testing.AllocsPerRun(100, func() { sortImpactResult(res) }); allocs != 0 {
		t.Errorf("给已排好序的结果排序每轮分配了 %v 次，want 0", allocs)
	}

	empty := &ImpactResult{AffectedNodes: []AffectedNode{}, AffectedRels: []AffectedRel{}, SPOFRisks: []string{}, SPOFDevices: []string{}}
	sortImpactResult(empty)
	if empty.AffectedNodes == nil || len(empty.AffectedNodes) != 0 ||
		empty.AffectedRels == nil || len(empty.AffectedRels) != 0 ||
		empty.SPOFRisks == nil || len(empty.SPOFRisks) != 0 ||
		empty.SPOFDevices == nil || len(empty.SPOFDevices) != 0 {
		t.Errorf("空切片应保持为空切片: %+v", empty)
	}

	bare := &ImpactResult{}
	sortImpactResult(bare)
	if bare.AffectedNodes != nil || bare.AffectedRels != nil || bare.PhysicalImpact.Devices != nil ||
		bare.PhysicalImpact.Interfaces != nil || bare.PhysicalImpact.Links != nil || bare.ProtocolImpact.ISIS != nil ||
		bare.ProtocolImpact.BGP != nil || bare.ServiceImpact.InterruptedSlices != nil ||
		bare.ServiceImpact.DegradedSlices != nil || bare.ServiceImpact.AffectedTunnels != nil ||
		bare.ServiceImpact.AffectedVPNs != nil || bare.SPOFRisks != nil || bare.SPOFDevices != nil {
		t.Errorf("nil 切片应保持为 nil: %+v", bare)
	}
}

// TestCompareAffectedRels 关系比较依次看类型、起点、终点：后一位再小也排不到前面；比较是对称的，相等时为 0。
func TestCompareAffectedRels(t *testing.T) {
	tests := []struct {
		name string
		a, b AffectedRel
	}{
		{"类型不同时，起点和终点再小也排在后面",
			AffectedRel{Type: "B", From: "a", To: "a"}, AffectedRel{Type: "A", From: "z", To: "z"}},
		{"类型相同时先比起点，终点再小也排在后面",
			AffectedRel{Type: "A", From: "b", To: "a"}, AffectedRel{Type: "A", From: "a", To: "z"}},
		{"类型和起点都相同时比终点",
			AffectedRel{Type: "A", From: "a", To: "b"}, AffectedRel{Type: "A", From: "a", To: "a"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := compareAffectedRels(tc.a, tc.b); got <= 0 {
				t.Errorf("compareAffectedRels(%+v, %+v) = %d, want > 0", tc.a, tc.b, got)
			}
			if got := compareAffectedRels(tc.b, tc.a); got >= 0 {
				t.Errorf("compareAffectedRels(%+v, %+v) = %d, want < 0", tc.b, tc.a, got)
			}
		})
	}
	same := AffectedRel{Type: "A", From: "a", To: "a"}
	if got := compareAffectedRels(same, same); got != 0 {
		t.Errorf("compareAffectedRels(%+v, 同一个值) = %d, want 0", same, got)
	}
}
