package snapshot

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

// countingLoadGraph 统计物理加载（BulkCreate）和清理扫描（ListDBs）的次数。
type countingLoadGraph struct {
	graph.GraphDB
	mu    sync.Mutex
	loads int
	scans int
}

func (g *countingLoadGraph) BulkCreate(ctx context.Context, db string, nodes []assembler.Node, rels []assembler.Relation) error {
	g.mu.Lock()
	g.loads++
	g.mu.Unlock()
	return g.GraphDB.BulkCreate(ctx, db, nodes, rels)
}

func (g *countingLoadGraph) ListDBs(ctx context.Context) ([]string, error) {
	g.mu.Lock()
	g.scans++
	g.mu.Unlock()
	return g.GraphDB.ListDBs(ctx)
}

// counts 返回物理加载和清理扫描的次数。
func (g *countingLoadGraph) counts() (loads, scans int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.loads, g.scans
}

// TestLifecycleEmptySnapshotLoadsOnce 验证空快照加载一次后即视为就绪，读取时不再占用写锁重新加载。
func TestLifecycleEmptySnapshotLoadsOnce(t *testing.T) {
	sm := newLockFixture(t, 2)
	g := &countingLoadGraph{GraphDB: sm.graph}
	sm.graph = g
	ctx := t.Context()
	_, err := sm.CreateFromData(ctx, "empty", nil, nil)
	require.NoError(t, err)

	for range 3 {
		var release func()
		require.NoError(t, runSoon(t, func() (err error) {
			release, err = sm.AcquireRead(ctx, "empty")
			return err
		}))
		requireReadLease(t, sm)
		release()
	}
	loads, _ := g.counts()
	require.Equal(t, 1, loads, "an empty snapshot must not be reloaded on every read")
	requireLockFree(t, sm)
}

// TestLifecycleCleanupKeepsAtLeastOne 验证 maxActive 小于 1 时上限按 1 计：刚加载的快照不会被立即淘汰。
func TestLifecycleCleanupKeepsAtLeastOne(t *testing.T) {
	sm := newLockFixture(t, 0)
	ctx := t.Context()

	require.NoError(t, sm.EnsureLoaded(ctx, "a"))
	require.Equal(t, []string{"device:a"}, lockDeviceURIs(t, ctx, sm, "a"))

	require.NoError(t, sm.EnsureLoaded(ctx, "b"))
	require.Equal(t, []string{"device:b"}, lockDeviceURIs(t, ctx, sm, "b"))
	exists, err := sm.graph.HasDB(ctx, "a")
	require.NoError(t, err)
	require.False(t, exists, "the oldest snapshot must still be evicted above the limit")
}

// TestLifecycleCacheHitSkipsCleanup 验证快照本就已绪时只刷新访问时间，不重复加载，也不执行淘汰。
func TestLifecycleCacheHitSkipsCleanup(t *testing.T) {
	sm := newLockFixture(t, 2)
	g := &countingLoadGraph{GraphDB: sm.graph}
	sm.graph = g
	ctx := t.Context()

	require.NoError(t, sm.EnsureLoaded(ctx, "a"))
	loads, scans := g.counts()
	require.Equal(t, 1, loads)
	require.Equal(t, 1, scans, "a real load must be followed by cleanup")

	require.NoError(t, sm.EnsureLoaded(ctx, "a"))
	sm.lock.Lock()
	require.NoError(t, sm.ensureLocked(ctx, "a")) // 写锁内复核：同样没有加载
	sm.lock.Unlock()
	loads, scans = g.counts()
	require.Equal(t, 1, loads)
	require.Equal(t, 1, scans, "cleanup must only run after a real load")
}

