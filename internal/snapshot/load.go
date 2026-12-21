package snapshot

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"time"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

type graphReplacer interface {
	ReplaceGraph(context.Context, string, []assembler.Node, []assembler.Relation) error
}

// EnsureLoaded 确保快照已加载到图数据库逻辑 DB。
// 优先从 PG Repository 的 compressed_graph_blob 解压恢复，若为空再回退至本地 YAML 归档导入。
// 内部通过 singleflight 按快照名归并并发加载，防止同一快照的并发查询（如 Device + Link）重复 BulkCreate 导致主键冲突或节点双写。
// default 是在线图，始终视为已加载；其余名称非法时返回 ErrInvalidSnapshotName。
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
	ready, _, err := sm.loaded(ctx, name)
	if err != nil || ready {
		return err
	}
	ch := sm.loadGroup.DoChan(name, func() (any, error) {
		loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		sm.archiveMu.RLock()
		defer sm.archiveMu.RUnlock()
		ready, exists, err := sm.loaded(loadCtx, name)
		if err != nil || ready {
			return nil, err
		}
		nodes, rels, err := sm.loadArchive(loadCtx, name)
		if err != nil {
			return nil, err
		}
		if exists {
			// 重启或清理失败后，同名逻辑库可能来自旧快照，不能追加写入。
			target, ok := sm.graph.(graphReplacer)
			if !ok {
				return nil, fmt.Errorf("snapshot graph does not support atomic replacement")
			}
			err = target.ReplaceGraph(loadCtx, name, nodes, rels)
		} else {
			err = sm.graph.BulkCreate(loadCtx, name, nodes, rels)
		}
		if err != nil {
			return nil, fmt.Errorf("bulk create: %w", err)
		}
		sm.mu.Lock()
		sm.lastAccess[name] = time.Now()
		sm.mu.Unlock()
		sm.cleanup(loadCtx)
		return nil, nil
	})
	select {
	case <-ctx.Done():
		return ctx.Err()
	case res := <-ch:
		return res.Err
	}
}

// loaded 在仓储模式下仅信任当前管理器已从归档加载的逻辑库。
func (sm *SnapshotManager) loaded(ctx context.Context, name string) (bool, bool, error) {
	exists, err := sm.graph.HasDB(ctx, name)
	if err != nil {
		return false, false, fmt.Errorf("has db: %w", err)
	}
	sm.mu.Lock()
	defer sm.mu.Unlock()
	_, known := sm.lastAccess[name]
	ready := exists && (sm.repo == nil || known)
	if ready {
		sm.lastAccess[name] = time.Now()
	}
	return ready, exists, nil
}

// cleanup 按 LRU 策略清理超出 maxActive 的活跃快照 DB。
// "default" 永不清理。单个 ClearDB 失败不中断整体清理。
func (sm *SnapshotManager) cleanup(ctx context.Context) {
	dbs, err := sm.graph.ListDBs(ctx)
	if err != nil {
		return
	}

	// 过滤 "default"，只处理快照 DB
	var snapshotDBs []string
	for _, db := range dbs {
		if db != "default" {
			snapshotDBs = append(snapshotDBs, db)
		}
	}

	if len(snapshotDBs) <= sm.maxActive {
		return
	}

	// 按 lastAccess 排序（LRU 最旧在前）
	sm.mu.Lock()
	sort.Slice(snapshotDBs, func(i, j int) bool {
		ti := sm.lastAccess[snapshotDBs[i]]
		tj := sm.lastAccess[snapshotDBs[j]]
		if ti.Equal(tj) {
			return snapshotDBs[i] < snapshotDBs[j] // 二级键：DB 名字典序，确保确定性
		}
		return ti.Before(tj)
	})
	sm.mu.Unlock()

	// 清理最旧的 N 个
	toRemove := len(snapshotDBs) - sm.maxActive
	for i := 0; i < toRemove; i++ {
		db := snapshotDBs[i]
		if err := sm.graph.ClearDB(ctx, db); err != nil {
			slog.Error("cleanup: failed to clear db", "db", db, "error", err)
			continue // 容错：单个失败不中断
		}
		sm.mu.Lock()
		delete(sm.lastAccess, db)
		sm.mu.Unlock()
	}
}
