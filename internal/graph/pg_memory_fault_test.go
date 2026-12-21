// Package graph 封装图数据库驱动层。
// pg_memory_fault_test.go 验证 PGMemoryGraph 写路径的事务安全：PG 事务在任一步骤失败或上下文取消时，
// 内存视图与持久层都保持写入前的状态，锁被释放，重试可以成功。
package graph

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

func TestPGMemoryGraph_WriteFailureKeepsHotAndColdViews(t *testing.T) {
	errFault := errors.New("injected store failure")

	type writeOp struct {
		name    string
		steps   []string // 可注入失败的步骤
		targets []string // 操作成功后内容应发生变化
		run     func(ctx context.Context, g GraphDB) error
	}

	bumpedNodes := func() []assembler.Node {
		nodes := chainNodes("a", 2)
		for i := range nodes {
			nodes[i].Props["seq"] = 50 + i
		}
		return nodes
	}

	ops := []writeOp{
		{
			name:    "bulk_create",
			steps:   []string{"begin", "stmt", "copy", "commit"},
			targets: []string{"snap-a"},
			run: func(ctx context.Context, g GraphDB) error {
				return g.BulkCreate(ctx, "snap-a", chainNodes("new", 3), chainRels("new", 3))
			},
		},
		{
			name:    "upsert",
			steps:   []string{"begin", "stmt", "commit"},
			targets: []string{"snap-a"},
			run: func(ctx context.Context, g GraphDB) error {
				return g.Upsert(ctx, "snap-a", bumpedNodes(), []assembler.Relation{{Type: "PEER", From: "a-n0", To: "a-n3"}})
			},
		},
		{
			name:    "delete_relations",
			steps:   []string{"begin", "stmt", "commit"},
			targets: []string{"snap-a"},
			run: func(ctx context.Context, g GraphDB) error {
				return g.DeleteRelations(ctx, "snap-a", []assembler.Relation{
					{Type: "LINK", From: "a-n0", To: "a-n1"},
					{Type: "LINK", From: "a-n1", To: "a-n2"},
				})
			},
		},
		{
			name:    "delete_by_uris",
			steps:   []string{"begin", "stmt", "commit"},
			targets: []string{"snap-a"},
			run: func(ctx context.Context, g GraphDB) error {
				return g.DeleteByURIs(ctx, "snap-a", []string{"a-n1", "a-n2"})
			},
		},
		{
			name:    "clear_db",
			steps:   []string{"begin", "stmt", "commit"},
			targets: []string{"snap-a"},
			run: func(ctx context.Context, g GraphDB) error {
				return g.ClearDB(ctx, "snap-a")
			},
		},
		{
			name:    "clone_db",
			steps:   []string{"begin", "stmt", "commit"},
			targets: []string{"snap-a"},
			run: func(ctx context.Context, g GraphDB) error {
				return g.CloneDB(ctx, "default", "snap-a")
			},
		},
	}
	dbs := []string{"default", "snap-a", "snap-copy"}

	// seed 预置三个逻辑库并返回写入前的指纹。
	seed := func(ctx context.Context, t *testing.T, store *memStore, pgMem *pgMemoryGraph) map[string]string {
		t.Helper()
		require.NoError(t, pgMem.BulkCreate(ctx, "default", chainNodes("dev", 4), chainRels("dev", 4)))
		require.NoError(t, pgMem.BulkCreate(ctx, "snap-a", chainNodes("a", 4), chainRels("a", 4)))
		require.NoError(t, pgMem.CloneDB(ctx, "default", "snap-copy"))
		return fingerprints(ctx, t, pgMem, dbs)
	}

	for _, op := range ops {
		for _, step := range op.steps {
			// stmt 额外覆盖"批次执行到一半失败"：先放行一条语句再报错
			afterValues := []int{0}
			if step == "stmt" {
				afterValues = append(afterValues, 1)
			}
			for _, after := range afterValues {
				name := op.name + "/" + step
				if after > 0 {
					name += "_mid_batch"
				}
				t.Run(name, func(t *testing.T) {
					ctx := t.Context()
					store := newMemStore()
					pgMem := newStoredGraph(ctx, t, store, 4)
					before := seed(ctx, t, store, pgMem)
					cold := func() map[string]string {
						return fingerprints(ctx, t, newStoredGraph(ctx, t, store, 4), dbs)
					}
					require.Equal(t, before, cold())

					wantErr := errFault
					if step == "commit" {
						wantErr = pgx.ErrTxCommitRollback // 服务端已回滚
					}
					store.failNext(step, after, wantErr)

					err := op.run(ctx, pgMem)
					require.ErrorIs(t, err, wantErr)
					require.Equal(t, before, fingerprints(ctx, t, pgMem, dbs), "hot view must stay untouched")
					require.Equal(t, before, cold(), "store must stay untouched")

					// 锁已释放：同一操作重试成功后，热视图与冷视图一致
					bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
					defer cancel()
					require.NoError(t, op.run(bounded, pgMem))

					afterFps := fingerprints(ctx, t, pgMem, dbs)
					for _, db := range op.targets {
						require.NotEqual(t, before[db], afterFps[db], "%s must take effect on retry", db)
					}
					require.Equal(t, afterFps, cold())
				})
			}
		}

		t.Run(op.name+"/canceled_context", func(t *testing.T) {
			ctx := t.Context()
			store := newMemStore()
			pgMem := newStoredGraph(ctx, t, store, 4)
			before := seed(ctx, t, store, pgMem)

			canceled, cancel := context.WithCancel(ctx)
			cancel()
			err := op.run(canceled, pgMem)

			require.ErrorIs(t, err, context.Canceled)
			require.Equal(t, before, fingerprints(ctx, t, pgMem, dbs), "hot view must stay untouched")
			require.Equal(t, before, fingerprints(ctx, t, newStoredGraph(ctx, t, store, 4), dbs), "store must stay untouched")
		})

		t.Run(op.name+"/commit_outcome_unknown", func(t *testing.T) {
			ctx := t.Context()
			store := newMemStore()
			pgMem := newStoredGraph(ctx, t, store, 4)
			seed(ctx, t, store, pgMem)

			// COMMIT 已在服务端生效，但应答丢失：调用方拿到错误，无法判断是否已提交
			store.failNext("unknown", 0, errFault)
			require.ErrorIs(t, op.run(ctx, pgMem), errFault)

			// PG 已是新内容，内存不能继续提供提交前的旧内容
			require.Equal(t, fingerprints(ctx, t, newStoredGraph(ctx, t, store, 4), dbs), fingerprints(ctx, t, pgMem, dbs),
				"hot view must not keep serving pre-commit content after an uncertain commit")
		})
	}
}

