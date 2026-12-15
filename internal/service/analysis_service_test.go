// Package service 实现业务编排层
package service

import (
	"context"
	"errors"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"gitlab.com/pml/network-digital-twin/internal/alert"
	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/engine"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/snapshot"
)

// newTestPGMemoryGraph 创建一个无 PG 连接池的内存模式 PGMemoryGraph 并预填初始数据。
func newTestPGMemoryGraph(t *testing.T, db string, nodes []assembler.Node, rels []assembler.Relation) graph.GraphDB {
	t.Helper()
	g, err := graph.NewPGMemoryGraph(context.Background(), nil, 0)
	if err != nil {
		t.Fatalf("NewPGMemoryGraph() error = %v", err)
	}
	if len(nodes) > 0 || len(rels) > 0 {
		if err := g.BulkCreate(context.Background(), db, nodes, rels); err != nil {
			t.Fatalf("PGMemoryGraph.BulkCreate(%q) error = %v", db, err)
		}
	}
	return g
}

// ---------------------------------------------------------------------------
// TC-AS01: NewAnalysisService 构造验证
// ---------------------------------------------------------------------------

func TestNewAnalysisService(t *testing.T) {
	gdb := newTestPGMemoryGraph(t, "default", nil, nil)
	lock := snapshot.NewGraphLock()

	svc := NewAnalysisService(gdb, lock)
	if svc == nil {
		t.Fatal("NewAnalysisService() returned nil")
	}
}

// ---------------------------------------------------------------------------
// TC-AS02: QueryTopology 默认参数（空 label -> "Device"，limit <= 0 -> 100）
// ---------------------------------------------------------------------------

func TestAnalysisService_QueryTopology_DefaultParams(t *testing.T) {
	gdb := newTestPGMemoryGraph(t, "default", []assembler.Node{
		{Labels: []string{"Resource", "Device"}, URI: "device:SN001", Props: map[string]any{"hostname": "router-01"}},
		{Labels: []string{"Interface"}, URI: "iface:SN001_GE1", Props: map[string]any{"if_name": "GE1/0/1"}},
	}, nil)
	lock := snapshot.NewGraphLock()
	svc := NewAnalysisService(gdb, lock)

	// 空 label + limit=0 应默认查询 Device 且 limit=100
	result, err := svc.QueryTopology(context.Background(), "", 0)
	if err != nil {
		t.Fatalf("QueryTopology() error = %v", err)
	}

	if result.Count != 1 {
		t.Fatalf("Count = %d, want 1", result.Count)
	}
	if len(result.Nodes) != 1 {
		t.Fatalf("len(Nodes) = %d, want 1", len(result.Nodes))
	}
	if got := result.Nodes[0]["uri"]; got != "device:SN001" {
		t.Errorf("node[uri] = %v, want device:SN001", got)
	}
	if got := result.Nodes[0]["hostname"]; got != "router-01" {
		t.Errorf("node[hostname] = %v, want router-01", got)
	}
	wantLabels := []string{"Resource", "Device"}
	if got, ok := result.Nodes[0]["_labels"].([]string); !ok || !reflect.DeepEqual(got, wantLabels) {
		t.Errorf("node[_labels] = %#v, want %#v", result.Nodes[0]["_labels"], wantLabels)
	}
}

// ---------------------------------------------------------------------------
// TC-AS03: QueryTopology 指定 label + limit
// ---------------------------------------------------------------------------

func TestAnalysisService_QueryTopology_CustomParams(t *testing.T) {
	gdb := newTestPGMemoryGraph(t, "default", []assembler.Node{
		{Labels: []string{"Device"}, URI: "device:SN001", Props: map[string]any{"hostname": "router-01"}},
		{Labels: []string{"Interface"}, URI: "iface:SN001_GE1", Props: map[string]any{"if_name": "GE1/0/1"}},
		{Labels: []string{"Interface"}, URI: "iface:SN001_GE2", Props: map[string]any{"if_name": "GE1/0/2"}},
	}, nil)
	lock := snapshot.NewGraphLock()
	svc := NewAnalysisService(gdb, lock)

	result, err := svc.QueryTopology(context.Background(), "Interface", 50)
	if err != nil {
		t.Fatalf("QueryTopology() error = %v", err)
	}

	if result.Count != 2 {
		t.Fatalf("Count = %d, want 2", result.Count)
	}
	if len(result.Nodes) != 2 {
		t.Fatalf("len(Nodes) = %d, want 2", len(result.Nodes))
	}
	if result.Nodes[0]["uri"] != "iface:SN001_GE1" || result.Nodes[1]["uri"] != "iface:SN001_GE2" {
		t.Errorf("unexpected ordered URIs: %v, %v", result.Nodes[0]["uri"], result.Nodes[1]["uri"])
	}
}

