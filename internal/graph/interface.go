// Package graph 封装图数据库驱动层。
// GraphDB 接口定义所有图操作，包括全量同步、增量同步、强类型语义查询和逻辑多 DB 管理。
// 驱动层只接收 GraphModel (assembler.Node/Relation)，不读 Schema。
package graph

import (
	"context"
	"errors"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

// ErrCypherUnsupportedInPGMemory 在 PGMemoryGraph 驱动上调用遗留原始 Cypher Query 入口时返回。
var ErrCypherUnsupportedInPGMemory = errors.New("cypher query unsupported in pg_memory driver")

// 邻居遍历方向常量。
const (
	DirectionOut  = "OUT"
	DirectionIn   = "IN"
	DirectionBoth = "BOTH"
)

// NeighborEdge 表示节点的一跳相邻边及对端节点投影。
type NeighborEdge struct {
	Direction string         `json:"direction"` // "OUT" | "IN"
	RelType   string         `json:"rel_type"`
	RelProps  map[string]any `json:"rel_props,omitempty"`
	Peer      assembler.Node `json:"peer"`
}

// FieldDiff 表示单个属性字段在两个逻辑 DB 间的变更前后值。
type FieldDiff struct {
	Old any
	New any
}

// NodeDiff 表示节点在两个逻辑 DB 间的属性级变更详情。
type NodeDiff struct {
	URI            string
	Label          string
	AddedFields    map[string]any
	RemovedFields  map[string]any
	ModifiedFields map[string]FieldDiff
}

// RelDiff 表示关系在两个逻辑 DB 间的属性级变更详情。
type RelDiff struct {
	Type, From, To string
	AddedFields    map[string]any
	RemovedFields  map[string]any
	ModifiedFields map[string]FieldDiff
}

// GraphDiff 表示两个逻辑 DB 之间的完整图结构与属性级差异。
type GraphDiff struct {
	AddedNodes, RemovedNodes []assembler.Node
	ChangedNodes             []NodeDiff
	AddedRels, RemovedRels   []assembler.Relation
	ChangedRels              []RelDiff
}

// GraphDB 图数据库驱动接口。
// 所有写操作和查询带 db 参数（逻辑多 DB），实现层负责逻辑隔离（PG17 db_name / Neo4j _db）。
type GraphDB interface {
	// === 连接管理 ===

	// Ping 检查连接。
	Ping(ctx context.Context) error

	// Close 关闭连接。
	Close() error

	// === 全量同步 ===

	// BulkCreate 批量 CREATE（先 ClearDB 再 BulkCreate）。
	BulkCreate(ctx context.Context, db string, nodes []assembler.Node, rels []assembler.Relation) error

	// === 增量同步 ===

	// Upsert MERGE 节点 + SET += 属性增量合并 + MERGE 关系。
	Upsert(ctx context.Context, db string, nodes []assembler.Node, rels []assembler.Relation) error

	// DeleteRelations 仅删除指定关系。
	DeleteRelations(ctx context.Context, db string, rels []assembler.Relation) error

	// DeleteByURIs 按 URI 删除节点 + DETACH DELETE 关联关系。
	DeleteByURIs(ctx context.Context, db string, uris []string) error

	// === 查询 ===

	// Query 执行 Cypher 查询（驱动层自动注入 $_db；PGMemoryGraph 返回 ErrCypherUnsupportedInPGMemory）。
	Query(ctx context.Context, db string, cypher string, params map[string]any) ([]map[string]any, error)

	// BuildCypher 预览生成的 Cypher 语句（不执行），用于测试/audit/调试。
	// action: "create", "upsert", "delete", "delete_relations"
	BuildCypher(action string, db string, nodes []assembler.Node, rels []assembler.Relation, uris []string) (string, map[string]any)

	// === 强类型语义查询 ===

	// GetNodeByURI 按 URI 精确查询单个节点；未找到返回 (nil, nil)。
	GetNodeByURI(ctx context.Context, db string, uri string) (*assembler.Node, error)

	// ListNodes 按标签（支持完整继承链，空字符串返回全部节点）查询节点并按 URI 升序排序；
	// limit <= 0 表示返回 offset 后的全量节点不截断；同时返回匹配总数。
	ListNodes(ctx context.Context, db string, label string, offset, limit int) ([]assembler.Node, int, error)

	// GetNeighbors 查询指定节点的一跳邻居；direction 取值 DirectionOut/DirectionIn/DirectionBoth（默认 DirectionBoth）。
	GetNeighbors(ctx context.Context, db string, uri string, relTypes []string, direction string) ([]NeighborEdge, error)

	// GetFullGraph 读取指定逻辑 DB 的完整节点与关系图模型。
	GetFullGraph(ctx context.Context, db string) (*assembler.GraphModel, error)

	// DiffDBs 对比两个逻辑 DB（dbA 为旧基线，dbB 为新目标），返回节点与关系的属性级差异。
	DiffDBs(ctx context.Context, dbA, dbB string) (*GraphDiff, error)

	// === 逻辑 DB 管理 ===

	// ClearDB 清空指定逻辑 DB 的所有数据。
	ClearDB(ctx context.Context, db string) error

	// CloneDB 用 from 的完整副本替换 to 的全部数据，from 保持不变。
	// 两个驱动语义一致：替换失败或被取消时 to 保持不变，from 为空时 to 被清空，from 与 to 相同时为空操作。
	CloneDB(ctx context.Context, from, to string) error

	// ListDBs 列出所有逻辑 DB。
	ListDBs(ctx context.Context) ([]string, error)

	// HasDB 判断逻辑 DB 是否存在数据。
	HasDB(ctx context.Context, db string) (bool, error)

	// === 索引管理 ===

	// EnsureIndexes 创建 (_db, uri) 复合索引（幂等）。
	EnsureIndexes(ctx context.Context, labels []string) error
}
