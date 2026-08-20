package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"gitlab.com/pml/network-digital-twin/internal/alert"
)

// AlertRepository 告警治理与事件中心持久化接口。
type AlertRepository interface {
	SaveIncident(ctx context.Context, incident *alert.Incident) error
	SaveIncidentsBatch(ctx context.Context, incidents []*alert.Incident) error
	GetIncident(ctx context.Context, id string) (*alert.Incident, error)
	ListIncidents(ctx context.Context, limit int, status string) ([]*alert.Incident, error)
	ResolveIncident(ctx context.Context, id string) error

	// 规则专表接口
	ListFilterRules(ctx context.Context) ([]*alert.FilterRule, error)
	SaveFilterRulesBatch(ctx context.Context, rules []alert.FilterRule) error
	ListCorrelationRules(ctx context.Context) ([]*alert.CorrelationRule, error)
	SaveCorrelationRulesBatch(ctx context.Context, rules []alert.CorrelationRule) error

	// 聚合配置接口
	GetGovernanceConfig(ctx context.Context) (*alert.AggregatorConfig, error)
	SaveGovernanceConfig(ctx context.Context, cfg alert.AggregatorConfig) error
}

// ---------------------------------------------------------------------------
// PostgreSQL 实现: PGAlertRepository
// ---------------------------------------------------------------------------

type PGAlertRepository struct {
	pool *pgxpool.Pool
}

// NewPGAlertRepository 创建 PGAlertRepository 实例。
func NewPGAlertRepository(pool *pgxpool.Pool) *PGAlertRepository {
	return &PGAlertRepository{pool: pool}
}

// SaveIncident 持久化单个 Incident 及其关联告警明细。
func (r *PGAlertRepository) SaveIncident(ctx context.Context, incident *alert.Incident) error {
	if incident == nil {
		return nil
	}
	return r.SaveIncidentsBatch(ctx, []*alert.Incident{incident})
}

// SaveIncidentsBatch 事务批量持久化 Incidents 及告警明细。
func (r *PGAlertRepository) SaveIncidentsBatch(ctx context.Context, incidents []*alert.Incident) error {
	if len(incidents) == 0 {
		return nil
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx for save incidents: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	upsertIncidentSQL := `
		INSERT INTO incidents (
			id, title, severity, primary_uri, affected_uris, status, window_start, window_end, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (id) DO UPDATE SET
			title = EXCLUDED.title,
			severity = EXCLUDED.severity,
			primary_uri = EXCLUDED.primary_uri,
			affected_uris = EXCLUDED.affected_uris,
			status = EXCLUDED.status,
			window_start = EXCLUDED.window_start,
			window_end = EXCLUDED.window_end,
			updated_at = EXCLUDED.updated_at
	`

	upsertAlertSQL := `
		INSERT INTO incident_alerts (
			incident_id, fingerprint, entity_uri, entity_type, source, name, severity,
			count, flap_count, labels, description, started_at, last_seen_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		ON CONFLICT (incident_id, fingerprint) DO UPDATE SET
			severity = EXCLUDED.severity,
			count = EXCLUDED.count,
			flap_count = EXCLUDED.flap_count,
			labels = EXCLUDED.labels,
			description = EXCLUDED.description,
			last_seen_at = EXCLUDED.last_seen_at
	`

	for _, inc := range incidents {
		if inc == nil {
			continue
		}
		_, err := tx.Exec(ctx, upsertIncidentSQL,
			inc.ID,
			inc.Title,
			string(inc.Severity),
			inc.PrimaryURI,
			inc.AffectedURIs,
			string(inc.Status),
			inc.WindowStart,
			inc.WindowEnd,
			inc.CreatedAt,
			inc.UpdatedAt,
		)
		if err != nil {
			return fmt.Errorf("upsert incident %s: %w", inc.ID, err)
		}

		for _, a := range inc.Alerts {
			if a == nil {
				continue
			}
			labelsJSON, _ := json.Marshal(a.Labels)
			_, err := tx.Exec(ctx, upsertAlertSQL,
				inc.ID,
				a.Fingerprint,
				a.EntityURI,
				a.EntityType,
				a.Source,
				a.Name,
				string(a.Severity),
				a.Count,
				a.FlapCount,
				labelsJSON,
				a.Description,
				a.StartedAt,
				a.LastSeenAt,
			)
			if err != nil {
				return fmt.Errorf("upsert incident alert %s: %w", a.Fingerprint, err)
			}
		}
	}

	return tx.Commit(ctx)
}

// GetIncident 根据 ID 查询单个 Incident 及其收敛告警列表。
func (r *PGAlertRepository) GetIncident(ctx context.Context, id string) (*alert.Incident, error) {
	incidentSQL := `
		SELECT id, title, severity, primary_uri, affected_uris, status, window_start, window_end, created_at, updated_at
		FROM incidents
		WHERE id = $1
	`
	var inc alert.Incident
	var sev string
	var st string

	err := r.pool.QueryRow(ctx, incidentSQL, id).Scan(
		&inc.ID,
		&inc.Title,
		&sev,
		&inc.PrimaryURI,
		&inc.AffectedURIs,
		&st,
		&inc.WindowStart,
		&inc.WindowEnd,
		&inc.CreatedAt,
		&inc.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, alert.ErrIncidentNotFound
		}
		return nil, fmt.Errorf("query incident by id %s: %w", id, err)
	}

	inc.Severity = alert.Severity(sev)
	inc.Status = alert.IncidentStatus(st)

	alertsSQL := `
		SELECT fingerprint, entity_uri, entity_type, source, name, severity, count, flap_count, labels, description, started_at, last_seen_at
		FROM incident_alerts
		WHERE incident_id = $1
		ORDER BY last_seen_at DESC
	`
	rows, err := r.pool.Query(ctx, alertsSQL, id)
	if err != nil {
		return nil, fmt.Errorf("query incident alerts for %s: %w", id, err)
	}
	defer rows.Close()

	for rows.Next() {
		var a alert.NormalizedAlert
		var aSev string
		var labelsJSON []byte
		var desc *string

		if err := rows.Scan(
			&a.Fingerprint,
			&a.EntityURI,
			&a.EntityType,
			&a.Source,
			&a.Name,
			&aSev,
			&a.Count,
			&a.FlapCount,
			&labelsJSON,
			&desc,
			&a.StartedAt,
			&a.LastSeenAt,
		); err != nil {
			return nil, fmt.Errorf("scan incident alert: %w", err)
		}

		a.Severity = alert.Severity(aSev)
		if desc != nil {
			a.Description = *desc
		}
		if len(labelsJSON) > 0 {
			_ = json.Unmarshal(labelsJSON, &a.Labels)
		}
		inc.Alerts = append(inc.Alerts, &a)
	}

	return &inc, nil
}

