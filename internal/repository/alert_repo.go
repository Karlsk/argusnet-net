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
			entity_uri = EXCLUDED.entity_uri,
			entity_type = EXCLUDED.entity_type,
			source = EXCLUDED.source,
			name = EXCLUDED.name,
			severity = EXCLUDED.severity,
			count = EXCLUDED.count,
			flap_count = EXCLUDED.flap_count,
			labels = EXCLUDED.labels,
			description = EXCLUDED.description,
			started_at = EXCLUDED.started_at,
			last_seen_at = EXCLUDED.last_seen_at
	`

	for _, inc := range incidents {
		affectedJSON, err := json.Marshal(inc.AffectedURIs)
		if err != nil {
			affectedJSON = []byte("[]")
		}

		_, err = tx.Exec(ctx, upsertIncidentSQL,
			inc.ID,
			inc.Title,
			string(inc.Severity),
			inc.PrimaryURI,
			affectedJSON,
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
			labelsJSON, err := json.Marshal(a.Labels)
			if err != nil {
				labelsJSON = []byte("{}")
			}

			_, err = tx.Exec(ctx, upsertAlertSQL,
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
				return fmt.Errorf("upsert incident alert %s/%s: %w", inc.ID, a.Fingerprint, err)
			}
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit save incidents tx: %w", err)
	}

	return nil
}

// GetIncident 获取单个事件及其收敛告警明细。
func (r *PGAlertRepository) GetIncident(ctx context.Context, id string) (*alert.Incident, error) {
	querySQL := `
		SELECT id, title, severity, primary_uri, affected_uris, status, window_start, window_end, created_at, updated_at
		FROM incidents
		WHERE id = $1
	`

	var inc alert.Incident
	var severityStr, statusStr string
	var affectedJSON []byte

	err := r.pool.QueryRow(ctx, querySQL, id).Scan(
		&inc.ID,
		&inc.Title,
		&severityStr,
		&inc.PrimaryURI,
		&affectedJSON,
		&statusStr,
		&inc.WindowStart,
		&inc.WindowEnd,
		&inc.CreatedAt,
		&inc.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, alert.ErrIncidentNotFound
		}
		return nil, fmt.Errorf("query incident %s: %w", id, err)
	}

	inc.Severity = alert.Severity(severityStr)
	inc.Status = alert.IncidentStatus(statusStr)
	if len(affectedJSON) > 0 {
		_ = json.Unmarshal(affectedJSON, &inc.AffectedURIs)
	}

	// 查询关联的 incident_alerts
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
		return nil, fmt.Errorf("list incidents query: %w", err)
	}
	defer rows.Close()

	var incidents []*alert.Incident
	var incidentIDs []string

	for rows.Next() {
		var inc alert.Incident
		var sevStr, statusStr string
		var affectedJSON []byte

		if err := rows.Scan(
			&inc.ID,
			&inc.Title,
			&sevStr,
			&inc.PrimaryURI,
			&affectedJSON,
			&statusStr,
			&inc.WindowStart,
			&inc.WindowEnd,
			&inc.CreatedAt,
			&inc.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan incident row: %w", err)
		}

		inc.Severity = alert.Severity(sevStr)
		inc.Status = alert.IncidentStatus(statusStr)
		if len(affectedJSON) > 0 {
			_ = json.Unmarshal(affectedJSON, &inc.AffectedURIs)
		}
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

// GetGovernanceConfig 获取已持久化的告警治理配置。
func (r *PGAlertRepository) GetGovernanceConfig(ctx context.Context) (*alert.AggregatorConfig, error) {
	querySQL := `SELECT value FROM system_configs WHERE key = 'alert_governance_config'`
	var valJSON []byte
	err := r.pool.QueryRow(ctx, querySQL).Scan(&valJSON)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil // 暂无持久化配置
		}
		return nil, fmt.Errorf("get alert governance config: %w", err)
	}

	var cfg alert.AggregatorConfig
	if err := json.Unmarshal(valJSON, &cfg); err != nil {
		return nil, fmt.Errorf("unmarshal alert governance config: %w", err)
	}
	return &cfg, nil
}

// SaveGovernanceConfig 持久化告警治理配置。
func (r *PGAlertRepository) SaveGovernanceConfig(ctx context.Context, cfg alert.AggregatorConfig) error {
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
	mu        sync.RWMutex
	incidents map[string]*alert.Incident
	config    *alert.AggregatorConfig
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

func (m *MemAlertRepository) GetGovernanceConfig(ctx context.Context) (*alert.AggregatorConfig, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config, nil
}

func (m *MemAlertRepository) SaveGovernanceConfig(ctx context.Context, cfg alert.AggregatorConfig) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.config = &cfg
	return nil
}
