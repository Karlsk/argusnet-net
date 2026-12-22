package service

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
	"gitlab.com/pml/network-digital-twin/internal/snapshot"
)

const (
	// lockWait 只用于发现死锁或锁未释放之类的挂起，不参与正常时序。
	lockWait = 3 * time.Second
	// negativeWindow 是负向断言的观察窗口：被禁止的事件若发生，会在这个时间内出现。
	negativeWindow = 200 * time.Millisecond
	// hangLimit 是整个并发场景的上限，只在死锁时触发。
	hangLimit = 30 * time.Second
)

// analysisSnapshotGraph 返回一台以 name 命名的设备及其一块接口，用来识别读到了哪个逻辑库。
func analysisSnapshotGraph(name string) ([]assembler.Node, []assembler.Relation) {
	return []assembler.Node{
			{Labels: []string{"Resource", "Device"}, URI: "device:" + name, Props: map[string]any{"name": name}},
			{Labels: []string{"Interface"}, URI: "iface:" + name + "_GE1"},
		}, []assembler.Relation{
			{Type: "HAS_INTERFACE", From: "device:" + name, To: "iface:" + name + "_GE1"},
		}
}

// newAnalysisSnapshotFixture 构造共享同一把 GraphLock 的内存图、快照管理器和分析服务。
// 在线图和快照 snap-a、snap-b 各含一台以库名命名的设备；快照只写入归档，尚未加载到图库。
func newAnalysisSnapshotFixture(t *testing.T, maxActive int) (*AnalysisService, *snapshot.SnapshotManager, *snapshot.GraphLock, graph.GraphDB) {
	t.Helper()
	ctx := t.Context()
	nodes, rels := analysisSnapshotGraph("live")
	gdb := newTestPGMemoryGraph(t, "default", nodes, rels)
	lock := snapshot.NewGraphLock()
	mgr := snapshot.NewSnapshotManager(gdb, lock, "", maxActive,
		snapshot.WithSnapshotRepository(repository.NewMemSnapshotRepository()))
	for _, name := range []string{"snap-a", "snap-b"} {
		nodes, rels := analysisSnapshotGraph(name)
		_, err := mgr.CreateFromData(ctx, name, nodes, rels)
		require.NoError(t, err)
	}
	svc := NewAnalysisService(gdb, lock, WithAnalysisSnapshotManager(mgr))
	return svc, mgr, lock, gdb
}

// requireGraphLockFree 断言图锁空闲：写者不必等待即可进入临界区，返回时写锁已归还。
func requireGraphLockFree(t *testing.T, lock *snapshot.GraphLock) {
	t.Helper()
	entered := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		lock.Lock()
		close(entered) // 写者进入临界区即说明锁空闲
		lock.Unlock()
	}()
	select {
	case <-entered:
	case <-time.After(lockWait):
		t.Fatal("graph lock was not released")
	}
	select {
	case <-done:
	case <-time.After(lockWait):
		t.Fatal("writer did not release the graph lock")
	}
}

// requireSnapshotReads 验证两项分析在指定库上读到完整且正确的数据。
func requireSnapshotReads(t *testing.T, svc *AnalysisService, db string) {
	t.Helper()
	res, err := svc.QueryTopologyWithSnapshot(t.Context(), db, "Device", 10)
	require.NoError(t, err)
	require.Equal(t, 1, res.Count, "topology on %s", db)
	require.Equal(t, "device:"+db, res.Nodes[0]["uri"], "topology on %s", db)
	// 出向关系在同一个读锁内从同一个库读出
	require.Equal(t, "iface:"+db+"_GE1", res.Nodes[0]["HAS_INTERFACE"], "neighbors on %s", db)

	impact, err := svc.EvaluateBlastRadius(t.Context(), db, "device:"+db, 2)
	require.NoError(t, err)
	require.Equal(t, "device:"+db, impact.SourceNode, "blast radius on %s", db)
	require.Len(t, impact.PhysicalImpact.Interfaces, 1, "blast radius on %s", db)
}

// TestAnalysisSnapshotRead_LoadsSnapshot 验证查询和爆炸半径会自动加载快照、读到完整数据，并在返回前释放图锁。
func TestAnalysisSnapshotRead_LoadsSnapshot(t *testing.T) {
	svc, _, lock, _ := newAnalysisSnapshotFixture(t, 2)

	requireSnapshotReads(t, svc, "snap-a")
	requireGraphLockFree(t, lock)
	requireSnapshotReads(t, svc, "snap-b")
	requireGraphLockFree(t, lock)

	// 在线图不受影响，也不需要加载
	res, err := svc.QueryTopology(t.Context(), "Device", 10)
	require.NoError(t, err)
	require.Equal(t, "device:live", res.Nodes[0]["uri"])
	requireGraphLockFree(t, lock)
}

