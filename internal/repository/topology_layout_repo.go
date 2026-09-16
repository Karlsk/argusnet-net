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

// Position 表示拓扑节点在二维空间中的坐标 (x, y)。
type Position struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// LayoutRecord 表示拓扑布局记录。
type LayoutRecord struct {
	ViewName  string              `json:"view_name"`
	Positions map[string]Position `json:"positions"`
	UpdatedAt time.Time           `json:"updated_at"`
}

// TopologyLayoutRepository 网络拓扑布局持久化接口。
type TopologyLayoutRepository interface {
	GetLayout(ctx context.Context, viewName string) (map[string]Position, error)
	SaveLayout(ctx context.Context, viewName string, positions map[string]Position) error
}

// pgTopologyLayoutRepo 基于 PostgreSQL 的 TopologyLayoutRepository 实现。
type pgTopologyLayoutRepo struct {
	db pgQuerier
}

// NewPGTopologyLayoutRepository 创建基于 PostgreSQL 的 TopologyLayoutRepository。
func NewPGTopologyLayoutRepository(pool *pgxpool.Pool) TopologyLayoutRepository {
	return &pgTopologyLayoutRepo{db: pool}
}

func (r *pgTopologyLayoutRepo) GetLayout(ctx context.Context, viewName string) (map[string]Position, error) {
	if viewName == "" {
		viewName = "default"
	}

	var positionsJSON []byte
	err := r.db.QueryRow(ctx,
		`SELECT positions FROM topology_layouts WHERE view_name = $1`, viewName,
	).Scan(&positionsJSON)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// 未找到布局记录时返回空的映射字典，不视为错误
			return make(map[string]Position), nil
		}
		return nil, fmt.Errorf("pg topology layout repo: get layout %q: %w", viewName, err)
	}

	var posMap map[string]Position
	if len(positionsJSON) > 0 {
		if err := json.Unmarshal(positionsJSON, &posMap); err != nil {
			return nil, fmt.Errorf("pg topology layout repo: unmarshal positions: %w", err)
		}
	}
	if posMap == nil {
		posMap = make(map[string]Position)
	}
	return posMap, nil
}

func (r *pgTopologyLayoutRepo) SaveLayout(ctx context.Context, viewName string, positions map[string]Position) error {
	if viewName == "" {
		viewName = "default"
	}
	if positions == nil {
		positions = make(map[string]Position)
	}

	bytes, err := json.Marshal(positions)
	if err != nil {
		return fmt.Errorf("pg topology layout repo: marshal positions: %w", err)
	}

	_, err = r.db.Exec(ctx,
		`INSERT INTO topology_layouts (view_name, positions, updated_at)
		 VALUES ($1, $2, NOW())
		 ON CONFLICT (view_name) DO UPDATE
		 SET positions = EXCLUDED.positions, updated_at = NOW()`,
		viewName, bytes,
	)
	if err != nil {
		return fmt.Errorf("pg topology layout repo: save layout %q: %w", viewName, err)
	}
	return nil
}

// memTopologyLayoutRepo 基于内存的 TopologyLayoutRepository 实现（降级/单测）。
type memTopologyLayoutRepo struct {
	mu      sync.RWMutex
	layouts map[string]map[string]Position
}

// NewMemTopologyLayoutRepository 创建内存版本的 TopologyLayoutRepository。
func NewMemTopologyLayoutRepository() TopologyLayoutRepository {
	return &memTopologyLayoutRepo{
		layouts: make(map[string]map[string]Position),
	}
}

func (r *memTopologyLayoutRepo) GetLayout(_ context.Context, viewName string) (map[string]Position, error) {
	if viewName == "" {
		viewName = "default"
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	stored, ok := r.layouts[viewName]
	if !ok {
		return make(map[string]Position), nil
	}

	// 深拷贝返回以防并发读写
	res := make(map[string]Position, len(stored))
	for k, v := range stored {
		res[k] = v
	}
	return res, nil
}

func (r *memTopologyLayoutRepo) SaveLayout(_ context.Context, viewName string, positions map[string]Position) error {
	if viewName == "" {
		viewName = "default"
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	copied := make(map[string]Position, len(positions))
	for k, v := range positions {
		copied[k] = v
	}
	r.layouts[viewName] = copied
	return nil
}
