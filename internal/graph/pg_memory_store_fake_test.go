package graph

import (
	"context"
	"encoding/json"
	"maps"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// memStore 是 PostgreSQL 的有状态替身：事务内的改动先暂存，提交时原子发布。
// 属性一律经 JSON 往返保存，模拟 JSONB 重载后的类型（数值变 float64、切片变 []any）。
type memStore struct {
	mu       sync.Mutex
	dbs      map[string]*memStoreDB
	fault    storeFault
	commitFn func()
	loads    map[string]int
}

// storeFault 注入到下一个开启的事务，触发一次后失效。
type storeFault struct {
	step  string // begin / stmt / copy / commit（服务端已回滚）/ unknown（服务端已提交但客户端收到错误）
	after int    // stmt：先放行的语句条数，用于模拟批次执行到一半失败
	err   error
}

type memStoreDB struct {
	nodes map[string]memStoreNode
	rels  map[relKey]map[string]any
}

type memStoreNode struct {
	label  string
	labels []string
	props  map[string]any
}

func newMemStore() *memStore {
	return &memStore{dbs: map[string]*memStoreDB{}, loads: map[string]int{}}
}

func newMemStoreDB() *memStoreDB {
	return &memStoreDB{nodes: map[string]memStoreNode{}, rels: map[relKey]map[string]any{}}
}

func (db *memStoreDB) hasData() bool {
	return len(db.nodes) > 0 || len(db.rels) > 0
}

// failNext 让下一个事务在指定步骤失败；after 为 stmt 步骤先放行的语句条数。
func (s *memStore) failNext(step string, after int, err error) {
	s.mu.Lock()
	s.fault = storeFault{step: step, after: after, err: err}
	s.mu.Unlock()
}

// blockNextCommit 让下一个事务的提交停在下发 COMMIT 之前（先调用 onEnter），直到 release 关闭；
// 用于模拟持锁期间耗时的 PG 事务。
func (s *memStore) blockNextCommit(onEnter func(), release <-chan struct{}) {
	s.mu.Lock()
	s.commitFn = func() {
		s.mu.Lock()
		s.commitFn = nil
		s.mu.Unlock()
		onEnter()
		<-release
	}
	s.mu.Unlock()
}

// loadCount 返回某个逻辑 DB 被从存储读入内存的次数。
func (s *memStore) loadCount(db string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loads[db]
}

// forget 丢弃存储中的逻辑 DB，用于确认驱动不额外持有已淘汰图的引用。
func (s *memStore) forget(db string) {
	s.mu.Lock()
	delete(s.dbs, db)
	s.mu.Unlock()
}

func (s *memStore) Ping(ctx context.Context) error {
	return ctx.Err()
}

func (s *memStore) Begin(ctx context.Context) (pgTx, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	fault := s.fault
	s.fault = storeFault{}
	s.mu.Unlock()
	if fault.step == "begin" {
		return nil, fault.err
	}
	return &memTx{store: s, fault: fault, staged: map[string]*memStoreDB{}}, nil
}

func (s *memStore) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	switch {
	case strings.Contains(sql, "SELECT DISTINCT db_name"):
		var rows [][]any
		for name, db := range s.dbs {
			if db.hasData() {
				rows = append(rows, []any{name})
			}
		}
		return &fakeRows{data: rows}, nil
	case strings.Contains(sql, "FROM graph_nodes"):
		db := args[0].(string)
		s.loads[db]++
		var rows [][]any
		for uri, n := range s.db(db).nodes {
			rows = append(rows, []any{uri, n.label, n.labels, storeJSON(n.props)})
		}
		return &fakeRows{data: rows}, nil
	case strings.Contains(sql, "FROM graph_relations"):
		var rows [][]any
		for k, props := range s.db(args[0].(string)).rels {
			rows = append(rows, []any{k.Type, k.From, k.To, storeJSON(props)})
		}
		return &fakeRows{data: rows}, nil
	}
	panic("memStore: unexpected query: " + sql)
}

func (s *memStore) QueryRow(_ context.Context, _ string, args ...any) pgx.Row {
	s.mu.Lock()
	db := s.dbs[args[0].(string)]
	has := db != nil && db.hasData()
	s.mu.Unlock()
	return &fakeRow{scanFn: func(dest ...any) error {
		*(dest[0].(*bool)) = has
		return nil
	}}
}

// 调用方须持有 s.mu。
func (s *memStore) db(name string) *memStoreDB {
	db := s.dbs[name]
	if db == nil {
		db = newMemStoreDB()
		s.dbs[name] = db
	}
	return db
}

type memTx struct {
	store   *memStore
	fault   storeFault
	staged  map[string]*memStoreDB
	aborted error // 首条失败语句的错误；真实事务进入 aborted 状态后后续语句一律失败
}

// stage 返回逻辑 DB 的可写副本；首次访问时浅拷贝已提交状态（内部值只替换、不原地修改）。
func (t *memTx) stage(name string) *memStoreDB {
	if staged, ok := t.staged[name]; ok {
		return staged
	}
	t.store.mu.Lock()
	src := t.store.dbs[name]
	t.store.mu.Unlock()
	staged := newMemStoreDB()
	if src != nil {
		staged.nodes = maps.Clone(src.nodes)
		staged.rels = maps.Clone(src.rels)
	}
	t.staged[name] = staged
	return staged
}