// ListIncidents 查询事件列表。
func (r *PGAlertRepository) ListIncidents(ctx context.Context, limit int, status string) ([]*alert.Incident, error) {
	if limit <= 0 {
		limit = 50
	}

	var querySQL string
	var rows pgx.Rows
	var err error

	if status != "" {
		querySQL = `
			SELECT id, title, severity, primary_uri, affected_uris, status, window_start, window_end, created_at, updated_at
			FROM incidents
			WHERE status = $1
			ORDER BY updated_at DESC
			LIMIT $2
		`
		rows, err = r.pool.Query(ctx, querySQL, status, limit)
	} else {
		querySQL = `
			SELECT id, title, severity, primary_uri, affected_uris, status, window_start, window_end, created_at, updated_at
			FROM incidents
			ORDER BY updated_at DESC
			LIMIT $1
		`
		rows, err = r.pool.Query(ctx, querySQL, limit)
	}
	if err != nil {
		return nil, fmt.Errorf("list incidents: %w", err)
	}
	defer rows.Close()

	var incidents []*alert.Incident
	var incidentIDs []string

	for rows.Next() {
		var inc alert.Incident
		var sev string
		var st string

		if err := rows.Scan(
			&inc.ID,
			&inc.Title,
			&sev,
			&inc.PrimaryURI,
			&inc.AffectedURIs,
			&st,
			&inc.WindowStart,
			&inc.WindowEnd,
			&inc.CreatedAt,
			&inc.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan incident: %w", err)
		}

		inc.Severity = alert.Severity(sev)
		inc.Status = alert.IncidentStatus(st)
		inc.Alerts = make([]*alert.NormalizedAlert, 0)

		incidents = append(incidents, &inc)
		incidentIDs = append(incidentIDs, inc.ID)
	}

	// 批量查询所有匹配事件关联的 alerts
	if len(incidentIDs) > 0 {
		alertsSQL := `
			SELECT incident_id, fingerprint, entity_uri, entity_type, source, name, severity, count, flap_count, labels, description, started_at, last_seen_at
			FROM incident_alerts
			WHERE incident_id = ANY($1)
			ORDER BY last_seen_at DESC
		`
		aRows, err := r.pool.Query(ctx, alertsSQL, incidentIDs)
		if err == nil {
			defer aRows.Close()
			alertMap := make(map[string][]*alert.NormalizedAlert)

			for aRows.Next() {
				var incID string
				var a alert.NormalizedAlert
				var aSev string
				var labelsJSON []byte
				var desc *string

				if err := aRows.Scan(
					&incID,
					&a.Fingerprint,
					&a.EntityURI,
					&a.EntityType,
					&a.Source,
					&a.Name,
					&aSev,
					&a.Count,
					&a.FlapCount,
					&labelsJSON,
					&desc,
					&a.StartedAt,
					&a.LastSeenAt,
				); err == nil {
					a.Severity = alert.Severity(aSev)
					if desc != nil {
						a.Description = *desc
					}
					if len(labelsJSON) > 0 {
						_ = json.Unmarshal(labelsJSON, &a.Labels)
					}
					alertMap[incID] = append(alertMap[incID], &a)
				}
			}

			for _, inc := range incidents {
				if alts, ok := alertMap[inc.ID]; ok {
					inc.Alerts = alts
				}
			}
		}
	}

	return incidents, nil
}

