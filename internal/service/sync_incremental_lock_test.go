package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/connector"
	"gitlab.com/pml/network-digital-twin/internal/normalizer"
	"gitlab.com/pml/network-digital-twin/internal/snapshot"
)

// 本文件钉住增量同步与图锁的关系：
//  1. IncrementalSync 自己持 GraphLock 写锁：三种动作写图期间锁都被持有，出错时也归还；
//  2. 全量同步正在发布时，增量同步等它发布完再写图，不和发布交错。

// lockProbeWindow 是一次持锁探测的观察时长：读者在这段时间内进了临界区，说明写图时没持写锁。
const lockProbeWindow = 200 * time.Millisecond

// lockProbeGraph 写图时派一个读者去抢图锁，记下读者有没有在写图期间就进了临界区。
// 写锁被持有时读者进不来；没加锁时读者立刻进入。
type lockProbeGraph struct {
	mockGraphDB
	lock     *snapshot.GraphLock
	readers  []chan struct{} // 每个探测读者的结束信号
	probed   []string        // 做过探测的写方法
	unlocked []string        // 写图期间读者就进了临界区的写方法
}

func (g *lockProbeGraph) probe(method string) {
	entered := make(chan struct{})
	done := make(chan struct{})
	g.readers = append(g.readers, done)
	go func() {
		defer close(done)
		g.lock.RLock()
		close(entered)
		g.lock.RUnlock()
	}()
	select {
	case <-entered:
		g.unlocked = append(g.unlocked, method)
	case <-time.After(lockProbeWindow):
	}
	g.probed = append(g.probed, method)
}

func (g *lockProbeGraph) Upsert(ctx context.Context, db string, nodes []assembler.Node, rels []assembler.Relation) error {
	g.probe("Upsert")
	return g.mockGraphDB.Upsert(ctx, db, nodes, rels)
}

func (g *lockProbeGraph) DeleteByURIs(ctx context.Context, db string, uris []string) error {
	g.probe("DeleteByURIs")
	return g.mockGraphDB.DeleteByURIs(ctx, db, uris)
}

func (g *lockProbeGraph) DeleteRelations(ctx context.Context, db string, rels []assembler.Relation) error {
	g.probe("DeleteRelations")
	return g.mockGraphDB.DeleteRelations(ctx, db, rels)
}

// newLockProbeService 返回带持锁探测图的同步服务；测试结束前等所有探测读者退出。
func newLockProbeService(t *testing.T) (*SyncService, *lockProbeGraph, *snapshot.GraphLock) {
	t.Helper()
	reg := loadTestOntology(t)
	lock := snapshot.NewGraphLock()
	gdb := &lockProbeGraph{lock: lock}
	svc := NewSyncService(connector.NewConnectorRegistry(), normalizer.NewNormalizer(reg), assembler.NewGraphAssembler(reg), gdb, lock, nopEventBus{}, nopEventBus{})
	t.Cleanup(func() {
		for _, done := range gdb.readers {
			select {
			case <-done:
			case <-time.After(lockWait):
				t.Error("a probe reader is still blocked on the graph lock")
			}
		}
	})
	return svc, gdb, lock
}

// TestIncrementalSync_HoldsGraphLockWhileWriting 验证增量同步的三种动作都在 GraphLock 写锁内写图，
// 并且返回前归还写锁。
func TestIncrementalSync_HoldsGraphLockWhileWriting(t *testing.T) {
	cases := []struct {
		name   string
		event  SyncEvent
		writes string
	}{
		{
			name: "update",
			event: SyncEvent{Action: "update", EntityType: "Device", Data: []map[string]any{
				{"serial_number": "SN001", "hostname": "router-01", "vendor": "Huawei", "model": "NE40E", "status": "Up"},
			}},
			writes: "Upsert",
		},
		{
			name:   "delete",
			event:  SyncEvent{Action: "delete", URIs: []string{"device:SN001"}},
			writes: "DeleteByURIs",
		},
		{
			name: "delete_relation",
			event: SyncEvent{Action: "delete_relation", Relations: []assembler.Relation{
				{Type: "HAS_INTERFACE", From: "device:SN001", To: "iface:GE1"},
			}},
			writes: "DeleteRelations",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, gdb, lock := newLockProbeService(t)

			_, err := svc.IncrementalSync(t.Context(), tc.event)

			require.NoError(t, err)
			require.Equal(t, []string{tc.writes}, gdb.probed, "the event did not reach the expected graph write")
			require.Empty(t, gdb.unlocked, "the graph was written while the graph lock was not held")
			requireGraphLockFree(t, lock)
		})
	}
}

