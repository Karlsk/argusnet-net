package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/bastion"
	"gitlab.com/pml/network-digital-twin/internal/config"
	"gitlab.com/pml/network-digital-twin/internal/engine"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/service"
	"gitlab.com/pml/network-digital-twin/internal/snapshot"
	"gitlab.com/pml/network-digital-twin/pkg/crypto"
)

// ---------------------------------------------------------------------------
// Mock 实现
// ---------------------------------------------------------------------------

// mockAnalysisService 实现 analysisService 接口。
type mockAnalysisService struct {
	queryResult *service.TopologyResult
	queryErr    error
	blastResult *engine.ImpactResult
	blastErr    error
}

var _ analysisService = (*mockAnalysisService)(nil)

func (m *mockAnalysisService) QueryTopology(_ context.Context, _ string, _ int) (*service.TopologyResult, error) {
	return m.queryResult, m.queryErr
}

func (m *mockAnalysisService) EvaluateBlastRadius(_ context.Context, _ string, _ string, _ int) (*engine.ImpactResult, error) {
	return m.blastResult, m.blastErr
}

// mockSnapshotService 实现 snapshotService 接口。
type mockSnapshotService struct {
	listResult  []snapshot.SnapshotMeta
	listErr     error
	diffResult  *snapshot.SnapshotDiff
	diffErr     error
	restoreErr  error
	restoreName string // 记录 Restore 调用时的 name 参数
}

var _ snapshotService = (*mockSnapshotService)(nil)

func (m *mockSnapshotService) List(_ context.Context) ([]snapshot.SnapshotMeta, error) {
	return m.listResult, m.listErr
}
func (m *mockSnapshotService) Diff(_ context.Context, _, _ string) (*snapshot.SnapshotDiff, error) {
	return m.diffResult, m.diffErr
}
func (m *mockSnapshotService) Restore(_ context.Context, name string) error {
	m.restoreName = name
	return m.restoreErr
}
func (m *mockSnapshotService) AuditQuery(_ snapshot.AuditFilter) []snapshot.AuditEntry {
	return nil
}
func (m *mockSnapshotService) AuditRecent(_ int) []snapshot.AuditEntry {
	return nil
}

// mockSyncService 实现 syncService 接口。
type mockSyncService struct {
	fullSyncResult *service.SyncResult
	fullSyncErr    error
	fullSyncCalls  int
}

var _ syncService = (*mockSyncService)(nil)

func (m *mockSyncService) FullSync(_ context.Context) (*service.SyncResult, error) {
	m.fullSyncCalls++
	return m.fullSyncResult, m.fullSyncErr
}

// mockDeviceService 实现 deviceService 接口。
type mockDeviceService struct {
	monitorResult any
	monitorErr    error
	deviceResult  any
	deviceErr     error
}

var _ deviceService = (*mockDeviceService)(nil)

func (m *mockDeviceService) QueryMonitor(_ context.Context, _ service.MonitorRequest) (any, error) {
	return m.monitorResult, m.monitorErr
}
func (m *mockDeviceService) QueryDeviceInfo(_ context.Context, _ service.DeviceInfoRequest) (any, error) {
	return m.deviceResult, m.deviceErr
}

// ---------------------------------------------------------------------------
// 测试辅助
// ---------------------------------------------------------------------------

// extractStructuredOutput 将 StructuredContent 通过 JSON round-trip 解码到目标结构体。
func extractStructuredOutput(t *testing.T, raw any, dst any) {
	t.Helper()
	data, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal StructuredContent error = %v", err)
	}
	if err := json.Unmarshal(data, dst); err != nil {
		t.Fatalf("unmarshal StructuredContent error = %v", err)
	}
}

// newTestServer 创建带有 mock 依赖的 MCP Server + ClientSession。
// 返回 ClientSession 和清理函数。
func newTestServer(t *testing.T, h *toolHandlers) *mcpsdk.ClientSession {
	t.Helper()

	ctx := context.Background()
	server := newServer(h)

	ct, st := mcpsdk.NewInMemoryTransports()
	if _, err := server.Connect(ctx, st, nil); err != nil {
		t.Fatalf("server.Connect() error = %v", err)
	}

	client := mcpsdk.NewClient(
		&mcpsdk.Implementation{Name: "test-client", Version: "v1.0.0"},
		nil,
	)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client.Connect() error = %v", err)
	}

	t.Cleanup(func() { cs.Close() })
	return cs
}

// ---------------------------------------------------------------------------
// TC-M01: ListTools — 返回 7 个工具，名称正确
// ---------------------------------------------------------------------------

