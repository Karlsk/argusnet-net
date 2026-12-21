// Package graph 封装图数据库驱动层。
// pg_memory_eviction_test.go 验证 PGMemoryGraph 的 LRU 淘汰：淘汰必须真正释放内存，
// 以及在并发写持续触发淘汰的压力下，读取与对比仍必须返回目标逻辑库的真实内容。
package graph

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

// heapAllocBytes 返回强制 GC 两次之后的堆占用字节数，用于确认被淘汰的内存图确实已被回收。
func heapAllocBytes() uint64 {
	var stats runtime.MemStats
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&stats)
	return stats.HeapAlloc
}

// 淘汰必须真正释放内存图：驱动不能以任何形式继续持有已淘汰逻辑库的引用。
func TestPGMemoryGraph_EvictionReleasesGraphMemory(t *testing.T) {
	ctx := t.Context()
	store := newMemStore()
	pgMem := newStoredGraph(ctx, t, store, 1)

	baseline := heapAllocBytes()
	const bigNodes = 30000
	nodes := make([]assembler.Node, 0, bigNodes)
	for i := range bigNodes {
		uri := nodeURI("big", i)
		nodes = append(nodes, assembler.Node{
			Labels: []string{"Resource", "Device"},
			URI:    uri,
			Props: map[string]any{
				"name": uri,
				"seq":  i,
				"tags": []string{"edge", "core", "lab"},
				"meta": map[string]any{"idx": i, "site": "lab-1"},
			},
		})
	}
	require.NoError(t, pgMem.BulkCreate(ctx, "snap-big", nodes, chainRels("big", bigNodes)))
	grew := int64(heapAllocBytes()) - int64(baseline)
	require.Greater(t, grew, int64(16<<20), "test graph must be large enough to make the measurement meaningful")

	// 写入另一个快照触发淘汰；存储替身也放手，确认进程不再保留这批节点
	require.NoError(t, pgMem.BulkCreate(ctx, "snap-small", chainNodes("small", 5), nil))
	require.Equal(t, []string{"snap-small"}, residentDBs(pgMem))
	store.forget("snap-big")

	retained := int64(heapAllocBytes()) - int64(baseline)
	require.Less(t, retained, grew/4, "evicted graph must be garbage collected")
}

// startEvictionChurn 在其它逻辑库上启动若干并发写协程，持续写入以不断触发 LRU 淘汰；
// 返回的函数负责停写并断言期间没有写入失败。
func startEvictionChurn(ctx context.Context, t *testing.T, pgMem *pgMemoryGraph, writers int) func() {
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
				db := fmt.Sprintf("snap-w%d-%d", w, i%3)
				if err := pgMem.Upsert(ctx, db, chainNodes(db, 3), nil); err != nil {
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

// 容量极小且并发写持续触发淘汰时，DiffDBs 仍必须返回两个目标之间真实的差异，
// 不能因为基线在对比前被淘汰出内存而把它当成空库。
func TestPGMemoryGraph_DiffDBsUnderConcurrentEviction(t *testing.T) {
	ctx := t.Context()
	store := newMemStore()
	pgMem := newStoredGraph(ctx, t, store, 1)

	const n = 50
	nodesB := chainNodes("a", n)
	nodesB[10].Props["seq"] = 100
	require.NoError(t, pgMem.BulkCreate(ctx, "snap-a", chainNodes("a", n), chainRels("a", n)))
	require.NoError(t, pgMem.BulkCreate(ctx, "snap-b", nodesB, chainRels("a", n)))

	stop := startEvictionChurn(ctx, t, pgMem, 4)

	var wrong []string
	for i := range 500 {
		diff, err := pgMem.DiffDBs(ctx, "snap-a", "snap-b")
		require.NoError(t, err)
		if len(diff.AddedNodes) != 0 || len(diff.RemovedNodes) != 0 || len(diff.ChangedNodes) != 1 {
			wrong = append(wrong, fmt.Sprintf("iteration %d: added=%d removed=%d changed=%d",
				i, len(diff.AddedNodes), len(diff.RemovedNodes), len(diff.ChangedNodes)))
		}
	}
	stop()
	require.Empty(t, wrong, "diff must always compare the real baselines")
}

// 同样的淘汰压力下，单库读取也必须返回真实内容：不能因为目标在"确认已驻留"之后、
// 真正读取之前被淘汰，就把一个非空逻辑库读成空结果。
func TestPGMemoryGraph_ReadsUnderConcurrentEviction(t *testing.T) {
	ctx := t.Context()
	store := newMemStore()
	pgMem := newStoredGraph(ctx, t, store, 1)

	const n = 50
	require.NoError(t, pgMem.BulkCreate(ctx, "snap-a", chainNodes("a", n), chainRels("a", n)))

	stop := startEvictionChurn(ctx, t, pgMem, 4)

	var wrong []string
	for i := range 500 {
		model, err := pgMem.GetFullGraph(ctx, "snap-a")
		require.NoError(t, err)
		if len(model.Nodes) != n {
			wrong = append(wrong, fmt.Sprintf("iteration %d: GetFullGraph returned %d nodes", i, len(model.Nodes)))
			continue
		}
		node, err := pgMem.GetNodeByURI(ctx, "snap-a", nodeURI("a", 0))
		require.NoError(t, err)
		if node == nil {
			wrong = append(wrong, fmt.Sprintf("iteration %d: GetNodeByURI missed %s", i, nodeURI("a", 0)))
			continue
		}
		edges, err := pgMem.GetNeighbors(ctx, "snap-a", nodeURI("a", 1), nil, DirectionBoth)
		require.NoError(t, err)
		if len(edges) != 2 {
			wrong = append(wrong, fmt.Sprintf("iteration %d: GetNeighbors returned %d edges", i, len(edges)))
			continue
		}
		_, total, err := pgMem.ListNodes(ctx, "snap-a", "Device", 0, 10)
		require.NoError(t, err)
		if total != n {
			wrong = append(wrong, fmt.Sprintf("iteration %d: ListNodes total=%d", i, total))
		}
	}
	stop()
	require.Empty(t, wrong, "every read must see the real graph of the non-empty target db")
}
