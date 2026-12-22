package snapshot

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// SetRetentionDays 设置快照 TTL 保留天数。days <= 0 表示不自动清理。
func (sm *SnapshotManager) SetRetentionDays(days int) {
	sm.retentionDays.Store(int64(days))
}

// CleanupExpired 按 TTL 策略清理超期快照（导出供外部调度器、配置热更或服务初始化调用）。
func (sm *SnapshotManager) CleanupExpired(ctx context.Context) {
	sm.cleanupExpired(ctx)
}

// cleanupExpired 按 TTL 策略清理超期快照。retentionDays <= 0 时不执行任何操作。
// 全程持图写锁：正在多步读取超期快照的请求读完之前，不会清空其逻辑库。
// 等待归档锁和访问归档存储限时 archiveTimeout，超时只记日志，留待下次调度。
func (sm *SnapshotManager) cleanupExpired(ctx context.Context) {
	if int(sm.retentionDays.Load()) <= 0 {
		return
	}
	sm.lock.Lock()
	defer sm.lock.Unlock()
	if err := sm.withArchiveLocked(ctx, sm.deleteExpired); err != nil {
		slog.WarnContext(ctx, "cleanup expired snapshots", "error", err)
	}
}

// deleteExpired 要求已持图写锁与归档锁，删除全部超期快照。
func (sm *SnapshotManager) deleteExpired(ctx context.Context) error {
	cutoff := time.Now().AddDate(0, 0, -int(sm.retentionDays.Load()))

	// 收集待清理的超期快照名称（去重）
	expiredMap := make(map[string]bool)
	registered := make(map[string]bool)

	// 1. 从 Repository 或 metaCache 获取所有已登记快照
	metas, err := sm.List(ctx)
	if err == nil {
		for _, meta := range metas {
			registered[meta.Name] = true
			if meta.Name != ReservedDBName && meta.Name != "" && meta.CreatedAt.Before(cutoff) {
				expiredMap[meta.Name] = true
			}
		}
	} else {
		slog.Warn("cleanup expired: list snapshots failed", "error", err)
		if sm.repo != nil {
			return nil
		}
	}

	// 2. 扫描磁盘快照目录，彻底覆盖未录入 Repository 或服务重启后内存缓存未预热的历史磁盘残留文件
	if sm.snapDir != "" {
		entries, err := os.ReadDir(sm.snapDir)
		if err == nil {
			for _, e := range entries {
				if e.IsDir() || !strings.HasSuffix(e.Name(), ".yaml") {
					continue
				}
				snapName := strings.TrimSuffix(e.Name(), ".yaml")
				if snapName == ReservedDBName || snapName == "" || registered[snapName] {
					continue
				}
				filePath := filepath.Join(sm.snapDir, e.Name())
				meta, err := importMetaOnly(filePath)
				if err == nil {
					if meta.CreatedAt.Before(cutoff) {
						expiredMap[snapName] = true
					}
				} else {
					// 文件损坏或无标准头时，以文件修改时间兜底
					if info, statErr := e.Info(); statErr == nil && info.ModTime().Before(cutoff) {
						expiredMap[snapName] = true
					}
				}
			}
		}
	}

	for name := range expiredMap {
		if err := sm.deleteArchive(ctx, name); err != nil {
			slog.Warn("cleanup expired snapshot failed", "snapshot", name, "error", err)
		} else {
			slog.Info("cleaned up expired snapshot", "snapshot", name)
			sm.auditLog.Record(AuditEntry{ //nolint:contextcheck // 审计记录无需 context
				Action:   "auto_delete",
				Snapshot: name,
				Actor:    "system",
				Detail:   "expired TTL cleanup",
			})
		}
	}
	return nil
}
