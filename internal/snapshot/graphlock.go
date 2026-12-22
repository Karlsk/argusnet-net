// Package snapshot 实现快照管理。
package snapshot

import "sync"

// GraphLock 图数据库并发保护锁，不可重入。
// 写图（恢复、全量/增量同步、手工台账）、快照冷加载、淘汰、删除、TTL 清理和修改描述持写锁；
// 在线图查询、爆炸半径分析、Batfish 导出和 Snapshot.Create 读取在线图时持读锁。
// 多步快照读通过 SnapshotManager.AcquireRead 先加载、再持读锁复核，期间所读快照库不会被清空。
// 禁止持图锁调用 EnsureLoaded 或 AcquireRead。与其他锁同时使用时先取 GraphLock。
// SyncService、SnapshotManager 和分析服务必须共享同一个 GraphLock 实例。
type GraphLock struct {
	mu sync.RWMutex
}

// NewGraphLock 创建新的 GraphLock 实例。
func NewGraphLock() *GraphLock {
	return &GraphLock{}
}

// Lock 获取排他写锁（Restore/FullSync/IncrementalSync、手工写图和快照生命周期操作使用）。
// 使用方应通过 defer Unlock() 确保释放。
func (l *GraphLock) Lock() { l.mu.Lock() }

// Unlock 释放排他写锁。
func (l *GraphLock) Unlock() { l.mu.Unlock() }

// RLock 获取共享读锁（在线图查询、Snapshot.Create、分析服务和 Batfish 导出使用）。
// 多个读锁可同时持有，但会阻塞写锁。
// 使用方应通过 defer RUnlock() 确保释放。
func (l *GraphLock) RLock() { l.mu.RLock() }

// tryRLock 尝试获取共享读锁：有写者持锁或排队时立即返回 false，不阻塞。
func (l *GraphLock) tryRLock() bool { return l.mu.TryRLock() }

// RUnlock 释放共享读锁。
func (l *GraphLock) RUnlock() { l.mu.RUnlock() }
