// Package snapshot 实现快照管理
package snapshot

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/singleflight"

	"gitlab.com/pml/network-digital-twin/internal/graph"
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
	archiveTimeout time.Duration // 持图写锁时等待归档锁与访问归档存储的时限，默认 defaultArchiveTimeout
	lastAccess     map[string]time.Time
	mu             sync.Mutex                    // 保护 lastAccess 和 pinned
	pinned         map[string]int                // 正在移交给读锁的快照库及申请次数，cleanup 暂不淘汰
	metaCache      map[string]SnapshotMeta       // 新增: name → meta 缓存
	cacheMu        sync.RWMutex                  // 新增: 缓存读写锁
	cacheReady     bool                          // 新增: 缓存是否已预热
	auditLog       *AuditLog                     // V1-18: 审计日志
	retentionDays  atomic.Int64                  // V1-20: TTL 保留天数，0 = 不自动清理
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
		archiveTimeout: defaultArchiveTimeout,
		lastAccess:     make(map[string]time.Time),
		pinned:         make(map[string]int),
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
