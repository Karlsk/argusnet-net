// Package snapshot 实现快照管理
package snapshot

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"golang.org/x/sync/singleflight"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/observability"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

// SnapshotMeta 快照元数据。
// 由 SnapshotManager.Create 产出，用于 List / Delete / Restore 操作。
type SnapshotMeta struct {
	Name        string    // 快照名称
	Description string    // 快照描述/备注
	CreatedAt   time.Time // 创建时间
	NodeCount   int       // 节点数
	RelCount    int       // 关系数
	FilePath    string    // YAML 归档文件路径
}

// SnapshotDiff 快照对比结果。
// 由 SnapshotManager.Diff 产出，用于两个快照之间的差异分析。
type SnapshotDiff struct {
	AddedNodes   []assembler.Node     `json:"added_nodes_detail,omitempty"`   // 新增节点
	RemovedNodes []assembler.Node     `json:"removed_nodes_detail,omitempty"` // 删除节点
	AddedRels    []assembler.Relation `json:"added_rels_detail,omitempty"`    // 新增关系
	RemovedRels  []assembler.Relation `json:"removed_rels_detail,omitempty"`  // 删除关系
	ChangedNodes []NodeChange         `json:"changed_nodes_detail,omitempty"` // 属性变更节点
	ChangedRels  []RelChange          `json:"changed_rels_detail,omitempty"`  // 属性变更关系
}

// NodeChange 节点属性级变更。
type NodeChange struct {
	URI            string                 `json:"uri"`                       // 节点 URI
	Label          string                 `json:"label"`                     // 节点标签（MostSpecificLabel）
	AddedFields    map[string]any         `json:"added_fields,omitempty"`    // 新增的属性 (b 有 a 无)
	RemovedFields  map[string]any         `json:"removed_fields,omitempty"`  // 删除的属性 (a 有 b 无)
	ModifiedFields map[string]FieldChange `json:"modified_fields,omitempty"` // 修改的属性 (a 和 b 都有但值不同)
}

// FieldChange 单个字段的变更详情。
type FieldChange struct {
	OldValue any `json:"old_value"` // 旧值 (快照 a)
	NewValue any `json:"new_value"` // 新值 (快照 b)
}

// RelChange 关系属性级变更。
type RelChange struct {
	Type           string                 `json:"type"`                      // 关系类型
	From           string                 `json:"from"`                      // 源节点 URI
	To             string                 `json:"to"`                        // 目标节点 URI
	AddedFields    map[string]any         `json:"added_fields,omitempty"`    // 新增的属性
	RemovedFields  map[string]any         `json:"removed_fields,omitempty"`  // 删除的属性
	ModifiedFields map[string]FieldChange `json:"modified_fields,omitempty"` // 修改的属性
}

// defaultRestoreTimeout 是恢复快照时单事务替换在线图的默认时限。
// 恢复不跟随请求取消，只能靠这个时限兜底，避免卡死的替换一直占着 GraphLock 写锁。
const defaultRestoreTimeout = 2 * time.Minute

// SnapshotManager 管理快照的创建、存储、恢复和清理。
// 仓储为主存储，未注入时使用本地 YAML。
type SnapshotManager struct {
	failedRemovals map[string]bool // archiveMu 保护，禁止回退到删除失败的旧版 YAML。
	archiveMu      sync.RWMutex    // 串行提交主存储与副本，避免删除与同名重建交错。
	graph          graph.GraphDB
	lock           *GraphLock
	snapDir        string
	maxActive      int
	restoreTimeout time.Duration // 恢复时替换在线图的最长耗时，默认 defaultRestoreTimeout
	lastAccess     map[string]time.Time
	mu             sync.Mutex                    // 保护 lastAccess
	metaCache      map[string]SnapshotMeta       // 新增: name → meta 缓存
	cacheMu        sync.RWMutex                  // 新增: 缓存读写锁
	cacheReady     bool                          // 新增: 缓存是否已预热
	auditLog       *AuditLog                     // V1-18: 审计日志
	retentionDays  int                           // V1-20: TTL 保留天数，0 = 不自动清理
	repo           repository.SnapshotRepository // V2-06: 元数据持久化（nil 时走 metaCache）
	activeSnapshot string                        // 当前恢复应用中的快照名称
	activeMu       sync.RWMutex                  // 保护 activeSnapshot 读写
	loadGroup      singleflight.Group            // 按快照名防并发重复加载（避免并发 Device+Link 查询双写 BulkCreate）
}

