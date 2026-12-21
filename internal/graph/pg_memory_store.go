// Package graph 封装图数据库驱动层。
// pg_memory_store.go 封装 PGMemoryGraph 的 PostgreSQL 17 事务持久化读写与 JSONB 编解码。
package graph

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

type pgTx interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	CopyFrom(ctx context.Context, tableName pgx.Identifier, columnNames []string, rowSrc pgx.CopyFromSource) (int64, error)
	Commit(ctx context.Context) error
	Rollback(ctx context.Context) error
}

type pgStore interface {
	Ping(ctx context.Context) error
	Begin(ctx context.Context) (pgTx, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

type pgxPoolStore struct {
	pool *pgxpool.Pool
}

// errCommitOutcomeUnknown 表示提交结果无法确认（连接中断、上下文取消等）：PG 侧可能已经提交。
// 调用方必须让相关逻辑库的内存图失效，改为下次访问时重新加载，不能继续提供提交前的旧内容。
var errCommitOutcomeUnknown = errors.New("commit outcome unknown")

// commitTx 提交写事务并区分两类提交失败：服务端明确回滚（事务已中止、提交被拒绝）可以安全保留内存图；
// 其余提交错误一律按"结果未知"处理，带上 errCommitOutcomeUnknown 供调用方识别。
func commitTx(ctx context.Context, tx pgTx, op string) error {
	err := tx.Commit(ctx)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, pgx.ErrTxCommitRollback), errors.As(err, new(*pgconn.PgError)):
		return fmt.Errorf("commit %s tx: %w", op, err)
	default:
		return fmt.Errorf("commit %s tx: %w: %w", op, errCommitOutcomeUnknown, err)
	}
}

func (p *pgxPoolStore) Ping(ctx context.Context) error {
	return p.pool.Ping(ctx)
}

func (p *pgxPoolStore) Begin(ctx context.Context) (pgTx, error) {
	return p.pool.Begin(ctx)
}

func (p *pgxPoolStore) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	return p.pool.Query(ctx, sql, args...)
}

func (p *pgxPoolStore) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	return p.pool.QueryRow(ctx, sql, args...)
}

func (g *pgMemoryGraph) loadDBFromPG(ctx context.Context, db string) (*memDB, error) {
	mdb := newMemDB()

	nodeRows, err := g.store.Query(ctx,
		`SELECT uri, label, labels, props_jsonb FROM graph_nodes WHERE db_name = $1`,
		db,
	)
	if err != nil {
		return nil, fmt.Errorf("query graph_nodes for %q: %w", db, err)
	}
	defer nodeRows.Close()

	for nodeRows.Next() {
		var uri, label string
		var labels []string
		var rawProps []byte
		if err := nodeRows.Scan(&uri, &label, &labels, &rawProps); err != nil {
			return nil, fmt.Errorf("scan graph_nodes for %q: %w", db, err)
		}
		if len(labels) == 0 && label != "" {
			labels = []string{label}
		}
		props, err := unmarshalProps(rawProps)
		if err != nil {
			return nil, fmt.Errorf("unmarshal node props %q: %w", uri, err)
		}
		mdb.putNode(assembler.Node{
			Labels: labels,
			URI:    uri,
			Props:  props,
		})
	}
	if err := nodeRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate graph_nodes for %q: %w", db, err)
	}

	relRows, err := g.store.Query(ctx,
		`SELECT rel_type, from_uri, to_uri, props_jsonb FROM graph_relations WHERE db_name = $1`,
		db,
	)
	if err != nil {
		return nil, fmt.Errorf("query graph_relations for %q: %w", db, err)
	}
	defer relRows.Close()

	for relRows.Next() {
		var relType, fromURI, toURI string
		var rawProps []byte
		if err := relRows.Scan(&relType, &fromURI, &toURI, &rawProps); err != nil {
			return nil, fmt.Errorf("scan graph_relations for %q: %w", db, err)
		}
		props, err := unmarshalProps(rawProps)
		if err != nil {
			return nil, fmt.Errorf("unmarshal rel props %s:%s->%s: %w", relType, fromURI, toURI, err)
		}
		mdb.putRelation(assembler.Relation{
			Type:  relType,
			From:  fromURI,
			To:    toURI,
			Props: props,
		})
	}
	if err := relRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate graph_relations for %q: %w", db, err)
	}

	return mdb, nil
}

