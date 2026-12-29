package service

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/connector"
	"gitlab.com/pml/network-digital-twin/internal/connector/mock"
	"gitlab.com/pml/network-digital-twin/internal/normalizer"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/snapshot"
)

const (
	// checkpointStoreMaxActive 测试用的活跃快照库上限，取大一些，免得用例里建的快照被淘汰逻辑干扰。
	checkpointStoreMaxActive = 16
	// checkpointBaseName 用例里固定的本名，不依赖真实时钟。
	checkpointBaseName = "fullsync-20261224-124343"
)

var (
	// checkpointBareNamePattern 没有重名时的自动快照名：fullsync-日期-时间，精确到秒。
	checkpointBareNamePattern = regexp.MustCompile(`^fullsync-\d{8}-\d{6}$`)
	// checkpointSuffixedNamePattern 重名后带序号后缀的自动快照名。
	checkpointSuffixedNamePattern = regexp.MustCompile(`^fullsync-\d{8}-\d{6}-\d+$`)
)

// checkpointStore 是一种自动快照存储方式。
type checkpointStore struct {
	name    string
	newFunc func(t *testing.T) *snapshot.SnapshotManager
}

// checkpointStores 覆盖自动快照可能落入的三种存储：仅 YAML 归档、仅仓储、仓储加 YAML 副本。
func checkpointStores(t *testing.T) []checkpointStore {
	t.Helper()
	newManager := func(t *testing.T, dir string, opts ...snapshot.Option) *snapshot.SnapshotManager {
		return snapshot.NewSnapshotManager(&mockGraphDB{}, snapshot.NewGraphLock(), dir, checkpointStoreMaxActive, opts...)
	}
	return []checkpointStore{
		{name: "yaml", newFunc: func(t *testing.T) *snapshot.SnapshotManager {
			return newManager(t, t.TempDir())
		}},
		{name: "repository", newFunc: func(t *testing.T) *snapshot.SnapshotManager {
			return newManager(t, "", snapshot.WithSnapshotRepository(repository.NewMemSnapshotRepository()))
		}},
		{name: "repository_with_replica", newFunc: func(t *testing.T) *snapshot.SnapshotManager {
			return newManager(t, t.TempDir(), snapshot.WithSnapshotRepository(repository.NewMemSnapshotRepository()))
		}},
	}
}

// checkpointService 返回挂好快照管理器、开启自动快照的 SyncService。
func checkpointService(mgr *snapshot.SnapshotManager) *SyncService {
	return &SyncService{snapshotMgr: mgr, autoCheckpointFunc: func() bool { return true }}
}

// checkpointModel 构造含 count 个设备节点的图模型；节点数用来区分各个快照的内容。
func checkpointModel(count int) *assembler.GraphModel {
	nodes := make([]assembler.Node, count)
	for i := range nodes {
		nodes[i] = assembler.Node{Labels: []string{"Device"}, URI: fmt.Sprintf("device:CP-%03d", i)}
	}
	return &assembler.GraphModel{Nodes: nodes}
}

// createCheckpoints 按给定名字各建一份只有 1 个节点的快照，模拟已经被占用的名字。
func createCheckpoints(t *testing.T, mgr *snapshot.SnapshotManager, names ...string) {
	t.Helper()
	for _, name := range names {
		if _, err := mgr.CreateFromData(t.Context(), name, checkpointModel(1).Nodes, nil); err != nil {
			t.Fatalf("CreateFromData(%q) error = %v", name, err)
		}
	}
}

// checkpointNodeCounts 返回“快照名 → 节点数”。
func checkpointNodeCounts(t *testing.T, mgr *snapshot.SnapshotManager) map[string]int {
	t.Helper()
	metas, err := mgr.List(t.Context())
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	counts := make(map[string]int, len(metas))
	for _, meta := range metas {
		counts[meta.Name] = meta.NodeCount
	}
	return counts
}

