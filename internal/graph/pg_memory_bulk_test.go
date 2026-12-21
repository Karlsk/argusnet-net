package graph

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

func TestBulkPublishReplacesIndexes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		store pgStore
	}{
		{"memory", nil},
		{"persistent", &fakePGStore{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			g, err := newPGMemoryGraphWithStore(ctx, tc.store, 3)
			require.NoError(t, err)
			old := []assembler.Node{
				{URI: "a", Labels: []string{"Legacy"}, Props: map[string]any{"old": true}},
				{URI: "b", Labels: []string{"Device"}},
				{URI: "c", Labels: []string{"Legacy"}},
			}
			edge := assembler.Relation{Type: "LINK", From: "a", To: "b"}
			for _, db := range []string{"default", "snap"} {
				require.NoError(t, g.BulkCreate(ctx, db, old, []assembler.Relation{edge}))
			}
			newA := assembler.Node{URI: "a", Labels: []string{"Device"}, Props: map[string]any{"new": true}}
			require.NoError(t, g.BulkCreate(ctx, "snap", []assembler.Node{old[0], newA, old[1]}, nil))
			checkBulkIndexes(t, g)
			require.NoError(t, g.BulkCreate(ctx, "snap", nil, nil))
			empty, err := g.GetFullGraph(ctx, "snap")
			require.NoError(t, err)
			require.Empty(t, empty.Nodes)
			require.Empty(t, empty.Relations)
			other, err := g.GetFullGraph(ctx, "default")
			require.NoError(t, err)
			require.Len(t, other.Nodes, 3)
			require.Len(t, other.Relations, 1)
		})
	}
}

func checkBulkIndexes(t *testing.T, g GraphDB) {
	t.Helper()
	ctx := t.Context()
	n, err := g.GetNodeByURI(ctx, "snap", "a")
	require.NoError(t, err)
	require.NotNil(t, n)
	require.Equal(t, map[string]any{"new": true}, n.Props)
	removed, err := g.GetNodeByURI(ctx, "snap", "c")
	require.NoError(t, err)
	require.Nil(t, removed)
	_, total, err := g.ListNodes(ctx, "snap", "Legacy", 0, 0)
	require.NoError(t, err)
	require.Zero(t, total)
	for _, uri := range []string{"a", "b"} {
		edges, err := g.GetNeighbors(ctx, "snap", uri, nil, DirectionBoth)
		require.NoError(t, err)
		require.Empty(t, edges)
	}
}

func TestBulkPublishConcurrentSnapshots(t *testing.T) {
	ctx := t.Context()
	committing, reading := make(chan struct{}), make(chan struct{})
	store := &fakePGStore{
		nodesByDB: map[string][][]any{
			"default": {{"old", "Device", []string{"Device"}, []byte(`{}`)}},
		},
		tx: &fakePGTx{onCommit: func() {
			close(committing)
			<-reading
		}},
	}
	g, err := newPGMemoryGraphWithStore(ctx, store, 2)
	require.NoError(t, err)
	before, err := g.GetFullGraph(ctx, "default")
	require.NoError(t, err)
	require.Equal(t, "old", before.Nodes[0].URI)

	nodes := []assembler.Node{{URI: "root"}, {URI: "x"}}
	rels := []assembler.Relation{{Type: "LINK", From: "root", To: "x"}}
	result := make(chan error, 1)
	go func() { result <- g.BulkCreate(ctx, "default", nodes, rels) }()
	select {
	case <-committing:
		close(reading)
	case err := <-result:
		t.Fatalf("writer exited before commit: %v", err)
	}
	during, err := g.GetFullGraph(ctx, "default")
	require.NoError(t, err)
	require.NoError(t, <-result)
	after, err := g.GetFullGraph(ctx, "default")
	require.NoError(t, err)
	require.Len(t, after.Nodes, 2)
	require.Equal(t, "root", after.Nodes[0].URI)
	require.Equal(t, "x", after.Nodes[1].URI)
	require.Equal(t, rels, after.Relations)
	require.Contains(t, []*assembler.GraphModel{before, after}, during)
}

func TestBulkPublishFailurePreservesGraph(t *testing.T) {
	failure := errors.New("injected failure")
	for _, tc := range []struct {
		name  string
		store *fakePGStore
		want  error
	}{
		{"begin", &fakePGStore{beginErr: failure}, failure},
		{"clear", &fakePGStore{tx: &fakePGTx{execErr: failure}}, failure},
		{"copy", &fakePGStore{tx: &fakePGTx{copyErr: failure}}, failure},
		{"rollback", &fakePGStore{tx: &fakePGTx{commitErr: pgx.ErrTxCommitRollback}}, pgx.ErrTxCommitRollback},
		{"canceled", &fakePGStore{}, context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			store := &fakePGStore{
				beginErr: tc.store.beginErr, tx: tc.store.tx,
				nodesByDB: map[string][][]any{
					"default": {{"original", "Device", []string{"Device"}, []byte(`{}`)}},
				},
			}
			g, err := newPGMemoryGraphWithStore(ctx, store, 2)
			require.NoError(t, err)
			before, err := g.GetFullGraph(ctx, "default")
			require.NoError(t, err)
			writeCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			if errors.Is(tc.want, context.Canceled) {
				cancel()
			}
			err = g.BulkCreate(writeCtx, "default", []assembler.Node{{URI: "next"}}, nil)
			require.ErrorIs(t, err, tc.want)
			after, err := g.GetFullGraph(ctx, "default")
			require.NoError(t, err)
			require.Equal(t, before, after)
		})
	}
}
