package handlers

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stubGraphQuerier 按 Cypher 内容返回预置结果，用于离线验证 layer1 拓扑推导。
type stubGraphQuerier struct {
	respond func(cypher string) ([]map[string]any, error)
}

func (s *stubGraphQuerier) Query(_ context.Context, _ string, cypher string, _ map[string]any) ([]map[string]any, error) {
	return s.respond(cypher)
}

// newTestHandler 构造仅注入 GraphDB 的导出 handler。
func newTestHandler(q batfishGraphQuerier) *BatfishExportHandler {
	return &BatfishExportHandler{gdb: q}
}

// sampleDevices 两个设备：serial 与 hostname 不同，用于验证标识归并。
func sampleDevices() []deviceInfo {
	return []deviceInfo{
		{URI: "device:SN1", SerialNumber: "SN1", Hostname: "Router1"},
		{URI: "device:SN2", SerialNumber: "SN2", Hostname: "Router2"},
	}
}

func TestLayer1Topology_FromLinkProps_DedupesBothDirections(t *testing.T) {
	q := &stubGraphQuerier{respond: func(cypher string) ([]map[string]any, error) {
		if !strings.Contains(cypher, "lk.source_node") {
			return nil, nil
		}
		return []map[string]any{
			{"source_node": "SN1", "source_tp": "GE0/1", "dest_node": "SN2", "dest_tp": "GE0/2"},
			{"source_node": "SN2", "source_tp": "GE0/2", "dest_node": "SN1", "dest_tp": "GE0/1"},
		}, nil
	}}

	h := newTestHandler(q)
	topo, err := h.queryLayer1Topology(context.Background(), "snap", sampleDevices())
	require.NoError(t, err)
	require.Len(t, topo.Edges, 1, "bidirectional Link records must collapse into one edge")

	// hostname 必须解析为 node.json 中的 hostname，而不是 serial_number
	endpoints := []string{topo.Edges[0].Node1.Hostname, topo.Edges[0].Node2.Hostname}
	assert.ElementsMatch(t, []string{"Router1", "Router2"}, endpoints)
}

func TestLayer1Topology_FallsBackToEndpointRels(t *testing.T) {
	q := &stubGraphQuerier{respond: func(cypher string) ([]map[string]any, error) {
		if strings.Contains(cypher, "lk.source_node") {
			return nil, nil // Link 节点未携带端点属性
		}
		if strings.Contains(cypher, "ENDPOINT") {
			return []map[string]any{
				{"host1": "SN1", "iface1": "GE0/1", "host2": "SN2", "iface2": "GE0/2"},
			}, nil
		}
		return nil, nil
	}}

	h := newTestHandler(q)
	topo, err := h.queryLayer1Topology(context.Background(), "snap", sampleDevices())
	require.NoError(t, err)
	require.Len(t, topo.Edges, 1)
	endpoints := []string{topo.Edges[0].Node1.Hostname, topo.Edges[0].Node2.Hostname}
	assert.ElementsMatch(t, []string{"Router1", "Router2"}, endpoints)
}

func TestLayer1Topology_FallsBackToConnectsTo(t *testing.T) {
	q := &stubGraphQuerier{respond: func(cypher string) ([]map[string]any, error) {
		if strings.Contains(cypher, "CONNECTS_TO") {
			return []map[string]any{
				{"host1": "Router1", "iface1": "GE0/1", "host2": "Router2", "iface2": "GE0/2"},
			}, nil
		}
		return nil, nil
	}}

	h := newTestHandler(q)
	topo, err := h.queryLayer1Topology(context.Background(), "snap", sampleDevices())
	require.NoError(t, err)
	require.Len(t, topo.Edges, 1)
	assert.Equal(t, "GE0/1", topo.Edges[0].Node1.InterfaceName)
}

func TestLayer1Topology_SkipsIncompleteEndpoints(t *testing.T) {
	q := &stubGraphQuerier{respond: func(cypher string) ([]map[string]any, error) {
		if strings.Contains(cypher, "lk.source_node") {
			return []map[string]any{
				{"source_node": "SN1", "source_tp": "GE0/1", "dest_node": "SN2", "dest_tp": ""},
				{"source_node": "", "source_tp": "GE0/1", "dest_node": "SN2", "dest_tp": "GE0/2"},
			}, nil
		}
		return nil, nil
	}}

	h := newTestHandler(q)
	topo, err := h.queryLayer1Topology(context.Background(), "snap", sampleDevices())
	require.NoError(t, err)
	assert.Empty(t, topo.Edges)
}

func TestLayer1Topology_ConnectsToWithoutInterfacesIsSkipped(t *testing.T) {
	q := &stubGraphQuerier{respond: func(cypher string) ([]map[string]any, error) {
		if strings.Contains(cypher, "CONNECTS_TO") {
			return []map[string]any{{"host1": "Router1", "host2": "Router2"}}, nil
		}
		return nil, nil
	}}

	h := newTestHandler(q)
	topo, err := h.queryLayer1Topology(context.Background(), "snap", sampleDevices())
	require.NoError(t, err)
	assert.Empty(t, topo.Edges, "edges without interface names are invalid for Batfish")
}

func TestLayer1Topology_PropagatesQueryError(t *testing.T) {
	q := &stubGraphQuerier{respond: func(string) ([]map[string]any, error) {
		return nil, errors.New("neo4j unavailable")
	}}

	h := newTestHandler(q)
	_, err := h.queryLayer1Topology(context.Background(), "snap", sampleDevices())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "neo4j unavailable")
}
