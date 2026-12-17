package graph

import (
	"context"
	"errors"
	"testing"

	"github.com/neo4j/neo4j-go-driver/v5/neo4j"
	"github.com/stretchr/testify/require"
	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

func TestNeoReplaceBatches(t *testing.T) {
	nodes := []assembler.Node{{Labels: []string{"Device"}, URI: "a"}, {Labels: []string{"Device"}, URI: "b"}}
	rels := []assembler.Relation{{From: "a", To: "b", Type: "LINK", Props: map[string]any{"slot": 1}}}
	stop := errors.New("batch failed")
	for fail := 1; fail <= 4; fail++ {
		calls := 0
		err := replaceBatches("test", nodes, rels, func(q string, args map[string]any) error {
			calls++
			require.Equal(t, "test", args["_db"])
			require.Contains(t, q, "$_db")
			if calls == 3 {
				require.Contains(t, q, "r.props")
			}
			if calls == fail {
				return stop
			}
			return nil
		})
		if fail <= 3 {
			require.ErrorIs(t, err, stop)
			require.Equal(t, fail, calls)
		} else {
			require.NoError(t, err)
			require.Equal(t, 3, calls)
		}
	}
}

type replacementDriver struct {
	neo4j.DriverWithContext
	s *replacementSession
}

func (d replacementDriver) NewSession(context.Context, neo4j.SessionConfig) neo4j.SessionWithContext {
	return d.s
}

type replacementSession struct {
	neo4j.SessionWithContext
	tx *replacementTx
}

func (s *replacementSession) Close(context.Context) error { return nil }
func (s *replacementSession) ExecuteWrite(_ context.Context, w neo4j.ManagedTransactionWork, _ ...func(*neo4j.TransactionConfig)) (any, error) {
	return w(s.tx)
}

type replacementTx struct {
	neo4j.ManagedTransaction
	failure int
}

func (tx *replacementTx) Run(_ context.Context, _ string, args map[string]any) (neo4j.ResultWithContext, error) {
	if tx.failure == 1 {
		return nil, context.Canceled
	}
	rows, _ := args["rows"].([]map[string]any)
	return replacementResult{n: len(rows), failure: tx.failure}, nil
}

type replacementResult struct {
	neo4j.ResultWithContext
	n, failure int
}

func (r replacementResult) Consume(context.Context) (neo4j.ResultSummary, error) {
	if r.failure == 2 {
		return nil, context.Canceled
	}
	if r.failure == 3 {
		r.n = 0
	}
	return replacementSummary{n: r.n}, nil
}

type replacementSummary struct {
	neo4j.ResultSummary
	n int
}

func (s replacementSummary) Counters() neo4j.Counters { return replacementCounts{n: s.n} }

type replacementCounts struct {
	neo4j.Counters
	n int
}

func (c replacementCounts) NodesCreated() int         { return c.n }
func (c replacementCounts) RelationshipsCreated() int { return 0 }
func TestNeoReplaceTransactions(t *testing.T) {
	for n := 0; n <= 3; n++ {
		tx := &replacementTx{failure: n}
		g := neo4jClient{driver: replacementDriver{s: &replacementSession{tx: tx}}}
		nodes := []assembler.Node{assembler.NewNode("Device", "device:a", nil)}
		e := g.ReplaceGraph(t.Context(), "default", nodes, nil)
		if n != 0 {
			require.Error(t, e)
			continue
		}
		require.NoError(t, e)
		require.Error(t, g.ReplaceGraph(t.Context(), "default", []assembler.Node{assembler.NewNode("bad label", "x", nil)}, nil))
		require.Error(t, g.ReplaceGraph(t.Context(), "default", nodes, []assembler.Relation{{Type: "bad type"}}))
	}
}