// TestIncrementalSync_ReleasesLockOnError 验证写图失败时增量同步也归还写锁。
func TestIncrementalSync_ReleasesLockOnError(t *testing.T) {
	writeErr := errors.New("database is unavailable")
	cases := []struct {
		name  string
		event SyncEvent
		gdb   *lockProbeGraph
	}{
		{
			name:  "update",
			event: SyncEvent{Action: "update", EntityType: "Device", Data: []map[string]any{{"serial_number": "SN001"}}},
			gdb:   &lockProbeGraph{mockGraphDB: mockGraphDB{upsertErr: writeErr}},
		},
		{
			name:  "delete",
			event: SyncEvent{Action: "delete", URIs: []string{"device:SN001"}},
			gdb:   &lockProbeGraph{mockGraphDB: mockGraphDB{deleteByURIsErr: writeErr}},
		},
		{
			name:  "delete_relation",
			event: SyncEvent{Action: "delete_relation", Relations: []assembler.Relation{{Type: "HAS_INTERFACE", From: "device:SN001", To: "iface:GE1"}}},
			gdb:   &lockProbeGraph{mockGraphDB: mockGraphDB{deleteRelationsErr: writeErr}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reg := loadTestOntology(t)
			lock := snapshot.NewGraphLock()
			tc.gdb.lock = lock
			svc := NewSyncService(connector.NewConnectorRegistry(), normalizer.NewNormalizer(reg), assembler.NewGraphAssembler(reg), tc.gdb, lock, nopEventBus{}, nopEventBus{})

			_, err := svc.IncrementalSync(t.Context(), tc.event)

			require.ErrorIs(t, err, writeErr)
			require.Empty(t, tc.gdb.unlocked, "the graph was written while the graph lock was not held")
			requireGraphLockFree(t, lock)
		})
	}
}

// TestIncrementalSync_WaitsForFullSyncPublish 验证全量同步发布期间到达的增量事件会等发布结束再写图。
// 此前增量同步不加锁：发布途中的整图替换可能与增量的删除交错，把刚发布的结果删掉，或者被发布覆盖。
func TestIncrementalSync_WaitsForFullSyncPublish(t *testing.T) {
	reg := loadTestOntology(t)

	publishing := make(chan struct{})
	gate := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(gate) }) }
	t.Cleanup(release)

	// 全量同步走到整图替换时卡住，直到放行：这段时间它持有图写锁
	gdb := &concurrentMockGraphDB{onBulkCreate: func() {
		close(publishing)
		<-gate
	}}
	conn := &mockConnector{
		name:        "test-conn",
		entityTypes: []string{"Device"},
		resources: map[string][]connector.Resource{
			"Device": {{Kind: "Device", ID: "1", Properties: map[string]any{
				"serial_number": "SN001", "hostname": "router-01", "vendor": "Huawei", "model": "NE40E", "status": "Up",
			}}},
		},
	}
	registry := connector.NewConnectorRegistry()
	registry.Register(conn)
	lock := snapshot.NewGraphLock()
	svc := NewSyncService(registry, normalizer.NewNormalizer(reg), assembler.NewGraphAssembler(reg), gdb, lock, nopEventBus{}, nopEventBus{})

	fullDone := make(chan error, 1)
	go func() {
		_, err := svc.FullSync(t.Context())
		fullDone <- err
	}()
	select {
	case <-publishing:
	case <-time.After(lockWait):
		t.Fatal("the full sync did not reach its graph publish")
	}

	// 发布期间发起增量删除
	incDone := make(chan error, 1)
	go func() {
		_, err := svc.IncrementalSync(t.Context(), SyncEvent{Action: "delete", URIs: []string{"device:SN001"}})
		incDone <- err
	}()
	select {
	case err := <-incDone:
		t.Fatalf("incremental sync finished while the full sync was still publishing (err = %v)", err)
	case <-time.After(lockProbeWindow):
	}
	require.Zero(t, gdb.deleteByURIsCount.Load(), "incremental delete reached the graph while the full sync was publishing")

	release()
	select {
	case err := <-fullDone:
		require.NoError(t, err)
	case <-time.After(lockWait):
		t.Fatal("the full sync did not finish after the gate opened")
	}
	select {
	case err := <-incDone:
		require.NoError(t, err)
	case <-time.After(lockWait):
		t.Fatal("incremental sync did not finish after the full sync published")
	}
	require.Equal(t, int32(1), gdb.deleteByURIsCount.Load(), "the incremental delete must be applied after the publish")
	requireGraphLockFree(t, lock)
}