func TestListTools(t *testing.T) {
	h := &toolHandlers{
		analysisSvc: &mockAnalysisService{},
		snapshotSvc: &mockSnapshotService{},
		syncSvc:     &mockSyncService{},
		deviceSvc:   &mockDeviceService{},
	}
	cs := newTestServer(t, h)

	ctx := context.Background()
	res, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools() error = %v", err)
	}

	if len(res.Tools) != 8 {
		t.Fatalf("ListTools() returned %d tools, want 8", len(res.Tools))
	}

	wantNames := map[string]bool{
		"query_topology":        false,
		"evaluate_blast_radius": false,
		"query_snapshot":        false,
		"sync_data":             false,
		"restore_snapshot":      false,
		"query_monitor":         false,
		"query_device_info":     false,
		"query_topology_live":   false,
	}
	for _, tool := range res.Tools {
		if _, ok := wantNames[tool.Name]; ok {
			wantNames[tool.Name] = true
		} else {
			t.Errorf("unexpected tool name %q", tool.Name)
		}
	}
	for name, found := range wantNames {
		if !found {
			t.Errorf("tool %q not found in ListTools result", name)
		}
	}
}

// ---------------------------------------------------------------------------
// TC-M02: query_topology — mock Query 返回 3 条数据
// ---------------------------------------------------------------------------

func TestQueryTopology(t *testing.T) {
	mockResult := &service.TopologyResult{
		Nodes: []map[string]any{
			{"n": map[string]any{"uri": "device:SN001", "hostname": "router-01"}},
			{"n": map[string]any{"uri": "device:SN002", "hostname": "router-02"}},
			{"n": map[string]any{"uri": "device:SN003", "hostname": "router-03"}},
		},
		Count: 3,
	}
	h := &toolHandlers{
		analysisSvc: &mockAnalysisService{queryResult: mockResult},
		snapshotSvc: &mockSnapshotService{},
		syncSvc:     &mockSyncService{},
		deviceSvc:   &mockDeviceService{},
	}
	cs := newTestServer(t, h)

	ctx := context.Background()
	res, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{
		Name:      "query_topology",
		Arguments: map[string]any{"label": "Device", "limit": 100},
	})
	if err != nil {
		t.Fatalf("CallTool(query_topology) error = %v", err)
	}
	if res.IsError {
		t.Fatalf("CallTool(query_topology) IsError=true, content=%v", res.Content)
	}

	// 解析结构化输出
	var out QueryTopologyOutput
	extractStructuredOutput(t, res.StructuredContent, &out)
	if out.Count != 3 {
		t.Errorf("Count = %d, want 3", out.Count)
	}
	if len(out.Nodes) != 3 {
		t.Errorf("len(Nodes) = %d, want 3", len(out.Nodes))
	}
}

// ---------------------------------------------------------------------------
// TC-M02-BR: evaluate_blast_radius — 评估故障爆炸半径
// ---------------------------------------------------------------------------

func TestEvaluateBlastRadius_Tool_Success(t *testing.T) {
	mockResult := &engine.ImpactResult{
		SourceNode:       "device:SN001",
		SourceLabel:      "Device",
		BlastRadiusLevel: "HIGH",
		RiskScore:        68,
		MaxDepth:         3,
		SPOFRisks:        []string{"device:SN002"},
	}
	h := &toolHandlers{
		analysisSvc: &mockAnalysisService{blastResult: mockResult},
		snapshotSvc: &mockSnapshotService{},
		syncSvc:     &mockSyncService{},
		deviceSvc:   &mockDeviceService{},
	}
	cs := newTestServer(t, h)

	ctx := context.Background()
	res, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{
		Name: "evaluate_blast_radius",
		Arguments: map[string]any{
			"node_uri": "device:SN001",
			"depth":    3,
		},
	})
	if err != nil {
		t.Fatalf("CallTool(evaluate_blast_radius) error = %v", err)
	}
	if res.IsError {
		t.Fatalf("CallTool(evaluate_blast_radius) IsError=true, content=%v", res.Content)
	}

	var out engine.ImpactResult
	extractStructuredOutput(t, res.StructuredContent, &out)
	if out.SourceNode != "device:SN001" {
		t.Errorf("SourceNode = %q, want 'device:SN001'", out.SourceNode)
	}
	if out.BlastRadiusLevel != "HIGH" {
		t.Errorf("BlastRadiusLevel = %q, want 'HIGH'", out.BlastRadiusLevel)
	}
	if out.RiskScore != 68 {
		t.Errorf("RiskScore = %d, want 68", out.RiskScore)
	}
}

func TestEvaluateBlastRadius_Tool_MissingNodeURI(t *testing.T) {
	h := &toolHandlers{
		analysisSvc: &mockAnalysisService{},
		snapshotSvc: &mockSnapshotService{},
		syncSvc:     &mockSyncService{},
		deviceSvc:   &mockDeviceService{},
	}
	cs := newTestServer(t, h)

	ctx := context.Background()
	res, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{
		Name:      "evaluate_blast_radius",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("unexpected call error = %v", err)
	}
	if !res.IsError {
		t.Fatal("expected IsError=true for missing node_uri")
	}
}

// ---------------------------------------------------------------------------
// TC-M03: query_snapshot (list) — mock List 返回 2 个 SnapshotMeta
// ---------------------------------------------------------------------------

