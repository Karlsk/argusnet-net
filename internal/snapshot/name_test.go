package snapshot

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

const outsideSentinel = "sentinel"

// nameTestEnv 提供独立的快照目录与一个位于目录之外的哨兵文件，用来断言越界读写。
type nameTestEnv struct {
	snapDir string
	outside string
}

func newNameTestEnv(t *testing.T) nameTestEnv {
	t.Helper()
	root := t.TempDir()
	env := nameTestEnv{
		snapDir: filepath.Join(root, "snapshots"),
		outside: filepath.Join(root, "outside.yaml"),
	}
	if err := os.MkdirAll(env.snapDir, 0o755); err != nil {
		t.Fatalf("mkdir snap dir: %v", err)
	}
	if err := os.WriteFile(env.outside, []byte(outsideSentinel), 0o644); err != nil {
		t.Fatalf("write outside sentinel: %v", err)
	}
	return env
}

// assertOutsideIntact 断言快照目录之外的哨兵文件未被改写或删除。
func (e nameTestEnv) assertOutsideIntact(t *testing.T) {
	t.Helper()
	got, err := os.ReadFile(e.outside)
	if err != nil {
		t.Fatalf("outside file must stay intact: %v", err)
	}
	if string(got) != outsideSentinel {
		t.Errorf("outside file was overwritten: %q", got)
	}
}

// newLiveGraphManager 构造使用纯内存 PGMemoryGraph（无 PG）的管理器，并在 default 中预置一个在线节点。
func newLiveGraphManager(t *testing.T, env nameTestEnv, opts ...Option) (*SnapshotManager, graph.GraphDB) {
	t.Helper()
	ctx := context.Background()
	gdb, err := graph.NewPGMemoryGraph(ctx, nil, 5)
	if err != nil {
		t.Fatalf("NewPGMemoryGraph() error = %v", err)
	}
	live := []assembler.Node{{Labels: []string{"Resource", "Device"}, URI: "device:live", Props: map[string]any{"hostname": "live"}}}
	if err := gdb.BulkCreate(ctx, ReservedDBName, live, nil); err != nil {
		t.Fatalf("BulkCreate(default) error = %v", err)
	}
	mgr := NewSnapshotManager(gdb, NewGraphLock(), env.snapDir, 5, opts...)
	return mgr, gdb
}

// liveGraphURIs 返回在线图（default 逻辑 DB）全部节点 URI 的有序列表。
func liveGraphURIs(t *testing.T, gdb graph.GraphDB) []string {
	t.Helper()
	model, err := gdb.GetFullGraph(context.Background(), ReservedDBName)
	if err != nil {
		t.Fatalf("GetFullGraph(default) error = %v", err)
	}
	uris := make([]string, 0, len(model.Nodes))
	for _, n := range model.Nodes {
		uris = append(uris, n.URI)
	}
	slices.Sort(uris)
	return uris
}

// ---------------------------------------------------------------------------
// 名称规则
// ---------------------------------------------------------------------------

// TestValidateSnapshotName 验证黑名单规则：拒绝空名、保留名、路径元素、分隔符、控制字符、非法 UTF-8 与超长名称。
func TestValidateSnapshotName(t *testing.T) {
	valid := []string{
		"fullsync-20261221-103000",
		"snap-1",
		"before.upgrade_v2",
		"上线前备份",
		"a..b",
		" with spaces ",
		strings.Repeat("a", maxSnapshotNameBytes),
		strings.Repeat("界", 66), // 198 字节
	}
	for _, name := range valid {
		if err := validateSnapshotName(name); err != nil {
			t.Errorf("validateSnapshotName(%q) error = %v, want nil", name, err)
		}
	}

	invalid := []struct {
		name string
		why  string
	}{
		{"", "empty"},
		{"default", "reserved for the live graph"},
		{".", "relative path element"},
		{"..", "relative path element"},
		{"../outside", "slash"},
		{"a/b", "slash"},
		{`a\b`, "backslash"},
		{`..\..\x`, "backslash"},
		{"a\x00b", "control character"},
		{"a\nb", "control character"},
		{"\xff\xfe", "invalid utf-8"},
		{strings.Repeat("a", maxSnapshotNameBytes+1), "too long"},
		{strings.Repeat("界", 67), "201 bytes: too long"},
	}
	for _, tt := range invalid {
		err := validateSnapshotName(tt.name)
		if !errors.Is(err, ErrInvalidSnapshotName) {
			t.Errorf("validateSnapshotName(%q) error = %v, want ErrInvalidSnapshotName (%s)", tt.name, err, tt.why)
		}
	}
}