// TestAnalysisSnapshotRead_MissingSnapshot 验证快照不存在时两项分析都报未找到，并释放图锁。
func TestAnalysisSnapshotRead_MissingSnapshot(t *testing.T) {
	svc, _, lock, _ := newAnalysisSnapshotFixture(t, 2)
	for _, tc := range []struct {
		what string
		call func() error
	}{
		{"topology", func() error {
			_, err := svc.QueryTopologyWithSnapshot(t.Context(), "snap-missing", "Device", 10)
			return err
		}},
		{"blast radius", func() error {
			_, err := svc.EvaluateBlastRadius(t.Context(), "snap-missing", "device:snap-missing", 2)
			return err
		}},
	} {
		err := tc.call()
		require.ErrorContains(t, err, `ensure snapshot "snap-missing" loaded`, tc.what)
		require.ErrorIs(t, err, repository.ErrSnapshotNotFound, tc.what)
		requireGraphLockFree(t, lock)
	}
}

// TestAnalysisSnapshotRead_WithoutGraphLock 验证未注入 GraphLock 时读在线图不取锁，读快照仍由管理器加锁。
func TestAnalysisSnapshotRead_WithoutGraphLock(t *testing.T) {
	svc, _, _, _ := newAnalysisSnapshotFixture(t, 2)
	svc.lock = nil

	res, err := svc.QueryTopology(t.Context(), "Device", 10)
	require.NoError(t, err)
	require.Equal(t, "device:live", res.Nodes[0]["uri"])
	requireSnapshotReads(t, svc, "snap-a")
}

// pausedListGraph 在 ListNodes 处暂停，用来安排“查询读图期间”的并发时序。
type pausedListGraph struct {
	graph.GraphDB
	entered chan struct{}
	proceed chan struct{}
}

func (g pausedListGraph) ListNodes(ctx context.Context, db string, label string, offset, limit int) ([]assembler.Node, int, error) {
	close(g.entered)
	select {
	case <-ctx.Done():
		return nil, 0, ctx.Err()
	case <-g.proceed:
		return g.GraphDB.ListNodes(ctx, db, label, offset, limit)
	}
}

// TestAnalysisSnapshotRead_HoldsGraphLock 验证查询读图期间持图读锁：删除同一快照要等查询读完才执行。
func TestAnalysisSnapshotRead_HoldsGraphLock(t *testing.T) {
	svc, mgr, _, gdb := newAnalysisSnapshotFixture(t, 2)
	g := pausedListGraph{gdb, make(chan struct{}), make(chan struct{})}
	svc.graph = g
	ctx := t.Context()

	type outcome struct {
		res *TopologyResult
		err error
	}
	queried := make(chan outcome, 1)
	go func() {
		res, err := svc.QueryTopologyWithSnapshot(ctx, "snap-a", "Device", 10)
		queried <- outcome{res, err}
	}()
	select {
	case <-g.entered:
	case <-time.After(lockWait):
		t.Fatal("query did not reach the graph read")
	}

	deleted := make(chan error, 1)
	go func() { deleted <- mgr.Delete(ctx, "snap-a") }()
	select {
	case err := <-deleted:
		t.Fatalf("Delete finished while the snapshot was being read: %v", err)
	case <-time.After(negativeWindow):
		// 读图被暂停期间删除必须等待；这段时间只用于负向断言。
	}

	close(g.proceed)
	select {
	case out := <-queried:
		require.NoError(t, out.err)
		require.Equal(t, "device:snap-a", out.res.Nodes[0]["uri"])
	case <-time.After(lockWait):
		t.Fatal("query did not finish")
	}
	select {
	case err := <-deleted:
		require.NoError(t, err)
	case <-time.After(lockWait):
		t.Fatal("Delete did not finish after the read")
	}
	_, err := svc.QueryTopologyWithSnapshot(ctx, "snap-a", "Device", 10)
	require.ErrorIs(t, err, repository.ErrSnapshotNotFound)
}

// TestAnalysisSnapshotRead_UnderEvictionPressure 验证容量 1 下交替读取两个快照，
// 每次读到的都必须是被请求的那个快照，不会读到另一个库或空库。
func TestAnalysisSnapshotRead_UnderEvictionPressure(t *testing.T) {
	svc, _, lock, _ := newAnalysisSnapshotFixture(t, 1)
	ctx := t.Context()

	var wg sync.WaitGroup
	var mu sync.Mutex
	var problems []string
	for _, name := range []string{"snap-a", "snap-b"} {
		wg.Go(func() {
			for range 30 {
				res, err := svc.QueryTopologyWithSnapshot(ctx, name, "Device", 10)
				if err != nil {
					mu.Lock()
					problems = append(problems, fmt.Sprintf("topology on %s: %v", name, err))
					mu.Unlock()
					return
				}
				got := ""
				if len(res.Nodes) > 0 {
					got, _ = res.Nodes[0]["uri"].(string)
				}
				impact, err := svc.EvaluateBlastRadius(ctx, name, "device:"+name, 2)
				if err != nil || impact == nil || got != "device:"+name || impact.SourceNode != "device:"+name {
					mu.Lock()
					source := ""
					if impact != nil {
						source = impact.SourceNode
					}
					problems = append(problems, fmt.Sprintf("read %s: topology has %d nodes (first %q), blast radius source %q, error %v",
						name, len(res.Nodes), got, source, err))
					mu.Unlock()
					return
				}
			}
		})
	}
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(hangLimit):
		t.Fatal("readers did not finish: possible deadlock")
	}
	require.Empty(t, problems)
	requireGraphLockFree(t, lock)
}