// ---------------------------------------------------------------------------
// TC-AS04: QueryTopology GraphDB 返回错误（ListNodes / GetNeighbors）
// ---------------------------------------------------------------------------

func TestAnalysisService_QueryTopology_Error(t *testing.T) {
	t.Run("ListNodes_error", func(t *testing.T) {
		wantErr := errors.New("pg memory unavailable")
		gdb := &mockGraphDB{listNodesErr: wantErr}
		svc := NewAnalysisService(gdb, snapshot.NewGraphLock())

		_, err := svc.QueryTopology(context.Background(), "Device", 100)
		if err == nil {
			t.Fatal("QueryTopology() should return error when ListNodes fails")
		}
		if !strings.Contains(err.Error(), "query topology") {
			t.Errorf("error should contain 'query topology', got: %v", err)
		}
		if !errors.Is(err, wantErr) {
			t.Errorf("error should wrap original, got: %v", err)
		}
	})

	t.Run("GetNeighbors_error", func(t *testing.T) {
		wantErr := errors.New("neighbors lookup failed")
		gdb := &mockGraphDB{
			listNodesResult: []assembler.Node{
				{Labels: []string{"Device"}, URI: "device:R1", Props: map[string]any{"hostname": "R1"}},
			},
			getNeighborsErr: wantErr,
		}
		svc := NewAnalysisService(gdb, snapshot.NewGraphLock())

		_, err := svc.QueryTopology(context.Background(), "Device", 10)
		if err == nil {
			t.Fatal("QueryTopology() should return error when GetNeighbors fails")
		}
		if !errors.Is(err, wantErr) {
			t.Errorf("error should wrap original, got: %v", err)
		}
	})
}

// ---------------------------------------------------------------------------
// TC-AS05: QueryTopologyPaged 节点级精准分页、URI 排序、出边属性注入与浅拷贝隔离
// ---------------------------------------------------------------------------

