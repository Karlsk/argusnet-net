package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

// 规范 07-3 列出的五条链路，在默认的 PGMemoryGraph 驱动下逐条走通。本文件是前四段：
// 健康检查、全量同步、拓扑查询、快照与对比。Batfish 导出见 pgmemory_chains_batfish_test.go，
// 爆炸半径和读链路的锁行为见 pgmemory_chains_blast_test.go。
//
// mock 数据（testdata/mock_netbox）同步之后是一串三台设备：SN12345 ← SN12346 ← SN12347，
// 外加 12 个接口、3 个 ISIS 会话、2 条链路和 1 个切片，共 21 个节点、21 条关系。

const (
	chainBefore = "chain-before"
	chainAfter  = "chain-after"
	chainSnap   = "chain-snap"

	// chainSnapDesc 是每份快照的描述。
	chainSnapDesc = "07-3 chain"

	// chainMockTotal 是 mock 数据同步之后的节点数和关系数，补上一台单挂设备之后是 chainLiveTotal。
	chainMockTotal = 21
	chainLiveTotal = 23
)

// mock 数据里的设备与链路，URI 即归一化之后的稳定标识。
var (
	chainMockDevices = []string{"device:SN12345", "device:SN12346", "device:SN12347"}
	chainLiveDevices = []string{"device:SN12345", "device:SN12346", "device:SN12347", chainAddedDevice}
	chainMockLinks   = []string{"link:LINK-001", "link:LINK-002"}
)

// ─── 健康检查与全量同步 ──────────────────────────────────────────────────────────

// TestPGMemoryChains_Health 健康检查不依赖任何外部系统，也不走统一信封。
func TestPGMemoryChains_Health(t *testing.T) {
	env := newChainEnv(t)

	resp := env.do(t, http.MethodGet, "/health", nil)

	require.Equal(t, http.StatusOK, resp.status, string(resp.body))
	var body map[string]string
	decodeJSON(t, resp.body, &body)
	require.Equal(t, "ok", body["status"])
	require.Equal(t, "v2.0.0", body["version"])
	_, err := time.Parse(time.RFC3339, body["timestamp"])
	require.NoError(t, err, body["timestamp"])
	require.NotContains(t, body, "code")
}

// chainSyncResult 是 POST /api/v1/sync 响应里用到的计数。
type chainSyncResult struct {
	NodesCreated     int `json:"nodes_created"`
	RelationsCreated int `json:"relations_created"`
	OrphanEdges      int `json:"orphan_edges_skipped"`
}

// newSyncedChainEnv 装配环境并通过路由做一次全量同步，断言规模与 mock 数据一致。
func newSyncedChainEnv(t *testing.T) *chainEnv {
	t.Helper()
	env := newChainEnv(t)
	var out chainSyncResult
	decodeJSON(t, requireOK(t, env.do(t, http.MethodPost, "/api/v1/sync", nil), http.StatusOK), &out)
	require.Equal(t, chainSyncResult{NodesCreated: chainMockTotal, RelationsCreated: chainMockTotal}, out)
	return env
}

// TestPGMemoryChains_Sync 全量同步走完 Connector → Normalizer → Assembler → PGMemoryGraph 整条管线，
// 同步前图是空的、同步后是完整的 mock 数据；再同步一次规模不变。
func TestPGMemoryChains_Sync(t *testing.T) {
	env := newChainEnv(t)

	require.Empty(t, env.topology(t, "label=Device").uris(), "同步之前图里没有设备")

	var first, second chainSyncResult
	decodeJSON(t, requireOK(t, env.do(t, http.MethodPost, "/api/v1/sync", nil), http.StatusOK), &first)
	decodeJSON(t, requireOK(t, env.do(t, http.MethodPost, "/api/v1/sync", nil), http.StatusOK), &second)

	require.Equal(t, chainSyncResult{NodesCreated: chainMockTotal, RelationsCreated: chainMockTotal}, first)
	require.Equal(t, first, second, "重复同步是一次等价的替换")
	require.Equal(t, chainMockDevices, env.topology(t, "label=Device").uris())
	require.Equal(t, chainMockLinks, env.topology(t, "label=Link").uris())
}

// ─── 拓扑 ──────────────────────────────────────────────────────────────────────

// chainTopology 是 /api/v1/topology 响应里用到的字段。
type chainTopology struct {
	Nodes    []chainNode `json:"nodes"`
	Count    int         `json:"count"`
	Snapshot string      `json:"snapshot"`
	Offset   int         `json:"offset"`
}

// chainNode 是拓扑节点里用到的字段。出向关系会并入节点属性，所以这里只声明要断言的那一条。
type chainNode struct {
	URI        string   `json:"uri"`
	Labels     []string `json:"_labels"`
	Hostname   string   `json:"hostname"`
	ConnectsTo string   `json:"CONNECTS_TO"`
}

