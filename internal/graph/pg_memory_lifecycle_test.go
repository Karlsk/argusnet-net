// Package graph 封装图数据库驱动层。
// pg_memory_lifecycle_test.go 覆盖 PGMemoryGraph 的生命周期语义：LRU 淘汰与懒加载、簿记一致性、
// DiffDBs 目标保护，以及"热视图（内存）必须与冷视图（仅从存储加载）一致"这一驱动的核心不变量。
package graph

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

// ---------------------------------------------------------------------------
// 辅助函数
// ---------------------------------------------------------------------------

// newStoredGraph 基于同一个有状态存储替身创建驱动实例；新实例等价于进程重启后的冷启动。
func newStoredGraph(ctx context.Context, t *testing.T, store *memStore, maxActiveDBs int) *pgMemoryGraph {
	t.Helper()
	pgMem, err := newPGMemoryGraphWithStore(ctx, store, maxActiveDBs)
	require.NoError(t, err)
	return pgMem
}

func nodeURI(prefix string, i int) string {
	return fmt.Sprintf("%s-n%d", prefix, i)
}

// chainNodes 生成 prefix-n0..prefix-n(n-1) 的节点，属性同时包含标量、数组与嵌套对象以覆盖 JSONB 往返。
func chainNodes(prefix string, n int) []assembler.Node {
	nodes := make([]assembler.Node, 0, n)
	for i := range n {
		nodes = append(nodes, assembler.Node{
			Labels: []string{"Resource", "Device"},
			URI:    nodeURI(prefix, i),
			Props: map[string]any{
				"name": nodeURI(prefix, i),
				"seq":  i,
				"up":   i%2 == 0,
				"tags": []string{"edge", "core"},
				"meta": map[string]any{"idx": i, "site": "lab-1"},
			},
		})
	}
	return nodes
}

// chainRels 用 LINK 把 chainNodes 生成的节点首尾相连。
func chainRels(prefix string, n int) []assembler.Relation {
	rels := make([]assembler.Relation, 0, max(n-1, 0))
	for i := range n - 1 {
		rels = append(rels, assembler.Relation{
			Type:  "LINK",
			From:  nodeURI(prefix, i),
			To:    nodeURI(prefix, i+1),
			Props: map[string]any{"cost": i, "meta": map[string]any{"idx": i}},
		})
	}
	return rels
}

// graphFingerprint 返回逻辑 DB 完整图的规范化指纹（断言失败即终止测试）。
func graphFingerprint(ctx context.Context, t *testing.T, g GraphDB, db string) string {
	t.Helper()
	fp, err := fingerprint(ctx, g, db)
	require.NoError(t, err)
	return fp
}

// fingerprint 返回逻辑 DB 完整图的规范化指纹。数值经 JSON 往返归一（模拟 JSONB 重载后的 float64），
// 忽略仅作 Cypher 索引提示、不落库的 FromLabel/ToLabel，空属性统一表示为 {}。
func fingerprint(ctx context.Context, g GraphDB, db string) (string, error) {
	model, err := g.GetFullGraph(ctx, db)
	if err != nil {
		return "", err
	}

	out := struct {
		Nodes []map[string]any `json:"nodes"`
		Rels  []map[string]any `json:"rels"`
	}{Nodes: []map[string]any{}, Rels: []map[string]any{}}
	for _, n := range model.Nodes {
		out.Nodes = append(out.Nodes, map[string]any{
			"uri":    n.URI,
			"labels": append([]string{}, n.Labels...),
			"props":  canonicalProps(n.Props),
		})
	}
	for _, r := range model.Relations {
		out.Rels = append(out.Rels, map[string]any{
			"type":  r.Type,
			"from":  r.From,
			"to":    r.To,
			"props": canonicalProps(r.Props),
		})
	}

	raw, err := json.Marshal(out)
	if err != nil {
		return "", err
	}
	var generic any
	if err := json.Unmarshal(raw, &generic); err != nil {
		return "", err
	}
	raw, err = json.Marshal(generic)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func canonicalProps(props map[string]any) map[string]any {
	if len(props) == 0 {
		return map[string]any{}
	}
	return props
}

func fingerprints(ctx context.Context, t *testing.T, g GraphDB, dbs []string) map[string]string {
	t.Helper()
	out := make(map[string]string, len(dbs))
	for _, db := range dbs {
		out[db] = graphFingerprint(ctx, t, g, db)
	}
	return out
}

// residentDBs 返回当前驻留内存的逻辑 DB 名（已排序）。
func residentDBs(pgMem *pgMemoryGraph) []string {
	pgMem.mu.RLock()
	defer pgMem.mu.RUnlock()
	return slices.Sorted(maps.Keys(pgMem.dbs))
}

// lruTrackedDBs 返回仍在 LRU 簿记中的逻辑 DB 名（已排序，不含 default）。
func lruTrackedDBs(pgMem *pgMemoryGraph) []string {
	pgMem.lruMu.Lock()
	defer pgMem.lruMu.Unlock()
	return slices.Sorted(maps.Keys(pgMem.lastAccess))
}

func setAccessTime(pgMem *pgMemoryGraph, name string, at time.Time) {
	pgMem.lruMu.Lock()
	pgMem.lastAccess[name] = at
	pgMem.lruMu.Unlock()
}

func nodeURIs(nodes []assembler.Node) []string {
	out := make([]string, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, n.URI)
	}
	return out
}

