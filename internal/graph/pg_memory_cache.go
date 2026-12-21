// Package graph 封装图数据库驱动层。
// pg_memory_cache.go 维护 PGMemoryGraph 的内存图驻留：逻辑库懒加载、读取期间的加锁约定、LRU 淘汰与失效清理。
package graph

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"time"
)

// getOrCreateMemDBLocked 返回逻辑库的内存图，不存在时创建空图。调用方须持有 g.mu 写锁。
func (g *pgMemoryGraph) getOrCreateMemDBLocked(db string) *memDB {
	mdb, ok := g.dbs[db]
	if !ok {
		mdb = newMemDB()
		g.dbs[db] = mdb
	}
	return mdb
}

// dropMemDBLocked 丢弃逻辑 DB 的内存图并同步清理 LRU 簿记，避免留下指向已不驻留逻辑库的残留条目。
// 调用方须持有 g.mu 写锁。
func (g *pgMemoryGraph) dropMemDBLocked(db string) {
	delete(g.dbs, db)
	g.lruMu.Lock()
	delete(g.lastAccess, db)
	g.lruMu.Unlock()
}

// invalidateOnUnknownCommit 在提交结果未知时丢弃相关逻辑库的内存图：PG 侧可能已经提交，
// 内存里的旧内容不再可信，下次访问时重新从 PG17 加载，避免热视图与持久层长期不一致。
// 调用方须持有 g.mu 写锁。
func (g *pgMemoryGraph) invalidateOnUnknownCommit(err error, dbs ...string) {
	if !errors.Is(err, errCommitOutcomeUnknown) {
		return
	}
	for _, db := range dbs {
		if _, resident := g.dbs[db]; resident {
			g.dropMemDBLocked(db)
			slog.Warn("pg_memory dropped in-memory db after uncertain commit", "db", db)
		}
	}
}

// touchLRU 刷新逻辑库的 LRU 访问时间；default 逻辑库常驻、不参与淘汰，不做簿记。
func (g *pgMemoryGraph) touchLRU(db string) {
	if db == defaultLogicalDB {
		return
	}
	g.lruMu.Lock()
	g.lastAccess[db] = time.Now()
	g.lruMu.Unlock()
}

// touchLoadedLRU 刷新已驻留逻辑库的访问时间；mdb 为 nil 表示该库为空、未驻留，不做任何 LRU 簿记。
func (g *pgMemoryGraph) touchLoadedLRU(db string, mdb *memDB) {
	if mdb != nil {
		g.touchLRU(db)
	}
}

// readLock 标识一次读取所持有的锁。
type readLock uint8

const (
	readLockNone      readLock = iota // 目标为空，无需持锁
	readLockShared                    // 读锁，其它读者可并发读取
	readLockExclusive                 // 写锁，懒加载与读取在同一把锁内完成
)

// readGuard 持有一次读取期间获得的锁：目标已驻留时只持读锁，其它读者可并发读取；
// 目标需要懒加载时持写锁直到读取结束，避免目标在加载之后、读取之前被并发写触发的 LRU 淘汰。
type readGuard struct {
	g    *pgMemoryGraph
	lock readLock
}

// release 释放读取期间持有的锁；每次成功 acquireRead 之后必须且只能调用一次。
func (r readGuard) release() {
	switch r.lock {
	case readLockShared:
		r.g.mu.RUnlock()
	case readLockExclusive:
		r.g.mu.Unlock()
	case readLockNone:
	}
}

// acquireRead 取得可读取的逻辑库内存图，nil 表示该库为空（调用方按空结果处理）。
// 已驻留的目标在同一次读锁持有内完成"确认驻留 + 取引用"，不存在被并发写淘汰的间隙；
// 未驻留的目标则把懒加载与读取放进同一把写锁，读取结束才释放，读到的始终是真实内容。
func (g *pgMemoryGraph) acquireRead(ctx context.Context, db string) (*memDB, readGuard, error) {
	g.mu.RLock()
	if mdb, ok := g.dbs[db]; ok {
		g.touchLRU(db)
		return mdb, readGuard{g: g, lock: readLockShared}, nil
	}
	g.mu.RUnlock()

	if g.store == nil {
		return nil, readGuard{}, nil
	}

	g.mu.Lock()
	if mdb, ok := g.dbs[db]; ok {
		g.touchLRU(db)
		return mdb, readGuard{g: g, lock: readLockExclusive}, nil
	}
	mdb, err := g.loadIfAbsentLocked(ctx, db)
	if err != nil || mdb == nil {
		g.mu.Unlock()
		return nil, readGuard{}, err
	}
	g.touchLRU(db)
	g.evictLRULocked(db)
	return mdb, readGuard{g: g, lock: readLockExclusive}, nil
}

// loadIfAbsentLocked 在逻辑库未驻留时从 PG17 懒加载并纳入内存索引，返回其内存图，nil 表示该库为空。
// 调用方须持有 g.mu 写锁，并负责在加载之后刷新 LRU 访问时间、执行淘汰。
func (g *pgMemoryGraph) loadIfAbsentLocked(ctx context.Context, db string) (*memDB, error) {
	if mdb, ok := g.dbs[db]; ok {
		return mdb, nil
	}
	mdb, err := g.loadDBFromPG(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("lazy load logical db %q: %w", db, err)
	}
	if mdb.isEmpty() {
		return nil, nil
	}
	g.dbs[db] = mdb
	return mdb, nil
}

func (g *pgMemoryGraph) evictLRULocked(exclude ...string) {
	pinned := make(map[string]struct{}, len(exclude)+1)
	pinned[defaultLogicalDB] = struct{}{}
	for _, name := range exclude {
		if name != "" {
			pinned[name] = struct{}{}
		}
	}

	var nonDefaultCount int
	var candidates []string
	for name := range g.dbs {
		if name == defaultLogicalDB {
			continue
		}
		nonDefaultCount++
		if _, isPinned := pinned[name]; !isPinned {
			candidates = append(candidates, name)
		}
	}

	if nonDefaultCount <= g.maxActiveDBs || len(candidates) == 0 {
		return
	}

	g.lruMu.Lock()
	sort.Slice(candidates, func(i, j int) bool {
		ti := g.lastAccess[candidates[i]]
		tj := g.lastAccess[candidates[j]]
		if ti.Equal(tj) {
			return candidates[i] < candidates[j]
		}
		return ti.Before(tj)
	})
	g.lruMu.Unlock()

	toEvict := nonDefaultCount - g.maxActiveDBs
	if toEvict > len(candidates) {
		toEvict = len(candidates)
	}
	for _, name := range candidates[:toEvict] {
		delete(g.dbs, name)
		g.lruMu.Lock()
		delete(g.lastAccess, name)
		g.lruMu.Unlock()
		slog.Info("pg_memory evicted lru logical db", "db", name)
	}
}