// Option SnapshotManager 可选依赖注入（V2-06）。
type Option func(*SnapshotManager)

// WithSnapshotRepository 注入 SnapshotRepository，启用后元数据优先写入 PostgreSQL。
func WithSnapshotRepository(repo repository.SnapshotRepository) Option {
	return func(sm *SnapshotManager) {
		sm.repo = repo
	}
}

// WithAuditRepository 注入 AuditLogRepository，启用后审计日志异步写入 PostgreSQL。
// V2-09: 双写模式，内存 FIFO + PG 异步持久化。
func WithAuditRepository(repo repository.AuditLogRepository) Option {
	return func(sm *SnapshotManager) {
		sm.auditLog.SetRepository(repo)
	}
}

// WithRestoreTimeout 设置恢复快照时替换在线图的最长耗时；非正值表示沿用默认值。
func WithRestoreTimeout(d time.Duration) Option {
	return func(sm *SnapshotManager) {
		if d > 0 {
			sm.restoreTimeout = d
		}
	}
}

// NewSnapshotManager 创建快照管理器。
// opts 可通过 WithSnapshotRepository 注入 PostgreSQL 元数据仓库（V2-06）。
func NewSnapshotManager(g graph.GraphDB, lock *GraphLock, snapDir string, maxActive int, opts ...Option) *SnapshotManager {
	sm := &SnapshotManager{
		graph:          g,
		lock:           lock,
		snapDir:        snapDir,
		maxActive:      maxActive,
		restoreTimeout: defaultRestoreTimeout,
		lastAccess:     make(map[string]time.Time),
		metaCache:      make(map[string]SnapshotMeta),
		auditLog:       NewAuditLog(1000), // V1-18: 默认保留 1000 条审计记录
	}
	for _, opt := range opts {
		opt(sm)
	}
	sm.loadActiveSnapshot()
	return sm
}

// ActiveSnapshot 返回当前激活应用的快照名称。空字符串表示实时数据。
func (sm *SnapshotManager) ActiveSnapshot() string {
	sm.activeMu.RLock()
	defer sm.activeMu.RUnlock()
	return sm.activeSnapshot
}

// SetActiveSnapshot 设置当前激活应用的快照名称，并持久化存储到磁盘。
func (sm *SnapshotManager) SetActiveSnapshot(name string) {
	sm.activeMu.Lock()
	sm.activeSnapshot = name
	sm.activeMu.Unlock()

	if err := sm.saveActiveSnapshot(name); err != nil {
		slog.Warn("failed to persist active snapshot state to file", "snapshot", name, "error", err)
	}
}

func (sm *SnapshotManager) activeSnapshotFilePath() string {
	return filepath.Join(sm.snapDir, ".active_snapshot")
}

func (sm *SnapshotManager) saveActiveSnapshot(name string) error {
	if sm.snapDir == "" {
		return nil
	}
	if err := os.MkdirAll(sm.snapDir, 0755); err != nil {
		return err
	}
	return os.WriteFile(sm.activeSnapshotFilePath(), []byte(strings.TrimSpace(name)), 0644)
}

func (sm *SnapshotManager) loadActiveSnapshot() {
	if sm.snapDir == "" {
		return
	}
	data, err := os.ReadFile(sm.activeSnapshotFilePath())
	if err != nil {
		return
	}
	name := strings.TrimSpace(string(data))
	sm.activeMu.Lock()
	sm.activeSnapshot = name
	sm.activeMu.Unlock()
}