func TestAnalysisService_QueryTopologyPaged_NodeLevelPagination(t *testing.T) {
	// 故意乱序插入 4 个 Device，验证按 URI 升序分页 (offset=1, limit=2 -> R2, R3)
	gdb := newTestPGMemoryGraph(t, "default", []assembler.Node{
		{Labels: []string{"Resource", "Device"}, URI: "device:R4", Props: map[string]any{"hostname": "R4"}},
		{Labels: []string{"Resource", "Device"}, URI: "device:R2", Props: map[string]any{"hostname": "R2"}},
		{Labels: []string{"Device"}, URI: "device:R1", Props: map[string]any{"hostname": "R1"}},
		{Labels: []string{"Device"}, URI: "device:R3", Props: nil}, // 验证 nil Props 安全处理
		{Labels: []string{"Interface"}, URI: "iface:R2_1", Props: map[string]any{"name": "GE1/0/1"}},
		{Labels: []string{"Interface"}, URI: "iface:R2_2", Props: map[string]any{"name": "GE1/0/2"}},
		{Labels: []string{"Interface"}, URI: "iface:R3_1", Props: map[string]any{"name": "GE1/0/1"}},
		{Labels: []string{"Site"}, URI: "site:BJ", Props: map[string]any{"name": "Beijing"}},
	}, []assembler.Relation{
		// R2 多目标出边 (HAS_INTERFACE) -> 应为 []string
		{Type: "HAS_INTERFACE", From: "device:R2", To: "iface:R2_1"},
		{Type: "HAS_INTERFACE", From: "device:R2", To: "iface:R2_2"},
		// R2 单目标出边 (LOCATED_IN) -> 应为 string
		{Type: "LOCATED_IN", From: "device:R2", To: "site:BJ"},
		// 入向边 (site:BJ -> device:R2) -> 不应被注入为 R2 的出向关系属性
		{Type: "CONTAINS", From: "site:BJ", To: "device:R2"},
		// R3 单目标出边 -> 应为 string
		{Type: "HAS_INTERFACE", From: "device:R3", To: "iface:R3_1"},
	})
	lock := snapshot.NewGraphLock()
	svc := NewAnalysisService(gdb, lock)

	// offset=1, limit=2 应精确返回 device:R2 与 device:R3
	result, err := svc.QueryTopologyPaged(context.Background(), "default", "Device", 2, 1)
	if err != nil {
		t.Fatalf("QueryTopologyPaged() error = %v", err)
	}

	if result.Count != 2 {
		t.Fatalf("Count = %d, want 2", result.Count)
	}
	if len(result.Nodes) != 2 {
		t.Fatalf("len(Nodes) = %d, want 2", len(result.Nodes))
	}

	r2 := result.Nodes[0]
	if r2["uri"] != "device:R2" {
		t.Fatalf("Nodes[0][uri] = %v, want device:R2", r2["uri"])
	}
	if !reflect.DeepEqual(r2["_labels"], []string{"Resource", "Device"}) {
		t.Errorf("R2[_labels] = %#v, want []string{Resource, Device}", r2["_labels"])
	}
	if r2["LOCATED_IN"] != "site:BJ" {
		t.Errorf("R2[LOCATED_IN] = %#v, want string 'site:BJ'", r2["LOCATED_IN"])
	}
	if _, hasIncoming := r2["CONTAINS"]; hasIncoming {
		t.Errorf("R2 should not include incoming CONTAINS edge, got: %#v", r2["CONTAINS"])
	}
	r2Ifaces, ok := r2["HAS_INTERFACE"].([]string)
	if !ok {
		t.Fatalf("R2[HAS_INTERFACE] type = %T, want []string", r2["HAS_INTERFACE"])
	}
	sort.Strings(r2Ifaces)
	wantIfaces := []string{"iface:R2_1", "iface:R2_2"}
	if !reflect.DeepEqual(r2Ifaces, wantIfaces) {
		t.Errorf("R2[HAS_INTERFACE] = %v, want %v", r2Ifaces, wantIfaces)
	}

	r3 := result.Nodes[1]
	if r3["uri"] != "device:R3" {
		t.Fatalf("Nodes[1][uri] = %v, want device:R3", r3["uri"])
	}
	if !reflect.DeepEqual(r3["_labels"], []string{"Device"}) {
		t.Errorf("R3[_labels] = %#v, want []string{Device}", r3["_labels"])
	}
	if r3["HAS_INTERFACE"] != "iface:R3_1" {
		t.Errorf("R3[HAS_INTERFACE] = %#v, want string 'iface:R3_1'", r3["HAS_INTERFACE"])
	}

	// 验证浅拷贝保护：外部修改返回的 map 不应污染 PGMemoryGraph 内部属性
	r2["hostname"] = "MUTATED"
	stored, err := gdb.GetNodeByURI(context.Background(), "default", "device:R2")
	if err != nil {
		t.Fatalf("GetNodeByURI() error = %v", err)
	}
	if stored.Props["hostname"] != "R2" {
		t.Errorf("PGMemoryGraph internal Props polluted: hostname = %v, want R2", stored.Props["hostname"])
	}
}

// ---------------------------------------------------------------------------
// TC-AS06: QueryTopologyPaged 负 offset 归一化、重复出边去重与多逻辑 DB 隔离
// ---------------------------------------------------------------------------