func TestQuerySnapshotList(t *testing.T) {
	metas := []snapshot.SnapshotMeta{
		{Name: "snap-001", CreatedAt: time.Now(), NodeCount: 10, RelCount: 5},
		{Name: "snap-002", CreatedAt: time.Now(), NodeCount: 20, RelCount: 15},
	}
	h := &toolHandlers{
		analysisSvc: &mockAnalysisService{},
		snapshotSvc: &mockSnapshotService{listResult: metas},
		syncSvc:     &mockSyncService{},
		deviceSvc:   &mockDeviceService{},
	}
	cs := newTestServer(t, h)

	ctx := context.Background()
	res, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{
		Name:      "query_snapshot",
		Arguments: map[string]any{"action": "list"},
	})
	if err != nil {
		t.Fatalf("CallTool(query_snapshot) error = %v", err)
	}
	if res.IsError {
		t.Fatalf("CallTool(query_snapshot) IsError=true, content=%v", res.Content)
	}

	var out QuerySnapshotOutput
	extractStructuredOutput(t, res.StructuredContent, &out)
	if len(out.Snapshots) != 2 {
		t.Errorf("len(Snapshots) = %d, want 2", len(out.Snapshots))
	}
	if out.Snapshots[0].Name != "snap-001" {
		t.Errorf("Snapshots[0].Name = %q, want snap-001", out.Snapshots[0].Name)
	}
}

// ---------------------------------------------------------------------------
// TC-M04: sync_data (full) — mock FullSync 返回 NodesCreated:21
// ---------------------------------------------------------------------------

func TestSyncDataFull(t *testing.T) {
	mockResult := &service.SyncResult{
		NodesCreated:     21,
		RelationsCreated: 30,
		Duration:         500 * time.Millisecond,
	}
	h := &toolHandlers{
		analysisSvc: &mockAnalysisService{},
		snapshotSvc: &mockSnapshotService{},
		syncSvc:     &mockSyncService{fullSyncResult: mockResult},
		deviceSvc:   &mockDeviceService{},
	}
	cs := newTestServer(t, h)

	ctx := context.Background()
	res, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{
		Name:      "sync_data",
		Arguments: map[string]any{"action": "full"},
	})
	if err != nil {
		t.Fatalf("CallTool(sync_data) error = %v", err)
	}
	if res.IsError {
		t.Fatalf("CallTool(sync_data) IsError=true, content=%v", res.Content)
	}

	var out SyncDataOutput
	extractStructuredOutput(t, res.StructuredContent, &out)
	if out.NodesCreated != 21 {
		t.Errorf("NodesCreated = %d, want 21", out.NodesCreated)
	}
	if out.RelationsCreated != 30 {
		t.Errorf("RelationsCreated = %d, want 30", out.RelationsCreated)
	}
}

// ---------------------------------------------------------------------------
// TC-M05: restore_snapshot — mock Restore 返回 nil
// ---------------------------------------------------------------------------

func TestRestoreSnapshot(t *testing.T) {
	mockSvc := &mockSnapshotService{}
	h := &toolHandlers{
		analysisSvc: &mockAnalysisService{},
		snapshotSvc: mockSvc,
		syncSvc:     &mockSyncService{},
		deviceSvc:   &mockDeviceService{},
	}
	cs := newTestServer(t, h)

	ctx := context.Background()
	res, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{
		Name:      "restore_snapshot",
		Arguments: map[string]any{"snapshot_name": "snap-001"},
	})
	if err != nil {
		t.Fatalf("CallTool(restore_snapshot) error = %v", err)
	}
	if res.IsError {
		t.Fatalf("CallTool(restore_snapshot) IsError=true, content=%v", res.Content)
	}

	var out RestoreSnapshotOutput
	extractStructuredOutput(t, res.StructuredContent, &out)
	if out.Message == "" {
		t.Error("Message is empty")
	}
	if mockSvc.restoreName != "snap-001" {
		t.Errorf("Restore called with name=%q, want snap-001", mockSvc.restoreName)
	}
}

// ---------------------------------------------------------------------------
// TC-M06: restore_snapshot 缺参数 — IsError=true
// ---------------------------------------------------------------------------

func TestToolInvalidParams(t *testing.T) {
	h := &toolHandlers{
		analysisSvc: &mockAnalysisService{},
		snapshotSvc: &mockSnapshotService{},
		syncSvc:     &mockSyncService{},
		deviceSvc:   &mockDeviceService{},
	}
	cs := newTestServer(t, h)

	ctx := context.Background()
	res, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{
		Name:      "restore_snapshot",
		Arguments: map[string]any{}, // 缺少 snapshot_name
	})
	if err != nil {
		t.Fatalf("CallTool(restore_snapshot) error = %v", err)
	}
	if !res.IsError {
		t.Error("expected IsError=true for missing snapshot_name")
	}
}

// ---------------------------------------------------------------------------
// TC-M07: 调用不存在的工具 — error
// ---------------------------------------------------------------------------

