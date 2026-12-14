package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/config"
	"gitlab.com/pml/network-digital-twin/internal/graph"
)

// ---------------------------------------------------------------------------
// Test helpers
// ---------------------------------------------------------------------------

func newTestEnginePGMemoryGraph(t testing.TB, db string, nodes []assembler.Node, rels []assembler.Relation) graph.GraphDB {
	t.Helper()
	g, err := graph.NewPGMemoryGraph(context.Background(), nil, 0)
	if err != nil {
		t.Fatalf("NewPGMemoryGraph() error = %v", err)
	}
	if len(nodes) > 0 || len(rels) > 0 {
		if err := g.BulkCreate(context.Background(), db, nodes, rels); err != nil {
			t.Fatalf("BulkCreate(%q) error = %v", db, err)
		}
	}
	return g
}

type mockEngineGraphDB struct {
	getFullGraphErr error
}

var _ graph.GraphDB = (*mockEngineGraphDB)(nil)

func (m *mockEngineGraphDB) Ping(_ context.Context) error { return nil }
func (m *mockEngineGraphDB) Close() error                 { return nil }
func (m *mockEngineGraphDB) BulkCreate(_ context.Context, _ string, _ []assembler.Node, _ []assembler.Relation) error {
	return nil
}
func (m *mockEngineGraphDB) Upsert(_ context.Context, _ string, _ []assembler.Node, _ []assembler.Relation) error {
	return nil
}
func (m *mockEngineGraphDB) DeleteRelations(_ context.Context, _ string, _ []assembler.Relation) error {
	return nil
}
func (m *mockEngineGraphDB) DeleteByURIs(_ context.Context, _ string, _ []string) error {
	return nil
}
func (m *mockEngineGraphDB) BuildCypher(_ string, _ string, _ []assembler.Node, _ []assembler.Relation, _ []string) (string, map[string]any) {
	return "", nil
}
func (m *mockEngineGraphDB) Query(_ context.Context, _ string, _ string, _ map[string]any) ([]map[string]any, error) {
	return nil, graph.ErrCypherUnsupportedInPGMemory
}
func (m *mockEngineGraphDB) ClearDB(_ context.Context, _ string) error         { return nil }
func (m *mockEngineGraphDB) CloneDB(_ context.Context, _, _ string) error      { return nil }
func (m *mockEngineGraphDB) ListDBs(_ context.Context) ([]string, error)       { return nil, nil }
func (m *mockEngineGraphDB) HasDB(_ context.Context, _ string) (bool, error)   { return false, nil }
func (m *mockEngineGraphDB) EnsureIndexes(_ context.Context, _ []string) error { return nil }
func (m *mockEngineGraphDB) GetNodeByURI(_ context.Context, _ string, _ string) (*assembler.Node, error) {
	return nil, nil
}
func (m *mockEngineGraphDB) ListNodes(_ context.Context, _ string, _ string, _, _ int) ([]assembler.Node, int, error) {
	return nil, 0, nil
}
func (m *mockEngineGraphDB) GetNeighbors(_ context.Context, _ string, _ string, _ []string, _ string) ([]graph.NeighborEdge, error) {
	return nil, nil
}
func (m *mockEngineGraphDB) GetFullGraph(_ context.Context, _ string) (*assembler.GraphModel, error) {
	if m.getFullGraphErr != nil {
		return nil, m.getFullGraphErr
	}
	return &assembler.GraphModel{}, nil
}
func (m *mockEngineGraphDB) DiffDBs(_ context.Context, _, _ string) (*graph.GraphDiff, error) {
	return &graph.GraphDiff{}, nil
}

// ---------------------------------------------------------------------------
// ImpactEngine
// ---------------------------------------------------------------------------

func TestImpactEngine_New(t *testing.T) {
	e := NewImpactEngine()
	if e == nil {
		t.Fatal("NewImpactEngine() returned nil")
	}
}

func TestImpactEngine_Analyze_ContextCancelled(t *testing.T) {
	e := NewImpactEngine(newTestEnginePGMemoryGraph(t, "default", nil, nil))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result, err := e.Analyze(ctx, "device:A", 1)
	if err == nil {
		t.Error("Analyze() should fail when context is canceled")
	}
	if result != nil {
		t.Errorf("Analyze() result = %v, want nil", result)
	}
}