func TestAnalysisService_QueryTopologyPaged_NegativeOffsetAndSnapshot(t *testing.T) {
	gdb := newTestPGMemoryGraph(t, "default", []assembler.Node{
		{Labels: []string{"Device"}, URI: "device:DefaultOnly", Props: map[string]any{"hostname": "D1"}},
	}, nil)
	if err := gdb.BulkCreate(context.Background(), "snap-v1", []assembler.Node{
		{Labels: []string{"Device"}, URI: "device:SnapA", Props: map[string]any{"hostname": "SnapA"}},
		{Labels: []string{"Device"}, URI: "device:SnapB", Props: map[string]any{"hostname": "SnapB"}},
	}, nil); err != nil {
		t.Fatalf("BulkCreate snap-v1 error = %v", err)
	}

	svc := NewAnalysisService(gdb, snapshot.NewGraphLock())
	result, err := svc.QueryTopologyPaged(context.Background(), "snap-v1", "Device", 10, -5)
	if err != nil {
		t.Fatalf("QueryTopologyPaged() error = %v", err)
	}
	if result.Count != 2 {
		t.Fatalf("Count = %d, want 2", result.Count)
	}
	if result.Nodes[0]["uri"] != "device:SnapA" || result.Nodes[1]["uri"] != "device:SnapB" {
		t.Errorf("unexpected snap-v1 nodes: %v, %v", result.Nodes[0]["uri"], result.Nodes[1]["uri"])
	}

	// 重复出边去重验证（通过 mockGraphDB 注入重复 NeighborEdge）
	mockGDB := &mockGraphDB{
		listNodesResult: []assembler.Node{
			{Labels: []string{"Device"}, URI: "device:Dup", Props: map[string]any{"hostname": "Dup"}},
		},
		getNeighborsResult: []graph.NeighborEdge{
			{Direction: graph.DirectionOut, RelType: "HAS_INTERFACE", Peer: assembler.Node{URI: "iface:1"}},
			{Direction: graph.DirectionOut, RelType: "HAS_INTERFACE", Peer: assembler.Node{URI: "iface:1"}},
		},
	}
	svcDup := NewAnalysisService(mockGDB, snapshot.NewGraphLock())
	dupRes, err := svcDup.QueryTopologyPaged(context.Background(), "default", "Device", 10, 0)
	if err != nil {
		t.Fatalf("QueryTopologyPaged dup error = %v", err)
	}
	if got := dupRes.Nodes[0]["HAS_INTERFACE"]; got != "iface:1" {
		t.Errorf("deduplicated single target should be string 'iface:1', got %#v", got)
	}
}

// ---------------------------------------------------------------------------
// TC-AS07: QueryTopology Label 注入防范校验
// ---------------------------------------------------------------------------

func TestAnalysisService_QueryTopology_InvalidLabel(t *testing.T) {
	gdb := newTestPGMemoryGraph(t, "default", nil, nil)
	lock := snapshot.NewGraphLock()
	svc := NewAnalysisService(gdb, lock)

	invalidLabels := []string{
		"Device; DETACH DELETE n",
		"Device) MATCH (m",
		"Dev-ice",
		"Device#",
	}

	for _, label := range invalidLabels {
		_, err := svc.QueryTopology(context.Background(), label, 100)
		if err == nil {
			t.Errorf("QueryTopology with malicious label %q should fail, but got nil", label)
		}
	}
}

// ---------------------------------------------------------------------------
// TC-AS08: EvaluateBlastRadius 爆炸半径评估编排（基于 PGMemoryGraph）
// ---------------------------------------------------------------------------

func TestAnalysisService_EvaluateBlastRadius(t *testing.T) {
	gdb := newTestPGMemoryGraph(t, "default", []assembler.Node{
		{Labels: []string{"Resource", "Device"}, URI: "device:core-01", Props: map[string]any{"name": "core-01", "role": "core"}},
		{Labels: []string{"Interface"}, URI: "iface:core-01_GE1", Props: map[string]any{"device_serial": "core-01"}},
	}, []assembler.Relation{
		{Type: "HAS_INTERFACE", From: "device:core-01", To: "iface:core-01_GE1"},
	})
	lock := snapshot.NewGraphLock()
	svc := NewAnalysisService(gdb, lock)

	// 1. 空 nodeURI 返回错误
	_, err := svc.EvaluateBlastRadius(context.Background(), "default", "", 3)
	if err == nil {
		t.Fatal("EvaluateBlastRadius with empty URI should fail")
	}

	// 2. 正常调用
	res, err := svc.EvaluateBlastRadius(context.Background(), "", "device:core-01", 2)
	if err != nil {
		t.Fatalf("EvaluateBlastRadius failed: %v", err)
	}
	if res.SourceNode != "device:core-01" {
		t.Errorf("expected source node 'device:core-01', got %q", res.SourceNode)
	}
	if res.SourceLabel != "Device" {
		t.Errorf("expected source label 'Device', got %q", res.SourceLabel)
	}
	if len(res.PhysicalImpact.Interfaces) != 1 {
		t.Errorf("expected 1 affected interface, got %d", len(res.PhysicalImpact.Interfaces))
	}
}

