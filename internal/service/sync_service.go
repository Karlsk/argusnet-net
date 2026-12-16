// Package service 实现业务编排层
package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/connector"
	"gitlab.com/pml/network-digital-twin/internal/events"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/normalizer"
	"gitlab.com/pml/network-digital-twin/internal/observability"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/snapshot"
	"gitlab.com/pml/network-digital-twin/pkg/crypto"
	"gitlab.com/pml/network-digital-twin/pkg/utils"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// SyncResult 同步结果统计。
// 由 SyncService.FullSync / IncrementalSync 产出，
// 上报给 MCP 层或日志系统。
type SyncResult struct {
	NodesCreated             int
	RelationsCreated         int
	OrphanEdgesSkipped       int                           // 孤儿边计数 (可观测)
	CredentialsSynced        int                           // FullSync 自动绑定/刷新的设备 SSH 凭据数
	CredentialsSkippedManual int                           // 因运维已手工绑定凭据而跳过的设备数
	Warnings                 []assembler.ValidationWarning // 校验警告
	Duration                 time.Duration
}

// SyncEvent 同步事件 (Webhook 触发)。
// 由外部系统通过 Webhook 推送，经 Channel 缓冲后由 SyncService 串行消费。
// Action 支持三种值: "update", "delete", "delete_relation"。
type SyncEvent struct {
	Action     string               // "update", "delete", "delete_relation"
	EntityType string               // 实体类型
	Connector  string               // 连接器名称
	Data       []map[string]any     // update 时的数据 (Webhook 原始 JSON)
	URIs       []string             // delete 时的 URI 列表
	Relations  []assembler.Relation // delete_relation 时的关系列表
}

// SyncService 同步服务编排层。
// 编排 Connector → Normalizer → GraphAssembler → GraphDB 的完整数据流。
// 通过 GraphLock 与 SnapshotManager 共享并发保护。
type SyncService struct {
	registry             *connector.ConnectorRegistry
	normalizer           *normalizer.Normalizer
	assembler            *assembler.GraphAssembler
	graph                graph.GraphDB
	lock                 *snapshot.GraphLock
	publisher            events.EventPublisher             // 事件写入端（Channel 或 Kafka 实现）
	consumer             events.EventConsumer              // 事件消费端（与 publisher 共享底层通道）
	syncLogRepo          repository.SyncLogRepository      // V2-07: 同步日志（可为 nil）
	snapshotMgr          *snapshot.SnapshotManager         // V2-21: FullSync 后自动导出快照（可为 nil）
	autoCheckpointFunc   func() bool                       // 动态判定是否开启自动快照备份
	deviceConfigRepo     repository.DeviceConfigRepository // 设备配置版本库（可为 nil）
	deviceConfigSyncFunc func() bool                       // 动态判定是否开启全量同步设备配置备份
	bastionRepo          repository.BastionRepository      // v5 spec_04b: 受控 SSH 凭据库（可为 nil）
	bastionAESKey        []byte                            // v5 spec_04b: 32 字节 AES-256 加密密钥
	credentialSyncFunc   func() bool                       // 动态判定是否开启全量同步设备 SSH 凭据
}

// SyncOption SyncService 选项函数。
type SyncOption func(*SyncService)

// WithSyncLogRepository 注入 SyncLogRepository，用于记录同步历史。
func WithSyncLogRepository(repo repository.SyncLogRepository) SyncOption {
	return func(s *SyncService) {
		s.syncLogRepo = repo
	}
}

// WithSnapshotManager 注入 SnapshotManager，FullSync 完成后自动导出快照。
// 未注入时为 nil，FullSync 跳过快照导出。
func WithSnapshotManager(mgr *snapshot.SnapshotManager) SyncOption {
	return func(s *SyncService) {
		s.snapshotMgr = mgr
	}
}

// WithAutoCheckpointFunc 注入一个用于获取是否开启自动快照的函数。
func WithAutoCheckpointFunc(fn func() bool) SyncOption {
	return func(s *SyncService) {
		s.autoCheckpointFunc = fn
	}
}

// WithDeviceConfigRepository 注入 DeviceConfigRepository，用于存储设备运行配置。
func WithDeviceConfigRepository(repo repository.DeviceConfigRepository) SyncOption {
	return func(s *SyncService) {
		s.deviceConfigRepo = repo
	}
}