func (p chainTopology) uris() []string {
	out := make([]string, len(p.Nodes))
	for i, n := range p.Nodes {
		out[i] = n.URI
	}
	return out
}

func (e *chainEnv) topology(t *testing.T, query string) chainTopology {
	t.Helper()
	var page chainTopology
	decodeJSON(t, requireOK(t, e.do(t, http.MethodGet, "/api/v1/topology?"+query, nil), http.StatusOK), &page)
	return page
}

func TestPGMemoryChains_Topology(t *testing.T) {
	t.Run("同步之后 default 图可查", func(t *testing.T) {
		env := newSyncedChainEnv(t)

		page := env.topology(t, "label=Device")

		require.Equal(t, chainMockDevices, page.uris())
		require.Equal(t, 3, page.Count)
		require.Empty(t, page.Snapshot, "不带 snapshot 参数时不回显快照名")
		require.Zero(t, page.Offset, "offset 为 0 时不下发该字段")
		core, edge := page.Nodes[0], page.Nodes[1]
		require.Equal(t, []string{"Resource", "Device"}, core.Labels)
		require.Equal(t, "Router_Core_01", core.Hostname)
		require.Empty(t, core.ConnectsTo, "核心设备没有出向的 CONNECTS_TO")
		// 出向关系并入节点属性，前端据此画线
		require.Equal(t, chainSource, edge.ConnectsTo)
	})

	t.Run("label 缺省为 Device", func(t *testing.T) {
		env := newSyncedChainEnv(t)

		require.Equal(t, chainMockDevices, env.topology(t, "").uris())
	})

	t.Run("label 换成别的实体同样可查", func(t *testing.T) {
		env := newSyncedChainEnv(t)

		require.Equal(t, chainMockLinks, env.topology(t, "label=Link").uris())
	})

	t.Run("limit 和 offset 按 URI 升序分页", func(t *testing.T) {
		env := newSyncedChainEnv(t)

		first := env.topology(t, "label=Device&limit=2")
		second := env.topology(t, "label=Device&limit=2&offset=2")

		require.Equal(t, chainMockDevices[:2], first.uris())
		require.Equal(t, 2, first.Count)
		require.Equal(t, chainMockDevices[2:], second.uris())
		require.Equal(t, 1, second.Count, "count 是本页的节点数")
		require.Equal(t, 2, second.Offset)
	})

	t.Run("snapshot 参数读的是快照库而不是 default", func(t *testing.T) {
		env := newSyncedChainEnv(t)
		env.createSnapshot(t, chainSnap)
		env.attachEdgeDevice(t)

		live := env.topology(t, "label=Device")
		snap := env.topology(t, "label=Device&snapshot="+chainSnap)

		require.Equal(t, chainLiveDevices, live.uris())
		require.Equal(t, chainMockDevices, snap.uris(), "快照里还是补设备之前的状态")
		require.Equal(t, chainSnap, snap.Snapshot)
	})
}

// ─── 快照与对比 ────────────────────────────────────────────────────────────────

// chainSnapshot 是创建和列出快照的响应里用到的字段。
type chainSnapshot struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	NodeCount   int    `json:"node_count"`
	RelCount    int    `json:"rel_count"`
}

// chainDiffCounts 是 /api/v1/snapshot/diff 的六个计数。
type chainDiffCounts struct {
	AddedNodes   int `json:"added_nodes"`
	RemovedNodes int `json:"removed_nodes"`
	AddedRels    int `json:"added_rels"`
	RemovedRels  int `json:"removed_rels"`
	ChangedNodes int `json:"changed_nodes"`
	ChangedRels  int `json:"changed_rels"`
}

// chainDiff 是 /api/v1/snapshot/diff 响应里用到的字段。
type chainDiff struct {
	chainDiffCounts
	AddedNodesDetail   []assembler.Node     `json:"added_nodes_detail"`
	RemovedNodesDetail []assembler.Node     `json:"removed_nodes_detail"`
	AddedRelsDetail    []assembler.Relation `json:"added_rels_detail"`
	RemovedRelsDetail  []assembler.Relation `json:"removed_rels_detail"`
}

// 两份快照之间差的正是补上去的那台单挂设备：两个节点、两条关系。
var (
	chainAddedNodeURIs = []string{chainAddedDevice, chainAddedInterface}
	chainAddedRelKeys  = []string{
		"CONNECTS_TO:device:SN12348->device:SN12345",
		"HAS_INTERFACE:device:SN12348->iface:SN12348_GE1/0/1",
	}
)

func (e *chainEnv) createSnapshot(t *testing.T, name string) chainSnapshot {
	t.Helper()
	body := []byte(`{"name":"` + name + `","description":"` + chainSnapDesc + `"}`)
	var snap chainSnapshot
	decodeJSON(t, requireOK(t, e.do(t, http.MethodPost, "/api/v1/snapshot", body), http.StatusCreated), &snap)
	return snap
}