// TestValidateGraphName 验证 Diff 用的校验允许 default 表示在线图，其余规则与快照名校验一致。
func TestValidateGraphName(t *testing.T) {
	if err := validateGraphName(ReservedDBName); err != nil {
		t.Errorf("validateGraphName(default) error = %v, want nil: Diff uses it for the live graph", err)
	}
	for _, name := range []string{"", ".", "..", "../outside", "a/b", "a\x00b", strings.Repeat("a", maxSnapshotNameBytes+1)} {
		if err := validateGraphName(name); err == nil {
			t.Errorf("validateGraphName(%q) = nil, want error", name)
		}
	}
}

// TestDescribeName 验证名称回显：短名称原样带引号，超长名称截断，
// 控制字符与非法 UTF-8 被转义，回显不会换行伪造日志，也不会把整段输入带进错误信息。
func TestDescribeName(t *testing.T) {
	cases := []struct {
		name string
		want string
	}{
		{"snap-1", `"snap-1"`},
		{"a\nb\x00", `"a\nb\x00"`},
		{"\xff", `"\xff"`},
		{strings.Repeat("a", maxNameEchoBytes), `"` + strings.Repeat("a", maxNameEchoBytes) + `"`},
		{strings.Repeat("a", maxNameEchoBytes+1), `"` + strings.Repeat("a", maxNameEchoBytes) + `…"`},
		{"设备" + strings.Repeat("界", 30), `"设备` + strings.Repeat("界", 19) + `…"`},
	}
	for _, tt := range cases {
		if got := describeName(tt.name); got != tt.want {
			t.Errorf("describeName(%q) = %s, want %s", tt.name, got, tt.want)
		}
	}
}

// TestInvalidNameErrorIsBounded 验证名称非法时的错误信息只回显开头一小段：
// 错误信息会进入 HTTP 响应与日志，不能把超长或恶意的输入整段带回。
func TestInvalidNameErrorIsBounded(t *testing.T) {
	const limit = maxNameEchoBytes + 128
	huge := strings.Repeat("x", 1<<20)
	for _, err := range []error{validateSnapshotName(huge), validateGraphName(huge)} {
		if !errors.Is(err, ErrInvalidSnapshotName) {
			t.Fatalf("error = %v, want ErrInvalidSnapshotName", err)
		}
		if got := len(err.Error()); got > limit {
			t.Errorf("error message length = %d, want at most %d", got, limit)
		}
	}

	err := validateSnapshotName("a\nforged log line")
	if !errors.Is(err, ErrInvalidSnapshotName) {
		t.Fatalf("validateSnapshotName() error = %v, want ErrInvalidSnapshotName", err)
	}
	if strings.Contains(err.Error(), "\n") {
		t.Errorf("error message must escape control characters: %q", err.Error())
	}
}

// ---------------------------------------------------------------------------
// 入口校验：路径穿越（N2）与保留名（N1）
// ---------------------------------------------------------------------------

// TestSnapshotManager_Create_RejectsNameEscapingSnapDir 验证 Create 不会把归档写到快照目录之外。
func TestSnapshotManager_Create_RejectsNameEscapingSnapDir(t *testing.T) {
	env := newNameTestEnv(t)
	gdb := &mockGraphDB{getFullGraphResult: &assembler.GraphModel{
		Nodes: []assembler.Node{{Labels: []string{"Device"}, URI: "device:001"}},
	}}
	mgr := NewSnapshotManager(gdb, NewGraphLock(), env.snapDir, 5)

	_, err := mgr.Create(context.Background(), "../outside")
	if !errors.Is(err, ErrInvalidSnapshotName) {
		t.Fatalf("Create(../outside) error = %v, want ErrInvalidSnapshotName", err)
	}

	env.assertOutsideIntact(t)
	if len(gdb.getFullGraphCalls) != 0 {
		t.Errorf("Create must reject the name before touching the graph, GetFullGraph calls = %v", gdb.getFullGraphCalls)
	}
	if entries, readErr := os.ReadDir(env.snapDir); readErr != nil || len(entries) != 0 {
		t.Errorf("snap dir should stay empty, entries = %v (err = %v)", entries, readErr)
	}
	if _, cached := mgr.metaCache["../outside"]; cached {
		t.Error("rejected snapshot must not be cached")
	}
}

