package snapshot

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"time"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

// graphReplacer 是支持整体替换逻辑库的图驱动。
// 未受信的同名逻辑库可能来自旧快照，只能整体替换，不能追加写入。
type graphReplacer interface {
	ReplaceGraph(context.Context, string, []assembler.Node, []assembler.Relation) error
}

const (
	// loadTimeout 是单次冷加载的时间上限，加载后的淘汰另计同样的时限。
	loadTimeout = 30 * time.Second
	// maxReadRetries 是读锁复核未命中时的重试次数，超过后改为钉住快照再加读锁。
	maxReadRetries = 3
)

// EnsureLoaded 确保快照已加载到图数据库逻辑 DB。
// 优先从 PG Repository 的 compressed_graph_blob 解压恢复，若为空再回退至本地 YAML 归档导入。
// 内部通过 singleflight 按快照名归并并发加载，防止同一快照的并发查询（如 Device + Link）重复 BulkCreate 导致主键冲突或节点双写。
// default 是在线图，始终视为已加载；其余名称非法时返回 ErrInvalidSnapshotName。
// 未命中时在图写锁内复核、加载并淘汰最旧的快照库，因此不得在持有 GraphLock 时调用。
func (sm *SnapshotManager) EnsureLoaded(ctx context.Context, name string) error {
	// 绝不能把同名的遗留归档加载进在线图
	if name == ReservedDBName {
		return nil
	}
	if err := validateSnapshotName(name); err != nil {
		return err
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	// 读锁可得时直接复核。写者持锁或排队时跳过，由 singleflight 在写锁内复核。
	if sm.lock.tryRLock() {
		ready, _, err := func() (bool, bool, error) { defer sm.lock.RUnlock(); return sm.loaded(ctx, name) }()
		if err != nil || ready {
			return err
		}
	}
	// 加载不跟随首个请求取消：其他等待者仍需要这次加载的结果，各自可以独立取消等待。
	ch := sm.loadGroup.DoChan(name, func() (any, error) {
		sm.lock.Lock()
		defer sm.lock.Unlock()
		return nil, sm.ensureLocked(context.WithoutCancel(ctx), name)
	})
	select {
	case <-ctx.Done():
		return ctx.Err()
	case res := <-ch:
		return res.Err
	}
}

// readDefault 在读锁内读取在线图全图。
func (sm *SnapshotManager) readDefault(ctx context.Context) (*assembler.GraphModel, error) {
	sm.lock.RLock()
	defer sm.lock.RUnlock()
	return sm.graph.GetFullGraph(ctx, ReservedDBName)
}

// ensureLocked 要求已持图写锁：复核、加载，再淘汰超出 maxActive 的最旧快照库。
// 快照本就已绪时只刷新访问时间，不执行淘汰。禁止在写锁内等待 singleflight 中的其他加载者。
func (sm *SnapshotManager) ensureLocked(ctx context.Context, name string) error {
	ctx, cancel := context.WithTimeout(ctx, loadTimeout)
	defer cancel()
	changed, err := sm.loadLocked(ctx, name)
	if err != nil || !changed {
		return err
	}
	sm.cleanupAfterLoad(ctx)
	return nil
}

// cleanupAfterLoad 要求已持图写锁。淘汰另起时限：加载已经成功，淘汰超时只记日志，不把加载报告为失败。
func (sm *SnapshotManager) cleanupAfterLoad(ctx context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), loadTimeout)
	defer cancel()
	sm.cleanup(ctx)
}

// loadLocked 要求已持图写锁，返回是否真的执行了加载。由调用方在所有待使用的库就绪后选择淘汰时机。
func (sm *SnapshotManager) loadLocked(ctx context.Context, name string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if name == ReservedDBName {
		return false, nil
	}
	// 归档读锁的等待计入加载时限：持着图写锁等一次卡住的归档写入，会拖住所有读图。
	if err := lockBounded(ctx, &sm.archiveMu, false); err != nil {
		return false, fmt.Errorf("acquire archive lock: %w", err)
	}
	defer sm.archiveMu.RUnlock()

	ready, stale, err := sm.loaded(ctx, name)
	if err != nil || ready {
		return false, err
	}
	nodes, rels, err := sm.loadArchive(ctx, name)
	if err != nil {
		return false, err
	}
	if stale {
		target, ok := sm.graph.(graphReplacer)
		if !ok {
			return false, fmt.Errorf("snapshot graph does not support atomic replacement")
		}
		err = target.ReplaceGraph(ctx, name, nodes, rels)
	} else {
		err = sm.graph.BulkCreate(ctx, name, nodes, rels)
	}
	if err != nil {
		return false, fmt.Errorf("bulk create: %w", err)
	}
	sm.markLoaded(name)
	return true, nil
}