func (g *pgMemoryGraph) pgBulkCreate(ctx context.Context, db string, nodes []assembler.Node, rels []assembler.Relation) error {
	tx, err := g.store.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin bulk create tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// 幂等清理目标逻辑 DB 的历史残留行，防止旧 YAML 重载或并发恢复触发 graph_nodes_pkey (23505) 主键冲突
	if _, err := tx.Exec(ctx, `DELETE FROM graph_relations WHERE db_name = $1`, db); err != nil {
		return fmt.Errorf("clear graph_relations before bulk create: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM graph_nodes WHERE db_name = $1`, db); err != nil {
		return fmt.Errorf("clear graph_nodes before bulk create: %w", err)
	}

	if len(nodes) > 0 {
		// 对同一批写入按 URI 去重（保留最后一条），兼容历史 Neo4j 导出的 YAML 快照偶发重复节点
		seenNodes := make(map[string]int, len(nodes))
		dedupNodes := make([]assembler.Node, 0, len(nodes))
		for _, n := range nodes {
			if idx, dup := seenNodes[n.URI]; dup {
				dedupNodes[idx] = n
				continue
			}
			seenNodes[n.URI] = len(dedupNodes)
			dedupNodes = append(dedupNodes, n)
		}

		nodeRows := make([][]any, 0, len(dedupNodes))
		for _, n := range dedupNodes {
			propsJSON, err := marshalProps(n.Props)
			if err != nil {
				return fmt.Errorf("marshal node props %q: %w", n.URI, err)
			}
			labels := n.Labels
			if labels == nil {
				labels = []string{}
			}
			nodeRows = append(nodeRows, []any{db, n.URI, n.MostSpecificLabel(), labels, propsJSON})
		}
		if _, err := tx.CopyFrom(
			ctx,
			pgx.Identifier{"graph_nodes"},
			[]string{"db_name", "uri", "label", "labels", "props_jsonb"},
			pgx.CopyFromRows(nodeRows),
		); err != nil {
			return fmt.Errorf("copy graph_nodes: %w", err)
		}
	}

	if len(rels) > 0 {
		// 对同一批关系按 (Type, From, To) 去重，防止历史 Neo4j 导出的重复关系触发 graph_relations_pkey 冲突
		type relKey struct {
			typ, from, to string
		}
		seenRels := make(map[relKey]int, len(rels))
		dedupRels := make([]assembler.Relation, 0, len(rels))
		for _, r := range rels {
			k := relKey{typ: r.Type, from: r.From, to: r.To}
			if idx, dup := seenRels[k]; dup {
				dedupRels[idx] = r
				continue
			}
			seenRels[k] = len(dedupRels)
			dedupRels = append(dedupRels, r)
		}

		relRows := make([][]any, 0, len(dedupRels))
		for _, r := range dedupRels {
			propsJSON, err := marshalProps(r.Props)
			if err != nil {
				return fmt.Errorf("marshal rel props %s:%s->%s: %w", r.Type, r.From, r.To, err)
			}
			relRows = append(relRows, []any{db, r.Type, r.From, r.To, propsJSON})
		}
		if _, err := tx.CopyFrom(
			ctx,
			pgx.Identifier{"graph_relations"},
			[]string{"db_name", "rel_type", "from_uri", "to_uri", "props_jsonb"},
			pgx.CopyFromRows(relRows),
		); err != nil {
			return fmt.Errorf("copy graph_relations: %w", err)
		}
	}

	return commitTx(ctx, tx, "bulk create")
}

func (g *pgMemoryGraph) pgUpsert(ctx context.Context, db string, nodes []assembler.Node, rels []assembler.Relation) error {
	tx, err := g.store.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin upsert tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	const upsertNodeSQL = `
INSERT INTO graph_nodes (db_name, uri, label, labels, props_jsonb, updated_at)
VALUES ($1, $2, $3, $4, $5::jsonb, CURRENT_TIMESTAMP(3))
ON CONFLICT (db_name, uri) DO UPDATE
SET label = CASE WHEN EXCLUDED.label <> '' THEN EXCLUDED.label ELSE graph_nodes.label END,
    labels = CASE WHEN cardinality(EXCLUDED.labels) > 0 THEN EXCLUDED.labels ELSE graph_nodes.labels END,
    props_jsonb = graph_nodes.props_jsonb || EXCLUDED.props_jsonb,
    updated_at = CURRENT_TIMESTAMP(3)`

	for _, n := range nodes {
		propsJSON, err := marshalProps(n.Props)
		if err != nil {
			return fmt.Errorf("marshal upsert node props %q: %w", n.URI, err)
		}
		labels := n.Labels
		if labels == nil {
			labels = []string{}
		}
		if _, err := tx.Exec(ctx, upsertNodeSQL, db, n.URI, n.MostSpecificLabel(), labels, string(propsJSON)); err != nil {
			return fmt.Errorf("upsert node %q: %w", n.URI, err)
		}
	}

	const upsertRelSQL = `
INSERT INTO graph_relations (db_name, rel_type, from_uri, to_uri, props_jsonb, updated_at)
VALUES ($1, $2, $3, $4, $5::jsonb, CURRENT_TIMESTAMP(3))
ON CONFLICT (db_name, rel_type, from_uri, to_uri) DO UPDATE
SET props_jsonb = graph_relations.props_jsonb || EXCLUDED.props_jsonb,
    updated_at = CURRENT_TIMESTAMP(3)`

	for _, r := range rels {
		propsJSON, err := marshalProps(r.Props)
		if err != nil {
			return fmt.Errorf("marshal upsert rel props %s:%s->%s: %w", r.Type, r.From, r.To, err)
		}
		if _, err := tx.Exec(ctx, upsertRelSQL, db, r.Type, r.From, r.To, string(propsJSON)); err != nil {
			return fmt.Errorf("upsert relation %s:%s->%s: %w", r.Type, r.From, r.To, err)
		}
	}

	return commitTx(ctx, tx, "upsert")
}

func (g *pgMemoryGraph) pgDeleteRelations(ctx context.Context, db string, rels []assembler.Relation) error {
	tx, err := g.store.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin delete relations tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	const delRelSQL = `DELETE FROM graph_relations WHERE db_name = $1 AND rel_type = $2 AND from_uri = $3 AND to_uri = $4`
	for _, r := range rels {
		if _, err := tx.Exec(ctx, delRelSQL, db, r.Type, r.From, r.To); err != nil {
			return fmt.Errorf("delete relation %s:%s->%s: %w", r.Type, r.From, r.To, err)
		}
	}

	return commitTx(ctx, tx, "delete relations")
}

func (g *pgMemoryGraph) pgDeleteByURIs(ctx context.Context, db string, uris []string) error {
	tx, err := g.store.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin delete by uris tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx,
		`DELETE FROM graph_relations WHERE db_name = $1 AND (from_uri = ANY($2) OR to_uri = ANY($2))`,
		db, uris,
	); err != nil {
		return fmt.Errorf("delete incident relations: %w", err)
	}
	if _, err := tx.Exec(ctx,
		`DELETE FROM graph_nodes WHERE db_name = $1 AND uri = ANY($2)`,
		db, uris,
	); err != nil {
		return fmt.Errorf("delete nodes by uris: %w", err)
	}

	return commitTx(ctx, tx, "delete by uris")
}

