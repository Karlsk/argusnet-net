package engine

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/connector/mock"
	"gitlab.com/pml/network-digital-twin/internal/normalizer"
	"gitlab.com/pml/network-digital-twin/internal/schema"
)

// ---------------------------------------------------------------------------
// 爆炸半径场景测试的公共夹具
// ---------------------------------------------------------------------------

// mockNetboxEntityTypes 是 testdata/mock_netbox 夹具包含的实体类型。
var mockNetboxEntityTypes = []string{"Device", "Interface", "ISIS", "Link", "Network_Slice"}

// scenarioDevice 构造带 Device 标签的节点，URI 与 serial_number 同为传入的 ID。
func scenarioDevice(id string) assembler.Node {
	return assembler.Node{
		Labels: []string{"Device"},
		URI:    "device:" + id,
		Props:  map[string]any{"name": id, "serial_number": id},
	}
}

// scenarioAliasedDevice 构造一台链路端点写法与 URI 不一致的设备：URI 是 device:CHASSIS-<n>，
// 序列号是 SN<n>，Link 的 source_node / dest_node 里写的是 SN<n>。
func scenarioAliasedDevice(n int) assembler.Node {
	return assembler.Node{
		Labels: []string{"Device"},
		URI:    fmt.Sprintf("device:CHASSIS-%d", n),
		Props:  map[string]any{"name": fmt.Sprintf("PEER-%d", n), "serial_number": fmt.Sprintf("SN%d", n)},
	}
}

// scenarioLink 构造 Link 节点。Link 是属性桥接模型，端点取设备原始 ID，不产生图边。
func scenarioLink(name, srcID, dstID string) assembler.Node {
	return assembler.Node{
		Labels: []string{"Link"},
		URI:    "link:" + name,
		Props:  map[string]any{"name": name, "source_node": srcID, "dest_node": dstID},
	}
}

// scenarioSharedPathLink 构造带 srlg_id 的 Link 节点，表示与其他链路共享同一段物理路径。
func scenarioSharedPathLink(name, srcID, dstID, srlgID string) assembler.Node {
	link := scenarioLink(name, srcID, dstID)
	link.Props["srlg_id"] = srlgID
	return link
}

// scenarioDevices 批量构造 scenarioDevice。
func scenarioDevices(ids ...string) []assembler.Node {
	nodes := make([]assembler.Node, 0, len(ids))
	for _, id := range ids {
		nodes = append(nodes, scenarioDevice(id))
	}
	return nodes
}

// scenarioEdge 构造两个设备之间的 CONNECTS_TO 图边。
func scenarioEdge(fromID, toID string) assembler.Relation {
	return scenarioEdgeBetween("device:"+fromID, "device:"+toID)
}

// scenarioEdgeBetween 构造任意两个 URI 之间的 CONNECTS_TO 图边，用于对端不是 Device 的用例。
func scenarioEdgeBetween(fromURI, toURI string) assembler.Relation {
	return assembler.Relation{Type: "CONNECTS_TO", From: fromURI, To: toURI}
}

// scenarioEngine 用给定节点和关系构造内存图，并返回基于该图的 ImpactEngine。
func scenarioEngine(t testing.TB, nodes []assembler.Node, rels []assembler.Relation) *ImpactEngine {
	t.Helper()
	return NewImpactEngine(newTestEnginePGMemoryGraph(t, "default", nodes, rels))
}

// scenarioAnalyze 在 default 库上执行一次分析并返回结果。
func scenarioAnalyze(t testing.TB, e *ImpactEngine, sourceURI string, depth int) *ImpactResult {
	t.Helper()
	res, err := e.AnalyzeWithDB(context.Background(), "default", sourceURI, depth)
	if err != nil {
		t.Fatalf("AnalyzeWithDB(%q, depth=%d) error = %v", sourceURI, depth, err)
	}
	return res
}

// affectedURIs 返回受影响节点列表的 URI，升序。
func affectedURIs(nodes []AffectedNode) []string {
	out := make([]string, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, n.URI)
	}
	slices.Sort(out)
	return out
}

// sortedCopy 返回升序副本，用于与期望值做顺序无关的比较。
func sortedCopy(items []string) []string {
	out := slices.Clone(items)
	slices.Sort(out)
	return out
}

// compareURI 和 compareRelOrder 是测试侧独立写出的输出顺序规则，不复用引擎的排序代码：
// 节点按 URI 升序，关系依次按类型、起点、终点。
func compareURI(a, b AffectedNode) int { return strings.Compare(a.URI, b.URI) }

func compareRelOrder(a, b AffectedRel) int {
	if c := strings.Compare(a.Type, b.Type); c != 0 {
		return c
	}
	if c := strings.Compare(a.From, b.From); c != 0 {
		return c
	}
	return strings.Compare(a.To, b.To)
}

