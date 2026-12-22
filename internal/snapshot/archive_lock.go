package snapshot

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// defaultArchiveTimeout 是在图写锁内等待归档锁、访问归档存储的默认单次时限。
// 必须有界：归档存储变慢或卡住时，不能让持着图写锁的操作拖住所有读图。
const defaultArchiveTimeout = 30 * time.Second

// withArchiveLocked 要求已持图写锁：限时获取归档锁，并在锁内以同一时限执行 fn。
// 时限从拿到图写锁之后起算，等图写锁的时间（如恢复期间）不占用访问归档的时限。
func (sm *SnapshotManager) withArchiveLocked(ctx context.Context, fn func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, sm.archiveTimeout)
	defer cancel()
	if err := lockBounded(ctx, &sm.archiveMu, true); err != nil {
		return fmt.Errorf("acquire archive lock: %w", err)
	}
	defer sm.archiveMu.Unlock()
	return fn(ctx)
}

// lockBounded 获取 mu 的读锁或写锁，等待时间受 ctx 约束，先走 try 快速路径。
// 等不到就返回 ctx 的错误；之后真正拿到锁的协程会立即归还，不留悬挂的持有者。
// 用于已持图写锁时等待另一把锁：否则一次卡住的归档写入会带着图写锁拖住所有读图。
// 两个后台协程都只等到锁可用为止，不访问其他状态。
func lockBounded(ctx context.Context, mu *sync.RWMutex, write bool) error {
	try, lock, unlock := mu.TryRLock, mu.RLock, mu.RUnlock
	if write {
		try, lock, unlock = mu.TryLock, mu.Lock, mu.Unlock
	}
	if try() {
		return nil
	}
	acquired := make(chan struct{})
	go func() {
		lock()
		close(acquired)
	}()
	select {
	case <-acquired:
		return nil
	case <-ctx.Done():
		go func() {
			<-acquired
			unlock()
		}()
		return ctx.Err()
	}
}