func TestCallNonExistentTool(t *testing.T) {
	h := &toolHandlers{
		analysisSvc: &mockAnalysisService{},
		snapshotSvc: &mockSnapshotService{},
		syncSvc:     &mockSyncService{},
		deviceSvc:   &mockDeviceService{},
	}
	cs := newTestServer(t, h)

	ctx := context.Background()
	_, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{
		Name:      "nonexistent_tool",
		Arguments: map[string]any{},
	})
	if err == nil {
		t.Error("expected error for calling nonexistent tool")
	}
}

// ---------------------------------------------------------------------------
// TC-M08: query_snapshot diff action — snap_a + snap_b 参数
// ---------------------------------------------------------------------------

func TestQuerySnapshotDiff(t *testing.T) {
	mockDiff := &snapshot.SnapshotDiff{
		AddedNodes: []assembler.Node{{URI: "device:NEW", Labels: []string{"Device"}}},
		RemovedNodes: []assembler.Node{
			{URI: "device:OLD", Labels: []string{"Device"}},
			{URI: "device:OLD2", Labels: []string{"Device"}},
		},
		AddedRels: []assembler.Relation{{Type: "CONNECTS_TO", From: "device:A", To: "device:B"}},
	}
	h := &toolHandlers{
		analysisSvc: &mockAnalysisService{},
		snapshotSvc: &mockSnapshotService{diffResult: mockDiff},
		syncSvc:     &mockSyncService{},
		deviceSvc:   &mockDeviceService{},
	}
	cs := newTestServer(t, h)

	ctx := context.Background()
	res, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{
		Name:      "query_snapshot",
		Arguments: map[string]any{"action": "diff", "snap_a": "snap-001", "snap_b": "snap-002"},
	})
	if err != nil {
		t.Fatalf("CallTool(query_snapshot) error = %v", err)
	}
	if res.IsError {
		t.Fatalf("CallTool(query_snapshot) IsError=true, content=%v", res.Content)
	}

	var out QuerySnapshotOutput
	extractStructuredOutput(t, res.StructuredContent, &out)
	if out.Diff == nil {
		t.Fatal("Diff is nil")
	}
	if out.Diff.AddedNodes != 1 {
		t.Errorf("Diff.AddedNodes = %d, want 1", out.Diff.AddedNodes)
	}
	if out.Diff.RemovedNodes != 2 {
		t.Errorf("Diff.RemovedNodes = %d, want 2", out.Diff.RemovedNodes)
	}
	if out.Diff.AddedRels != 1 {
		t.Errorf("Diff.AddedRels = %d, want 1", out.Diff.AddedRels)
	}
}

// ---------------------------------------------------------------------------
// TC-M09: query_topology 错误路径 — mock 返回 error
// ---------------------------------------------------------------------------

func TestQueryTopologyError(t *testing.T) {
	h := &toolHandlers{
		analysisSvc: &mockAnalysisService{queryErr: errors.New("neo4j timeout")},
		snapshotSvc: &mockSnapshotService{},
		syncSvc:     &mockSyncService{},
		deviceSvc:   &mockDeviceService{},
	}
	cs := newTestServer(t, h)

	ctx := context.Background()
	res, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{
		Name:      "query_topology",
		Arguments: map[string]any{"label": "Device"},
	})
	if err != nil {
		t.Fatalf("CallTool(query_topology) error = %v", err)
	}
	if !res.IsError {
		t.Error("expected IsError=true for query topology error")
	}
}

// ---------------------------------------------------------------------------
// TC-M10: sync_data 错误路径 — mock FullSync 返回 error
// ---------------------------------------------------------------------------

func TestSyncDataError(t *testing.T) {
	h := &toolHandlers{
		analysisSvc: &mockAnalysisService{},
		snapshotSvc: &mockSnapshotService{},
		syncSvc:     &mockSyncService{fullSyncErr: errors.New("sync failed")},
		deviceSvc:   &mockDeviceService{},
	}
	cs := newTestServer(t, h)

	ctx := context.Background()
	res, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{
		Name:      "sync_data",
		Arguments: map[string]any{"action": "full"},
	})
	if err != nil {
		t.Fatalf("CallTool(sync_data) error = %v", err)
	}
	if !res.IsError {
		t.Error("expected IsError=true for sync failure")
	}
}

// ---------------------------------------------------------------------------
// TC-M11: query_snapshot list 错误路径 — mock List 返回 error
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// V1-13: query_snapshot diff — ChangedNodes/ChangedRels 统计
// ---------------------------------------------------------------------------

