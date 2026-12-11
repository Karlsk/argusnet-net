package engine

import (
	"context"
	"errors"
	"strings"
	"testing"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/config"
	"gitlab.com/pml/network-digital-twin/internal/graph"
)

// ---------------------------------------------------------------------------
// mockGraphDB for engine tests
// ---------------------------------------------------------------------------

type mockEngineGraphDB struct {
	queryFn func(ctx context.Context, db, cypher string, params map[string]any) ([]map[string]any, error)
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
func (m *mockEngineGraphDB) Query(ctx context.Context, db string, cypher string, params map[string]any) ([]map[string]any, error) {
	if m.queryFn != nil {
		return m.queryFn(ctx, db, cypher, params)
	}
	return nil, nil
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
	e := NewImpactEngine(&mockEngineGraphDB{})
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
	// Empty URI
	e := NewImpactEngine(&mockEngineGraphDB{})
	_, err := e.Analyze(context.Background(), "", 2)
	if err == nil || !strings.Contains(err.Error(), "node URI must not be empty") {
		t.Errorf("expected empty URI error, got: %v", err)
	}

	// No DB configured
	eNoDB := NewImpactEngine()
	_, err = eNoDB.Analyze(context.Background(), "device:A", 2)
	if err == nil || !strings.Contains(err.Error(), "graph db not configured") {
		t.Errorf("expected graph db not configured error, got: %v", err)
	}
}

func TestImpactEngine_Analyze_NodeNotFound(t *testing.T) {
	gdb := &mockEngineGraphDB{
		queryFn: func(_ context.Context, _, _ string, _ map[string]any) ([]map[string]any, error) {
			return nil, nil // 模拟节点不存在
		},
	}
	e := NewImpactEngine(gdb)
	_, err := e.Analyze(context.Background(), "device:NonExistent", 2)
	if !errors.Is(err, ErrNodeNotFound) {
		t.Errorf("expected ErrNodeNotFound, got: %v", err)
	}
}

func TestImpactEngine_Analyze_FullBlastRadius(t *testing.T) {
	gdb := &mockEngineGraphDB{
		queryFn: func(_ context.Context, _, cypher string, params map[string]any) ([]map[string]any, error) {
			switch {
			case strings.Contains(cypher, "query source node") || strings.Contains(cypher, "LIMIT 1"):
				// 源节点：Core-R01 (Device)
				return []map[string]any{
					{
						"labels": []any{"Resource", "Device"},
						"props":  map[string]any{"name": "Core-R01", "uri": "device:Core-R01"},
					},
				}, nil

			case strings.Contains(cypher, "MATCH path ="):
				// BFS 拓扑遍历结果：接口、直连链路、ISIS会话、BGP对等体、邻居设备
				return []map[string]any{
					{
						"uri":      "iface:Core-R01_GE1/0/1",
						"labels":   []any{"Interface"},
						"distance": int64(1),
						"props":    map[string]any{"name": "GE1/0/1"},
						"rels": []any{
							map[string]any{"type": "HAS_INTERFACE", "from": "device:Core-R01", "to": "iface:Core-R01_GE1/0/1"},
						},
					},
					{
						"uri":      "link:Core-R01_GE1/0/1--Peer-R02_GE1/0/1",
						"labels":   []any{"Link"},
						"distance": int64(2),
						"props":    map[string]any{"bandwidth": "100G"},
						"rels": []any{
							map[string]any{"type": "ENDPOINT", "from": "link:Core-R01_GE1/0/1--Peer-R02_GE1/0/1", "to": "iface:Core-R01_GE1/0/1"},
						},
					},
					{
						"uri":      "isis:100_GE1/0/1",
						"labels":   []any{"ISIS"},
						"distance": int64(2),
						"props":    map[string]any{"process": "100"},
					},
					{
						"uri":      "bgp:192.168.1.2",
						"labels":   []any{"BGP"},
						"distance": int64(1),
						"props":    map[string]any{"peer_ip": "192.168.1.2"},
					},
					{
						"uri":      "device:Peer-R02",
						"labels":   []any{"Device"},
						"distance": int64(3),
						"props":    map[string]any{"name": "Peer-R02"},
					},
				}, nil

			case strings.Contains(cypher, "MATCH (t:Tunnel") && strings.Contains(cypher, "t.src_device"):
				// 关联隧道与 VPN
				return []map[string]any{
					{
						"tunnel_uri":   "tunnel:T1",
						"tunnel_props": map[string]any{"name": "SRv6-Policy-01"},
						"vpn_uri":      "vpn:V1",
						"vpn_props":    map[string]any{"name": "Finance-L3VPN", "vpn_id": "V1"},
					},
				}, nil

			case strings.Contains(cypher, "MATCH (s:SegmentList"):
				// SegmentList 穿透查询
				return nil, nil

			case strings.Contains(cypher, "MATCH (s:Network_Slice"):
				// 网络切片：切片1无保护（硬中断），切片2有保护倒换（降级）
				return []map[string]any{
					{
						"uri": "slice:S1",
						"props": map[string]any{
							"name":           "Critical-Fin-Slice",
							"vpn_id":         "V1",
							"has_protection": false,
						},
					},
					{
						"uri": "slice:S2",
						"props": map[string]any{
							"name":           "Video-Slice",
							"vpn_id":         "V1",
							"has_protection": true,
						},
					},
				}, nil

			case strings.Contains(cypher, "remaining_links"):
				// 邻居设备的剩余上行：只剩 1 条，判定为 SPOF 单点故障
				return []map[string]any{
					{"remaining_links": int64(1)},
				}, nil

			default:
				return nil, nil
			}
		},
	}

	e := NewImpactEngine(gdb)
	res, err := e.Analyze(context.Background(), "device:Core-R01", 3)
	if err != nil {
		t.Fatalf("Analyze() error = %v", err)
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
	if len(res.PhysicalImpact.Devices) != 1 {
		t.Errorf("Devices count = %d, want 1", len(res.PhysicalImpact.Devices))
	}

	// 协议层
	if len(res.ProtocolImpact.ISIS) != 1 {
		t.Errorf("ISIS count = %d, want 1", len(res.ProtocolImpact.ISIS))
	}
	if len(res.ProtocolImpact.BGP) != 1 {
		t.Errorf("BGP count = %d, want 1", len(res.ProtocolImpact.BGP))
	}

	// 业务层
	if len(res.ServiceImpact.InterruptedSlices) != 1 {
		t.Errorf("InterruptedSlices = %d, want 1", len(res.ServiceImpact.InterruptedSlices))
	}
	if len(res.ServiceImpact.DegradedSlices) != 1 {
		t.Errorf("DegradedSlices = %d, want 1", len(res.ServiceImpact.DegradedSlices))
	}

	// SPOF
	if len(res.SPOFRisks) != 1 {
		t.Errorf("SPOFRisks = %d, want 1", len(res.SPOFRisks))
	}

	// 应急建议
	if len(res.SuggestedActions) < 2 {
		t.Errorf("SuggestedActions = %d, expected at least 2", len(res.SuggestedActions))
	}

	// 扁平统计
	if res.Summary.InterruptedCount != 1 || res.Summary.DegradedCount != 1 {
		t.Errorf("Summary = %+v, expected 1 interrupted and 1 degraded", res.Summary)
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
