package snapshot

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

const (
	// lockWait 只用于发现死锁或写者未阻塞之类的挂起，不参与正常时序。
	lockWait = 3 * time.Second
	// hangLimit 是整个并发场景的上限，只在死锁时触发。
	hangLimit = 30 * time.Second
)

// newLockFixture 构造带内存仓储的管理器，并预置两个各含一个设备节点的快照 a、b。
// 快照只写入归档，尚未加载到图库。
func newLockFixture(t *testing.T, maxActive int) *SnapshotManager {
	t.Helper()
	ctx := t.Context()
	sm := NewSnapshotManager(newInMemoryGraph(t, ctx, 8), NewGraphLock(), "", maxActive,
		WithSnapshotRepository(repository.NewMemSnapshotRepository()))
	for _, name := range []string{"a", "b"} {
		_, err := sm.CreateFromData(ctx, name, lockNodes(name), nil)
		require.NoError(t, err)
	}
	return sm
}

// lockNodes 返回只含一个设备节点的图数据，节点 URI 为 device:<name>。
func lockNodes(name string) []assembler.Node {
	return []assembler.Node{{URI: "device:" + name, Labels: []string{"Device"}}}
}

// lockDeviceURIs 返回库 db 中全部设备节点的 URI。
func lockDeviceURIs(t *testing.T, ctx context.Context, sm *SnapshotManager, db string) []string {
	t.Helper()
	nodes, _, err := sm.graph.ListNodes(ctx, db, "Device", 0, 0)
	require.NoError(t, err)
	uris := make([]string, 0, len(nodes))
	for _, node := range nodes {
		uris = append(uris, node.URI)
	}
	return uris
}

// isPinned 报告库是否正被钉住：移交给读锁期间，cleanup 不淘汰它。
func isPinned(sm *SnapshotManager, name string) bool {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	return sm.pinned[name] > 0
}

// finishSoon 在协程里执行 fn 并限时等待，超时说明出现了死锁或泄漏的锁持有者。
// fn 不得调用 t 的方法：结果通过闭包写回，由测试协程断言。
func finishSoon(t *testing.T, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(hangLimit):
		t.Fatal("operation did not finish: possible deadlock")
	}
}

// runSoon 在限时协程里执行会取图锁的操作并返回它的错误。
func runSoon(t *testing.T, op func() error) error {
	t.Helper()
	var err error
	finishSoon(t, func() { err = op() })
	return err
}

// waitResult 限时等待协程返回的结果，只在挂起时失败。
func waitResult(t *testing.T, result <-chan error, what string) error {
	t.Helper()
	select {
	case err := <-result:
		return err
	case <-time.After(lockWait):
		t.Fatalf("%s did not finish", what)
		return nil
	}
}

// requireReadLease 断言管理器正持有图读锁：排斥写锁、与其他读锁共享。
func requireReadLease(t *testing.T, sm *SnapshotManager) {
	t.Helper()
	require.False(t, sm.lock.mu.TryLock(), "read lease must hold the graph lock")
	require.True(t, sm.lock.tryRLock(), "read lease must be shared")
	sm.lock.RUnlock()
}

// requireLockFree 断言图锁没有被任何协程持有。
func requireLockFree(t *testing.T, sm *SnapshotManager) {
	t.Helper()
	require.True(t, sm.lock.mu.TryLock(), "graph lock must be released")
	sm.lock.Unlock()
}
