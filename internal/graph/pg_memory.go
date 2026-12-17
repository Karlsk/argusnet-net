// Package graph 封装图数据库驱动层。
// pg_memory.go 实现基于 PostgreSQL 17 持久化 + Go sync.RWMutex 内存邻接图的 PGMemoryGraph 驱动。
package graph

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

const (
	defaultLogicalDB   = "default"
	defaultMaxActiveDB = 5
)

// ---------------------------------------------------------------------------
// pgMemoryGraph — GraphDB 的 PG17 + 内存邻接图实现
// ---------------------------------------------------------------------------

type pgMemoryGraph struct {
	store        pgStore
	maxActiveDBs int

	mu  sync.RWMutex
	dbs map[string]*memDB

	lruMu      sync.Mutex
	lastAccess map[string]time.Time
}

// 编译时接口满足检查。
var _ GraphDB = (*pgMemoryGraph)(nil)

// NewPGMemoryGraph 创建基于 PG17 + Go 内存邻接图的 GraphDB 驱动。
// pool 为 nil 时以纯内存模式运行（用于极速单元测试）；
// pool 非 nil 时启动即从 PG17 预热 "default" 逻辑库，其余快照逻辑库按需懒加载并受 maxActiveDBs LRU 管控。
func NewPGMemoryGraph(ctx context.Context, pool *pgxpool.Pool, maxActiveDBs int) (GraphDB, error) {
	var st pgStore
	if pool != nil {
		st = &pgxPoolStore{pool: pool}
	}
	return newPGMemoryGraphWithStore(ctx, st, maxActiveDBs)
}

func newPGMemoryGraphWithStore(ctx context.Context, st pgStore, maxActiveDBs int) (*pgMemoryGraph, error) {
	if maxActiveDBs <= 0 {
		maxActiveDBs = defaultMaxActiveDB
	}
	g := &pgMemoryGraph{
		store:        st,
		maxActiveDBs: maxActiveDBs,
		dbs:          make(map[string]*memDB),
		lastAccess:   make(map[string]time.Time),
	}
	if g.store != nil {
		mdb, err := g.loadDBFromPG(ctx, defaultLogicalDB)
		if err != nil {
			return nil, fmt.Errorf("preload default logical db: %w", err)
		}
		if !mdb.isEmpty() {
			g.dbs[defaultLogicalDB] = mdb
		}
		slog.Info("pg_memory graph preloaded default db", "nodes", len(mdb.nodes), "rels", len(mdb.rels))
	}
	return g, nil
}

// Ping 检查底层存储连通性（纯内存模式直接返回 nil）。
func (g *pgMemoryGraph) Ping(ctx context.Context) error {
	if g.store == nil {
		return nil
	}
	if err := g.store.Ping(ctx); err != nil {
		return fmt.Errorf("pg_memory ping: %w", err)
	}
	return nil
}

// Close 关闭驱动（不关闭外部共享的 *pgxpool.Pool，由调用方统一管理连接池生命周期）。
func (g *pgMemoryGraph) Close() error {
	slog.Info("pg_memory graph closed")
	return nil
}

// Query 遗留原始 Cypher 入口，在 PGMemoryGraph 驱动中明确返回哨兵错误。
func (g *pgMemoryGraph) Query(_ context.Context, _ string, _ string, _ map[string]any) ([]map[string]any, error) {
	return nil, ErrCypherUnsupportedInPGMemory
}

// BuildCypher 预览 Cypher（PGMemoryGraph 不使用 Cypher，返回空）。
func (g *pgMemoryGraph) BuildCypher(_ string, _ string, _ []assembler.Node, _ []assembler.Relation, _ []string) (string, map[string]any) {
	return "", nil
}

// EnsureIndexes 索引由 PG17 迁移 000021 与内存映射维护，此处为幂等空操作。
func (g *pgMemoryGraph) EnsureIndexes(_ context.Context, _ []string) error {
	return nil
}

