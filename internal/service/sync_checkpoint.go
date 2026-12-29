package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

const (
	// checkpointNamePrefix 全量同步自动快照名的前缀。
	checkpointNamePrefix = "fullsync-"
	// checkpointTimeLayout 自动快照名里的时间部分，精确到秒。
	checkpointTimeLayout = "20060102-150405"
	// checkpointMaxAttempts 自动快照名的最大尝试次数：本名之外，重名时最多再试 9 个序号后缀（-2 … -10）。
	checkpointMaxAttempts = 10
	// checkpointDescription 自动快照的描述。
	checkpointDescription = "全量同步自动快照"
)

// createCheckpoint 在全量同步发布后创建自动快照，以秒级时间戳命名。
// 仅在归档提交后才将快照名传给异步设备配置备份；关闭自动快照或提交失败时返回空串。
func (s *SyncService) createCheckpoint(ctx context.Context, model *assembler.GraphModel) string {
	if s.snapshotMgr == nil || !s.autoCheckpointFunc() {
		return ""
	}
	name := checkpointNamePrefix + time.Now().Format(checkpointTimeLayout)
	return s.createCheckpointNamed(ctx, model, name)
}

// createCheckpointNamed 用 name 创建自动快照，返回已提交的快照名。
// name 已被占用时依次改用 name-2、name-3 … 重试，最多尝试 checkpointMaxAttempts 次，
// 所以同一秒内的多次全量同步（或多个实例）各留一份快照，不会因重名丢失。
// 是否重名由存储判定：只对“已存在”重试，其他错误试一次就放弃；名字用尽或出错时返回空串。
// 被拒绝的尝试不改动任何已存在的快照，但会各留一条失败的审计记录和失败计数。
func (s *SyncService) createCheckpointNamed(ctx context.Context, model *assembler.GraphModel, name string) string {
	for attempt := 1; ; attempt++ {
		candidate := name
		if attempt > 1 {
			candidate = fmt.Sprintf("%s-%d", name, attempt)
		}
		meta, err := s.snapshotMgr.CreateFromData(ctx, candidate, model.Nodes, model.Relations, checkpointDescription)
		switch {
		case err == nil:
			slog.Info("snapshot created after fullsync", "snapshot", meta.Name)
			return meta.Name
		case attempt < checkpointMaxAttempts && errors.Is(err, repository.ErrSnapshotAlreadyExists):
			slog.Debug("checkpoint name already exists, retrying with a sequence suffix",
				"snapshot", candidate, "attempt", attempt+1)
		default:
			slog.Warn("create snapshot after fullsync failed", "snapshot", candidate, "error", err)
			return ""
		}
	}
}