func TestImpactEngine_Analyze_ValidationErrors(t *testing.T) {
	e := NewImpactEngine(newTestEnginePGMemoryGraph(t, "default", nil, nil))
	_, err := e.Analyze(context.Background(), "", 2)
	if err == nil || !strings.Contains(err.Error(), "node URI must not be empty") {
		t.Errorf("expected empty URI error, got: %v", err)
	}

	eNoDB := NewImpactEngine()
	_, err = eNoDB.Analyze(context.Background(), "device:A", 2)
	if err == nil || !strings.Contains(err.Error(), "graph db not configured") {
		t.Errorf("expected graph db not configured error, got: %v", err)
	}

	wantErr := errors.New("full graph load failed")
	eErr := NewImpactEngine(&mockEngineGraphDB{getFullGraphErr: wantErr})
	_, err = eErr.Analyze(context.Background(), "device:A", 2)
	if !errors.Is(err, wantErr) {
		t.Errorf("expected wrapped GetFullGraph error, got: %v", err)
	}
}

func TestImpactEngine_Analyze_NodeNotFound(t *testing.T) {
	gdb := newTestEnginePGMemoryGraph(t, "default", []assembler.Node{
		{Labels: []string{"Device"}, URI: "device:Other", Props: map[string]any{"name": "Other"}},
	}, nil)
	e := NewImpactEngine(gdb)
	_, err := e.Analyze(context.Background(), "device:NonExistent", 2)
	if !errors.Is(err, ErrNodeNotFound) {
		t.Errorf("expected ErrNodeNotFound, got: %v", err)
	}
}

