package handlers

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

// stubBatfishGraphQuerier 实现强类型 batfishGraphQuerier，用于离线验证 layer1 拓扑推导与设备查询。
type stubBatfishGraphQuerier struct {
	listNodesFn    func(ctx context.Context, db string, label string, offset, limit int) ([]assembler.Node, int, error)
	getFullGraphFn func(ctx context.Context, db string) (*assembler.GraphModel, error)
}

func (s *stubBatfishGraphQuerier) ListNodes(ctx context.Context, db string, label string, offset, limit int) ([]assembler.Node, int, error) {
	if s.listNodesFn != nil {
		return s.listNodesFn(ctx, db, label, offset, limit)
	}
	return nil, 0, nil
}

func (s *stubBatfishGraphQuerier) GetFullGraph(ctx context.Context, db string) (*assembler.GraphModel, error) {
	if s.getFullGraphFn != nil {
		return s.getFullGraphFn(ctx, db)
	}
	return &assembler.GraphModel{}, nil
}

// newTestHandler 构造仅注入强类型图查询接口的导出 handler。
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
	q := &stubBatfishGraphQuerier{
		getFullGraphFn: func(_ context.Context, _ string) (*assembler.GraphModel, error) {
			return &assembler.GraphModel{
				Nodes: []assembler.Node{
					{
						Labels: []string{"Resource", "Link"},
						URI:    "link:L1",
						Props:  map[string]any{"source_node": "SN1", "source_tp": "GE0/1", "dest_node": "SN2", "dest_tp": "GE0/2"},
					},
					{
						Labels: []string{"Resource", "Link"},
						URI:    "link:L2",
						Props:  map[string]any{"src_device": "SN2", "src_port": "GE0/2", "dst_device": "SN1", "dst_port": "GE0/1"},
					},
				},
			}, nil
		},
	}

	h := newTestHandler(q)
	topo, err := h.queryLayer1Topology(context.Background(), "snap", sampleDevices())
	require.NoError(t, err)
	require.Len(t, topo.Edges, 1, "bidirectional Link records must collapse into one edge")

	// hostname 必须解析为 node.json 中的 hostname，而不是 serial_number
	endpoints := []string{topo.Edges[0].Node1.Hostname, topo.Edges[0].Node2.Hostname}
	assert.ElementsMatch(t, []string{"Router1", "Router2"}, endpoints)
}

func TestLayer1Topology_FallsBackToEndpointRels(t *testing.T) {
	q := &stubBatfishGraphQuerier{
		getFullGraphFn: func(_ context.Context, _ string) (*assembler.GraphModel, error) {
			return &assembler.GraphModel{
				Nodes: []assembler.Node{
					{Labels: []string{"Resource", "Link"}, URI: "link:L1"}, // Link 无自身端点属性
					{Labels: []string{"Resource", "Link"}, URI: "link:L_SINGLE"},
					{Labels: []string{"Resource", "Interface"}, URI: "iface:SN1_GE0_1", Props: map[string]any{"device_serial": "SN1", "if_name": "GE0/1"}},
					{Labels: []string{"Resource", "Interface"}, URI: "iface:SN2_GE0_2", Props: map[string]any{"device_serial": "SN2", "if_name": "GE0/2"}},
				},
				Relations: []assembler.Relation{
					{Type: "ENDPOINT", From: "link:L1", To: "iface:SN1_GE0_1"},
					{Type: "ENDPOINT", From: "link:L1", To: "iface:SN2_GE0_2"},
					// 只有 1 个端点的 Link 必须被忽略
					{Type: "ENDPOINT", From: "link:L_SINGLE", To: "iface:SN1_GE0_1"},
				},
			}, nil
		},
	}

	h := newTestHandler(q)
	topo, err := h.queryLayer1Topology(context.Background(), "snap", sampleDevices())
	require.NoError(t, err)
	require.Len(t, topo.Edges, 1)
	endpoints := []string{topo.Edges[0].Node1.Hostname, topo.Edges[0].Node2.Hostname}
	assert.ElementsMatch(t, []string{"Router1", "Router2"}, endpoints)
}

func TestLayer1Topology_FallsBackToConnectsTo(t *testing.T) {
	q := &stubBatfishGraphQuerier{
		getFullGraphFn: func(_ context.Context, _ string) (*assembler.GraphModel, error) {
			return &assembler.GraphModel{
				Nodes: []assembler.Node{
					{Labels: []string{"Resource", "Device"}, URI: "device:SN1", Props: map[string]any{"hostname": "Router1"}},
					{Labels: []string{"Resource", "Device"}, URI: "device:SN2", Props: map[string]any{"hostname": "Router2"}},
				},
				Relations: []assembler.Relation{
					{
						Type:  "CONNECTS_TO",
						From:  "device:SN1",
						To:    "device:SN2",
						Props: map[string]any{"local_interface": "GE0/1", "remote_interface": "GE0/2"},
					},
				},
			}, nil
		},
	}

	h := newTestHandler(q)
	topo, err := h.queryLayer1Topology(context.Background(), "snap", sampleDevices())
	require.NoError(t, err)
	require.Len(t, topo.Edges, 1)
	assert.Equal(t, "GE0/1", topo.Edges[0].Node1.InterfaceName)
	assert.Equal(t, "GE0/2", topo.Edges[0].Node2.InterfaceName)
}

func TestLayer1Topology_SkipsIncompleteEndpoints(t *testing.T) {
	q := &stubBatfishGraphQuerier{
		getFullGraphFn: func(_ context.Context, _ string) (*assembler.GraphModel, error) {
			return &assembler.GraphModel{
				Nodes: []assembler.Node{
					{Labels: []string{"Link"}, URI: "link:1", Props: map[string]any{"source_node": "SN1", "source_tp": "GE0/1", "dest_node": "SN2", "dest_tp": ""}},
					{Labels: []string{"Link"}, URI: "link:2", Props: map[string]any{"source_node": "", "source_tp": "GE0/1", "dest_node": "SN2", "dest_tp": "GE0/2"}},
				},
			}, nil
		},
	}

	h := newTestHandler(q)
	topo, err := h.queryLayer1Topology(context.Background(), "snap", sampleDevices())
	require.NoError(t, err)
	assert.Empty(t, topo.Edges)
}

func TestLayer1Topology_ConnectsToWithoutInterfacesIsSkipped(t *testing.T) {
	q := &stubBatfishGraphQuerier{
		getFullGraphFn: func(_ context.Context, _ string) (*assembler.GraphModel, error) {
			return &assembler.GraphModel{
				Nodes: []assembler.Node{
					{Labels: []string{"Device"}, URI: "device:SN1", Props: map[string]any{"hostname": "Router1"}},
					{Labels: []string{"Device"}, URI: "device:SN2", Props: map[string]any{"hostname": "Router2"}},
				},
				Relations: []assembler.Relation{
					{Type: "CONNECTS_TO", From: "device:SN1", To: "device:SN2"},
				},
			}, nil
		},
	}

	h := newTestHandler(q)
	topo, err := h.queryLayer1Topology(context.Background(), "snap", sampleDevices())
	require.NoError(t, err)
	assert.Empty(t, topo.Edges, "edges without interface names are invalid for Batfish")
}

func TestLayer1Topology_PropagatesQueryError(t *testing.T) {
	q := &stubBatfishGraphQuerier{
		getFullGraphFn: func(_ context.Context, _ string) (*assembler.GraphModel, error) {
			return nil, errors.New("graphdb unavailable")
		},
	}

	h := newTestHandler(q)
	_, err := h.queryLayer1Topology(context.Background(), "snap", sampleDevices())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "graphdb unavailable")
}