// AcquireRead 为多步读取逻辑库加锁：先加载，再持读锁复核期间未被淘汰或删除，返回的一律是读锁。
// default 是在线图，只加读锁。调用方不得已持 GraphLock，成功后必须执行返回的 release()。
func (sm *SnapshotManager) AcquireRead(ctx context.Context, name string) (release func(), err error) {
	if name == ReservedDBName {
		sm.lock.RLock()
		return sm.lock.RUnlock, nil
	}
	for range maxReadRetries {
		if err := sm.EnsureLoaded(ctx, name); err != nil {
			return nil, err
		}
		sm.lock.RLock()
		if sm.resident(name) {
			return sm.lock.RUnlock, nil
		}
		sm.lock.RUnlock()
	}
	// 复核连续未命中，说明并发加载在反复淘汰该快照。钉住它再取读锁，保证请求能够完成。
	return sm.acquirePinned(ctx, name)
}

// acquirePinned 持图写锁加载并钉住这些库，其间的淘汰会跳过它们；取得读锁后解钉，返回读锁。
// 多个库必须在同一次调用中申请：持有读锁时再取写锁会死锁。
func (sm *SnapshotManager) acquirePinned(ctx context.Context, names ...string) (release func(), err error) {
	sm.lock.Lock()
	sm.pin(names...)
	err = sm.ensureAllLocked(ctx, names)
	sm.lock.Unlock()
	if err != nil {
		sm.unpin(names...)
		return nil, err
	}

	sm.lock.RLock()
	sm.unpin(names...)
	for _, name := range names {
		// 淘汰不会碰被钉住的库，此时不在内存说明快照在交接期间被删除。
		if !sm.resident(name) {
			sm.lock.RUnlock()
			return nil, fmt.Errorf("snapshot removed while acquiring read lock: %w", repository.ErrSnapshotNotFound)
		}
	}
	return sm.lock.RUnlock, nil
}

// ensureAllLocked 要求已持图写锁，依次复核并加载这些库，遇到错误即返回。
func (sm *SnapshotManager) ensureAllLocked(ctx context.Context, names []string) error {
	for _, name := range names {
		if err := sm.ensureLocked(ctx, name); err != nil {
			return err
		}
	}
	return nil
}

// resident 在图锁内判断快照是否由当前管理器加载且未被淘汰或删除。
func (sm *SnapshotManager) resident(name string) bool {
	if name == ReservedDBName {
		return true
	}
	sm.mu.Lock()
	defer sm.mu.Unlock()
	_, ok := sm.lastAccess[name]
	return ok
}

// markLoaded 登记快照已加载，并记为最近使用。
func (sm *SnapshotManager) markLoaded(name string) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	sm.lastAccess[name] = time.Now()
}

// pin 标记库正在移交给读锁，cleanup 暂不淘汰它。要求已持图写锁。
func (sm *SnapshotManager) pin(names ...string) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	for _, name := range names {
		sm.pinned[name]++
	}
}

// unpin 解除 pin 的标记，names 须与对应 pin 的一致。不要求持图锁。
func (sm *SnapshotManager) unpin(names ...string) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	for _, name := range names {
		if sm.pinned[name] <= 1 {
			delete(sm.pinned, name)
		} else {
			sm.pinned[name]--
		}
	}
}

// loaded 判断快照是否就绪，并指出图库里是否有未受信的同名逻辑库（需要整体替换）。
// 仓储模式下只信任当前管理器加载过的库。已加载过的库直接就绪：空快照没有数据，
// HasDB 会返回 false，不必再查询图库。未加载过却被信任的库在此补记标记，保证就绪与标记一致。
func (sm *SnapshotManager) loaded(ctx context.Context, name string) (ready, stale bool, err error) {
	if sm.resident(name) {
		sm.markLoaded(name)
		return true, false, nil
	}
	exists, err := sm.graph.HasDB(ctx, name)
	if err != nil {
		return false, false, fmt.Errorf("has db: %w", err)
	}
	ready = exists && sm.repo == nil
	if ready {
		sm.markLoaded(name)
	}
	return ready, exists && !ready, nil
}

