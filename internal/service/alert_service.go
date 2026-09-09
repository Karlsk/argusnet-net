// Package service 业务服务层
package service

import (
	"context"
	"fmt"
	"log/slog"

	"gitlab.com/pml/network-digital-twin/internal/alert"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

// AlertService 告警接入、事件化聚合与持久化服务。
type AlertService struct {
	aggregator *alert.AlertAggregator
	repo       repository.AlertRepository
}

// NewAlertService 创建 AlertService 实例。
func NewAlertService(aggregator *alert.AlertAggregator, repo repository.AlertRepository) *AlertService {
	if aggregator == nil {
		aggregator = alert.NewAlertAggregator(alert.DefaultAggregatorConfig())
	}
	if repo == nil {
		repo = repository.NewMemAlertRepository()
	}
	return &AlertService{
		aggregator: aggregator,
		repo:       repo,
	}
}

// InitFromRepo 在服务启动时从持久化存储预热恢复未解决的事件与治理配置。
func (s *AlertService) InitFromRepo(ctx context.Context) error {
	// 1. 恢复配置
	cfg, err := s.repo.GetGovernanceConfig(ctx)
	if err != nil {
		slog.Warn("load governance config from repo failed", "error", err)
	} else if cfg != nil {
		s.aggregator.UpdateConfig(*cfg)
		slog.Info("alert governance rules loaded from dedicated tables",
			"provider_dedup_rules", len(cfg.ProviderDedupRules),
			"filter_rules", len(cfg.FilterRules),
			"correlation_rules", len(cfg.Rules),
		)
	}

	// 2. 预热未解决的 Incidents
	openIncidents, err := s.repo.ListIncidents(ctx, 1000, "open")
	if err != nil {
		slog.Warn("load open incidents from repo failed", "error", err)
	} else if len(openIncidents) > 0 {
		s.aggregator.LoadIncidents(openIncidents)
		slog.Info("open incidents preloaded into memory", "count", len(openIncidents))
	}

	return nil
}

// IngestAlerts 接入原始告警流，执行指纹去重、事件化收敛并持久化落盘。
func (s *AlertService) IngestAlerts(ctx context.Context, alerts []alert.RawAlert) ([]*alert.Incident, error) {
	if len(alerts) == 0 {
		return nil, nil
	}

	normList, incidents, err := s.aggregator.Ingest(alerts)
	if err != nil {
		return nil, fmt.Errorf("ingest alerts: %w", err)
	}

	// 同步持久化 Incidents 到数据库
	if err := s.repo.SaveIncidentsBatch(ctx, incidents); err != nil {
		slog.Error("persist incidents to repo failed", "error", err)
	}

	slog.Info("alerts ingested and aggregated",
		"raw_count", len(alerts),
		"normalized_count", len(normList),
		"incidents_count", len(incidents),
	)

	return incidents, nil
}

// ListIncidentsPaged 分页与多维过滤查询聚合事件列表（优先从 Repo 读取完整历史）。
func (s *AlertService) ListIncidentsPaged(ctx context.Context, query alert.IncidentQueryParams) (*alert.IncidentPageResult, error) {
	// 优先从持久化数据库读取
	res, err := s.repo.ListIncidentsPaged(ctx, query)
	if err == nil && (res.Total > 0 || len(res.Items) > 0) {
		return res, nil
	}
	// Fallback 到内存
	return s.aggregator.ListIncidentsPaged(query), nil
}

// ListIncidents 查询聚合事件列表（兼容旧接口）。
func (s *AlertService) ListIncidents(ctx context.Context, limit int, status string) ([]*alert.Incident, error) {
	res, err := s.ListIncidentsPaged(ctx, alert.IncidentQueryParams{
		Page:     1,
		PageSize: limit,
		Status:   alert.IncidentStatus(status),
	})
	if err != nil {
		return nil, err
	}
	return res.Items, nil
}

// GetIncidentStats 获取未关闭事件宏观统计与收敛降噪指标。
func (s *AlertService) GetIncidentStats(ctx context.Context) (*alert.IncidentStats, error) {
	// 优先从持久化数据库读取
	stats, err := s.repo.GetIncidentStats(ctx)
	if err == nil && (stats.TotalOpen > 0 || stats.TotalRawAlerts > 0) {
		return stats, nil
	}
	// Fallback 到内存计算
	return s.aggregator.GetStats(), nil
}

// ListAlertsPaged 分页与多维检索查询所有已归一化告警流（Alerts Feed）。
func (s *AlertService) ListAlertsPaged(ctx context.Context, query alert.AlertQueryParams) (*alert.AlertPageResult, error) {
	return s.aggregator.ListAlertsPaged(query), nil
}

// ListAlerts 查询所有已归一化告警流（兼容旧包装器）。
func (s *AlertService) ListAlerts(ctx context.Context, limit int, severity, providerID, keyword string) ([]*alert.NormalizedAlert, error) {
	return s.aggregator.ListAlerts(limit, severity, providerID, keyword), nil
}

// GetIncident 获取单个事件详情。
func (s *AlertService) GetIncident(ctx context.Context, id string) (*alert.Incident, error) {
	inc, err := s.repo.GetIncident(ctx, id)
	if err == nil {
		return inc, nil
	}
	return s.aggregator.GetIncident(id)
}

// ResolveIncident 标记事件已解决并持久化更新。
func (s *AlertService) ResolveIncident(ctx context.Context, id string) error {
	_ = s.aggregator.ResolveIncident(id)
	return s.repo.ResolveIncident(ctx, id)
}

// DeleteIncident 物理删除事件（从内存和持久化存储中清除）。
func (s *AlertService) DeleteIncident(ctx context.Context, id string) error {
	_ = s.aggregator.DeleteIncident(id)
	return s.repo.DeleteIncident(ctx, id)
}

// GetConfig 获取当前告警治理与去重配置。
func (s *AlertService) GetConfig(ctx context.Context) alert.AggregatorConfig {
	return s.aggregator.GetConfig()
}

// UpdateConfig 动态更新告警治理与去重配置并持久化。
func (s *AlertService) UpdateConfig(ctx context.Context, cfg alert.AggregatorConfig) error {
	s.aggregator.UpdateConfig(cfg)
	if err := s.repo.SaveGovernanceConfig(ctx, cfg); err != nil {
		slog.Warn("save governance config to repo failed", "error", err)
	}
	return nil
}
