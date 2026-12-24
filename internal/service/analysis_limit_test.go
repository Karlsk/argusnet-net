package service

import (
	"context"
	"fmt"
	"math"
	"testing"

	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/snapshot"
)

// 07-4：拓扑查询的 limit 上限。上限只加在服务层——REST 的三个入口和 MCP 的 query_topology 都经过
// QueryTopologyPaged；驱动层保持不限（limit 0 取全量），Batfish 导出靠它取整张图。

// TestTopologyLimit_DocumentedValues 钉住默认值和上限这两个定下来的产品取值：
// MCP 工具描述、前端“最大节点数”的输入上限都按这两个数写，改值时这里必须一起过一遍。
func TestTopologyLimit_DocumentedValues(t *testing.T) {
	require.Equal(t, 100, DefaultTopologyLimit, "默认值")
	require.Equal(t, 2000, MaxTopologyLimit, "上限")
}

// limitRecorderGraphDB 记录每次 ListNodes 收到的 offset 和 limit，用来断言传到驱动层的值。
type limitRecorderGraphDB struct {
	mockGraphDB
	limits  []int
	offsets []int
}

func (g *limitRecorderGraphDB) ListNodes(_ context.Context, _ string, _ string, offset, limit int) ([]assembler.Node, int, error) {
	g.limits = append(g.limits, limit)
	g.offsets = append(g.offsets, offset)
	return g.listNodesResult, len(g.listNodesResult), nil
}

// topologyLimitCases 是 limit 的归一结果：不大于 0 取默认值，超过上限按上限，其余原样。
var topologyLimitCases = []struct {
	name string
	in   int
	want int
}{
	{"未给出", 0, DefaultTopologyLimit},
	{"负数", -1, DefaultTopologyLimit},
	{"最小整数", math.MinInt, DefaultTopologyLimit},
	{"下界", 1, 1},
	{"默认值", DefaultTopologyLimit, DefaultTopologyLimit},
	{"上限", MaxTopologyLimit, MaxTopologyLimit},
	{"上限加一", MaxTopologyLimit + 1, MaxTopologyLimit},
	{"百万", 1_000_000, MaxTopologyLimit},
	{"最大整数", math.MaxInt, MaxTopologyLimit},
}

func TestAnalysisService_TopologyLimitClamp(t *testing.T) {
	entries := []struct {
		name string
		call func(svc *AnalysisService, limit int) error
	}{
		{"QueryTopology", func(svc *AnalysisService, limit int) error {
			_, err := svc.QueryTopology(context.Background(), "Device", limit)
			return err
		}},
		{"QueryTopologyWithSnapshot", func(svc *AnalysisService, limit int) error {
			_, err := svc.QueryTopologyWithSnapshot(context.Background(), "default", "Device", limit)
			return err
		}},
		{"QueryTopologyPaged", func(svc *AnalysisService, limit int) error {
			_, err := svc.QueryTopologyPaged(context.Background(), "default", "Device", limit, 0)
			return err
		}},
	}
	for _, entry := range entries {
		for _, tc := range topologyLimitCases {
			t.Run(entry.name+"/"+tc.name, func(t *testing.T) {
				gdb := &limitRecorderGraphDB{}
				svc := NewAnalysisService(gdb, snapshot.NewGraphLock())

				require.NoError(t, entry.call(svc, tc.in))
				require.Equal(t, []int{tc.want}, gdb.limits, "传到驱动层的 limit")
			})
		}
	}
}

// limitTestDevices 返回 n 台设备，URI 为 device:SN00001 起；URI 升序即编号升序，便于断言截断位置。
func limitTestDevices(n int) []assembler.Node {
	nodes := make([]assembler.Node, n)
	for i := range nodes {
		serial := fmt.Sprintf("SN%05d", i+1)
		nodes[i] = assembler.Node{
			Labels: []string{"Resource", "Device"},
			URI:    "device:" + serial,
			Props:  map[string]any{"serial_number": serial, "hostname": "Router_" + serial},
		}
	}
	return nodes
}

// TestAnalysisService_TopologyLimitRealGraph 用真实的 PGMemoryGraph 放上限还多的设备：
// 在线图和快照都被截到上限、截断不丢数据（从上限处翻页仍能取到剩下的）、超大 limit 配 offset 不再溢出，
// 驱动层自己不做钳制。
func TestAnalysisService_TopologyLimitRealGraph(t *testing.T) {
	const (
		total    = MaxTopologyLimit + 501
		snapName = "snap-big"
	)
	const firstURI = "device:SN00001"
	deviceURI := func(n int) string { return fmt.Sprintf("device:SN%05d", n) }
	cappedURI, tailURI := deviceURI(MaxTopologyLimit), deviceURI(total)
	ctx := context.Background()
	nodes := limitTestDevices(total)
	gdb := newTestPGMemoryGraph(t, "default", nodes, nil)
	lock := snapshot.NewGraphLock()
	mgr := snapshot.NewSnapshotManager(gdb, lock, "", 2,
		snapshot.WithSnapshotRepository(repository.NewMemSnapshotRepository()))
	_, err := mgr.CreateFromData(ctx, snapName, nodes, nil)
	require.NoError(t, err)
	svc := NewAnalysisService(gdb, lock, WithAnalysisSnapshotManager(mgr))

	online, err := svc.QueryTopology(ctx, "Device", math.MaxInt)
	require.NoError(t, err)
	require.Equal(t, MaxTopologyLimit, online.Count)
	require.Equal(t, firstURI, online.Nodes[0]["uri"])
	require.Equal(t, cappedURI, online.Nodes[MaxTopologyLimit-1]["uri"])

	tail, err := svc.QueryTopologyPaged(ctx, "default", "Device", math.MaxInt, MaxTopologyLimit)
	require.NoError(t, err)
	require.Equal(t, total-MaxTopologyLimit, tail.Count, "上限之后的数据要能翻页取到")
	require.Equal(t, fmt.Sprintf("device:SN%05d", MaxTopologyLimit+1), tail.Nodes[0]["uri"])
	require.Equal(t, tailURI, tail.Nodes[tail.Count-1]["uri"])

	shifted, err := svc.QueryTopologyPaged(ctx, "default", "Device", math.MaxInt, 1)
	require.NoError(t, err, "超大 limit 加 offset 不能溢出")
	require.Equal(t, MaxTopologyLimit, shifted.Count)
	require.Equal(t, "device:SN00002", shifted.Nodes[0]["uri"])

	fromSnap, err := svc.QueryTopologyWithSnapshot(ctx, snapName, "Device", math.MaxInt)
	require.NoError(t, err)
	require.Equal(t, MaxTopologyLimit, fromSnap.Count)
	require.Equal(t, firstURI, fromSnap.Nodes[0]["uri"])

	// 驱动层保持不限：Batfish 导出用 limit 0 取整张图，上限不能下沉到这里。
	all, totalInDB, err := gdb.ListNodes(ctx, "default", "Device", 0, 0)
	require.NoError(t, err)
	require.Equal(t, total, totalInDB)
	require.Len(t, all, total)
	uncapped, _, err := gdb.ListNodes(ctx, "default", "Device", 0, total+1)
	require.NoError(t, err)
	require.Len(t, uncapped, total, "驱动层不按上限截断")
}
