package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"gitlab.com/pml/network-digital-twin/internal/provider"
)

var (
	ErrProviderNotFound = errors.New("provider not found")
)

// ProviderRepository 数据源提供商仓储接口
type ProviderRepository interface {
	List(ctx context.Context) ([]provider.DataProvider, error)
	GetByID(ctx context.Context, id string) (*provider.DataProvider, error)
	Create(ctx context.Context, p *provider.DataProvider) error
	Update(ctx context.Context, p *provider.DataProvider) error
	Delete(ctx context.Context, id string) error
	UpdateStatus(ctx context.Context, id string, status string, lastSyncAt *time.Time, lastError string) error
}

// ---------------------------------------------------------------------------
// PostgreSQL 实现
// ---------------------------------------------------------------------------

type pgProviderRepository struct {
	pool *pgxpool.Pool
}

// NewPGProviderRepository 创建 PostgreSQL 版 ProviderRepository
func NewPGProviderRepository(pool *pgxpool.Pool) ProviderRepository {
	return &pgProviderRepository{pool: pool}
}

func (r *pgProviderRepository) List(ctx context.Context) ([]provider.DataProvider, error) {
	query := `
		SELECT id, name, provider_type, category, enabled, config, status, last_sync_at, last_error, description, created_at, updated_at
		FROM data_providers
		ORDER BY created_at ASC
	`
	rows, err := r.pool.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("list providers: %w", err)
	}
	defer rows.Close()

	var list []provider.DataProvider
	for rows.Next() {
		var p provider.DataProvider
		var configBytes []byte
		var lastSyncAt *time.Time
		var lastError, description *string

		if err := rows.Scan(
			&p.ID, &p.Name, &p.ProviderType, &p.Category, &p.Enabled,
			&configBytes, &p.Status, &lastSyncAt, &lastError, &description,
			&p.CreatedAt, &p.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan provider row: %w", err)
		}

		p.Config = json.RawMessage(configBytes)
		p.LastSyncAt = lastSyncAt
		if lastError != nil {
			p.LastError = *lastError
		}
		if description != nil {
			p.Description = *description
		}

		list = append(list, p)
	}
	return list, nil
}

func (r *pgProviderRepository) GetByID(ctx context.Context, id string) (*provider.DataProvider, error) {
	query := `
		SELECT id, name, provider_type, category, enabled, config, status, last_sync_at, last_error, description, created_at, updated_at
		FROM data_providers
		WHERE id = $1
	`
	var p provider.DataProvider
	var configBytes []byte
	var lastSyncAt *time.Time
	var lastError, description *string

	err := r.pool.QueryRow(ctx, query, id).Scan(
		&p.ID, &p.Name, &p.ProviderType, &p.Category, &p.Enabled,
		&configBytes, &p.Status, &lastSyncAt, &lastError, &description,
		&p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		return nil, ErrProviderNotFound
	}

	p.Config = json.RawMessage(configBytes)
	p.LastSyncAt = lastSyncAt
	if lastError != nil {
		p.LastError = *lastError
	}
	if description != nil {
		p.Description = *description
	}
	return &p, nil
}

func (r *pgProviderRepository) Create(ctx context.Context, p *provider.DataProvider) error {
	query := `
		INSERT INTO data_providers (id, name, provider_type, category, enabled, config, status, description, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NOW(), NOW())
	`
	cfgStr := "{}"
	if len(p.Config) > 0 {
		cfgStr = string(p.Config)
	}
	if p.Status == "" {
		p.Status = "IDLE"
	}

	_, err := r.pool.Exec(ctx, query,
		p.ID, p.Name, p.ProviderType, p.Category, p.Enabled, cfgStr, p.Status, p.Description,
	)
	if err != nil {
		return fmt.Errorf("create provider: %w", err)
	}
	return nil
}

func (r *pgProviderRepository) Update(ctx context.Context, p *provider.DataProvider) error {
	query := `
		UPDATE data_providers
		SET name = $2, provider_type = $3, category = $4, enabled = $5, config = $6, description = $7, updated_at = NOW()
		WHERE id = $1
	`
	cfgStr := "{}"
	if len(p.Config) > 0 {
		cfgStr = string(p.Config)
	}

	cmd, err := r.pool.Exec(ctx, query,
		p.ID, p.Name, p.ProviderType, p.Category, p.Enabled, cfgStr, p.Description,
	)
	if err != nil {
		return fmt.Errorf("update provider: %w", err)
	}
	if cmd.RowsAffected() == 0 {
		return ErrProviderNotFound
	}
	return nil
}

