package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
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
	ListIncidentsPaged(ctx context.Context, query alert.IncidentQueryParams) (*alert.IncidentPageResult, error)
	GetIncidentStats(ctx context.Context) (*alert.IncidentStats, error)
	ResolveIncident(ctx context.Context, id string) error
	DeleteIncident(ctx context.Context, id string) error

	// 告警全量落盘与动态流分页查询接口
	SaveAlertsBatch(ctx context.Context, alerts []*alert.NormalizedAlert) error
	ListAlertsPaged(ctx context.Context, query alert.AlertQueryParams) (*alert.AlertPageResult, error)


	// 规则专表接口
	ListFilterRules(ctx context.Context) ([]*alert.FilterRule, error)
	SaveFilterRulesBatch(ctx context.Context, rules []alert.FilterRule) error
	ListCorrelationRules(ctx context.Context) ([]*alert.CorrelationRule, error)
	SaveCorrelationRulesBatch(ctx context.Context, rules []alert.CorrelationRule) error
	ListProviderDedupRules(ctx context.Context) ([]*alert.ProviderDedupRule, error)
	SaveProviderDedupRulesBatch(ctx context.Context, rules []alert.ProviderDedupRule) error

	// 告警软屏蔽与恢复接口 (identifier 支持告警唯一实例 ID 或指纹)
	DismissAlert(ctx context.Context, identifier string, dismissedBy string, dismissedAt time.Time) error
	RestoreAlert(ctx context.Context, identifier string) error
	BatchDismissAlerts(ctx context.Context, identifiers []string, dismissedBy string, dismissedAt time.Time) error
	BatchRestoreAlerts(ctx context.Context, identifiers []string) error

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
			id, title, severity, primary_uri, affected_uris, rule_id, group_key, status, window_start, window_end, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		ON CONFLICT (id) DO UPDATE SET
			title = EXCLUDED.title,
			severity = EXCLUDED.severity,
			primary_uri = EXCLUDED.primary_uri,
			affected_uris = EXCLUDED.affected_uris,
			rule_id = EXCLUDED.rule_id,
			group_key = EXCLUDED.group_key,
			status = EXCLUDED.status,
			window_start = EXCLUDED.window_start,
			window_end = EXCLUDED.window_end,
			updated_at = EXCLUDED.updated_at
	`

	upsertAlertSQL := `
		INSERT INTO incident_alerts (
			incident_id, alert_id, fingerprint, provider_id, provider_name, entity_uri, entity_type, source, name, severity,
			count, flap_count, labels, description, started_at, last_seen_at, dismissed_at, dismissed_by
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18)
		ON CONFLICT (incident_id, fingerprint) DO UPDATE SET
			alert_id = COALESCE(EXCLUDED.alert_id, incident_alerts.alert_id),
			provider_id = EXCLUDED.provider_id,
			provider_name = EXCLUDED.provider_name,
			severity = EXCLUDED.severity,
			count = EXCLUDED.count,
			flap_count = EXCLUDED.flap_count,
			labels = EXCLUDED.labels,
			description = EXCLUDED.description,
			last_seen_at = EXCLUDED.last_seen_at,
			dismissed_at = COALESCE(EXCLUDED.dismissed_at, incident_alerts.dismissed_at),
			dismissed_by = COALESCE(EXCLUDED.dismissed_by, incident_alerts.dismissed_by)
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
			inc.RuleID,
			inc.GroupKey,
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
			alertID := a.ID
			if alertID == "" {
				alertID = a.Fingerprint
			}
			labelsJSON, _ := json.Marshal(a.Labels)
			_, err := tx.Exec(ctx, upsertAlertSQL,
				inc.ID,
				alertID,
				a.Fingerprint,
				a.ProviderID,
				a.ProviderName,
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
				a.DismissedAt,
				a.DismissedBy,
			)
			if err != nil {
				return fmt.Errorf("upsert incident alert %s: %w", a.Fingerprint, err)
			}
		}
	}

	return tx.Commit(ctx)
}

