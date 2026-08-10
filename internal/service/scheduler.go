package service

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// SyncScheduler 全量同步定时调度器
type SyncScheduler struct {
	syncSvc *SyncService
	cancel  context.CancelFunc
	mu      sync.Mutex
	enabled bool
	period  time.Duration
}

// NewSyncScheduler 创建 SyncScheduler 实例
func NewSyncScheduler(syncSvc *SyncService) *SyncScheduler {
	return &SyncScheduler{syncSvc: syncSvc}
}

// Reconfigure 动态更新调度配置。
// enabled=true 且 period>0 时，会在后台协程中拉起定时器，定时触发 FullSync。
// 若调度器正在运行，会先停止当前的定时器，再根据新周期重启。
func (s *SyncScheduler) Reconfigure(enabled bool, period time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// 1. 停止原有的定时任务（如果存在）
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
		slog.Info("sync scheduler: stopped existing timer loop")
	}

	s.enabled = enabled
	s.period = period

	if !enabled || period <= 0 {
		slog.Info("sync scheduler: disabled")
		return
	}

	// 2. 启动新的定时协程
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel

	go func() {
		ticker := time.NewTicker(period)
		defer ticker.Stop()

		slog.Info("sync scheduler: started timer loop", "period", period.String())
		for {
			select {
			case <-ticker.C:
				slog.Info("sync scheduler: triggering periodic full sync")
				// 避免单次全量同步因超时等异常终止调度器，捕获并记录错误
				if _, err := s.syncSvc.FullSync(ctx); err != nil {
					slog.Error("sync scheduler: periodic full sync failed", "error", err)
				} else {
					slog.Info("sync scheduler: periodic full sync completed successfully")
				}
			case <-ctx.Done():
				slog.Info("sync scheduler: timer loop goroutine exited")
				return
			}
		}
	}()
}

// Stop 停止调度器（服务退出时调用）
func (s *SyncScheduler) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
		slog.Info("sync scheduler: stopped")
	}
}