// ResolveIncident 标记事件为已解决。
func (r *PGAlertRepository) ResolveIncident(ctx context.Context, id string) error {
	updateSQL := `
		UPDATE incidents
		SET status = 'resolved', updated_at = NOW()
		WHERE id = $1
	`
	cmdTag, err := r.pool.Exec(ctx, updateSQL, id)
	if err != nil {
		return fmt.Errorf("resolve incident in pg: %w", err)
	}
	if cmdTag.RowsAffected() == 0 {
		return alert.ErrIncidentNotFound
	}
	return nil
}

// ---------------------------------------------------------------------------
// 独立专表操作: alert_filter_rules
// ---------------------------------------------------------------------------

func (r *PGAlertRepository) ListFilterRules(ctx context.Context) ([]*alert.FilterRule, error) {
	querySQL := `
		SELECT id, name, enabled, sources, alert_names, severities, entity_pattern, label_match, action, description
		FROM alert_filter_rules
		ORDER BY created_at ASC
	`
	rows, err := r.pool.Query(ctx, querySQL)
	if err != nil {
		return nil, fmt.Errorf("list filter rules: %w", err)
	}
	defer rows.Close()

	var rules []*alert.FilterRule
	for rows.Next() {
		var rule alert.FilterRule
		var severitiesStr []string
		var labelMatchJSON []byte
		var entityPattern *string

		if err := rows.Scan(
			&rule.ID,
			&rule.Name,
			&rule.Enabled,
			&rule.Sources,
			&rule.AlertNames,
			&severitiesStr,
			&entityPattern,
			&labelMatchJSON,
			&rule.Action,
			&rule.Description,
		); err != nil {
			return nil, fmt.Errorf("scan filter rule: %w", err)
		}

		if entityPattern != nil {
			rule.EntityPattern = *entityPattern
		}
		for _, s := range severitiesStr {
			rule.Severities = append(rule.Severities, alert.Severity(s))
		}
		if len(labelMatchJSON) > 0 {
			_ = json.Unmarshal(labelMatchJSON, &rule.LabelMatch)
		}
		rules = append(rules, &rule)
	}
	return rules, nil
}

func (r *PGAlertRepository) SaveFilterRulesBatch(ctx context.Context, rules []alert.FilterRule) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx for save filter rules: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	// 清空旧规则并插入新规则
	if _, err := tx.Exec(ctx, `TRUNCATE TABLE alert_filter_rules`); err != nil {
		return fmt.Errorf("truncate alert_filter_rules: %w", err)
	}

	insertSQL := `
		INSERT INTO alert_filter_rules (
			id, name, enabled, sources, alert_names, severities, entity_pattern, label_match, action, description, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, NOW())
	`
	for _, rule := range rules {
		var severitiesStr []string
		for _, s := range rule.Severities {
			severitiesStr = append(severitiesStr, string(s))
		}
		var labelMatchJSON []byte
		if len(rule.LabelMatch) > 0 {
			labelMatchJSON, _ = json.Marshal(rule.LabelMatch)
		}

		_, err := tx.Exec(ctx, insertSQL,
			rule.ID,
			rule.Name,
			rule.Enabled,
			rule.Sources,
			rule.AlertNames,
			severitiesStr,
			rule.EntityPattern,
			labelMatchJSON,
			rule.Action,
			rule.Description,
		)
		if err != nil {
			return fmt.Errorf("insert filter rule %s: %w", rule.ID, err)
		}
	}

	return tx.Commit(ctx)
}