// requireNodeCounts 断言存储里的快照及其节点数恰好是 want：不多（没有多建）、不少（没有丢）、内容没被覆盖。
func requireNodeCounts(t *testing.T, mgr *snapshot.SnapshotManager, want map[string]int) {
	t.Helper()
	if got := checkpointNodeCounts(t, mgr); !maps.Equal(got, want) {
		t.Fatalf("snapshots (name → nodes) = %v, want %v", got, want)
	}
}

// checkpointAttempts 按先后顺序返回审计日志里建自动快照的记录，用来数尝试了几次、各用了什么名字。
func checkpointAttempts(t *testing.T, mgr *snapshot.SnapshotManager) []snapshot.AuditEntry {
	t.Helper()
	return mgr.AuditLog().Query(snapshot.AuditFilter{Action: "create_from_data"})
}

// requireAttemptTrail 断言本次调用的审计轨迹：先按顺序试过 rejected 里的每个名字且都被拒绝，
// 最后一次是 accepted（传空串表示没有成功过）。skipped 是调用之前已有的审计条数（预占名字时产生的）。
func requireAttemptTrail(t *testing.T, attempts []snapshot.AuditEntry, skipped int, rejected []string, accepted string) {
	t.Helper()
	ours := attempts[min(skipped, len(attempts)):]
	want := make([]string, 0, len(rejected)+1)
	for _, name := range rejected {
		want = append(want, name+"✗")
	}
	if accepted != "" {
		want = append(want, accepted+"✓")
	}
	if got := attemptSummary(ours); got != strings.Join(want, ", ") {
		t.Fatalf("attempts of this call = [%s], want [%s]", got, strings.Join(want, ", "))
	}
}

// attemptSummary 把审计记录压成“名字✗ / 名字✓”的序列，便于在失败信息里阅读。
func attemptSummary(attempts []snapshot.AuditEntry) string {
	parts := make([]string, 0, len(attempts))
	for _, entry := range attempts {
		mark := "✓"
		if entry.Error != "" {
			mark = "✗"
		}
		parts = append(parts, entry.Snapshot+mark)
	}
	return strings.Join(parts, ", ")
}

