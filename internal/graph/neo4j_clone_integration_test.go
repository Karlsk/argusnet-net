//go:build integration

package graph

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/neo4j/neo4j-go-driver/v5/neo4j"
	"github.com/stretchr/testify/require"
	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

// errCloneStatement 是注入到写事务中的语句失败。
var errCloneStatement = errors.New("injected statement failure")

// cloneFaultDriver 把 fault 交给写事务的每一条语句：语句执行前调用，run 为 1 起的语句序号，
// 返回错误即让该条语句失败，返回 nil 则照常执行，用来在真实 Neo4j 上验证替换中途失败或取消后的回滚。
type cloneFaultDriver struct {
	neo4j.DriverWithContext
	fault func(run int) error
}

func (d cloneFaultDriver) NewSession(ctx context.Context, cfg neo4j.SessionConfig) neo4j.SessionWithContext {
	return &cloneFaultSession{SessionWithContext: d.DriverWithContext.NewSession(ctx, cfg), fault: d.fault}
}

type cloneFaultSession struct {
	neo4j.SessionWithContext
	fault func(run int) error
}

func (s *cloneFaultSession) ExecuteWrite(ctx context.Context, work neo4j.ManagedTransactionWork, fns ...func(*neo4j.TransactionConfig)) (any, error) {
	return s.SessionWithContext.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		return work(&cloneFaultTx{ManagedTransaction: tx, fault: s.fault})
	}, fns...)
}

type cloneFaultTx struct {
	neo4j.ManagedTransaction
	run   int
	fault func(run int) error
}

func (tx *cloneFaultTx) Run(ctx context.Context, cypher string, args map[string]any) (neo4j.ResultWithContext, error) {
	tx.run++
	if tx.fault != nil {
		if err := tx.fault(tx.run); err != nil {
			return nil, err
		}
	}
	return tx.ManagedTransaction.Run(ctx, cypher, args)
}

// failAtStatement 返回只在第 n 条语句处注入失败的故障函数。
func failAtStatement(n int) func(int) error {
	return func(run int) error {
		if run == n {
			return errCloneStatement
		}
		return nil
	}
}

// readGraph 读取逻辑 DB 并做顺序归一（节点按 URI、标签与关系统一排序），便于整体比对。
func readGraph(t *testing.T, g *neo4jClient, db string) *assembler.GraphModel {
	t.Helper()
	m, err := g.GetFullGraph(t.Context(), db)
	require.NoError(t, err)
	for i := range m.Nodes {
		slices.Sort(m.Nodes[i].Labels)
	}
	for i := range m.Relations {
		if m.Relations[i].Props == nil {
			m.Relations[i].Props = map[string]any{}
		}
	}
	slices.SortFunc(m.Relations, func(a, b assembler.Relation) int {
		return strings.Compare(a.Type+"|"+a.From+"|"+a.To, b.Type+"|"+b.From+"|"+b.To)
	})
	return m
}

// TestNeoCloneIntegration 在真实 Neo4j 上验证 CloneDB 的替换语义：整体替换、失败回滚、取消安全与空源清空。
func TestNeoCloneIntegration(t *testing.T) {
	ctx := t.Context()
	g := newNeoIntegrationClient(t)

	oldNodes := []assembler.Node{{Labels: []string{"Device"}, URI: "old:1"}}
	source := &assembler.GraphModel{
		Nodes: []assembler.Node{
			{Labels: []string{"Resource", "Device"}, URI: "device:a",
				Props: map[string]any{"hostname": "r1", "rank": 3, "ratio": 0.5, "up": true}},
			{Labels: []string{"Interface"}, URI: "iface:a/1",
				Props: map[string]any{"ips": []any{"10.0.0.1", "10.0.0.2"}}},
		},
		Relations: []assembler.Relation{
			{Type: "HAS_INTERFACE", From: "device:a", To: "iface:a/1", Props: map[string]any{"slot": 7}},
		},
	}
	require.NoError(t, g.ReplaceGraph(ctx, "default", oldNodes, nil))
	require.NoError(t, g.ReplaceGraph(ctx, "src", source.Nodes, source.Relations))
	srcBefore := readGraph(t, g, "src")

	// 1) 整体替换：目标与源一致，源保持不变
	require.NoError(t, g.CloneDB(ctx, "src", "default"))
	require.Equal(t, srcBefore, readGraph(t, g, "default"))
	require.Equal(t, srcBefore, readGraph(t, g, "src"))

	// 2) DETACH DELETE 已执行后第 2 条语句失败：事务回滚，目标保持替换前的内容
	require.NoError(t, g.ReplaceGraph(ctx, "default", oldNodes, nil))
	baseline := readGraph(t, g, "default")
	failing := &neo4jClient{driver: cloneFaultDriver{DriverWithContext: g.driver, fault: failAtStatement(2)}}
	require.ErrorIs(t, failing.CloneDB(ctx, "src", "default"), errCloneStatement)
	require.Equal(t, baseline, readGraph(t, g, "default"))

	// 3) DETACH DELETE 已执行后请求被取消：事务未提交即丢弃，目标同样保持不变。
	// 驱动的取消错误不实现 Unwrap，errors.Is 认不出 context.Canceled，因此只断言出错与目标不变。
	canceled, cancel := context.WithCancel(ctx)
	defer cancel()
	canceling := &neo4jClient{driver: cloneFaultDriver{DriverWithContext: g.driver, fault: func(run int) error {
		if run == 2 {
			cancel()
		}
		return nil
	}}}
	require.Error(t, canceling.CloneDB(canceled, "src", "default"))
	require.Equal(t, baseline, readGraph(t, g, "default"))

	// 4) 调用前上下文已取消：读源即失败，不产生任何写入
	canceledBefore, cancelBefore := context.WithCancel(ctx)
	cancelBefore()
	require.Error(t, g.CloneDB(canceledBefore, "src", "default"))
	require.Equal(t, baseline, readGraph(t, g, "default"))

	// 5) 源与目标相同：空操作
	require.NoError(t, g.CloneDB(ctx, "default", "default"))
	require.Equal(t, baseline, readGraph(t, g, "default"))

	// 6) 源为空：目标被清空
	require.NoError(t, g.CloneDB(ctx, "no-such-snapshot", "default"))
	require.Empty(t, readGraph(t, g, "default").Nodes)

	// 7) 失败、取消与清空之后连接池仍可用，再次替换成功
	require.NoError(t, g.CloneDB(ctx, "src", "default"))
	require.Equal(t, srcBefore, readGraph(t, g, "default"))
}
