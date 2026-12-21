package snapshot

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/graph"
)

// cloneHookGraphDB 在真实 GraphDB 之上拦截 CloneDB，用来注入失败或在克隆前后改变上下文。
type cloneHookGraphDB struct {
	graph.GraphDB
	hook func(ctx context.Context, from, to string) error
}

func (g *cloneHookGraphDB) CloneDB(ctx context.Context, from, to string) error {
	if g.hook != nil {
		return g.hook(ctx, from, to)
	}
	return g.GraphDB.CloneDB(ctx, from, to)
}

// restoreFixture 提供一个纯内存管理器：default 放在线节点，snap-a / snap-b 各放一个不同的节点。
type restoreFixture struct {
	mgr *SnapshotManager
	gdb *cloneHookGraphDB
}

func newRestoreFixture(t *testing.T, opts ...Option) *restoreFixture {
	t.Helper()
	base, err := graph.NewPGMemoryGraph(context.Background(), nil, 5)
	require.NoError(t, err)
	f := &restoreFixture{gdb: &cloneHookGraphDB{GraphDB: base}}
	for db, uri := range map[string]string{
		ReservedDBName: "device:live",
		"snap-a":       "device:a",
		"snap-b":       "device:b",
	} {
		node := []assembler.Node{{Labels: []string{"Resource", "Device"}, URI: uri, Props: map[string]any{"origin": db}}}
		require.NoError(t, f.gdb.BulkCreate(context.Background(), db, node, nil))
	}
	env := newNameTestEnv(t)
	f.mgr = NewSnapshotManager(f.gdb, NewGraphLock(), env.snapDir, 5, opts...)
	return f
}

// TestSnapshotManager_Restore_CloneFailureKeepsLiveGraph 克隆失败时在线图必须原样保留。
func TestSnapshotManager_Restore_CloneFailureKeepsLiveGraph(t *testing.T) {
	f := newRestoreFixture(t)
	boom := errors.New("clone failed")
	f.gdb.hook = func(context.Context, string, string) error { return boom }

	err := f.mgr.Restore(context.Background(), "snap-a")

	require.ErrorIs(t, err, boom)
	require.Equal(t, []string{"device:live"}, liveGraphURIs(t, f.gdb), "live graph must stay intact when the clone fails")
	require.Equal(t, "", f.mgr.ActiveSnapshot(), "a failed restore must not become the active snapshot")
}

// TestSnapshotManager_Restore_IgnoresRequestCancel 请求方断开不能打断已经开始的替换，克隆只受自身超时约束。
func TestSnapshotManager_Restore_IgnoresRequestCancel(t *testing.T) {
	f := newRestoreFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Restore 返回时会取消自己派生的上下文，所以要在克隆进行中取证
	var errAfterCancel error
	var deadline time.Time
	var hasDeadline bool
	f.gdb.hook = func(ctx context.Context, from, to string) error {
		cancel() // 客户端在克隆开始后断开
		errAfterCancel = ctx.Err()
		deadline, hasDeadline = ctx.Deadline()
		return f.gdb.GraphDB.CloneDB(ctx, from, to)
	}

	before := time.Now()
	require.NoError(t, f.mgr.Restore(ctx, "snap-a"))

	require.Equal(t, []string{"device:a"}, liveGraphURIs(t, f.gdb))
	require.Equal(t, "snap-a", f.mgr.ActiveSnapshot())
	require.NoError(t, errAfterCancel, "clone must not inherit the request cancellation")
	require.True(t, hasDeadline, "clone must run under its own deadline")
	require.WithinDuration(t, before.Add(defaultRestoreTimeout), deadline, 5*time.Second)
}

// TestSnapshotManager_Restore_TimeoutIsBounded 卡死的克隆会在 restoreTimeout 后被终止，在线图保持不变。
func TestSnapshotManager_Restore_TimeoutIsBounded(t *testing.T) {
	f := newRestoreFixture(t, WithRestoreTimeout(50*time.Millisecond))
	f.gdb.hook = func(ctx context.Context, _, _ string) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second): // 守卫：超时未生效时让测试尽快失败，而不是一直挂着
			return errors.New("clone context was not bounded")
		}
	}

	err := f.mgr.Restore(context.Background(), "snap-a")

	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Equal(t, []string{"device:live"}, liveGraphURIs(t, f.gdb))
	require.Equal(t, "", f.mgr.ActiveSnapshot())
}

// TestSnapshotManager_Restore_ConcurrentRestoresAreConsistent 并发恢复不同快照后，在线图必须恰好等于其中一个快照。
func TestSnapshotManager_Restore_ConcurrentRestoresAreConsistent(t *testing.T) {
	f := newRestoreFixture(t)
	names := []string{"snap-a", "snap-b"}
	const workers = 8

	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			errs <- f.mgr.Restore(context.Background(), name)
		}(names[i%len(names)])
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}

	uris := liveGraphURIs(t, f.gdb)
	require.Len(t, uris, 1, "live graph must equal exactly one snapshot, never a mix")
	require.Contains(t, []string{"device:a", "device:b"}, uris[0])
}
