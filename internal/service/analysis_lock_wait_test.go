package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// 分析读路径的锁等待与耗时。数值写进日志，只留一个宽松的耗时上限。
//
// 锁的语义（见 GraphLock 与 SnapshotManager）：
//   - 读在线图和已加载的快照取图读锁：写者持写锁期间排队，等待时长等于写者剩下的持锁时间；
//     读持读锁期间写者（同步、恢复、快照淘汰）排队，等待时长不超过一次读的耗时。
//   - 读未加载的快照先在图写锁内加载，加载期间其他读者全部排队，加载完换成读锁。
// ---------------------------------------------------------------------------

// TestAnalysisLockWait_ReadsWaitForWriter 验证写者持图写锁期间，读在线图和读已加载的快照都要等写锁释放才能读到数据，
// 并记录各读路径的等待时长：约等于写者剩下的持锁时间。
func TestAnalysisLockWait_ReadsWaitForWriter(t *testing.T) {
	f := newLockWaitFixture(t)
	ctx := t.Context()
	f.createSnapshot(t, "snap-warm")
	topology, blast := lockWantIdents(t, f.svc)
	paths := lockReadPaths(f.svc, "snap-warm", topology, blast)
	_, err := paths[2].read(ctx) // 先读一次，让快照加载进图库
	require.NoError(t, err)

	writer := holdGraphWrite(t, f.lock)
	writer.requireHeld(t)
	done := startReads(ctx, paths)
	requireNoneFinished(t, "a writer held the graph write lock", paths, done)

	unlockAt := writer.release(t)
	for i, p := range paths {
		wait := requireReadOutcome(t, p, done[i], unlockAt)
		t.Logf("%s: waited %v for the graph write lock (race=%v)", p.name, wait, raceDetectorEnabled)
	}
	requireGraphLockFree(t, f.lock)
}

// TestAnalysisLockWait_ColdReadWaitsForWriter 验证写者持图写锁期间读未加载的快照：先等写锁释放，再在写锁内加载，
// 等待时长是“写者剩下的持锁时间”加“一次加载”。
func TestAnalysisLockWait_ColdReadWaitsForWriter(t *testing.T) {
	f := newLockWaitFixture(t)
	ctx := t.Context()
	f.createSnapshot(t, "snap-cold")
	topology, blast := lockWantIdents(t, f.svc)
	paths := lockReadPaths(f.svc, "snap-cold", topology, blast)[2:]

	writer := holdGraphWrite(t, f.lock)
	writer.requireHeld(t)
	done := startReads(ctx, paths)
	requireNoneFinished(t, "a writer held the graph write lock", paths, done)

	unlockAt := writer.release(t)
	for i, p := range paths {
		out, ok := awaitRead(done[i], lockWait)
		require.True(t, ok, "%s did not finish", p.name)
		require.NoError(t, out.err, p.name)
		require.Equal(t, p.want, out.ident, p.name)
		require.False(t, out.done.Before(unlockAt), "%s finished before the graph lock was released", p.name)
		t.Logf("%s: waited %v = %v for the graph write lock + %v for the load (race=%v)",
			p.name, out.done.Sub(out.started), unlockAt.Sub(out.started), out.done.Sub(unlockAt), raceDetectorEnabled)
	}
	requireGraphLockFree(t, f.lock)
}

// TestAnalysisLockWait_ColdLoadBlocksReaders 验证快照冷加载持的是图写锁：加载期间读在线图也要排队。
func TestAnalysisLockWait_ColdLoadBlocksReaders(t *testing.T) {
	f := newLockWaitFixture(t)
	ctx := t.Context()
	f.createSnapshot(t, "snap-cold")
	topology, blast := lockWantIdents(t, f.svc)
	paths := lockReadPaths(f.svc, "snap-cold", topology, blast)
	gate := f.gdb.arm(t, "snap-cold")

	coldDone := startReads(ctx, paths[2:])
	select {
	case <-gate.entered:
	case <-time.After(lockWait):
		t.Fatal("cold read did not reach the graph load")
	}
	onlineDone := startReads(ctx, paths[:2])
	requireNoneFinished(t, "a snapshot was being loaded", paths[:2], onlineDone)

	openedAt := time.Now()
	gate.open()
	for i := range 2 {
		wait := requireReadOutcome(t, paths[i], onlineDone[i], openedAt)
		t.Logf("%s: waited %v while a snapshot was being loaded", paths[i].name, wait)
	}
	for i := 2; i < len(paths); i++ {
		requireReadOutcome(t, paths[i], coldDone[i-2], time.Time{})
	}
	requireGraphLockFree(t, f.lock)
}

// TestAnalysisLockWait_WriterWaitsForReader 验证读在线图期间持图读锁：写者要等这次读结束才能进入。
func TestAnalysisLockWait_WriterWaitsForReader(t *testing.T) {
	svc, _, lock, gdb := newAnalysisSnapshotFixture(t, 2)
	paused := pausedListGraph{gdb, make(chan struct{}), make(chan struct{})}
	svc.graph = paused
	ctx := t.Context()

	queried := make(chan error, 1)
	go func() {
		_, err := svc.QueryTopology(ctx, "Device", 10)
		queried <- err
	}()
	select {
	case <-paused.entered:
	case <-time.After(lockWait):
		t.Fatal("query did not reach the graph read")
	}

	entered := make(chan struct{})
	unlocked := make(chan struct{})
	go func() {
		lock.Lock()
		close(entered)
		lock.Unlock()
		close(unlocked)
	}()
	select {
	case <-entered:
		t.Fatal("writer entered the graph while it was being read")
	case <-time.After(negativeWindow):
		// 读图被暂停期间写者必须等待；这段时间只用于负向断言。
	}

	close(paused.proceed)
	select {
	case err := <-queried:
		require.NoError(t, err)
	case <-time.After(lockWait):
		t.Fatal("query did not finish")
	}
	select {
	case <-unlocked:
	case <-time.After(lockWait):
		t.Fatal("writer did not enter after the read")
	}
}