// relKeys 把关系列表折叠成 type|from|to，便于忽略属性副本做断言。
func relKeys(rels []assembler.Relation) []string {
	out := make([]string, 0, len(rels))
	for _, r := range rels {
		out = append(out, r.Type+"|"+r.From+"|"+r.To)
	}
	return out
}

// ---------------------------------------------------------------------------
// LRU 淘汰与懒加载
// ---------------------------------------------------------------------------

func TestPGMemoryGraph_LRUEvictionAndLazyReload(t *testing.T) {
	ctx := t.Context()
	store := newMemStore()
	pgMem := newStoredGraph(ctx, t, store, 2)
	// 启动预热只会读取 default 一次；其余逻辑库在首次访问时才懒加载
	const preheats = 1
	require.Equal(t, preheats, store.loadCount("default"))

	names := []string{"snap-1", "snap-2", "snap-3", "snap-4"}
	want := make(map[string]string, len(names)+3)
	for _, name := range names {
		require.NoError(t, pgMem.BulkCreate(ctx, name, chainNodes(name+"-node", 5), chainRels(name+"-node", 5)))
		want[name] = graphFingerprint(ctx, t, pgMem, name)
	}

	// 容量 2：只保留最近写入的两个快照，簿记与驻留集保持一致
	require.Equal(t, []string{"snap-3", "snap-4"}, residentDBs(pgMem))
	require.Equal(t, []string{"snap-3", "snap-4"}, lruTrackedDBs(pgMem))
	require.Equal(t, 0, store.loadCount("snap-1"))

	// 被淘汰的快照再次读取时从存储懒加载，内容与淘汰前一致；最久未用的 snap-3 被挤出
	require.Equal(t, want["snap-1"], graphFingerprint(ctx, t, pgMem, "snap-1"))
	require.Equal(t, 1, store.loadCount("snap-1"))
	require.Equal(t, []string{"snap-1", "snap-4"}, residentDBs(pgMem))
	require.Equal(t, []string{"snap-1", "snap-4"}, lruTrackedDBs(pgMem))

	// default 常驻：不占容量、不进 LRU，写入更多快照后仍无需重载
	require.NoError(t, pgMem.BulkCreate(ctx, "default", chainNodes("device", 3), chainRels("device", 3)))
	want["default"] = graphFingerprint(ctx, t, pgMem, "default")
	for _, name := range []string{"snap-5", "snap-6"} {
		require.NoError(t, pgMem.BulkCreate(ctx, name, chainNodes(name+"-node", 5), chainRels(name+"-node", 5)))
		want[name] = graphFingerprint(ctx, t, pgMem, name)
	}
	require.Equal(t, []string{"default", "snap-5", "snap-6"}, residentDBs(pgMem))
	require.Equal(t, []string{"snap-5", "snap-6"}, lruTrackedDBs(pgMem))
	require.Equal(t, preheats, store.loadCount("default"), "default must never be reloaded")

	// 读取会刷新最近使用时间：刚被读过的快照不会被淘汰
	now := time.Now()
	setAccessTime(pgMem, "snap-5", now.Add(-2*time.Minute))
	setAccessTime(pgMem, "snap-6", now.Add(-1*time.Minute))
	require.Equal(t, want["snap-5"], graphFingerprint(ctx, t, pgMem, "snap-5"))
	require.Equal(t, 0, store.loadCount("snap-6"))

	require.Equal(t, want["snap-1"], graphFingerprint(ctx, t, pgMem, "snap-1"))
	require.Equal(t, []string{"default", "snap-1", "snap-5"}, residentDBs(pgMem))

	// snap-6 被淘汰后首次从存储加载，内容不变
	require.Equal(t, want["snap-6"], graphFingerprint(ctx, t, pgMem, "snap-6"))
	require.Equal(t, 1, store.loadCount("snap-6"))

	// 冷启动实例（进程重启）从存储加载出的内容与热视图逐一相同，default 在启动时已预热
	cold := newStoredGraph(ctx, t, store, 2)
	preheated := store.loadCount("default")
	for _, name := range slices.Sorted(maps.Keys(want)) {
		require.Equal(t, want[name], graphFingerprint(ctx, t, pgMem, name), "hot view of %s drifted", name)
		require.Equal(t, want[name], graphFingerprint(ctx, t, cold, name), "cold view of %s drifted", name)
	}
	require.Equal(t, preheated, store.loadCount("default"), "default must be preheated at startup")
}

