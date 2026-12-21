//go:build integration

package graph_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

// openPG17Graph 启动 PG17、迁移到最新版本并创建 PGMemoryGraph 驱动，测试结束时依次关闭驱动、连接池与容器。
func openPG17Graph(tb testing.TB, ctx context.Context, maxActiveDBs int) (*pgxpool.Pool, graph.GraphDB) {
	tb.Helper()

	conn, cleanup := setupPG17(tb)
	pool, err := repository.NewPGPool(ctx, repository.PGConfig{URL: conn, MaxConns: 4, MinConns: 1})
	require.NoError(tb, err)
	tb.Cleanup(func() {
		pool.Close()
		cleanup()
	})
	require.NoError(tb, repository.RunMigrations(pool))

	g, err := graph.NewPGMemoryGraph(ctx, pool, maxActiveDBs)
	require.NoError(tb, err)
	tb.Cleanup(func() { require.NoError(tb, g.Close()) })
	return pool, g
}

// chainGraph 生成 prefix-n0..n-1 的节点与一条 LINK 链，属性覆盖整数、负数、浮点、布尔、字符串、
// 空列表与嵌套对象，并包含超过 2^53 的 64 位整数（64 位 ID、纳秒时间戳）。
func chainGraph(prefix string, n int) ([]assembler.Node, []assembler.Relation) {
	nodes := make([]assembler.Node, 0, n)
	for i := range n {
		uri := fmt.Sprintf("%s-n%d", prefix, i)
		nodes = append(nodes, assembler.Node{
			Labels: []string{"Resource", "Device"},
			URI:    uri,
			Props: map[string]any{
				"name":   uri,
				"seq":    i,
				"neg":    -i,
				"ratio":  float64(i) / 8,
				"up":     i%2 == 0,
				"tags":   []string{"edge", "core"},
				"empty":  []string{},
				"bigint": int64(1<<53+1) + int64(i),
				"nano":   int64(1797652533680298123) + int64(i),
				"meta":   map[string]any{"site": "lab-1", "idx": i, "notes": map[string]string{"rack": "a1"}},
				"owner":  nil,
			},
		})
	}
	rels := make([]assembler.Relation, 0, max(n-1, 0))
	for i := range n - 1 {
		rels = append(rels, assembler.Relation{
			Type:  "LINK",
			From:  nodes[i].URI,
			To:    nodes[i+1].URI,
			Props: map[string]any{"cost": i},
		})
	}
	return nodes, rels
}

// graphSnapshot 把逻辑库的完整图序列化为可比较的形式：节点与关系已由驱动排序，
// 属性经 JSON 往返归一化数字类型，使内存中的原始值与 JSONB 重载后的值可以直接比较。
func graphSnapshot(t *testing.T, ctx context.Context, g graph.GraphDB, db string) string {
	t.Helper()

	model, err := g.GetFullGraph(ctx, db)
	require.NoError(t, err)
	for i := range model.Relations {
		// 关系端点标签不落盘，不属于持久化内容
		model.Relations[i].FromLabel, model.Relations[i].ToLabel = "", ""
	}
	var buf bytes.Buffer
	require.NoError(t, json.NewEncoder(&buf).Encode(model))
	return buf.String()
}

// requireColdMatches 用全新实例从 PG17 重新加载逻辑库，断言它与给定快照一致。
func requireColdMatches(t *testing.T, ctx context.Context, pool *pgxpool.Pool, db, want string) {
	t.Helper()

	cold, err := graph.NewPGMemoryGraph(ctx, pool, 2)
	require.NoError(t, err)
	defer func() { require.NoError(t, cold.Close()) }()
	require.Equal(t, want, graphSnapshot(t, ctx, cold, db), "cold view of %q must match", db)
}

