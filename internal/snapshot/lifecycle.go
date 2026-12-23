package snapshot

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/observability"
)

// Create 从 default 导出数据，优先持久化到仓储，未配置仓储时写入 YAML。
// 仅在读取 default 全图时持读锁，归档和随后的 TTL 清理在锁外执行。
// 名称非法时返回 ErrInvalidSnapshotName，且不产生任何副作用。
func (sm *SnapshotManager) Create(ctx context.Context, name string, description ...string) (meta SnapshotMeta, err error) {
	if err := validateSnapshotName(name); err != nil {
		return SnapshotMeta{}, err
	}

	// V2-16: OpenTelemetry 手动 Span
	tracer := otel.Tracer(observability.TracerName)
	ctx, span := tracer.Start(ctx, "snapshot.create",
		trace.WithAttributes(attribute.String("snapshot.name", name)),
	)
	defer span.End()

	var desc string
	if len(description) > 0 {
		desc = description[0]
	}

	// V1-18: 审计日志 — 无论成功失败都记录
	defer func() { //nolint:contextcheck // defer 闭包中无法传递 ctx
		sm.auditLog.Record(AuditEntry{
			Action:   "create",
			Snapshot: name,
			Actor:    "system",
			Detail:   fmt.Sprintf("nodes=%d, rels=%d", meta.NodeCount, meta.RelCount),
			Error:    errStr(err),
		})
		// V2-15: Prometheus 指标上报
		if err != nil {
			observability.SnapshotOperationsTotal.WithLabelValues("create", "error").Inc()
		} else {
			observability.SnapshotOperationsTotal.WithLabelValues("create", "success").Inc()
			observability.SnapshotCount.Inc()
		}
	}()

	// 通过强类型 GetFullGraph 读取 default DB 全部节点与关系
	model, queryErr := sm.readDefault(ctx)
	if queryErr != nil {
		return SnapshotMeta{}, fmt.Errorf("get full graph: %w", queryErr)
	}
	var nodes []assembler.Node
	var rels []assembler.Relation
	if model != nil {
		nodes = model.Nodes
		rels = model.Relations
	}

	meta, err = sm.persistSnapshot(ctx, name, desc, nodes, rels)
	if err != nil {
		return SnapshotMeta{}, err
	}
	return meta, nil
}

// CreateFromData 从内存数据直接创建快照（不查询 GraphDB）。
// 调用者（如 FullSync）须先释放 GraphLock，归档后同步执行的 TTL 清理可能获取写锁。
// 复用 persistSnapshot 逻辑（Gzip Blob + graph_hash + 可选 YAML + cache + repo + cleanupExpired），与 Create 一致。
// 名称非法时返回 ErrInvalidSnapshotName，且不产生任何副作用。
func (sm *SnapshotManager) CreateFromData(ctx context.Context, name string, nodes []assembler.Node, rels []assembler.Relation, description ...string) (meta SnapshotMeta, err error) {
	if err := validateSnapshotName(name); err != nil {
		return SnapshotMeta{}, err
	}

	// V2-16: OpenTelemetry 手动 Span
	tracer := otel.Tracer(observability.TracerName)
	ctx, span := tracer.Start(ctx, "snapshot.create_from_data",
		trace.WithAttributes(attribute.String("snapshot.name", name)),
	)
	defer span.End()

	var desc string
	if len(description) > 0 {
		desc = description[0]
	}

	// V1-18: 审计日志 — 无论成功失败都记录
	defer func() { //nolint:contextcheck // defer 闭包中无法传递 ctx
		sm.auditLog.Record(AuditEntry{
			Action:   "create_from_data",
			Snapshot: name,
			Actor:    "system",
			Detail:   fmt.Sprintf("nodes=%d, rels=%d", meta.NodeCount, meta.RelCount),
			Error:    errStr(err),
		})
		// V2-15: Prometheus 指标上报
		if err != nil {
			observability.SnapshotOperationsTotal.WithLabelValues("create", "error").Inc()
		} else {
			observability.SnapshotOperationsTotal.WithLabelValues("create", "success").Inc()
			observability.SnapshotCount.Inc()
		}
	}()

	meta, err = sm.persistSnapshot(ctx, name, desc, nodes, rels)
	if err != nil {
		return SnapshotMeta{}, err
	}
	return meta, nil
}