func (g *pgMemoryGraph) pgClearDB(ctx context.Context, db string) error {
	tx, err := g.store.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin clear db tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `DELETE FROM graph_relations WHERE db_name = $1`, db); err != nil {
		return fmt.Errorf("clear graph_relations %q: %w", db, err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM graph_nodes WHERE db_name = $1`, db); err != nil {
		return fmt.Errorf("clear graph_nodes %q: %w", db, err)
	}

	return commitTx(ctx, tx, "clear db")
}

func (g *pgMemoryGraph) pgCloneDB(ctx context.Context, from, to string) error {
	if from == to {
		return nil
	}

	tx, err := g.store.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin clone db tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `DELETE FROM graph_relations WHERE db_name = $1`, to); err != nil {
		return fmt.Errorf("clone clear target relations %q: %w", to, err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM graph_nodes WHERE db_name = $1`, to); err != nil {
		return fmt.Errorf("clone clear target nodes %q: %w", to, err)
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO graph_nodes (db_name, uri, label, labels, props_jsonb, updated_at)
SELECT $2, uri, label, labels, props_jsonb, CURRENT_TIMESTAMP(3)
FROM graph_nodes WHERE db_name = $1`, from, to); err != nil {
		return fmt.Errorf("clone copy nodes %q->%q: %w", from, to, err)
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO graph_relations (db_name, rel_type, from_uri, to_uri, props_jsonb, updated_at)
SELECT $2, rel_type, from_uri, to_uri, props_jsonb, CURRENT_TIMESTAMP(3)
FROM graph_relations WHERE db_name = $1`, from, to); err != nil {
		return fmt.Errorf("clone copy relations %q->%q: %w", from, to, err)
	}

	return commitTx(ctx, tx, "clone db")
}

func marshalProps(props map[string]any) ([]byte, error) {
	cleaned := cloneProps(props)
	if len(cleaned) == 0 {
		return []byte("{}"), nil
	}
	return json.Marshal(cleaned)
}

func unmarshalProps(raw []byte) (map[string]any, error) {
	if len(raw) == 0 {
		return map[string]any{}, nil
	}
	// 以 json.Number 读取数值原文，避免默认的 float64 解码让超过 2^53 的整数失真
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, err
	}
	if m == nil {
		return map[string]any{}, nil
	}
	delete(m, "_db")
	for k, v := range m {
		decoded, err := DecodeJSONNumbers(v)
		if err != nil {
			return nil, fmt.Errorf("property %q: %w", k, err)
		}
		m[k] = decoded
	}
	return m, nil
}
