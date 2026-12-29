package service

import (
	"context"

	"gitlab.com/pml/network-digital-twin/internal/repository"
)

// saveStepDetached 把排障步骤写库并返回错误。
// 步骤属于后台任务自身的持久化：发起请求已结束或排障已超时也要写完，
// 所以上下文继承 ctx 的取值但不随它取消，并以 detachedWriteTimeout 为限。
func (s *RCAService) saveStepDetached(ctx context.Context, step *repository.RCAStepRecord) error {
	writeCtx, cancel := detachedTimeoutCtx(ctx, detachedWriteTimeout)
	defer cancel()
	return s.rcaRepo.SaveStep(writeCtx, step)
}

// updateReportDetached 更新排障报告并返回错误，上下文语义同 saveStepDetached。
func (s *RCAService) updateReportDetached(ctx context.Context, report *repository.RCAReportRecord) error {
	writeCtx, cancel := detachedTimeoutCtx(ctx, detachedWriteTimeout)
	defer cancel()
	return s.rcaRepo.UpdateReport(writeCtx, report)
}