func (e *chainEnv) diff(t *testing.T, a, b string) chainDiff {
	t.Helper()
	var diff chainDiff
	decodeJSON(t, requireOK(t, e.do(t, http.MethodGet,
		"/api/v1/snapshot/diff?a="+a+"&b="+b, nil), http.StatusOK), &diff)
	return diff
}

// snapshotPair 同步之后拍 before 快照，补一台单挂设备，再拍 after 快照。
func snapshotPair(t *testing.T) *chainEnv {
	t.Helper()
	env := newSyncedChainEnv(t)
	env.createSnapshot(t, chainBefore)
	env.attachEdgeDevice(t)
	env.createSnapshot(t, chainAfter)
	return env
}

// nodeURIs 返回节点列表的 URI，升序。对比结果里的列表顺序不保证，这里统一排好再比。
func nodeURIs(nodes []assembler.Node) []string {
	out := make([]string, len(nodes))
	for i, n := range nodes {
		out[i] = n.URI
	}
	slices.Sort(out)
	return out
}

// relKeys 返回关系的“类型:起点->终点”，升序。
func relKeys(rels []assembler.Relation) []string {
	out := make([]string, len(rels))
	for i, r := range rels {
		out[i] = r.Type + ":" + r.From + "->" + r.To
	}
	slices.Sort(out)
	return out
}

// nodeProps 把节点列表变成 URI 到属性的映射。
func nodeProps(nodes []assembler.Node) map[string]map[string]any {
	out := make(map[string]map[string]any, len(nodes))
	for _, n := range nodes {
		out[n.URI] = n.Props
	}
	return out
}

func TestPGMemoryChains_SnapshotDiff(t *testing.T) {
	t.Run("快照记录创建那一刻的图", func(t *testing.T) {
		env := newSyncedChainEnv(t)

		before := env.createSnapshot(t, chainBefore)
		env.attachEdgeDevice(t)
		after := env.createSnapshot(t, chainAfter)

		require.Equal(t, chainSnapshot{Name: chainBefore, Description: chainSnapDesc,
			NodeCount: chainMockTotal, RelCount: chainMockTotal}, before)
		require.Equal(t, chainSnapshot{Name: chainAfter, Description: chainSnapDesc,
			NodeCount: chainLiveTotal, RelCount: chainLiveTotal}, after)
	})

	t.Run("后加的设备和接口被识别为新增", func(t *testing.T) {
		diff := snapshotPair(t).diff(t, chainBefore, chainAfter)

		require.Equal(t, chainDiffCounts{AddedNodes: 2, AddedRels: 2}, diff.chainDiffCounts)
		require.Equal(t, chainAddedNodeURIs, nodeURIs(diff.AddedNodesDetail))
		require.Equal(t, chainAddedRelKeys, relKeys(diff.AddedRelsDetail))
		require.Equal(t, "Router_Edge_02", nodeProps(diff.AddedNodesDetail)[chainAddedDevice]["hostname"])
	})

	t.Run("调换方向就是删除", func(t *testing.T) {
		diff := snapshotPair(t).diff(t, chainAfter, chainBefore)

		require.Equal(t, chainDiffCounts{RemovedNodes: 2, RemovedRels: 2}, diff.chainDiffCounts)
		require.Equal(t, chainAddedNodeURIs, nodeURIs(diff.RemovedNodesDetail))
		require.Equal(t, chainAddedRelKeys, relKeys(diff.RemovedRelsDetail))
	})

	t.Run("自己和自己比没有差异", func(t *testing.T) {
		diff := snapshotPair(t).diff(t, chainBefore, chainBefore)

		require.Equal(t, chainDiffCounts{}, diff.chainDiffCounts)
		require.Empty(t, diff.AddedNodesDetail)
		require.Empty(t, diff.RemovedNodesDetail)
		require.Empty(t, diff.AddedRelsDetail)
		require.Empty(t, diff.RemovedRelsDetail)
	})

	t.Run("快照列表里能看到两份快照", func(t *testing.T) {
		env := snapshotPair(t)
		var out struct {
			Snapshots []chainSnapshot `json:"snapshots"`
		}
		decodeJSON(t, requireOK(t, env.do(t, http.MethodGet, "/api/v1/snapshot", nil), http.StatusOK), &out)

		slices.SortFunc(out.Snapshots, func(a, b chainSnapshot) int { return strings.Compare(a.Name, b.Name) })
		require.Equal(t, []chainSnapshot{
			{Name: chainAfter, Description: chainSnapDesc, NodeCount: chainLiveTotal, RelCount: chainLiveTotal},
			{Name: chainBefore, Description: chainSnapDesc, NodeCount: chainMockTotal, RelCount: chainMockTotal},
		}, out.Snapshots)
	})
}