// ---------------------------------------------------------------------------
// 独立专表操作: alert_correlation_rules
// ---------------------------------------------------------------------------

func (r *PGAlertRepository) ListCorrelationRules(ctx context.Context) ([]*alert.CorrelationRule, error) {
	querySQL := `
		SELECT id, name, enabled, alert_names, group_by, window_minutes, description
		FROM alert_correlation_rules
		ORDER BY created_at ASC
	`
	rows, err := r.pool.Query(ctx, querySQL)
	if err != nil {
		return nil, fmt.Errorf("list correlation rules: %w", err)
	}
	defer rows.Close()

	var rules []*alert.CorrelationRule
	for rows.Next() {
		var rule alert.CorrelationRule
		if err := rows.Scan(
			&rule.ID,
			&rule.Name,
			&rule.Enabled,
			&rule.AlertNames,
			&rule.GroupBy,
			&rule.WindowMinutes,
			&rule.Description,
		); err != nil {
			return nil, fmt.Errorf("scan correlation rule: %w", err)
		}
		rules = append(rules, &rule)
	}
	return rules, nil
}

func (r *PGAlertRepository) SaveCorrelationRulesBatch(ctx context.Context, rules []alert.CorrelationRule) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx for save correlation rules: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	if _, err := tx.Exec(ctx, `TRUNCATE TABLE alert_correlation_rules`); err != nil {
		return fmt.Errorf("truncate alert_correlation_rules: %w", err)
	}

	insertSQL := `
		INSERT INTO alert_correlation_rules (
			id, name, enabled, alert_names, group_by, window_minutes, description, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, NOW())
	`
	for _, rule := range rules {
		_, err := tx.Exec(ctx, insertSQL,
			rule.ID,
			rule.Name,
			rule.Enabled,
			rule.AlertNames,
			rule.GroupBy,
			rule.WindowMinutes,
			rule.Description,
		)
		if err != nil {
			return fmt.Errorf("insert correlation rule %s: %w", rule.ID, err)
		}
	}

	return tx.Commit(ctx)
}

// ---------------------------------------------------------------------------
// 聚合治理配置: 联动 system_configs + 独立专表
// ---------------------------------------------------------------------------

// GetGovernanceConfig 获取已持久化的告警治理配置（自动从专表与基础配置聚合）。
func (r *PGAlertRepository) GetGovernanceConfig(ctx context.Context) (*alert.AggregatorConfig, error) {
	querySQL := `SELECT value FROM system_configs WHERE key = 'alert_governance_config'`
	var valJSON []byte
	var cfg alert.AggregatorConfig

	err := r.pool.QueryRow(ctx, querySQL).Scan(&valJSON)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("get alert governance config: %w", err)
		}
		// 暂无基础配置，采用默认
		cfg = alert.DefaultAggregatorConfig()
	} else {
		if err := json.Unmarshal(valJSON, &cfg); err != nil {
			return nil, fmt.Errorf("unmarshal alert governance config: %w", err)
		}
	}

	// 优先从独立专表加载 filter_rules
	if filterRules, err := r.ListFilterRules(ctx); err == nil && len(filterRules) > 0 {
		var derefFilters []alert.FilterRule
		for _, f := range filterRules {
			derefFilters = append(derefFilters, *f)
		}
		cfg.FilterRules = derefFilters
	}

	// 优先从独立专表加载 correlation_rules
	if corrRules, err := r.ListCorrelationRules(ctx); err == nil && len(corrRules) > 0 {
		var derefCorrs []alert.CorrelationRule
		for _, c := range corrRules {
			derefCorrs = append(derefCorrs, *c)
		}
		cfg.Rules = derefCorrs
	}

	return &cfg, nil
}