// BulkCreate 批量创建节点与关系（PG17 单事务先提交，再更新内存图）。
func (g *pgMemoryGraph) BulkCreate(ctx context.Context, db string, nodes []assembler.Node, rels []assembler.Relation) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.store != nil {
		if err := g.pgBulkCreate(ctx, db, nodes, rels); err != nil {
			return err
		}
	}

	mdb := g.getOrCreateMemDBLocked(db)
	for _, n := range nodes {
		mdb.putNode(n)
	}
	for _, r := range rels {
		mdb.putRelation(r)
	}
	g.touchLRU(db)
	if g.store != nil {
		g.evictLRULocked(db)
	}
	return nil
}

// Upsert 增量合并节点与关系属性（PG17 ON CONFLICT ... DO UPDATE jsonb || 先提交，再更新内存图）。
func (g *pgMemoryGraph) Upsert(ctx context.Context, db string, nodes []assembler.Node, rels []assembler.Relation) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.store != nil {
		if _, exists := g.dbs[db]; !exists {
			loaded, err := g.loadDBFromPG(ctx, db)
			if err != nil {
				return fmt.Errorf("load db %q before upsert: %w", db, err)
			}
			if !loaded.isEmpty() {
				g.dbs[db] = loaded
			}
		}
		if err := g.pgUpsert(ctx, db, nodes, rels); err != nil {
			return err
		}
	}

	mdb := g.getOrCreateMemDBLocked(db)
	for _, n := range nodes {
		mdb.upsertNode(n)
	}
	for _, r := range rels {
		mdb.upsertRelation(r)
	}
	g.touchLRU(db)
	if g.store != nil {
		g.evictLRULocked(db)
	}
	return nil
}

