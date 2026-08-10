package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrConfigNotFound 配置不存在。
var ErrConfigNotFound = errors.New("configuration not found")

// ConfigRecord 系统配置记录。
type ConfigRecord struct {
	Key       string          `json:"key"`
	Value     json.RawMessage `json:"value"`
	UpdatedAt time.Time       `json:"updated_at"`
}

// ConfigRepository 系统配置持久化接口。
type ConfigRepository interface {
	Get(ctx context.Context, key string) (*ConfigRecord, error)
	Set(ctx context.Context, key string, val json.RawMessage) error
	List(ctx context.Context) ([]ConfigRecord, error)
}

// pgConfigRepo 基于 PostgreSQL 的 ConfigRepository 实现。
type pgConfigRepo struct {
	db pgQuerier
}

// NewPGConfigRepository 创建基于 PostgreSQL 的 ConfigRepository。
func NewPGConfigRepository(pool *pgxpool.Pool) ConfigRepository {
	return &pgConfigRepo{db: pool}
}

func (r *pgConfigRepo) Get(ctx context.Context, key string) (*ConfigRecord, error) {
	rec := &ConfigRecord{}
	err := r.db.QueryRow(ctx,
		`SELECT key, value, updated_at FROM system_configs WHERE key = $1`, key,
	).Scan(&rec.Key, &rec.Value, &rec.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrConfigNotFound
		}
		return nil, fmt.Errorf("pg config repo: get %q: %w", key, err)
	}
	return rec, nil
}

func (r *pgConfigRepo) Set(ctx context.Context, key string, val json.RawMessage) error {
	_, err := r.db.Exec(ctx,
		`INSERT INTO system_configs (key, value, updated_at)
		 VALUES ($1, $2, NOW())
		 ON CONFLICT (key) DO UPDATE
		 SET value = EXCLUDED.value, updated_at = NOW()`,
		key, val,
	)
	if err != nil {
		return fmt.Errorf("pg config repo: set %q: %w", key, err)
	}
	return nil
}

func (r *pgConfigRepo) List(ctx context.Context) ([]ConfigRecord, error) {
	rows, err := r.db.Query(ctx, `SELECT key, value, updated_at FROM system_configs`)
	if err != nil {
		return nil, fmt.Errorf("pg config repo: list: %w", err)
	}
	defer rows.Close()

	var records []ConfigRecord
	for rows.Next() {
		var rec ConfigRecord
		if err := rows.Scan(&rec.Key, &rec.Value, &rec.UpdatedAt); err != nil {
			return nil, fmt.Errorf("pg config repo: scan row: %w", err)
		}
		records = append(records, rec)
	}
	return records, nil
}

// memConfigRepository 内存版本作为 PG 不可用时的备选/测试版本。
type memConfigRepository struct {
	mu      sync.RWMutex
	records map[string]ConfigRecord
}

// NewMemConfigRepository 创建基于内存的 ConfigRepository。
func NewMemConfigRepository() ConfigRepository {
	return &memConfigRepository{
		records: make(map[string]ConfigRecord),
	}
}

func (r *memConfigRepository) Get(_ context.Context, key string) (*ConfigRecord, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	rec, ok := r.records[key]
	if !ok {
		return nil, ErrConfigNotFound
	}
	return &rec, nil
}

func (r *memConfigRepository) Set(_ context.Context, key string, val json.RawMessage) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.records[key] = ConfigRecord{
		Key:       key,
		Value:     val,
		UpdatedAt: time.Now(),
	}
	return nil
}

func (r *memConfigRepository) List(_ context.Context) ([]ConfigRecord, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	var list []ConfigRecord
	for _, rec := range r.records {
		list = append(list, rec)
	}
	return list, nil
}