// SaveGovernanceConfig 持久化告警治理配置（基础参数写入 system_configs，规则写入独立专表）。
func (r *PGAlertRepository) SaveGovernanceConfig(ctx context.Context, cfg alert.AggregatorConfig) error {
	// 1. 保存规则到独立专表
	if len(cfg.FilterRules) > 0 {
		if err := r.SaveFilterRulesBatch(ctx, cfg.FilterRules); err != nil {
			return fmt.Errorf("save filter rules to dedicated table: %w", err)
		}
	}
	if len(cfg.Rules) > 0 {
		if err := r.SaveCorrelationRulesBatch(ctx, cfg.Rules); err != nil {
			return fmt.Errorf("save correlation rules to dedicated table: %w", err)
		}
	}

	// 2. 保存基础参数到 system_configs
	valJSON, err := json.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("marshal alert governance config: %w", err)
	}

	upsertSQL := `
		INSERT INTO system_configs (key, value, updated_at)
		VALUES ('alert_governance_config', $1, NOW())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = EXCLUDED.updated_at
	`
	_, err = r.pool.Exec(ctx, upsertSQL, valJSON)
	if err != nil {
		return fmt.Errorf("save alert governance config to pg: %w", err)
	}
	return nil
}

// ---------------------------------------------------------------------------
// 内存 Fallback 实现: MemAlertRepository
// ---------------------------------------------------------------------------

type MemAlertRepository struct {
	mu               sync.RWMutex
	incidents        map[string]*alert.Incident
	config           *alert.AggregatorConfig
	filterRules      []alert.FilterRule
	correlationRules []alert.CorrelationRule
}

// NewMemAlertRepository 创建内存 Fallback Repository。
func NewMemAlertRepository() *MemAlertRepository {
	return &MemAlertRepository{
		incidents: make(map[string]*alert.Incident),
	}
}

func (m *MemAlertRepository) SaveIncident(ctx context.Context, incident *alert.Incident) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if incident != nil {
		m.incidents[incident.ID] = incident
	}
	return nil
}

func (m *MemAlertRepository) SaveIncidentsBatch(ctx context.Context, incidents []*alert.Incident) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, inc := range incidents {
		if inc != nil {
			m.incidents[inc.ID] = inc
		}
	}
	return nil
}

func (m *MemAlertRepository) GetIncident(ctx context.Context, id string) (*alert.Incident, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	inc, ok := m.incidents[id]
	if !ok {
		return nil, alert.ErrIncidentNotFound
	}
	return inc, nil
}

func (m *MemAlertRepository) ListIncidents(ctx context.Context, limit int, status string) ([]*alert.Incident, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var result []*alert.Incident
	for _, inc := range m.incidents {
		if status != "" && string(inc.Status) != status {
			continue
		}
		result = append(result, inc)
	}

	sort.Slice(result, func(i, j int) bool {
		return result[i].UpdatedAt.After(result[j].UpdatedAt)
	})

	if limit > 0 && len(result) > limit {
		result = result[:limit]
	}
	return result, nil
}

func (m *MemAlertRepository) ResolveIncident(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	inc, ok := m.incidents[id]
	if !ok {
		return alert.ErrIncidentNotFound
	}
	inc.Status = alert.IncidentStatusResolved
	inc.UpdatedAt = time.Now()
	return nil
}

func (m *MemAlertRepository) ListFilterRules(_ context.Context) ([]*alert.FilterRule, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var res []*alert.FilterRule
	for i := range m.filterRules {
		res = append(res, &m.filterRules[i])
	}
	return res, nil
}

func (m *MemAlertRepository) SaveFilterRulesBatch(_ context.Context, rules []alert.FilterRule) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.filterRules = rules
	return nil
}

func (m *MemAlertRepository) ListCorrelationRules(_ context.Context) ([]*alert.CorrelationRule, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var res []*alert.CorrelationRule
	for i := range m.correlationRules {
		res = append(res, &m.correlationRules[i])
	}
	return res, nil
}

func (m *MemAlertRepository) SaveCorrelationRulesBatch(_ context.Context, rules []alert.CorrelationRule) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.correlationRules = rules
	return nil
}

func (m *MemAlertRepository) GetGovernanceConfig(ctx context.Context) (*alert.AggregatorConfig, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.config == nil {
		return nil, nil
	}
	cp := *m.config
	if len(m.filterRules) > 0 {
		cp.FilterRules = m.filterRules
	}
	if len(m.correlationRules) > 0 {
		cp.Rules = m.correlationRules
	}
	return &cp, nil
}

func (m *MemAlertRepository) SaveGovernanceConfig(ctx context.Context, cfg alert.AggregatorConfig) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.config = &cfg
	return nil
}