// SaveAlertsBatch 批量持久化已归一化告警（支持 incident_id 为 NULL 的独立告警以及已聚合告警）。
func (r *PGAlertRepository) SaveAlertsBatch(ctx context.Context, alerts []*alert.NormalizedAlert) error {
	if len(alerts) == 0 {
		return nil
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx for save alerts: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	upsertWithIncidentSQL := `
		INSERT INTO incident_alerts (
			incident_id, alert_id, fingerprint, provider_id, provider_name, entity_uri, entity_type, source, name, severity,
			count, flap_count, labels, description, started_at, last_seen_at, dismissed_at, dismissed_by
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18)
		ON CONFLICT (incident_id, fingerprint) DO UPDATE SET
			alert_id = COALESCE(EXCLUDED.alert_id, incident_alerts.alert_id),
			provider_id = EXCLUDED.provider_id,
			provider_name = EXCLUDED.provider_name,
			severity = EXCLUDED.severity,
			count = EXCLUDED.count,
			flap_count = EXCLUDED.flap_count,
			labels = EXCLUDED.labels,
			description = EXCLUDED.description,
			last_seen_at = EXCLUDED.last_seen_at,
			dismissed_at = COALESCE(EXCLUDED.dismissed_at, incident_alerts.dismissed_at),
			dismissed_by = COALESCE(EXCLUDED.dismissed_by, incident_alerts.dismissed_by)
	`

	upsertNullIncidentSQL := `
		INSERT INTO incident_alerts (
			incident_id, alert_id, fingerprint, provider_id, provider_name, entity_uri, entity_type, source, name, severity,
			count, flap_count, labels, description, started_at, last_seen_at, dismissed_at, dismissed_by
		) VALUES (NULL, $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)
		ON CONFLICT (fingerprint) WHERE incident_id IS NULL DO UPDATE SET
			alert_id = COALESCE(EXCLUDED.alert_id, incident_alerts.alert_id),
			provider_id = EXCLUDED.provider_id,
			provider_name = EXCLUDED.provider_name,
			severity = EXCLUDED.severity,
			count = EXCLUDED.count,
			flap_count = EXCLUDED.flap_count,
			labels = EXCLUDED.labels,
			description = EXCLUDED.description,
			last_seen_at = EXCLUDED.last_seen_at,
			dismissed_at = COALESCE(EXCLUDED.dismissed_at, incident_alerts.dismissed_at),
			dismissed_by = COALESCE(EXCLUDED.dismissed_by, incident_alerts.dismissed_by)
	`

	deleteNullSQL := `DELETE FROM incident_alerts WHERE fingerprint = $1 AND incident_id IS NULL`

	for _, a := range alerts {
		if a == nil {
			continue
		}
		alertID := a.ID
		if alertID == "" {
			alertID = a.Fingerprint
		}
		labelsJSON, _ := json.Marshal(a.Labels)

		if a.IncidentID != "" {
			_, err := tx.Exec(ctx, upsertWithIncidentSQL,
				a.IncidentID,
				alertID,
				a.Fingerprint,
				a.ProviderID,
				a.ProviderName,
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
				a.DismissedAt,
				a.DismissedBy,
			)
			if err != nil {
				return fmt.Errorf("upsert incident alert %s: %w", alertID, err)
			}
			// 清除该指纹之前未聚类(incident_id IS NULL)的记录，避免冗余
			_, _ = tx.Exec(ctx, deleteNullSQL, a.Fingerprint)
		} else {
			_, err := tx.Exec(ctx, upsertNullIncidentSQL,
				alertID,
				a.Fingerprint,
				a.ProviderID,
				a.ProviderName,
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
				a.DismissedAt,
				a.DismissedBy,
			)
			if err != nil {
				return fmt.Errorf("upsert unclustered alert %s: %w", alertID, err)
			}
		}
	}

	return tx.Commit(ctx)
}

// ListAlertsPaged 从数据库分页与多维检索查询告警流（优先读取 DB）。
func (r *PGAlertRepository) ListAlertsPaged(ctx context.Context, query alert.AlertQueryParams) (*alert.AlertPageResult, error) {
	page := query.Page
	if page <= 0 {
		page = 1
	}
	pageSize := query.PageSize
	if pageSize <= 0 {
		pageSize = 50
	}

	// 1. 全局活跃数与屏蔽数统计
	var activeTotal, dismissedTotal int
	statsQuery := `
		SELECT 
			COALESCE(COUNT(*) FILTER (WHERE dismissed_at IS NULL), 0),
			COALESCE(COUNT(*) FILTER (WHERE dismissed_at IS NOT NULL), 0)
		FROM incident_alerts
	`
	if err := r.pool.QueryRow(ctx, statsQuery).Scan(&activeTotal, &dismissedTotal); err != nil {
		slog.Warn("query alert stats failed", "error", err)
	}

	// 2. 动态拼装过滤条件
	conditions := []string{"1=1"}
	var args []any
	argIdx := 1

	dismissedFilter := strings.ToLower(strings.TrimSpace(query.Dismissed))
	if query.DismissedOnly {
		dismissedFilter = "only"
	} else if query.IncludeDismissed && dismissedFilter == "" {
		dismissedFilter = "all"
	}
	if dismissedFilter == "" {
		dismissedFilter = "false"
	}

	switch dismissedFilter {
	case "only", "true":
		conditions = append(conditions, "ia.dismissed_at IS NOT NULL")
	case "all":
		// 不加软屏蔽过滤
	default:
		conditions = append(conditions, "ia.dismissed_at IS NULL")
	}

	if query.FlappingOnly {
		conditions = append(conditions, "ia.flap_count > 0")
	}

	if query.Severity != "" {
		conditions = append(conditions, fmt.Sprintf("LOWER(ia.severity) = LOWER($%d)", argIdx))
		args = append(args, string(query.Severity))
		argIdx++
	}

	if query.ProviderID != "" {
		conditions = append(conditions, fmt.Sprintf("(LOWER(ia.provider_id) = LOWER($%d) OR LOWER(ia.provider_name) LIKE '%%' || LOWER($%d) || '%%')", argIdx, argIdx))
		args = append(args, query.ProviderID)
		argIdx++
	}

	if query.Keyword != "" {
		kw := "%" + strings.ToLower(strings.TrimSpace(query.Keyword)) + "%"
		conditions = append(conditions, fmt.Sprintf(
			"(LOWER(ia.name) LIKE $%d OR LOWER(ia.entity_uri) LIKE $%d OR LOWER(ia.fingerprint) LIKE $%d OR LOWER(COALESCE(ia.description, '')) LIKE $%d)",
			argIdx, argIdx, argIdx, argIdx,
		))
		args = append(args, kw)
		argIdx++
	}

	if query.StartTime != nil {
		conditions = append(conditions, fmt.Sprintf("ia.last_seen_at >= $%d", argIdx))
		args = append(args, *query.StartTime)
		argIdx++
	}

	if query.EndTime != nil {
		conditions = append(conditions, fmt.Sprintf("ia.last_seen_at <= $%d", argIdx))
		args = append(args, *query.EndTime)
		argIdx++
	}

	whereClause := strings.Join(conditions, " AND ")

	// 3. 统计当前条件下的总数
	countSQL := fmt.Sprintf("SELECT COUNT(*) FROM incident_alerts ia WHERE %s", whereClause)
	var total int
	if err := r.pool.QueryRow(ctx, countSQL, args...).Scan(&total); err != nil {
		return nil, fmt.Errorf("count alerts in pg: %w", err)
	}

	// 4. 分页数据查询（LEFT JOIN incidents 获取事件标题）
	offset := (page - 1) * pageSize
	dataSQL := fmt.Sprintf(`
		SELECT 
			COALESCE(ia.alert_id, ia.fingerprint, ''),
			ia.fingerprint,
			COALESCE(ia.provider_id, ''),
			COALESCE(ia.provider_name, ''),
			COALESCE(ia.entity_uri, ''),
			COALESCE(ia.entity_type, 'Device'),
			COALESCE(ia.source, ''),
			COALESCE(ia.name, ''),
			COALESCE(ia.severity, 'warning'),
			COALESCE(ia.count, 1),
			COALESCE(ia.flap_count, 0),
			COALESCE(ia.labels, '{}'::jsonb),
			COALESCE(ia.description, ''),
			ia.started_at,
			ia.last_seen_at,
			ia.dismissed_at,
			COALESCE(ia.dismissed_by, ''),
			COALESCE(ia.incident_id, ''),
			COALESCE(inc.title, '')
		FROM incident_alerts ia
		LEFT JOIN incidents inc ON ia.incident_id = inc.id
		WHERE %s
		ORDER BY ia.last_seen_at DESC, ia.id DESC
		LIMIT $%d OFFSET $%d
	`, whereClause, argIdx, argIdx+1)

	args = append(args, pageSize, offset)

	rows, err := r.pool.Query(ctx, dataSQL, args...)
	if err != nil {
		return nil, fmt.Errorf("query alerts in pg: %w", err)
	}
	defer rows.Close()

	var items []*alert.NormalizedAlert
	for rows.Next() {
		var a alert.NormalizedAlert
		var labelsJSON []byte
		var sevStr string
		var incID, incTitle string

		if err := rows.Scan(
			&a.ID,
			&a.Fingerprint,
			&a.ProviderID,
			&a.ProviderName,
			&a.EntityURI,
			&a.EntityType,
			&a.Source,
			&a.Name,
			&sevStr,
			&a.Count,
			&a.FlapCount,
			&labelsJSON,
			&a.Description,
			&a.StartedAt,
			&a.LastSeenAt,
			&a.DismissedAt,
			&a.DismissedBy,
			&incID,
			&incTitle,
		); err != nil {
			return nil, fmt.Errorf("scan alert row in pg: %w", err)
		}

		a.Severity = alert.Severity(sevStr)
		a.IncidentID = incID
		a.IncidentTitle = incTitle
		if len(labelsJSON) > 0 {
			_ = json.Unmarshal(labelsJSON, &a.Labels)
		}
		if a.Labels == nil {
			a.Labels = make(map[string]string)
		}

		items = append(items, &a)
	}

	if items == nil {
		items = []*alert.NormalizedAlert{}
	}

	return &alert.AlertPageResult{
		Items:          items,
		Total:          total,
		ActiveTotal:    activeTotal,
		DismissedTotal: dismissedTotal,
		Page:           page,
		PageSize:       pageSize,
	}, nil
}

// GetIncident 根据 ID 查询单个 Incident 及其收敛告警列表。
func (r *PGAlertRepository) GetIncident(ctx context.Context, id string) (*alert.Incident, error) {
	incidentSQL := `
		SELECT id, title, severity, primary_uri, affected_uris, COALESCE(rule_id, ''), COALESCE(group_key, ''), status, window_start, window_end, created_at, updated_at,
		       COALESCE((SELECT COUNT(*) FROM rca_reports r WHERE r.incident_id = incidents.id), 0) AS rca_report_count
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
		&inc.RuleID,
		&inc.GroupKey,
		&st,
		&inc.WindowStart,
		&inc.WindowEnd,
		&inc.CreatedAt,
		&inc.UpdatedAt,
		&inc.RCAReportCount,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, alert.ErrIncidentNotFound
		}
		return nil, fmt.Errorf("query incident by id %s: %w", id, err)
	}

	inc.Severity = alert.Severity(sev)
	inc.Status = alert.IncidentStatus(st)
	inc.HasRCAReport = inc.RCAReportCount > 0

	alertsSQL := `
		SELECT alert_id, fingerprint, provider_id, provider_name, entity_uri, entity_type, source, name, severity, count, flap_count, labels, description, started_at, last_seen_at, dismissed_at, dismissed_by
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
		var alertID *string
		var aSev string
		var labelsJSON []byte
		var desc *string
		var provID *string
		var provName *string
		var dismissedBy *string

		if err := rows.Scan(
			&alertID,
			&a.Fingerprint,
			&provID,
			&provName,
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
			&a.DismissedAt,
			&dismissedBy,
		); err != nil {
			return nil, fmt.Errorf("scan incident alert: %w", err)
		}

		if alertID != nil && *alertID != "" {
			a.ID = *alertID
		} else {
			a.ID = a.Fingerprint
		}
		if provID != nil {
			a.ProviderID = *provID
		}
		if provName != nil {
			a.ProviderName = *provName
		}
		a.Severity = alert.Severity(aSev)
		if desc != nil {
			a.Description = *desc
		}
		if dismissedBy != nil {
			a.DismissedBy = *dismissedBy
		}
		if len(labelsJSON) > 0 {
			_ = json.Unmarshal(labelsJSON, &a.Labels)
		}
		inc.Alerts = append(inc.Alerts, &a)
	}

	return &inc, nil
}