// ---------------------------------------------------------------------------
// TC-AS09: QueryTopologyWithSnapshot 与 GetTopologyTimeline 编排验证
// ---------------------------------------------------------------------------

type stubAlertTimelineProvider struct {
	incidents []*alert.Incident
}

func (s *stubAlertTimelineProvider) ListIncidents(_ context.Context, _ int, _ string) ([]*alert.Incident, error) {
	return s.incidents, nil
}

func TestAnalysisService_QueryTopologyWithSnapshotAndTimeline(t *testing.T) {
	gdb := newTestPGMemoryGraph(t, "snap-01", []assembler.Node{
		{Labels: []string{"Device"}, URI: "device:S1", Props: map[string]any{"hostname": "S1"}},
	}, nil)
	lock := snapshot.NewGraphLock()
	now := time.Now().UTC()
	alertProv := &stubAlertTimelineProvider{
		incidents: []*alert.Incident{
			{
				ID:         "inc-1",
				Title:      "Link flap",
				Severity:   alert.SeverityCritical,
				CreatedAt:  now,
				PrimaryURI: "device:S1",
			},
			nil,
		},
	}

	svc := NewAnalysisService(
		gdb,
		lock,
		WithAnalysisAlertService(alertProv),
		WithAnalysisImpactEngine(engine.NewImpactEngine(gdb)),
	)

	topo, err := svc.QueryTopologyWithSnapshot(context.Background(), "snap-01", "Device", 10)
	if err != nil {
		t.Fatalf("QueryTopologyWithSnapshot() error = %v", err)
	}
	if topo.Count != 1 || topo.Nodes[0]["uri"] != "device:S1" {
		t.Fatalf("unexpected snapshot topology: %+v", topo)
	}

	tl, err := svc.GetTopologyTimeline(
		context.Background(),
		now.Add(-time.Hour).Format(time.RFC3339),
		now.Add(time.Hour).Format(time.RFC3339),
		0,
	)
	if err != nil {
		t.Fatalf("GetTopologyTimeline() error = %v", err)
	}
	if len(tl.Events) != 1 || tl.Events[0].ID != "inc-1" || tl.Events[0].RelatedNode != "device:S1" {
		t.Errorf("unexpected timeline events: %+v", tl.Events)
	}
}

// ---------------------------------------------------------------------------
// TC-AS10: Device 拓扑自动左联合入 _ext、FullSync 不覆盖与仓储故障优雅降级
// ---------------------------------------------------------------------------

type failingBastionRepo struct {
	repository.BastionRepository
	batchErr   error
	batchCalls int
}

func (f *failingBastionRepo) BatchGetDeviceExtAttrs(_ context.Context, _ []string) (map[string]*repository.DeviceExtAttr, error) {
	f.batchCalls++
	return nil, f.batchErr
}