func (r *pgProviderRepository) Delete(ctx context.Context, id string) error {
	query := `DELETE FROM data_providers WHERE id = $1`
	cmd, err := r.pool.Exec(ctx, query, id)
	if err != nil {
		return fmt.Errorf("delete provider: %w", err)
	}
	if cmd.RowsAffected() == 0 {
		return ErrProviderNotFound
	}
	return nil
}

func (r *pgProviderRepository) UpdateStatus(ctx context.Context, id string, status string, lastSyncAt *time.Time, lastError string) error {
	query := `
		UPDATE data_providers
		SET status = $2, last_sync_at = $3, last_error = $4, updated_at = NOW()
		WHERE id = $1
	`
	_, err := r.pool.Exec(ctx, query, id, status, lastSyncAt, lastError)
	if err != nil {
		return fmt.Errorf("update provider status: %w", err)
	}
	return nil
}

// ---------------------------------------------------------------------------
// 内存版实现 (Fallback / Unit Test)
// ---------------------------------------------------------------------------

type memProviderRepository struct {
	mu        sync.RWMutex
	providers map[string]provider.DataProvider
}

// NewMemProviderRepository 创建内存版 ProviderRepository
func NewMemProviderRepository() ProviderRepository {
	return &memProviderRepository{
		providers: map[string]provider.DataProvider{
			"prov-kafka-topology-default": {
				ID:           "prov-kafka-topology-default",
				Name:         "网络拓扑变更 Kafka 数据源",
				ProviderType: provider.ProviderTypeKafka,
				Category:     provider.CategoryTopology,
				Enabled:      false,
				Config:       json.RawMessage(`{"brokers":"172.17.1.224:9092","topic":"external-sync-events","group_id":"network-twin-sync"}`),
				Status:       "IDLE",
				Description:  "从外部 Kafka 消息队列消费网络设备与链路变更事件，驱动 Neo4j 拓扑图增量同步",
				CreatedAt:    time.Now(),
				UpdatedAt:    time.Now(),
			},
			"prov-kafka-alert-default": {
				ID:           "prov-kafka-alert-default",
				Name:         "监控告警实时流 Kafka 数据源",
				ProviderType: provider.ProviderTypeKafka,
				Category:     provider.CategoryAlert,
				Enabled:      false,
				Config:       json.RawMessage(`{"brokers":"172.17.1.224:9092","topic":"network-alerts","group_id":"network-twin-alerts"}`),
				Status:       "IDLE",
				Description:  "从外部网络监控系统消费原始告警报文，自动执行前置过滤、滑动指纹去重与多源事件收敛",
				CreatedAt:    time.Now(),
				UpdatedAt:    time.Now(),
			},
		},
	}
}

func (m *memProviderRepository) List(_ context.Context) ([]provider.DataProvider, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var list []provider.DataProvider
	for _, p := range m.providers {
		list = append(list, p)
	}
	return list, nil
}

func (m *memProviderRepository) GetByID(_ context.Context, id string) (*provider.DataProvider, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	p, ok := m.providers[id]
	if !ok {
		return nil, ErrProviderNotFound
	}
	return &p, nil
}

func (m *memProviderRepository) Create(_ context.Context, p *provider.DataProvider) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := time.Now()
	p.CreatedAt = now
	p.UpdatedAt = now
	if p.Status == "" {
		p.Status = "IDLE"
	}
	m.providers[p.ID] = *p
	return nil
}

func (m *memProviderRepository) Update(_ context.Context, p *provider.DataProvider) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	existing, ok := m.providers[p.ID]
	if !ok {
		return ErrProviderNotFound
	}
	p.CreatedAt = existing.CreatedAt
	p.UpdatedAt = time.Now()
	m.providers[p.ID] = *p
	return nil
}

func (m *memProviderRepository) Delete(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, ok := m.providers[id]; !ok {
		return ErrProviderNotFound
	}
	delete(m.providers, id)
	return nil
}

func (m *memProviderRepository) UpdateStatus(_ context.Context, id string, status string, lastSyncAt *time.Time, lastError string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	p, ok := m.providers[id]
	if !ok {
		return ErrProviderNotFound
	}
	p.Status = status
	p.LastSyncAt = lastSyncAt
	p.LastError = lastError
	p.UpdatedAt = time.Now()
	m.providers[id] = p
	return nil
}
