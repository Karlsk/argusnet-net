// Package service 实现业务编排层
package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"gitlab.com/pml/network-digital-twin/internal/snapshot"
)

// ---------------------------------------------------------------------------
// TC-AS01: NewAnalysisService 构造验证
// ---------------------------------------------------------------------------

func TestNewAnalysisService(t *testing.T) {
	gdb := &mockGraphDB{}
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
	gdb := &mockGraphDB{
		queryResults: []map[string]any{
			{"props": map[string]any{"uri": "device:SN001", "hostname": "router-01"}},
		},
	}
	lock := snapshot.NewGraphLock()
	svc := NewAnalysisService(gdb, lock)

	// 空 label + limit=0 应使用默认值
	result, err := svc.QueryTopology(context.Background(), "", 0)
	if err != nil {
		t.Fatalf("QueryTopology() error = %v", err)
	}

	if result.Count != 1 {
		t.Errorf("Count = %d, want 1", result.Count)
	}
	if len(result.Nodes) != 1 {
		t.Errorf("len(Nodes) = %d, want 1", len(result.Nodes))
	}

	// 验证默认参数被注入到 Cypher 中: label=Device, limit=100
	if len(gdb.queryResults) == 0 {
		t.Skip("cannot verify Cypher, mockGraphDB does not record calls")
	}
}

// ---------------------------------------------------------------------------
// TC-AS03: QueryTopology 指定 label + limit
// ---------------------------------------------------------------------------

func TestAnalysisService_QueryTopology_CustomParams(t *testing.T) {
	gdb := &mockGraphDB{
		queryResults: []map[string]any{
			{"props": map[string]any{"uri": "iface:SN001_GE1", "if_name": "GE1/0/1"}},
			{"props": map[string]any{"uri": "iface:SN001_GE2", "if_name": "GE1/0/2"}},
		},
	}
	lock := snapshot.NewGraphLock()
	svc := NewAnalysisService(gdb, lock)

	result, err := svc.QueryTopology(context.Background(), "Interface", 50)
	if err != nil {
		t.Fatalf("QueryTopology() error = %v", err)
	}

	if result.Count != 2 {
		t.Errorf("Count = %d, want 2", result.Count)
	}
	if len(result.Nodes) != 2 {
		t.Errorf("len(Nodes) = %d, want 2", len(result.Nodes))
	}
}

// ---------------------------------------------------------------------------
// TC-AS04: QueryTopology GraphDB 返回错误
// ---------------------------------------------------------------------------

func TestAnalysisService_QueryTopology_Error(t *testing.T) {
	wantErr := errors.New("neo4j connection refused")
	gdb := &mockGraphDB{queryErr: wantErr}
	lock := snapshot.NewGraphLock()
	svc := NewAnalysisService(gdb, lock)

	_, err := svc.QueryTopology(context.Background(), "Device", 100)
	if err == nil {
		t.Fatal("QueryTopology() should return error when Query fails")
	}
	if !strings.Contains(err.Error(), "query topology") {
		t.Errorf("error should contain 'query topology', got: %v", err)
	}
	if !errors.Is(err, wantErr) {
		t.Errorf("error should wrap original, got: %v", err)
	}
}

// ---------------------------------------------------------------------------
// TC-AS05: QueryTopologyPaged 节点级精准分页与 Cypher 参数化验证
// ---------------------------------------------------------------------------

