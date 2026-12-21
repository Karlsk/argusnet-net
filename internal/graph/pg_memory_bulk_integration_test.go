//go:build integration

package graph_test

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

func TestBulkPublishPG17Reload(t *testing.T) {
	conn, cleanup := setupPG17(t)
	defer cleanup()
	ctx := t.Context()
	pool, err := repository.NewPGPool(ctx, repository.PGConfig{URL: conn, MaxConns: 3, MinConns: 1})
	require.NoError(t, err)
	defer pool.Close()
	require.NoError(t, repository.RunMigrations(pool))
	g, err := graph.NewPGMemoryGraph(ctx, pool, 2)
	require.NoError(t, err)
	nodes := []assembler.Node{
		{URI: "device:a", Labels: []string{"Device"}},
		{URI: "device:b", Labels: []string{"Device"}},
		{URI: "device:c", Labels: []string{"Device"}},
	}
	ab := assembler.Relation{Type: "LINK", From: nodes[0].URI, To: nodes[1].URI, Props: map[string]any{"id": "old"}}
	bc := assembler.Relation{Type: "LINK", From: nodes[1].URI, To: nodes[2].URI}
	require.NoError(t, g.BulkCreate(ctx, "default", nodes, []assembler.Relation{ab, bc}))
	last := assembler.Relation{Type: ab.Type, From: ab.From, To: ab.To, Props: map[string]any{"id": "new"}}
	require.NoError(t, g.BulkCreate(ctx, "default", nodes[:2], []assembler.Relation{ab, last}))
	hot, err := g.GetFullGraph(ctx, "default")
	require.NoError(t, err)
	require.Len(t, hot.Nodes, 2)
	require.Len(t, hot.Relations, 1)
	require.Equal(t, last.Props, hot.Relations[0].Props)

	// Fail after copying the nodes: the transaction must restore both tables.
	invalid := assembler.Relation{Type: strings.Repeat("X", 65), From: bc.From, To: bc.To}
	var pgErr *pgconn.PgError
	require.ErrorAs(t, g.BulkCreate(ctx, "default", nodes, []assembler.Relation{invalid}), &pgErr)
	require.Equal(t, "22001", pgErr.Code) // rel_type exceeds VARCHAR(64)
	after, err := g.GetFullGraph(ctx, "default")
	require.NoError(t, err)
	require.Equal(t, hot, after)
	reloaded, err := graph.NewPGMemoryGraph(ctx, pool, 2)
	require.NoError(t, err)
	cold, err := reloaded.GetFullGraph(ctx, "default")
	require.NoError(t, err)
	require.Equal(t, hot, cold)
}