// 快照逻辑库被 LRU 淘汰后重新懒加载、以及进程重启后重新读取，内容都必须与写入时完全一致；
// 增量写入（JSONB 合并）的结果同样要在重载之后保持不变。
func TestPGMemorySnapshotReloadFidelity(t *testing.T) {
	pool, g := openPG17Graph(t, t.Context(), 2)
	ctx := t.Context()

	snapshots := []struct {
		name string
		n    int
	}{{"snap-a", 300}, {"snap-b", 200}, {"snap-c", 100}}
	want := make(map[string]string, len(snapshots))
	for _, s := range snapshots {
		nodes, rels := chainGraph(s.name, s.n)
		require.NoError(t, g.BulkCreate(ctx, "default", nodes, rels))
		require.NoError(t, g.CloneDB(ctx, "default", s.name))
		want[s.name] = graphSnapshot(t, ctx, g, s.name)
	}
	wantDefault := graphSnapshot(t, ctx, g, "default")

	// 增量写：覆盖已有属性并补充新属性。snap-a 此时已被淘汰，同时验证写路径上的懒加载。
	for _, name := range []string{"snap-c", "snap-a"} {
		require.NoError(t, g.Upsert(ctx, name,
			[]assembler.Node{{
				Labels: []string{"Resource", "Device"},
				URI:    name + "-n0",
				Props:  map[string]any{"seq": 999, "owner": "ops"},
			}},
			[]assembler.Relation{{
				Type:  "LINK",
				From:  name + "-n0",
				To:    name + "-n1",
				Props: map[string]any{"cost": 999, "bandwidth": "100G"},
			}},
		))
		want[name] = graphSnapshot(t, ctx, g, name)
	}

	// 容量为 2，依次读取三个快照会让每一个都经历"被淘汰 → 重新加载"
	for _, name := range []string{"snap-b", "snap-c", "snap-a"} {
		require.Equal(t, want[name], graphSnapshot(t, ctx, g, name), "%s must reload identically after eviction", name)
	}

	// 模拟进程重启：新实例只预热 default，快照全部重新加载
	restarted, err := graph.NewPGMemoryGraph(ctx, pool, 2)
	require.NoError(t, err)
	defer func() { require.NoError(t, restarted.Close()) }()
	require.Equal(t, wantDefault, graphSnapshot(t, ctx, restarted, "default"))
	for name, fp := range want {
		require.Equal(t, fp, graphSnapshot(t, ctx, restarted, name), "%s must reload identically after restart", name)
	}
}

// 批量增量写到一半遇到语句错误：同一事务里先执行的语句必须整体回滚，热视图与 PG17 都保持写入前的内容。
func TestPGMemoryUpsertFailureMidBatch(t *testing.T) {
	pool, g := openPG17Graph(t, t.Context(), 2)
	ctx := t.Context()

	nodes, rels := chainGraph("a", 5)
	require.NoError(t, g.BulkCreate(ctx, "snap-a", nodes, rels))
	want := graphSnapshot(t, ctx, g, "snap-a")

	patch := []assembler.Node{{
		Labels: []string{"Resource", "Device"},
		URI:    "a-n0",
		Props:  map[string]any{"seq": 100},
	}}
	rels = []assembler.Relation{
		{Type: "PEER", From: "a-n0", To: "a-n4", Props: map[string]any{"cost": 7}},
		// 最后一条语句的关系类型超过 VARCHAR(64)，由 PG17 拒绝
		{Type: strings.Repeat("X", 65), From: "a-n1", To: "a-n3"},
	}
	err := g.Upsert(ctx, "snap-a", patch, rels)
	var pgErr *pgconn.PgError
	require.ErrorAs(t, err, &pgErr)
	require.Equal(t, "22001", pgErr.Code)

	require.Equal(t, want, graphSnapshot(t, ctx, g, "snap-a"), "hot view must stay untouched")
	requireColdMatches(t, ctx, pool, "snap-a", want)

	// 去掉非法关系后重试成功
	require.NoError(t, g.Upsert(ctx, "snap-a", patch, rels[:1]))
	require.NotEqual(t, want, graphSnapshot(t, ctx, g, "snap-a"))
	requireColdMatches(t, ctx, pool, "snap-a", graphSnapshot(t, ctx, g, "snap-a"))
}

// 大批量写入被上下文截止中断时只能"完整生效"或"完全不生效"：无论中断落在哪个阶段，
// 热视图都必须与 PG17 中的实际内容一致，包括 COMMIT 已生效但应答丢失的情况。
func TestPGMemoryWriteInterruptedByDeadline(t *testing.T) {
	pool, g := openPG17Graph(t, t.Context(), 2)
	ctx := t.Context()

	nodes, rels := chainGraph("old", 100)
	require.NoError(t, g.BulkCreate(ctx, "snap-a", nodes, rels))
	want := graphSnapshot(t, ctx, g, "snap-a")

	bigNodes, bigRels := chainGraph("big", 20000)
	applied := false
	for _, budget := range []time.Duration{0, 2 * time.Millisecond, 10 * time.Millisecond, 50 * time.Millisecond, 200 * time.Millisecond, 30 * time.Second} {
		bounded, cancel := context.WithTimeout(ctx, budget)
		err := g.BulkCreate(bounded, "snap-a", bigNodes, bigRels)
		cancel()

		if err == nil {
			applied = true
			want = graphSnapshot(t, ctx, g, "snap-a")
			require.Len(t, mustFullGraph(t, ctx, g, "snap-a").Nodes, len(bigNodes))
		} else {
			require.Truef(t, errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled),
				"unexpected error: %v", err)
		}
		require.Equal(t, want, graphSnapshot(t, ctx, g, "snap-a"), "hot view must be all-or-nothing")
		requireColdMatches(t, ctx, pool, "snap-a", want)
		if applied {
			break
		}
	}
	require.True(t, applied, "write must succeed once the deadline is generous enough")
}

func mustFullGraph(t *testing.T, ctx context.Context, g graph.GraphDB, db string) *assembler.GraphModel {
	t.Helper()

	model, err := g.GetFullGraph(ctx, db)
	require.NoError(t, err)
	return model
}
