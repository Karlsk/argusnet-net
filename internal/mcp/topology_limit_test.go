package mcp

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/service"
	"gitlab.com/pml/network-digital-twin/internal/snapshot"
)

// 07-4：query_topology 的 limit。MCP 层自己不填默认值也不截断，limit 原样交给服务层，
// 默认值和上限都由 AnalysisService 统一处理；参数说明要跟着服务层的常量走。

// TestQueryTopology_LimitDescriptionMatchesService 校验入参 schema 里的说明。
// 这句话在 internal/api/handlers/mcp.go 的工具清单里还有一份，由那边的用例对照同一组常量校验。
func TestQueryTopology_LimitDescriptionMatchesService(t *testing.T) {
	field, ok := reflect.TypeOf(QueryTopologyInput{}).FieldByName("Limit")
	require.True(t, ok, "QueryTopologyInput 应有 Limit 字段")

	want := fmt.Sprintf("返回节点数上限，默认 %d，最大 %d", service.DefaultTopologyLimit, service.MaxTopologyLimit)
	require.Equal(t, want, field.Tag.Get("jsonschema"))
}

// limitRecordingAnalysisService 记录 query_topology 传下来的 label 和 limit。
type limitRecordingAnalysisService struct {
	mockAnalysisService
	lastLabel string
	lastLimit int
}

func (m *limitRecordingAnalysisService) QueryTopology(_ context.Context, label string, limit int) (*service.TopologyResult, error) {
	m.lastLabel, m.lastLimit = label, limit
	return m.queryResult, m.queryErr
}

func TestQueryTopology_LimitPassedThrough(t *testing.T) {
	cases := []struct {
		name string
		args map[string]any
		want int
	}{
		{"未给出", map[string]any{"label": "Device"}, 0},
		{"超过上限", map[string]any{"label": "Device", "limit": 5000}, 5000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := &limitRecordingAnalysisService{mockAnalysisService: mockAnalysisService{
				queryResult: &service.TopologyResult{Nodes: []map[string]any{}, Count: 0},
			}}
			cs := newTestServer(t, newLimitToolHandlers(svc))

			res, err := cs.CallTool(context.Background(), &mcpsdk.CallToolParams{
				Name:      "query_topology",
				Arguments: tc.args,
			})
			require.NoError(t, err)
			require.False(t, res.IsError, "content=%v", res.Content)

			require.Equal(t, "Device", svc.lastLabel)
			require.Equal(t, tc.want, svc.lastLimit, "MCP 层不填默认值也不截断")
		})
	}
}

// TestQueryTopology_LimitClampedByRealService 让 MCP 工具接上真实的 AnalysisService 和内存图：
// 经 MCP 进来的超大 limit 同样被截到上限。
func TestQueryTopology_LimitClampedByRealService(t *testing.T) {
	const total = service.MaxTopologyLimit + 1
	ctx := context.Background()
	gdb, err := graph.NewPGMemoryGraph(ctx, nil, 0)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, gdb.Close()) })
	nodes := make([]assembler.Node, total)
	for i := range nodes {
		serial := fmt.Sprintf("SN%05d", i+1)
		nodes[i] = assembler.Node{
			Labels: []string{"Resource", "Device"},
			URI:    "device:" + serial,
			Props:  map[string]any{"serial_number": serial},
		}
	}
	require.NoError(t, gdb.BulkCreate(ctx, "default", nodes, nil))
	svc := service.NewAnalysisService(gdb, snapshot.NewGraphLock())
	cs := newTestServer(t, newLimitToolHandlers(svc))

	res, err := cs.CallTool(ctx, &mcpsdk.CallToolParams{
		Name:      "query_topology",
		Arguments: map[string]any{"label": "Device", "limit": 1_000_000},
	})
	require.NoError(t, err)
	require.False(t, res.IsError, "content=%v", res.Content)

	var out QueryTopologyOutput
	extractStructuredOutput(t, res.StructuredContent, &out)
	require.Equal(t, service.MaxTopologyLimit, out.Count)
	require.Len(t, out.Nodes, service.MaxTopologyLimit)
}

// newLimitToolHandlers 装配只接通 query_topology 所需依赖的工具处理器。
func newLimitToolHandlers(analysisSvc analysisService) *toolHandlers {
	return &toolHandlers{
		analysisSvc: analysisSvc,
		snapshotSvc: &mockSnapshotService{},
		syncSvc:     &mockSyncService{},
		deviceSvc:   &mockDeviceService{},
	}
}
