// Package snapshot 实现快照管理
package snapshot

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/observability"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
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

// SnapshotManager 管理快照的创建、存储、恢复和清理。
// 通过 YAML 多文档文件实现快照归档，通过 Neo4j 逻辑 DB 实现活跃快照。
type SnapshotManager struct {
	graph          graph.GraphDB
	lock           *GraphLock
	snapDir        string
	maxActive      int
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

// NewSnapshotManager 创建快照管理器。
// opts 可通过 WithSnapshotRepository 注入 PostgreSQL 元数据仓库（V2-06）。
func NewSnapshotManager(g graph.GraphDB, lock *GraphLock, snapDir string, maxActive int, opts ...Option) *SnapshotManager {
	sm := &SnapshotManager{
		graph:      g,
		lock:       lock,
		snapDir:    snapDir,
		maxActive:  maxActive,
		lastAccess: make(map[string]time.Time),
		metaCache:  make(map[string]SnapshotMeta),
		auditLog:   NewAuditLog(1000), // V1-18: 默认保留 1000 条审计记录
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
	if err := os.MkdirAll(sm.snapDir, 0755); err != nil {
		return err
	}
	return os.WriteFile(sm.activeSnapshotFilePath(), []byte(strings.TrimSpace(name)), 0644)
}

func (sm *SnapshotManager) loadActiveSnapshot() {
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
	cutoff := time.Now().AddDate(0, 0, -sm.retentionDays)

	// 收集待清理的超期快照名称（去重）
	expiredMap := make(map[string]bool)

	// 1. 从 Repository 或 metaCache 获取所有已登记快照
	metas, err := sm.List(ctx)
	if err == nil {
		for _, meta := range metas {
			if meta.Name != "default" && meta.Name != "" && meta.CreatedAt.Before(cutoff) {
				expiredMap[meta.Name] = true
			}
		}
	} else {
		slog.Warn("cleanup expired: list snapshots failed", "error", err)
	}

	// 2. 扫描磁盘快照目录，彻底覆盖未录入 Repository 或服务重启后内存缓存未预热的历史磁盘残留文件
	entries, err := os.ReadDir(sm.snapDir)
	if err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".yaml") {
				continue
			}
			snapName := strings.TrimSuffix(e.Name(), ".yaml")
			if snapName == "default" || snapName == "" || expiredMap[snapName] {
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

	for name := range expiredMap {
		if err := sm.Delete(ctx, name); err != nil {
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

// Create 创建快照：从 default 逻辑 DB 导出数据并归档为 YAML 文件。
// 使用 RLock 允许并发读，阻塞写操作。
func (sm *SnapshotManager) Create(ctx context.Context, name string, description ...string) (meta SnapshotMeta, err error) {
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

	// 分页读取 default DB 全部节点（SKIP/LIMIT 防止大数据集 OOM）
	const pageSize = 500
	var nodes []assembler.Node
	for skip := 0; ; skip += pageSize {
		rows, queryErr := sm.graph.Query(ctx, "default",
			`MATCH (n) WHERE n._db = $_db `+
				`RETURN labels(n) AS labels, n.uri AS uri, properties(n) AS props `+
				`ORDER BY n.uri SKIP $skip LIMIT $limit`,
			map[string]any{"skip": skip, "limit": pageSize})
		if queryErr != nil {
			return SnapshotMeta{}, fmt.Errorf("query nodes: %w", queryErr)
		}
		for _, row := range rows {
			labels := anyToStringSlice(row["labels"])
			uri, _ := row["uri"].(string)
			if len(labels) == 0 || uri == "" {
				continue // 跳过不符合节点格式的行
			}
			nodes = append(nodes, assembler.Node{
				Labels: labels,
				URI:    uri,
				Props:  extractProps(row["props"]),
			})
		}
		if len(rows) < pageSize {
			break
		}
	}

	// 分页读取 default DB 全部关系（SKIP/LIMIT 防止大数据集 OOM）
	var rels []assembler.Relation
	for skip := 0; ; skip += pageSize {
		rows, queryErr := sm.graph.Query(ctx, "default",
			`MATCH (src)-[r]->(dst) WHERE src._db = $_db `+
				`RETURN type(r) AS type, src.uri AS from, dst.uri AS to, properties(r) AS props `+
				`ORDER BY src.uri SKIP $skip LIMIT $limit`,
			map[string]any{"skip": skip, "limit": pageSize})
		if queryErr != nil {
			return SnapshotMeta{}, fmt.Errorf("query relations: %w", queryErr)
		}
		for _, row := range rows {
			typ, _ := row["type"].(string)
			from, _ := row["from"].(string)
			to, _ := row["to"].(string)
			if typ == "" || from == "" || to == "" {
				continue // 跳过不符合关系格式的行
			}
			rels = append(rels, assembler.Relation{
				Type:  typ,
				From:  from,
				To:    to,
				Props: extractProps(row["props"]),
			})
		}
		if len(rows) < pageSize {
			break
		}
	}

	filePath := filepath.Join(sm.snapDir, name+".yaml")
	meta = SnapshotMeta{
		Name:        name,
		Description: desc,
		CreatedAt:   time.Now(),
		NodeCount:   len(nodes),
		RelCount:    len(rels),
		FilePath:    filePath,
	}

	if exportErr := exportToYAML(filePath, meta, nodes, rels); exportErr != nil {
		return SnapshotMeta{}, fmt.Errorf("export yaml: %w", exportErr)
	}

	// 写入缓存
	sm.cacheMu.Lock()
	sm.metaCache[meta.Name] = meta
	sm.cacheReady = true
	sm.cacheMu.Unlock()

	// V2-06: 同步写入 Repository
	if sm.repo != nil {
		if repoErr := sm.repo.Create(ctx, &repository.SnapshotRecord{
			Name:        meta.Name,
			Description: meta.Description,
			CreatedAt:   meta.CreatedAt,
			NodeCount:   meta.NodeCount,
			RelCount:    meta.RelCount,
			FilePath:    meta.FilePath,
			Status:      "active",
		}); repoErr != nil {
			slog.Warn("repo create failed, metaCache only", "snapshot", meta.Name, "error", repoErr)
		}
	}

	// V1-20: Create 后触发 TTL 过期清理
	sm.cleanupExpired(ctx)

	return meta, nil
}

// CreateFromData 从内存数据直接创建快照（不查询 GraphDB）。
// 调用者（如 FullSync）必须已持有 GraphLock，本方法不加锁。
// 复用 exportToYAML + cache + repo + cleanupExpired 逻辑，与 Create 一致。
func (sm *SnapshotManager) CreateFromData(ctx context.Context, name string, nodes []assembler.Node, rels []assembler.Relation, description ...string) (meta SnapshotMeta, err error) {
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

	filePath := filepath.Join(sm.snapDir, name+".yaml")
	meta = SnapshotMeta{
		Name:        name,
		Description: desc,
		CreatedAt:   time.Now(),
		NodeCount:   len(nodes),
		RelCount:    len(rels),
		FilePath:    filePath,
	}

	if exportErr := exportToYAML(filePath, meta, nodes, rels); exportErr != nil {
		return SnapshotMeta{}, fmt.Errorf("export yaml: %w", exportErr)
	}

	// 写入缓存
	sm.cacheMu.Lock()
	sm.metaCache[meta.Name] = meta
	sm.cacheReady = true
	sm.cacheMu.Unlock()

	// V2-06: 同步写入 Repository
	if sm.repo != nil {
		if repoErr := sm.repo.Create(ctx, &repository.SnapshotRecord{
			Name:        meta.Name,
			Description: meta.Description,
			CreatedAt:   meta.CreatedAt,
			NodeCount:   meta.NodeCount,
			RelCount:    meta.RelCount,
			FilePath:    meta.FilePath,
			Status:      "active",
		}); repoErr != nil {
			slog.Warn("repo create failed, metaCache only", "snapshot", meta.Name, "error", repoErr)
		}
	}

	// V1-20: Create 后触发 TTL 过期清理
	sm.cleanupExpired(ctx)

	return meta, nil
}

// List 列出所有 YAML 归档快照的元数据。
// V2-06: 优先从 Repository 读取；失败或 nil 时降级到 metaCache/warmCache。
func (sm *SnapshotManager) List(ctx context.Context) ([]SnapshotMeta, error) {
	// V2-06: 优先从 Repository 读取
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
		slog.Warn("repo list failed, falling back to cache", "error", err)
	}

	// Fallback: metaCache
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

	// 缓存未预热: 全量 warm cache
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

// Delete 删除快照：清理 Neo4j 逻辑 DB，保留 YAML 归档文件。
func (sm *SnapshotManager) Delete(ctx context.Context, name string) (err error) {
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
			observability.SnapshotCount.Dec()
		}
	}()

	exists, hasErr := sm.graph.HasDB(ctx, name)
	if hasErr != nil {
		return fmt.Errorf("has db: %w", hasErr)
	}
	if exists {
		if clearErr := sm.graph.ClearDB(ctx, name); clearErr != nil {
			return fmt.Errorf("clear db: %w", clearErr)
		}
	}

	// 从缓存删除
	sm.cacheMu.Lock()
	delete(sm.metaCache, name)
	sm.cacheMu.Unlock()

	// 若删除的是当前激活应用的快照，重置 activeSnapshot 为空
	if sm.ActiveSnapshot() == name {
		sm.SetActiveSnapshot("")
	}

	// 删除磁盘上的 YAML 归档文件
	filePath := filepath.Join(sm.snapDir, name+".yaml")
	if removeErr := os.Remove(filePath); removeErr != nil && !os.IsNotExist(removeErr) {
		slog.Warn("remove snapshot yaml file failed", "snapshot", name, "path", filePath, "error", removeErr)
	}

	// V2-06: 同步从 Repository 删除
	if sm.repo != nil {
		if repoErr := sm.repo.Delete(ctx, name); repoErr != nil && !errors.Is(repoErr, repository.ErrSnapshotNotFound) {
			slog.Warn("repo delete failed", "snapshot", name, "error", repoErr)
		}
	}

	return nil
}

// UpdateDescription 修改已存在快照的描述文本，同步更新 YAML 归档与 DB Repository。
func (sm *SnapshotManager) UpdateDescription(ctx context.Context, name, description string) error {
	sm.lock.Lock()
	defer sm.lock.Unlock()

	// 1. 读取快照节点与关系数据
	filePath := filepath.Join(sm.snapDir, name+".yaml")
	nodes, rels, meta, err := importFromYAML(filePath)
	if err != nil {
		return fmt.Errorf("read yaml for update description: %w", err)
	}

	// 2. 更新描述并重写 YAML 文件
	meta.Description = description
	if err := exportToYAML(filePath, meta, nodes, rels); err != nil {
		return fmt.Errorf("export yaml with updated description: %w", err)
	}

	// 3. 更新内存 cache
	sm.cacheMu.Lock()
	sm.metaCache[name] = meta
	sm.cacheMu.Unlock()

	// 4. 同步更新 DB
	if sm.repo != nil {
		if err := sm.repo.UpdateDescription(ctx, name, description); err != nil {
			slog.Warn("repo update description failed, metaCache updated", "snapshot", name, "error", err)
		}
	}

	// 审计日志
	sm.auditLog.Record(AuditEntry{
		Action:   "update_description",
		Snapshot: name,
		Actor:    "system",
		Detail:   fmt.Sprintf("description=%q", description),
	})

	return nil
}

// anyToStringSlice 将 any 转换为 []string。
// Neo4j 驱动返回 labels(n) 为 []any，需转换为 []string。
func anyToStringSlice(v any) []string {
	if v == nil {
		return nil
	}
	switch s := v.(type) {
	case []string:
		return s
	case []any:
		result := make([]string, 0, len(s))
		for _, item := range s {
			if str, ok := item.(string); ok {
				result = append(result, str)
			}
		}
		return result
	}
	return nil
}

// extractProps 从 Query 返回的 properties 字段提取 map[string]any。
func extractProps(v any) map[string]any {
	if v == nil {
		return nil
	}
	if props, ok := v.(map[string]any); ok {
		return props
	}
	return nil
}

// Restore 恢复快照到 default 逻辑 DB。
// 获取写锁，确保恢复期间无其他写操作。
func (sm *SnapshotManager) Restore(ctx context.Context, name string) (err error) {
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

	if clearErr := sm.graph.ClearDB(ctx, "default"); clearErr != nil {
		return fmt.Errorf("clear default: %w", clearErr)
	}

	if cloneErr := sm.graph.CloneDB(ctx, name, "default"); cloneErr != nil {
		return fmt.Errorf("clone db: %w", cloneErr)
	}

	sm.SetActiveSnapshot(name)

	return nil
}

// EnsureLoaded 确保快照已加载到 Neo4j 逻辑 DB。
// 如果 DB 不存在，则从 YAML 归档导入。
func (sm *SnapshotManager) EnsureLoaded(ctx context.Context, name string) error {
	exists, err := sm.graph.HasDB(ctx, name)
	if err != nil {
		return fmt.Errorf("has db: %w", err)
	}

	sm.mu.Lock()
	sm.lastAccess[name] = time.Now()
	sm.mu.Unlock()

	if exists {
		return nil
	}

	// 从 YAML 导入
	filePath := filepath.Join(sm.snapDir, name+".yaml")
	nodes, rels, _, err := importFromYAML(filePath)
	if err != nil {
		return fmt.Errorf("import yaml: %w", err)
	}

	if err := sm.graph.BulkCreate(ctx, name, nodes, rels); err != nil {
		return fmt.Errorf("bulk create: %w", err)
	}

	sm.cleanup(ctx)
	return nil
}

// Diff 使用 Neo4j Cypher 差集查询对比两个快照。
// 返回 b 相对于 a 的新增和删除。
func (sm *SnapshotManager) Diff(ctx context.Context, a, b string) (diff *SnapshotDiff, err error) {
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

	diff = &SnapshotDiff{}

	// b 中有而 a 中没有的节点（新增）
	addedNodeRows, err := sm.graph.Query(ctx, b,
		`MATCH (n) WHERE n._db = $_db AND NOT EXISTS { MATCH (m {_db: $other, uri: n.uri}) } `+
			`RETURN labels(n) AS labels, n.uri AS uri, properties(n) AS props`,
		map[string]any{"other": a})
	if err != nil {
		return nil, fmt.Errorf("diff added nodes: %w", err)
	}
	for _, row := range addedNodeRows {
		labels := anyToStringSlice(row["labels"])
		uri, _ := row["uri"].(string)
		if len(labels) > 0 && uri != "" {
			diff.AddedNodes = append(diff.AddedNodes, assembler.Node{
				Labels: labels, URI: uri, Props: extractProps(row["props"]),
			})
		}
	}

	// a 中有而 b 中没有的节点（删除）
	removedNodeRows, err := sm.graph.Query(ctx, a,
		`MATCH (n) WHERE n._db = $_db AND NOT EXISTS { MATCH (m {_db: $other, uri: n.uri}) } `+
			`RETURN labels(n) AS labels, n.uri AS uri, properties(n) AS props`,
		map[string]any{"other": b})
	if err != nil {
		return nil, fmt.Errorf("diff removed nodes: %w", err)
	}
	for _, row := range removedNodeRows {
		labels := anyToStringSlice(row["labels"])
		uri, _ := row["uri"].(string)
		if len(labels) > 0 && uri != "" {
			diff.RemovedNodes = append(diff.RemovedNodes, assembler.Node{
				Labels: labels, URI: uri, Props: extractProps(row["props"]),
			})
		}
	}

	// b 中有而 a 中没有的关系（新增）
	addedRelRows, err := sm.graph.Query(ctx, b,
		`MATCH (src)-[r]->(dst) WHERE src._db = $_db AND NOT EXISTS { `+
			`MATCH (otherSrc {_db: $other, uri: src.uri})-[r2]->(otherDst {_db: $other, uri: dst.uri}) `+
			`WHERE type(r2) = type(r) } `+
			`RETURN type(r) AS type, src.uri AS from, dst.uri AS to, properties(r) AS props`,
		map[string]any{"other": a})
	if err != nil {
		return nil, fmt.Errorf("diff added rels: %w", err)
	}
	for _, row := range addedRelRows {
		typ, _ := row["type"].(string)
		from, _ := row["from"].(string)
		to, _ := row["to"].(string)
		if typ != "" && from != "" && to != "" {
			diff.AddedRels = append(diff.AddedRels, assembler.Relation{
				Type: typ, From: from, To: to, Props: extractProps(row["props"]),
			})
		}
	}

	// a 中有而 b 中没有的关系（删除）
	removedRelRows, err := sm.graph.Query(ctx, a,
		`MATCH (src)-[r]->(dst) WHERE src._db = $_db AND NOT EXISTS { `+
			`MATCH (otherSrc {_db: $other, uri: src.uri})-[r2]->(otherDst {_db: $other, uri: dst.uri}) `+
			`WHERE type(r2) = type(r) } `+
			`RETURN type(r) AS type, src.uri AS from, dst.uri AS to, properties(r) AS props`,
		map[string]any{"other": b})
	if err != nil {
		return nil, fmt.Errorf("diff removed rels: %w", err)
	}
	for _, row := range removedRelRows {
		typ, _ := row["type"].(string)
		from, _ := row["from"].(string)
		to, _ := row["to"].(string)
		if typ != "" && from != "" && to != "" {
			diff.RemovedRels = append(diff.RemovedRels, assembler.Relation{
				Type: typ, From: from, To: to, Props: extractProps(row["props"]),
			})
		}
	}

	// === 第 5 条: 节点属性级对比 ===
	// 修复：原来只遍历 keys(a)，导致 b 中新增字段和 a 中删除字段（null 比较返回 null）漏报。
	// 现在使用 keys(na)+keys(nb) 并集，覆盖三种变更场景：
	//   1. 属性值修改：两边都有该 key，但值不同
	//   2. 属性删除：a 有该 key，b 没有（NOT k IN keys(nb)）
	//   3. 属性新增：b 有该 key，a 没有（NOT k IN keys(na)）
	changedNodeRows, err := sm.graph.Query(ctx, b,
		`MATCH (na {_db: $a}) MATCH (nb {_db: $b}) `+
			`WHERE na.uri = nb.uri AND labels(na) = labels(nb) `+
			`WITH na, nb, `+
			`[k IN keys(na) WHERE k <> '_db' AND (NOT k IN keys(nb) OR na[k] <> nb[k])] + `+
			`[k IN keys(nb) WHERE k <> '_db' AND NOT k IN keys(na)] AS allDiffKeys `+
			`WHERE size(allDiffKeys) > 0 `+
			`RETURN na.uri AS uri, labels(na) AS labels, `+
			`properties(na) AS aProps, properties(nb) AS bProps`,
		map[string]any{"a": a, "b": b})
	if err != nil {
		return nil, fmt.Errorf("diff changed nodes: %w", err)
	}
	for _, row := range changedNodeRows {
		uri, _ := row["uri"].(string)
		labels := anyToStringSlice(row["labels"])
		aProps := extractProps(row["aProps"])
		bProps := extractProps(row["bProps"])
		added, removed, modified := compareProps(aProps, bProps)
		if len(added) > 0 || len(removed) > 0 || len(modified) > 0 {
			label := ""
			if len(labels) > 0 {
				label = labels[len(labels)-1] // MostSpecificLabel
			}
			diff.ChangedNodes = append(diff.ChangedNodes, NodeChange{
				URI:            uri,
				Label:          label,
				AddedFields:    added,
				RemovedFields:  removed,
				ModifiedFields: modified,
			})
		}
	}

	// === 第 6 条: 关系属性级对比 ===
	// 修复：同节点，关系属性也使用 keys(ra)+keys(rb) 并集，避免 null 比较漏报。
	changedRelRows, err := sm.graph.Query(ctx, b,
		`MATCH (sa)-[ra]->(ea), (sb)-[rb]->(eb) `+
			`WHERE sa._db = $a AND sb._db = $b `+
			`AND sa.uri = sb.uri AND ea.uri = eb.uri `+
			`AND type(ra) = type(rb) `+
			`WITH ra, rb, `+
			`[k IN keys(ra) WHERE (NOT k IN keys(rb) OR ra[k] <> rb[k])] + `+
			`[k IN keys(rb) WHERE NOT k IN keys(ra)] AS allDiffKeys `+
			`WHERE size(allDiffKeys) > 0 `+
			`RETURN type(ra) AS type, startNode(ra).uri AS from, endNode(ra).uri AS to, `+
			`properties(ra) AS aProps, properties(rb) AS bProps`,
		map[string]any{"a": a, "b": b})
	if err != nil {
		return nil, fmt.Errorf("diff changed rels: %w", err)
	}
	for _, row := range changedRelRows {
		typ, _ := row["type"].(string)
		from, _ := row["from"].(string)
		to, _ := row["to"].(string)
		aProps := extractProps(row["aProps"])
		bProps := extractProps(row["bProps"])
		added, removed, modified := compareProps(aProps, bProps)
		if len(added) > 0 || len(removed) > 0 || len(modified) > 0 {
			diff.ChangedRels = append(diff.ChangedRels, RelChange{
				Type:           typ,
				From:           from,
				To:             to,
				AddedFields:    added,
				RemovedFields:  removed,
				ModifiedFields: modified,
			})
		}
	}

	return diff, nil
}

// LocalDiff 通过 Go 内存对比两个 YAML 归档文件的差异，不需要 Neo4j。
// 返回 b 相对于 a 的新增和删除。
func (sm *SnapshotManager) LocalDiff(a, b string) (*SnapshotDiff, error) {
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

// cleanup 按 LRU 策略清理超出 maxActive 的活跃快照 DB。
// "default" 永不清理。单个 ClearDB 失败不中断整体清理。
func (sm *SnapshotManager) cleanup(ctx context.Context) {
	dbs, err := sm.graph.ListDBs(ctx)
	if err != nil {
		return
	}

	// 过滤 "default"，只处理快照 DB
	var snapshotDBs []string
	for _, db := range dbs {
		if db != "default" {
			snapshotDBs = append(snapshotDBs, db)
		}
	}

	if len(snapshotDBs) <= sm.maxActive {
		return
	}

	// 按 lastAccess 排序（LRU 最旧在前）
	sm.mu.Lock()
	sort.Slice(snapshotDBs, func(i, j int) bool {
		ti := sm.lastAccess[snapshotDBs[i]]
		tj := sm.lastAccess[snapshotDBs[j]]
		if ti.Equal(tj) {
			return snapshotDBs[i] < snapshotDBs[j] // 二级键：DB 名字典序，确保确定性
		}
		return ti.Before(tj)
	})
	sm.mu.Unlock()

	// 清理最旧的 N 个
	toRemove := len(snapshotDBs) - sm.maxActive
	for i := 0; i < toRemove; i++ {
		db := snapshotDBs[i]
		if err := sm.graph.ClearDB(ctx, db); err != nil {
			slog.Error("cleanup: failed to clear db", "db", db, "error", err)
			continue // 容错：单个失败不中断
		}
		sm.mu.Lock()
		delete(sm.lastAccess, db)
		sm.mu.Unlock()
	}
}

// compareProps 对比两个属性 map，返回 added/removed/modified 三个分类。
// 数值归一化: int(42) vs float64(42.0) 视为相等。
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
		if bVal, ok := b[k]; ok {
			if !valuesEqual(aVal, bVal) {
				modified[k] = FieldChange{OldValue: aVal, NewValue: bVal}
			}
		}
	}

	return
}

// valuesEqual 比较两个 any 值，处理 int/float64 归一化。
func valuesEqual(a, b any) bool {
	// 数值归一化: 都转 float64 比较
	aFloat, aOK := toFloat64(a)
	bFloat, bOK := toFloat64(b)
	if aOK && bOK {
		return aFloat == bFloat
	}
	// 兜底: 字符串表示比较
	return fmt.Sprintf("%v", a) == fmt.Sprintf("%v", b)
}

// toFloat64 将数值类型转换为 float64，不支持的类型返回 false。
func toFloat64(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case float64:
		return n, true
	default:
		return 0, false
	}
}