// LRU 簿记必须与驻留集同步：逻辑 DB 以任何方式离开内存后都不能留下残留条目。
func TestPGMemoryGraph_LRUClearedWhenDBLeavesMemory(t *testing.T) {
	t.Run("delete_by_uris_empties_db", func(t *testing.T) {
		ctx := t.Context()
		pgMem := newStoredGraph(ctx, t, newMemStore(), 3)
		require.NoError(t, pgMem.BulkCreate(ctx, "snap-a", chainNodes("a", 2), chainRels("a", 2)))
		require.NoError(t, pgMem.BulkCreate(ctx, "snap-b", chainNodes("b", 2), nil))
		require.Equal(t, []string{"snap-a", "snap-b"}, lruTrackedDBs(pgMem))

		require.NoError(t, pgMem.DeleteByURIs(ctx, "snap-a", []string{"a-n0", "a-n1"}))

		has, err := pgMem.HasDB(ctx, "snap-a")
		require.NoError(t, err)
		require.False(t, has)
		require.Equal(t, []string{"snap-b"}, residentDBs(pgMem))
		require.Equal(t, []string{"snap-b"}, lruTrackedDBs(pgMem))
	})

	t.Run("delete_relations_empties_db", func(t *testing.T) {
		ctx := t.Context()
		pgMem := newStoredGraph(ctx, t, newMemStore(), 3)
		rels := chainRels("r", 2)
		require.NoError(t, pgMem.BulkCreate(ctx, "snap-rel", nil, rels))
		require.Equal(t, []string{"snap-rel"}, lruTrackedDBs(pgMem))

		require.NoError(t, pgMem.DeleteRelations(ctx, "snap-rel", rels))

		require.Empty(t, residentDBs(pgMem))
		require.Empty(t, lruTrackedDBs(pgMem))
	})

	t.Run("clone_empty_source_clears_target", func(t *testing.T) {
		ctx := t.Context()
		store := newMemStore()
		pgMem := newStoredGraph(ctx, t, store, 3)
		require.NoError(t, pgMem.BulkCreate(ctx, "snap-a", chainNodes("a", 2), chainRels("a", 2)))
		require.Equal(t, []string{"snap-a"}, lruTrackedDBs(pgMem))

		require.NoError(t, pgMem.CloneDB(ctx, "snap-missing", "snap-a"))

		for _, g := range []*pgMemoryGraph{pgMem, newStoredGraph(ctx, t, store, 3)} {
			has, err := g.HasDB(ctx, "snap-a")
			require.NoError(t, err)
			require.False(t, has)
		}
		require.Empty(t, residentDBs(pgMem))
		require.Empty(t, lruTrackedDBs(pgMem))
	})
}

// 容量紧张时 DiffDBs 仍须给出真实差异：两次懒加载之间目标不能被 LRU 淘汰成"空库"。
func TestPGMemoryGraph_DiffDBsKeepsBothTargetsLoaded(t *testing.T) {
	ctx := t.Context()
	store := newMemStore()
	pgMem := newStoredGraph(ctx, t, store, 1)

	require.NoError(t, pgMem.BulkCreate(ctx, "snap-a", chainNodes("a", 3), chainRels("a", 3)))

	// snap-b：a-n0 属性变化、a-n1 删除、a-n3 新增
	nodesB := chainNodes("a", 4)
	nodesB[0].Props["seq"] = 100
	nodesB[0].Props["meta"] = map[string]any{"idx": 100, "site": "lab-1"}
	nodesB = slices.Delete(nodesB, 1, 2)
	require.NoError(t, pgMem.BulkCreate(ctx, "snap-b", nodesB, chainRels("a", 4)[2:]))

	// 容量 1：写入第三个快照后，两个对比目标都不在内存
	require.NoError(t, pgMem.BulkCreate(ctx, "snap-c", chainNodes("c", 2), nil))
	require.Equal(t, []string{"snap-c"}, residentDBs(pgMem))

	diff, err := pgMem.DiffDBs(ctx, "snap-a", "snap-b")
	require.NoError(t, err)
	require.Equal(t, []string{"a-n3"}, nodeURIs(diff.AddedNodes))
	require.Equal(t, []string{"a-n1"}, nodeURIs(diff.RemovedNodes))
	require.Equal(t, []string{"a-n0"}, nodeURIs(changedNodes(diff)))
	require.Equal(t, []string{"LINK|a-n2|a-n3"}, relKeys(diff.AddedRels))
	require.Len(t, diff.RemovedRels, 2)
	require.Empty(t, diff.ChangedRels)
	require.ElementsMatch(t, []string{"snap-a", "snap-b"}, residentDBs(pgMem))

	// 与不存在的逻辑 DB 对比等价于对比空库，不报错也不会把空库留在内存
	diff, err = pgMem.DiffDBs(ctx, "snap-a", "snap-missing")
	require.NoError(t, err)
	require.Equal(t, []string{"a-n0", "a-n1", "a-n2"}, nodeURIs(diff.RemovedNodes))
	require.Empty(t, diff.AddedNodes)
	require.NotContains(t, residentDBs(pgMem), "snap-missing")
}