func TestImpactEngine_Analyze_FullBlastRadius(t *testing.T) {
	// 构造覆盖物理、协议、隧道、SegmentList([]any hops)、VPN、Network_Slice(float64 path_count) 与 SPOF 的全层图
	gdb := newTestEnginePGMemoryGraph(t, "default", []assembler.Node{
		{Labels: []string{"Resource", "Device"}, URI: "device:Core-R01", Props: map[string]any{"name": "Core-R01", "serial_number": "Core-R01"}},
		{Labels: []string{"Resource", "Device"}, URI: "device:Peer-R02", Props: map[string]any{"name": "Peer-R02", "serial_number": "Peer-R02"}},
		{Labels: []string{"Device"}, URI: "device:Core-R03", Props: map[string]any{"name": "Core-R03", "serial_number": "Core-R03"}},
		{Labels: []string{"Device"}, URI: "device:Ingress-01", Props: map[string]any{"name": "Ingress-01"}},
		{Labels: []string{"Device"}, URI: "device:Egress-01", Props: map[string]any{"name": "Egress-01"}},
		{Labels: []string{"Interface"}, URI: "iface:Core-R01_GE1/0/1", Props: map[string]any{"name": "GE1/0/1", "device_serial": "Core-R01"}},
		{Labels: []string{"Link"}, URI: "link:Core-R01_GE1/0/1--Peer-R02_GE1/0/1", Props: map[string]any{"bandwidth": "100G", "source_node": "Core-R01", "dest_node": "Peer-R02"}},
		{Labels: []string{"ISIS"}, URI: "isis:100_GE1/0/1", Props: map[string]any{"process": "100"}},
		{Labels: []string{"BGP"}, URI: "bgp:192.168.1.2", Props: map[string]any{"peer_ip": "192.168.1.2"}},
		// Tunnel 1: 端点直接命中 Core-R01
		{Labels: []string{"Tunnel"}, URI: "tunnel:T1", Props: map[string]any{"name": "SRv6-Policy-01", "src_device": "device:Core-R01"}},
		{Labels: []string{"VPN"}, URI: "vpn:V1", Props: map[string]any{"name": "Finance-L3VPN", "vpn_id": "V1"}},
		// Tunnel 2: 通过 SegmentList.hops ([]any 模拟 PG17 JSONB 反序列化) 穿透命中 Core-R01
		{Labels: []string{"SegmentList"}, URI: "segment_list:SL1", Props: map[string]any{"hops": []any{"device:Ingress-01", "Core-R01", "device:Egress-01"}}},
		{Labels: []string{"Tunnel"}, URI: "tunnel:T2", Props: map[string]any{"name": "SRv6-Policy-02", "src_device": "device:Ingress-01", "dst_device": "device:Egress-01"}},
		{Labels: []string{"VPN"}, URI: "vpn:V2", Props: map[string]any{"name": "Cloud-L3VPN", "vpn_id": "V2"}},
		// Network_Slice: S1 硬中断、S2 has_protection=true 降级、S3 path_count=float64(2) JSONB 回归降级
		{Labels: []string{"Network_Slice"}, URI: "slice:S1", Props: map[string]any{"name": "Critical-Fin-Slice", "vpn_id": "V1", "has_protection": false}},
		{Labels: []string{"Network_Slice"}, URI: "slice:S2", Props: map[string]any{"name": "Video-Slice", "vpn_id": "V1", "has_protection": true}},
		{Labels: []string{"Network_Slice"}, URI: "slice:S3", Props: map[string]any{"name": "Cloud-Slice", "vpn_id": "V2", "path_count": float64(2)}},
	}, []assembler.Relation{
		// 物理与协议图边（含反向边测试无向 BFS）
		{Type: "HAS_INTERFACE", From: "device:Core-R01", To: "iface:Core-R01_GE1/0/1"},
		{Type: "ENDPOINT", From: "link:Core-R01_GE1/0/1--Peer-R02_GE1/0/1", To: "iface:Core-R01_GE1/0/1"},
		{Type: "RUNS_ISIS", From: "iface:Core-R01_GE1/0/1", To: "isis:100_GE1/0/1"},
		{Type: "BGP_PEER", From: "bgp:192.168.1.2", To: "device:Core-R01"}, // 入向边验证无向遍历
		// Peer-R02 仅连接 Core-R01 与 Core-R03，Core-R01 故障后剩余 1 条 CONNECTS_TO -> SPOF
		{Type: "CONNECTS_TO", From: "device:Core-R01", To: "device:Peer-R02"},
		{Type: "CONNECTS_TO", From: "device:Peer-R02", To: "device:Core-R03"},
		// 传输与业务关联
		{Type: "TUNNEL_FOR", From: "tunnel:T1", To: "vpn:V1"},
		{Type: "SEGMENT_LIST_OF", From: "segment_list:SL1", To: "tunnel:T2"},
		{Type: "TUNNEL_FOR", From: "tunnel:T2", To: "vpn:V2"},
	})

	e := NewImpactEngine(gdb)
	res, err := e.AnalyzeWithDB(context.Background(), "default", "device:Core-R01", 2)
	if err != nil {
		t.Fatalf("AnalyzeWithDB() error = %v", err)
	}

	if res.SourceNode != "device:Core-R01" {
		t.Errorf("SourceNode = %q, want device:Core-R01", res.SourceNode)
	}
	if res.SourceLabel != "Device" {
		t.Errorf("SourceLabel = %q, want Device", res.SourceLabel)
	}
	if res.BlastRadiusLevel != "CRITICAL" {
		t.Errorf("BlastRadiusLevel = %q, want CRITICAL", res.BlastRadiusLevel)
	}
	if res.RiskScore < 75 {
		t.Errorf("RiskScore = %d, expected >= 75", res.RiskScore)
	}

	// 物理层
	if len(res.PhysicalImpact.Interfaces) != 1 {
		t.Errorf("Interfaces count = %d, want 1", len(res.PhysicalImpact.Interfaces))
	}
	if len(res.PhysicalImpact.Links) != 1 {
		t.Errorf("Links count = %d, want 1", len(res.PhysicalImpact.Links))
	}
	if len(res.PhysicalImpact.Devices) < 1 {
		t.Errorf("Devices count = %d, want >= 1", len(res.PhysicalImpact.Devices))
	}

	// 协议层（含入向 BGP 边）
	if len(res.ProtocolImpact.ISIS) != 1 {
		t.Errorf("ISIS count = %d, want 1", len(res.ProtocolImpact.ISIS))
	}
	if len(res.ProtocolImpact.BGP) != 1 {
		t.Errorf("BGP count = %d, want 1", len(res.ProtocolImpact.BGP))
	}

	// 隧道与 VPN（验证 Tunnel 直接命中 + SegmentList []any hops 穿透）
	if len(res.ServiceImpact.AffectedTunnels) != 2 {
		t.Errorf("AffectedTunnels = %d, want 2", len(res.ServiceImpact.AffectedTunnels))
	}
	if len(res.ServiceImpact.AffectedVPNs) != 2 {
		t.Errorf("AffectedVPNs = %d, want 2", len(res.ServiceImpact.AffectedVPNs))
	}

	// 业务切片（验证硬中断 1 + 保护降级 2，其中 S3 为 float64 path_count=2）
	if len(res.ServiceImpact.InterruptedSlices) != 1 {
		t.Errorf("InterruptedSlices = %d, want 1", len(res.ServiceImpact.InterruptedSlices))
	}
	if len(res.ServiceImpact.DegradedSlices) != 2 {
		t.Errorf("DegradedSlices = %d, want 2 (has_protection=true + float64 path_count=2)", len(res.ServiceImpact.DegradedSlices))
	}

	// SPOF 告警应准确检出 device:Peer-R02
	foundPeerR02SPOF := false
	for _, s := range res.SPOFRisks {
		if strings.Contains(s, "device:Peer-R02") {
			foundPeerR02SPOF = true
			break
		}
	}
	if !foundPeerR02SPOF {
		t.Errorf("expected SPOFRisks to contain device:Peer-R02, got: %v", res.SPOFRisks)
	}

	if len(res.SuggestedActions) < 3 {
		t.Errorf("SuggestedActions = %d, expected >= 3 (interrupted + degraded + spof)", len(res.SuggestedActions))
	}
	if res.Summary.InterruptedCount != 1 || res.Summary.DegradedCount != 2 {
		t.Errorf("Summary = %+v, want InterruptedCount=1, DegradedCount=2", res.Summary)
	}
}