func TestQuerySnapshotDiff_ChangedStats(t *testing.T) {
	mockDiff := &snapshot.SnapshotDiff{
		ChangedNodes: []snapshot.NodeChange{
			{URI: "device:001", Label: "Device", ModifiedFields: map[string]snapshot.FieldChange{"status": {OldValue: "up", NewValue: "down"}}},
			{URI: "device:002", Label: "Device", AddedFields: map[string]any{"mtu": 9000}},
		},
		ChangedRels: []snapshot.RelChange{
			{Type: "CONNECTS", From: "device:001", To: "device:002", ModifiedFields: map[string]snapshot.FieldChange{"bandwidth": {OldValue: 100, NewValue: 200}}},
		},
	}
	h := &toolHandlers{
		analysisSvc: &mockAnalysisService{},
		snapshotSvc: &mockSnapshotService{diffResult: mockDiff},
		syncSvc:     &mockSyncService{},
		deviceSvc:   &mockDeviceService{},
	}
	cs := newTestServer(t, h)

	ctx := context.Background()
	res, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{
		Name:      "query_snapshot",
		Arguments: map[string]any{"action": "diff", "snap_a": "snap-001", "snap_b": "snap-002"},
	})
	if err != nil {
		t.Fatalf("CallTool(query_snapshot) error = %v", err)
	}
	if res.IsError {
		t.Fatalf("CallTool(query_snapshot) IsError=true, content=%v", res.Content)
	}

	var out QuerySnapshotOutput
	extractStructuredOutput(t, res.StructuredContent, &out)
	if out.Diff == nil {
		t.Fatal("Diff is nil")
	}
	if out.Diff.ChangedNodes != 2 {
		t.Errorf("Diff.ChangedNodes = %d, want 2", out.Diff.ChangedNodes)
	}
	if out.Diff.ChangedRels != 1 {
		t.Errorf("Diff.ChangedRels = %d, want 1", out.Diff.ChangedRels)
	}
}

func TestQuerySnapshotListError(t *testing.T) {
	h := &toolHandlers{
		analysisSvc: &mockAnalysisService{},
		snapshotSvc: &mockSnapshotService{listErr: errors.New("filesystem error")},
		syncSvc:     &mockSyncService{},
		deviceSvc:   &mockDeviceService{},
	}
	cs := newTestServer(t, h)

	ctx := context.Background()
	res, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{
		Name:      "query_snapshot",
		Arguments: map[string]any{"action": "list"},
	})
	if err != nil {
		t.Fatalf("CallTool(query_snapshot) error = %v", err)
	}
	if !res.IsError {
		t.Error("expected IsError=true for list snapshot error")
	}
}

// ---------------------------------------------------------------------------
// TC-M12: query_monitor — 正向调用
// ---------------------------------------------------------------------------

func TestQueryMonitor(t *testing.T) {
	mockMetrics := map[string]any{"device": "router-01", "metrics": []any{map[string]any{"name": "cpu_usage"}}}
	h := &toolHandlers{
		analysisSvc: &mockAnalysisService{},
		snapshotSvc: &mockSnapshotService{},
		syncSvc:     &mockSyncService{},
		deviceSvc:   &mockDeviceService{monitorResult: mockMetrics},
	}
	cs := newTestServer(t, h)

	ctx := context.Background()
	res, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{
		Name:      "query_monitor",
		Arguments: map[string]any{"connector_name": "ctrl", "query_type": "device", "device": "router-01", "metrics": []any{"cpu_usage"}},
	})
	if err != nil {
		t.Fatalf("CallTool(query_monitor) error = %v", err)
	}
	if res.IsError {
		t.Fatalf("CallTool(query_monitor) IsError=true, content=%v", res.Content)
	}
	if res.StructuredContent == nil {
		t.Error("StructuredContent is nil")
	}
}

// ---------------------------------------------------------------------------
// TC-M13: query_monitor — 错误路径
// ---------------------------------------------------------------------------

func TestQueryMonitorError(t *testing.T) {
	h := &toolHandlers{
		analysisSvc: &mockAnalysisService{},
		snapshotSvc: &mockSnapshotService{},
		syncSvc:     &mockSyncService{},
		deviceSvc:   &mockDeviceService{monitorErr: errors.New("connector unavailable")},
	}
	cs := newTestServer(t, h)

	ctx := context.Background()
	res, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{
		Name:      "query_monitor",
		Arguments: map[string]any{"connector_name": "ctrl", "query_type": "device"},
	})
	if err != nil {
		t.Fatalf("CallTool(query_monitor) error = %v", err)
	}
	if !res.IsError {
		t.Error("expected IsError=true for query monitor error")
	}
}

// ---------------------------------------------------------------------------
// TC-M13b: query_monitor — 时间解析错误
// ---------------------------------------------------------------------------

func TestQueryMonitorInvalidTime(t *testing.T) {
	h := &toolHandlers{
		analysisSvc: &mockAnalysisService{},
		snapshotSvc: &mockSnapshotService{},
		syncSvc:     &mockSyncService{},
		deviceSvc:   &mockDeviceService{},
	}
	cs := newTestServer(t, h)

	ctx := context.Background()
	res, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{
		Name:      "query_monitor",
		Arguments: map[string]any{"connector_name": "ctrl", "query_type": "device", "start_time": "not-a-time"},
	})
	if err != nil {
		t.Fatalf("CallTool(query_monitor) error = %v", err)
	}
	if !res.IsError {
		t.Error("expected IsError=true for invalid start_time")
	}
}

// ---------------------------------------------------------------------------
// TC-M14: query_device_info — 正向调用
// ---------------------------------------------------------------------------