// TestLifecycleRestoreWaitsForInFlightLoad 验证恢复遇到同名快照正在加载时等它完成，不重复加载也不死锁。
func TestLifecycleRestoreWaitsForInFlightLoad(t *testing.T) {
	ctx := t.Context()
	sm := NewSnapshotManager(newInMemoryGraph(t, ctx, 8), NewGraphLock(), "", 2,
		WithSnapshotRepository(repository.NewMemSnapshotRepository()))
	_, err := sm.CreateFromData(ctx, "a", lockNodes("a"), nil)
	require.NoError(t, err)
	g := pausedLoadGraph{sm.graph, make(chan struct{}), make(chan struct{})}
	sm.graph = g

	loadDone := make(chan error, 1)
	go func() { loadDone <- sm.EnsureLoaded(ctx, "a") }()
	select {
	case <-g.entered:
	case <-time.After(lockWait):
		t.Fatal("load did not start")
	}

	restoreDone := make(chan error, 1)
	go func() { restoreDone <- sm.Restore(ctx, "a") }()
	select {
	case err := <-restoreDone:
		t.Fatalf("Restore finished while the load was still in flight: %v", err)
	case <-time.After(100 * time.Millisecond):
		// 加载被暂停期间恢复必须等待；这段时间只用于负向断言，不是正常时序的一部分。
	}

	close(g.proceed)
	require.NoError(t, waitResult(t, loadDone, "load"))
	require.NoError(t, waitResult(t, restoreDone, "restore"))
	require.Equal(t, []string{"device:a"}, lockDeviceURIs(t, ctx, sm, ReservedDBName))
	requireLockFree(t, sm)
}

// TestLifecycleArchiveLockWaitIsBounded 验证持图写锁等待归档锁受时限约束：
// 归档存储卡住时，加载、删除、修改描述和 TTL 清理到期返回并释放图写锁，不拖住在线图读取。
func TestLifecycleArchiveLockWaitIsBounded(t *testing.T) {
	sm := newLockFixture(t, 2)
	sm.archiveTimeout = 50 * time.Millisecond
	sm.archiveMu.Lock() // 模拟一次卡住的归档写入
	sm.SetRetentionDays(1)

	require.ErrorIs(t, runSoon(t, func() error {
		return sm.Delete(t.Context(), "a")
	}), context.DeadlineExceeded)
	require.ErrorIs(t, runSoon(t, func() error {
		return sm.UpdateDescription(t.Context(), "a", "stuck")
	}), context.DeadlineExceeded)
	// 冷加载跟随请求的时限：恢复等不到归档锁时同样返回。
	shortCtx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	require.ErrorIs(t, runSoon(t, func() error { return sm.Restore(shortCtx, "b") }), context.DeadlineExceeded)
	ttlDone := make(chan struct{})
	go func() {
		sm.CleanupExpired(t.Context())
		close(ttlDone)
	}()
	select {
	case <-ttlDone:
	case <-time.After(lockWait):
		t.Fatal("TTL cleanup blocked on the archive lock")
	}
	requireLockFree(t, sm)

	sm.archiveMu.Unlock() // 卡住的写入结束
	// 等待期间排队的获取在拿到锁后立即归还。
	require.Eventually(t, func() bool {
		if !sm.archiveMu.TryLock() {
			return false
		}
		sm.archiveMu.Unlock()
		return true
	}, lockWait, time.Millisecond)
}

// TestLifecycleArchiveBudgetStartsAfterGraphLock 验证归档时限从拿到图写锁之后起算：
// 删除在图写锁上排队的时间超过归档时限，拿到锁后仍有完整的时限可用。
func TestLifecycleArchiveBudgetStartsAfterGraphLock(t *testing.T) {
	sm := newLockFixture(t, 2)
	sm.archiveTimeout = 200 * time.Millisecond
	ctx := t.Context()
	sm.lock.Lock() // 模拟一次长时间的恢复

	done := make(chan error, 1)
	go func() { done <- sm.Delete(ctx, "a") }()
	// 删除排队后读锁不可得。
	require.Eventually(t, func() bool { return !sm.lock.tryRLock() }, lockWait, time.Millisecond)
	time.Sleep(3 * sm.archiveTimeout)
	sm.lock.Unlock()

	require.NoError(t, waitResult(t, done, "delete"))
	_, err := sm.AcquireRead(ctx, "a")
	require.ErrorIs(t, err, repository.ErrSnapshotNotFound, "snapshot a must be deleted")
	requireLockFree(t, sm)
}

