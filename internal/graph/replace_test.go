package graph

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

func TestReplaceGraphMemory(t *testing.T) {
	ctx := t.Context()
	g, err := newPGMemoryGraphWithStore(ctx, nil, 2)
	require.NoError(t, err)
	nodes := []assembler.Node{{Labels: []string{"Resource", "Device"}, URI: "a"}, {Labels: []string{"Device"}, URI: "b"}}
	rels := []assembler.Relation{{From: "a", To: "b", Type: "LINK"}}
	for _, db := range []string{"default", "snapshot"} {
		require.NoError(t, g.ReplaceGraph(ctx, db, nodes, rels))
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	require.ErrorIs(t, g.ReplaceGraph(canceled, "default", nil, nil), context.Canceled)
	require.NoError(t, g.ReplaceGraph(ctx, "default", nodes[1:], nil))
	_, n, e := g.ListNodes(ctx, "default", "Resource", 0, 0)
	require.NoError(t, e)
	require.Zero(t, n)
	m, e := g.GetFullGraph(ctx, "default")
	require.NoError(t, e)
	require.Len(t, m.Nodes, 1)
	require.Empty(t, m.Relations)
	require.NoError(t, g.ReplaceGraph(ctx, "default", nil, nil))
	m, e = g.GetFullGraph(ctx, "snapshot")
	require.NoError(t, e)
	require.Len(t, m.Relations, 1)
}