// TestSnapshotManager_Create_RejectsReservedName 验证 default 不能被登记为快照。
func TestSnapshotManager_Create_RejectsReservedName(t *testing.T) {
	env := newNameTestEnv(t)
	mgr := NewSnapshotManager(&mockGraphDB{}, NewGraphLock(), env.snapDir, 5)

	if _, err := mgr.Create(context.Background(), "default"); !errors.Is(err, ErrInvalidSnapshotName) {
		t.Fatalf("Create(default) error = %v, want ErrInvalidSnapshotName", err)
	}
	if _, err := os.Stat(filepath.Join(env.snapDir, "default.yaml")); !os.IsNotExist(err) {
		t.Errorf("default.yaml must not be created, stat err = %v", err)
	}
}

// TestSnapshotManager_Delete_NeverTouchesFilesOutsideSnapDir 验证 Delete 不会删除快照目录之外的文件。
func TestSnapshotManager_Delete_NeverTouchesFilesOutsideSnapDir(t *testing.T) {
	env := newNameTestEnv(t)
	mgr := NewSnapshotManager(&mockGraphDB{}, NewGraphLock(), env.snapDir, 5)

	// 修复前写入的越界名称仍可用来清理归档记录，但目录外的文件必须原样保留
	if err := mgr.Delete(context.Background(), "../outside"); err != nil {
		t.Fatalf("Delete(../outside) error = %v", err)
	}

	env.assertOutsideIntact(t)
}

