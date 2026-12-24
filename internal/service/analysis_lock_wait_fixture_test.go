package service

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/engine"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/snapshot"
)

// 分析读路径锁等待用例共用的图、夹具和读路径，用例在 analysis_lock_wait_test.go。

const (
	// lockWaitDevices 是测量用图的设备数：每台两块接口，相邻设备的接口相连，节点数是它的三倍。
	lockWaitDevices = 1000
	// lockWaitSource 和 lockWaitDepth 是爆炸半径分析的故障源（中间那台设备）与深度。
	lockWaitSource = "device:D0500"
	lockWaitDepth  = 3
	// lockWaitLimit 是拓扑分页的页大小。
	lockWaitLimit = 100
	// lockWaitSamples 是取中位数的采样次数，必须是奇数。
	lockWaitSamples = 5
	// lockWaitMaxActive 是测量用快照管理器可同时驻留的快照数，取大一些，避免测量途中发生淘汰。
	lockWaitMaxActive = 16
	// lockWaitCeiling 是无竞争时一次读的耗时上限，约为本机实测值的百倍，只在未开竞态检测时断言。
	// 它挡的是量级级别的退化，不是性能目标。
	lockWaitCeiling = 2 * time.Second
)

// lockWaitGraph 生成 devices 台设备，每台两块接口，前一台的 GE1 连到后一台的 GE0。
func lockWaitGraph(devices int) ([]assembler.Node, []assembler.Relation) {
	nodes := make([]assembler.Node, 0, devices*3)
	rels := make([]assembler.Relation, 0, devices*3)
	for i := range devices {
		id := fmt.Sprintf("D%04d", i)
		nodes = append(nodes,
			assembler.Node{Labels: []string{"Resource", "Device"}, URI: "device:" + id, Props: map[string]any{"hostname": "r-" + id}},
			assembler.Node{Labels: []string{"Interface"}, URI: "iface:" + id + "_GE0"},
			assembler.Node{Labels: []string{"Interface"}, URI: "iface:" + id + "_GE1"},
		)
		rels = append(rels,
			assembler.Relation{Type: "HAS_INTERFACE", From: "device:" + id, To: "iface:" + id + "_GE0"},
			assembler.Relation{Type: "HAS_INTERFACE", From: "device:" + id, To: "iface:" + id + "_GE1"},
		)
		if i > 0 {
			rels = append(rels, assembler.Relation{Type: "CONNECTS_TO",
				From: fmt.Sprintf("iface:D%04d_GE1", i-1), To: "iface:" + id + "_GE0"})
		}
	}
	return nodes, rels
}

// lockWaitFixture 是共享同一把 GraphLock 的内存图、快照管理器和分析服务，在线图有 lockWaitDevices 台设备。
type lockWaitFixture struct {
	svc  *AnalysisService
	mgr  *snapshot.SnapshotManager
	lock *snapshot.GraphLock
	gdb  *gatedLoadGraph
}

func newLockWaitFixture(t *testing.T) *lockWaitFixture {
	t.Helper()
	nodes, rels := lockWaitGraph(lockWaitDevices)
	gdb := &gatedLoadGraph{GraphDB: newTestPGMemoryGraph(t, "default", nodes, rels)}
	lock := snapshot.NewGraphLock()
	mgr := snapshot.NewSnapshotManager(gdb, lock, "", lockWaitMaxActive,
		snapshot.WithSnapshotRepository(repository.NewMemSnapshotRepository()))
	return &lockWaitFixture{
		svc:  NewAnalysisService(gdb, lock, WithAnalysisSnapshotManager(mgr)),
		mgr:  mgr,
		lock: lock,
		gdb:  gdb,
	}
}

// createSnapshot 用在线图的同一份数据建一个快照。快照只写入归档，读它之前不会加载进图库。
func (f *lockWaitFixture) createSnapshot(t *testing.T, name string) {
	t.Helper()
	nodes, rels := lockWaitGraph(lockWaitDevices)
	_, err := f.mgr.CreateFromData(t.Context(), name, nodes, rels)
	require.NoError(t, err)
}

// gatedLoadGraph 包装驱动，用来安排“快照加载写图期间”的并发时序：
// arm 之后，第一次往指定库 BulkCreate（即冷加载写图）先在 entered 上通知，等 open 才继续。
type gatedLoadGraph struct {
	graph.GraphDB
	gate atomic.Pointer[loadGate]
}

