package graph

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/neo4j/neo4j-go-driver/v5/neo4j"
	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// CloneDB 写阶段 fakes：写阶段走 driver.NewSession（单事务），不经过 sessionFactory
// ---------------------------------------------------------------------------

// cloneWriteCall 记录克隆写事务中执行的一条语句及其参数。
type cloneWriteCall struct {
	cypher string
	args   map[string]any
}

// cloneWriteTx 模拟单个写事务：记录每条 Run，并让第 failAt 条（1 起）语句失败。
type cloneWriteTx struct {
	neo4j.ManagedTransaction
	calls  []cloneWriteCall
	failAt int
}

func (tx *cloneWriteTx) Run(_ context.Context, cypher string, args map[string]any) (neo4j.ResultWithContext, error) {
	tx.calls = append(tx.calls, cloneWriteCall{cypher: cypher, args: args})
	if tx.failAt == len(tx.calls) {
		return nil, context.Canceled
	}
	rows, _ := args["rows"].([]map[string]any)
	return replacementResult{n: len(rows)}, nil
}

// cloneWriteSession 模拟写会话，统计开启的写事务次数并记录是否关闭。
type cloneWriteSession struct {
	neo4j.SessionWithContext
	tx     *cloneWriteTx
	txs    int
	closed bool
}

func (s *cloneWriteSession) Close(context.Context) error {
	s.closed = true
	return nil
}

func (s *cloneWriteSession) ExecuteWrite(_ context.Context, work neo4j.ManagedTransactionWork, _ ...func(*neo4j.TransactionConfig)) (any, error) {
	s.txs++
	return work(s.tx)
}

// cloneWriteDriver 把写会话接到 cloneWriteSession 上。
type cloneWriteDriver struct {
	neo4j.DriverWithContext
	tx       *cloneWriteTx
	sessions []*cloneWriteSession
}

func (d *cloneWriteDriver) NewSession(context.Context, neo4j.SessionConfig) neo4j.SessionWithContext {
	s := &cloneWriteSession{tx: d.tx}
	d.sessions = append(d.sessions, s)
	return s
}

// ---------------------------------------------------------------------------
// CloneDB 读阶段：sessionFactory 返回 mockSession
// ---------------------------------------------------------------------------

// installCloneSource 让读阶段依次返回 results，并断言每次读取都落在源 DB from 上；
// 出现任何多余语句（例如事务外的自动提交写入）直接判失败。
func installCloneSource(t *testing.T, from string, results []*mockResult) *int {
	t.Helper()
	runs := 0
	withMockSessionFactory(t, &mockSession{
		runFn: func(_ context.Context, cypher string, params map[string]any, _ ...func(*neo4j.TransactionConfig)) (result, error) {
			idx := runs
			runs++
			require.Equal(t, from, params["_db"], "clone must read from the source db")
			require.Contains(t, cypher, "{_db: $_db}")
			if idx >= len(results) {
				t.Fatalf("unexpected statement outside the single write transaction: %s", cypher)
			}
			return results[idx], nil
		},
	})
	return &runs
}

func cloneNodeRow(labels []string, uri string, props map[string]any) *neo4j.Record {
	return &neo4j.Record{Keys: []string{"labels", "uri", "props"}, Values: []any{labels, uri, props}}
}

func cloneRelRow(typ, from, to string, props map[string]any) *neo4j.Record {
	return &neo4j.Record{Keys: []string{"type", "from", "to", "props"}, Values: []any{typ, from, to, props}}
}

// cloneFixtureResults 模拟源 DB snap-a：两个不同标签组的节点（属性带源库 _db）和一条带属性的关系。
func cloneFixtureResults() []*mockResult {
	return []*mockResult{
		{records: []*neo4j.Record{
			cloneNodeRow([]string{"Resource", "Device"}, "device:a", map[string]any{"hostname": "r1", "_db": "snap-a"}),
			cloneNodeRow([]string{"Interface"}, "iface:a/1", map[string]any{"status": "Up", "_db": "snap-a"}),
		}},
		{records: []*neo4j.Record{
			cloneRelRow("HAS_INTERFACE", "device:a", "iface:a/1", map[string]any{"slot": 1, "_db": "snap-a"}),
		}},
	}
}

// ---------------------------------------------------------------------------
// TestNeoCloneDB — CloneDB 用单事务把目标 DB 整体替换为源 DB 的副本
// ---------------------------------------------------------------------------