func TestImpactEngine_Analyze_LinkBridgeSPOFAndTunnelFallback(t *testing.T) {
	// 纯属性桥接模型（无 CONNECTS_TO / HAS_INTERFACE 图边），验证 Link 桥接 BFS、Link 级 SPOF 与 Tunnel_Service 回退
	gdb := newTestEnginePGMemoryGraph(t, "default", []assembler.Node{
		{Labels: []string{"Device"}, URI: "device:SRC", Props: map[string]any{"serial_number": "SRC"}},
		{Labels: []string{"Device"}, URI: "device:PEER_SPOF", Props: map[string]any{"hostname": "PEER_SPOF"}},
		{Labels: []string{"Device"}, URI: "device:PEER_SAFE", Props: map[string]any{"name": "PEER_SAFE"}},
		{Labels: []string{"Device"}, URI: "device:UP1", Props: map[string]any{"name": "UP1"}},
		{Labels: []string{"Device"}, URI: "device:UP2", Props: map[string]any{"name": "UP2"}},
		// 接口前缀匹配（无 device_serial）
		{Labels: []string{"Interface"}, URI: "iface:SRC_GE0/0/1", Props: map[string]any{"name": "GE0/0/1"}},
		// PEER_SPOF 有 2 条链路（1 条连 SRC，1 条连 UP1 -> 剩余 1 条 -> 触发 SPOF）
		{Labels: []string{"Link"}, URI: "link:SRC--PEER_SPOF", Props: map[string]any{"source_node": "SRC", "dest_node": "PEER_SPOF"}},
		{Labels: []string{"Link"}, URI: "link:PEER_SPOF--UP1", Props: map[string]any{"source_node": "PEER_SPOF", "dest_node": "UP1"}},
		// PEER_SAFE 有 3 条链路（1 条连 SRC，2 条分别连 UP1/UP2 -> 剩余 2 条 -> 不触发 SPOF）
		{Labels: []string{"Link"}, URI: "link:SRC--PEER_SAFE", Props: map[string]any{"source_node": "SRC", "dest_node": "PEER_SAFE"}},
		{Labels: []string{"Link"}, URI: "link:PEER_SAFE--UP1", Props: map[string]any{"source_node": "PEER_SAFE", "dest_node": "UP1"}},
		{Labels: []string{"Link"}, URI: "link:PEER_SAFE--UP2", Props: map[string]any{"source_node": "PEER_SAFE", "dest_node": "UP2"}},
		// 无 Network_Slice，回退将 Tunnel 评估为 Tunnel_Service（测试 float64 path_count、backup 名称与单路径中断）
		{Labels: []string{"Tunnel"}, URI: "tunnel:T_FLOAT", Props: map[string]any{"src_device": "SRC", "path_count": float64(2)}},
		{Labels: []string{"Tunnel"}, URI: "tunnel:T_BACKUP", Props: map[string]any{"dst_device": "SRC", "name": "srv6-backup-policy"}},
		{Labels: []string{"Tunnel"}, URI: "tunnel:T_SINGLE", Props: map[string]any{"tunnel_id": "tun-SRC-01", "path_count": float64(1)}},
		// SegmentList 使用 []string hops
		{Labels: []string{"SegmentList"}, URI: "segment_list:SL_STR", Props: map[string]any{"hops": []string{"device:SRC", "device:UP1"}}},
		{Labels: []string{"Tunnel"}, URI: "tunnel:T_SEG", Props: map[string]any{"name": "seg-tun", "path_count": int(1)}},
	}, []assembler.Relation{
		{Type: "SEGMENT_LIST_OF", From: "segment_list:SL_STR", To: "tunnel:T_SEG"},
	})

	e := NewImpactEngine(gdb)
	res, err := e.AnalyzeWithDB(context.Background(), "default", "device:SRC", 1)
	if err != nil {
		t.Fatalf("AnalyzeWithDB() error = %v", err)
	}

	if len(res.PhysicalImpact.Interfaces) != 1 {
		t.Errorf("Interfaces = %d, want 1 (prefix match)", len(res.PhysicalImpact.Interfaces))
	}
	if len(res.PhysicalImpact.Links) != 2 {
		t.Errorf("Links = %d, want 2", len(res.PhysicalImpact.Links))
	}

	// 验证 SPOF 仅命中 PEER_SPOF 而非 PEER_SAFE
	var spofHit, safeHit bool
	for _, r := range res.SPOFRisks {
		if strings.Contains(r, "device:PEER_SPOF") {
			spofHit = true
		}
		if strings.Contains(r, "device:PEER_SAFE") {
			safeHit = true
		}
	}
	if !spofHit {
		t.Errorf("expected SPOF for device:PEER_SPOF, got: %v", res.SPOFRisks)
	}
	if safeHit {
		t.Errorf("unexpected SPOF for redundant device:PEER_SAFE, got: %v", res.SPOFRisks)
	}

	// 验证 Tunnel_Service 回退：2 降级（T_FLOAT, T_BACKUP）+ 2 中断（T_SINGLE, T_SEG）
	if len(res.ServiceImpact.DegradedSlices) != 2 {
		t.Errorf("DegradedSlices = %d, want 2", len(res.ServiceImpact.DegradedSlices))
	}
	if len(res.ServiceImpact.InterruptedSlices) != 2 {
		t.Errorf("InterruptedSlices = %d, want 2", len(res.ServiceImpact.InterruptedSlices))
	}
	for _, s := range res.ServiceImpact.DegradedSlices {
		if s.Label != "Tunnel_Service" {
			t.Errorf("fallback slice label = %q, want Tunnel_Service", s.Label)
		}
	}
}