// TestLockBounded 验证限时取锁：锁空闲时立即获取，等不到时返回 ctx 的错误，排队的获取事后立即归还。
func TestLockBounded(t *testing.T) {
	for _, write := range []bool{false, true} {
		t.Run(fmt.Sprint(write), func(t *testing.T) {
			var mu sync.RWMutex
			release := func() {
				if write {
					mu.Unlock()
				} else {
					mu.RUnlock()
				}
			}

			require.NoError(t, lockBounded(t.Context(), &mu, write))
			release()

			mu.Lock()
			shortCtx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
			defer cancel()
			require.ErrorIs(t, lockBounded(shortCtx, &mu, write), context.DeadlineExceeded)
			mu.Unlock()

			require.Eventually(t, func() bool {
				if !mu.TryLock() {
					return false
				}
				mu.Unlock()
				return true
			}, lockWait, time.Millisecond)
		})
	}
}

// TestLifecycleReadUnderEvictionPressure 在容量 1 下交替读取 a、b，每次读取都必须看到完整且正确的快照。
// 两个读协程互为对方的并发淘汰者；读锁属性由 TestLifecycleReadSurvivesEviction 确定性地验证。
func TestLifecycleReadUnderEvictionPressure(t *testing.T) {
	sm := newLockFixture(t, 1)
	ctx := t.Context()
	finishSoon(t, func() {
		var wg sync.WaitGroup
		for _, name := range []string{"a", "b"} {
			wg.Go(func() {
				for range 50 {
					release, err := sm.AcquireRead(ctx, name)
					if err != nil {
						t.Error(err)
						return
					}
					nodes, _, err := sm.graph.ListNodes(ctx, name, "Device", 0, 0)
					release()
					if err != nil || len(nodes) != 1 || nodes[0].URI != "device:"+name {
						t.Errorf("read %s under eviction: %d nodes, error %v", name, len(nodes), err)
						return
					}
				}
			})
		}
		wg.Wait()
	})
	requireLockFree(t, sm)
}

// pausedLoadGraph 在首次 BulkCreate 处暂停，用来安排并发时序。
type pausedLoadGraph struct {
	graph.GraphDB
	entered chan struct{}
	proceed chan struct{}
}

func (g pausedLoadGraph) BulkCreate(ctx context.Context, db string, nodes []assembler.Node, rels []assembler.Relation) error {
	close(g.entered) // 第二次物理加载会 panic，以此断言只加载一次
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-g.proceed:
		return g.GraphDB.BulkCreate(ctx, db, nodes, rels)
	}
}

// joinSignalContext 在 Done 首次被读取时发出信号。
type joinSignalContext struct {
	context.Context
	joined chan struct{}
	once   sync.Once
}

func (c *joinSignalContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.joined) })
	return c.Context.Done()
}

// TestLifecycleCanceledWaiterKeepsLoad 验证首个请求取消后立即返回，不拖住同一加载的其他等待者。
func TestLifecycleCanceledWaiterKeepsLoad(t *testing.T) {
	sm := newLockFixture(t, 1)
	g := pausedLoadGraph{sm.graph, make(chan struct{}), make(chan struct{})}
	sm.graph = g

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	first := make(chan error, 1)
	go func() { first <- sm.EnsureLoaded(ctx, "a") }()
	select {
	case <-g.entered:
	case <-time.After(lockWait):
		t.Fatal("load did not start")
	}

	// 第二个请求加入同一次加载后才读取 Done，因此信号出现即说明它已成为等待者。
	joined := &joinSignalContext{Context: t.Context(), joined: make(chan struct{})}
	second := make(chan error, 1)
	go func() { second <- sm.EnsureLoaded(joined, "a") }()
	select {
	case <-joined.joined:
	case <-time.After(lockWait):
		t.Fatal("second request did not join the load")
	}

	cancel()
	require.ErrorIs(t, waitResult(t, first, "canceled waiter"), context.Canceled)
	select {
	case err := <-second:
		t.Fatalf("remaining waiter returned before the load finished: %v", err)
	default:
	}

	close(g.proceed)
	require.NoError(t, waitResult(t, second, "remaining waiter"))
	require.Equal(t, []string{"device:a"}, lockDeviceURIs(t, t.Context(), sm, "a"))
	requireLockFree(t, sm)
}
