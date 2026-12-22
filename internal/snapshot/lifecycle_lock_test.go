package snapshot

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

// TestLifecycleWriterWaitsForReader 验证淘汰、删除和 TTL 清理都会等正在读快照 a 的读锁释放后才执行。
func TestLifecycleWriterWaitsForReader(t *testing.T) {
	for _, op := range []string{"evict", "delete", "ttl"} {
		t.Run(op, func(t *testing.T) {
			ctx := t.Context()
			dir := t.TempDir()
			sm := NewSnapshotManager(newInMemoryGraph(t, ctx, 8), NewGraphLock(), dir, 1)
			writeTestSnapshotWithTime(t, dir, "a", time.Now().AddDate(0, 0, -3),
				[]yamlNodeItem{{URI: "device:a", Labels: []string{"Device"}}}, nil)
			_, err := sm.CreateFromData(ctx, "b", lockNodes("b"), nil)
			require.NoError(t, err)
			require.NoError(t, sm.EnsureLoaded(ctx, "a"))
			if op == "ttl" {
				sm.SetRetentionDays(1)
			}

			runAfterReader(t, sm, func() error {
				switch op {
				case "evict":
					return sm.EnsureLoaded(ctx, "b")
				case "delete":
					return sm.Delete(ctx, "a")
				default:
					sm.CleanupExpired(ctx)
					return nil
				}
			})

			exists, err := sm.graph.HasDB(ctx, "a")
			require.NoError(t, err)
			require.False(t, exists, "writer must remove snapshot a once the reader finishes")
		})
	}
}

// runAfterReader 在读锁内启动写者，断言它排队到读锁释放之后才执行。
func runAfterReader(t *testing.T, sm *SnapshotManager, write func() error) {
	t.Helper()
	done := make(chan error, 1)
	func() {
		sm.lock.RLock()
		defer sm.lock.RUnlock()
		go func() { done <- write() }()

		// 写者排队后新的读锁不可得；写者若已返回，同样结束等待。
		require.Eventually(t, func() bool {
			if !sm.lock.tryRLock() {
				return true
			}
			sm.lock.RUnlock()
			return len(done) > 0
		}, lockWait, time.Millisecond)
		require.Empty(t, done, "writer finished while the snapshot was being read")
		exists, err := sm.graph.HasDB(t.Context(), "a")
		require.NoError(t, err)
		require.True(t, exists, "snapshot a was cleared while being read")
	}()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(lockWait):
		t.Fatal("writer did not finish after the read lock was released")
	}
}

// checkedDiffGraph 在 DiffDBs 入口检查图锁确实被持有，并记录持的是读锁还是写锁。
type checkedDiffGraph struct {
	graph.GraphDB
	lock     *GraphLock
	readMode *bool // Diff 返回后由调用方读取
}

func (g checkedDiffGraph) DiffDBs(ctx context.Context, a, b string) (*graph.GraphDiff, error) {
	if g.lock.mu.TryLock() {
		g.lock.Unlock()
		return nil, fmt.Errorf("diff ran without the graph lock")
	}
	*g.readMode = g.lock.tryRLock() // 写锁模式下读锁不可得
	if *g.readMode {
		g.lock.RUnlock()
	}
	return g.GraphDB.DiffDBs(ctx, a, b)
}

// TestLifecycleDiffHoldsGraphLock 验证比较受图锁保护：容量 2 持读锁，容量 1 持写锁。
func TestLifecycleDiffHoldsGraphLock(t *testing.T) {
	for _, maxActive := range []int{2, 1} {
		t.Run(fmt.Sprint(maxActive), func(t *testing.T) {
			sm := newLockFixture(t, maxActive)
			readMode := maxActive >= 2
			sm.graph = checkedDiffGraph{sm.graph, sm.lock, &readMode}
			diff, err := sm.Diff(t.Context(), "a", "b")
			require.NoError(t, err)
			require.Equal(t, "device:a", diff.RemovedNodes[0].URI)
			require.Equal(t, "device:b", diff.AddedNodes[0].URI)
			require.Equal(t, maxActive >= 2, readMode, "unexpected lock mode for the diff")
		})
	}
}