func (t *memTx) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if err := ctx.Err(); err != nil {
		return pgconn.CommandTag{}, err
	}
	if t.aborted != nil {
		return pgconn.CommandTag{}, t.aborted
	}
	if t.fault.step == "stmt" {
		if t.fault.after > 0 {
			t.fault.after--
		} else {
			t.aborted = t.fault.err
			return pgconn.CommandTag{}, t.aborted
		}
	}
	name := args[0].(string)
	db := t.stage(name)

	switch {
	case strings.HasPrefix(sql, "DELETE FROM graph_relations WHERE db_name = $1 AND rel_type"):
		delete(db.rels, relKey{Type: args[1].(string), From: args[2].(string), To: args[3].(string)})
	case strings.HasPrefix(sql, "DELETE FROM graph_relations WHERE db_name = $1 AND (from_uri"):
		uris := storeURISet(args[1])
		for k := range db.rels {
			if uris[k.From] || uris[k.To] {
				delete(db.rels, k)
			}
		}
	case strings.HasPrefix(sql, "DELETE FROM graph_nodes WHERE db_name = $1 AND uri"):
		for uri := range storeURISet(args[1]) {
			delete(db.nodes, uri)
		}
	case sql == "DELETE FROM graph_relations WHERE db_name = $1":
		db.rels = map[relKey]map[string]any{}
	case sql == "DELETE FROM graph_nodes WHERE db_name = $1":
		db.nodes = map[string]memStoreNode{}
	case strings.Contains(sql, "INSERT INTO graph_nodes"):
		if strings.Contains(sql, "SELECT $2,") {
			t.stage(args[1].(string)).nodes = maps.Clone(t.stage(name).nodes)
		} else {
			db.nodes[args[1].(string)] = t.upsertedNode(db, args)
		}
	case strings.Contains(sql, "INSERT INTO graph_relations"):
		if strings.Contains(sql, "SELECT $2,") {
			t.stage(args[1].(string)).rels = maps.Clone(t.stage(name).rels)
		} else {
			key := relKey{Type: args[1].(string), From: args[2].(string), To: args[3].(string)}
			props := storeProps(args[4])
			if prev, ok := db.rels[key]; ok {
				merged := maps.Clone(prev)
				maps.Copy(merged, props)
				props = merged
			}
			db.rels[key] = props
		}
	default:
		panic("memStore: unexpected statement: " + sql)
	}
	return pgconn.CommandTag{}, nil
}

// upsertedNode 模拟 ON CONFLICT DO UPDATE：非空才替换 label/labels，属性按键合并。
func (t *memTx) upsertedNode(db *memStoreDB, args []any) memStoreNode {
	uri := args[1].(string)
	next := memStoreNode{props: storeProps(args[4])}
	if prev, ok := db.nodes[uri]; ok {
		next.label, next.labels = prev.label, prev.labels
		next.props = maps.Clone(prev.props)
		maps.Copy(next.props, storeProps(args[4]))
	}
	if label := args[2].(string); label != "" {
		next.label = label
	}
	if labels := args[3].([]string); len(labels) > 0 {
		next.labels = labels
	}
	return next
}

func (t *memTx) CopyFrom(ctx context.Context, table pgx.Identifier, _ []string, rows pgx.CopyFromSource) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if t.aborted != nil {
		return 0, t.aborted
	}
	// CopyFrom 视作一条语句：stmt 故障参与放行计数，copy 故障必定失败
	if t.fault.step == "copy" || (t.fault.step == "stmt" && t.fault.after == 0) {
		t.aborted = t.fault.err
		return 0, t.aborted
	}
	if t.fault.step == "stmt" {
		t.fault.after--
	}
	var count int64
	for rows.Next() {
		vals, err := rows.Values()
		if err != nil {
			return count, err
		}
		db := t.stage(vals[0].(string))
		if table[0] == "graph_nodes" {
			db.nodes[vals[1].(string)] = memStoreNode{
				label:  vals[2].(string),
				labels: append([]string(nil), vals[3].([]string)...),
				props:  storeProps(vals[4]),
			}
		} else {
			db.rels[relKey{Type: vals[1].(string), From: vals[2].(string), To: vals[3].(string)}] = storeProps(vals[4])
		}
		count++
	}
	return count, rows.Err()
}

func (t *memTx) Commit(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	t.store.mu.Lock()
	hook := t.store.commitFn
	t.store.mu.Unlock()
	if hook != nil {
		hook()
	}
	if t.aborted != nil {
		return t.aborted
	}
	if t.fault.step == "commit" {
		return t.fault.err // 服务端已回滚
	}
	t.store.mu.Lock()
	for name, db := range t.staged {
		t.store.dbs[name] = db
	}
	t.store.mu.Unlock()
	if t.fault.step == "unknown" {
		return t.fault.err // 服务端已提交，但客户端收到错误
	}
	return nil
}

func (t *memTx) Rollback(_ context.Context) error { return nil }

func storeURISet(arg any) map[string]bool {
	set := map[string]bool{}
	for _, uri := range arg.([]string) {
		set[uri] = true
	}
	return set
}

func storeJSON(props map[string]any) []byte {
	if len(props) == 0 {
		return []byte("{}")
	}
	raw, err := json.Marshal(props)
	if err != nil {
		panic("memStore: marshal props: " + err.Error())
	}
	return raw
}

// storeProps 接受 []byte 或 string 形式的 JSON 文本；与 JSONB 一样保留数值原文，不做浮点转换。
func storeProps(arg any) map[string]any {
	var text string
	switch v := arg.(type) {
	case string:
		text = v
	case []byte:
		text = string(v)
	}
	props := map[string]any{}
	if text != "" {
		dec := json.NewDecoder(strings.NewReader(text))
		dec.UseNumber()
		if err := dec.Decode(&props); err != nil {
			panic("memStore: unmarshal props: " + err.Error())
		}
	}
	if props == nil {
		props = map[string]any{}
	}
	return props
}