func changedNodes(diff *GraphDiff) []assembler.Node {
	out := make([]assembler.Node, 0, len(diff.ChangedNodes))
	for _, n := range diff.ChangedNodes {
		out = append(out, assembler.Node{URI: n.URI})
	}
	return out
}

// 每种写操作成功后，内存视图都必须与"仅从存储加载"的冷视图一致，包含 LRU 淘汰后的重载。
func TestPGMemoryGraph_EveryWriteKeepsHotViewReloadable(t *testing.T) {
	ctx := t.Context()
	store := newMemStore()
	pgMem := newStoredGraph(ctx, t, store, 2)
	dbs := []string{"default", "snap-a", "snap-b"}

	steps := []struct {
		name string
		run  func(ctx context.Context, g GraphDB) error
	}{
		{"bulk_create_default", func(ctx context.Context, g GraphDB) error {
			return g.BulkCreate(ctx, "default", chainNodes("dev", 6), chainRels("dev", 6))
		}},
		{"clone_to_snapshot", func(ctx context.Context, g GraphDB) error {
			return g.CloneDB(ctx, "default", "snap-a")
		}},
		{"upsert_merges_existing", func(ctx context.Context, g GraphDB) error {
			return g.Upsert(ctx, "snap-a",
				[]assembler.Node{{Labels: []string{"Device"}, URI: "dev-n0", Props: map[string]any{
					"seq": 100, "meta": map[string]any{"site": "lab-2"},
				}}},
				[]assembler.Relation{{Type: "LINK", From: "dev-n0", To: "dev-n1", Props: map[string]any{"cost": 100}}},
			)
		}},
		{"upsert_creates_db", func(ctx context.Context, g GraphDB) error {
			return g.Upsert(ctx, "snap-b", chainNodes("b", 3), chainRels("b", 3))
		}},
		{"upsert_without_labels_and_props", func(ctx context.Context, g GraphDB) error {
			return g.Upsert(ctx, "snap-b",
				[]assembler.Node{{URI: "bare:node"}},
				[]assembler.Relation{{Type: "PEER", From: "bare:node", To: "b-n0"}},
			)
		}},
		{"delete_relations", func(ctx context.Context, g GraphDB) error {
			return g.DeleteRelations(ctx, "snap-a", []assembler.Relation{{Type: "LINK", From: "dev-n1", To: "dev-n2"}})
		}},
		{"delete_by_uris_cascades", func(ctx context.Context, g GraphDB) error {
			return g.DeleteByURIs(ctx, "snap-a", []string{"dev-n2", "dev-n3"})
		}},
		{"bulk_replace_with_dangling_edge", func(ctx context.Context, g GraphDB) error {
			rels := append(chainRels("x", 4), assembler.Relation{Type: "PEER", From: "x-n3", To: "missing:node"})
			return g.BulkCreate(ctx, "snap-a", chainNodes("x", 4), rels)
		}},
		{"clone_overwrites_target", func(ctx context.Context, g GraphDB) error {
			return g.CloneDB(ctx, "snap-a", "snap-b")
		}},
		{"clear_db", func(ctx context.Context, g GraphDB) error {
			return g.ClearDB(ctx, "snap-b")
		}},
		{"clone_empty_source_clears_target", func(ctx context.Context, g GraphDB) error {
			return g.CloneDB(ctx, "snap-b", "default")
		}},
	}

	for _, step := range steps {
		require.NoError(t, step.run(ctx, pgMem), step.name)

		hot := fingerprints(ctx, t, pgMem, dbs)
		cold := fingerprints(ctx, t, newStoredGraph(ctx, t, store, 2), dbs)
		for _, db := range dbs {
			require.Equal(t, cold[db], hot[db], "%s: hot view of %q must stay reloadable", step.name, db)
		}
	}

	// 抽查中间不变量没有被"两边同样错"掩盖：snap-a 最终为 x 链 + 一条悬空边，default 已被清空
	require.Contains(t, fingerprints(ctx, t, pgMem, dbs)["snap-a"], `"uri":"x-n3"`)
	require.Contains(t, fingerprints(ctx, t, pgMem, dbs)["snap-a"], `"to":"missing:node"`)
	require.JSONEq(t, `{"nodes":[],"rels":[]}`, fingerprints(ctx, t, pgMem, dbs)["default"])
}
