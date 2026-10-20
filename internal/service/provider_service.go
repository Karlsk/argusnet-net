package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/IBM/sarama"

	"gitlab.com/pml/network-digital-twin/internal/alert"
	"gitlab.com/pml/network-digital-twin/internal/events"
	"gitlab.com/pml/network-digital-twin/internal/provider"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

// ProviderManager 动态调度与数据源 Worker 生命周期管理器
type ProviderManager struct {
	mu        sync.RWMutex
	repo      repository.ProviderRepository
	alertSvc  *AlertService
	syncSvc   *SyncService
	workers   map[string]context.CancelFunc // provider_id -> cancelFunc
	parentCtx context.Context
	cancel    context.CancelFunc
}

// NewProviderManager 创建 ProviderManager 实例
func NewProviderManager(repo repository.ProviderRepository, alertSvc *AlertService, syncSvc *SyncService) *ProviderManager {
	return &ProviderManager{
		repo:     repo,
		alertSvc: alertSvc,
		syncSvc:  syncSvc,
		workers:  make(map[string]context.CancelFunc),
	}
}

// Start 启动管理器，从仓储加载并拉起所有启用的 Provider
func (m *ProviderManager) Start(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.parentCtx, m.cancel = context.WithCancel(ctx)

	providers, err := m.repo.List(m.parentCtx)
	if err != nil {
		return fmt.Errorf("list providers on start: %w", err)
	}

	for _, p := range providers {
		if p.Enabled {
			m.startWorkerLocked(p)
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
		m.startWorkerLocked(*p)
		slog.Info("restarted provider worker", "provider_id", id, "type", p.ProviderType, "category", p.Category)
	} else {
		_ = m.repo.UpdateStatus(ctx, id, "IDLE", nil, "")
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

// startWorkerLocked 启动单个 Provider 的消费 Worker（内部需持有 mu 锁）
func (m *ProviderManager) startWorkerLocked(p provider.DataProvider) {
	if m.parentCtx == nil {
		return
	}

	workerCtx, workerCancel := context.WithCancel(m.parentCtx)
	m.workers[p.ID] = workerCancel

	switch p.ProviderType {
	case provider.ProviderTypeKafka:
		go m.runKafkaWorker(workerCtx, p)
	case provider.ProviderTypeInfluxDB:
		go m.runInfluxDBWorker(workerCtx, p)
	default:
		slog.Warn("unsupported provider type skipped", "id", p.ID, "type", p.ProviderType)
	}
}

// runKafkaWorker 运行单个 Kafka 数据源消费者
func (m *ProviderManager) runKafkaWorker(ctx context.Context, p provider.DataProvider) {
	var kCfg provider.KafkaConfig
	if err := json.Unmarshal(p.Config, &kCfg); err != nil {
		slog.Error("failed to unmarshal kafka provider config", "provider_id", p.ID, "error", err)
		_ = m.repo.UpdateStatus(context.Background(), p.ID, "ERROR", nil, err.Error())
		return
	}

	brokers := splitBrokers(kCfg.Brokers)
	if len(brokers) == 0 || kCfg.Topic == "" {
		slog.Warn("invalid kafka config (empty brokers or topic)", "provider_id", p.ID)
		_ = m.repo.UpdateStatus(context.Background(), p.ID, "ERROR", nil, "empty brokers or topic")
		return
	}

	if kCfg.GroupID == "" {
		kCfg.GroupID = "twin-provider-" + p.ID
	}

	saramaCfg, err := events.NewSaramaConfig(kCfg.SASLUser, kCfg.SASLPass)
	if err != nil {
		slog.Error("create sarama config failed", "provider_id", p.ID, "error", err)
		_ = m.repo.UpdateStatus(context.Background(), p.ID, "ERROR", nil, err.Error())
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
		_ = m.repo.UpdateStatus(context.Background(), p.ID, "DISCONNECTED", nil, err.Error())
		return
	}
	defer consumerGroup.Close()

	_ = m.repo.UpdateStatus(context.Background(), p.ID, "HEALTHY", nil, "")

	handler := &providerKafkaHandler{
		provider:      p,
		manager:       m,
		initialOffset: kCfg.InitialOffset,
		resetToLatest: isLatest,
	}

	for {
		if err := consumerGroup.Consume(ctx, []string{kCfg.Topic}, handler); err != nil {
			if ctx.Err() != nil {
				return
			}
			slog.Error("kafka provider consume error", "provider_id", p.ID, "error", err)
			_ = m.repo.UpdateStatus(context.Background(), p.ID, "ERROR", nil, err.Error())
			time.Sleep(3 * time.Second)
		}
		if ctx.Err() != nil {
			return
		}
	}
}

// providerKafkaHandler Sarama ConsumerGroupHandler 实现
type providerKafkaHandler struct {
	provider      provider.DataProvider
	manager       *ProviderManager
	initialOffset string
	resetToLatest bool
}

func (h *providerKafkaHandler) Setup(session sarama.ConsumerGroupSession) error {
	if h.resetToLatest {
		for topic, partitions := range session.Claims() {
			for _, partition := range partitions {
				session.ResetOffset(topic, partition, sarama.OffsetNewest, "")
			}
		}
		h.resetToLatest = false
		slog.Info("kafka consumer group initial offset reset to latest",
			"provider_id", h.provider.ID,
			"provider_name", h.provider.Name,
		)
	}
	return nil
}
func (h *providerKafkaHandler) Cleanup(_ sarama.ConsumerGroupSession) error { return nil }

func (h *providerKafkaHandler) ConsumeClaim(
	session sarama.ConsumerGroupSession,
	claim sarama.ConsumerGroupClaim,
) error {
	for msg := range claim.Messages() {
		now := time.Now()

		slog.Info("kafka message received by provider",
			"provider_id", h.provider.ID,
			"provider_name", h.provider.Name,
			"category", h.provider.Category,
			"topic", msg.Topic,
			"partition", msg.Partition,
			"offset", msg.Offset,
			"payload", string(msg.Value),
		)

		switch h.provider.Category {
		case provider.CategoryAlert:
			// 路由给 AlertService 告警治理与事件中心
			alerts, err := alert.ParseKafkaAlertMessage(msg.Value)
			if err != nil {
				slog.Warn("parse kafka alert message failed",
					"provider_id", h.provider.ID,
					"error", err,
					"payload", string(msg.Value),
				)
				_ = h.manager.repo.UpdateStatus(context.Background(), h.provider.ID, "HEALTHY", &now, "parse error: "+err.Error())
			} else if len(alerts) > 0 {
				for i := range alerts {
					alerts[i].ProviderID = h.provider.ID
					alerts[i].ProviderName = h.provider.Name
				}
				slog.Info("kafka alert message parsed successfully",
					"provider_id", h.provider.ID,
					"alerts_count", len(alerts),
					"name", alerts[0].Name,
					"severity", alerts[0].Severity,
					"entity", alerts[0].EntityName,
				)
				if h.manager.alertSvc != nil {
					incidents, ingestErr := h.manager.alertSvc.IngestAlerts(session.Context(), alerts)
					if ingestErr != nil {
						slog.Error("ingest alerts failed", "provider_id", h.provider.ID, "error", ingestErr)
					} else {
						slog.Info("alerts ingested and processed into incidents",
							"provider_id", h.provider.ID,
							"incidents_created_or_updated", len(incidents),
						)
					}
				}
				_ = h.manager.repo.UpdateStatus(context.Background(), h.provider.ID, "HEALTHY", &now, "")
			} else {
				slog.Debug("empty alerts after parsing kafka message", "provider_id", h.provider.ID)
			}

		case provider.CategoryTopology:
			// 路由给 SyncService 拓扑增量构建
			var event SyncEvent
			if err := json.Unmarshal(msg.Value, &event); err == nil && event.Action != "" {
				slog.Info("kafka topology event received",
					"provider_id", h.provider.ID,
					"action", event.Action,
					"entity_type", event.EntityType,
				)
				if h.manager.syncSvc != nil {
					_, syncErr := h.manager.syncSvc.IncrementalSync(session.Context(), event)
					if syncErr != nil {
						slog.Error("topology sync failed", "provider_id", h.provider.ID, "error", syncErr)
					}
				}
				_ = h.manager.repo.UpdateStatus(context.Background(), h.provider.ID, "HEALTHY", &now, "")
			} else if err != nil {
				slog.Warn("parse kafka topology event failed",
					"provider_id", h.provider.ID,
					"error", err,
					"payload", string(msg.Value),
				)
			}
		}

		session.MarkMessage(msg, "")
	}
	return nil
}

func splitBrokers(s string) []string {
	parts := strings.Split(s, ",")
	var result []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			result = append(result, p)
		}
	}
	return result
}

// runInfluxDBWorker 运行单个 InfluxDB 数据源探活与状态巡检 Worker
func (m *ProviderManager) runInfluxDBWorker(ctx context.Context, p provider.DataProvider) {
	var cfg provider.InfluxDBConfig
	if err := json.Unmarshal(p.Config, &cfg); err != nil {
		slog.Error("failed to unmarshal influxdb provider config", "provider_id", p.ID, "error", err)
		_ = m.repo.UpdateStatus(context.Background(), p.ID, "ERROR", nil, err.Error())
		return
	}

	client, err := provider.NewInfluxClient(cfg)
	if err != nil {
		slog.Error("create influxdb client failed", "provider_id", p.ID, "error", err)
		_ = m.repo.UpdateStatus(context.Background(), p.ID, "ERROR", nil, err.Error())
		return
	}

	// 立即执行一次 Ping
	check := func() {
		res, pingErr := client.Ping(ctx)
		now := time.Now()
		if pingErr != nil {
			slog.Warn("influxdb health check failed", "provider_id", p.ID, "error", pingErr)
			_ = m.repo.UpdateStatus(context.Background(), p.ID, "DISCONNECTED", &now, pingErr.Error())
		} else {
			slog.Debug("influxdb health check ok", "provider_id", p.ID, "version", res.ServerVersion, "msg", res.Message)
			_ = m.repo.UpdateStatus(context.Background(), p.ID, "HEALTHY", &now, "")
		}
	}

	check()

	// 定时 30 秒巡检
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			check()
		}
	}
}