// 空库（不存在，或刚被清空）的每一种读取都应返回空结果：不能 panic，不能留下未释放的锁，
// 也不能在 LRU 簿记里留下指向空库的残留条目。
func TestPGMemoryGraph_ReadsOfEmptyDB(t *testing.T) {
	ctx := t.Context()
	store := newMemStore()
	pgMem := newStoredGraph(ctx, t, store, 2)
	require.NoError(t, pgMem.Upsert(ctx, "default", chainNodes("dev", 2), nil))
	require.NoError(t, pgMem.BulkCreate(ctx, "snap-a", chainNodes("a", 3), chainRels("a", 3)))
	require.NoError(t, pgMem.ClearDB(ctx, "snap-a"))

	targets := []struct {
		name string
		db   string
	}{
		{name: "missing", db: "snap-missing"},
		{name: "cleared", db: "snap-a"},
	}
	for _, target := range targets {
		t.Run(target.name, func(t *testing.T) {
			ctx := t.Context()

			node, err := pgMem.GetNodeByURI(ctx, target.db, "a-n0")
			require.NoError(t, err)
			require.Nil(t, node)

			nodes, total, err := pgMem.ListNodes(ctx, target.db, "", 0, 0)
			require.NoError(t, err)
			require.Empty(t, nodes)
			require.Zero(t, total)

			edges, err := pgMem.GetNeighbors(ctx, target.db, "a-n1", nil, DirectionBoth)
			require.NoError(t, err)
			require.Empty(t, edges)

			model, err := pgMem.GetFullGraph(ctx, target.db)
			require.NoError(t, err)
			require.Empty(t, model.Nodes)
			require.Empty(t, model.Relations)

			// 以空库为基线做对比：对端的全部节点都应被报告为新增
			_, defaultTotal, err := pgMem.ListNodes(ctx, "default", "", 0, 0)
			require.NoError(t, err)
			diff, err := pgMem.DiffDBs(ctx, target.db, "default")
			require.NoError(t, err)
			require.Len(t, diff.AddedNodes, defaultTotal)
			require.Empty(t, diff.RemovedNodes)
			require.Empty(t, diff.ChangedNodes)

			// 读取结束后锁必须已经释放
			bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			require.NoError(t, pgMem.Upsert(bounded, "default", chainNodes("dev", 3), nil))
		})
	}
	require.Empty(t, lruTrackedDBs(pgMem), "lru bookkeeping must not keep entries for empty dbs")
}