// requireSortedImpactLists 断言结果的各个列表都按引擎约定的固定顺序输出：
// 十个节点类列表按 URI 升序，affected_rels 按类型、起点、终点排序，
// spof_risks 按告警里的设备 URI 升序，spof_devices 按 URI 升序且与 spof_risks 逐项对应。
func requireSortedImpactLists(t *testing.T, res *ImpactResult) {
	t.Helper()
	for _, list := range []struct {
		name  string
		nodes []AffectedNode
	}{
		{"affected_nodes", res.AffectedNodes},
		{"devices", res.PhysicalImpact.Devices},
		{"interfaces", res.PhysicalImpact.Interfaces},
		{"links", res.PhysicalImpact.Links},
		{"isis", res.ProtocolImpact.ISIS},
		{"bgp", res.ProtocolImpact.BGP},
		{"interrupted_slices", res.ServiceImpact.InterruptedSlices},
		{"degraded_slices", res.ServiceImpact.DegradedSlices},
		{"affected_tunnels", res.ServiceImpact.AffectedTunnels},
		{"affected_vpns", res.ServiceImpact.AffectedVPNs},
	} {
		if slices.IsSortedFunc(list.nodes, compareURI) {
			continue
		}
		uris := make([]string, 0, len(list.nodes))
		for _, n := range list.nodes {
			uris = append(uris, n.URI)
		}
		t.Errorf("%s 没有按 URI 升序输出: %v", list.name, uris)
	}
	if !slices.IsSortedFunc(res.AffectedRels, compareRelOrder) {
		keys := make([]string, 0, len(res.AffectedRels))
		for _, r := range res.AffectedRels {
			keys = append(keys, r.Type+":"+r.From+"->"+r.To)
		}
		t.Errorf("affected_rels 没有按类型、起点、终点排序: %v", keys)
	}
	if !slices.IsSorted(res.SPOFRisks) {
		t.Errorf("spof_risks 没有按设备 URI 升序输出: %v", res.SPOFRisks)
	}
	if !slices.IsSorted(res.SPOFDevices) {
		t.Errorf("spof_devices 没有按 URI 升序输出: %v", res.SPOFDevices)
	}
	for i, risk := range res.SPOFRisks {
		if i >= len(res.SPOFDevices) || !strings.HasPrefix(risk, "设备 "+res.SPOFDevices[i]+" ") {
			t.Errorf("spof_risks 与 spof_devices 第 %d 项对不上: %v / %v", i, res.SPOFRisks, res.SPOFDevices)
			break
		}
	}
	if len(res.SPOFRisks) != len(res.SPOFDevices) {
		t.Errorf("spof_risks 有 %d 条而 spof_devices 有 %d 台: %v / %v",
			len(res.SPOFRisks), len(res.SPOFDevices), res.SPOFRisks, res.SPOFDevices)
	}
}

// spofDegraded 返回图边模型下降级告警的期望文案。
func spofDegraded(id string) string { return fmt.Sprintf(wantSpofDegradedDirect, id) }

// spofIsolated 返回图边模型下失联告警的期望文案。
func spofIsolated(id string) string { return fmt.Sprintf(wantSpofIsolatedDirect, id) }

// spofLinkDegraded 返回 Link 模型下降级告警的期望文案，lost 为失去的链路数。
func spofLinkDegraded(id string, lost int) string {
	return fmt.Sprintf(wantSpofDegradedLink, id, lost)
}

// spofLinkIsolated 返回 Link 模型下失联告警的期望文案，lost 为失去的链路数。
func spofLinkIsolated(id string, lost int) string {
	return fmt.Sprintf(wantSpofIsolatedLink, id, lost)
}

// newMockNetboxModel 走 Connector → Normalizer → GraphAssembler 管线加载 testdata/mock_netbox 夹具，返回组装后的图模型。
// 夹具拓扑：SN12347 → SN12346 → SN12345（upstream_links 推导出 2 条 CONNECTS_TO）。
// 夹具另有 2 条 Link 节点，但它们只带 link_id/name/bandwidth/status，不带 source_node/dest_node，不参与 SPOF 链路统计。
func newMockNetboxModel(t testing.TB) *assembler.GraphModel {
	t.Helper()

	reg := schema.NewSchemaRegistry()
	if err := reg.Load(filepath.Join("..", "..", "ontology")); err != nil {
		t.Fatalf("load ontology: %v", err)
	}

	dataDir := filepath.Join("..", "..", "testdata", "mock_netbox")
	conn := mock.NewMockConnector("scenario-mock", dataDir, mockNetboxEntityTypes)
	norm := normalizer.NewNormalizer(reg)

	var normalized []normalizer.NormalizedResource
	for _, entityType := range mockNetboxEntityTypes {
		resources, err := conn.Collect(context.Background(), entityType)
		if err != nil {
			t.Fatalf("collect %s: %v", entityType, err)
		}
		for _, r := range resources {
			nr, err := norm.Normalize(r)
			if err != nil {
				t.Fatalf("normalize %s/%s: %v", r.Kind, r.ID, err)
			}
			normalized = append(normalized, *nr)
		}
	}

	model, _, err := assembler.NewGraphAssembler(reg).Assemble(normalized)
	if err != nil {
		t.Fatalf("assemble mock_netbox: %v", err)
	}
	return model
}

// newMockNetboxEngine 用 newMockNetboxModel 加载的夹具图构造内存图上的 ImpactEngine。
func newMockNetboxEngine(t testing.TB) *ImpactEngine {
	t.Helper()
	model := newMockNetboxModel(t)
	return scenarioEngine(t, model.Nodes, model.Relations)
}