// TestLifecycleColdDiffAndRestore 验证容量 1 时冷启动比较两端都完整，比较后才恢复上限；
// 冷恢复在同一把写锁内加载而不死锁；Create 释放读锁后才触发 TTL 清理。
func TestLifecycleColdDiffAndRestore(t *testing.T) {
	sm := newLockFixture(t, 1)
	ctx := t.Context()

	var diff *SnapshotDiff
	require.NoError(t, runSoon(t, func() (err error) {
		diff, err = sm.Diff(ctx, "a", "b")
		return err
	}))
	require.Len(t, diff.RemovedNodes, 1)
	require.Equal(t, "device:a", diff.RemovedNodes[0].URI)
	require.Len(t, diff.AddedNodes, 1)
	require.Equal(t, "device:b", diff.AddedNodes[0].URI)

	dbs, err := sm.graph.ListDBs(ctx)
	require.NoError(t, err)
	isResident := func(name string) bool { return slices.Contains(dbs, name) }
	require.NotEqual(t, isResident("a"), isResident("b"), "capacity 1 must be restored after the diff")

	// 恢复被淘汰的那一端，覆盖“持写锁冷加载 + CloneDB”的完整路径。
	cold := "a"
	if !isResident("b") {
		cold = "b"
	}
	require.NoError(t, runSoon(t, func() error { return sm.Restore(ctx, cold) }))
	require.Equal(t, []string{"device:" + cold}, lockDeviceURIs(t, ctx, sm, ReservedDBName))

	sm.SetRetentionDays(1)
	require.NoError(t, runSoon(t, func() error {
		_, err := sm.Create(ctx, "copy")
		return err
	}))
}

// TestLifecycleConcurrentOperations 在真实内存图上并发执行恢复、创建、比较和删除，逐个校验比较结果自洽。
func TestLifecycleConcurrentOperations(t *testing.T) {
	ctx := t.Context()
	sm := newLockFixture(t, 2)
	errs := make(chan error, 12)
	finishSoon(t, func() {
		var wg sync.WaitGroup
		for i := range 12 {
			wg.Go(func() {
				name := fmt.Sprintf("copy-%d", i)
				if err := sm.Restore(ctx, "a"); err != nil {
					errs <- fmt.Errorf("restore: %w", err)
					return
				}
				if _, err := sm.Create(ctx, name); err != nil {
					errs <- fmt.Errorf("create %s: %w", name, err)
					return
				}
				diff, err := sm.Diff(ctx, name, "b")
				if err != nil {
					errs <- fmt.Errorf("diff %s -> b: %w", name, err)
					return
				}
				// copy-N 是恢复自 a 的在线图副本，与 b 比较应恰好是 a 相对 b 的差异。
				if len(diff.RemovedNodes) != 1 || diff.RemovedNodes[0].URI != "device:a" ||
					len(diff.AddedNodes) != 1 || diff.AddedNodes[0].URI != "device:b" {
					errs <- fmt.Errorf("diff %s -> b is inconsistent: %+v", name, diff)
					return
				}
				if err := sm.Delete(ctx, name); err != nil {
					errs <- fmt.Errorf("delete %s: %w", name, err)
				}
			})
		}
		wg.Wait()
	})
	close(errs)
	for err := range errs {
		t.Error(err)
	}

	require.Equal(t, []string{"device:a"}, lockDeviceURIs(t, ctx, sm, ReservedDBName))
	metas, err := sm.List(ctx)
	require.NoError(t, err)
	names := make([]string, 0, len(metas))
	for _, meta := range metas {
		names = append(names, meta.Name)
	}
	require.ElementsMatch(t, []string{"a", "b"}, names)
	requireLockFree(t, sm)
}

// TestLifecycleDiffSurvivesEviction 验证容量充足时，加读锁前一端被淘汰会钉住两端重新加载，
// 比较仍持读锁且两端完整。
func TestLifecycleDiffSurvivesEviction(t *testing.T) {
	sm := newLockFixture(t, 2)
	ctx := t.Context()
	g := &evictingGraph{GraphDB: sm.graph, sm: sm, after: "b", victim: "a", remaining: 1}
	readMode := false
	sm.graph = checkedDiffGraph{g, sm.lock, &readMode}

	var diff *SnapshotDiff
	require.NoError(t, runSoon(t, func() (err error) {
		diff, err = sm.Diff(ctx, "a", "b")
		return err
	}))
	require.True(t, readMode, "a diff at capacity 2 must hold the read lock")
	require.Equal(t, "device:a", diff.RemovedNodes[0].URI)
	require.Equal(t, "device:b", diff.AddedNodes[0].URI)
	evictions, _ := g.stats()
	require.Equal(t, 1, evictions, "the diff must go through the eviction fall-through")
	requireLockFree(t, sm)
}

// TestLifecycleDiffReportsMissingOperand 验证任一端不存在时比较返回未找到，指出是哪一端，并释放图锁。
func TestLifecycleDiffReportsMissingOperand(t *testing.T) {
	for _, tc := range []struct {
		maxActive     int
		a, b, missing string
	}{
		{2, "missing", "b", "a"},
		{2, "a", "missing", "b"},
		{1, "missing", "b", "a"},
		{1, "a", "missing", "b"},
	} {
		t.Run(fmt.Sprintf("cap=%d %s->%s", tc.maxActive, tc.a, tc.b), func(t *testing.T) {
			sm := newLockFixture(t, tc.maxActive)
			_, err := sm.Diff(t.Context(), tc.a, tc.b)
			require.ErrorContains(t, err, "ensure loaded "+tc.missing)
			require.ErrorIs(t, err, repository.ErrSnapshotNotFound)
			requireLockFree(t, sm)
		})
	}
}