// WithDeviceConfigSyncFunc 注入一个用于获取是否开启设备配置同步的函数。
func WithDeviceConfigSyncFunc(fn func() bool) SyncOption {
	return func(s *SyncService) {
		s.deviceConfigSyncFunc = fn
	}
}

// WithBastionCredentialSync 注入 BastionRepository 与 32 字节 AES-256 密钥，
// 使 FullSync 在释放 GraphLock 后自动将支持 DeviceCredentialFetcher 的连接器设备凭据加密同步至堡垒机库。
func WithBastionCredentialSync(repo repository.BastionRepository, aesKey []byte) SyncOption {
	return func(s *SyncService) {
		s.bastionRepo = repo
		if len(aesKey) > 0 {
			s.bastionAESKey = append([]byte(nil), aesKey...)
		} else {
			s.bastionAESKey = nil
		}
	}
}

// WithCredentialSyncFunc 注入动态开关函数，控制 FullSync 是否同步设备 SSH 凭据（默认开启）。
func WithCredentialSyncFunc(fn func() bool) SyncOption {
	return func(s *SyncService) {
		if fn != nil {
			s.credentialSyncFunc = fn
		}
	}
}

// NewSyncService 创建 SyncService 实例。
// publisher: 事件写入端（Channel 或 Kafka 实现）。
// consumer: 事件消费端（与 publisher 共享底层通道，StartConsumer 通过此接口消费事件）。
// opts: 可选依赖注入（如 WithSyncLogRepository）。
func NewSyncService(
	registry *connector.ConnectorRegistry,
	norm *normalizer.Normalizer,
	asm *assembler.GraphAssembler,
	gdb graph.GraphDB,
	lock *snapshot.GraphLock,
	publisher events.EventPublisher,
	consumer events.EventConsumer,
	opts ...SyncOption,
) *SyncService {
	s := &SyncService{
		registry:             registry,
		normalizer:           norm,
		assembler:            asm,
		graph:                gdb,
		lock:                 lock,
		publisher:            publisher,
		consumer:             consumer,
		autoCheckpointFunc:   func() bool { return true },  // 默认开启
		deviceConfigSyncFunc: func() bool { return false }, // 默认关闭
		credentialSyncFunc:   func() bool { return true },  // 默认开启（repo/key 就绪时生效）
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// FullSync 全量同步：持有写锁 → ClearDB → 全量拉取 → Normalizer → Assembler → BulkCreate。
// 单个 Connector/Normalizer 失败不阻断整个同步（容错策略）。
func (s *SyncService) FullSync(ctx context.Context) (*SyncResult, error) {
	// V2-16: OpenTelemetry 手动 Span
	tracer := otel.Tracer(observability.TracerName)
	ctx, span := tracer.Start(ctx, "sync.full_sync",
		trace.WithAttributes(attribute.String("sync.type", "full")),
	)
	defer span.End()

	start := time.Now()

	// 1. 持有写锁（显式追踪状态，确保 BulkCreate 完成后立即释放，避免持锁做锁外凭据同步/HTTP/PG I/O）
	s.lock.Lock()
	lockHeld := true
	defer func() {
		if lockHeld {
			s.lock.Unlock()
		}
	}()

	// 2. ClearDB
	if err := s.graph.ClearDB(ctx, "default"); err != nil {
		observability.SyncOperationsTotal.WithLabelValues("full", "error").Inc()
		s.recordSyncLog(ctx, "full", "failed", nil, start, err)
		return nil, fmt.Errorf("clear db: %w", err)
	}

	// 3. 全量拉取所有 Connector 的所有实体
	var allResources []connector.Resource
	var collectWarnings []assembler.ValidationWarning
	for _, meta := range s.registry.List() {
		conn, err := s.registry.Get(meta.Name)
		if err != nil {
			slog.Error("get connector failed", "connector", meta.Name, "error", err)
			collectWarnings = append(collectWarnings, assembler.ValidationWarning{
				Type:   "collect_error",
				Detail: fmt.Sprintf("connector %s: get failed: %v", meta.Name, err),
			})
			continue
		}
		for _, et := range meta.EntityTypes {
			resources, err := conn.Collect(ctx, et)
			if err != nil {
				slog.Error("collect failed", "connector", meta.Name, "entityType", et, "error", err)
				collectWarnings = append(collectWarnings, assembler.ValidationWarning{
					Type:   "collect_error",
					Detail: fmt.Sprintf("connector %s: collect %s failed: %v", meta.Name, et, err),
				})
				continue // 单个 Connector 失败不阻断其他
			}
			allResources = append(allResources, resources...)
		}
	}

	// 4. 归一化
	var allNormalized []normalizer.NormalizedResource
	for _, r := range allResources {
		norm, err := s.normalizer.Normalize(r)
		if err != nil {
			slog.Warn("normalize failed", "kind", r.Kind, "id", r.ID, "error", err)
			continue
		}
		allNormalized = append(allNormalized, *norm)
	}

	// 5. 组装图模型
	model, warnings, err := s.assembler.Assemble(allNormalized)
	if err != nil {
		observability.SyncOperationsTotal.WithLabelValues("full", "error").Inc()
		return nil, fmt.Errorf("assemble graph: %w", err)
	}

	// 6. 批量写入图库
	if err := s.graph.BulkCreate(ctx, "default", model.Nodes, model.Relations); err != nil {
		observability.SyncOperationsTotal.WithLabelValues("full", "error").Inc()
		s.recordSyncLog(ctx, "full", "failed", nil, start, err)
		return nil, fmt.Errorf("bulk create: %w", err)
	}

	// GraphLock 红线：图写入与内存数据捕获完毕立即释放写锁，不阻塞并发拓扑/爆炸半径查询
	lockHeld = false
	s.lock.Unlock()

	result := &SyncResult{
		NodesCreated:       len(model.Nodes),
		RelationsCreated:   len(model.Relations),
		OrphanEdgesSkipped: len(warnings),
		Warnings:           append(warnings, collectWarnings...),
		Duration:           time.Since(start),
	}

	// 7. 锁外自动同步设备 SSH 凭据（按密钥指纹去重 + AES-256-GCM 加密 + 绝对保护运维手工绑定，失败仅降级 Warning）
	s.syncDeviceCredentials(ctx, result)
	result.Duration = time.Since(start)

	slog.Info("full sync completed",
		"nodes", len(model.Nodes),
		"relations", len(model.Relations),
		"orphan_edges", len(warnings),
		"credentials_synced", result.CredentialsSynced,
		"credentials_skipped_manual", result.CredentialsSkippedManual,
		"duration_ms", result.Duration.Milliseconds(),
	)

	// V2-15: Prometheus 指标上报
	duration := result.Duration.Seconds()
	observability.SyncOperationsTotal.WithLabelValues("full", "success").Inc()
	observability.SyncDuration.WithLabelValues("full").Observe(duration)
	observability.SyncNodesCreated.Add(float64(result.NodesCreated))
	observability.SyncRelationsCreated.Add(float64(result.RelationsCreated))

	// V2-07: 记录同步日志
	s.recordSyncLog(ctx, "full", "success", result, start, nil)

	var snapshotName string
	if s.snapshotMgr != nil {
		s.snapshotMgr.SetActiveSnapshot("")
		if s.autoCheckpointFunc() {
			snapshotName = fmt.Sprintf("fullsync-%s", time.Now().Format("20060102-150405"))
			if _, snapErr := s.snapshotMgr.CreateFromData(ctx, snapshotName, model.Nodes, model.Relations, "全量同步自动快照"); snapErr != nil {
				slog.Warn("create snapshot after fullsync failed", "snapshot", snapshotName, "error", snapErr)
			} else {
				slog.Info("snapshot created after fullsync", "snapshot", snapshotName)
			}
		}
	}

	// 异步拉取设备运行配置 (Running-Config) 备份
	if s.deviceConfigRepo != nil && s.deviceConfigSyncFunc != nil && s.deviceConfigSyncFunc() {
		syncID := fmt.Sprintf("fullsync-%d", start.Unix())
		go s.syncDeviceConfigsAsync(model.Nodes, snapshotName, syncID)
	}

	return result, nil
}

// IncrementalSync 增量同步：根据 event.Action 分发处理。
// 本方法不加锁，由 StartConsumer 在消费循环中管理 GraphLock。
// Action 支持: "update" (MERGE), "delete" (DETACH DELETE), "delete_relation" (仅删除关系)。
func (s *SyncService) IncrementalSync(ctx context.Context, event SyncEvent) (*SyncResult, error) {
	// V2-16: OpenTelemetry 手动 Span
	tracer := otel.Tracer(observability.TracerName)
	ctx, span := tracer.Start(ctx, "sync.incremental_sync",
		trace.WithAttributes(
			attribute.String("sync.type", "incremental"),
			attribute.String("sync.action", event.Action),
		),
	)
	defer span.End()

	start := time.Now()

	switch event.Action {
	case "update":
		// 1. 构造 Resource
		resources := make([]connector.Resource, 0, len(event.Data))
		for _, data := range event.Data {
			resources = append(resources, connector.Resource{
				Kind:       event.EntityType,
				Properties: data,
			})
		}

		// 2. Normalizer（单条失败 slog.Warn 跳过，不阻断）
		var normalized []normalizer.NormalizedResource
		for _, r := range resources {
			norm, err := s.normalizer.Normalize(r)
			if err != nil {
				slog.Warn("normalize failed in incremental sync",
					"kind", r.Kind, "error", err)
				continue
			}
			normalized = append(normalized, *norm)
		}

		// 3. Assembler
		model, warnings, err := s.assembler.Assemble(normalized)
		if err != nil {
			observability.SyncOperationsTotal.WithLabelValues("incremental", "error").Inc()
			return nil, fmt.Errorf("assemble graph: %w", err)
		}

		// 4. Upsert (MERGE + SET +=)
		if err := s.graph.Upsert(ctx, "default", model.Nodes, model.Relations); err != nil {
			observability.SyncOperationsTotal.WithLabelValues("incremental", "error").Inc()
			return nil, fmt.Errorf("upsert: %w", err)
		}

		result := &SyncResult{
			NodesCreated:       len(model.Nodes),
			RelationsCreated:   len(model.Relations),
			OrphanEdgesSkipped: len(warnings),
			Warnings:           warnings,
			Duration:           time.Since(start),
		}

		// V2-15: Prometheus 指标上报
		duration := time.Since(start).Seconds()
		observability.SyncOperationsTotal.WithLabelValues("incremental", "success").Inc()
		observability.SyncDuration.WithLabelValues("incremental").Observe(duration)
		observability.SyncNodesCreated.Add(float64(result.NodesCreated))
		observability.SyncRelationsCreated.Add(float64(result.RelationsCreated))

		s.recordSyncLog(ctx, "incremental", "success", result, start, nil)
		return result, nil

	case "delete":
		if err := s.graph.DeleteByURIs(ctx, "default", event.URIs); err != nil {
			observability.SyncOperationsTotal.WithLabelValues("incremental", "error").Inc()
			s.recordSyncLog(ctx, "incremental", "failed", nil, start, err)
			return nil, fmt.Errorf("delete by uris: %w", err)
		}
		result := &SyncResult{Duration: time.Since(start)}
		duration := time.Since(start).Seconds()
		observability.SyncOperationsTotal.WithLabelValues("incremental", "success").Inc()
		observability.SyncDuration.WithLabelValues("incremental").Observe(duration)
		s.recordSyncLog(ctx, "incremental", "success", result, start, nil)
		return result, nil

	case "delete_relation":
		if err := s.graph.DeleteRelations(ctx, "default", event.Relations); err != nil {
			observability.SyncOperationsTotal.WithLabelValues("incremental", "error").Inc()
			s.recordSyncLog(ctx, "incremental", "failed", nil, start, err)
			return nil, fmt.Errorf("delete relations: %w", err)
		}
		result := &SyncResult{Duration: time.Since(start)}
		duration := time.Since(start).Seconds()
		observability.SyncOperationsTotal.WithLabelValues("incremental", "success").Inc()
		observability.SyncDuration.WithLabelValues("incremental").Observe(duration)
		s.recordSyncLog(ctx, "incremental", "success", result, start, nil)
		return result, nil

	default:
		return nil, fmt.Errorf("unknown action: %s", event.Action)
	}
}

// StartConsumer 启动消费者协程，通过 EventConsumer 接口串行消费事件。
// 每个事件处理前获取 GraphLock 写锁，处理后释放，保证与 FullSync/Restore 互斥。
// context 取消后消费者停止，不再处理新事件。
func (s *SyncService) StartConsumer(ctx context.Context) {
	go func() {
		err := s.consumer.Consume(ctx, func(ctx context.Context, event events.SyncEvent) error {
			s.lock.Lock()
			defer s.lock.Unlock()

			svcEvent := s.toServiceEvent(event)
			result, err := s.IncrementalSync(ctx, svcEvent)
			if err != nil {
				slog.Error("incremental sync failed",
					"action", event.Action, "error", err)
				return err
			}
			slog.Info("incremental sync completed",
				"action", event.Action,
				"nodes", result.NodesCreated,
				"duration_ms", result.Duration.Milliseconds(),
			)
			return nil
		})
		if err != nil && !errors.Is(err, context.Canceled) {
			slog.Error("consumer stopped with error", "error", err)
		}
		slog.Info("consumer stopped")
	}()
}

// toServiceEvent 将 events.SyncEvent 转换为 service.SyncEvent。
func (s *SyncService) toServiceEvent(e events.SyncEvent) SyncEvent {
	svc := SyncEvent{
		Action:     e.Action,
		EntityType: e.EntityType,
		Connector:  e.Connector,
		Data:       e.Data,
		URIs:       e.URIs,
	}
	for _, r := range e.Relations {
		svc.Relations = append(svc.Relations, assembler.Relation{
			Type: r.Type, From: r.From, To: r.To, Props: r.Props,
		})
	}
	return svc
}

// recordSyncLog 记录同步日志（V2-07）。syncLogRepo 为 nil 时静默跳过。
// Create 失败时 slog.Warn 降级，不阻断主流程。
func (s *SyncService) recordSyncLog(
	ctx context.Context,
	syncType, status string,
	result *SyncResult,
	start time.Time,
	syncErr error,
) {
	if s.syncLogRepo == nil {
		return
	}

	rec := repository.SyncLogRecord{
		SyncType:    syncType,
		Status:      status,
		StartedAt:   start,
		CompletedAt: time.Now(),
	}

	if result != nil {
		rec.NodesCreated = result.NodesCreated
		rec.RelationsCreated = result.RelationsCreated
		rec.OrphanEdges = result.OrphanEdgesSkipped
		rec.DurationMs = result.Duration.Milliseconds()
		if len(result.Warnings) > 0 {
			warningsJSON, _ := json.Marshal(result.Warnings)
			rec.Warnings = warningsJSON
		}
	}

	if syncErr != nil {
		rec.ErrorMessage = syncErr.Error()
	} else if result != nil && len(result.Warnings) > 0 {
		var warnDetails []string
		for _, w := range result.Warnings {
			warnDetails = append(warnDetails, fmt.Sprintf("[%s] %s", w.Type, w.Detail))
		}
		rec.ErrorMessage = strings.Join(warnDetails, "\n")
	}

	if logErr := s.syncLogRepo.Create(ctx, rec); logErr != nil {
		slog.Warn("failed to record sync log",
			"sync_type", syncType,
			"status", status,
			"error", logErr,
		)
	}
}

// GetSyncLogs 获取同步历史日志。如果 syncLogRepo 未初始化，则返回空切片。
func (s *SyncService) GetSyncLogs(ctx context.Context, limit int) ([]repository.SyncLogRecord, error) {
	if s.syncLogRepo == nil {
		return []repository.SyncLogRecord{}, nil
	}
	return s.syncLogRepo.List(ctx, limit)
}

// HandleWebhook Webhook Handler，委托 EventPublisher 发布事件到共享通道。
// publisher 与 consumer 共享底层通道（Channel 的 chan 或 Kafka 的 topic），
// 事件经共享通道由 StartConsumer 消费后调用 IncrementalSync 处理。
// 入队成功返回 nil（外部应返回 202 Accepted）。
// channel 满时返回 error（外部应返回 503 Service Unavailable）。
func (s *SyncService) HandleWebhook(ctx context.Context, event events.SyncEvent) error {
	if err := s.publisher.Publish(ctx, event); err != nil {
		return fmt.Errorf("publish event: %w", err)
	}
	return nil
}

// syncDeviceConfigsAsync 异步并发读取设备配置，基于 SHA-256 内容哈希去重保存到版本库。
func (s *SyncService) syncDeviceConfigsAsync(nodes []assembler.Node, snapshotName, syncID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	// 1. 查找所有支持配置读取的 Connector
	var fetchers []connector.DeviceConfigFetcher
	for _, meta := range s.registry.List() {
		conn, err := s.registry.Get(meta.Name)
		if err != nil {
			continue
		}
		if fetcher, ok := conn.(connector.DeviceConfigFetcher); ok {
			fetchers = append(fetchers, fetcher)
		}
	}
	if len(fetchers) == 0 {
		slog.Debug("no connector implements DeviceConfigFetcher, skip device configs sync")
		return
	}

	// 2. 提取所有 Device 目标节点
	type devTarget struct {
		uri  string
		name string
	}
	var targets []devTarget
	for _, n := range nodes {
		isDevice := false
		for _, l := range n.Labels {
			if l == "Device" {
				isDevice = true
				break
			}
		}
		if isDevice || strings.HasPrefix(n.URI, "device:") {
			name, _ := n.Props["name"].(string)
			if name == "" {
				name, _ = n.Props["hostname"].(string)
			}
			if name == "" {
				name = strings.TrimPrefix(n.URI, "device:")
			}
			if name != "" {
				targets = append(targets, devTarget{uri: n.URI, name: name})
			}
		}
	}

	if len(targets) == 0 {
		return
	}

	slog.Info("start syncing device running configs", "target_devices", len(targets))
	start := time.Now()

	// 3. 并发 Worker 池（限制并发度为 5，避免冲击控制器）
	sem := make(chan struct{}, 5)
	var wg sync.WaitGroup
	var successCount int64

	for _, t := range targets {
		wg.Add(1)
		go func(target devTarget) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			var cfgContent string
			var err error
			for _, f := range fetchers {
				cfgContent, err = f.FetchCurrentConfig(ctx, target.name)
				if err == nil && cfgContent != "" {
					break
				}
			}

			if err != nil || cfgContent == "" {
				slog.Warn("fetch device running config failed", "device", target.name, "error", err)
				return
			}

			// 计算 SHA-256 哈希
			h := sha256.Sum256([]byte(cfgContent))
			cfgHash := hex.EncodeToString(h[:])

			blob := &repository.DeviceConfigBlob{
				ConfigHash:  cfgHash,
				Content:     cfgContent,
				ContentSize: len(cfgContent),
				LineCount:   strings.Count(cfgContent, "\n"),
				CreatedAt:   time.Now(),
			}

			hist := &repository.DeviceConfigHistory{
				DeviceURI:    target.uri,
				DeviceName:   target.name,
				SnapshotName: snapshotName,
				SyncID:       syncID,
				ConfigHash:   cfgHash,
				CollectedAt:  time.Now(),
			}

			if saveErr := s.deviceConfigRepo.SaveConfig(ctx, blob, hist); saveErr != nil {
				slog.Warn("save device config failed", "device", target.name, "hash", cfgHash, "error", saveErr)
				return
			}

			atomic.AddInt64(&successCount, 1)
		}(t)
	}

	wg.Wait()
	slog.Info("device running configs sync completed",
		"total", len(targets),
		"success", atomic.LoadInt64(&successCount),
		"duration_ms", time.Since(start).Milliseconds(),
	)
}

// syncDeviceCredentials 在 FullSync 释放 GraphLock 写锁后执行，将实现 DeviceCredentialFetcher 的连接器凭据
// 按密钥 SHA-256 指纹去重、AES-256-GCM 加密后写入 ssh_credentials，并在不覆盖运维手工绑定的前提下绑定至 device_ext_attrs。
// 任何异常均降级为脱敏 slog.Warn 与 ValidationWarning，绝不阻断 FullSync 主流程。
func (s *SyncService) syncDeviceCredentials(ctx context.Context, result *SyncResult) {
	if s.bastionRepo == nil || len(s.bastionAESKey) != 32 {
		slog.Debug("skip device credential sync: bastion repo or valid 32-byte AES key not configured")
		return
	}
	if s.credentialSyncFunc != nil && !s.credentialSyncFunc() {
		return
	}

	syncedCredIDs := make(map[string]int64)
	for _, meta := range s.registry.List() {
		conn, err := s.registry.Get(meta.Name)
		if err != nil {
			continue
		}
		fetcher, ok := conn.(connector.DeviceCredentialFetcher)
		if !ok {
			continue
		}

		records, err := fetcher.FetchDeviceCredentials(ctx)
		if err != nil {
			slog.Warn("fetch device credentials failed", "connector", meta.Name, "error", err)
			result.Warnings = append(result.Warnings, assembler.ValidationWarning{
				Type:   "credential_sync_error",
				Detail: fmt.Sprintf("connector %s: fetch credentials failed: %v", meta.Name, err),
			})
			continue
		}

		for _, rec := range records {
			uid := utils.NormalizeDeviceUID(rec.DeviceUID)
			username := strings.TrimSpace(rec.Username)
			if uid == "" || username == "" || rec.PlainSecret == "" {
				continue
			}

			connName := strings.TrimSpace(rec.ConnectorName)
			if connName == "" {
				connName = meta.Name
			}
			port := rec.SSHPort
			if port <= 0 || port > 65535 {
				port = 22
			}
			authType := strings.ToUpper(strings.TrimSpace(rec.AuthType))
			if authType != "PRIVATE_KEY" {
				authType = "PASSWORD"
			}
			privLevel := strings.ToUpper(strings.TrimSpace(rec.PrivilegeLevel))
			if privLevel != "READ_WRITE" {
				privLevel = "READ_ONLY"
			}

			fp := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s|%d|%s|%s",
				connName, username, authType, port, privLevel, rec.PlainSecret)))
			credName := fmt.Sprintf("sync:%s:%s:%s", connName, username, hex.EncodeToString(fp[:6]))

			credID, cached := syncedCredIDs[credName]
			if !cached {
				enc, encErr := crypto.EncryptAESGCM(s.bastionAESKey, rec.PlainSecret)
				if encErr != nil {
					slog.Warn("encrypt synced credential failed", "connector", connName, "device_uid", uid, "error", encErr)
					result.Warnings = append(result.Warnings, assembler.ValidationWarning{
						Type:   "credential_sync_error",
						Detail: fmt.Sprintf("device %s: encrypt credential failed", uid),
					})
					continue
				}
				cred := &repository.SSHCredential{
					CredName:        credName,
					SSHPort:         port,
					Username:        username,
					AuthType:        authType,
					EncryptedSecret: enc,
					PrivilegeLevel:  privLevel,
					CreatedBy:       "controller_sync",
				}
				if upsertErr := s.bastionRepo.UpsertSyncedCredential(ctx, cred); upsertErr != nil {
					slog.Warn("upsert synced credential failed", "connector", connName, "cred_name", credName, "error", upsertErr)
					result.Warnings = append(result.Warnings, assembler.ValidationWarning{
						Type:   "credential_sync_error",
						Detail: fmt.Sprintf("cred %s: upsert failed: %v", credName, upsertErr),
					})
					continue
				}
				credID = cred.ID
				syncedCredIDs[credName] = credID
			}

			bound, bindErr := s.bastionRepo.BindSyncedDeviceCredential(ctx, uid, credID)
			if bindErr != nil {
				slog.Warn("bind synced device credential failed", "device_uid", uid, "cred_id", credID, "error", bindErr)
				result.Warnings = append(result.Warnings, assembler.ValidationWarning{
					Type:   "credential_sync_error",
					Detail: fmt.Sprintf("device %s: bind credential failed: %v", uid, bindErr),
				})
				continue
			}
			if bound {
				result.CredentialsSynced++
			} else {
				result.CredentialsSkippedManual++
			}
		}
	}

	if result.CredentialsSynced > 0 || result.CredentialsSkippedManual > 0 {
		slog.Info("device credential sync completed",
			"unique_credentials", len(syncedCredIDs),
			"synced", result.CredentialsSynced,
			"skipped_manual", result.CredentialsSkippedManual,
		)
	}
}
