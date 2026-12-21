// Package graph 封装图数据库驱动层。
// pg_memory_concurrency_test.go 验证 PGMemoryGraph 的并发语义：读者只能看到已提交的完整版本，
// 慢事务持锁期间读请求被阻塞而不是读到撕裂状态，不同逻辑库上的并发写互斥且结果可重载。
package graph

import (
	"fmt"
	"math/rand"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

// versionedNodes 返回 dev-n0..n7 节点，seq 与 meta.idx 标记版本号。
func versionedNodes(version int) []assembler.Node {
	nodes := chainNodes("dev", 8)
	for i := range nodes {
		nodes[i].Props["seq"] = version
		nodes[i].Props["meta"] = map[string]any{"idx": version, "site": "lab-1"}
	}
	return nodes
}

// staticRels 返回恒定拓扑：dev-n0..n7 的正向 LINK 链与反向 PEER 链，写入只会改变关系属性。
func staticRels() []assembler.Relation {
	rels := chainRels("dev", 8)
	for i := range 7 {
		rels = append(rels, assembler.Relation{
			Type:  "PEER",
			From:  nodeURI("dev", i+1),
			To:    nodeURI("dev", i),
			Props: map[string]any{"cost": i},
		})
	}
	return rels
}

func edgeKeys(edges []NeighborEdge) []string {
	out := make([]string, 0, len(edges))
	for _, e := range edges {
		out = append(out, e.Direction+":"+e.RelType+":"+e.Peer.URI)
	}
	return out
}

// knownVersions 记录每个逻辑 DB 出现过的全部已提交版本，以及并发读者实际观察到的版本。
type knownVersions struct {
	mu        sync.Mutex
	committed map[string]map[string]struct{}
	observed  map[string]map[string]int
}

func newKnownVersions() *knownVersions {
	return &knownVersions{
		committed: map[string]map[string]struct{}{},
		observed:  map[string]map[string]int{},
	}
}

func (k *knownVersions) commit(db, fp string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.committed[db] == nil {
		k.committed[db] = map[string]struct{}{}
	}
	k.committed[db][fp] = struct{}{}
}

func (k *knownVersions) observe(db, fp string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.observed[db] == nil {
		k.observed[db] = map[string]int{}
	}
	k.observed[db][fp]++
}

// uncommitted 返回读者观察到但从未提交过的版本。
func (k *knownVersions) uncommitted() map[string][]string {
	k.mu.Lock()
	defer k.mu.Unlock()
	out := map[string][]string{}
	for db, fps := range k.observed {
		for fp := range fps {
			if _, ok := k.committed[db][fp]; !ok {
				out[db] = append(out[db], fp)
			}
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// 并发读写
// ---------------------------------------------------------------------------

// 单写者随机执行各种写操作（容量不足，持续触发 LRU 淘汰与懒加载），多读者并发读取：
// 任何一次读取都必须落在某个真实提交过的完整版本上，不能出现撕裂或"热视图与重载不一致"的中间态。
func TestPGMemoryGraph_ReadersOnlySeeCommittedVersions(t *testing.T) {
	ctx := t.Context()
	store := newMemStore()
	pgMem := newStoredGraph(ctx, t, store, 3)

	dbs := []string{"default", "snap-a", "snap-b", "snap-c", "snap-d"}
	for _, db := range dbs {
		require.NoError(t, pgMem.BulkCreate(ctx, db, versionedNodes(0), staticRels()))
	}

	known := newKnownVersions()
	recordVersions := func() {
		for _, db := range dbs {
			known.commit(db, graphFingerprint(ctx, t, pgMem, db))
		}
	}
	recordVersions()

	const readerCount = 4
	stop := make(chan struct{})
	problems := make(chan error, readerCount)
	var readers sync.WaitGroup
	for r := range readerCount {
		readers.Add(1)
		go func(reader int) {
			defer readers.Done()
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				default:
				}
				db := dbs[(reader+i)%len(dbs)]

				// 拓扑恒定：邻居集合每次读取都必须完全一致（含懒加载重建后的邻接表）
				if i%3 == 0 {
					edges, err := pgMem.GetNeighbors(ctx, db, "dev-n3", nil, DirectionBoth)
					if err != nil {
						problems <- fmt.Errorf("get neighbors %s: %w", db, err)
						return
					}
					want := []string{"OUT:LINK:dev-n4", "OUT:PEER:dev-n2", "IN:LINK:dev-n2", "IN:PEER:dev-n4"}
					if got := edgeKeys(edges); !slices.Equal(got, want) {
						problems <- fmt.Errorf("neighbors of dev-n3 in %s: got %v, want %v", db, got, want)
						return
					}
					continue
				}

				fp, err := fingerprint(ctx, pgMem, db)
				if err != nil {
					problems <- fmt.Errorf("read %s: %w", db, err)
					return
				}
				known.observe(db, fp)
			}
		}(r)
	}

	src := rand.New(rand.NewSource(20261218))
	for step := 1; step <= 400; step++ {
		db := dbs[src.Intn(len(dbs))]
		var err error
		switch src.Intn(4) {
		case 0: // 属性合并：只更新部分节点
			nodes := versionedNodes(step)
			err = pgMem.Upsert(ctx, db, nodes[:1+src.Intn(len(nodes))], nil)
		case 1: // 整体替换
			err = pgMem.BulkCreate(ctx, db, versionedNodes(step), staticRels())
		case 2: // 关系属性合并
			rels := staticRels()[:1+src.Intn(14)]
			for _, r := range rels {
				r.Props["cost"] = step
			}
			err = pgMem.Upsert(ctx, db, nil, rels)
		case 3: // 快照复制
			err = pgMem.CloneDB(ctx, dbs[src.Intn(len(dbs))], db)
		}
		require.NoError(t, err)
		recordVersions()
	}

	close(stop)
	readers.Wait()
	close(problems)
	for err := range problems {
		t.Error(err)
	}

	// 每个观察到的版本都必须是某次写入提交后的版本
	require.Empty(t, known.uncommitted(), "readers observed versions that were never committed")
	observations := 0
	for _, fps := range known.observed {
		for _, n := range fps {
			observations += n
		}
	}
	require.Greater(t, observations, 200, "readers must have observed a meaningful number of versions")

	// 终态：每个逻辑 DB 的热视图与冷启动视图一致
	cold := newStoredGraph(ctx, t, store, 3)
	for _, db := range dbs {
		require.Equal(t, graphFingerprint(ctx, t, cold, db), graphFingerprint(ctx, t, pgMem, db), "final hot view of %s", db)
	}
}

// 不同逻辑 DB 上的并发写互斥执行且全部成功，最终内容为各自最后一次写入，并与冷视图一致。
func TestPGMemoryGraph_ConcurrentWritersOnSeparateDBs(t *testing.T) {
	ctx := t.Context()
	store := newMemStore()
	const maxActive = 3
	pgMem := newStoredGraph(ctx, t, store, maxActive)

	const writers, rounds = 8, 20
	errs := make(chan error, writers)
	var wg sync.WaitGroup
	for w := range writers {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			db := fmt.Sprintf("snap-%d", w)
			for i := range rounds {
				nodes := chainNodes(db, 20+i)
				nodes[0].Props["seq"] = 1000 + i
				if err := pgMem.BulkCreate(ctx, db, nodes, chainRels(db, 20+i)); err != nil {
					errs <- fmt.Errorf("bulk create %s: %w", db, err)
					return
				}
				merged := []assembler.Node{{
					Labels: []string{"Device"}, URI: nodeURI(db, 1), Props: map[string]any{"seq": 2000 + i},
				}}
				if err := pgMem.Upsert(ctx, db, merged, nil); err != nil {
					errs <- fmt.Errorf("upsert %s: %w", db, err)
					return
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}

	// 容量约束仍然成立：default 之外至多驻留 maxActive 个快照
	require.LessOrEqual(t, len(residentDBs(pgMem)), maxActive)

	cold := newStoredGraph(ctx, t, store, maxActive)
	for w := range writers {
		db := fmt.Sprintf("snap-%d", w)
		hot := graphFingerprint(ctx, t, pgMem, db)
		require.Equal(t, graphFingerprint(ctx, t, cold, db), hot, "final view of %s", db)
		require.Contains(t, hot, fmt.Sprintf(`"uri":%q`, nodeURI(db, 20+rounds-2)))
		require.Contains(t, hot, fmt.Sprintf(`"seq":%d`, 2000+rounds-1))
	}
}

// 慢 PG 事务持有全局锁期间，任何逻辑 DB 的读请求都必须等待，而不是越过未完成的提交。
func TestPGMemoryGraph_SlowCommitBlocksReadersWithoutTearing(t *testing.T) {
	ctx := t.Context()
	store := newMemStore()
	pgMem := newStoredGraph(ctx, t, store, 4)
	require.NoError(t, pgMem.BulkCreate(ctx, "default", chainNodes("dev", 4), chainRels("dev", 4)))
	require.NoError(t, pgMem.BulkCreate(ctx, "snap-a", chainNodes("old", 4), chainRels("old", 4)))
	wantDefault := graphFingerprint(ctx, t, pgMem, "default")

	// 预期的新版本用纯内存实例计算：与提交后的内存图走同一条构造路径
	expected, err := NewPGMemoryGraph(ctx, nil, 4)
	require.NoError(t, err)
	require.NoError(t, expected.BulkCreate(ctx, "snap-a", chainNodes("new", 6), chainRels("new", 6)))
	wantNew := graphFingerprint(ctx, t, expected, "snap-a")

	commitEntered := make(chan struct{})
	release := make(chan struct{})
	store.blockNextCommit(func() { close(commitEntered); <-release }, release)

	writeErr := make(chan error, 1)
	go func() { writeErr <- pgMem.BulkCreate(ctx, "snap-a", chainNodes("new", 6), chainRels("new", 6)) }()
	select {
	case <-commitEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("bulk create never reached commit")
	}

	type readResult struct {
		db     string
		fp     string
		err    error
		waited time.Duration
	}
	results := make(chan readResult, 2)
	for _, db := range []string{"default", "snap-a"} {
		go func() {
			start := time.Now()
			fp, err := fingerprint(ctx, pgMem, db)
			results <- readResult{db: db, fp: fp, err: err, waited: time.Since(start)}
		}()
	}

	const pending = 100 * time.Millisecond
	select {
	case r := <-results:
		t.Fatalf("read of %s completed while a commit was still pending", r.db)
	case <-time.After(pending):
	}
	close(release)
	require.NoError(t, <-writeErr)

	want := map[string]string{"default": wantDefault, "snap-a": wantNew}
	for range 2 {
		select {
		case r := <-results:
			require.NoError(t, r.err)
			require.Equal(t, want[r.db], r.fp, "read of %s after commit", r.db)
			require.GreaterOrEqual(t, r.waited, pending, "read of %s must wait for the commit", r.db)
		case <-time.After(5 * time.Second):
			t.Fatal("reader did not finish after the commit completed")
		}
	}
}
