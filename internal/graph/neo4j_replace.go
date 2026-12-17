package graph

import (
	"context"
	"fmt"
	"slices"

	"github.com/neo4j/neo4j-go-driver/v5/neo4j"
	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

func runChunks(db, q string, rows []map[string]any, run func(string, map[string]any) error) error {
	for chunk := range slices.Chunk(rows, 500) {
		if err := run(q, map[string]any{"_db": db, "rows": chunk}); err != nil {
			return err
		}
	}
	return nil
}

// ReplaceGraph rolls back the delete and all batches together on error.
func (c *neo4jClient) ReplaceGraph(ctx context.Context, db string, nodes []assembler.Node, rels []assembler.Relation) error {
	sess := c.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer sess.Close(ctx)
	_, err := sess.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		return nil, replaceBatches(db, nodes, rels, func(q string, args map[string]any) error {
			result, e := tx.Run(ctx, q, args)
			if e != nil {
				return e
			}
			summary, e := result.Consume(ctx)
			if e != nil {
				return e
			}
			if rows, ok := args["rows"].([]map[string]any); ok {
				counts := summary.Counters()
				if counts.NodesCreated()+counts.RelationshipsCreated() != len(rows) {
					return fmt.Errorf("incomplete graph batch of %d", len(rows))
				}
			}
			return nil
		})
	})
	if err != nil {
		return fmt.Errorf("replace graph %q: %w", db, err)
	}
	return nil
}