func TestImpactEngine_Analyze_DepthClampingAndLowRisk(t *testing.T) {
	gdb := newTestEnginePGMemoryGraph(t, "default", []assembler.Node{
		{Labels: nil, URI: "device:LEAF", Props: map[string]any{"name": "LEAF"}},
	}, nil)
	e := NewImpactEngine(gdb)

	resDefault, err := e.AnalyzeWithDB(context.Background(), "", "device:LEAF", 0)
	if err != nil {
		t.Fatalf("AnalyzeWithDB(depth=0) error = %v", err)
	}
	if resDefault.MaxDepth != 3 {
		t.Errorf("MaxDepth = %d, want 3", resDefault.MaxDepth)
	}
	if resDefault.SourceLabel != "Node" {
		t.Errorf("empty label fallback = %q, want Node", resDefault.SourceLabel)
	}
	if resDefault.BlastRadiusLevel != "LOW" || resDefault.RiskScore != 0 {
		t.Errorf("leaf risk = (%s, %d), want (LOW, 0)", resDefault.BlastRadiusLevel, resDefault.RiskScore)
	}
	if len(resDefault.SuggestedActions) != 1 {
		t.Errorf("expected 1 default suggested action, got %d", len(resDefault.SuggestedActions))
	}

	resCapped, err := e.AnalyzeWithDB(context.Background(), "default", "device:LEAF", 10)
	if err != nil {
		t.Fatalf("AnalyzeWithDB(depth=10) error = %v", err)
	}
	if resCapped.MaxDepth != 5 {
		t.Errorf("MaxDepth = %d, want 5", resCapped.MaxDepth)
	}
}