func TestAnalysisService_QueryTopologyPaged_DeviceExtMergeAndFullSyncSurvival(t *testing.T) {
	ctx := context.Background()
	gdb := newTestPGMemoryGraph(t, "default", []assembler.Node{
		{Labels: []string{"Device"}, URI: "device:D1", Props: map[string]any{"serial_number": "SN-001", "hostname": "core-01"}},
		{Labels: []string{"Device"}, URI: "device:D2", Props: map[string]any{"hostname": "edge-02"}}, // 无 serial_number -> 回退 NormalizeDeviceUID(uri)
		{Labels: []string{"Interface"}, URI: "iface:D1_GE1", Props: map[string]any{"name": "GE1/0/1"}},
	}, nil)

	bastionRepo := repository.NewMemBastionRepository()
	cred := &repository.SSHCredential{CredName: "ro", SSHPort: 22, Username: "ro", AuthType: "PASSWORD", EncryptedSecret: "enc", PrivilegeLevel: "READ_ONLY"}
	if err := bastionRepo.CreateCredential(ctx, cred); err != nil {
		t.Fatalf("CreateCredential() error = %v", err)
	}
	credID := cred.ID
	if err := bastionRepo.UpsertDeviceExtAttr(ctx, &repository.DeviceExtAttr{
		DeviceUID:       "device:SN-001",
		SSHCredentialID: &credID,
		SiteLocation:    "Nanjing-DC1",
		OwnerTeam:       "backbone",
		CustomTags:      map[string]any{"rack": "R01"},
	}); err != nil {
		t.Fatalf("UpsertDeviceExtAttr(SN-001) error = %v", err)
	}
	if err := bastionRepo.UpsertDeviceExtAttr(ctx, &repository.DeviceExtAttr{
		DeviceUID:    "D2",
		SiteLocation: "Shanghai-DC2",
		OwnerTeam:    "edge",
	}); err != nil {
		t.Fatalf("UpsertDeviceExtAttr(D2) error = %v", err)
	}

	// 模拟控制器 FullSync：清空图库并全量重写节点（不含人工扩展属性）
	if err := gdb.ClearDB(ctx, "default"); err != nil {
		t.Fatalf("ClearDB() error = %v", err)
	}
	if err := gdb.BulkCreate(ctx, "default", []assembler.Node{
		{Labels: []string{"Device"}, URI: "device:D1", Props: map[string]any{"serial_number": "SN-001", "hostname": "core-01-resynced"}},
		{Labels: []string{"Device"}, URI: "device:D2", Props: map[string]any{"hostname": "edge-02-resynced"}},
		{Labels: []string{"Interface"}, URI: "iface:D1_GE1", Props: map[string]any{"name": "GE1/0/1"}},
	}, nil); err != nil {
		t.Fatalf("BulkCreate(resync) error = %v", err)
	}

	svc := NewAnalysisService(gdb, snapshot.NewGraphLock(), WithAnalysisBastionRepo(bastionRepo))

	res, err := svc.QueryTopologyPaged(ctx, "default", "Device", 10, 0)
	if err != nil {
		t.Fatalf("QueryTopologyPaged(Device) error = %v", err)
	}
	if res.Count != 2 {
		t.Fatalf("Count = %d, want 2", res.Count)
	}

	ext1, ok := res.Nodes[0]["_ext"].(*repository.DeviceExtAttr)
	if !ok || ext1 == nil || ext1.SiteLocation != "Nanjing-DC1" || ext1.SSHCredentialID == nil || *ext1.SSHCredentialID != credID {
		t.Fatalf("D1 _ext mismatch after resync: %#v", res.Nodes[0]["_ext"])
	}
	ext2, ok := res.Nodes[1]["_ext"].(*repository.DeviceExtAttr)
	if !ok || ext2 == nil || ext2.SiteLocation != "Shanghai-DC2" {
		t.Fatalf("D2 _ext mismatch after resync: %#v", res.Nodes[1]["_ext"])
	}

	// 非 Device 查询不应调用 BatchGetDeviceExtAttrs
	failRepo := &failingBastionRepo{batchErr: errors.New("pg down")}
	svcFail := NewAnalysisService(gdb, snapshot.NewGraphLock(), WithAnalysisBastionRepo(failRepo))
	ifRes, err := svcFail.QueryTopologyPaged(ctx, "default", "Interface", 10, 0)
	if err != nil || ifRes.Count != 1 {
		t.Fatalf("QueryTopologyPaged(Interface) = (%+v, %v)", ifRes, err)
	}
	if failRepo.batchCalls != 0 {
		t.Errorf("non-Device query should not call BatchGetDeviceExtAttrs, called %d times", failRepo.batchCalls)
	}

	// Device 查询遇仓储故障时应优雅降级，不阻断拓扑结果返回
	devRes, err := svcFail.QueryTopologyPaged(ctx, "default", "Device", 10, 0)
	if err != nil {
		t.Fatalf("QueryTopologyPaged(Device) should degrade gracefully on repo error, got: %v", err)
	}
	if devRes.Count != 2 || failRepo.batchCalls != 1 {
		t.Errorf("degraded Device query = (count=%d, calls=%d), want (2, 1)", devRes.Count, failRepo.batchCalls)
	}
}