// AuditLog 返回审计日志实例，供外部（如 MCP/Service）查询审计记录。
func (sm *SnapshotManager) AuditLog() *AuditLog {
	return sm.auditLog
}

// SetRetentionDays 设置快照 TTL 保留天数。days <= 0 表示不自动清理。
func (sm *SnapshotManager) SetRetentionDays(days int) {
	sm.retentionDays = days
}

// CleanupExpired 按 TTL 策略清理超期快照（导出供外部调度器、配置热更或服务初始化调用）。
func (sm *SnapshotManager) CleanupExpired(ctx context.Context) {
	sm.cleanupExpired(ctx)
}

// cleanupExpired 按 TTL 策略清理超期快照。retentionDays <= 0 时不执行任何操作。
func (sm *SnapshotManager) cleanupExpired(ctx context.Context) {
	if sm.retentionDays <= 0 {
		return
	}
	sm.archiveMu.Lock()
	defer sm.archiveMu.Unlock()
	cutoff := time.Now().AddDate(0, 0, -sm.retentionDays)

	// 收集待清理的超期快照名称（去重）
	expiredMap := make(map[string]bool)
	registered := make(map[string]bool)

	// 1. 从 Repository 或 metaCache 获取所有已登记快照
	metas, err := sm.List(ctx)
	if err == nil {
		for _, meta := range metas {
			registered[meta.Name] = true
			if meta.Name != "default" && meta.Name != "" && meta.CreatedAt.Before(cutoff) {
				expiredMap[meta.Name] = true
			}
		}
	} else {
		slog.Warn("cleanup expired: list snapshots failed", "error", err)
		if sm.repo != nil {
			return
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
				if snapName == "default" || snapName == "" || registered[snapName] {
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
}

// Create 从 default 导出数据，优先持久化到仓储，未配置仓储时写入 YAML。
// 使用 RLock 允许并发读，阻塞写操作。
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

	sm.lock.RLock()
	defer sm.lock.RUnlock()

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
	model, queryErr := sm.graph.GetFullGraph(ctx, "default")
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
// 调用者（如 FullSync）必须已持有 GraphLock，本方法不加锁。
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
// default 是在线图而非快照：只清理修复前遗留的同名归档记录与文件，绝不清空在线图。
// 修复前写入的非法名称仍可用来清理归档记录，但不会用它们拼接任何文件路径。
func (sm *SnapshotManager) Delete(ctx context.Context, name string) error {
	sm.archiveMu.Lock()
	defer sm.archiveMu.Unlock()
	return sm.deleteArchive(ctx, name)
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

// Restore 恢复快照到 default 逻辑 DB。
// 获取写锁，确保恢复期间无其他写操作。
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

	if loadErr := sm.EnsureLoaded(ctx, name); loadErr != nil {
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

// Diff 通过强类型 GraphDB.DiffDBs 对比两个快照，返回 b 相对于 a 的节点与关系属性级差异。
// 任一名称为 default 时表示在线图；其余名称非法时返回 ErrInvalidSnapshotName。
func (sm *SnapshotManager) Diff(ctx context.Context, a, b string) (diff *SnapshotDiff, err error) {
	// default 表示在线图（前端"实时"选项），其余名称必须通过快照名校验
	if err := validateGraphName(a); err != nil {
		return nil, fmt.Errorf("diff a: %w", err)
	}
	if err := validateGraphName(b); err != nil {
		return nil, fmt.Errorf("diff b: %w", err)
	}

	// V2-15: Prometheus 指标上报
	defer func() {
		if err != nil {
			observability.SnapshotOperationsTotal.WithLabelValues("diff", "error").Inc()
		} else {
			observability.SnapshotOperationsTotal.WithLabelValues("diff", "success").Inc()
		}
	}()

	if err = sm.EnsureLoaded(ctx, a); err != nil {
		return nil, fmt.Errorf("ensure loaded a: %w", err)
	}
	if err = sm.EnsureLoaded(ctx, b); err != nil {
		return nil, fmt.Errorf("ensure loaded b: %w", err)
	}

	gDiff, diffErr := sm.graph.DiffDBs(ctx, a, b)
	if diffErr != nil {
		return nil, fmt.Errorf("diff dbs %q -> %q: %w", a, b, diffErr)
	}

	return mapGraphDiff(gDiff), nil
}

// mapGraphDiff 将强类型 graph.GraphDiff 1:1 映射为对外兼容的 SnapshotDiff。
func mapGraphDiff(gd *graph.GraphDiff) *SnapshotDiff {
	diff := &SnapshotDiff{}
	if gd == nil {
		return diff
	}

	diff.AddedNodes = gd.AddedNodes
	diff.RemovedNodes = gd.RemovedNodes
	diff.AddedRels = gd.AddedRels
	diff.RemovedRels = gd.RemovedRels

	if len(gd.ChangedNodes) > 0 {
		diff.ChangedNodes = make([]NodeChange, 0, len(gd.ChangedNodes))
		for _, cn := range gd.ChangedNodes {
			var mod map[string]FieldChange
			if len(cn.ModifiedFields) > 0 {
				mod = make(map[string]FieldChange, len(cn.ModifiedFields))
				for k, fd := range cn.ModifiedFields {
					mod[k] = FieldChange{OldValue: fd.Old, NewValue: fd.New}
				}
			}
			diff.ChangedNodes = append(diff.ChangedNodes, NodeChange{
				URI:            cn.URI,
				Label:          cn.Label,
				AddedFields:    cn.AddedFields,
				RemovedFields:  cn.RemovedFields,
				ModifiedFields: mod,
			})
		}
	}

	if len(gd.ChangedRels) > 0 {
		diff.ChangedRels = make([]RelChange, 0, len(gd.ChangedRels))
		for _, cr := range gd.ChangedRels {
			var mod map[string]FieldChange
			if len(cr.ModifiedFields) > 0 {
				mod = make(map[string]FieldChange, len(cr.ModifiedFields))
				for k, fd := range cr.ModifiedFields {
					mod[k] = FieldChange{OldValue: fd.Old, NewValue: fd.New}
				}
			}
			diff.ChangedRels = append(diff.ChangedRels, RelChange{
				Type:           cr.Type,
				From:           cr.From,
				To:             cr.To,
				AddedFields:    cr.AddedFields,
				RemovedFields:  cr.RemovedFields,
				ModifiedFields: mod,
			})
		}
	}

	return diff
}

// LocalDiff 通过 Go 内存对比两个 YAML 归档文件的差异，不需要 Neo4j。
// 返回 b 相对于 a 的新增和删除。名称非法时返回 ErrInvalidSnapshotName。
func (sm *SnapshotManager) LocalDiff(a, b string) (*SnapshotDiff, error) {
	if err := validateSnapshotName(a); err != nil {
		return nil, fmt.Errorf("local diff a: %w", err)
	}
	if err := validateSnapshotName(b); err != nil {
		return nil, fmt.Errorf("local diff b: %w", err)
	}

	aFile := filepath.Join(sm.snapDir, a+".yaml")
	bFile := filepath.Join(sm.snapDir, b+".yaml")

	aNodes, aRels, _, err := importFromYAML(aFile)
	if err != nil {
		return nil, fmt.Errorf("import a: %w", err)
	}
	bNodes, bRels, _, err := importFromYAML(bFile)
	if err != nil {
		return nil, fmt.Errorf("import b: %w", err)
	}

	diff := &SnapshotDiff{}

	// 节点 URI 差集
	aNodeURIs := make(map[string]assembler.Node, len(aNodes))
	for _, n := range aNodes {
		aNodeURIs[n.URI] = n
	}
	bNodeURIs := make(map[string]assembler.Node, len(bNodes))
	for _, n := range bNodes {
		bNodeURIs[n.URI] = n
	}
	for uri, n := range bNodeURIs {
		if _, ok := aNodeURIs[uri]; !ok {
			diff.AddedNodes = append(diff.AddedNodes, n)
		}
	}
	for uri, n := range aNodeURIs {
		if _, ok := bNodeURIs[uri]; !ok {
			diff.RemovedNodes = append(diff.RemovedNodes, n)
		}
	}

	// 关系差集（type+from+to 作为 key）
	relKey := func(r assembler.Relation) string {
		return r.Type + "|" + r.From + "|" + r.To
	}
	aRelKeys := make(map[string]assembler.Relation, len(aRels))
	for _, r := range aRels {
		aRelKeys[relKey(r)] = r
	}
	bRelKeys := make(map[string]assembler.Relation, len(bRels))
	for _, r := range bRels {
		bRelKeys[relKey(r)] = r
	}
	for key, r := range bRelKeys {
		if _, ok := aRelKeys[key]; !ok {
			diff.AddedRels = append(diff.AddedRels, r)
		}
	}
	for key, r := range aRelKeys {
		if _, ok := bRelKeys[key]; !ok {
			diff.RemovedRels = append(diff.RemovedRels, r)
		}
	}

	// === 属性级对比: 节点 ===
	// 对 URI 交集中的节点调用 compareProps，填充 ChangedNodes。
	for uri, bNode := range bNodeURIs {
		if aNode, ok := aNodeURIs[uri]; ok {
			added, removed, modified := compareProps(aNode.Props, bNode.Props)
			if len(added) > 0 || len(removed) > 0 || len(modified) > 0 {
				diff.ChangedNodes = append(diff.ChangedNodes, NodeChange{
					URI:            uri,
					Label:          bNode.MostSpecificLabel(),
					AddedFields:    added,
					RemovedFields:  removed,
					ModifiedFields: modified,
				})
			}
		}
	}

	// === 属性级对比: 关系 ===
	// 对 type+from+to 交集中的关系调用 compareProps，填充 ChangedRels。
	for key, bRel := range bRelKeys {
		if aRel, ok := aRelKeys[key]; ok {
			added, removed, modified := compareProps(aRel.Props, bRel.Props)
			if len(added) > 0 || len(removed) > 0 || len(modified) > 0 {
				diff.ChangedRels = append(diff.ChangedRels, RelChange{
					Type:           bRel.Type,
					From:           bRel.From,
					To:             bRel.To,
					AddedFields:    added,
					RemovedFields:  removed,
					ModifiedFields: modified,
				})
			}
		}
	}

	return diff, nil
}

// compareProps 对比两个属性 map，返回 added/removed/modified 三个分类（均为非 nil 的 map）。
// 属性值判等复用图驱动的 graph.PropValuesEqual，保证 LocalDiff 与 DiffDBs 口径一致：
// 数值归一化 int(42) vs float64(42.0) 视为相等；2^53 以上仅末位不同的整数、
// 数值与其文本形式（5 与 "5"）视为不同。
func compareProps(a, b map[string]any) (added, removed map[string]any, modified map[string]FieldChange) {
	added = make(map[string]any)
	removed = make(map[string]any)
	modified = make(map[string]FieldChange)

	// b 有 a 无 → added (排除底层逻辑 DB 内部标记 _db)
	for k, v := range b {
		if k == "_db" {
			continue
		}
		if _, ok := a[k]; !ok {
			added[k] = v
		}
	}

	// a 有 b 无 → removed (排除底层逻辑 DB 内部标记 _db)
	for k, v := range a {
		if k == "_db" {
			continue
		}
		if _, ok := b[k]; !ok {
			removed[k] = v
		}
	}

	// 两边都有但值不同 → modified (排除底层逻辑 DB 内部标记 _db)
	for k, aVal := range a {
		if k == "_db" {
			continue
		}
		if bVal, ok := b[k]; ok && !graph.PropValuesEqual(aVal, bVal) {
			modified[k] = FieldChange{OldValue: aVal, NewValue: bVal}
		}
	}

	return
}