func TestNeoCloneDB_ReplacesTargetInOneTransaction(t *testing.T) {
	installCloneSource(t, "snap-a", cloneFixtureResults())
	d := &cloneWriteDriver{tx: &cloneWriteTx{}}
	c := &neo4jClient{driver: d}

	require.NoError(t, c.CloneDB(t.Context(), "snap-a", "default"))

	require.Len(t, d.sessions, 1, "clone must open exactly one write session")
	require.Equal(t, 1, d.sessions[0].txs, "all statements must share one write transaction")
	require.True(t, d.sessions[0].closed)
	calls := d.sessions[0].tx.calls
	require.Len(t, calls, 4, "1 delete + 2 node label groups + 1 relation type")
	require.Equal(t, "MATCH (n {_db: $_db}) DETACH DELETE n", calls[0].cypher, "target must be cleared first")

	// 按语句排序后整体比对：每条语句都指向目标库，行内属性不再带源库 _db，关系属性随关系一起复制。
	var got []string
	for _, call := range calls {
		require.Equal(t, "default", call.args["_db"], "every statement must target the destination db")
		got = append(got, fmt.Sprintf("%s %v", call.cypher, call.args["rows"]))
	}
	slices.Sort(got)
	require.Equal(t, []string{
		`MATCH (n {_db: $_db}) DETACH DELETE n <nil>`,
		`UNWIND $rows AS n CREATE (x:Interface {_db: $_db, uri: n.uri}) SET x += n.props [map[props:map[status:Up] uri:iface:a/1]]`,
		`UNWIND $rows AS n CREATE (x:Resource:Device {_db: $_db, uri: n.uri}) SET x += n.props [map[props:map[hostname:r1] uri:device:a]]`,
		`UNWIND $rows AS r MATCH (a {_db: $_db, uri: r.from}) MATCH (b {_db: $_db, uri: r.to}) CREATE (a)-[e:HAS_INTERFACE]->(b) SET e += r.props [map[from:device:a props:map[slot:1] to:iface:a/1]]`,
	}, got)
}

func TestNeoCloneDB_EmptySourceClearsTarget(t *testing.T) {
	installCloneSource(t, "snap-a", []*mockResult{{}, {}})
	d := &cloneWriteDriver{tx: &cloneWriteTx{}}
	c := &neo4jClient{driver: d}

	require.NoError(t, c.CloneDB(t.Context(), "snap-a", "default"))

	require.Len(t, d.sessions, 1)
	calls := d.sessions[0].tx.calls
	require.Len(t, calls, 1)
	require.Equal(t, "MATCH (n {_db: $_db}) DETACH DELETE n", calls[0].cypher)
	require.Equal(t, "default", calls[0].args["_db"])
}

func TestNeoCloneDB_SameDBIsNoop(t *testing.T) {
	runs := installCloneSource(t, "default", nil)
	d := &cloneWriteDriver{tx: &cloneWriteTx{}}
	c := &neo4jClient{driver: d}

	require.NoError(t, c.CloneDB(t.Context(), "default", "default"))

	require.Equal(t, 0, *runs, "cloning a db onto itself must not run any statement")
	require.Empty(t, d.sessions)
}

func TestNeoCloneDB_ReadFailureSkipsWrite(t *testing.T) {
	wantErr := errors.New("read failed")
	cases := map[string][]*mockResult{
		"node_query": {{err: wantErr}},
		"rel_query": {
			{records: []*neo4j.Record{cloneNodeRow([]string{"Device"}, "device:a", nil)}},
			{err: wantErr},
		},
	}
	for name, results := range cases {
		t.Run(name, func(t *testing.T) {
			installCloneSource(t, "snap-a", results)
			d := &cloneWriteDriver{tx: &cloneWriteTx{}}
			c := &neo4jClient{driver: d}

			err := c.CloneDB(t.Context(), "snap-a", "default")

			require.ErrorIs(t, err, wantErr)
			require.Empty(t, d.sessions, "a failed read must leave the target untouched")
		})
	}
}

func TestNeoCloneDB_WriteFailureIsWrapped(t *testing.T) {
	installCloneSource(t, "snap-a", cloneFixtureResults())
	// 第 1 条 DETACH DELETE 执行后，第 2 条节点批次失败
	d := &cloneWriteDriver{tx: &cloneWriteTx{failAt: 2}}
	c := &neo4jClient{driver: d}

	err := c.CloneDB(t.Context(), "snap-a", "default")

	require.ErrorIs(t, err, context.Canceled)
	require.Contains(t, err.Error(), `clone db "snap-a" -> "default"`)
	require.Len(t, d.sessions, 1)
	require.True(t, d.sessions[0].closed)
}