// loadGate 是一次冷加载写图的闸门。
type loadGate struct {
	db      string
	entered chan struct{}
	proceed chan struct{}
	opened  sync.Once
}

func (g *gatedLoadGraph) BulkCreate(ctx context.Context, db string, nodes []assembler.Node, rels []assembler.Relation) error {
	gate := g.gate.Load()
	if gate != nil && db == gate.db && g.gate.CompareAndSwap(gate, nil) {
		close(gate.entered)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-gate.proceed:
		}
	}
	return g.GraphDB.BulkCreate(ctx, db, nodes, rels)
}

// arm 武装闸门：下一次往 db 写图时暂停，测试结束时自动放行。
func (g *gatedLoadGraph) arm(t *testing.T, db string) *loadGate {
	t.Helper()
	gate := &loadGate{db: db, entered: make(chan struct{}), proceed: make(chan struct{})}
	g.gate.Store(gate)
	t.Cleanup(gate.open)
	return gate
}

// open 放行被暂停的写图，可重复调用。
func (g *loadGate) open() {
	g.opened.Do(func() { close(g.proceed) })
}

// analysisReadPath 是一条分析读路径。ident 把读到的内容压成可比较的标识。
type analysisReadPath struct {
	name string
	read func(ctx context.Context) (string, error)
	want string
}

// lockWantIdents 在无竞争的在线图上读出两类查询应有的标识。
func lockWantIdents(t *testing.T, svc *AnalysisService) (topology, blast string) {
	t.Helper()
	topology, err := topologyIdent(svc.QueryTopology(t.Context(), "Device", lockWaitLimit))
	require.NoError(t, err)
	blast, err = blastIdent(svc.EvaluateBlastRadius(t.Context(), "", lockWaitSource, lockWaitDepth))
	require.NoError(t, err)
	require.NotEqual(t, fmt.Sprintf("source=%s affected=0", lockWaitSource), blast)
	return topology, blast
}

// lockReadPaths 返回四条读路径：在线图和快照 snap 上的拓扑分页与爆炸半径，前两条读在线图。
func lockReadPaths(svc *AnalysisService, snap, topology, blast string) []analysisReadPath {
	return []analysisReadPath{
		{"topology online", func(ctx context.Context) (string, error) {
			return topologyIdent(svc.QueryTopology(ctx, "Device", lockWaitLimit))
		}, topology},
		{"blast radius online", func(ctx context.Context) (string, error) {
			return blastIdent(svc.EvaluateBlastRadius(ctx, "", lockWaitSource, lockWaitDepth))
		}, blast},
		{"topology snapshot " + snap, func(ctx context.Context) (string, error) {
			return topologyIdent(svc.QueryTopologyWithSnapshot(ctx, snap, "Device", lockWaitLimit))
		}, topology},
		{"blast radius snapshot " + snap, func(ctx context.Context) (string, error) {
			return blastIdent(svc.EvaluateBlastRadius(ctx, snap, lockWaitSource, lockWaitDepth))
		}, blast},
	}
}

// topologyIdent 把拓扑结果压成“页内节点数和第一个节点”。
func topologyIdent(res *TopologyResult, err error) (string, error) {
	if err != nil {
		return "", err
	}
	first := ""
	if len(res.Nodes) > 0 {
		first, _ = res.Nodes[0]["uri"].(string)
	}
	return fmt.Sprintf("count=%d first=%s", res.Count, first), nil
}

// blastIdent 把爆炸半径结果压成“故障源和受影响节点数”。
func blastIdent(res *engine.ImpactResult, err error) (string, error) {
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("source=%s affected=%d", res.SourceNode, len(res.AffectedNodes)), nil
}

// readOutcome 是一次并发读的结果：标识、错误、起止时刻。
type readOutcome struct {
	ident   string
	err     error
	started time.Time
	done    time.Time
}

// startReads 为每条读路径起一个 goroutine 同时发起读，返回各自的完成通道。
// 通道带缓冲，goroutine 发完结果就退出，测试提前失败也不会泄漏。
func startReads(ctx context.Context, paths []analysisReadPath) []chan readOutcome {
	done := make([]chan readOutcome, len(paths))
	for i, p := range paths {
		done[i] = make(chan readOutcome, 1)
		go func() {
			started := time.Now()
			ident, err := p.read(ctx)
			done[i] <- readOutcome{ident: ident, err: err, started: started, done: time.Now()}
		}()
	}
	return done
}