// ListIncidentsPaged 分页与多维过滤查询事件列表。
func (r *PGAlertRepository) ListIncidentsPaged(ctx context.Context, query alert.IncidentQueryParams) (*alert.IncidentPageResult, error) {
	page := query.Page
	if page <= 0 {
		page = 1
	}
	pageSize := query.PageSize
	if pageSize <= 0 {
		pageSize = 50
	}
	offset := (page - 1) * pageSize

	var whereClauses []string
	var args []any
	argIdx := 1

	if query.Status != "" {
		whereClauses = append(whereClauses, fmt.Sprintf("status = $%d", argIdx))
		args = append(args, string(query.Status))
		argIdx++
	}
	if query.Severity != "" {
		whereClauses = append(whereClauses, fmt.Sprintf("severity = $%d", argIdx))
		args = append(args, string(query.Severity))
		argIdx++
	}
	if query.PrimaryURI != "" {
		whereClauses = append(whereClauses, fmt.Sprintf("primary_uri = $%d", argIdx))
		args = append(args, query.PrimaryURI)
		argIdx++
	}
	if query.Keyword != "" {
		kwPattern := "%" + strings.TrimSpace(query.Keyword) + "%"
		whereClauses = append(whereClauses, fmt.Sprintf("(title ILIKE $%d OR primary_uri ILIKE $%d OR id ILIKE $%d)", argIdx, argIdx, argIdx))
		args = append(args, kwPattern)
		argIdx++
	}
	if query.StartTime != nil {
		whereClauses = append(whereClauses, fmt.Sprintf("created_at >= $%d", argIdx))
		args = append(args, *query.StartTime)
		argIdx++
	}
	if query.EndTime != nil {
		whereClauses = append(whereClauses, fmt.Sprintf("created_at <= $%d", argIdx))
		args = append(args, *query.EndTime)
		argIdx++
	}
	if query.HasRCA != nil {
		if *query.HasRCA {
			whereClauses = append(whereClauses, "EXISTS (SELECT 1 FROM rca_reports r WHERE r.incident_id = incidents.id)")
		} else {
			whereClauses = append(whereClauses, "NOT EXISTS (SELECT 1 FROM rca_reports r WHERE r.incident_id = incidents.id)")
		}
	}

	whereSQL := ""
	if len(whereClauses) > 0 {
		whereSQL = "WHERE " + strings.Join(whereClauses, " AND ")
	}

	// 1. 查询总数
	countSQL := fmt.Sprintf("SELECT COUNT(*) FROM incidents %s", whereSQL)
	var total int
	if err := r.pool.QueryRow(ctx, countSQL, args...).Scan(&total); err != nil {
		return nil, fmt.Errorf("count incidents: %w", err)
	}

	// 2. 查询当前页记录
	querySQL := fmt.Sprintf(`
		SELECT id, title, severity, primary_uri, affected_uris, COALESCE(rule_id, ''), COALESCE(group_key, ''), status, window_start, window_end, created_at, updated_at,
		       COALESCE((SELECT COUNT(*) FROM rca_reports r WHERE r.incident_id = incidents.id), 0) AS rca_report_count
		FROM incidents
		%s
		ORDER BY 
			CASE WHEN status = 'resolved' THEN 1 ELSE 0 END ASC,
			CASE severity 
				WHEN 'critical' THEN 1
				WHEN 'major'    THEN 2
				WHEN 'minor'    THEN 3
				WHEN 'warning'  THEN 4
				WHEN 'info'     THEN 5
				ELSE 6
			END ASC,
			updated_at DESC
		LIMIT $%d OFFSET $%d
	`, whereSQL, argIdx, argIdx+1)

	queryArgs := append(args, pageSize, offset)
	rows, err := r.pool.Query(ctx, querySQL, queryArgs...)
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
			&inc.RuleID,
			&inc.GroupKey,
			&st,
			&inc.WindowStart,
			&inc.WindowEnd,
			&inc.CreatedAt,
			&inc.UpdatedAt,
			&inc.RCAReportCount,
		); err != nil {
			return nil, fmt.Errorf("scan incident: %w", err)
		}

		inc.Severity = alert.Severity(sev)
		inc.Status = alert.IncidentStatus(st)
		inc.HasRCAReport = inc.RCAReportCount > 0
		inc.Alerts = make([]*alert.NormalizedAlert, 0)

		incidents = append(incidents, &inc)
		incidentIDs = append(incidentIDs, inc.ID)
	}

	// 批量查询所有匹配事件关联的 alerts
	if len(incidentIDs) > 0 {
		alertsSQL := `
			SELECT incident_id, alert_id, fingerprint, provider_id, provider_name, entity_uri, entity_type, source, name, severity, count, flap_count, labels, description, started_at, last_seen_at, dismissed_at, dismissed_by
			FROM incident_alerts
			WHERE incident_id = ANY($1)
			ORDER BY last_seen_at DESC
		`
		aRows, err := r.pool.Query(ctx, alertsSQL, incidentIDs)
		if err != nil {
			slog.Warn("query incident alerts failed", "error", err)
		} else {
			defer aRows.Close()
			alertMap := make(map[string][]*alert.NormalizedAlert)

			for aRows.Next() {
				var incID string
				var alertID *string
				var a alert.NormalizedAlert
				var aSev string
				var labelsJSON []byte
				var desc *string
				var provID *string
				var provName *string
				var dismissedBy *string

				if err := aRows.Scan(
					&incID,
					&alertID,
					&a.Fingerprint,
					&provID,
					&provName,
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
					&a.DismissedAt,
					&dismissedBy,
				); err == nil {
					if alertID != nil && *alertID != "" {
						a.ID = *alertID
					} else {
						a.ID = a.Fingerprint
					}
					if provID != nil {
						a.ProviderID = *provID
					}
					if provName != nil {
						a.ProviderName = *provName
					}
					a.Severity = alert.Severity(aSev)
					if desc != nil {
						a.Description = *desc
					}
					if dismissedBy != nil {
						a.DismissedBy = *dismissedBy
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

	if incidents == nil {
		incidents = []*alert.Incident{}
	}

	return &alert.IncidentPageResult{
		Items:    incidents,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	}, nil
}

// ListIncidents 查询事件列表。
func (r *PGAlertRepository) ListIncidents(ctx context.Context, limit int, status string) ([]*alert.Incident, error) {
	res, err := r.ListIncidentsPaged(ctx, alert.IncidentQueryParams{
		Page:     1,
		PageSize: limit,
		Status:   alert.IncidentStatus(status),
	})
	if err != nil {
		return nil, err
	}
	return res.Items, nil
}

// GetIncidentStats 查询未关闭事件的宏观统计与告警收敛降噪比。
func (r *PGAlertRepository) GetIncidentStats(ctx context.Context) (*alert.IncidentStats, error) {
	stats := &alert.IncidentStats{}

	// 1. 统计未解决 Incidents 的总体及级别分布
	statusSQL := `
		SELECT severity, COUNT(*)
		FROM incidents
		WHERE status != 'resolved'
		GROUP BY severity
	`
	rows, err := r.pool.Query(ctx, statusSQL)
	if err != nil {
		return nil, fmt.Errorf("query incident stats: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var sev string
		var cnt int
		if err := rows.Scan(&sev, &cnt); err != nil {
			return nil, fmt.Errorf("scan incident stats: %w", err)
		}
		stats.TotalOpen += cnt
		switch alert.Severity(sev) {
		case alert.SeverityCritical:
			stats.CriticalCount += cnt
		case alert.SeverityMajor:
			stats.MajorCount += cnt
		case alert.SeverityWarning:
			stats.WarningCount += cnt
		case alert.SeverityInfo:
			stats.InfoCount += cnt
		}
	}

	// 2. 统计未解决 Incidents 关联的告警条数
	rawAlertsSQL := `
		SELECT COALESCE(SUM(count), 0)
		FROM incident_alerts ia
		JOIN incidents i ON ia.incident_id = i.id
		WHERE i.status != 'resolved'
	`
	var totalAlerts int
	if err := r.pool.QueryRow(ctx, rawAlertsSQL).Scan(&totalAlerts); err != nil {
		stats.TotalRawAlerts = stats.TotalOpen
	} else {
		stats.TotalRawAlerts = totalAlerts
	}

	// 3. 计算收敛降噪率
	if stats.TotalRawAlerts > 0 && stats.TotalRawAlerts > stats.TotalOpen {
		stats.NoiseReductionRate = float64(stats.TotalRawAlerts-stats.TotalOpen) / float64(stats.TotalRawAlerts) * 100.0
	} else if stats.TotalOpen == 0 {
		stats.NoiseReductionRate = 100.0
	} else {
		stats.NoiseReductionRate = 0.0
	}

	return stats, nil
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

// DeleteIncident 物理删除事件（PG 级联删除关联的 incident_alerts, rca_reports）。
func (r *PGAlertRepository) DeleteIncident(ctx context.Context, id string) error {
	deleteSQL := `DELETE FROM incidents WHERE id = $1`
	cmdTag, err := r.pool.Exec(ctx, deleteSQL, id)
	if err != nil {
		return fmt.Errorf("delete incident in pg: %w", err)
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
		SELECT id, name, enabled, provider_ids, sources, alert_names, severities, entity_pattern, label_match, action, description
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
			&rule.ProviderIDs,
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
			id, name, enabled, provider_ids, sources, alert_names, severities, entity_pattern, label_match, action, description, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, NOW())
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
			rule.ProviderIDs,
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
		SELECT id, name, enabled, provider_ids, alert_names, COALESCE(incident_prefix, ''), group_by, window_minutes, description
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
			&rule.ProviderIDs,
			&rule.AlertNames,
			&rule.IncidentPrefix,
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
			id, name, enabled, provider_ids, alert_names, incident_prefix, group_by, window_minutes, description, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, NOW())
	`
	for _, rule := range rules {
		_, err := tx.Exec(ctx, insertSQL,
			rule.ID,
			rule.Name,
			rule.Enabled,
			rule.ProviderIDs,
			rule.AlertNames,
			rule.IncidentPrefix,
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
// 独立专表操作: alert_dedup_rules (数据源专属去重策略)
// ---------------------------------------------------------------------------

func (r *PGAlertRepository) ListProviderDedupRules(ctx context.Context) ([]*alert.ProviderDedupRule, error) {
	querySQL := `
		SELECT id, provider_id, enabled, dedup_window_minutes, fingerprint_fields, ignored_labels, description
		FROM alert_dedup_rules
		ORDER BY created_at ASC
	`
	rows, err := r.pool.Query(ctx, querySQL)
	if err != nil {
		return nil, fmt.Errorf("list provider dedup rules: %w", err)
	}
	defer rows.Close()

	var rules []*alert.ProviderDedupRule
	for rows.Next() {
		var rule alert.ProviderDedupRule
		if err := rows.Scan(
			&rule.ID,
			&rule.ProviderID,
			&rule.Enabled,
			&rule.DedupWindowMinutes,
			&rule.FingerprintFields,
			&rule.IgnoredLabels,
			&rule.Description,
		); err != nil {
			return nil, fmt.Errorf("scan provider dedup rule: %w", err)
		}
		rules = append(rules, &rule)
	}
	return rules, nil
}

func (r *PGAlertRepository) SaveProviderDedupRulesBatch(ctx context.Context, rules []alert.ProviderDedupRule) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx for save provider dedup rules: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	if _, err := tx.Exec(ctx, `TRUNCATE TABLE alert_dedup_rules`); err != nil {
		return fmt.Errorf("truncate alert_dedup_rules: %w", err)
	}

	insertSQL := `
		INSERT INTO alert_dedup_rules (
			id, provider_id, enabled, dedup_window_minutes, fingerprint_fields, ignored_labels, description, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, NOW())
	`
	for _, rule := range rules {
		_, err := tx.Exec(ctx, insertSQL,
			rule.ID,
			rule.ProviderID,
			rule.Enabled,
			rule.DedupWindowMinutes,
			rule.FingerprintFields,
			rule.IgnoredLabels,
			rule.Description,
		)
		if err != nil {
			return fmt.Errorf("insert provider dedup rule %s: %w", rule.ID, err)
		}
	}

	return tx.Commit(ctx)
}

// ---------------------------------------------------------------------------
// ---------------------------------------------------------------------------
// 聚合治理配置: 纯三张专表驱动 (alert_filter_rules, alert_correlation_rules, alert_dedup_rules)
// ---------------------------------------------------------------------------

// GetGovernanceConfig 获取已持久化的告警治理配置（从 3 张独立专表加载）。
func (r *PGAlertRepository) GetGovernanceConfig(ctx context.Context) (*alert.AggregatorConfig, error) {
	cfg := alert.DefaultAggregatorConfig()

	// 1. 从独立专表加载 filter_rules
	if filterRules, err := r.ListFilterRules(ctx); err == nil && len(filterRules) > 0 {
		var derefFilters []alert.FilterRule
		for _, f := range filterRules {
			derefFilters = append(derefFilters, *f)
		}
		cfg.FilterRules = derefFilters
	}

	// 2. 从独立专表加载 correlation_rules
	if corrRules, err := r.ListCorrelationRules(ctx); err == nil && len(corrRules) > 0 {
		var derefCorrs []alert.CorrelationRule
		for _, c := range corrRules {
			derefCorrs = append(derefCorrs, *c)
		}
		cfg.Rules = derefCorrs
	}

	// 3. 从独立专表加载 provider_dedup_rules
	if dedupRules, err := r.ListProviderDedupRules(ctx); err == nil && len(dedupRules) > 0 {
		var derefDedups []alert.ProviderDedupRule
		for _, d := range dedupRules {
			derefDedups = append(derefDedups, *d)
		}
		cfg.ProviderDedupRules = derefDedups
	}

	// 4. 从 system_configs 加载未匹配兜底策略
	var strategyJSON []byte
	err := r.pool.QueryRow(ctx,
		`SELECT value FROM system_configs WHERE key = 'alert_unmatched_strategy'`,
	).Scan(&strategyJSON)
	if err == nil && len(strategyJSON) > 0 {
		var strategy alert.UnmatchedAlertStrategy
		if jErr := json.Unmarshal(strategyJSON, &strategy); jErr == nil && strategy != "" {
			cfg.UnmatchedAlertStrategy = strategy
		}
	}

	return &cfg, nil
}

// SaveGovernanceConfig 持久化告警治理配置（规则分别写入 3 张独立专表）。
func (r *PGAlertRepository) SaveGovernanceConfig(ctx context.Context, cfg alert.AggregatorConfig) error {
	// 1. 保存前置过滤规则
	if err := r.SaveFilterRulesBatch(ctx, cfg.FilterRules); err != nil {
		return fmt.Errorf("save filter rules to dedicated table: %w", err)
	}

	// 2. 保存事件关联收敛规则
	if err := r.SaveCorrelationRulesBatch(ctx, cfg.Rules); err != nil {
		return fmt.Errorf("save correlation rules to dedicated table: %w", err)
	}

	// 3. 保存数据源专属去重规则
	if err := r.SaveProviderDedupRulesBatch(ctx, cfg.ProviderDedupRules); err != nil {
		return fmt.Errorf("save provider dedup rules to dedicated table: %w", err)
	}

	// 4. 保存未匹配兜底策略至 system_configs
	strategy := cfg.UnmatchedAlertStrategy
	if strategy == "" {
		strategy = alert.StrategyFallbackIncident
	}
	strategyJSON, _ := json.Marshal(strategy)
	_, _ = r.pool.Exec(ctx,
		`INSERT INTO system_configs (key, value, updated_at)
		 VALUES ('alert_unmatched_strategy', $1, NOW())
		 ON CONFLICT (key) DO UPDATE SET value = $1, updated_at = NOW()`,
		strategyJSON,
	)

	return nil
}

// DismissAlert 软屏蔽某条告警（优先按 alert_id 精准匹配，兼容 fingerprint）。
func (r *PGAlertRepository) DismissAlert(ctx context.Context, identifier string, dismissedBy string, dismissedAt time.Time) error {
	query := `
		UPDATE incident_alerts
		SET dismissed_at = $1, dismissed_by = $2
		WHERE alert_id = $3 OR (alert_id IS NULL AND fingerprint = $3)
	`
	_, err := r.pool.Exec(ctx, query, dismissedAt, dismissedBy, identifier)
	if err != nil {
		return fmt.Errorf("dismiss alert %s in pg: %w", identifier, err)
	}
	return nil
}

// RestoreAlert 恢复已被软屏蔽的告警。
func (r *PGAlertRepository) RestoreAlert(ctx context.Context, identifier string) error {
	query := `
		UPDATE incident_alerts
		SET dismissed_at = NULL, dismissed_by = NULL
		WHERE alert_id = $1 OR (alert_id IS NULL AND fingerprint = $1)
	`
	_, err := r.pool.Exec(ctx, query, identifier)
	if err != nil {
		return fmt.Errorf("restore alert %s in pg: %w", identifier, err)
	}
	return nil
}

// BatchDismissAlerts 批量软屏蔽告警（优先按 alert_id 精准匹配，兼容 fingerprint）。
func (r *PGAlertRepository) BatchDismissAlerts(ctx context.Context, identifiers []string, dismissedBy string, dismissedAt time.Time) error {
	if len(identifiers) == 0 {
		return nil
	}
	query := `
		UPDATE incident_alerts
		SET dismissed_at = $1, dismissed_by = $2
		WHERE alert_id = ANY($3) OR (alert_id IS NULL AND fingerprint = ANY($3))
	`
	_, err := r.pool.Exec(ctx, query, dismissedAt, dismissedBy, identifiers)
	if err != nil {
		return fmt.Errorf("batch dismiss alerts in pg: %w", err)
	}
	return nil
}

// BatchRestoreAlerts 批量恢复已被软屏蔽的告警。
func (r *PGAlertRepository) BatchRestoreAlerts(ctx context.Context, identifiers []string) error {
	if len(identifiers) == 0 {
		return nil
	}
	query := `
		UPDATE incident_alerts
		SET dismissed_at = NULL, dismissed_by = NULL
		WHERE alert_id = ANY($1) OR (alert_id IS NULL AND fingerprint = ANY($1))
	`
	_, err := r.pool.Exec(ctx, query, identifiers)
	if err != nil {
		return fmt.Errorf("batch restore alerts in pg: %w", err)
	}
	return nil
}

// ---------------------------------------------------------------------------
// 内存 Fallback 实现: MemAlertRepository
// ---------------------------------------------------------------------------

type MemAlertRepository struct {
	mu                 sync.RWMutex
	incidents          map[string]*alert.Incident
	alerts             map[string]*alert.NormalizedAlert
	config             *alert.AggregatorConfig
	filterRules        []alert.FilterRule
	correlationRules   []alert.CorrelationRule
	providerDedupRules []alert.ProviderDedupRule
}

// NewMemAlertRepository 创建内存 Fallback Repository。
func NewMemAlertRepository() *MemAlertRepository {
	return &MemAlertRepository{
		incidents: make(map[string]*alert.Incident),
		alerts:    make(map[string]*alert.NormalizedAlert),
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
			for _, a := range inc.Alerts {
				if a != nil {
					cp := *a
					cp.IncidentID = inc.ID
					cp.IncidentTitle = inc.Title
					m.alerts[a.Fingerprint] = &cp
				}
			}
		}
	}
	return nil
}

// SaveAlertsBatch 保存已归一化告警到内存
func (m *MemAlertRepository) SaveAlertsBatch(ctx context.Context, alerts []*alert.NormalizedAlert) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range alerts {
		if a != nil {
			cp := *a
			m.alerts[a.Fingerprint] = &cp
		}
	}
	return nil
}

// ListAlertsPaged 内存分页与多维检索查询告警流
func (m *MemAlertRepository) ListAlertsPaged(ctx context.Context, query alert.AlertQueryParams) (*alert.AlertPageResult, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	page := query.Page
	if page <= 0 {
		page = 1
	}
	pageSize := query.PageSize
	if pageSize <= 0 {
		pageSize = 50
	}

	var activeTotal, dismissedTotal int
	for _, alt := range m.alerts {
		if alt.DismissedAt != nil {
			dismissedTotal++
		} else {
			activeTotal++
		}
	}

	kw := strings.ToLower(strings.TrimSpace(query.Keyword))
	sev := strings.ToLower(strings.TrimSpace(string(query.Severity)))
	pid := strings.ToLower(strings.TrimSpace(query.ProviderID))

	dismissedFilter := strings.ToLower(strings.TrimSpace(query.Dismissed))
	if query.DismissedOnly {
		dismissedFilter = "only"
	} else if query.IncludeDismissed && dismissedFilter == "" {
		dismissedFilter = "all"
	}
	if dismissedFilter == "" {
		dismissedFilter = "false"
	}

	var filtered []*alert.NormalizedAlert
	for _, alt := range m.alerts {
		switch dismissedFilter {
		case "only", "true":
			if alt.DismissedAt == nil {
				continue
			}
		case "all":
		default:
			if alt.DismissedAt != nil {
				continue
			}
		}

		if query.FlappingOnly && alt.FlapCount <= 0 {
			continue
		}
		if sev != "" && strings.ToLower(string(alt.Severity)) != sev {
			continue
		}
		if pid != "" && !strings.Contains(strings.ToLower(alt.ProviderID), pid) && !strings.Contains(strings.ToLower(alt.ProviderName), pid) {
			continue
		}
		if kw != "" {
			nameMatch := strings.Contains(strings.ToLower(alt.Name), kw)
			uriMatch := strings.Contains(strings.ToLower(alt.EntityURI), kw)
			fpMatch := strings.Contains(strings.ToLower(alt.Fingerprint), kw)
			descMatch := strings.Contains(strings.ToLower(alt.Description), kw)
			if !nameMatch && !uriMatch && !fpMatch && !descMatch {
				continue
			}
		}
		if query.StartTime != nil && alt.LastSeenAt.Before(*query.StartTime) {
			continue
		}
		if query.EndTime != nil && alt.LastSeenAt.After(*query.EndTime) {
			continue
		}

		cp := *alt
		filtered = append(filtered, &cp)
	}

	sort.Slice(filtered, func(i, j int) bool {
		return filtered[i].LastSeenAt.After(filtered[j].LastSeenAt)
	})

	total := len(filtered)
	start := (page - 1) * pageSize
	if start > total {
		start = total
	}
	end := start + pageSize
	if end > total {
		end = total
	}

	items := filtered[start:end]
	if items == nil {
		items = []*alert.NormalizedAlert{}
	}

	return &alert.AlertPageResult{
		Items:          items,
		Total:          total,
		ActiveTotal:    activeTotal,
		DismissedTotal: dismissedTotal,
		Page:           page,
		PageSize:       pageSize,
	}, nil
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

func (m *MemAlertRepository) ListIncidentsPaged(ctx context.Context, query alert.IncidentQueryParams) (*alert.IncidentPageResult, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	page := query.Page
	if page <= 0 {
		page = 1
	}
	pageSize := query.PageSize
	if pageSize <= 0 {
		pageSize = 50
	}

	severityWeight := func(s alert.Severity) int {
		switch s {
		case alert.SeverityCritical:
			return 1
		case alert.SeverityMajor:
			return 2
		case alert.SeverityMinor:
			return 3
		case alert.SeverityWarning:
			return 4
		case alert.SeverityInfo:
			return 5
		default:
			return 6
		}
	}

	kw := strings.ToLower(strings.TrimSpace(query.Keyword))

	var filtered []*alert.Incident
	for _, inc := range m.incidents {
		if query.Status != "" && inc.Status != query.Status {
			continue
		}
		if query.Severity != "" && inc.Severity != query.Severity {
			continue
		}
		if query.PrimaryURI != "" && inc.PrimaryURI != query.PrimaryURI {
			continue
		}
		if query.StartTime != nil && inc.CreatedAt.Before(*query.StartTime) {
			continue
		}
		if query.EndTime != nil && inc.CreatedAt.After(*query.EndTime) {
			continue
		}
		if query.HasRCA != nil {
			if *query.HasRCA && !inc.HasRCAReport {
				continue
			}
			if !*query.HasRCA && inc.HasRCAReport {
				continue
			}
		}
		if kw != "" {
			matchTitle := strings.Contains(strings.ToLower(inc.Title), kw)
			matchURI := strings.Contains(strings.ToLower(inc.PrimaryURI), kw)
			matchID := strings.Contains(strings.ToLower(inc.ID), kw)
			matchAffected := false
			for _, uri := range inc.AffectedURIs {
				if strings.Contains(strings.ToLower(uri), kw) {
					matchAffected = true
					break
				}
			}
			if !matchTitle && !matchURI && !matchID && !matchAffected {
				continue
			}
		}
		filtered = append(filtered, inc)
	}

	sort.Slice(filtered, func(i, j int) bool {
		iResolved := filtered[i].Status == alert.IncidentStatusResolved
		jResolved := filtered[j].Status == alert.IncidentStatusResolved
		if iResolved != jResolved {
			return !iResolved // 未解决的排在前面
		}
		if filtered[i].Severity != filtered[j].Severity {
			return severityWeight(filtered[i].Severity) < severityWeight(filtered[j].Severity)
		}
		return filtered[i].UpdatedAt.After(filtered[j].UpdatedAt)
	})

	total := len(filtered)
	start := (page - 1) * pageSize
	if start > total {
		start = total
	}
	end := start + pageSize
	if end > total {
		end = total
	}

	items := filtered[start:end]
	if items == nil {
		items = []*alert.Incident{}
	}

	return &alert.IncidentPageResult{
		Items:    items,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	}, nil
}

func (m *MemAlertRepository) ListIncidents(ctx context.Context, limit int, status string) ([]*alert.Incident, error) {
	res, err := m.ListIncidentsPaged(ctx, alert.IncidentQueryParams{
		Page:     1,
		PageSize: limit,
		Status:   alert.IncidentStatus(status),
	})
	if err != nil {
		return nil, err
	}
	return res.Items, nil
}

func (m *MemAlertRepository) GetIncidentStats(_ context.Context) (*alert.IncidentStats, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	stats := &alert.IncidentStats{}
	for _, inc := range m.incidents {
		if inc.Status == alert.IncidentStatusResolved {
			continue
		}
		stats.TotalOpen++
		switch inc.Severity {
		case alert.SeverityCritical:
			stats.CriticalCount++
		case alert.SeverityMajor:
			stats.MajorCount++
		case alert.SeverityWarning:
			stats.WarningCount++
		case alert.SeverityInfo:
			stats.InfoCount++
		}

		if len(inc.Alerts) > 0 {
			for _, a := range inc.Alerts {
				if a != nil && a.Count > 0 {
					stats.TotalRawAlerts += a.Count
				} else {
					stats.TotalRawAlerts++
				}
			}
		} else {
			stats.TotalRawAlerts++
		}
	}

	if stats.TotalRawAlerts > 0 && stats.TotalRawAlerts > stats.TotalOpen {
		stats.NoiseReductionRate = float64(stats.TotalRawAlerts-stats.TotalOpen) / float64(stats.TotalRawAlerts) * 100.0
	} else if stats.TotalOpen == 0 {
		stats.NoiseReductionRate = 100.0
	} else {
		stats.NoiseReductionRate = 0.0
	}

	return stats, nil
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

func (m *MemAlertRepository) DeleteIncident(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.incidents[id]; !ok {
		return alert.ErrIncidentNotFound
	}
	delete(m.incidents, id)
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

func (m *MemAlertRepository) ListProviderDedupRules(_ context.Context) ([]*alert.ProviderDedupRule, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var res []*alert.ProviderDedupRule
	for i := range m.providerDedupRules {
		res = append(res, &m.providerDedupRules[i])
	}
	return res, nil
}

func (m *MemAlertRepository) SaveProviderDedupRulesBatch(_ context.Context, rules []alert.ProviderDedupRule) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.providerDedupRules = rules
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
	if len(m.providerDedupRules) > 0 {
		cp.ProviderDedupRules = m.providerDedupRules
	}
	return &cp, nil
}

func (m *MemAlertRepository) SaveGovernanceConfig(ctx context.Context, cfg alert.AggregatorConfig) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.config = &cfg
	return nil
}

func (m *MemAlertRepository) DismissAlert(_ context.Context, identifier string, dismissedBy string, dismissedAt time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, inc := range m.incidents {
		for _, a := range inc.Alerts {
			if (a.ID != "" && a.ID == identifier) || a.Fingerprint == identifier {
				a.DismissedAt = &dismissedAt
				a.DismissedBy = dismissedBy
			}
		}
	}
	for _, a := range m.alerts {
		if (a.ID != "" && a.ID == identifier) || a.Fingerprint == identifier {
			a.DismissedAt = &dismissedAt
			a.DismissedBy = dismissedBy
		}
	}
	return nil
}

func (m *MemAlertRepository) RestoreAlert(_ context.Context, identifier string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, inc := range m.incidents {
		for _, a := range inc.Alerts {
			if (a.ID != "" && a.ID == identifier) || a.Fingerprint == identifier {
				a.DismissedAt = nil
				a.DismissedBy = ""
			}
		}
	}
	for _, a := range m.alerts {
		if (a.ID != "" && a.ID == identifier) || a.Fingerprint == identifier {
			a.DismissedAt = nil
			a.DismissedBy = ""
		}
	}
	return nil
}

func (m *MemAlertRepository) BatchDismissAlerts(_ context.Context, identifiers []string, dismissedBy string, dismissedAt time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	idSet := make(map[string]struct{}, len(identifiers))
	for _, id := range identifiers {
		idSet[id] = struct{}{}
	}
	for _, inc := range m.incidents {
		for _, a := range inc.Alerts {
			if _, ok1 := idSet[a.ID]; ok1 || (a.Fingerprint != "" && func() bool { _, ok := idSet[a.Fingerprint]; return ok }()) {
				a.DismissedAt = &dismissedAt
				a.DismissedBy = dismissedBy
			}
		}
	}
	for _, a := range m.alerts {
		if _, ok1 := idSet[a.ID]; ok1 || (a.Fingerprint != "" && func() bool { _, ok := idSet[a.Fingerprint]; return ok }()) {
			a.DismissedAt = &dismissedAt
			a.DismissedBy = dismissedBy
		}
	}
	return nil
}

func (m *MemAlertRepository) BatchRestoreAlerts(_ context.Context, identifiers []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	idSet := make(map[string]struct{}, len(identifiers))
	for _, id := range identifiers {
		idSet[id] = struct{}{}
	}
	for _, inc := range m.incidents {
		for _, a := range inc.Alerts {
			if _, ok1 := idSet[a.ID]; ok1 || (a.Fingerprint != "" && func() bool { _, ok := idSet[a.Fingerprint]; return ok }()) {
				a.DismissedAt = nil
				a.DismissedBy = ""
			}
		}
	}
	for _, a := range m.alerts {
		if _, ok1 := idSet[a.ID]; ok1 || (a.Fingerprint != "" && func() bool { _, ok := idSet[a.Fingerprint]; return ok }()) {
			a.DismissedAt = nil
			a.DismissedBy = ""
		}
	}
	return nil
}