// cleanup 按 LRU 策略清理超出 maxActive 的活跃快照 DB，必须已持图写锁。
// "default" 永不清理，上限至少为 1，避免把刚加载的库立即淘汰；正在移交给读锁的库暂不淘汰。
// 单个 ClearDB 失败不中断整体清理。
func (sm *SnapshotManager) cleanup(ctx context.Context) {
	dbs, err := sm.graph.ListDBs(ctx)
	if err != nil {
		slog.WarnContext(ctx, "list snapshot databases for cleanup", "error", err)
		return
	}

	snapshotDBs := make([]string, 0, len(dbs))
	for _, db := range dbs {
		if db != ReservedDBName {
			snapshotDBs = append(snapshotDBs, db)
		}
	}
	limit := max(1, sm.maxActive)
	if len(snapshotDBs) <= limit {
		return
	}

	// 按 lastAccess 排序（LRU 最旧在前），并剔除正在移交给读锁的库
	evictable := make([]string, 0, len(snapshotDBs))
	sm.mu.Lock()
	sort.Slice(snapshotDBs, func(i, j int) bool {
		ti, tj := sm.lastAccess[snapshotDBs[i]], sm.lastAccess[snapshotDBs[j]]
		if ti.Equal(tj) {
			return snapshotDBs[i] < snapshotDBs[j] // 二级键：DB 名字典序，确保确定性
		}
		return ti.Before(tj)
	})
	for _, db := range snapshotDBs {
		if sm.pinned[db] == 0 {
			evictable = append(evictable, db)
		}
	}
	sm.mu.Unlock()

	// 清理最旧的 N 个。被钉住的库会让实际清理少于 N 个，下次加载时再补齐。
	for _, db := range evictable[:min(len(snapshotDBs)-limit, len(evictable))] {
		if err := sm.graph.ClearDB(ctx, db); err != nil {
			slog.ErrorContext(ctx, "cleanup: failed to clear db", "db", db, "error", err)
			continue // 容错：单个失败不中断
		}
		sm.forgetLoaded(db)
	}
}

// diffGraphs 保证比较期间两端都受图锁保护。
// 容量不小于 2 时持读锁；容量不足时两端无法同时驻留，在写锁内补载后比较，比较结束才恢复上限。
func (sm *SnapshotManager) diffGraphs(ctx context.Context, a, b string) (*graph.GraphDiff, error) {
	if sm.maxActive >= 2 || a == b || a == ReservedDBName || b == ReservedDBName {
		return sm.diffUnderReadLock(ctx, a, b)
	}

	sm.lock.Lock()
	defer sm.lock.Unlock()
	loadCtx, cancel := context.WithTimeout(ctx, loadTimeout)
	defer cancel()
	if _, err := sm.loadLocked(loadCtx, a); err != nil {
		return nil, fmt.Errorf("ensure loaded a: %w", err)
	}
	if _, err := sm.loadLocked(loadCtx, b); err != nil {
		return nil, fmt.Errorf("ensure loaded b: %w", err)
	}
	defer sm.cleanupAfterLoad(ctx)
	return sm.graph.DiffDBs(ctx, a, b)
}

// diffUnderReadLock 先加载两端再持读锁比较。加读锁前若发生淘汰，改为钉住两端后比较，仍持读锁。
func (sm *SnapshotManager) diffUnderReadLock(ctx context.Context, a, b string) (*graph.GraphDiff, error) {
	if err := sm.EnsureLoaded(ctx, a); err != nil {
		return nil, fmt.Errorf("ensure loaded a: %w", err)
	}
	if err := sm.EnsureLoaded(ctx, b); err != nil {
		return nil, fmt.Errorf("ensure loaded b: %w", err)
	}

	sm.lock.RLock()
	if !sm.resident(a) || !sm.resident(b) {
		sm.lock.RUnlock()
		release, err := sm.acquirePinned(ctx, a, b)
		if err != nil {
			return nil, err
		}
		defer release()
	} else {
		defer sm.lock.RUnlock()
	}
	return sm.graph.DiffDBs(ctx, a, b)
}