// TestSnapshotManager_Delete_DefaultKeepsLiveGraph 验证 N1：default 是在线图而不是快照，
// 删除同名的遗留归档记录时绝不能清空在线图。
func TestSnapshotManager_Delete_DefaultKeepsLiveGraph(t *testing.T) {
	ctx := context.Background()
	env := newNameTestEnv(t)
	repo := repository.NewMemSnapshotRepository()
	mgr, gdb := newLiveGraphManager(t, env, WithSnapshotRepository(repo))

	// 修复前遗留的 default 归档：Repository 记录 + YAML 文件
	if err := repo.Create(ctx, &repository.SnapshotRecord{Name: "default", CreatedAt: time.Now(), Status: "active"}); err != nil {
		t.Fatalf("repo.Create(default) error = %v", err)
	}
	writeTestSnapshot(t, env.snapDir, "default",
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:legacy"}}, nil)

	if err := mgr.Delete(ctx, "default"); err != nil {
		t.Fatalf("Delete(default) error = %v", err)
	}

	if got := liveGraphURIs(t, gdb); !slices.Equal(got, []string{"device:live"}) {
		t.Errorf("live graph after Delete(default) = %v, want [device:live]", got)
	}
	if _, err := repo.GetByName(ctx, "default"); !errors.Is(err, repository.ErrSnapshotNotFound) {
		t.Errorf("legacy default record should be removed, GetByName error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(env.snapDir, "default.yaml")); !os.IsNotExist(err) {
		t.Errorf("legacy default.yaml should be removed, stat err = %v", err)
	}
}

// TestSnapshotManager_Delete_LegacyNestedNameCleansRecord 验证修复前写入的含分隔符的名称仍可清理记录，
// 且不会触碰快照目录之外的文件。
func TestSnapshotManager_Delete_LegacyNestedNameCleansRecord(t *testing.T) {
	ctx := context.Background()
	env := newNameTestEnv(t)
	repo := repository.NewMemSnapshotRepository()
	const legacy = "backup/2026"
	gdb := &mockGraphDB{hasDBResult: map[string]bool{legacy: true}}
	mgr := NewSnapshotManager(gdb, NewGraphLock(), env.snapDir, 5, WithSnapshotRepository(repo))
	if err := repo.Create(ctx, &repository.SnapshotRecord{Name: legacy, CreatedAt: time.Now(), Status: "active"}); err != nil {
		t.Fatalf("repo.Create(%q) error = %v", legacy, err)
	}

	if err := mgr.Delete(ctx, legacy); err != nil {
		t.Fatalf("Delete(%q) error = %v", legacy, err)
	}

	if !slices.Equal(gdb.clearDBCalls, []string{legacy}) {
		t.Errorf("ClearDB calls = %v, want [%s]", gdb.clearDBCalls, legacy)
	}
	if _, err := repo.GetByName(ctx, legacy); !errors.Is(err, repository.ErrSnapshotNotFound) {
		t.Errorf("legacy record should be removed, GetByName error = %v", err)
	}
	env.assertOutsideIntact(t)
}

// TestSnapshotManager_Restore_DefaultKeepsLiveGraph 验证 N1：恢复名为 default 的"快照"会清空在线图，必须拒绝。
func TestSnapshotManager_Restore_DefaultKeepsLiveGraph(t *testing.T) {
	env := newNameTestEnv(t)
	mgr, gdb := newLiveGraphManager(t, env)
	writeTestSnapshot(t, env.snapDir, "default",
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:legacy"}}, nil)

	if err := mgr.Restore(context.Background(), "default"); !errors.Is(err, ErrInvalidSnapshotName) {
		t.Fatalf("Restore(default) error = %v, want ErrInvalidSnapshotName", err)
	}

	if got := liveGraphURIs(t, gdb); !slices.Equal(got, []string{"device:live"}) {
		t.Errorf("live graph after Restore(default) = %v, want [device:live]", got)
	}
}

// TestSnapshotManager_EnsureLoaded_DefaultNeverLoadsArchive 验证在线图为空时，
// EnsureLoaded(default) 也不会把同名的遗留归档加载进在线图。
func TestSnapshotManager_EnsureLoaded_DefaultNeverLoadsArchive(t *testing.T) {
	ctx := context.Background()
	env := newNameTestEnv(t)
	gdb, err := graph.NewPGMemoryGraph(ctx, nil, 5)
	if err != nil {
		t.Fatalf("NewPGMemoryGraph() error = %v", err)
	}
	writeTestSnapshot(t, env.snapDir, "default",
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:legacy"}}, nil)
	mgr := NewSnapshotManager(gdb, NewGraphLock(), env.snapDir, 5)

	if err := mgr.EnsureLoaded(ctx, "default"); err != nil {
		t.Fatalf("EnsureLoaded(default) error = %v", err)
	}
	exists, err := gdb.HasDB(ctx, "default")
	if err != nil {
		t.Fatalf("HasDB(default) error = %v", err)
	}
	if exists {
		t.Error("legacy default archive must not be loaded into the live graph")
	}
}

// TestSnapshotManager_EnsureLoaded_RejectsNameEscapingSnapDir 验证 EnsureLoaded 不会读取并加载快照目录之外的文件。
func TestSnapshotManager_EnsureLoaded_RejectsNameEscapingSnapDir(t *testing.T) {
	env := newNameTestEnv(t)
	// 把目录外的哨兵换成一份合法的快照文档：修复前它会被成功加载进图
	writeTestSnapshot(t, filepath.Dir(env.outside), "outside",
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:outside"}}, nil)
	gdb := &mockGraphDB{}
	mgr := NewSnapshotManager(gdb, NewGraphLock(), env.snapDir, 5)

	err := mgr.EnsureLoaded(context.Background(), "../outside")
	if !errors.Is(err, ErrInvalidSnapshotName) {
		t.Fatalf("EnsureLoaded(../outside) error = %v, want ErrInvalidSnapshotName", err)
	}
	if len(gdb.bulkCreateCalls) != 0 {
		t.Errorf("BulkCreate calls = %+v, want none", gdb.bulkCreateCalls)
	}
}

// TestSnapshotManager_RejectsInvalidNames 验证其余入口同样拒绝越界名称与保留名，且不产生任何副作用。
func TestSnapshotManager_RejectsInvalidNames(t *testing.T) {
	nodes := []assembler.Node{{Labels: []string{"Device"}, URI: "device:001"}}
	cases := []struct {
		name string
		snap string
		run  func(ctx context.Context, mgr *SnapshotManager, snap string) error
	}{
		{"update_description/escape_dir", "../outside",
			func(ctx context.Context, mgr *SnapshotManager, snap string) error {
				return mgr.UpdateDescription(ctx, snap, "x")
			}},
		{"update_description/reserved", "default",
			func(ctx context.Context, mgr *SnapshotManager, snap string) error {
				return mgr.UpdateDescription(ctx, snap, "x")
			}},
		{"create_from_data/escape_dir", "../outside",
			func(ctx context.Context, mgr *SnapshotManager, snap string) error {
				_, err := mgr.CreateFromData(ctx, snap, nodes, nil)
				return err
			}},
		{"create_from_data/reserved", "default",
			func(ctx context.Context, mgr *SnapshotManager, snap string) error {
				_, err := mgr.CreateFromData(ctx, snap, nodes, nil)
				return err
			}},
		{"local_diff/escape_dir", "../outside",
			func(_ context.Context, mgr *SnapshotManager, snap string) error {
				_, err := mgr.LocalDiff(snap, "snap-a")
				return err
			}},
		{"restore/escape_dir", "../outside",
			func(ctx context.Context, mgr *SnapshotManager, snap string) error { return mgr.Restore(ctx, snap) }},
		{"restore/reserved", "default",
			func(ctx context.Context, mgr *SnapshotManager, snap string) error { return mgr.Restore(ctx, snap) }},
		{"diff/escape_dir", "../outside",
			func(ctx context.Context, mgr *SnapshotManager, snap string) error {
				_, err := mgr.Diff(ctx, "default", snap)
				return err
			}},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			env := newNameTestEnv(t)
			gdb := &mockGraphDB{}
			mgr := NewSnapshotManager(gdb, NewGraphLock(), env.snapDir, 5)

			if err := tt.run(context.Background(), mgr, tt.snap); !errors.Is(err, ErrInvalidSnapshotName) {
				t.Fatalf("error = %v, want ErrInvalidSnapshotName", err)
			}
			if len(gdb.bulkCreateCalls) != 0 || len(gdb.clearDBCalls) != 0 || len(gdb.cloneDBCalls) != 0 {
				t.Errorf("rejected call must not touch the graph: bulk=%+v clear=%v clone=%+v",
					gdb.bulkCreateCalls, gdb.clearDBCalls, gdb.cloneDBCalls)
			}
			env.assertOutsideIntact(t)
		})
	}
}

// ---------------------------------------------------------------------------
// 兼容：Diff 仍可用 default 表示在线图（前端"实时"选项依赖它）
// ---------------------------------------------------------------------------

// TestSnapshotManager_Diff_AllowsDefaultAsLiveGraph 验证收紧名称校验后，Diff(default, snap) 仍然可用。
func TestSnapshotManager_Diff_AllowsDefaultAsLiveGraph(t *testing.T) {
	ctx := context.Background()
	env := newNameTestEnv(t)
	mgr, gdb := newLiveGraphManager(t, env)
	if err := gdb.BulkCreate(ctx, "snap-s",
		[]assembler.Node{{Labels: []string{"Resource", "Device"}, URI: "device:snap"}}, nil); err != nil {
		t.Fatalf("BulkCreate(snap-s) error = %v", err)
	}

	diff, err := mgr.Diff(ctx, "default", "snap-s")
	if err != nil {
		t.Fatalf("Diff(default, snap-s) error = %v", err)
	}
	if len(diff.AddedNodes) != 1 || diff.AddedNodes[0].URI != "device:snap" {
		t.Errorf("AddedNodes = %+v, want [device:snap]", diff.AddedNodes)
	}
	if len(diff.RemovedNodes) != 1 || diff.RemovedNodes[0].URI != "device:live" {
		t.Errorf("RemovedNodes = %+v, want [device:live]", diff.RemovedNodes)
	}
}
