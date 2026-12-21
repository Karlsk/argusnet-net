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
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

// setupPG17 启动 postgres:17-alpine 测试容器，返回连接串与清理函数；测试与基准共用。
func setupPG17(t testing.TB) (string, func()) {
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

	// 先在空库验证 000021 的可逆性，再按生产启动流程迁移到最新版本。
	verifyGraphMigration(ctx, t, connStr, pool)
	require.NoError(t, repository.RunMigrations(pool))
	requireGraphSchema(ctx, t, pool, true)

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
	repl := g2.(interface {
		ReplaceGraph(context.Context, string, []assembler.Node, []assembler.Relation) error
	})
	bad := assembler.NewNode("Device", "bad", map[string]any{"invalid": make(chan int)})
	require.Error(t, repl.ReplaceGraph(ctx, "default", []assembler.Node{bad}, nil))
	prior, err := g2.GetNodeByURI(ctx, "default", "device:PE1")
	require.NoError(t, err)
	require.NotNil(t, prior)
	g3, err := graph.NewPGMemoryGraph(ctx, pool, 2)
	require.NoError(t, err)
	defer g3.Close()
	prior, err = g3.GetNodeByURI(ctx, "default", "device:PE1")
	require.NoError(t, err)
	require.NotNil(t, prior)
	require.NoError(t, repl.ReplaceGraph(ctx, "default", nil, nil))
	g4, err := graph.NewPGMemoryGraph(ctx, pool, 2)
	require.NoError(t, err)
	defer g4.Close()
	prior, err = g4.GetNodeByURI(ctx, "default", "device:PE1")
	require.NoError(t, err)
	require.Nil(t, prior)
}

func verifyGraphMigration(ctx context.Context, t *testing.T, connStr string, pool *pgxpool.Pool) {
	t.Helper()
	const graphVersion = 21

	sqlDB, err := sql.Open("pgx", connStr)
	require.NoError(t, err)
	defer sqlDB.Close()

	driver, err := postgres.WithInstance(sqlDB, &postgres.Config{})
	require.NoError(t, err)
	src, err := iofs.New(os.DirFS("../repository/migrations"), ".")
	require.NoError(t, err)
	m, err := migrate.NewWithInstance("iofs", src, "postgres", driver)
	require.NoError(t, err)
	defer func() {
		sourceErr, databaseErr := m.Close()
		require.NoError(t, sourceErr)
		require.NoError(t, databaseErr)
	}()

	require.NoError(t, m.Migrate(graphVersion))
	requireGraphSchema(ctx, t, pool, true)
	require.NoError(t, m.Migrate(graphVersion-1))
	requireGraphSchema(ctx, t, pool, false)
	require.NoError(t, m.Migrate(graphVersion))
	requireGraphSchema(ctx, t, pool, true)
}

func requireGraphSchema(ctx context.Context, t *testing.T, pool *pgxpool.Pool, wantPresent bool) {
	t.Helper()
	for _, tbl := range []string{"graph_nodes", "graph_relations"} {
		var exists bool
		err := pool.QueryRow(ctx,
			`SELECT EXISTS(SELECT 1 FROM information_schema.tables WHERE table_schema = 'public' AND table_name = $1)`, tbl,
		).Scan(&exists)
		require.NoError(t, err)
		require.Equal(t, wantPresent, exists, "table %s", tbl)
	}
	for _, col := range []string{"graph_hash", "compressed_graph_blob"} {
		var exists bool
		err := pool.QueryRow(ctx,
			`SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema = 'public' AND table_name = 'snapshots' AND column_name = $1)`, col,
		).Scan(&exists)
		require.NoError(t, err)
		require.Equal(t, wantPresent, exists, "snapshots.%s", col)
	}
}
