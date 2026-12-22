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

// TestLifecycleReadLease 验证 AcquireRead 返回的锁确实生效，能读取空快照，快照被删后返回未找到。
func TestLifecycleReadLease(t *testing.T) {
	sm := newLockFixture(t, 1)
	ctx := t.Context()

	release, err := sm.AcquireRead(ctx, ReservedDBName)
	require.NoError(t, err)
	requireReadLease(t, sm)
	release()
	requireLockFree(t, sm)

	release, err = sm.AcquireRead(ctx, "a")
	require.NoError(t, err)
	requireReadLease(t, sm)
	release()

	require.NoError(t, sm.Delete(ctx, "a"))
	_, err = sm.AcquireRead(ctx, "a")
	require.ErrorIs(t, err, repository.ErrSnapshotNotFound)
	requireLockFree(t, sm)

	_, err = sm.CreateFromData(ctx, "empty", nil, nil)
	require.NoError(t, err)
	release, err = sm.AcquireRead(ctx, "empty")
	require.NoError(t, err)
	requireReadLease(t, sm)
	release()
}

// evictingGraph 在 after 每次加载完成后的清理步骤里清空 victim，共 times 次；victim 被钉住时跳过并留待下次。
// 它确定性地制造“加载完成、读锁复核之前被淘汰”的时序，不依赖调度。
type evictingGraph struct {
	graph.GraphDB
	sm     *SnapshotManager
	after  string
	victim string

	mu        sync.Mutex
	remaining int    // 还需制造的淘汰次数
	loaded    string // 最近一次物理加载的库，清理扫描读取一次后清空
	evictions int    // 已制造的淘汰次数
	skipped   int    // 因钉住而跳过的次数
}

func (g *evictingGraph) BulkCreate(ctx context.Context, db string, nodes []assembler.Node, rels []assembler.Relation) error {
	g.mu.Lock()
	g.loaded = db
	g.mu.Unlock()
	return g.GraphDB.BulkCreate(ctx, db, nodes, rels)
}

func (g *evictingGraph) ListDBs(ctx context.Context) ([]string, error) {
	if g.shouldEvict() {
		if err := g.GraphDB.ClearDB(ctx, g.victim); err != nil {
			return nil, err
		}
		g.sm.forgetLoaded(g.victim)
	}
	return g.GraphDB.ListDBs(ctx)
}

// shouldEvict 判断本次清理是否制造一次淘汰，并推进内部状态。
func (g *evictingGraph) shouldEvict() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.remaining == 0 || g.loaded != g.after {
		return false
	}
	g.loaded = ""
	if isPinned(g.sm, g.victim) {
		g.skipped++
		return false
	}
	g.remaining--
	g.evictions++
	return true
}

// stats 返回已制造的淘汰次数和因钉住跳过的次数。
func (g *evictingGraph) stats() (evictions, skipped int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.evictions, g.skipped
}

// TestLifecycleReadSurvivesEviction 验证读锁复核被淘汰打断时请求仍能完成，且拿到的始终是读锁：
// 偶发未命中靠重试恢复；连续未命中则钉住快照再取读锁，钉住期间的加载不会被淘汰。
func TestLifecycleReadSurvivesEviction(t *testing.T) {
	for _, misses := range []int{1, maxReadRetries, maxReadRetries + 2} {
		t.Run(fmt.Sprintf("misses=%d", misses), func(t *testing.T) {
			ctx := t.Context()
			sm := newLockFixture(t, 1)
			g := &evictingGraph{GraphDB: sm.graph, sm: sm, after: "a", victim: "a", remaining: misses}
			sm.graph = g

			var release func()
			require.NoError(t, runSoon(t, func() (err error) {
				release, err = sm.AcquireRead(ctx, "a")
				return err
			}))
			requireReadLease(t, sm)
			require.False(t, isPinned(sm, "a"), "pin must be released once the read lock is held")
			require.Equal(t, []string{"device:a"}, lockDeviceURIs(t, ctx, sm, "a"))
			release()
			requireLockFree(t, sm)

			evictions, skipped := g.stats()
			require.Equal(t, min(misses, maxReadRetries), evictions)
			if misses > maxReadRetries {
				require.Equal(t, 1, skipped, "the load that ends the retries must be protected by the pin")
			}
		})
	}
}

// TestLifecyclePinnedRead 验证钉住读取在交接期间持写锁并钉住该快照，交接后只剩读锁。
func TestLifecyclePinnedRead(t *testing.T) {
	sm := newLockFixture(t, 1)
	ctx := t.Context()
	g := pausedLoadGraph{sm.graph, make(chan struct{}), make(chan struct{})}
	sm.graph = g

	var release func()
	acquired := make(chan error, 1)
	go func() {
		var err error
		release, err = sm.acquirePinned(ctx, "a")
		acquired <- err
	}()
	select {
	case <-g.entered:
	case <-time.After(lockWait):
		t.Fatal("load did not start")
	}
	// 交接期间：持写锁，并钉住正在加载的快照。
	require.False(t, sm.lock.tryRLock(), "handoff must hold the write lock")
	require.True(t, isPinned(sm, "a"))

	close(g.proceed)
	require.NoError(t, waitResult(t, acquired, "pinned read"))
	requireReadLease(t, sm)
	require.False(t, isPinned(sm, "a"), "pin must be released once the read lock is held")
	require.Equal(t, []string{"device:a"}, lockDeviceURIs(t, ctx, sm, "a"))
	release()
	requireLockFree(t, sm)
}

// TestLifecyclePinnedReadReportsMissing 验证钉住读取加载失败时返回未找到，解钉并释放图锁。
func TestLifecyclePinnedReadReportsMissing(t *testing.T) {
	sm := newLockFixture(t, 2)

	release, err := sm.acquirePinned(t.Context(), "missing")
	require.ErrorIs(t, err, repository.ErrSnapshotNotFound)
	require.Nil(t, release)
	require.False(t, isPinned(sm, "missing"))
	requireLockFree(t, sm)
}

// TestLifecyclePinnedReadKeepsAllNames 验证一次钉住多个库时，加载后续库触发的淘汰不会清掉已钉住的库。
func TestLifecyclePinnedReadKeepsAllNames(t *testing.T) {
	sm := newLockFixture(t, 1)
	ctx := t.Context()

	release, err := sm.acquirePinned(ctx, "a", "b")
	require.NoError(t, err)
	requireReadLease(t, sm)
	require.Equal(t, []string{"device:a"}, lockDeviceURIs(t, ctx, sm, "a"))
	require.Equal(t, []string{"device:b"}, lockDeviceURIs(t, ctx, sm, "b"))
	release()
	requireLockFree(t, sm)
}
