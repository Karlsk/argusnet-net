// Package repository 提供 PostgreSQL 及内存持久化数据访问层。
// device_config_repo.go 实现基于 SHA-256 内容哈希去重的设备配置版本库。
package repository

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	// ErrDeviceConfigNotFound 设备配置未找到
	ErrDeviceConfigNotFound = errors.New("device config not found")
)

// DeviceConfigBlob 原始配置内容实体（基于 Hash 去重，全局唯一）
type DeviceConfigBlob struct {
	ConfigHash  string    `json:"config_hash"`
	Content     string    `json:"content"`
	ContentSize int       `json:"content_size"`
	LineCount   int       `json:"line_count"`
	CreatedAt   time.Time `json:"created_at"`
}

// DeviceConfigHistory 设备配置同步/快照版本关联历史
type DeviceConfigHistory struct {
	ID           int64     `json:"id"`
	DeviceURI    string    `json:"device_uri"`
	DeviceName   string    `json:"device_name"`
	SnapshotName string    `json:"snapshot_name,omitempty"`
	SyncID       string    `json:"sync_id,omitempty"`
	ConfigHash   string    `json:"config_hash"`
	CollectedAt  time.Time `json:"collected_at"`
}

// DeviceConfigRecord 包含完整内容与历史元数据的复合记录
type DeviceConfigRecord struct {
	DeviceURI    string    `json:"device_uri"`
	DeviceName   string    `json:"device_name"`
	SnapshotName string    `json:"snapshot_name,omitempty"`
	SyncID       string    `json:"sync_id,omitempty"`
	ConfigHash   string    `json:"config_hash"`
	Content      string    `json:"content"`
	ContentSize  int       `json:"content_size"`
	LineCount    int       `json:"line_count"`
	CollectedAt  time.Time `json:"collected_at"`
}

// DeviceConfigRepository 设备配置版本库接口
type DeviceConfigRepository interface {
	// SaveConfig 原子保存配置内容（若 Hash 已存在则复用）并追加历史关联记录
	SaveConfig(ctx context.Context, blob *DeviceConfigBlob, history *DeviceConfigHistory) error
	// GetConfigByHash 根据 SHA-256 哈希获取配置原始内容
	GetConfigByHash(ctx context.Context, hash string) (*DeviceConfigBlob, error)
	// GetLatestConfig 获取指定设备的最新有效配置（包含内容）
	GetLatestConfig(ctx context.Context, deviceURI string) (*DeviceConfigRecord, error)
	// ListConfigHistory 获取指定设备的历史版本列表
	ListConfigHistory(ctx context.Context, deviceURI string, limit int) ([]DeviceConfigHistory, error)
	// ListSnapshotConfigs 获取指定快照关联的所有设备配置引用
	ListSnapshotConfigs(ctx context.Context, snapshotName string) ([]DeviceConfigHistory, error)
}

// ──────────────────────────────────────────────
// PostgreSQL 实现: PGDeviceConfigRepository
// ──────────────────────────────────────────────

type PGDeviceConfigRepository struct {
	pool *pgxpool.Pool
}

// NewPGDeviceConfigRepository 创建 PG 设备配置版本库实例
func NewPGDeviceConfigRepository(pool *pgxpool.Pool) *PGDeviceConfigRepository {
	return &PGDeviceConfigRepository{pool: pool}
}

// SaveConfig 事务内保存配置（ON CONFLICT DO NOTHING）并插入历史记录
func (r *PGDeviceConfigRepository) SaveConfig(ctx context.Context, blob *DeviceConfigBlob, history *DeviceConfigHistory) error {
	if blob == nil || blob.ConfigHash == "" || history == nil {
		return errors.New("invalid blob or history payload")
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx for save device config: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	// 1. 插入 Blob（若 Hash 已存在则忽略）
	blobQuery := `
		INSERT INTO device_config_blobs (config_hash, content, content_size, line_count, created_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (config_hash) DO NOTHING
	`
	createdAt := blob.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now()
	}
	if _, err := tx.Exec(ctx, blobQuery, blob.ConfigHash, blob.Content, blob.ContentSize, blob.LineCount, createdAt); err != nil {
		return fmt.Errorf("insert device config blob: %w", err)
	}

	// 2. 插入 History 记录
	historyQuery := `
		INSERT INTO device_config_history (device_uri, device_name, snapshot_name, sync_id, config_hash, collected_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id
	`
	collectedAt := history.CollectedAt
	if collectedAt.IsZero() {
		collectedAt = time.Now()
	}
	var id int64
	if err := tx.QueryRow(ctx, historyQuery,
		history.DeviceURI,
		history.DeviceName,
		history.SnapshotName,
		history.SyncID,
		blob.ConfigHash,
		collectedAt,
	).Scan(&id); err != nil {
		return fmt.Errorf("insert device config history: %w", err)
	}
	history.ID = id

	return tx.Commit(ctx)
}