func TestQueryDeviceInfo(t *testing.T) {
	mockConfig := map[string]any{"config": "hostname router-01", "device": "router-01"}
	h := &toolHandlers{
		analysisSvc: &mockAnalysisService{},
		snapshotSvc: &mockSnapshotService{},
		syncSvc:     &mockSyncService{},
		deviceSvc:   &mockDeviceService{deviceResult: mockConfig},
	}
	cs := newTestServer(t, h)

	ctx := context.Background()
	res, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{
		Name:      "query_device_info",
		Arguments: map[string]any{"connector_name": "ctrl", "query_type": "config", "device": "router-01"},
	})
	if err != nil {
		t.Fatalf("CallTool(query_device_info) error = %v", err)
	}
	if res.IsError {
		t.Fatalf("CallTool(query_device_info) IsError=true, content=%v", res.Content)
	}
	if res.StructuredContent == nil {
		t.Error("StructuredContent is nil")
	}
}

// ---------------------------------------------------------------------------
// TC-M15: query_device_info — 错误路径
// ---------------------------------------------------------------------------

func TestQueryDeviceInfoError(t *testing.T) {
	h := &toolHandlers{
		analysisSvc: &mockAnalysisService{},
		snapshotSvc: &mockSnapshotService{},
		syncSvc:     &mockSyncService{},
		deviceSvc:   &mockDeviceService{deviceErr: errors.New("device unreachable")},
	}
	cs := newTestServer(t, h)

	ctx := context.Background()
	res, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{
		Name:      "query_device_info",
		Arguments: map[string]any{"connector_name": "ctrl", "query_type": "config", "device": "router-01"},
	})
	if err != nil {
		t.Fatalf("CallTool(query_device_info) error = %v", err)
	}
	if !res.IsError {
		t.Error("expected IsError=true for query device info error")
	}
}

// ---------------------------------------------------------------------------
// TC-M16: query_topology_live — 正向调用
// ---------------------------------------------------------------------------

func TestQueryTopologyLive(t *testing.T) {
	mockTopology := map[string]any{
		"nodes": []any{map[string]any{"id": "r1"}, map[string]any{"id": "r2"}},
		"links": []any{map[string]any{"from": "r1", "to": "r2"}},
	}
	h := &toolHandlers{
		analysisSvc: &mockAnalysisService{},
		snapshotSvc: &mockSnapshotService{},
		syncSvc:     &mockSyncService{},
		deviceSvc:   &mockDeviceService{deviceResult: mockTopology},
	}
	cs := newTestServer(t, h)

	ctx := context.Background()
	res, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{
		Name:      "query_topology_live",
		Arguments: map[string]any{"connector_name": "ctrl"},
	})
	if err != nil {
		t.Fatalf("CallTool(query_topology_live) error = %v", err)
	}
	if res.IsError {
		t.Fatalf("CallTool(query_topology_live) IsError=true, content=%v", res.Content)
	}
	if res.StructuredContent == nil {
		t.Error("StructuredContent is nil")
	}
}

// ---------------------------------------------------------------------------
// TC-M17: query_topology_live — 错误路径
// ---------------------------------------------------------------------------

func TestQueryTopologyLiveError(t *testing.T) {
	h := &toolHandlers{
		analysisSvc: &mockAnalysisService{},
		snapshotSvc: &mockSnapshotService{},
		syncSvc:     &mockSyncService{},
		deviceSvc:   &mockDeviceService{deviceErr: errors.New("controller timeout")},
	}
	cs := newTestServer(t, h)

	ctx := context.Background()
	res, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{
		Name:      "query_topology_live",
		Arguments: map[string]any{"connector_name": "ctrl"},
	})
	if err != nil {
		t.Fatalf("CallTool(query_topology_live) error = %v", err)
	}
	if !res.IsError {
		t.Error("expected IsError=true for query topology live error")
	}
}

// ---------------------------------------------------------------------------
// TC-M18: query_snapshot audit action — 验证审计日志查询
// ---------------------------------------------------------------------------

func TestQuerySnapshotAudit(t *testing.T) {
	h := &toolHandlers{
		analysisSvc: &mockAnalysisService{},
		snapshotSvc: &mockSnapshotService{},
		syncSvc:     &mockSyncService{},
		deviceSvc:   &mockDeviceService{},
	}
	cs := newTestServer(t, h)

	ctx := context.Background()
	res, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{
		Name:      "query_snapshot",
		Arguments: map[string]any{"action": "audit", "limit": 10},
	})
	if err != nil {
		t.Fatalf("CallTool(query_snapshot) error = %v", err)
	}
	if res.IsError {
		t.Fatalf("CallTool(query_snapshot) IsError=true, content=%v", res.Content)
	}

	var out QuerySnapshotOutput
	extractStructuredOutput(t, res.StructuredContent, &out)
	// mock AuditRecent 返回空列表，验证不报错且结果结构正确
	_ = out.Audit // Audit 可以为 nil（mock 返回空切片）
}

// ---------------------------------------------------------------------------
// TC-M19: query_snapshot diff 缺参数 — IsError=true
// ---------------------------------------------------------------------------