// List 返回仓储的完整列表。仅未配置仓储时从 YAML 缓存读取。
func (sm *SnapshotManager) List(ctx context.Context) ([]SnapshotMeta, error) {
	if sm.repo != nil {
		records, err := sm.repo.List(ctx)
		if err == nil {
			metas := make([]SnapshotMeta, 0, len(records))
			for _, r := range records {
				metas = append(metas, SnapshotMeta{
					Name:        r.Name,
					Description: r.Description,
					CreatedAt:   r.CreatedAt,
					NodeCount:   r.NodeCount,
					RelCount:    r.RelCount,
					FilePath:    r.FilePath,
				})
			}
			return metas, nil
		}
		return nil, storeFailure("list", err)
	}

	sm.cacheMu.RLock()
	if sm.cacheReady {
		result := make([]SnapshotMeta, 0, len(sm.metaCache))
		for _, meta := range sm.metaCache {
			result = append(result, meta)
		}
		sm.cacheMu.RUnlock()
		return result, nil
	}
	sm.cacheMu.RUnlock()

	return sm.warmCache(ctx)
}

// warmCache 扫描快照目录，只解析 meta 文档头，填充 metaCache。
func (sm *SnapshotManager) warmCache(_ context.Context) ([]SnapshotMeta, error) {
	sm.cacheMu.Lock()
	defer sm.cacheMu.Unlock()

	// 双重检查: 防止并发 warmCache 重复执行
	if sm.cacheReady {
		result := make([]SnapshotMeta, 0, len(sm.metaCache))
		for _, meta := range sm.metaCache {
			result = append(result, meta)
		}
		return result, nil
	}

	entries, err := os.ReadDir(sm.snapDir)
	if err != nil {
		return nil, fmt.Errorf("read snap dir: %w", err)
	}

	var result []SnapshotMeta
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".yaml") {
			continue
		}
		filePath := filepath.Join(sm.snapDir, e.Name())
		meta, err := importMetaOnly(filePath)
		if err != nil {
			continue // 跳过损坏的快照文件
		}
		sm.metaCache[meta.Name] = meta
		result = append(result, meta)
	}

	sm.cacheReady = true
	return result, nil
}

// Delete 删除快照：清理同名逻辑 DB、内存缓存、YAML 归档文件与 Repository 记录。
//
// 持图写锁与归档锁：正在多步读取该快照的请求读完之前，不会清空其逻辑库。
// 等待归档锁和访问归档存储限时 archiveTimeout。
// default 是在线图而非快照：只清理修复前遗留的同名归档记录与文件，绝不清空在线图。
// 修复前写入的非法名称仍可用来清理归档记录，但不会用它们拼接任何文件路径。
func (sm *SnapshotManager) Delete(ctx context.Context, name string) error {
	sm.lock.Lock()
	defer sm.lock.Unlock()
	return sm.withArchiveLocked(ctx, func(ctx context.Context) error {
		return sm.deleteArchive(ctx, name)
	})
}

func (sm *SnapshotManager) deleteArchive(ctx context.Context, name string) (err error) {
	var removed bool
	// V2-16: OpenTelemetry 手动 Span
	tracer := otel.Tracer(observability.TracerName)
	ctx, span := tracer.Start(ctx, "snapshot.delete",
		trace.WithAttributes(attribute.String("snapshot.name", name)),
	)
	defer span.End()

	// V1-18: 审计日志 — 无论成功失败都记录
	defer func() { //nolint:contextcheck // defer 闭包中无法传递 ctx
		sm.auditLog.Record(AuditEntry{
			Action:   "delete",
			Snapshot: name,
			Actor:    "system",
			Detail:   "delete snapshot",
			Error:    errStr(err),
		})
		// V2-15: Prometheus 指标上报
		if err != nil {
			observability.SnapshotOperationsTotal.WithLabelValues("delete", "error").Inc()
		} else {
			observability.SnapshotOperationsTotal.WithLabelValues("delete", "success").Inc()
			if removed {
				observability.SnapshotCount.Dec()
			}
		}
	}()

	removed, err = sm.removeArchive(ctx, name)
	return err
}
