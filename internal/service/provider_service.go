package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/IBM/sarama"

	"gitlab.com/pml/network-digital-twin/internal/events"
	"gitlab.com/pml/network-digital-twin/internal/provider"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

// ProviderManager 动态调度与数据源 Worker 生命周期管理器
type ProviderManager struct {
	mu         sync.RWMutex
	repo       repository.ProviderRepository
	alertSvc   *AlertService
	syncSvc    *SyncService
	workers    map[string]context.CancelFunc // provider_id -> cancelFunc
	retryDelay time.Duration                 // Kafka 消费出错后重新加入消费组前的等待
	parentCtx  context.Context
	cancel     context.CancelFunc
}

// NewProviderManager 创建 ProviderManager 实例
func NewProviderManager(repo repository.ProviderRepository, alertSvc *AlertService, syncSvc *SyncService) *ProviderManager {
	return &ProviderManager{
		repo:       repo,
		alertSvc:   alertSvc,
		syncSvc:    syncSvc,
		workers:    make(map[string]context.CancelFunc),
		retryDelay: defaultKafkaRetryDelay,
	}
}

// Start 启动管理器，从仓储加载并拉起所有启用的 Provider
func (m *ProviderManager) Start(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.parentCtx, m.cancel = context.WithCancel(ctx)

	providers, err := m.repo.List(ctx)
	if err != nil {
		return fmt.Errorf("list providers on start: %w", err)
	}

	for _, p := range providers {
		if p.Enabled {
			m.startWorkerLocked(ctx, p)
		}
	}

	slog.Info("provider manager started", "total_providers", len(providers), "active_workers", len(m.workers))
	return nil
}

// ReloadProvider 动态热重载指定 Provider 的 Worker（无需重启服务）
func (m *ProviderManager) ReloadProvider(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	// 1. 停止现有 Worker
	if cancel, exists := m.workers[id]; exists {
		cancel()
		delete(m.workers, id)
		slog.Info("stopped existing provider worker", "provider_id", id)
	}

	// 2. 获取最新配置
	p, err := m.repo.GetByID(ctx, id)
	if err != nil {
		return fmt.Errorf("get provider %s: %w", id, err)
	}

	// 3. 若启用则拉起新 Worker
	if p.Enabled {
		// Worker 要活过触发重载的请求：挂在管理器的生命周期上下文上，而不是请求上下文
		m.startWorkerLocked(m.parentCtx, *p) //nolint:contextcheck // 有意使用管理器的生命周期上下文
		slog.Info("restarted provider worker", "provider_id", id, "type", p.ProviderType, "category", p.Category)
	} else if err := m.repo.UpdateStatus(ctx, id, "IDLE", nil, ""); err != nil {
		// 状态没写成只记日志：Worker 已停，重载本身已经生效
		slog.Warn("mark provider idle failed", "provider_id", id, "error", err)
	}

	return nil
}

// StopAll 停止所有 Worker
func (m *ProviderManager) StopAll() {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.cancel != nil {
		m.cancel()
	}
	for id, cancel := range m.workers {
		cancel()
		delete(m.workers, id)
	}
	slog.Info("all provider workers stopped")
}

// startWorkerLocked 启动单个 Provider 的消费 Worker（内部需持有 mu 锁）。
// Worker 的生命周期挂在 ctx 上：ctx 结束时 Worker 退出；ctx 为 nil（管理器尚未 Start）时不启动。
func (m *ProviderManager) startWorkerLocked(ctx context.Context, p provider.DataProvider) {
	if ctx == nil {
		return
	}

	switch p.ProviderType {
	case provider.ProviderTypeKafka:
		workerCtx, workerCancel := context.WithCancel(ctx)
		m.workers[p.ID] = workerCancel
		go m.runKafkaWorker(workerCtx, p)
	case provider.ProviderTypeInfluxDB:
		// InfluxDB 为按需只读拉取数据源，无需常驻后台巡检协程
		slog.Debug("influxdb provider registered, on-demand query mode enabled", "id", p.ID)
	default:
		slog.Warn("unsupported provider type skipped", "id", p.ID, "type", p.ProviderType)
	}
}

// updateStatusDetached 写入数据源的运行状态。
// 状态记录的是 Worker 退出或消费出错的原因，Worker 的上下文此时往往已经结束；
// 所以写入不随 ctx 取消（继承其取值），但自带时限，避免数据库卡住时一直占着连接。
func (m *ProviderManager) updateStatusDetached(ctx context.Context, id, status string, lastSeen *time.Time, message string) {
	writeCtx, cancel := detachedTimeoutCtx(ctx, detachedWriteTimeout)
	defer cancel()
	if err := m.repo.UpdateStatus(writeCtx, id, status, lastSeen, message); err != nil {
		slog.Warn("update provider status failed", "provider_id", id, "status", status, "error", err)
	}
}

// runKafkaWorker 运行单个 Kafka 数据源消费者：校验配置、加入消费组，然后进入消费循环。
func (m *ProviderManager) runKafkaWorker(ctx context.Context, p provider.DataProvider) {
	var kCfg provider.KafkaConfig
	if err := json.Unmarshal(p.Config, &kCfg); err != nil {
		slog.Error("failed to unmarshal kafka provider config", "provider_id", p.ID, "error", err)
		m.updateStatusDetached(ctx, p.ID, "ERROR", nil, err.Error())
		return
	}

	brokers := splitBrokers(kCfg.Brokers)
	if len(brokers) == 0 || kCfg.Topic == "" {
		slog.Warn("invalid kafka config (empty brokers or topic)", "provider_id", p.ID)
		m.updateStatusDetached(ctx, p.ID, "ERROR", nil, "empty brokers or topic")
		return
	}

	if kCfg.GroupID == "" {
		kCfg.GroupID = "twin-provider-" + p.ID
	}

	saramaCfg, err := events.NewSaramaConfig(kCfg.SASLUser, kCfg.SASLPass)
	if err != nil {
		slog.Error("create sarama config failed", "provider_id", p.ID, "error", err)
		m.updateStatusDetached(ctx, p.ID, "ERROR", nil, err.Error())
		return
	}

	// 消费位移策略：默认从最早未消费(oldest)；若明确指定为 latest 则从最新消费
	isLatest := kCfg.InitialOffset == "latest"
	if isLatest {
		saramaCfg.Consumer.Offsets.Initial = sarama.OffsetNewest
	} else {
		saramaCfg.Consumer.Offsets.Initial = sarama.OffsetOldest
	}

	consumerGroup, err := sarama.NewConsumerGroup(brokers, kCfg.GroupID, saramaCfg)
	if err != nil {
		slog.Error("create kafka consumer group failed", "provider_id", p.ID, "error", err)
		m.updateStatusDetached(ctx, p.ID, "DISCONNECTED", nil, err.Error())
		return
	}
	defer consumerGroup.Close()

	m.updateStatusDetached(ctx, p.ID, "HEALTHY", nil, "")

	handler := &providerKafkaHandler{
		provider:      p,
		manager:       m,
		resetToLatest: isLatest,
	}

	m.consumeLoop(ctx, p, consumerGroup, kCfg.Topic, handler)
}