// TestAnalysisLockWait_CanceledRead 验证等图写锁期间调用方取消的两种结果：
// 快照读的等待随取消结束；在线读在图读锁上排队时不看 ctx，等写者释放锁后照常读完。
// 后者是现状：GraphLock 基于 sync.RWMutex，等待不可取消；内存图读图也不检查 ctx。
func TestAnalysisLockWait_CanceledRead(t *testing.T) {
	f := newLockWaitFixture(t)
	f.createSnapshot(t, "snap-cold")
	topology, _ := lockWantIdents(t, f.svc)
	writer := holdGraphWrite(t, f.lock)
	writer.requireHeld(t)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	paths := []analysisReadPath{
		{"canceled snapshot read", func(context.Context) (string, error) {
			return topologyIdent(f.svc.QueryTopologyWithSnapshot(ctx, "snap-cold", "Device", lockWaitLimit))
		}, ""},
		{"canceled online read", func(context.Context) (string, error) {
			return topologyIdent(f.svc.QueryTopology(ctx, "Device", lockWaitLimit))
		}, topology},
	}
	done := startReads(t.Context(), paths)
	requireNoneFinished(t, "a writer held the graph write lock", paths, done)

	cancel()
	out, ok := awaitRead(done[0], negativeWindow)
	require.True(t, ok, "snapshot read kept waiting after its context was canceled")
	require.ErrorIs(t, out.err, context.Canceled)

	out, ok = awaitRead(done[1], negativeWindow)
	require.False(t, ok, "online read returned while a writer held the graph write lock: %v", out.err)

	unlockAt := writer.release(t)
	wait := requireReadOutcome(t, paths[1], done[1], unlockAt)
	t.Logf("online read ignored cancellation: waited %v, then read the data", wait)
	requireGraphLockFree(t, f.lock)
}

// TestAnalysisLockWait_ReadLatency 记录无竞争时四条读路径的耗时与分配，以及快照冷读和热读的差别。
// 读持读锁的时间就是一次读的耗时，也是并发写者最多要等的时间。
func TestAnalysisLockWait_ReadLatency(t *testing.T) {
	f := newLockWaitFixture(t)
	ctx := t.Context()
	f.createSnapshot(t, "snap-warm")
	topology, blast := lockWantIdents(t, f.svc)
	paths := lockReadPaths(f.svc, "snap-warm", topology, blast)

	for _, p := range paths {
		_, err := p.read(ctx) // 快照的第一次读是冷加载，先读掉
		require.NoError(t, err, p.name)
		samples := make([]readSample, 0, lockWaitSamples)
		for range lockWaitSamples {
			sample := sampleRead(ctx, p.read)
			require.NoError(t, sample.err, p.name)
			require.Equal(t, p.want, sample.ident, p.name)
			samples = append(samples, sample)
		}
		med := medianRead(samples)
		requireReadWithinCeiling(t, p.name, med)
		t.Logf("%s: median=%v samples=%v allocs=%d bytes=%d (race=%v)",
			p.name, med.duration, readDurations(samples), med.allocs, med.bytes, raceDetectorEnabled)
	}

	// 冷读：几个尚未加载的快照各读一次；热读：同样的快照再读一次。
	cold := make([]readSample, 0, lockWaitSamples)
	warm := make([]readSample, 0, lockWaitSamples)
	for i := range lockWaitSamples {
		name := fmt.Sprintf("snap-cold-%d", i)
		f.createSnapshot(t, name)
		path := lockReadPaths(f.svc, name, topology, blast)[2]
		for _, reads := range []*[]readSample{&cold, &warm} {
			sample := sampleRead(ctx, path.read)
			require.NoError(t, sample.err, "%s on %s", path.name, name)
			require.Equal(t, topology, sample.ident, "%s on %s", path.name, name)
			*reads = append(*reads, sample)
		}
	}
	coldMed, warmMed := medianRead(cold), medianRead(warm)
	requireReadWithinCeiling(t, "cold snapshot read", coldMed)
	t.Logf("topology snapshot read, %d nodes: cold median=%v samples=%v allocs=%d bytes=%d; "+
		"warm median=%v samples=%v allocs=%d bytes=%d; load takes %.0f%% of the cold read (race=%v)",
		lockWaitDevices*3, coldMed.duration, readDurations(cold), coldMed.allocs, coldMed.bytes,
		warmMed.duration, readDurations(warm), warmMed.allocs, warmMed.bytes,
		float64(coldMed.duration-warmMed.duration)/float64(coldMed.duration)*100, raceDetectorEnabled)
	requireGraphLockFree(t, f.lock)
}

// requireReadWithinCeiling 挡住量级级别的耗时退化，只在未开竞态检测时生效。
func requireReadWithinCeiling(t *testing.T, what string, sample readSample) {
	t.Helper()
	if !raceDetectorEnabled && sample.duration >= lockWaitCeiling {
		t.Errorf("%s: median=%v, want < %v", what, sample.duration, lockWaitCeiling)
	}
}