func buildLargeImpactGraph(t testing.TB, nodeCount int) graph.GraphDB {
	t.Helper()
	// 构造 1000 节点规模网络拓扑：200 Device + 400 Interface + 250 Link + 80 Tunnel + 40 VPN + 30 Network_Slice
	devCount := nodeCount / 5                                                            // 200
	ifaceCount := (nodeCount * 2) / 5                                                    // 400
	linkCount := nodeCount / 4                                                           // 250
	tunnelCount := (nodeCount * 2) / 25                                                  // 80
	vpnCount := nodeCount / 25                                                           // 40
	sliceCount := nodeCount - devCount - ifaceCount - linkCount - tunnelCount - vpnCount // 30

	nodes := make([]assembler.Node, 0, nodeCount)
	rels := make([]assembler.Relation, 0, nodeCount*2)

	for i := 0; i < devCount; i++ {
		id := fmt.Sprintf("D%03d", i)
		nodes = append(nodes, assembler.Node{
			Labels: []string{"Resource", "Device"},
			URI:    "device:" + id,
			Props:  map[string]any{"serial_number": id, "hostname": id},
		})
	}
	for i := 0; i < ifaceCount; i++ {
		devID := fmt.Sprintf("D%03d", i%devCount)
		ifURI := fmt.Sprintf("iface:%s_GE%d", devID, i/devCount)
		nodes = append(nodes, assembler.Node{
			Labels: []string{"Interface"},
			URI:    ifURI,
			Props:  map[string]any{"device_serial": devID},
		})
		rels = append(rels, assembler.Relation{Type: "HAS_INTERFACE", From: "device:" + devID, To: ifURI})
	}
	for i := 0; i < linkCount; i++ {
		a := i % devCount
		b := (i + 1 + i/devCount) % devCount
		if a == b {
			b = (b + 1) % devCount
		}
		srcID := fmt.Sprintf("D%03d", a)
		dstID := fmt.Sprintf("D%03d", b)
		lURI := fmt.Sprintf("link:L%04d", i)
		nodes = append(nodes, assembler.Node{
			Labels: []string{"Link"},
			URI:    lURI,
			Props:  map[string]any{"source_node": srcID, "dest_node": dstID},
		})
		rels = append(rels, assembler.Relation{Type: "CONNECTS_TO", From: "device:" + srcID, To: "device:" + dstID})
	}
	for i := 0; i < vpnCount; i++ {
		vID := fmt.Sprintf("V%03d", i)
		nodes = append(nodes, assembler.Node{
			Labels: []string{"VPN"},
			URI:    "vpn:" + vID,
			Props:  map[string]any{"vpn_id": vID, "name": "VPN-" + vID},
		})
	}
	for i := 0; i < tunnelCount; i++ {
		tURI := fmt.Sprintf("tunnel:T%03d", i)
		srcID := fmt.Sprintf("D%03d", i%devCount)
		dstID := fmt.Sprintf("D%03d", (i+7)%devCount)
		nodes = append(nodes, assembler.Node{
			Labels: []string{"Tunnel"},
			URI:    tURI,
			Props:  map[string]any{"src_device": "device:" + srcID, "dst_device": "device:" + dstID, "path_count": float64(1 + i%2)},
		})
		rels = append(rels, assembler.Relation{Type: "TUNNEL_FOR", From: tURI, To: fmt.Sprintf("vpn:V%03d", i%vpnCount)})
	}
	for i := 0; i < sliceCount; i++ {
		nodes = append(nodes, assembler.Node{
			Labels: []string{"Network_Slice"},
			URI:    fmt.Sprintf("slice:S%03d", i),
			Props:  map[string]any{"vpn_id": fmt.Sprintf("V%03d", i%vpnCount), "path_count": float64(1 + i%2)},
		})
	}

	return newTestEnginePGMemoryGraph(t, "default", nodes, rels)
}

