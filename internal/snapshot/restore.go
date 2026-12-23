package snapshot

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"gitlab.com/pml/network-digital-twin/internal/observability"
)

// defaultRestoreTimeout 是恢复快照时单事务替换在线图的默认时限。
// 恢复不跟随请求取消，只能靠这个时限兜底，避免卡死的替换一直占着 GraphLock 写锁。
const defaultRestoreTimeout = 2 * time.Minute

// Restore 恢复快照到 default 逻辑 DB。
// 获取写锁，确保恢复期间无其他写操作。快照未加载时在同一把写锁内加载，不经过 EnsureLoaded。
// 在线图由驱动在单个事务内整体替换：失败或超时时 default 保持原样。
// 替换阶段不跟随请求取消（客户端断开不影响已开始的恢复），只受 restoreTimeout 约束。
// 名称非法时返回 ErrInvalidSnapshotName，且不产生任何副作用。
func (sm *SnapshotManager) Restore(ctx context.Context, name string) (err error) {
	if err := validateSnapshotName(name); err != nil {
		return err
	}

	// V2-16: OpenTelemetry 手动 Span
	tracer := otel.Tracer(observability.TracerName)
	ctx, span := tracer.Start(ctx, "snapshot.restore",
		trace.WithAttributes(attribute.String("snapshot.name", name)),
	)
	defer span.End()

	sm.lock.Lock()
	defer sm.lock.Unlock()

	// V1-18: 审计日志 — 无论成功失败都记录
	defer func() { //nolint:contextcheck // defer 闭包中无法传递 ctx
		sm.auditLog.Record(AuditEntry{
			Action:   "restore",
			Snapshot: name,
			Actor:    "system",
			Detail:   "restore to default",
			Error:    errStr(err),
		})
		// V2-15: Prometheus 指标上报
		if err != nil {
			observability.SnapshotOperationsTotal.WithLabelValues("restore", "error").Inc()
		} else {
			observability.SnapshotOperationsTotal.WithLabelValues("restore", "success").Inc()
		}
	}()

	if loadErr := sm.ensureLocked(ctx, name); loadErr != nil {
		return fmt.Errorf("ensure loaded: %w", loadErr)
	}

	// 单次 CloneDB 原子替换 default，不再先 ClearDB：清空与克隆之间一旦失败会留下空在线图
	restoreCtx, cancel := sm.restoreContext(ctx)
	defer cancel()
	if cloneErr := sm.graph.CloneDB(restoreCtx, name, ReservedDBName); cloneErr != nil {
		return fmt.Errorf("clone db: %w", cloneErr)
	}

	sm.SetActiveSnapshot(name)

	return nil
}

// restoreContext 派生替换在线图用的上下文：保留请求的链路追踪信息，但不跟随请求取消，只受 restoreTimeout 约束。
func (sm *SnapshotManager) restoreContext(ctx context.Context) (context.Context, context.CancelFunc) {
	timeout := sm.restoreTimeout
	if timeout <= 0 {
		timeout = defaultRestoreTimeout
	}
	return context.WithTimeout(context.WithoutCancel(ctx), timeout)
}
