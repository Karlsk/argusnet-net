//go:build integration

package graph_test

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database/postgres"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

func setupPG17(t *testing.T) (string, func()) {
	t.Helper()
	ctx := context.Background()

	container, err := tcpostgres.Run(ctx, "postgres:17-alpine",
		tcpostgres.WithUsername("twin"),
		tcpostgres.WithPassword("twin"),
		tcpostgres.WithDatabase("twin"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(30*time.Second),
		),
	)
	require.NoError(t, err)

	connStr, err := container.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)
	return connStr, func() { _ = container.Terminate(ctx) }
}

func TestPGMemoryGraph_Integration(t *testing.T) {
	connStr, cleanup := setupPG17(t)
	defer cleanup()

	ctx := context.Background()
	pool, err := repository.NewPGPool(ctx, repository.PGConfig{
		URL:      connStr,
		MaxConns: 5,
		MinConns: 1,
	})
	require.NoError(t, err)
	defer pool.Close()

	require.NoError(t, repository.RunMigrations(pool))

	// 验证 000021 迁移创建的表和扩展列存在
	for _, tbl := range []string{"graph_nodes", "graph_relations"} {
		var exists bool
		err = pool.QueryRow(ctx,
			`SELECT EXISTS(SELECT 1 FROM information_schema.tables WHERE table_name = $1)`, tbl,
		).Scan(&exists)
		require.NoError(t, err)
		require.True(t, exists, "table %s should exist", tbl)
	}
	for _, col := range []string{"graph_hash", "compressed_graph_blob"} {
		var exists bool
		err = pool.QueryRow(ctx,
			`SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_name = 'snapshots' AND column_name = $1)`, col,
		).Scan(&exists)
		require.NoError(t, err)
		require.True(t, exists, "snapshots.%s should exist", col)
	}

	// 初始化驱动并写入数据
	g1, err := graph.NewPGMemoryGraph(ctx, pool, 2)
	require.NoError(t, err)
	require.NoError(t, g1.Ping(ctx))

	require.NoError(t, g1.BulkCreate(ctx, "default",
		[]assembler.Node{
			{Labels: []string{"Resource", "Device"}, URI: "device:PE1", Props: map[string]any{"hostname": "PE-1", "ports": 48}},
			{Labels: []string{"Resource", "Interface"}, URI: "iface:PE1_GE0", Props: map[string]any{"speed": 10000}},
		},
		[]assembler.Relation{
			{Type: "HAS_INTERFACE", From: "device:PE1", To: "iface:PE1_GE0", Props: map[string]any{"slot": 0}},
		},
	))

	// Upsert JSONB || 增量合并
	require.NoError(t, g1.Upsert(ctx, "default",
		[]assembler.Node{
			{Labels: []string{"Resource", "Device"}, URI: "device:PE1", Props: map[string]any{"vendor": "Huawei"}},
		},
		[]assembler.Relation{
			{Type: "HAS_INTERFACE", From: "device:PE1", To: "iface:PE1_GE0", Props: map[string]any{"mtu": 9000}},
		},
	))

	// CloneDB 到快照并重启新实例验证 PG17 预热与懒加载
	require.NoError(t, g1.CloneDB(ctx, "default", "snap-1"))
	require.NoError(t, g1.Close())

	g2, err := graph.NewPGMemoryGraph(ctx, pool, 1)
	require.NoError(t, err)
	defer g2.Close()

	reloaded, err := g2.GetNodeByURI(ctx, "default", "device:PE1")
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	require.Equal(t, "PE-1", reloaded.Props["hostname"])
	require.Equal(t, "Huawei", reloaded.Props["vendor"])

	// JSONB 重载后整数变为 float64，与原始 int 对比不应触发假 Diff
	diff, err := g2.DiffDBs(ctx, "default", "snap-1")
	require.NoError(t, err)
	require.Empty(t, diff.AddedNodes)
	require.Empty(t, diff.RemovedNodes)
	require.Empty(t, diff.ChangedNodes)
	require.Empty(t, diff.AddedRels)
	require.Empty(t, diff.RemovedRels)
	require.Empty(t, diff.ChangedRels)

	// 验证 000021 down 迁移可逆性（单步回滚 000021）
	sqlDB, err := sql.Open("pgx", connStr)
	require.NoError(t, err)
	defer sqlDB.Close()

	driver, err := postgres.WithInstance(sqlDB, &postgres.Config{})
	require.NoError(t, err)
	src, err := iofs.New(os.DirFS("../repository/migrations"), ".")
	require.NoError(t, err)
	m, err := migrate.NewWithInstance("iofs", src, "postgres", driver)
	require.NoError(t, err)
	require.NoError(t, m.Steps(-1))

	var nodesExists bool
	err = pool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM information_schema.tables WHERE table_name = 'graph_nodes')`,
	).Scan(&nodesExists)
	require.NoError(t, err)
	require.False(t, nodesExists, "graph_nodes should be dropped after down migration")
}