func TestImpactEngine_Analyze_Performance1000Nodes(t *testing.T) {
	gdb := buildLargeImpactGraph(t, 1000)
	e := NewImpactEngine(gdb)

	// 预热一次以排除冷缓存波动
	if _, err := e.AnalyzeWithDB(context.Background(), "default", "device:D000", 3); err != nil {
		t.Fatalf("warmup AnalyzeWithDB() error = %v", err)
	}

	// 取 3 次测量中位值，消除并发编译/GC 偶发调度抖动
	const samples = 3
	durations := make([]time.Duration, 0, samples)
	var res *ImpactResult
	for i := 0; i < samples; i++ {
		start := time.Now()
		var err error
		res, err = e.AnalyzeWithDB(context.Background(), "default", "device:D000", 3)
		durations = append(durations, time.Since(start))
		if err != nil {
			t.Fatalf("AnalyzeWithDB() error = %v", err)
		}
	}
	if len(res.AffectedNodes) == 0 {
		t.Fatal("expected non-empty AffectedNodes for 1000-node graph")
	}

	slices.Sort(durations)
	median := durations[samples/2]
	t.Logf("AnalyzeWithDB(1000 nodes) median=%v samples=%v affected_nodes=%d (race=%v)", median, durations, len(res.AffectedNodes), raceDetectorEnabled)
	if !raceDetectorEnabled && median >= 10*time.Millisecond {
		t.Errorf("AnalyzeWithDB(1000 nodes) median=%v, want < 10ms", median)
	}
}

func BenchmarkImpactEngine_Analyze1000Nodes(b *testing.B) {
	gdb := buildLargeImpactGraph(b, 1000)
	e := NewImpactEngine(gdb)
	ctx := context.Background()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := e.AnalyzeWithDB(ctx, "default", "device:D000", 3); err != nil {
			b.Fatalf("AnalyzeWithDB() error = %v", err)
		}
	}
}

// ---------------------------------------------------------------------------
// RCAEngine
// ---------------------------------------------------------------------------

func TestRCAEngine_New(t *testing.T) {
	e := NewRCAEngine()
	if e == nil {
		t.Fatal("NewRCAEngine() returned nil")
	}
}

func TestRCAEngine_Analyze_ReturnsNotImplemented(t *testing.T) {
	e := NewRCAEngine()
	result, err := e.Analyze(context.Background(), []Alarm{
		{SourceURI: "device:A", Type: "link_down", Severity: "critical", Message: "link down"},
	})
	if !errors.Is(err, ErrNotImplemented) {
		t.Errorf("Analyze() error = %v, want ErrNotImplemented", err)
	}
	if result != nil {
		t.Errorf("Analyze() result = %v, want nil", result)
	}
}

func TestRCAEngine_Analyze_EmptyAlarms(t *testing.T) {
	e := NewRCAEngine()
	result, err := e.Analyze(context.Background(), nil)
	if !errors.Is(err, ErrNotImplemented) {
		t.Errorf("Analyze() error = %v, want ErrNotImplemented", err)
	}
	if result != nil {
		t.Errorf("Analyze() result = %v, want nil", result)
	}
}

// ---------------------------------------------------------------------------
// SimulationEngine
// ---------------------------------------------------------------------------

func TestSimulationEngine_New(t *testing.T) {
	e := NewSimulationEngine()
	if e == nil {
		t.Fatal("NewSimulationEngine() returned nil")
	}
}

func TestSimulationEngine_Simulate_ReturnsNotImplemented(t *testing.T) {
	e := NewSimulationEngine()
	result, err := e.Simulate(context.Background(), OperationPlan{
		TargetURI: "device:A",
		Action:    "disable",
		Params:    map[string]string{"force": "true"},
	})
	if !errors.Is(err, ErrNotImplemented) {
		t.Errorf("Simulate() error = %v, want ErrNotImplemented", err)
	}
	if result != nil {
		t.Errorf("Simulate() result = %v, want nil", result)
	}
}

func TestSimulationEngine_Simulate_EmptyPlan(t *testing.T) {
	e := NewSimulationEngine()
	result, err := e.Simulate(context.Background(), OperationPlan{})
	if !errors.Is(err, ErrNotImplemented) {
		t.Errorf("Simulate() error = %v, want ErrNotImplemented", err)
	}
	if result != nil {
		t.Errorf("Simulate() result = %v, want nil", result)
	}
}