// requireNoneFinished 在观察窗口内等各读路径：任何一条读完都说明它没有等锁。
func requireNoneFinished(t *testing.T, blockedBy string, paths []analysisReadPath, done []chan readOutcome) {
	t.Helper()
	expired := make(chan struct{})
	timer := time.AfterFunc(negativeWindow, func() { close(expired) })
	defer timer.Stop()
	for i, p := range paths {
		select {
		case out := <-done[i]:
			t.Fatalf("%s finished while %s: ident %q, error %v", p.name, blockedBy, out.ident, out.err)
		case <-expired:
		}
	}
}

// awaitRead 在 within 内等一个读返回，超时返回 false。
func awaitRead(ch chan readOutcome, within time.Duration) (readOutcome, bool) {
	select {
	case out := <-ch:
		return out, true
	case <-time.After(within):
		return readOutcome{}, false
	}
}

// requireReadOutcome 等一个读完成，校验结果和不早于 notBefore，返回它的耗时。
func requireReadOutcome(t *testing.T, p analysisReadPath, ch chan readOutcome, notBefore time.Time) time.Duration {
	t.Helper()
	out, ok := awaitRead(ch, lockWait)
	require.True(t, ok, "%s did not finish", p.name)
	require.NoError(t, out.err, p.name)
	require.Equal(t, p.want, out.ident, p.name)
	require.False(t, out.done.Before(notBefore), "%s finished before the graph lock was released", p.name)
	return out.done.Sub(out.started)
}

// graphWriter 在 goroutine 里持图写锁：held 关闭表示已持有，release 归还并返回归还时刻。
type graphWriter struct {
	lock       *snapshot.GraphLock
	held       chan struct{}
	giveBack   chan struct{}
	releasing  sync.Once
	releasedAt chan time.Time
}

// holdGraphWrite 起一个写者持图写锁，测试结束时自动归还。
func holdGraphWrite(t *testing.T, lock *snapshot.GraphLock) *graphWriter {
	t.Helper()
	w := &graphWriter{
		lock:       lock,
		held:       make(chan struct{}),
		giveBack:   make(chan struct{}),
		releasedAt: make(chan time.Time, 1),
	}
	t.Cleanup(w.releaseLock)
	go func() {
		lock.Lock()
		close(w.held)
		<-w.giveBack
		w.releasedAt <- time.Now()
		lock.Unlock()
	}()
	return w
}

// requireHeld 等写者拿到写锁。
func (w *graphWriter) requireHeld(t *testing.T) {
	t.Helper()
	select {
	case <-w.held:
	case <-time.After(lockWait):
		t.Fatal("writer did not acquire the graph lock")
	}
}

// release 归还写锁并返回归还时刻；可重复调用，之后调用返回零值。
func (w *graphWriter) release(t *testing.T) time.Time {
	t.Helper()
	w.releaseLock()
	select {
	case at := <-w.releasedAt:
		return at
	case <-time.After(lockWait):
		t.Fatal("writer did not release the graph lock")
		return time.Time{}
	}
}

func (w *graphWriter) releaseLock() {
	w.releasing.Do(func() { close(w.giveBack) })
}

// readSample 是一次读的耗时与分配。
type readSample struct {
	ident    string
	err      error
	duration time.Duration
	allocs   uint64 // 期间分配的堆对象数
	bytes    uint64 // 期间分配的字节数
}

// sampleRead 先回收一次堆再计时并统计分配，减少上一次读留下的垃圾对本次的干扰。
func sampleRead(ctx context.Context, read func(ctx context.Context) (string, error)) readSample {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	start := time.Now()
	ident, err := read(ctx)
	duration := time.Since(start)
	runtime.ReadMemStats(&after)
	return readSample{
		ident: ident, err: err, duration: duration,
		allocs: after.Mallocs - before.Mallocs, bytes: after.TotalAlloc - before.TotalAlloc,
	}
}

// medianRead 返回奇数个样本里耗时居中的那一个。
func medianRead(samples []readSample) readSample {
	sorted := slices.Clone(samples)
	slices.SortFunc(sorted, func(a, b readSample) int { return int(a.duration - b.duration) })
	return sorted[len(sorted)/2]
}

// readDurations 返回各样本的耗时，用于日志。
func readDurations(samples []readSample) []time.Duration {
	out := make([]time.Duration, len(samples))
	for i, s := range samples {
		out[i] = s.duration
	}
	return out
}