// GetConfigByHash 根据 Hash 获取配置内容
func (r *PGDeviceConfigRepository) GetConfigByHash(ctx context.Context, hash string) (*DeviceConfigBlob, error) {
	query := `
		SELECT config_hash, content, content_size, line_count, created_at
		FROM device_config_blobs
		WHERE config_hash = $1
	`
	var blob DeviceConfigBlob
	err := r.pool.QueryRow(ctx, query, hash).Scan(
		&blob.ConfigHash,
		&blob.Content,
		&blob.ContentSize,
		&blob.LineCount,
		&blob.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrDeviceConfigNotFound
		}
		return nil, fmt.Errorf("query config blob by hash %s: %w", hash, err)
	}
	return &blob, nil
}

// GetLatestConfig 获取设备最新配置
func (r *PGDeviceConfigRepository) GetLatestConfig(ctx context.Context, deviceURI string) (*DeviceConfigRecord, error) {
	query := `
		SELECT h.device_uri, h.device_name, COALESCE(h.snapshot_name, ''), COALESCE(h.sync_id, ''),
		       h.config_hash, b.content, b.content_size, b.line_count, h.collected_at
		FROM device_config_history h
		JOIN device_config_blobs b ON h.config_hash = b.config_hash
		WHERE h.device_uri = $1
		ORDER BY h.collected_at DESC, h.id DESC
		LIMIT 1
	`
	var rec DeviceConfigRecord
	err := r.pool.QueryRow(ctx, query, deviceURI).Scan(
		&rec.DeviceURI,
		&rec.DeviceName,
		&rec.SnapshotName,
		&rec.SyncID,
		&rec.ConfigHash,
		&rec.Content,
		&rec.ContentSize,
		&rec.LineCount,
		&rec.CollectedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrDeviceConfigNotFound
		}
		return nil, fmt.Errorf("query latest config for %s: %w", deviceURI, err)
	}
	return &rec, nil
}

// ListConfigHistory 获取指定设备的历史版本
func (r *PGDeviceConfigRepository) ListConfigHistory(ctx context.Context, deviceURI string, limit int) ([]DeviceConfigHistory, error) {
	if limit <= 0 {
		limit = 50
	}
	query := `
		SELECT id, device_uri, device_name, COALESCE(snapshot_name, ''), COALESCE(sync_id, ''), config_hash, collected_at
		FROM device_config_history
		WHERE device_uri = $1
		ORDER BY collected_at DESC, id DESC
		LIMIT $2
	`
	rows, err := r.pool.Query(ctx, query, deviceURI, limit)
	if err != nil {
		return nil, fmt.Errorf("list config history for %s: %w", deviceURI, err)
	}
	defer rows.Close()

	var list []DeviceConfigHistory
	for rows.Next() {
		var h DeviceConfigHistory
		if err := rows.Scan(
			&h.ID,
			&h.DeviceURI,
			&h.DeviceName,
			&h.SnapshotName,
			&h.SyncID,
			&h.ConfigHash,
			&h.CollectedAt,
		); err != nil {
			return nil, fmt.Errorf("scan config history: %w", err)
		}
		list = append(list, h)
	}
	return list, nil
}

// ListSnapshotConfigs 获取快照对应的所有设备配置引用
// 当 snapshotName 为 "default" 或空字符串时，表示获取所有设备当前最新的一条配置记录（实时态）
func (r *PGDeviceConfigRepository) ListSnapshotConfigs(ctx context.Context, snapshotName string) ([]DeviceConfigHistory, error) {
	var query string
	var args []any

	if snapshotName == "default" || snapshotName == "" {
		query = `
			SELECT DISTINCT ON (device_uri) id, device_uri, device_name, COALESCE(snapshot_name, ''), COALESCE(sync_id, ''), config_hash, collected_at
			FROM device_config_history
			ORDER BY device_uri ASC, collected_at DESC
		`
	} else {
		query = `
			SELECT id, device_uri, device_name, COALESCE(snapshot_name, ''), COALESCE(sync_id, ''), config_hash, collected_at
			FROM device_config_history
			WHERE snapshot_name = $1
			ORDER BY device_uri ASC
		`
		args = append(args, snapshotName)
	}

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list snapshot configs for %s: %w", snapshotName, err)
	}
	defer rows.Close()

	var list []DeviceConfigHistory
	for rows.Next() {
		var h DeviceConfigHistory
		if err := rows.Scan(
			&h.ID,
			&h.DeviceURI,
			&h.DeviceName,
			&h.SnapshotName,
			&h.SyncID,
			&h.ConfigHash,
			&h.CollectedAt,
		); err != nil {
			return nil, fmt.Errorf("scan snapshot config history: %w", err)
		}
		list = append(list, h)
	}
	return list, nil
}