func TestQuerySnapshotDiffMissingParams(t *testing.T) {
	h := &toolHandlers{
		analysisSvc: &mockAnalysisService{},
		snapshotSvc: &mockSnapshotService{},
		syncSvc:     &mockSyncService{},
		deviceSvc:   &mockDeviceService{},
	}
	cs := newTestServer(t, h)

	ctx := context.Background()
	res, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{
		Name:      "query_snapshot",
		Arguments: map[string]any{"action": "diff", "snap_a": "snap-001"}, // 缺少 snap_b
	})
	if err != nil {
		t.Fatalf("CallTool(query_snapshot) error = %v", err)
	}
	if !res.IsError {
		t.Error("expected IsError=true for missing snap_b parameter")
	}
}

// ---------------------------------------------------------------------------
// TC-M20: query_snapshot unknown action — IsError=true
// ---------------------------------------------------------------------------

func TestQuerySnapshotUnknownAction(t *testing.T) {
	h := &toolHandlers{
		analysisSvc: &mockAnalysisService{},
		snapshotSvc: &mockSnapshotService{},
		syncSvc:     &mockSyncService{},
		deviceSvc:   &mockDeviceService{},
	}
	cs := newTestServer(t, h)

	ctx := context.Background()
	res, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{
		Name:      "query_snapshot",
		Arguments: map[string]any{"action": "invalid"},
	})
	if err != nil {
		t.Fatalf("CallTool(query_snapshot) error = %v", err)
	}
	if !res.IsError {
		t.Error("expected IsError=true for unknown action")
	}
}

// ---------------------------------------------------------------------------
// TC-M21: query_monitor invalid end_time — IsError=true
// ---------------------------------------------------------------------------

func TestQueryMonitorInvalidEndTime(t *testing.T) {
	h := &toolHandlers{
		analysisSvc: &mockAnalysisService{},
		snapshotSvc: &mockSnapshotService{},
		syncSvc:     &mockSyncService{},
		deviceSvc:   &mockDeviceService{},
	}
	cs := newTestServer(t, h)

	ctx := context.Background()
	res, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{
		Name:      "query_monitor",
		Arguments: map[string]any{"connector_name": "ctrl", "query_type": "device", "end_time": "not-a-time"},
	})
	if err != nil {
		t.Fatalf("CallTool(query_monitor) error = %v", err)
	}
	if !res.IsError {
		t.Error("expected IsError=true for invalid end_time")
	}
}

// ---------------------------------------------------------------------------
// TC-M22: restore_snapshot 有效名称但失败 — IsError=true
// ---------------------------------------------------------------------------

func TestRestoreSnapshotError(t *testing.T) {
	mockSvc := &mockSnapshotService{restoreErr: errors.New("restore failed")}
	h := &toolHandlers{
		analysisSvc: &mockAnalysisService{},
		snapshotSvc: mockSvc,
		syncSvc:     &mockSyncService{},
		deviceSvc:   &mockDeviceService{},
	}
	cs := newTestServer(t, h)

	ctx := context.Background()
	res, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{
		Name:      "restore_snapshot",
		Arguments: map[string]any{"snapshot_name": "snap-001"},
	})
	if err != nil {
		t.Fatalf("CallTool(restore_snapshot) error = %v", err)
	}
	if !res.IsError {
		t.Error("expected IsError=true for restore failure")
	}
}

// ---------------------------------------------------------------------------
// TC-M23: NewNetworkTwinServer — nil 服务指针不 panic
// ---------------------------------------------------------------------------

func TestNewNetworkTwinServer(t *testing.T) {
	srv := NewNetworkTwinServer(nil, nil, nil, nil)
	if srv == nil {
		t.Fatal("NewNetworkTwinServer(nil, nil, nil, nil) returned nil")
	}
}

// ---------------------------------------------------------------------------
// TC-M24: RunHTTP — 上下文取消后 graceful shutdown
// ---------------------------------------------------------------------------