// DeleteRelations 仅删除指定关系而不影响节点（PG17 先提交，再更新内存图）。
func (g *pgMemoryGraph) DeleteRelations(ctx context.Context, db string, rels []assembler.Relation) error {
	if len(rels) == 0 {
		return nil
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if g.store != nil {
		if err := g.pgDeleteRelations(ctx, db, rels); err != nil {
			return err
		}
	}

	if mdb, ok := g.dbs[db]; ok {
		for _, r := range rels {
			mdb.deleteRelationKey(relKey{Type: r.Type, From: r.From, To: r.To})
		}
		if mdb.isEmpty() {
			delete(g.dbs, db)
		}
	}
	return nil
}

// DeleteByURIs 按 URI 删除节点并级联清理所有关联入边与出边（PG17 先提交，再更新内存图）。
func (g *pgMemoryGraph) DeleteByURIs(ctx context.Context, db string, uris []string) error {
	if len(uris) == 0 {
		return nil
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if g.store != nil {
		if err := g.pgDeleteByURIs(ctx, db, uris); err != nil {
			return err
		}
	}

	if mdb, ok := g.dbs[db]; ok {
		mdb.deleteByURIs(uris)
		if mdb.isEmpty() {
			delete(g.dbs, db)
		}
	}
	return nil
}

// ClearDB 清空指定逻辑 DB 的全部节点与关系（PG17 先提交，再清理内存图）。
func (g *pgMemoryGraph) ClearDB(ctx context.Context, db string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.store != nil {
		if err := g.pgClearDB(ctx, db); err != nil {
			return err
		}
	}

	delete(g.dbs, db)
	g.lruMu.Lock()
	delete(g.lastAccess, db)
	g.lruMu.Unlock()
	return nil
}

// CloneDB 将源逻辑 DB 完整复制到目标逻辑 DB（PG17 单事务先提交，再深拷贝内存图）。
func (g *pgMemoryGraph) CloneDB(ctx context.Context, from, to string) error {
	if from == to {
		return nil
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	var src *memDB
	if existing, ok := g.dbs[from]; ok {
		src = existing
	} else if g.store != nil {
		loaded, err := g.loadDBFromPG(ctx, from)
		if err != nil {
			return fmt.Errorf("clone db load source %q: %w", from, err)
		}
		if !loaded.isEmpty() {
			g.dbs[from] = loaded
			src = loaded
		}
	}

	if g.store != nil {
		if err := g.pgCloneDB(ctx, from, to); err != nil {
			return err
		}
	}

	if src == nil || src.isEmpty() {
		delete(g.dbs, to)
	} else {
		g.dbs[to] = src.clone()
		g.touchLRU(from)
		g.touchLRU(to)
		if g.store != nil {
			g.evictLRULocked(from, to)
		}
	}
	return nil
}

// ListDBs 列出所有存在数据的逻辑 DB（合并 PG17 与内存 DB，按字典序排序）。
func (g *pgMemoryGraph) ListDBs(ctx context.Context) ([]string, error) {
	seen := make(map[string]struct{})

	if g.store != nil {
		rows, err := g.store.Query(ctx,
			`SELECT DISTINCT db_name FROM graph_nodes UNION SELECT DISTINCT db_name FROM graph_relations`,
		)
		if err != nil {
			return nil, fmt.Errorf("list dbs query: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				return nil, fmt.Errorf("list dbs scan: %w", err)
			}
			if name != "" {
				seen[name] = struct{}{}
			}
		}
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("list dbs iterate: %w", err)
		}
	}

	g.mu.RLock()
	for name, mdb := range g.dbs {
		if !mdb.isEmpty() {
			seen[name] = struct{}{}
		}
	}
	g.mu.RUnlock()

	dbs := make([]string, 0, len(seen))
	for name := range seen {
		dbs = append(dbs, name)
	}
	sort.Strings(dbs)
	return dbs, nil
}

// HasDB 判断指定逻辑 DB 是否存在数据。
func (g *pgMemoryGraph) HasDB(ctx context.Context, db string) (bool, error) {
	g.mu.RLock()
	mdb, ok := g.dbs[db]
	hasMem := ok && !mdb.isEmpty()
	g.mu.RUnlock()
	if hasMem {
		return true, nil
	}

	if g.store == nil {
		return false, nil
	}

	var exists bool
	err := g.store.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM graph_nodes WHERE db_name = $1 LIMIT 1) OR EXISTS(SELECT 1 FROM graph_relations WHERE db_name = $1 LIMIT 1)`,
		db,
	).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("has db %q: %w", db, err)
	}
	return exists, nil
}

// GetNodeByURI 按 URI 精确查找节点；未找到返回 (nil, nil)，返回的 Props/Labels 均为副本。
func (g *pgMemoryGraph) GetNodeByURI(ctx context.Context, db string, uri string) (*assembler.Node, error) {
	if err := g.ensureLoaded(ctx, db); err != nil {
		return nil, err
	}

	g.mu.RLock()
	defer g.mu.RUnlock()

	mdb, ok := g.dbs[db]
	if !ok {
		return nil, nil
	}
	n, exists := mdb.nodes[uri]
	if !exists {
		return nil, nil
	}
	cp := cloneNode(*n)
	return &cp, nil
}

// ListNodes 按标签（支持继承链所有标签，空 label 返回全部节点）按 URI 升序返回节点与总数；
// limit <= 0 返回 offset 后的全量不截断。
func (g *pgMemoryGraph) ListNodes(ctx context.Context, db string, label string, offset, limit int) ([]assembler.Node, int, error) {
	if err := g.ensureLoaded(ctx, db); err != nil {
		return nil, 0, err
	}

	g.mu.RLock()
	defer g.mu.RUnlock()

	mdb, ok := g.dbs[db]
	if !ok || len(mdb.nodes) == 0 {
		return []assembler.Node{}, 0, nil
	}

	var uris []string
	if label == "" {
		uris = make([]string, 0, len(mdb.nodes))
		for uri := range mdb.nodes {
			uris = append(uris, uri)
		}
	} else {
		set, exists := mdb.byLabel[label]
		if !exists || len(set) == 0 {
			return []assembler.Node{}, 0, nil
		}
		uris = make([]string, 0, len(set))
		for uri := range set {
			uris = append(uris, uri)
		}
	}

	sort.Strings(uris)
	total := len(uris)

	if offset < 0 {
		offset = 0
	}
	if offset >= total {
		return []assembler.Node{}, total, nil
	}

	end := total
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}

	out := make([]assembler.Node, 0, end-offset)
	for _, uri := range uris[offset:end] {
		if n, exists := mdb.nodes[uri]; exists {
			out = append(out, cloneNode(*n))
		}
	}
	return out, total, nil
}

// GetNeighbors 返回指定节点的一跳相邻边与对端节点；direction 默认 DirectionBoth。
func (g *pgMemoryGraph) GetNeighbors(ctx context.Context, db string, uri string, relTypes []string, direction string) ([]NeighborEdge, error) {
	if err := g.ensureLoaded(ctx, db); err != nil {
		return nil, err
	}

	if direction == "" {
		direction = DirectionBoth
	}
	var allowed map[string]struct{}
	if len(relTypes) > 0 {
		allowed = make(map[string]struct{}, len(relTypes))
		for _, rt := range relTypes {
			allowed[rt] = struct{}{}
		}
	}

	g.mu.RLock()
	defer g.mu.RUnlock()

	mdb, ok := g.dbs[db]
	if !ok {
		return []NeighborEdge{}, nil
	}

	var edges []NeighborEdge
	if direction == DirectionOut || direction == DirectionBoth {
		for _, r := range mdb.outEdges[uri] {
			if allowed != nil {
				if _, match := allowed[r.Type]; !match {
					continue
				}
			}
			peer, exists := mdb.nodes[r.To]
			if !exists {
				continue
			}
			edges = append(edges, NeighborEdge{
				Direction: DirectionOut,
				RelType:   r.Type,
				RelProps:  cloneProps(r.Props),
				Peer:      cloneNode(*peer),
			})
		}
	}

	if direction == DirectionIn || direction == DirectionBoth {
		for _, r := range mdb.inEdges[uri] {
			if allowed != nil {
				if _, match := allowed[r.Type]; !match {
					continue
				}
			}
			peer, exists := mdb.nodes[r.From]
			if !exists {
				continue
			}
			edges = append(edges, NeighborEdge{
				Direction: DirectionIn,
				RelType:   r.Type,
				RelProps:  cloneProps(r.Props),
				Peer:      cloneNode(*peer),
			})
		}
	}

	sort.Slice(edges, func(i, j int) bool {
		if edges[i].Direction != edges[j].Direction {
			return edges[i].Direction > edges[j].Direction // OUT before IN
		}
		if edges[i].RelType != edges[j].RelType {
			return edges[i].RelType < edges[j].RelType
		}
		return edges[i].Peer.URI < edges[j].Peer.URI
	})

	if edges == nil {
		return []NeighborEdge{}, nil
	}
	return edges, nil
}

// GetFullGraph 读取逻辑 DB 完整图模型（全部节点与关系的深拷贝）。
func (g *pgMemoryGraph) GetFullGraph(ctx context.Context, db string) (*assembler.GraphModel, error) {
	if err := g.ensureLoaded(ctx, db); err != nil {
		return nil, err
	}

	g.mu.RLock()
	defer g.mu.RUnlock()

	mdb, ok := g.dbs[db]
	if !ok {
		return &assembler.GraphModel{
			Nodes:     []assembler.Node{},
			Relations: []assembler.Relation{},
		}, nil
	}

	nodes := make([]assembler.Node, 0, len(mdb.nodes))
	for _, n := range mdb.nodes {
		nodes = append(nodes, cloneNode(*n))
	}
	slices.SortFunc(nodes, func(a, b assembler.Node) int { return cmp.Compare(a.URI, b.URI) })

	rels := make([]assembler.Relation, 0, len(mdb.rels))
	for _, r := range mdb.rels {
		rels = append(rels, cloneRelation(*r))
	}
	slices.SortFunc(rels, func(a, b assembler.Relation) int {
		if c := cmp.Compare(a.Type, b.Type); c != 0 {
			return c
		}
		if c := cmp.Compare(a.From, b.From); c != 0 {
			return c
		}
		return cmp.Compare(a.To, b.To)
	})

	return &assembler.GraphModel{
		Nodes:     nodes,
		Relations: rels,
	}, nil
}

// DiffDBs 纯内存 O(N) 对比两个逻辑 DB（dbA 为旧基线，dbB 为新目标），返回节点与关系的属性级 Diff。
func (g *pgMemoryGraph) DiffDBs(ctx context.Context, dbA, dbB string) (*GraphDiff, error) {
	if err := g.ensureLoaded(ctx, dbA, dbB); err != nil {
		return nil, err
	}
	if err := g.ensureLoaded(ctx, dbB, dbA); err != nil {
		return nil, err
	}

	g.mu.RLock()
	defer g.mu.RUnlock()

	return diffMemDBs(g.dbs[dbA], g.dbs[dbB]), nil
}

// ---------------------------------------------------------------------------
// 内部懒加载 & LRU 淘汰
// ---------------------------------------------------------------------------

func (g *pgMemoryGraph) getOrCreateMemDBLocked(db string) *memDB {
	mdb, ok := g.dbs[db]
	if !ok {
		mdb = newMemDB()
		g.dbs[db] = mdb
	}
	return mdb
}

func (g *pgMemoryGraph) touchLRU(db string) {
	if db == defaultLogicalDB {
		return
	}
	g.lruMu.Lock()
	g.lastAccess[db] = time.Now()
	g.lruMu.Unlock()
}

func (g *pgMemoryGraph) ensureLoaded(ctx context.Context, db string, pinDBs ...string) error {
	g.mu.RLock()
	_, exists := g.dbs[db]
	g.mu.RUnlock()
	if exists {
		g.touchLRU(db)
		return nil
	}

	if g.store == nil {
		return nil
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if _, exists := g.dbs[db]; exists {
		g.touchLRU(db)
		return nil
	}

	mdb, err := g.loadDBFromPG(ctx, db)
	if err != nil {
		return fmt.Errorf("lazy load logical db %q: %w", db, err)
	}
	if !mdb.isEmpty() {
		g.dbs[db] = mdb
		g.touchLRU(db)
		excludes := append([]string{db}, pinDBs...)
		g.evictLRULocked(excludes...)
	}
	return nil
}

func (g *pgMemoryGraph) evictLRULocked(exclude ...string) {
	pinned := make(map[string]struct{}, len(exclude)+1)
	pinned[defaultLogicalDB] = struct{}{}
	for _, name := range exclude {
		if name != "" {
			pinned[name] = struct{}{}
		}
	}

	var nonDefaultCount int
	var candidates []string
	for name := range g.dbs {
		if name == defaultLogicalDB {
			continue
		}
		nonDefaultCount++
		if _, isPinned := pinned[name]; !isPinned {
			candidates = append(candidates, name)
		}
	}

	if nonDefaultCount <= g.maxActiveDBs || len(candidates) == 0 {
		return
	}

	g.lruMu.Lock()
	sort.Slice(candidates, func(i, j int) bool {
		ti := g.lastAccess[candidates[i]]
		tj := g.lastAccess[candidates[j]]
		if ti.Equal(tj) {
			return candidates[i] < candidates[j]
		}
		return ti.Before(tj)
	})
	g.lruMu.Unlock()

	toEvict := nonDefaultCount - g.maxActiveDBs
	if toEvict > len(candidates) {
		toEvict = len(candidates)
	}
	for _, name := range candidates[:toEvict] {
		delete(g.dbs, name)
		g.lruMu.Lock()
		delete(g.lastAccess, name)
		g.lruMu.Unlock()
		slog.Info("pg_memory evicted lru logical db", "db", name)
	}
}

// ReplaceGraph publishes a fresh index only after the persistent transaction commits.
func (g *pgMemoryGraph) ReplaceGraph(ctx context.Context, db string, nodes []assembler.Node, rels []assembler.Relation) error {
	next := newMemDB()
	for _, n := range nodes {
		next.putNode(cloneNode(n))
	}
	for _, r := range rels {
		next.putRelation(cloneRelation(r))
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if g.store != nil {
		if err := g.pgBulkCreate(ctx, db, nodes, rels); err != nil {
			return fmt.Errorf("replace graph %q: %w", db, err)
		}
	}
	g.dbs[db] = next
	g.touchLRU(db)
	if g.store != nil {
		g.evictLRULocked(db)
	}
	return nil
}
