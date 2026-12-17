//go:build integration

package graph

import (
	"testing"
	"time"

	"github.com/neo4j/neo4j-go-driver/v5/neo4j"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

func TestNeoReplaceIntegration(t *testing.T) {
	ctx := t.Context()
	c, err := testcontainers.Run(ctx, "neo4j:2026.03.1", testcontainers.WithEnv(map[string]string{"NEO4J_AUTH": "none"}), testcontainers.WithExposedPorts("7687/tcp"), testcontainers.WithWaitStrategy(wait.ForLog("Started.").WithStartupTimeout(2*time.Minute)))
	require.NoError(t, err)
	defer func() { require.NoError(t, c.Terminate(ctx)) }()
	endpoint, err := c.Endpoint(ctx, "bolt")
	require.NoError(t, err)
	driver, err := neo4j.NewDriverWithContext(endpoint, neo4j.NoAuth())
	require.NoError(t, err)
	g := &neo4jClient{driver: driver}
	defer g.Close()
	nodes := []assembler.Node{{Labels: []string{"Device"}, URI: "a"}, {Labels: []string{"Device"}, URI: "b"}}
	rels := []assembler.Relation{{From: "a", To: "b", Type: "LINK", Props: map[string]any{"slot": 1}}}
	for _, db := range []string{"default", "other"} {
		require.NoError(t, g.ReplaceGraph(ctx, db, nodes, rels))
	}
	nodes[1].Props = map[string]any{"bad": map[string]any{"invalid": true}}
	require.Error(t, g.ReplaceGraph(ctx, "default", nodes, nil))
	m, err := g.GetFullGraph(ctx, "default")
	require.NoError(t, err)
	require.Len(t, m.Nodes, 2)
	require.Len(t, m.Relations, 1)
	require.EqualValues(t, 1, m.Relations[0].Props["slot"])
	require.NoError(t, g.ReplaceGraph(ctx, "default", nil, nil))
	m, err = g.GetFullGraph(ctx, "other")
	require.NoError(t, err)
	require.Len(t, m.Nodes, 2)
}