// ──────────────────────────────────────────────
// 内存实现: MemDeviceConfigRepository (单元测试/回退)
// ──────────────────────────────────────────────

type MemDeviceConfigRepository struct {
	mu      sync.RWMutex
	blobs   map[string]DeviceConfigBlob
	history []DeviceConfigHistory
	nextID  int64
}

// NewMemDeviceConfigRepository 创建内存设备配置版本库
func NewMemDeviceConfigRepository() *MemDeviceConfigRepository {
	return &MemDeviceConfigRepository{
		blobs:   make(map[string]DeviceConfigBlob),
		history: make([]DeviceConfigHistory, 0),
		nextID:  1,
	}
}

func (m *MemDeviceConfigRepository) SaveConfig(_ context.Context, blob *DeviceConfigBlob, history *DeviceConfigHistory) error {
	if blob == nil || blob.ConfigHash == "" || history == nil {
		return errors.New("invalid blob or history payload")
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.blobs[blob.ConfigHash]; !exists {
		b := *blob
		if b.CreatedAt.IsZero() {
			b.CreatedAt = time.Now()
		}
		m.blobs[blob.ConfigHash] = b
	}

	h := *history
	h.ID = m.nextID
	m.nextID++
	if h.CollectedAt.IsZero() {
		h.CollectedAt = time.Now()
	}
	m.history = append(m.history, h)
	history.ID = h.ID
	return nil
}

func (m *MemDeviceConfigRepository) GetConfigByHash(_ context.Context, hash string) (*DeviceConfigBlob, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	b, ok := m.blobs[hash]
	if !ok {
		return nil, ErrDeviceConfigNotFound
	}
	return &b, nil
}

func (m *MemDeviceConfigRepository) GetLatestConfig(_ context.Context, deviceURI string) (*DeviceConfigRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var latest *DeviceConfigHistory
	for i := len(m.history) - 1; i >= 0; i-- {
		if m.history[i].DeviceURI == deviceURI {
			latest = &m.history[i]
			break
		}
	}
	if latest == nil {
		return nil, ErrDeviceConfigNotFound
	}

	blob, ok := m.blobs[latest.ConfigHash]
	if !ok {
		return nil, ErrDeviceConfigNotFound
	}

	return &DeviceConfigRecord{
		DeviceURI:    latest.DeviceURI,
		DeviceName:   latest.DeviceName,
		SnapshotName: latest.SnapshotName,
		SyncID:       latest.SyncID,
		ConfigHash:   latest.ConfigHash,
		Content:      blob.Content,
		ContentSize:  blob.ContentSize,
		LineCount:    blob.LineCount,
		CollectedAt:  latest.CollectedAt,
	}, nil
}

func (m *MemDeviceConfigRepository) ListConfigHistory(_ context.Context, deviceURI string, limit int) ([]DeviceConfigHistory, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if limit <= 0 {
		limit = 50
	}

	var matched []DeviceConfigHistory
	for _, h := range m.history {
		if h.DeviceURI == deviceURI {
			matched = append(matched, h)
		}
	}

	sort.Slice(matched, func(i, j int) bool {
		return matched[i].CollectedAt.After(matched[j].CollectedAt)
	})

	if len(matched) > limit {
		matched = matched[:limit]
	}
	return matched, nil
}

func (m *MemDeviceConfigRepository) ListSnapshotConfigs(_ context.Context, snapshotName string) ([]DeviceConfigHistory, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if snapshotName == "default" || snapshotName == "" {
		// 实时态：每台设备取 CollectedAt 最新的一条
		latestMap := make(map[string]DeviceConfigHistory)
		for _, h := range m.history {
			if existing, exists := latestMap[h.DeviceURI]; !exists || h.CollectedAt.After(existing.CollectedAt) {
				latestMap[h.DeviceURI] = h
			}
		}
		var result []DeviceConfigHistory
		for _, h := range latestMap {
			result = append(result, h)
		}
		sort.Slice(result, func(i, j int) bool {
			return result[i].DeviceURI < result[j].DeviceURI
		})
		return result, nil
	}

	var matched []DeviceConfigHistory
	for _, h := range m.history {
		if h.SnapshotName == snapshotName {
			matched = append(matched, h)
		}
	}
	return matched, nil
}
