// Package service 业务服务层
package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"gitlab.com/pml/network-digital-twin/internal/alert"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

// AlertService 告警接入、事件化聚合与持久化服务。
type AlertService struct {
	aggregator     *alert.AlertAggregator
	repo           repository.AlertRepository
	onIncidentHook func(ctx context.Context, inc *alert.Incident)
}

// SetIncidentHook 设置事件产生/更新时的异步回调
func (s *AlertService) SetIncidentHook(hook func(ctx context.Context, inc *alert.Incident)) {
	s.onIncidentHook = hook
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

	// 3. 预热最近活跃告警流（包含未聚类独立告警）
	openAlerts, err := s.repo.ListAlertsPaged(ctx, alert.AlertQueryParams{
		Page:     1,
		PageSize: 1000,
	})
	if err != nil {
		slog.Warn("load open alerts from repo failed", "error", err)
	} else if openAlerts != nil && len(openAlerts.Items) > 0 {
		s.aggregator.LoadAlerts(openAlerts.Items)
		slog.Info("active alerts preloaded into memory", "count", len(openAlerts.Items))
	}

	return nil
}

// IngestAlerts 接入原始告警流，执行指纹去重、事件化收敛并持久化落盘。
// 归一化告警或事件落盘失败时返回错误，调用方据此向数据源报告失败以便重投；落盘失败时不触发 Incident 回调。
// 内存聚合状态此时已经更新，重投同一条告警不会产生重复事件，只会补上没存进去的记录。
func (s *AlertService) IngestAlerts(ctx context.Context, alerts []alert.RawAlert) ([]*alert.Incident, error) {
	if len(alerts) == 0 {
		return nil, nil
	}

	normList, incidents, err := s.aggregator.Ingest(alerts)
	if err != nil {
		return nil, fmt.Errorf("ingest alerts: %w", err)
	}

	var persistErrs []error

	// 1. 同步持久化 Incidents 到数据库 (若存在生成的事件)
	if len(incidents) > 0 {
		if err := s.repo.SaveIncidentsBatch(ctx, incidents); err != nil {
			slog.Error("persist incidents to repo failed", "error", err)
			persistErrs = append(persistErrs, fmt.Errorf("save incidents: %w", err))
		}
	}

	// 2. 将所有归一化告警全量落盘（包含未聚类独立告警，incident_id 允许为 NULL）
	if len(normList) > 0 {
		if err := s.repo.SaveAlertsBatch(ctx, normList); err != nil {
			slog.Error("persist normalized alerts to repo failed", "error", err)
			persistErrs = append(persistErrs, fmt.Errorf("save alerts: %w", err))
		}
	}

	if err := errors.Join(persistErrs...); err != nil {
		return incidents, fmt.Errorf("persist ingested alerts: %w", err)
	}

	// 3. 若注册了 Incident 回调，异步触发（用于后台自动化诊断等场景）
	if s.onIncidentHook != nil && len(incidents) > 0 {
		for _, inc := range incidents {
			if inc.Status != alert.IncidentStatusResolved {
				// 回调在接入请求结束后仍要执行：继承请求的取值，但不随请求取消
				go s.onIncidentHook(context.WithoutCancel(ctx), inc)
			}
		}
	}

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

// ListAlertsPaged 分页与多维检索查询所有已归一化告警流（Alerts Feed，优先从持久化数据库读取）。
func (s *AlertService) ListAlertsPaged(ctx context.Context, query alert.AlertQueryParams) (*alert.AlertPageResult, error) {
	// 优先从持久化数据库读取
	res, err := s.repo.ListAlertsPaged(ctx, query)
	if err == nil && (res.Total > 0 || len(res.Items) > 0 || res.ActiveTotal > 0 || res.DismissedTotal > 0) {
		return res, nil
	}
	if err != nil {
		slog.Warn("list alerts from repo failed, falling back to memory", "error", err)
	}
	// Fallback 到内存
	return s.aggregator.ListAlertsPaged(query), nil
}

// ListAlerts 查询所有已归一化告警流（兼容旧包装器）。
func (s *AlertService) ListAlerts(ctx context.Context, limit int, severity, providerID, keyword string) ([]*alert.NormalizedAlert, error) {
	res, err := s.ListAlertsPaged(ctx, alert.AlertQueryParams{
		Page:       1,
		PageSize:   limit,
		Severity:   alert.Severity(severity),
		ProviderID: providerID,
		Keyword:    keyword,
	})
	if err != nil {
		return nil, err
	}
	return res.Items, nil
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

// DismissAlert 软屏蔽指定告警实例，使其不再出现在默认 Feed 视图中。
// identifier 优先支持告警唯一实例 ID，兼容支持指纹；by 为操作人标识（可选）。
func (s *AlertService) DismissAlert(ctx context.Context, identifier, by string) error {
	if err := s.aggregator.DismissAlert(identifier, by); err != nil {
		return err
	}
	if s.repo != nil {
		if err := s.repo.DismissAlert(ctx, identifier, by, time.Now()); err != nil {
			slog.Warn("persist alert dismiss to repo failed", "identifier", identifier, "error", err)
		}
	}
	return nil
}

// RestoreAlert 取消指定告警的 Dismiss 状态，使其重新出现在 Feed 中。
// identifier 优先支持告警唯一实例 ID，兼容支持指纹。
func (s *AlertService) RestoreAlert(ctx context.Context, identifier string) error {
	if err := s.aggregator.RestoreAlert(identifier); err != nil {
		return err
	}
	if s.repo != nil {
		if err := s.repo.RestoreAlert(ctx, identifier); err != nil {
			slog.Warn("persist alert restore to repo failed", "identifier", identifier, "error", err)
		}
	}
	return nil
}

// BatchDismissAlerts 批量软屏蔽告警实例。
func (s *AlertService) BatchDismissAlerts(ctx context.Context, identifiers []string, by string) (int, error) {
	if len(identifiers) == 0 {
		return 0, nil
	}
	count := s.aggregator.BatchDismissAlerts(identifiers, by)
	if s.repo != nil {
		if err := s.repo.BatchDismissAlerts(ctx, identifiers, by, time.Now()); err != nil {
			slog.Warn("persist batch alert dismiss to repo failed", "error", err)
		}
	}
	return count, nil
}

// BatchRestoreAlerts 批量恢复已软屏蔽的告警实例。
func (s *AlertService) BatchRestoreAlerts(ctx context.Context, identifiers []string) (int, error) {
	if len(identifiers) == 0 {
		return 0, nil
	}
	count := s.aggregator.BatchRestoreAlerts(identifiers)
	if s.repo != nil {
		if err := s.repo.BatchRestoreAlerts(ctx, identifiers); err != nil {
			slog.Warn("persist batch alert restore to repo failed", "error", err)
		}
	}
	return count, nil
}