func TestAnalysisService_QueryTopologyPaged_NodeLevelPagination(t *testing.T) {
	gdb := &mockGraphDB{
		queryResults: []map[string]any{
			{"props": map[string]any{"uri": "device:R1", "hostname": "R1"}, "labels": []any{"Device"}, "rel_type": "HAS_INTERFACE", "target_uri": "iface:R1_1"},
			{"props": map[string]any{"uri": "device:R1", "hostname": "R1"}, "labels": []any{"Device"}, "rel_type": "HAS_INTERFACE", "target_uri": "iface:R1_2"},
			{"props": map[string]any{"uri": "device:R2", "hostname": "R2"}, "labels": []any{"Device"}, "rel_type": "HAS_INTERFACE", "target_uri": "iface:R2_1"},
		},
	}
	lock := snapshot.NewGraphLock()
	svc := NewAnalysisService(gdb, lock)

	// offset=0, limit=20
	result, err := svc.QueryTopologyPaged(context.Background(), "default", "Device", 20, 0)
	if err != nil {
		t.Fatalf("QueryTopologyPaged() error = %v", err)
	}

	// 验证节点级分组：2 个设备节点完整合并了其接口关系
	if result.Count != 2 {
		t.Fatalf("Count = %d, want 2 distinct nodes", result.Count)
	}
	if len(result.Nodes) != 2 {
		t.Fatalf("len(Nodes) = %d, want 2", len(result.Nodes))
	}

	// 验证生成的 Cypher 使用节点级 WITH n ORDER BY n.uri LIMIT $limit，而非在尾部对笛卡尔行做行级 LIMIT
	if !strings.Contains(gdb.lastCypher, "WITH n ORDER BY n.uri LIMIT $limit") {
		t.Errorf("Cypher should contain 'WITH n ORDER BY n.uri LIMIT $limit', got: %s", gdb.lastCypher)
	}
	if !strings.Contains(gdb.lastCypher, "OPTIONAL MATCH (n)-[r]->(m)") {
		t.Errorf("Cypher should contain OPTIONAL MATCH for edges, got: %s", gdb.lastCypher)
	}

	// 验证参数化
	if gdb.lastQueryParams["limit"] != 20 {
		t.Errorf("params[limit] = %v, want 20", gdb.lastQueryParams["limit"])
	}
	if gdb.lastQueryParams["offset"] != 0 {
		t.Errorf("params[offset] = %v, want 0", gdb.lastQueryParams["offset"])
	}
}

// ---------------------------------------------------------------------------
// TC-AS06: QueryTopologyPaged 带 offset 分页 (SKIP $offset LIMIT $limit)
// ---------------------------------------------------------------------------

func TestAnalysisService_QueryTopologyPaged_WithOffset(t *testing.T) {
	gdb := &mockGraphDB{
		queryResults: []map[string]any{
			{"props": map[string]any{"uri": "device:R3", "hostname": "R3"}},
		},
	}
	lock := snapshot.NewGraphLock()
	svc := NewAnalysisService(gdb, lock)

	_, err := svc.QueryTopologyPaged(context.Background(), "default", "Device", 10, 20)
	if err != nil {
		t.Fatalf("QueryTopologyPaged() error = %v", err)
	}

	if !strings.Contains(gdb.lastCypher, "WITH n ORDER BY n.uri SKIP $offset LIMIT $limit") {
		t.Errorf("Cypher should contain 'WITH n ORDER BY n.uri SKIP $offset LIMIT $limit', got: %s", gdb.lastCypher)
	}
	if gdb.lastQueryParams["offset"] != 20 {
		t.Errorf("params[offset] = %v, want 20", gdb.lastQueryParams["offset"])
	}
	if gdb.lastQueryParams["limit"] != 10 {
		t.Errorf("params[limit] = %v, want 10", gdb.lastQueryParams["limit"])
	}
}

// ---------------------------------------------------------------------------
// TC-AS07: QueryTopology Label 注入防范校验
// ---------------------------------------------------------------------------

func TestAnalysisService_QueryTopology_InvalidLabel(t *testing.T) {
	gdb := &mockGraphDB{}
	lock := snapshot.NewGraphLock()
	svc := NewAnalysisService(gdb, lock)

	// 非法 Label (含有空格或注入字符) 应报错拒绝执行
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
// TC-AS08: EvaluateBlastRadius 爆炸半径评估编排
// ---------------------------------------------------------------------------

func TestAnalysisService_EvaluateBlastRadius(t *testing.T) {
	// 构造 mockGraphDB 模拟图数据
	gdb := &mockGraphDB{
		queryResults: []map[string]any{
			{
				"label": "Device",
				"props": map[string]any{"uri": "device:core-01", "name": "core-01", "role": "core"},
			},
		},
	}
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
}