func TestRunHTTPContextCancel(t *testing.T) {
	h := &toolHandlers{
		analysisSvc: &mockAnalysisService{},
		snapshotSvc: &mockSnapshotService{},
		syncSvc:     &mockSyncService{},
		deviceSvc:   &mockDeviceService{},
	}
	srv := newServer(h)

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- RunHTTP(ctx, srv, "127.0.0.1:0")
	}()

	// 短暂等待服务器启动
	time.Sleep(100 * time.Millisecond)
	cancel() // 触发 graceful shutdown

	select {
	case err := <-errCh:
		if err != nil {
			t.Errorf("RunHTTP() error = %v, want nil after cancel", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("RunHTTP() did not shut down within 5s after context cancel")
	}
}

// ---------------------------------------------------------------------------
// TC-M25: run_huawei_readonly_cli 条件注册、透传执行与 AI_AGENT 审计落库
// ---------------------------------------------------------------------------

type mockBastionDialer struct {
	output string
}

type mockBastionShell struct {
	output string
}

func (s *mockBastionShell) Exec(_ context.Context, cmd string, _ int) (string, bastion.ShellReadState, error) {
	return cmd + "\r\n" + s.output + "\r\n<NE8000>\r\n", bastion.ShellReadState{}, nil
}
func (s *mockBastionShell) Close() error { return nil }

func (d *mockBastionDialer) Dial(_ context.Context, _ bastion.DialTarget) (bastion.SSHShell, error) {
	return &mockBastionShell{output: d.output}, nil
}

func TestRunHuaweiReadonlyCLI_ConditionalRegistrationAndAudit(t *testing.T) {
	ctx := context.Background()

	// 1. 不注入 BastionGateway 时仍只注册原 8 工具（向后兼容）
	srvDefault := NewNetworkTwinServer(nil, nil, nil, nil)
	if srvDefault == nil {
		t.Fatal("NewNetworkTwinServer() returned nil")
	}

	// 2. 注入真实 bastion.Gateway（带 Mock Dialer 与 MemBastionRepository）验证 MCP 透传与 AI_AGENT 审计
	const aesKey = "0123456789abcdef0123456789abcdef"
	repo := repository.NewMemBastionRepository()
	enc, err := crypto.EncryptAESGCM([]byte(aesKey), "secret-pass")
	if err != nil {
		t.Fatalf("EncryptAESGCM() error = %v", err)
	}
	cred := &repository.SSHCredential{
		CredName:        "mcp-ro",
		SSHPort:         22,
		Username:        "ro",
		AuthType:        "PASSWORD",
		EncryptedSecret: enc,
		PrivilegeLevel:  "READ_ONLY",
	}
	if err := repo.CreateCredential(ctx, cred); err != nil {
		t.Fatalf("CreateCredential() error = %v", err)
	}
	credID := cred.ID
	if err := repo.UpsertDeviceExtAttr(ctx, &repository.DeviceExtAttr{
		DeviceUID:       "NJ-SCT-R01",
		SSHCredentialID: &credID,
		MgmtIPOverride:  "10.1.1.1",
	}); err != nil {
		t.Fatalf("UpsertDeviceExtAttr() error = %v", err)
	}

	gw := bastion.NewGateway(repo, nil, config.BastionConfig{
		AESKey:              aesKey,
		EnforceReadonlyCred: true,
	}, &mockBastionDialer{output: "Optical Rx Power: -3.2 dBm"}, nil)
	defer func() { _ = gw.Close() }()

	// 通过 WithBastionGateway 验证对外构造路径
	if srvWithGW := NewNetworkTwinServer(nil, nil, nil, nil, WithBastionGateway(gw)); srvWithGW == nil {
		t.Fatal("NewNetworkTwinServer with WithBastionGateway returned nil")
	}

	h := &toolHandlers{
		analysisSvc: &mockAnalysisService{},
		snapshotSvc: &mockSnapshotService{},
		syncSvc:     &mockSyncService{},
		deviceSvc:   &mockDeviceService{},
		bastionGW:   gw,
	}
	cs := newTestServer(t, h)

	listRes, err := cs.ListTools(ctx, &mcpsdk.ListToolsParams{})
	if err != nil {
		t.Fatalf("ListTools() error = %v", err)
	}
	if len(listRes.Tools) != 9 {
		t.Fatalf("expected 9 tools when BastionGateway injected, got %d", len(listRes.Tools))
	}

	callRes, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{
		Name: "run_huawei_readonly_cli",
		Arguments: map[string]any{
			"device_uid": "device:NJ-SCT-R01",
			"command":    "display optical-module brief",
			"trace_id":   "mcp-tr-001",
		},
	})
	if err != nil {
		t.Fatalf("CallTool(run_huawei_readonly_cli) error = %v", err)
	}
	if callRes.IsError {
		t.Fatalf("CallTool returned IsError=true: %+v", callRes.Content)
	}

	var out bastion.ExecResponse
	extractStructuredOutput(t, callRes.StructuredContent, &out)
	if out.DeviceUID != "NJ-SCT-R01" || out.OutputFormat != "text" || out.AuditID <= 0 {
		t.Errorf("unexpected MCP exec response: %+v", out)
	}

	// 验证审计表新增 actor_type=AI_AGENT 记录
	audits, total, err := repo.ListAudits(ctx, repository.BastionAuditFilter{TraceID: "mcp-tr-001"})
	if err != nil || total != 1 || audits[0].ActorType != "AI_AGENT" || audits[0].ExecStatus != "SUCCESS" {
		t.Fatalf("expected 1 AI_AGENT SUCCESS audit, got total=%d audits=%+v err=%v", total, audits, err)
	}

	// 缺失必填参数与白名单拦截均返回 IsError=true
	for _, args := range []map[string]any{
		{"device_uid": "NJ-SCT-R01"},
		{"command": "display version"},
		{"device_uid": "NJ-SCT-R01", "command": "system-view"},
	} {
		badRes, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{
			Name:      "run_huawei_readonly_cli",
			Arguments: args,
		})
		if err != nil || !badRes.IsError {
			t.Errorf("args %v should return IsError=true, got res=%+v err=%v", args, badRes, err)
		}
	}
}