// autoCheckpointNames 返回存储里按名排序的全部自动快照名。
func autoCheckpointNames(t *testing.T, mgr *snapshot.SnapshotManager) []string {
	t.Helper()
	var names []string
	for name := range checkpointNodeCounts(t, mgr) {
		if strings.HasPrefix(name, checkpointNamePrefix) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// TestCreateCheckpointDisabled 未挂快照管理器或关闭自动快照时不建快照、不留审计。
func TestCreateCheckpointDisabled(t *testing.T) {
	for _, store := range checkpointStores(t) {
		t.Run(store.name, func(t *testing.T) {
			mgr := store.newFunc(t)

			disabled := checkpointService(mgr)
			disabled.autoCheckpointFunc = func() bool { return false }
			if got := disabled.createCheckpoint(t.Context(), checkpointModel(1)); got != "" {
				t.Errorf("createCheckpoint() with auto checkpoint off = %q, want empty", got)
			}
			if got := checkpointService(nil).createCheckpoint(t.Context(), checkpointModel(1)); got != "" {
				t.Errorf("createCheckpoint() without snapshot manager = %q, want empty", got)
			}

			requireNodeCounts(t, mgr, map[string]int{})
			if attempts := checkpointAttempts(t, mgr); len(attempts) != 0 {
				t.Errorf("audit attempts = %v, want none", attemptSummary(attempts))
			}
		})
	}
}

// TestCheckpointNameFormat 自动快照沿用 fullsync-日期-时间 的秒级命名，返回的名字就是已提交的那份快照。
func TestCheckpointNameFormat(t *testing.T) {
	for _, store := range checkpointStores(t) {
		t.Run(store.name, func(t *testing.T) {
			mgr := store.newFunc(t)

			name := checkpointService(mgr).createCheckpoint(t.Context(), checkpointModel(2))

			if !checkpointBareNamePattern.MatchString(name) {
				t.Fatalf("createCheckpoint() name = %q, want fullsync-<YYYYMMDD-HHMMSS>", name)
			}
			requireNodeCounts(t, mgr, map[string]int{name: 2})
		})
	}
}

// TestCreateCheckpointNamedPicksFreeSuffix 本名可用就用本名；重名时依次改用 -2、-3，已有快照不被覆盖。
func TestCreateCheckpointNamedPicksFreeSuffix(t *testing.T) {
	cases := []struct {
		name  string
		taken []string // 已经被占用的名字
		want  string
	}{
		{name: "free", taken: nil, want: checkpointBaseName},
		{name: "base_taken", taken: []string{checkpointBaseName}, want: checkpointBaseName + "-2"},
		{name: "base_and_2_taken", taken: []string{checkpointBaseName, checkpointBaseName + "-2"}, want: checkpointBaseName + "-3"},
	}
	for _, store := range checkpointStores(t) {
		for _, tc := range cases {
			t.Run(store.name+"/"+tc.name, func(t *testing.T) {
				mgr := store.newFunc(t)
				createCheckpoints(t, mgr, tc.taken...)

				got := checkpointService(mgr).createCheckpointNamed(t.Context(), checkpointModel(3), checkpointBaseName)

				if got != tc.want {
					t.Fatalf("createCheckpointNamed() = %q, want %q", got, tc.want)
				}
				want := map[string]int{tc.want: 3}
				for _, name := range tc.taken {
					want[name] = 1
				}
				requireNodeCounts(t, mgr, want)
				requireAttemptTrail(t, checkpointAttempts(t, mgr), len(tc.taken), tc.taken, tc.want)
			})
		}
	}
}

// TestCreateCheckpointNamedStopsAtAttemptLimit 本名到 -10 全被占用时放弃：
// 返回空串、恰好试满 10 次、不建第 11 个快照，也不继续往后试。
func TestCreateCheckpointNamedStopsAtAttemptLimit(t *testing.T) {
	const wantAttempts = 10
	taken := []string{checkpointBaseName}
	for seq := 2; seq <= wantAttempts; seq++ {
		taken = append(taken, fmt.Sprintf("%s-%d", checkpointBaseName, seq))
	}
	for _, store := range checkpointStores(t) {
		t.Run(store.name, func(t *testing.T) {
			mgr := store.newFunc(t)
			createCheckpoints(t, mgr, taken...)

			got := checkpointService(mgr).createCheckpointNamed(t.Context(), checkpointModel(9), checkpointBaseName)

			if got != "" {
				t.Fatalf("createCheckpointNamed() = %q, want empty when all %d names are taken", got, wantAttempts)
			}
			// 预占的 10 次是成功记录，之后才是被拒绝的尝试。
			requireAttemptTrail(t, checkpointAttempts(t, mgr), len(taken), taken, "")
			want := make(map[string]int, len(taken))
			for _, name := range taken {
				want[name] = 1
			}
			requireNodeCounts(t, mgr, want)
		})
	}
}

// TestCreateCheckpointNamedRetriesOnlyOnDuplicate 只对“已存在”重试：
// 上下文已取消时只试一次就放弃，不改名再试。
func TestCreateCheckpointNamedRetriesOnlyOnDuplicate(t *testing.T) {
	for _, store := range checkpointStores(t) {
		t.Run(store.name, func(t *testing.T) {
			mgr := store.newFunc(t)
			ctx, cancel := context.WithCancel(t.Context())
			cancel()

			got := checkpointService(mgr).createCheckpointNamed(ctx, checkpointModel(1), checkpointBaseName)

			if got != "" {
				t.Fatalf("createCheckpointNamed() with canceled context = %q, want empty", got)
			}
			requireAttemptTrail(t, checkpointAttempts(t, mgr), 0, []string{checkpointBaseName}, "")
			requireNodeCounts(t, mgr, map[string]int{})
		})
	}
}

// TestCreateCheckpointNamedConcurrentCreators 多个创建者同时用同一个本名建快照
// （多实例共用一份存储时的情形）：每个创建者都拿到一个名字，互不相同，没有一份快照丢失或被覆盖。
func TestCreateCheckpointNamedConcurrentCreators(t *testing.T) {
	const creators = 8
	for _, store := range checkpointStores(t) {
		t.Run(store.name, func(t *testing.T) {
			mgr := store.newFunc(t)
			svc := checkpointService(mgr)

			got := make([]string, creators)
			start := make(chan struct{})
			var wg sync.WaitGroup
			for i := range got {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					got[i] = svc.createCheckpointNamed(t.Context(), checkpointModel(i+1), checkpointBaseName)
				}()
			}
			close(start)
			wg.Wait()

			want := make([]string, creators)
			want[0] = checkpointBaseName
			for i := 1; i < creators; i++ {
				want[i] = fmt.Sprintf("%s-%d", checkpointBaseName, i+1)
			}
			if !slices.Equal(slices.Sorted(slices.Values(got)), want) {
				t.Fatalf("names created concurrently = %v, want %v", got, want)
			}
			// 谁拿到哪个名字取决于调度，但每个创建者拿到的名字必须对应自己那份快照（节点数各不相同），说明没有谁覆盖谁。
			counts := checkpointNodeCounts(t, mgr)
			if len(counts) != creators {
				t.Fatalf("snapshots after concurrent creates = %v, want %d", counts, creators)
			}
			for i, name := range got {
				if counts[name] != i+1 {
					t.Errorf("creator %d got %q holding %d nodes, want its own snapshot with %d nodes", i, name, counts[name], i+1)
				}
			}
		})
	}
}

// TestFullSyncCheckpointsDoNotCollide 同一秒内连续多次全量同步，每次都留下自己的自动快照。
// 修复前快照名只精确到秒，第二次起因重名被存储拒绝，这些同步的快照直接丢失。
func TestFullSyncCheckpointsDoNotCollide(t *testing.T) {
	dataDir := filepath.Join("..", "..", "testdata", "mock_netbox")
	if _, err := os.Stat(dataDir); os.IsNotExist(err) {
		t.Skipf("testdata/mock_netbox not found at %s, skipping", dataDir)
	}
	const (
		syncs        = 5
		nodesPerSync = 21 // 与 TestFullSync_Success 一致：Device 3 + Interface 12 + ISIS 3 + Link 2 + Network_Slice 1
	)
	lock := snapshot.NewGraphLock()
	mgr := snapshot.NewSnapshotManager(&mockGraphDB{}, lock, t.TempDir(), checkpointStoreMaxActive,
		snapshot.WithSnapshotRepository(repository.NewMemSnapshotRepository()))
	registry := connector.NewConnectorRegistry()
	registry.Register(mock.NewMockConnector("mock-netbox", dataDir, []string{
		"Device", "Interface", "ISIS", "Link", "Network_Slice",
	}))
	reg := loadTestOntology(t)
	svc := NewSyncService(registry, normalizer.NewNormalizer(reg), assembler.NewGraphAssembler(reg),
		&mockGraphDB{}, lock, nopEventBus{}, nopEventBus{}, WithSnapshotManager(mgr))

	start := time.Now()
	for i := 1; i <= syncs; i++ {
		result, err := svc.FullSync(t.Context())
		if err != nil {
			t.Fatalf("FullSync() #%d error = %v", i, err)
		}
		if result.NodesCreated != nodesPerSync {
			t.Fatalf("FullSync() #%d NodesCreated = %d, want %d", i, result.NodesCreated, nodesPerSync)
		}
		if names := autoCheckpointNames(t, mgr); len(names) != i {
			t.Fatalf("after %d syncs auto snapshots = %v, want %d — a checkpoint was lost", i, names, i)
		}
	}

	names := autoCheckpointNames(t, mgr)
	wantCounts := make(map[string]int, len(names))
	for _, name := range names {
		wantCounts[name] = nodesPerSync
	}
	requireNodeCounts(t, mgr, wantCounts)
	// 五次同步若在 4 秒内跑完，至少两次落在同一秒，届时必然出现序号后缀。
	if elapsed := time.Since(start); elapsed < (syncs-1)*time.Second && !slices.ContainsFunc(names, checkpointSuffixedNamePattern.MatchString) {
		t.Errorf("auto snapshots = %v in %v: no sequence suffix, so two syncs shared one second undetected", names, elapsed)
	}
}
