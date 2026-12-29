package engine

import (
	"slices"
	"strings"
)

// sortImpactResult 把爆炸半径结果的各个列表原地排成固定顺序，不额外分配：
// 节点类列表按 URI 升序，关系列表依次按类型、起点、终点排序，SPOF 告警按告警里的设备 URI 升序，
// SPOF 设备列表按 URI 升序（告警都以“设备 <URI> ”开头，排好之后两个列表仍逐项对应）。
// 分析过程从 map 里收集节点和关系，不排序的话同一请求每次返回的顺序都可能不同。
// SuggestedActions 不参与排序：它按紧急程度排列，顺序本身就是含义。
func sortImpactResult(res *ImpactResult) {
	slices.SortFunc(res.AffectedNodes, compareAffectedNodes)
	slices.SortFunc(res.PhysicalImpact.Devices, compareAffectedNodes)
	slices.SortFunc(res.PhysicalImpact.Interfaces, compareAffectedNodes)
	slices.SortFunc(res.PhysicalImpact.Links, compareAffectedNodes)
	slices.SortFunc(res.ProtocolImpact.ISIS, compareAffectedNodes)
	slices.SortFunc(res.ProtocolImpact.BGP, compareAffectedNodes)
	slices.SortFunc(res.ServiceImpact.InterruptedSlices, compareAffectedNodes)
	slices.SortFunc(res.ServiceImpact.DegradedSlices, compareAffectedNodes)
	slices.SortFunc(res.ServiceImpact.AffectedTunnels, compareAffectedNodes)
	slices.SortFunc(res.ServiceImpact.AffectedVPNs, compareAffectedNodes)
	slices.SortFunc(res.AffectedRels, compareAffectedRels)
	slices.Sort(res.SPOFRisks)
	slices.Sort(res.SPOFDevices)
}

// compareAffectedNodes 按节点 URI 比较两个受影响节点。
func compareAffectedNodes(a, b AffectedNode) int { return strings.Compare(a.URI, b.URI) }

// compareAffectedRels 按类型、起点、终点依次比较两条受影响关系。
func compareAffectedRels(a, b AffectedRel) int {
	if c := strings.Compare(a.Type, b.Type); c != 0 {
		return c
	}
	if c := strings.Compare(a.From, b.From); c != 0 {
		return c
	}
	return strings.Compare(a.To, b.To)
}
