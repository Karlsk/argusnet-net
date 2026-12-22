package snapshot

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/graph"
)

// errGraphDown 模拟图驱动不可用。
var errGraphDown = errors.New("graph unavailable")

// failingGraph 让被标记的驱动调用返回 errGraphDown，其余调用透传，用来覆盖加载和清理失败的分支。
// 它不提供 ReplaceGraph，即不被视为支持整体替换的驱动。
type failingGraph struct {
	graph.GraphDB
	hasDB, listDBs, clearDB bool
}

func (g failingGraph) HasDB(ctx context.Context, db string) (bool, error) {
	if g.hasDB {
		return false, errGraphDown
	}
	return g.GraphDB.HasDB(ctx, db)
}

func (g failingGraph) ListDBs(ctx context.Context) ([]string, error) {
	if g.listDBs {
		return nil, errGraphDown
	}
	return g.GraphDB.ListDBs(ctx)
}

func (g failingGraph) ClearDB(ctx context.Context, db string) error {
	if g.clearDB {
		return errGraphDown
	}
	return g.GraphDB.ClearDB(ctx, db)
}

// TestLifecycleLoadReportsDriverErrors 验证判断快照是否存在时驱动出错，加载返回带上下文的错误并释放图锁；
// 请求已取消时不再发起加载。
func TestLifecycleLoadReportsDriverErrors(t *testing.T) {
	ctx := t.Context()
	sm := newLockFixture(t, 2)
	sm.graph = failingGraph{GraphDB: sm.graph, hasDB: true}

	err := sm.EnsureLoaded(ctx, "a") // 读锁内复核时出错
	require.ErrorIs(t, err, errGraphDown)
	require.ErrorContains(t, err, "has db")
	requireLockFree(t, sm)

	err = sm.Restore(ctx, "a") // 写锁内复核时出错
	require.ErrorIs(t, err, errGraphDown)
	require.ErrorContains(t, err, "ensure loaded")
	requireLockFree(t, sm)

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	require.ErrorIs(t, sm.EnsureLoaded(canceled, "b"), context.Canceled)
	requireLockFree(t, sm)
}

// TestLifecycleUntrustedDBNeedsReplacer 验证图库里有未受信的同名逻辑库而驱动不支持整体替换时，
// 加载报错且不改动它，绝不把归档追加进去。
func TestLifecycleUntrustedDBNeedsReplacer(t *testing.T) {
	ctx := t.Context()
	sm := newLockFixture(t, 2)
	require.NoError(t, sm.graph.BulkCreate(ctx, "a", lockNodes("stale"), nil)) // 绕过管理器写入的同名库
	sm.graph = failingGraph{GraphDB: sm.graph}

	require.ErrorContains(t, sm.EnsureLoaded(ctx, "a"), "does not support atomic replacement")
	require.False(t, sm.resident("a"), "a rejected load must not be reported as ready")
	require.Equal(t, []string{"device:stale"}, lockDeviceURIs(t, ctx, sm, "a"))
	requireLockFree(t, sm)
}

// TestLifecycleCleanupFailureKeepsLoad 验证加载成功后淘汰失败不影响加载结果：
// 清理扫描失败只记日志；单个库清空失败则跳过它，该库仍登记为已加载且可读。
func TestLifecycleCleanupFailureKeepsLoad(t *testing.T) {
	t.Run("list fails", func(t *testing.T) {
		ctx := t.Context()
		sm := newLockFixture(t, 1)
		sm.graph = failingGraph{GraphDB: sm.graph, listDBs: true}

		require.NoError(t, sm.EnsureLoaded(ctx, "a"))
		release, err := sm.AcquireRead(ctx, "a")
		require.NoError(t, err)
		require.Equal(t, []string{"device:a"}, lockDeviceURIs(t, ctx, sm, "a"))
		release()
		requireLockFree(t, sm)
	})

	t.Run("clear fails", func(t *testing.T) {
		ctx := t.Context()
		sm := newLockFixture(t, 1)
		require.NoError(t, sm.EnsureLoaded(ctx, "a"))
		sm.graph = failingGraph{GraphDB: sm.graph, clearDB: true}

		require.NoError(t, sm.EnsureLoaded(ctx, "b")) // 超出上限，淘汰 a 失败
		require.True(t, sm.resident("a"), "a snapshot that failed to clear must stay registered")
		require.Equal(t, []string{"device:a"}, lockDeviceURIs(t, ctx, sm, "a"))
		require.Equal(t, []string{"device:b"}, lockDeviceURIs(t, ctx, sm, "b"))
		requireLockFree(t, sm)
	})
}

// TestLifecyclePinCount 验证同一个库被多次钉住时，要解钉同样多次才不再受保护，且解钉后不留残余项。
func TestLifecyclePinCount(t *testing.T) {
	sm := newLockFixture(t, 1)
	sm.lock.Lock()
	defer sm.lock.Unlock()

	sm.pin("a")
	sm.pin("a")
	sm.unpin("a")
	require.True(t, isPinned(sm, "a"), "a name pinned twice must stay pinned until unpinned twice")
	sm.unpin("a")
	require.False(t, isPinned(sm, "a"))
	require.Empty(t, sm.pinned, "unpinning must not leave stale entries")
}
