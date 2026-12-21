//go:build integration

package graph_test

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/graph"
)

// startChurn 在 writers 个逻辑库上持续并发写入，不断触发容量紧张的 LRU 淘汰；
// 返回的函数负责停写并断言期间没有写入失败。
func startChurn(ctx context.Context, t *testing.T, g graph.GraphDB, writers int) func() {
	t.Helper()

	stop := make(chan struct{})
	errs := make(chan error, writers)
	var wg sync.WaitGroup
	for w := range writers {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				default:
				}
				db := fmt.Sprintf("snap-w%d-%d", w, i%2)
				nodes, _ := chainGraph(db, 3)
				if err := g.Upsert(ctx, db, nodes, nil); err != nil {
					errs <- fmt.Errorf("upsert %s: %w", db, err)
					return
				}
			}
		}(w)
	}

	return func() {
		close(stop)
		wg.Wait()
		close(errs)
		for err := range errs {
			require.NoError(t, err)
		}
	}
}

// 真实 PG17 上容量为 1 且并发写持续触发淘汰时，对未被改动的快照的每一次读取都必须得到完整内容：
// 不能因为目标在加载之后、读取之前被淘汰，就把一个非空快照读成空结果。
func TestPGMemoryReadsStayCorrectUnderEviction(t *testing.T) {
	_, g := openPG17Graph(t, t.Context(), 1)
	ctx := t.Context()

	const stable = 50
	nodes, rels := chainGraph("stable", stable)
	require.NoError(t, g.BulkCreate(ctx, "snap-stable", nodes, rels))

	stop := startChurn(ctx, t, g, 3)

	var wrong []string
	for i := range 150 {
		if model := mustFullGraph(t, ctx, g, "snap-stable"); len(model.Nodes) != stable || len(model.Relations) != stable-1 {
			wrong = append(wrong, fmt.Sprintf("iteration %d: GetFullGraph returned %d nodes, %d relations",
				i, len(model.Nodes), len(model.Relations)))
			continue
		}
		node, err := g.GetNodeByURI(ctx, "snap-stable", "stable-n0")
		if err != nil || node == nil {
			wrong = append(wrong, fmt.Sprintf("iteration %d: GetNodeByURI missed stable-n0 (err=%v)", i, err))
			continue
		}
		edges, err := g.GetNeighbors(ctx, "snap-stable", "stable-n1", nil, graph.DirectionBoth)
		require.NoError(t, err)
		if len(edges) != 2 {
			wrong = append(wrong, fmt.Sprintf("iteration %d: GetNeighbors returned %d edges", i, len(edges)))
			continue
		}
		if _, total, err := g.ListNodes(ctx, "snap-stable", "Device", 0, 10); err != nil || total != stable {
			wrong = append(wrong, fmt.Sprintf("iteration %d: ListNodes total=%d (err=%v)", i, total, err))
			continue
		}
		diff, err := g.DiffDBs(ctx, "snap-stable", "snap-stable")
		require.NoError(t, err)
		if len(diff.AddedNodes)+len(diff.RemovedNodes)+len(diff.ChangedNodes) != 0 {
			wrong = append(wrong, fmt.Sprintf("iteration %d: diff against itself is not empty", i))
		}
	}
	stop()

	require.Empty(t, wrong, "every read must return the real content of the snapshot")
}

// 多个逻辑库上的并发混合写（增量、删关系、删节点、整体替换、克隆、清空）全部结束后，
// 每个逻辑库的热视图都必须与重新从 PG17 加载的结果一致。
func TestPGMemoryConcurrentMixedWritesReload(t *testing.T) {
	pool, g := openPG17Graph(t, t.Context(), 3)
	ctx := t.Context()

	const shards = 6
	names := make([]string, 0, shards)
	for i := range shards {
		name := fmt.Sprintf("snap-%d", i)
		names = append(names, name)
		nodes, rels := chainGraph(name, 30)
		require.NoError(t, g.BulkCreate(ctx, name, nodes, rels))
	}

	// 每个逻辑库只有一个写者，库内保持串行；不同逻辑库的写并发进行，并持续触发淘汰与懒加载
	var wg sync.WaitGroup
	errs := make(chan error, shards)
	for i, name := range names {
		wg.Add(1)
		go func(seq int, name string) {
			defer wg.Done()
			if err := runMixedWrites(ctx, g, seq, name); err != nil {
				errs <- err
			}
		}(i, name)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}

	cold, err := graph.NewPGMemoryGraph(ctx, pool, 3)
	require.NoError(t, err)
	defer func() { require.NoError(t, cold.Close()) }()

	dbs, err := g.ListDBs(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, dbs)
	for _, db := range dbs {
		require.Equal(t, graphSnapshot(t, ctx, cold, db), graphSnapshot(t, ctx, g, db),
			"hot and cold view of %q must match", db)
	}
}

// runMixedWrites 在单个逻辑库上执行一轮增删改、整体替换、克隆与清空；副本库作为克隆与清空的目标。
// seq 让不同逻辑库从不同的事务类型开始，交错覆盖各种并发组合。
func runMixedWrites(ctx context.Context, g graph.GraphDB, seq int, name string) error {
	copyName := name + "-copy"
	for step := range 24 {
		var err error
		switch (seq + step) % 6 {
		case 0: // 增量：覆盖前 3 个节点的属性
			patch, _ := chainGraph(name, 3)
			for i := range patch {
				patch[i].Props["rev"] = step
			}
			err = g.Upsert(ctx, name, patch, nil)
		case 1: // 删除一条关系
			from := step % 20
			err = g.DeleteRelations(ctx, name, []assembler.Relation{
				{Type: "LINK", From: fmt.Sprintf("%s-n%d", name, from), To: fmt.Sprintf("%s-n%d", name, from+1)},
			})
		case 2: // 删除一个节点
			err = g.DeleteByURIs(ctx, name, []string{fmt.Sprintf("%s-n%d", name, step%25)})
		case 3: // 整体替换为另一规模
			nodes, rels := chainGraph(name, 10+step%15)
			err = g.BulkCreate(ctx, name, nodes, rels)
		case 4: // 克隆到副本库
			err = g.CloneDB(ctx, name, copyName)
		case 5: // 清空副本库
			err = g.ClearDB(ctx, copyName)
		}
		if err != nil {
			return fmt.Errorf("%s step %d: %w", name, step, err)
		}
	}
	return nil
}