// ---------------------------------------------------------------------------
// ErrNotImplemented sentinel
// ---------------------------------------------------------------------------

func TestErrNotImplemented(t *testing.T) {
	if ErrNotImplemented.Error() != "engine: not implemented" {
		t.Errorf("ErrNotImplemented.Error() = %q", ErrNotImplemented.Error())
	}
}

// ---------------------------------------------------------------------------
// Struct field coverage
// ---------------------------------------------------------------------------

func TestStructFieldCoverage(t *testing.T) {
	ir := ImpactResult{
		SourceNode:    "device:A",
		AffectedNodes: []AffectedNode{{URI: "device:B", Label: "Device", Distance: 1}},
		AffectedRels:  []AffectedRel{{Type: "CONNECTS_TO", From: "device:A", To: "device:B"}},
		MaxDepth:      2,
	}
	if ir.SourceNode != "device:A" || ir.MaxDepth != 2 {
		t.Error("ImpactResult fields incorrect")
	}
	if len(ir.AffectedNodes) != 1 || ir.AffectedNodes[0].Distance != 1 {
		t.Error("AffectedNodes incorrect")
	}
	if len(ir.AffectedRels) != 1 || ir.AffectedRels[0].Type != "CONNECTS_TO" {
		t.Error("AffectedRels incorrect")
	}

	rr := RCAResult{
		RootCause:     "device:A",
		Confidence:    0.95,
		RelatedAlarms: []string{"alarm-1"},
	}
	if rr.RootCause != "device:A" || rr.Confidence != 0.95 {
		t.Error("RCAResult fields incorrect")
	}

	a := Alarm{SourceURI: "device:A", Type: "down", Severity: "critical", Message: "down"}
	if a.SourceURI != "device:A" {
		t.Error("Alarm fields incorrect")
	}

	sr := SimulationResult{
		ImpactedNodes:  []string{"device:B"},
		RiskScore:      0.8,
		Recommendation: "do not proceed",
	}
	if sr.RiskScore != 0.8 {
		t.Error("SimulationResult fields incorrect")
	}

	op := OperationPlan{
		TargetURI: "device:A",
		Action:    "disable",
		Params:    map[string]string{"force": "true"},
	}
	if op.Action != "disable" {
		t.Error("OperationPlan fields incorrect")
	}
}

func TestRealNeo4j_BlastRadius(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	client, err := graph.NewNeo4jClient(config.Neo4JConfig{
		URI:       "bolt://localhost:7687",
		User:      "neo4j",
		Password:  "dms123!!",
		DefaultDB: "neo4j",
	})
	if err != nil {
		t.Skip("local neo4j not available")
	}
	defer client.Close()
	if err := client.Ping(context.Background()); err != nil {
		t.Skip("local neo4j not reachable")
	}

	engine := NewImpactEngine(client)
	res, err := engine.AnalyzeWithDB(context.Background(), "default", "device:NJ-SCT-R01", 3)
	if err != nil {
		t.Logf("AnalyzeWithDB error (snapshot might not be restored to default): %v", err)
		return
	}
	t.Logf("=== 真实 Neo4j 爆炸半径分析结果 ===")
	t.Logf("Source: %s, Label: %s", res.SourceNode, res.SourceLabel)
	t.Logf("RiskLevel: %s, RiskScore: %d", res.BlastRadiusLevel, res.RiskScore)
	t.Logf("波及设备数: %d, 波及链路数: %d, 波及接口数: %d", len(res.PhysicalImpact.Devices), len(res.PhysicalImpact.Links), len(res.PhysicalImpact.Interfaces))
	t.Logf("受影响 Tunnel: %d, 受影响 VPN: %d", len(res.ServiceImpact.AffectedTunnels), len(res.ServiceImpact.AffectedVPNs))
	t.Logf("中断切片: %d, 降级切片: %d", len(res.ServiceImpact.InterruptedSlices), len(res.ServiceImpact.DegradedSlices))
	t.Logf("SPOF 风险点数: %d", len(res.SPOFRisks))
	for _, spof := range res.SPOFRisks {
		t.Logf("  * SPOF: %s", spof)
	}
	t.Logf("处置建议: %v", res.SuggestedActions)
}
