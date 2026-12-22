package snapshot

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gopkg.in/yaml.v3"
)

func TestSnapshotMetaFields(t *testing.T) {
	createdAt := time.Date(2024, 6, 15, 10, 30, 0, 0, time.UTC)
	meta := SnapshotMeta{
		Name:      "snap-20240615",
		CreatedAt: createdAt,
		NodeCount: 42,
		RelCount:  18,
		FilePath:  "/data/snapshots/snap-20240615.yaml",
	}

	if meta.Name != "snap-20240615" {
		t.Errorf("Name = %q, want %q", meta.Name, "snap-20240615")
	}
	if !meta.CreatedAt.Equal(createdAt) {
		t.Errorf("CreatedAt = %v, want %v", meta.CreatedAt, createdAt)
	}
	if meta.NodeCount != 42 {
		t.Errorf("NodeCount = %d, want 42", meta.NodeCount)
	}
	if meta.RelCount != 18 {
		t.Errorf("RelCount = %d, want 18", meta.RelCount)
	}
	if meta.FilePath != "/data/snapshots/snap-20240615.yaml" {
		t.Errorf("FilePath = %q, want %q", meta.FilePath, "/data/snapshots/snap-20240615.yaml")
	}
}

func TestSnapshotDiffFields(t *testing.T) {
	diff := SnapshotDiff{
		AddedNodes: []assembler.Node{
			{Labels: []string{"Device"}, URI: "device:NEW001", Props: map[string]any{"hostname": "new-router"}},
		},
		RemovedNodes: []assembler.Node{
			{Labels: []string{"Device"}, URI: "device:OLD001"},
		},
		AddedRels: []assembler.Relation{
			{Type: "HAS_INTERFACE", From: "device:NEW001", To: "iface:NEW001_eth0"},
		},
		RemovedRels: []assembler.Relation{
			{Type: "HAS_INTERFACE", From: "device:OLD001", To: "iface:OLD001_eth0"},
		},
	}

	if len(diff.AddedNodes) != 1 {
		t.Fatalf("AddedNodes count = %d, want 1", len(diff.AddedNodes))
	}
	if diff.AddedNodes[0].URI != "device:NEW001" {
		t.Errorf("AddedNodes[0].URI = %q, want %q", diff.AddedNodes[0].URI, "device:NEW001")
	}
	if len(diff.RemovedNodes) != 1 {
		t.Fatalf("RemovedNodes count = %d, want 1", len(diff.RemovedNodes))
	}
	if diff.RemovedNodes[0].URI != "device:OLD001" {
		t.Errorf("RemovedNodes[0].URI = %q, want %q", diff.RemovedNodes[0].URI, "device:OLD001")
	}
	if len(diff.AddedRels) != 1 {
		t.Fatalf("AddedRels count = %d, want 1", len(diff.AddedRels))
	}
	if diff.AddedRels[0].Type != "HAS_INTERFACE" {
		t.Errorf("AddedRels[0].Type = %q, want %q", diff.AddedRels[0].Type, "HAS_INTERFACE")
	}
	if len(diff.RemovedRels) != 1 {
		t.Fatalf("RemovedRels count = %d, want 1", len(diff.RemovedRels))
	}
	if diff.RemovedRels[0].From != "device:OLD001" {
		t.Errorf("RemovedRels[0].From = %q, want %q", diff.RemovedRels[0].From, "device:OLD001")
	}
}

func TestSnapshotDiffEmpty(t *testing.T) {
	diff := SnapshotDiff{}
	if diff.AddedNodes != nil {
		t.Errorf("expected nil AddedNodes for zero-value, got %v", diff.AddedNodes)
	}
	if diff.RemovedNodes != nil {
		t.Errorf("expected nil RemovedNodes for zero-value, got %v", diff.RemovedNodes)
	}
	if diff.AddedRels != nil {
		t.Errorf("expected nil AddedRels for zero-value, got %v", diff.AddedRels)
	}
	if diff.RemovedRels != nil {
		t.Errorf("expected nil RemovedRels for zero-value, got %v", diff.RemovedRels)
	}
}

// ---------------------------------------------------------------------------
// I-16: SnapshotManager 测试
// ---------------------------------------------------------------------------

// TestNewSnapshotManager 验证构造函数。
func TestNewSnapshotManager(t *testing.T) {
	gdb := &mockGraphDB{}
	lock := NewGraphLock()
	snapDir := t.TempDir()

	mgr := NewSnapshotManager(gdb, lock, snapDir, 5)
	if mgr == nil {
		t.Fatal("NewSnapshotManager() returned nil")
	}
}

// TestSnapshotManager_Create 验证 Create 通过 GetFullGraph 导出快照为 YAML 文件。
func TestSnapshotManager_Create(t *testing.T) {
	gdb := &mockGraphDB{
		getFullGraphResult: &assembler.GraphModel{
			Nodes: []assembler.Node{
				{Labels: []string{"Device"}, URI: "device:SN001", Props: map[string]any{"hostname": "router-01"}},
			},
		},
	}
	lock := NewGraphLock()
	snapDir := t.TempDir()

	mgr := NewSnapshotManager(gdb, lock, snapDir, 5)

	meta, err := mgr.Create(context.Background(), "snap-001")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	// 验证元数据
	if meta.Name != "snap-001" {
		t.Errorf("meta.Name = %q, want %q", meta.Name, "snap-001")
	}
	if meta.NodeCount < 0 {
		t.Errorf("meta.NodeCount = %d, want >= 0", meta.NodeCount)
	}

	// 验证 YAML 文件写入
	filePath := filepath.Join(snapDir, "snap-001.yaml")
	if _, err := os.Stat(filePath); os.IsNotExist(err) {
		t.Fatalf("YAML file not created at %s", filePath)
	}

	data, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("ReadFile error = %v", err)
	}
	if len(data) == 0 {
		t.Error("YAML file is empty")
	}
}

// TestSnapshotManager_Create_QueryError 验证 GetFullGraph 失败时 Create 返回错误。
func TestSnapshotManager_Create_QueryError(t *testing.T) {
	wantErr := errors.New("graphdb connection refused")
	gdb := &mockGraphDB{getFullGraphErr: wantErr}
	lock := NewGraphLock()
	snapDir := t.TempDir()

	mgr := NewSnapshotManager(gdb, lock, snapDir, 5)

	_, err := mgr.Create(context.Background(), "snap-err")
	if err == nil {
		t.Fatal("Create() should return error when Query fails")
	}
	if !errors.Is(err, wantErr) {
		t.Errorf("error should wrap original, got: %v", err)
	}
}

// TestSnapshotManager_List 验证列出所有 YAML 归档。
func TestSnapshotManager_List(t *testing.T) {
	gdb := &mockGraphDB{
		getFullGraphResult: &assembler.GraphModel{
			Nodes: []assembler.Node{
				{Labels: []string{"Device"}, URI: "device:SN001", Props: map[string]any{"hostname": "r1"}},
			},
		},
	}
	lock := NewGraphLock()
	snapDir := t.TempDir()

	mgr := NewSnapshotManager(gdb, lock, snapDir, 5)

	// 创建两个快照
	if _, err := mgr.Create(context.Background(), "snap-a"); err != nil {
		t.Fatalf("Create(snap-a) error = %v", err)
	}
	if _, err := mgr.Create(context.Background(), "snap-b"); err != nil {
		t.Fatalf("Create(snap-b) error = %v", err)
	}

	metas, err := mgr.List(context.Background())
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}

	if len(metas) != 2 {
		t.Errorf("List() returned %d snapshots, want 2", len(metas))
	}
}

// TestSnapshotManager_List_EmptyDir 验证空目录返回空切片。
func TestSnapshotManager_List_EmptyDir(t *testing.T) {
	gdb := &mockGraphDB{}
	lock := NewGraphLock()
	snapDir := t.TempDir()

	mgr := NewSnapshotManager(gdb, lock, snapDir, 5)

	metas, err := mgr.List(context.Background())
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}

	if len(metas) != 0 {
		t.Errorf("List() returned %d snapshots, want 0", len(metas))
	}
}

// TestSnapshotManager_Delete_ClearsNeo4j 验证 Delete 清理 Neo4j 逻辑 DB。
func TestSnapshotManager_Delete_ClearsNeo4j(t *testing.T) {
	gdb := &mockGraphDB{
		hasDBResult: map[string]bool{"snap-001": true},
	}
	lock := NewGraphLock()
	snapDir := t.TempDir()

	mgr := NewSnapshotManager(gdb, lock, snapDir, 5)

	err := mgr.Delete(context.Background(), "snap-001")
	if err != nil {
		t.Fatalf("Delete() error = %v", err)
	}

	// 验证 ClearDB 被调用
	if len(gdb.clearDBCalls) != 1 || gdb.clearDBCalls[0] != "snap-001" {
		t.Errorf("ClearDB calls = %v, want [snap-001]", gdb.clearDBCalls)
	}
}

// TestSnapshotManager_Delete_PreservesYAML 验证 Delete 同步清理 YAML 文件。
func TestSnapshotManager_Delete_PreservesYAML(t *testing.T) {
	gdb := &mockGraphDB{
		getFullGraphResult: &assembler.GraphModel{
			Nodes: []assembler.Node{
				{Labels: []string{"Device"}, URI: "device:SN001", Props: map[string]any{"hostname": "r1"}},
			},
		},
		hasDBResult: map[string]bool{"snap-keep": true},
	}
	lock := NewGraphLock()
	snapDir := t.TempDir()

	mgr := NewSnapshotManager(gdb, lock, snapDir, 5)

	// 先创建快照
	if _, err := mgr.Create(context.Background(), "snap-keep"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	filePath := filepath.Join(snapDir, "snap-keep.yaml")
	if _, err := os.Stat(filePath); os.IsNotExist(err) {
		t.Fatalf("YAML file not created")
	}

	// 删除快照
	if err := mgr.Delete(context.Background(), "snap-keep"); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}

	// YAML 文件应被同步删除
	if _, err := os.Stat(filePath); !os.IsNotExist(err) {
		t.Fatal("YAML file should be removed after Delete")
	}
}

// TestSnapshotManager_Delete_NonExistentDB 验证 DB 不存在时不报错。
func TestSnapshotManager_Delete_NonExistentDB(t *testing.T) {
	gdb := &mockGraphDB{
		hasDBResult: map[string]bool{"snap-gone": false},
	}
	lock := NewGraphLock()
	snapDir := t.TempDir()

	mgr := NewSnapshotManager(gdb, lock, snapDir, 5)

	err := mgr.Delete(context.Background(), "snap-gone")
	if err != nil {
		t.Fatalf("Delete() error = %v, want nil (DB does not exist)", err)
	}

	// ClearDB 不应被调用
	if len(gdb.clearDBCalls) != 0 {
		t.Errorf("ClearDB should not be called when DB doesn't exist, got %d calls", len(gdb.clearDBCalls))
	}
}

// ---------------------------------------------------------------------------
// YAML 快照测试辅助
// ---------------------------------------------------------------------------

// writeTestSnapshot 在指定目录创建测试用 YAML 快照文件。
func writeTestSnapshot(t *testing.T, dir, name string, nodes []yamlNodeItem, rels []yamlRelItem) {
	t.Helper()
	filePath := filepath.Join(dir, name+".yaml")
	f, err := os.Create(filePath)
	if err != nil {
		t.Fatalf("create file: %v", err)
	}
	defer f.Close()

	enc := yaml.NewEncoder(f)
	defer enc.Close()

	meta := yamlMetaDoc{
		Kind: "SnapshotMeta", Name: name, CreatedAt: time.Now(),
		NodeCount: len(nodes), RelCount: len(rels),
	}
	if err := enc.Encode(meta); err != nil {
		t.Fatalf("encode meta: %v", err)
	}
	if err := enc.Encode(yamlNodesDoc{Kind: "Nodes", Items: nodes}); err != nil {
		t.Fatalf("encode nodes: %v", err)
	}
	if err := enc.Encode(yamlRelsDoc{Kind: "Relations", Items: rels}); err != nil {
		t.Fatalf("encode rels: %v", err)
	}
}

// ---------------------------------------------------------------------------
// I-17: EnsureLoaded / Restore / Diff 测试
// ---------------------------------------------------------------------------

// TestSnapshotManager_EnsureLoaded_FromYAML HasDB=false → importFromYAML → BulkCreate。
func TestSnapshotManager_EnsureLoaded_FromYAML(t *testing.T) {
	snapDir := t.TempDir()
	writeTestSnapshot(t, snapDir, "snap-a",
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:001"}},
		nil,
	)

	gdb := &mockGraphDB{
		hasDBResult: map[string]bool{"snap-a": false},
	}
	mgr := NewSnapshotManager(gdb, NewGraphLock(), snapDir, 5)

	err := mgr.EnsureLoaded(context.Background(), "snap-a")
	if err != nil {
		t.Fatalf("EnsureLoaded() error = %v", err)
	}

	if len(gdb.bulkCreateCalls) != 1 {
		t.Fatalf("BulkCreate calls = %d, want 1", len(gdb.bulkCreateCalls))
	}
	call := gdb.bulkCreateCalls[0]
	if call.DB != "snap-a" {
		t.Errorf("BulkCreate DB = %q, want %q", call.DB, "snap-a")
	}
	if len(call.Nodes) != 1 || call.Nodes[0].URI != "device:001" {
		t.Errorf("BulkCreate nodes = %v, want 1 node with URI device:001", call.Nodes)
	}
}

// TestSnapshotManager_EnsureLoaded_AlreadyLoaded HasDB=true → 不调用 BulkCreate。
func TestSnapshotManager_EnsureLoaded_AlreadyLoaded(t *testing.T) {
	snapDir := t.TempDir()
	gdb := &mockGraphDB{
		hasDBResult: map[string]bool{"snap-a": true},
	}
	mgr := NewSnapshotManager(gdb, NewGraphLock(), snapDir, 5)

	err := mgr.EnsureLoaded(context.Background(), "snap-a")
	if err != nil {
		t.Fatalf("EnsureLoaded() error = %v", err)
	}

	if len(gdb.bulkCreateCalls) != 0 {
		t.Errorf("BulkCreate should not be called when DB exists, got %d calls", len(gdb.bulkCreateCalls))
	}
}

// TestSnapshotManager_EnsureLoaded_FileNotFound 不存在文件 → 返回 error。
func TestSnapshotManager_EnsureLoaded_FileNotFound(t *testing.T) {
	snapDir := t.TempDir()
	gdb := &mockGraphDB{
		hasDBResult: map[string]bool{"nonexistent": false},
	}
	mgr := NewSnapshotManager(gdb, NewGraphLock(), snapDir, 5)

	err := mgr.EnsureLoaded(context.Background(), "nonexistent")
	if err == nil {
		t.Fatal("EnsureLoaded() should return error for missing file")
	}
}

// TestSnapshotManager_Restore 恢复是一条原子替换：只调用 CloneDB(name, "default")，不再单独清空在线图。
func TestSnapshotManager_Restore(t *testing.T) {
	snapDir := t.TempDir()
	writeTestSnapshot(t, snapDir, "snap-a",
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:001"}},
		nil,
	)

	gdb := &mockGraphDB{
		hasDBResult: map[string]bool{"snap-a": false},
	}
	mgr := NewSnapshotManager(gdb, NewGraphLock(), snapDir, 5)

	err := mgr.Restore(context.Background(), "snap-a")
	if err != nil {
		t.Fatalf("Restore() error = %v", err)
	}

	// ClearDB("default") 绝不能单独出现：先清空再克隆会在两步之间留下空图
	if len(gdb.clearDBCalls) != 0 {
		t.Errorf("ClearDB calls = %v, want none: CloneDB replaces default atomically", gdb.clearDBCalls)
	}

	// CloneDB("snap-a", "default") 应被调用
	if len(gdb.cloneDBCalls) != 1 {
		t.Fatalf("CloneDB calls = %d, want 1", len(gdb.cloneDBCalls))
	}
	if gdb.cloneDBCalls[0].From != "snap-a" || gdb.cloneDBCalls[0].To != "default" {
		t.Errorf("CloneDB = %v, want {snap-a default}", gdb.cloneDBCalls[0])
	}
}

// TestSnapshotManager_Restore_LockAcquired Restore 期间外部 Lock 被阻塞。
func TestSnapshotManager_Restore_LockAcquired(t *testing.T) {
	snapDir := t.TempDir()
	writeTestSnapshot(t, snapDir, "snap-a",
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:001"}},
		nil,
	)

	hold := make(chan struct{})
	during := make(chan struct{})
	gdb := &mockGraphDB{
		hasDBResult:    map[string]bool{"snap-a": false},
		bulkCreateHold: hold,
		bulkCreateDuring: func() {
			close(during)
		},
	}
	lock := NewGraphLock()
	mgr := NewSnapshotManager(gdb, lock, snapDir, 5)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = mgr.Restore(context.Background(), "snap-a")
	}()

	// 等待 BulkCreate 开始（Restore 持有写锁）
	<-during

	// 尝试获取写锁，应被阻塞
	acquired := make(chan struct{})
	go func() {
		lock.Lock()
		close(acquired)
		lock.Unlock()
	}()

	select {
	case <-acquired:
		t.Error("Lock should be blocked during Restore")
	case <-time.After(100 * time.Millisecond):
		// 预期：锁被阻塞
	}

	// 释放 BulkCreate，让 Restore 完成
	close(hold)
	wg.Wait()

	// Restore 完成后锁应释放
	done := make(chan struct{})
	go func() {
		lock.Lock()
		lock.Unlock() //nolint:staticcheck // SA2001: 空临界区用于测试锁是否已释放
		close(done)
	}()
	select {
	case <-done:
		// 预期：锁已释放
	case <-time.After(time.Second):
		t.Error("Lock should be released after Restore completes")
	}
}

// TestSnapshotManager_Restore_LockReleasedOnError error 后锁释放。
func TestSnapshotManager_Restore_LockReleasedOnError(t *testing.T) {
	snapDir := t.TempDir()
	writeTestSnapshot(t, snapDir, "snap-a",
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:001"}},
		nil,
	)

	gdb := &mockGraphDB{
		hasDBResult:   map[string]bool{"snap-a": false},
		bulkCreateErr: errors.New("bulk create failed"),
	}
	lock := NewGraphLock()
	mgr := NewSnapshotManager(gdb, lock, snapDir, 5)

	err := mgr.Restore(context.Background(), "snap-a")
	if err == nil {
		t.Fatal("Restore() should return error")
	}

	// 锁应已释放
	done := make(chan struct{})
	go func() {
		lock.Lock()
		lock.Unlock() //nolint:staticcheck // SA2001: 空临界区用于测试锁是否已释放
		close(done)
	}()
	select {
	case <-done:
		// 预期
	case <-time.After(time.Second):
		t.Error("Lock should be released after Restore error")
	}
}

// TestSnapshotManager_Diff Cypher 差集查询。
func TestSnapshotManager_Diff(t *testing.T) {
	snapDir := t.TempDir()
	writeTestSnapshot(t, snapDir, "snap-a",
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:001"}},
		nil,
	)
	writeTestSnapshot(t, snapDir, "snap-b",
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:002"}},
		nil,
	)

	gdb := &mockGraphDB{
		hasDBResult: map[string]bool{"snap-a": false, "snap-b": false},
	}
	mgr := NewSnapshotManager(gdb, NewGraphLock(), snapDir, 5)

	diff, err := mgr.Diff(context.Background(), "snap-a", "snap-b")
	if err != nil {
		t.Fatalf("Diff() error = %v", err)
	}
	if diff == nil {
		t.Fatal("Diff() returned nil")
	}

	// EnsureLoaded 被调用两次
	if len(gdb.bulkCreateCalls) != 2 {
		t.Errorf("BulkCreate calls = %d, want 2", len(gdb.bulkCreateCalls))
	}

	// 改用强类型 DiffDBs 调用 1 次，零原始 Cypher Query 调用
	if len(gdb.diffDBsCalls) != 1 || gdb.diffDBsCalls[0] != [2]string{"snap-a", "snap-b"} {
		t.Errorf("DiffDBs calls = %v, want [[snap-a snap-b]]", gdb.diffDBsCalls)
	}
	if len(gdb.queryCalls) != 0 {
		t.Errorf("Query calls = %d, want 0 (zero Cypher)", len(gdb.queryCalls))
	}
}

// ---------------------------------------------------------------------------
// I-18: cleanup LRU 测试
// ---------------------------------------------------------------------------

// TestCleanup_UnderLimit 低于 maxActive 不清理。
func TestCleanup_UnderLimit(t *testing.T) {
	snapDir := t.TempDir()
	writeTestSnapshot(t, snapDir, "snap-a",
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:001"}}, nil,
	)

	gdb := &mockGraphDB{
		hasDBResult:   map[string]bool{"snap-a": false},
		listDBsResult: []string{"default", "snap-a"},
	}
	mgr := NewSnapshotManager(gdb, NewGraphLock(), snapDir, 3)

	err := mgr.EnsureLoaded(context.Background(), "snap-a")
	if err != nil {
		t.Fatalf("EnsureLoaded() error = %v", err)
	}

	if len(gdb.clearDBCalls) != 0 {
		t.Errorf("ClearDB should not be called under limit, got %v", gdb.clearDBCalls)
	}
}

// TestCleanup_OverLimit 超过 maxActive 清理最旧。
func TestCleanup_OverLimit(t *testing.T) {
	snapDir := t.TempDir()
	writeTestSnapshot(t, snapDir, "snap-c",
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:003"}}, nil,
	)

	gdb := &mockGraphDB{
		hasDBResult:   map[string]bool{"snap-c": false},
		listDBsResult: []string{"default", "snap-a", "snap-b", "snap-c"},
	}
	mgr := NewSnapshotManager(gdb, NewGraphLock(), snapDir, 2)

	err := mgr.EnsureLoaded(context.Background(), "snap-c")
	if err != nil {
		t.Fatalf("EnsureLoaded() error = %v", err)
	}

	// snap-a 和 snap-b 的 lastAccess 为零值（最旧），应被清理
	if len(gdb.clearDBCalls) != 1 {
		t.Fatalf("ClearDB calls = %d, want 1", len(gdb.clearDBCalls))
	}
	if gdb.clearDBCalls[0] != "snap-a" {
		t.Errorf("ClearDB should clear oldest (snap-a), got %q", gdb.clearDBCalls[0])
	}
}

// TestCleanup_NeverCleansDefault "default" 永不清理。
func TestCleanup_NeverCleansDefault(t *testing.T) {
	snapDir := t.TempDir()
	writeTestSnapshot(t, snapDir, "snap-a",
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:001"}}, nil,
	)

	gdb := &mockGraphDB{
		hasDBResult:   map[string]bool{"snap-a": false},
		listDBsResult: []string{"default", "snap-a"},
	}
	mgr := NewSnapshotManager(gdb, NewGraphLock(), snapDir, 1)

	err := mgr.EnsureLoaded(context.Background(), "snap-a")
	if err != nil {
		t.Fatalf("EnsureLoaded() error = %v", err)
	}

	// 只有 1 个快照 DB（snap-a），maxActive=1，无需清理
	// "default" 无论如何不应被清理
	for _, call := range gdb.clearDBCalls {
		if call == "default" {
			t.Error("cleanup should never clear 'default'")
		}
	}
}

// TestCleanup_TriggeredByEnsureLoaded EnsureLoaded 后自动触发 cleanup。
func TestCleanup_TriggeredByEnsureLoaded(t *testing.T) {
	snapDir := t.TempDir()
	writeTestSnapshot(t, snapDir, "snap-c",
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:003"}}, nil,
	)

	gdb := &mockGraphDB{
		hasDBResult:   map[string]bool{"snap-c": false},
		listDBsResult: []string{"default", "snap-a", "snap-b", "snap-c"},
	}
	mgr := NewSnapshotManager(gdb, NewGraphLock(), snapDir, 2)

	err := mgr.EnsureLoaded(context.Background(), "snap-c")
	if err != nil {
		t.Fatalf("EnsureLoaded() error = %v", err)
	}

	// cleanup 应被触发，清理最旧的 snap-a
	found := false
	for _, call := range gdb.clearDBCalls {
		if call == "snap-a" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("cleanup should have been triggered, ClearDB calls = %v", gdb.clearDBCalls)
	}
}

// ---------------------------------------------------------------------------
// V1-11: SnapshotDiff 数据结构扩展测试
// ---------------------------------------------------------------------------

// TestNodeChangeFields 验证 NodeChange 结构体字段赋值和读取。
func TestNodeChangeFields(t *testing.T) {
	nc := NodeChange{
		URI:   "device:001",
		Label: "Device",
		AddedFields: map[string]any{
			"hostname": "router-01",
		},
		RemovedFields: map[string]any{
			"old_field": "value",
		},
		ModifiedFields: map[string]FieldChange{
			"status": {OldValue: "up", NewValue: "down"},
		},
	}

	if nc.URI != "device:001" {
		t.Errorf("URI = %q, want %q", nc.URI, "device:001")
	}
	if nc.Label != "Device" {
		t.Errorf("Label = %q, want %q", nc.Label, "Device")
	}
	if len(nc.AddedFields) != 1 {
		t.Errorf("AddedFields len = %d, want 1", len(nc.AddedFields))
	}
	if len(nc.RemovedFields) != 1 {
		t.Errorf("RemovedFields len = %d, want 1", len(nc.RemovedFields))
	}
	if len(nc.ModifiedFields) != 1 {
		t.Errorf("ModifiedFields len = %d, want 1", len(nc.ModifiedFields))
	}
	if nc.ModifiedFields["status"].OldValue != "up" {
		t.Errorf("ModifiedFields[status].OldValue = %v, want %q", nc.ModifiedFields["status"].OldValue, "up")
	}
}

// TestFieldChangeFields 验证 FieldChange 结构体字段。
func TestFieldChangeFields(t *testing.T) {
	fc := FieldChange{
		OldValue: "active",
		NewValue: "inactive",
	}

	if fc.OldValue != "active" {
		t.Errorf("OldValue = %v, want %q", fc.OldValue, "active")
	}
	if fc.NewValue != "inactive" {
		t.Errorf("NewValue = %v, want %q", fc.NewValue, "inactive")
	}

	// 数值类型
	fcNum := FieldChange{OldValue: int(42), NewValue: float64(99.5)}
	if fcNum.OldValue != int(42) {
		t.Errorf("OldValue = %v, want 42", fcNum.OldValue)
	}
}

// TestRelChangeFields 验证 RelChange 结构体字段。
func TestRelChangeFields(t *testing.T) {
	rc := RelChange{
		Type: "HAS_INTERFACE",
		From: "device:001",
		To:   "iface:001_eth0",
		AddedFields: map[string]any{
			"bandwidth": 1000,
		},
		RemovedFields: map[string]any{
			"old_prop": "val",
		},
		ModifiedFields: map[string]FieldChange{
			"mtu": {OldValue: 1500, NewValue: 9000},
		},
	}

	if rc.Type != "HAS_INTERFACE" {
		t.Errorf("Type = %q, want %q", rc.Type, "HAS_INTERFACE")
	}
	if rc.From != "device:001" {
		t.Errorf("From = %q, want %q", rc.From, "device:001")
	}
	if rc.To != "iface:001_eth0" {
		t.Errorf("To = %q, want %q", rc.To, "iface:001_eth0")
	}
	if len(rc.AddedFields) != 1 {
		t.Errorf("AddedFields len = %d, want 1", len(rc.AddedFields))
	}
	if len(rc.RemovedFields) != 1 {
		t.Errorf("RemovedFields len = %d, want 1", len(rc.RemovedFields))
	}
	if len(rc.ModifiedFields) != 1 {
		t.Errorf("ModifiedFields len = %d, want 1", len(rc.ModifiedFields))
	}
}

// TestSnapshotDiffExtendedFields 验证 SnapshotDiff 的 ChangedNodes/ChangedRels 新字段。
func TestSnapshotDiffExtendedFields(t *testing.T) {
	diff := SnapshotDiff{
		AddedNodes:   []assembler.Node{{Labels: []string{"Device"}, URI: "device:NEW"}},
		RemovedNodes: []assembler.Node{{Labels: []string{"Device"}, URI: "device:OLD"}},
		AddedRels:    []assembler.Relation{{Type: "CONNECTS", From: "a", To: "b"}},
		RemovedRels:  []assembler.Relation{{Type: "CONNECTS", From: "c", To: "d"}},
		ChangedNodes: []NodeChange{
			{URI: "device:001", Label: "Device", ModifiedFields: map[string]FieldChange{
				"status": {OldValue: "up", NewValue: "down"},
			}},
		},
		ChangedRels: []RelChange{
			{Type: "HAS_INTERFACE", From: "device:001", To: "iface:001_eth0"},
		},
	}

	// 验证原有字段不受影响
	if len(diff.AddedNodes) != 1 {
		t.Errorf("AddedNodes = %d, want 1", len(diff.AddedNodes))
	}
	if len(diff.RemovedNodes) != 1 {
		t.Errorf("RemovedNodes = %d, want 1", len(diff.RemovedNodes))
	}

	// 验证新字段
	if len(diff.ChangedNodes) != 1 {
		t.Fatalf("ChangedNodes = %d, want 1", len(diff.ChangedNodes))
	}
	if diff.ChangedNodes[0].URI != "device:001" {
		t.Errorf("ChangedNodes[0].URI = %q, want %q", diff.ChangedNodes[0].URI, "device:001")
	}
	if diff.ChangedNodes[0].Label != "Device" {
		t.Errorf("ChangedNodes[0].Label = %q, want %q", diff.ChangedNodes[0].Label, "Device")
	}

	if len(diff.ChangedRels) != 1 {
		t.Fatalf("ChangedRels = %d, want 1", len(diff.ChangedRels))
	}
	if diff.ChangedRels[0].Type != "HAS_INTERFACE" {
		t.Errorf("ChangedRels[0].Type = %q, want %q", diff.ChangedRels[0].Type, "HAS_INTERFACE")
	}
}

// ---------------------------------------------------------------------------
// V1-13: Cypher Diff 属性级对比测试
// ---------------------------------------------------------------------------

// TestDiff_ChangedNodes 验证 Cypher Diff 方法正确报告节点属性级变更。
func TestDiff_ChangedNodes(t *testing.T) {
	snapDir := t.TempDir()
	writeTestSnapshot(t, snapDir, "snap-a",
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:001"}},
		nil,
	)
	writeTestSnapshot(t, snapDir, "snap-b",
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:001"}},
		nil,
	)

	gdb := &mockGraphDB{
		hasDBResult: map[string]bool{"snap-a": false, "snap-b": false},
		diffDBsResult: &graph.GraphDiff{
			ChangedNodes: []graph.NodeDiff{
				{
					URI:            "device:001",
					Label:          "Device",
					AddedFields:    map[string]any{"mtu": 9000},
					ModifiedFields: map[string]graph.FieldDiff{"status": {Old: "up", New: "down"}},
				},
			},
		},
	}
	mgr := NewSnapshotManager(gdb, NewGraphLock(), snapDir, 5)

	diff, err := mgr.Diff(context.Background(), "snap-a", "snap-b")
	if err != nil {
		t.Fatalf("Diff() error = %v", err)
	}

	// 验证 ChangedNodes
	if len(diff.ChangedNodes) != 1 {
		t.Fatalf("ChangedNodes = %d, want 1", len(diff.ChangedNodes))
	}
	nc := diff.ChangedNodes[0]
	if nc.URI != "device:001" {
		t.Errorf("URI = %q, want %q", nc.URI, "device:001")
	}
	if nc.Label != "Device" {
		t.Errorf("Label = %q, want %q (MostSpecificLabel)", nc.Label, "Device")
	}
	// status 从 up 变为 down → ModifiedFields
	if len(nc.ModifiedFields) != 1 {
		t.Errorf("ModifiedFields len = %d, want 1", len(nc.ModifiedFields))
	}
	statusFC, ok := nc.ModifiedFields["status"]
	if !ok {
		t.Error("ModifiedFields[status] not found")
	} else {
		if statusFC.OldValue != "up" || statusFC.NewValue != "down" {
			t.Errorf("status FieldChange = {%v, %v}, want {up, down}", statusFC.OldValue, statusFC.NewValue)
		}
	}
	// mtu 在 b 中有而 a 中无 → AddedFields
	if len(nc.AddedFields) != 1 {
		t.Errorf("AddedFields len = %d, want 1", len(nc.AddedFields))
	}
	if nc.AddedFields["mtu"] != 9000 {
		t.Errorf("AddedFields[mtu] = %v, want 9000", nc.AddedFields["mtu"])
	}
}

// TestDiff_ChangedRels 验证 Cypher Diff 方法正确报告关系属性级变更。
func TestDiff_ChangedRels(t *testing.T) {
	snapDir := t.TempDir()
	writeTestSnapshot(t, snapDir, "snap-a",
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:001"}},
		nil,
	)
	writeTestSnapshot(t, snapDir, "snap-b",
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:001"}},
		nil,
	)

	gdb := &mockGraphDB{
		hasDBResult: map[string]bool{"snap-a": false, "snap-b": false},
		diffDBsResult: &graph.GraphDiff{
			ChangedRels: []graph.RelDiff{
				{
					Type:           "CONNECTS",
					From:           "device:001",
					To:             "device:002",
					ModifiedFields: map[string]graph.FieldDiff{"bandwidth": {Old: 100, New: 200}},
				},
			},
		},
	}
	mgr := NewSnapshotManager(gdb, NewGraphLock(), snapDir, 5)

	diff, err := mgr.Diff(context.Background(), "snap-a", "snap-b")
	if err != nil {
		t.Fatalf("Diff() error = %v", err)
	}

	if len(diff.ChangedRels) != 1 {
		t.Fatalf("ChangedRels = %d, want 1", len(diff.ChangedRels))
	}
	rc := diff.ChangedRels[0]
	if rc.Type != "CONNECTS" {
		t.Errorf("Type = %q, want %q", rc.Type, "CONNECTS")
	}
	if rc.From != "device:001" {
		t.Errorf("From = %q, want %q", rc.From, "device:001")
	}
	if rc.To != "device:002" {
		t.Errorf("To = %q, want %q", rc.To, "device:002")
	}
	if len(rc.ModifiedFields) != 1 {
		t.Fatalf("ModifiedFields len = %d, want 1", len(rc.ModifiedFields))
	}
	bwFC, ok := rc.ModifiedFields["bandwidth"]
	if !ok {
		t.Error("ModifiedFields[bandwidth] not found")
	} else {
		if bwFC.OldValue != 100 || bwFC.NewValue != 200 {
			t.Errorf("bandwidth FieldChange = {%v, %v}, want {100, 200}", bwFC.OldValue, bwFC.NewValue)
		}
	}
}

// TestDiff_NoPropertyChange 验证无属性变更时 ChangedNodes/ChangedRels 为空。
func TestDiff_NoPropertyChange(t *testing.T) {
	snapDir := t.TempDir()
	writeTestSnapshot(t, snapDir, "snap-a",
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:001"}},
		nil,
	)
	writeTestSnapshot(t, snapDir, "snap-b",
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:001"}},
		nil,
	)

	gdb := &mockGraphDB{
		hasDBResult:   map[string]bool{"snap-a": false, "snap-b": false},
		diffDBsResult: &graph.GraphDiff{},
	}
	mgr := NewSnapshotManager(gdb, NewGraphLock(), snapDir, 5)

	diff, err := mgr.Diff(context.Background(), "snap-a", "snap-b")
	if err != nil {
		t.Fatalf("Diff() error = %v", err)
	}

	if len(diff.ChangedNodes) != 0 {
		t.Errorf("ChangedNodes = %d, want 0", len(diff.ChangedNodes))
	}
	if len(diff.ChangedRels) != 0 {
		t.Errorf("ChangedRels = %d, want 0", len(diff.ChangedRels))
	}
}

// TestDiff_QueryCount 验证 Diff 方法走强类型 DiffDBs 且零原始 Cypher Query 调用。
func TestDiff_QueryCount(t *testing.T) {
	snapDir := t.TempDir()
	writeTestSnapshot(t, snapDir, "snap-a",
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:001"}},
		nil,
	)
	writeTestSnapshot(t, snapDir, "snap-b",
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:002"}},
		nil,
	)

	gdb := &mockGraphDB{
		hasDBResult:   map[string]bool{"snap-a": false, "snap-b": false},
		diffDBsResult: &graph.GraphDiff{},
	}
	mgr := NewSnapshotManager(gdb, NewGraphLock(), snapDir, 5)

	_, err := mgr.Diff(context.Background(), "snap-a", "snap-b")
	if err != nil {
		t.Fatalf("Diff() error = %v", err)
	}

	if len(gdb.diffDBsCalls) != 1 {
		t.Errorf("DiffDBs calls = %d, want 1", len(gdb.diffDBsCalls))
	}
	if len(gdb.queryCalls) != 0 {
		t.Errorf("Query calls = %d, want 0", len(gdb.queryCalls))
	}
}

// ---------------------------------------------------------------------------
// V1-17: MetaCache 测试
// ---------------------------------------------------------------------------

// TestImportMetaOnly_ValidFile 验证只解析第一个 YAML 文档（meta），返回正确的 SnapshotMeta。
func TestImportMetaOnly_ValidFile(t *testing.T) {
	snapDir := t.TempDir()
	writeTestSnapshot(t, snapDir, "snap-meta",
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:001"}},
		[]yamlRelItem{{Type: "CONNECTS", From: "device:001", To: "device:002"}},
	)

	filePath := filepath.Join(snapDir, "snap-meta.yaml")
	meta, err := importMetaOnly(filePath)
	if err != nil {
		t.Fatalf("importMetaOnly() error = %v", err)
	}
	if meta.Name != "snap-meta" {
		t.Errorf("Name = %q, want %q", meta.Name, "snap-meta")
	}
	if meta.NodeCount != 1 {
		t.Errorf("NodeCount = %d, want 1", meta.NodeCount)
	}
	if meta.RelCount != 1 {
		t.Errorf("RelCount = %d, want 1", meta.RelCount)
	}
	if meta.FilePath != filePath {
		t.Errorf("FilePath = %q, want %q", meta.FilePath, filePath)
	}
}

// TestImportMetaOnly_FileNotFound 不存在文件返回错误。
func TestImportMetaOnly_FileNotFound(t *testing.T) {
	_, err := importMetaOnly("/nonexistent/path/snap.yaml")
	if err == nil {
		t.Fatal("importMetaOnly() should return error for missing file")
	}
}

// TestImportMetaOnly_InvalidYAML 损坏 YAML 返回错误。
func TestImportMetaOnly_InvalidYAML(t *testing.T) {
	snapDir := t.TempDir()
	filePath := filepath.Join(snapDir, "bad.yaml")
	// 使用 YAML 序列无法解析为结构体，触发 Decode 错误
	if err := os.WriteFile(filePath, []byte("- item1\n- item2\n"), 0644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	_, err := importMetaOnly(filePath)
	if err == nil {
		t.Fatal("importMetaOnly() should return error for invalid YAML")
	}
}

// TestList_SecondCallFromCache 第一次 List 触发 warmCache，第二次从缓存返回。
func TestList_SecondCallFromCache(t *testing.T) {
	snapDir := t.TempDir()
	writeTestSnapshot(t, snapDir, "snap-a",
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:001"}}, nil,
	)
	writeTestSnapshot(t, snapDir, "snap-b",
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:002"}}, nil,
	)

	gdb := &mockGraphDB{}
	mgr := NewSnapshotManager(gdb, NewGraphLock(), snapDir, 5)

	// 第一次 List: 触发 warmCache
	metas1, err := mgr.List(context.Background())
	if err != nil {
		t.Fatalf("List() #1 error = %v", err)
	}
	if len(metas1) != 2 {
		t.Fatalf("List() #1 returned %d, want 2", len(metas1))
	}

	// 第二次 List: 从缓存返回
	metas2, err := mgr.List(context.Background())
	if err != nil {
		t.Fatalf("List() #2 error = %v", err)
	}
	if len(metas2) != 2 {
		t.Errorf("List() #2 returned %d, want 2", len(metas2))
	}

	// 验证结果一致
	names1 := make(map[string]bool)
	for _, m := range metas1 {
		names1[m.Name] = true
	}
	for _, m := range metas2 {
		if !names1[m.Name] {
			t.Errorf("List() #2 has %q not in #1", m.Name)
		}
	}
}

// TestList_EmptyDir_NoCache 空目录时 List 返回空切片。
func TestList_EmptyDir_NoCache(t *testing.T) {
	gdb := &mockGraphDB{}
	mgr := NewSnapshotManager(gdb, NewGraphLock(), t.TempDir(), 5)

	metas, err := mgr.List(context.Background())
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(metas) != 0 {
		t.Errorf("List() returned %d, want 0", len(metas))
	}
}

// TestCreate_ListImmediatelyVisible Create 后 List 立即可见新快照。
func TestCreate_ListImmediatelyVisible(t *testing.T) {
	gdb := &mockGraphDB{
		getFullGraphResult: &assembler.GraphModel{
			Nodes: []assembler.Node{
				{Labels: []string{"Device"}, URI: "device:SN001", Props: map[string]any{"hostname": "r1"}},
			},
		},
	}
	lock := NewGraphLock()
	snapDir := t.TempDir()
	mgr := NewSnapshotManager(gdb, lock, snapDir, 5)

	// Create 快照
	meta, err := mgr.Create(context.Background(), "snap-new")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if meta.Name != "snap-new" {
		t.Fatalf("Create() meta.Name = %q, want %q", meta.Name, "snap-new")
	}

	// List 应立即包含新快照
	metas, err := mgr.List(context.Background())
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	found := false
	for _, m := range metas {
		if m.Name == "snap-new" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("List() should contain snap-new after Create, got %v", metas)
	}
}

// TestDelete_ListImmediatelyInvisible Delete 后 List 立即不可见该快照。
func TestDelete_ListImmediatelyInvisible(t *testing.T) {
	gdb := &mockGraphDB{
		getFullGraphResult: &assembler.GraphModel{
			Nodes: []assembler.Node{
				{Labels: []string{"Device"}, URI: "device:SN001", Props: map[string]any{"hostname": "r1"}},
			},
		},
		hasDBResult: map[string]bool{"snap-del": true},
	}
	lock := NewGraphLock()
	snapDir := t.TempDir()
	mgr := NewSnapshotManager(gdb, lock, snapDir, 5)

	// Create 快照
	if _, err := mgr.Create(context.Background(), "snap-del"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	// 确认 List 可见
	metas, _ := mgr.List(context.Background())
	if len(metas) != 1 {
		t.Fatalf("List() before delete = %d, want 1", len(metas))
	}

	// Delete 快照
	if err := mgr.Delete(context.Background(), "snap-del"); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}

	// List 应立即不可见
	metas, err := mgr.List(context.Background())
	if err != nil {
		t.Fatalf("List() after delete error = %v", err)
	}
	for _, m := range metas {
		if m.Name == "snap-del" {
			t.Errorf("List() should not contain snap-del after Delete")
		}
	}
}

// TestList_ConcurrentNoRace 多 goroutine 并发调用 List，配合 -race 无 data race。
func TestList_ConcurrentNoRace(t *testing.T) {
	snapDir := t.TempDir()
	for i := 0; i < 5; i++ {
		name := fmt.Sprintf("snap-%d", i)
		writeTestSnapshot(t, snapDir, name,
			[]yamlNodeItem{{Labels: []string{"Device"}, URI: fmt.Sprintf("device:%d", i)}}, nil,
		)
	}

	gdb := &mockGraphDB{}
	mgr := NewSnapshotManager(gdb, NewGraphLock(), snapDir, 5)

	const goroutines = 10
	var wg sync.WaitGroup
	wg.Add(goroutines)
	for i := 0; i < goroutines; i++ {
		go func() {
			defer wg.Done()
			metas, err := mgr.List(context.Background())
			if err != nil {
				t.Errorf("List() error = %v", err)
				return
			}
			if len(metas) != 5 {
				t.Errorf("List() returned %d, want 5", len(metas))
			}
		}()
	}
	wg.Wait()
}

// TestWarmCache_PopulatesCache 验证 warmCache 后 metaCache 包含所有快照。
func TestWarmCache_PopulatesCache(t *testing.T) {
	snapDir := t.TempDir()
	writeTestSnapshot(t, snapDir, "snap-x",
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:001"}}, nil,
	)
	writeTestSnapshot(t, snapDir, "snap-y",
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:002"}}, nil,
	)

	gdb := &mockGraphDB{}
	mgr := NewSnapshotManager(gdb, NewGraphLock(), snapDir, 5)

	// warmCache 通过 List 触发
	metas, err := mgr.List(context.Background())
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(metas) != 2 {
		t.Fatalf("List() returned %d, want 2", len(metas))
	}

	// 验证缓存已填充
	mgr.cacheMu.RLock()
	cacheLen := len(mgr.metaCache)
	_, hasX := mgr.metaCache["snap-x"]
	_, hasY := mgr.metaCache["snap-y"]
	mgr.cacheMu.RUnlock()

	if cacheLen != 2 {
		t.Errorf("metaCache len = %d, want 2", cacheLen)
	}
	if !hasX {
		t.Error("metaCache missing snap-x")
	}
	if !hasY {
		t.Error("metaCache missing snap-y")
	}
}

// ---------------------------------------------------------------------------
// V1-20: TTL 保留策略测试
// ---------------------------------------------------------------------------

// writeTestSnapshotWithTime 创建自定义 CreatedAt 的测试用 YAML 快照文件。
func writeTestSnapshotWithTime(t *testing.T, dir, name string, createdAt time.Time, nodes []yamlNodeItem, rels []yamlRelItem) {
	t.Helper()
	filePath := filepath.Join(dir, name+".yaml")
	f, err := os.Create(filePath)
	if err != nil {
		t.Fatalf("create file: %v", err)
	}
	defer f.Close()

	enc := yaml.NewEncoder(f)
	defer enc.Close()

	meta := yamlMetaDoc{
		Kind: "SnapshotMeta", Name: name, CreatedAt: createdAt,
		NodeCount: len(nodes), RelCount: len(rels),
	}
	if err := enc.Encode(meta); err != nil {
		t.Fatalf("encode meta: %v", err)
	}
	if err := enc.Encode(yamlNodesDoc{Kind: "Nodes", Items: nodes}); err != nil {
		t.Fatalf("encode nodes: %v", err)
	}
	if err := enc.Encode(yamlRelsDoc{Kind: "Relations", Items: rels}); err != nil {
		t.Fatalf("encode rels: %v", err)
	}
}

// TC-TTL01: retentionDays=0 不自动清理
func TestCleanupExpired_RetentionDaysZero_NoCleanup(t *testing.T) {
	snapDir := t.TempDir()
	old := time.Now().AddDate(0, 0, -60)

	writeTestSnapshotWithTime(t, snapDir, "snap-old-1", old,
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:001"}}, nil)
	writeTestSnapshotWithTime(t, snapDir, "snap-old-2", old,
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:002"}}, nil)

	gdb := &mockGraphDB{}
	mgr := NewSnapshotManager(gdb, NewGraphLock(), snapDir, 5)
	// retentionDays 默认为 0，不设置

	// 预热 metaCache
	if _, err := mgr.List(context.Background()); err != nil {
		t.Fatalf("List() error = %v", err)
	}

	// Create 触发 cleanupExpired
	if _, err := mgr.Create(context.Background(), "snap-new"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	// 验证: 两个旧快照仍在 metaCache 中（未被清理）
	mgr.cacheMu.RLock()
	_, hasOld1 := mgr.metaCache["snap-old-1"]
	_, hasOld2 := mgr.metaCache["snap-old-2"]
	cacheLen := len(mgr.metaCache)
	mgr.cacheMu.RUnlock()

	if !hasOld1 {
		t.Error("snap-old-1 should still be in metaCache when retentionDays=0")
	}
	if !hasOld2 {
		t.Error("snap-old-2 should still be in metaCache when retentionDays=0")
	}
	// snap-new + 2 old = 3
	if cacheLen != 3 {
		t.Errorf("metaCache len = %d, want 3", cacheLen)
	}
}

// TC-TTL02: retentionDays>0 自动清理过期快照
func TestCleanupExpired_RetentionDaysPositive_CleansExpired(t *testing.T) {
	snapDir := t.TempDir()
	oldTime := time.Now().AddDate(0, 0, -60)
	newTime := time.Now().AddDate(0, 0, -1)

	writeTestSnapshotWithTime(t, snapDir, "snap-old", oldTime,
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:001"}}, nil)
	writeTestSnapshotWithTime(t, snapDir, "snap-new", newTime,
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:002"}}, nil)

	gdb := &mockGraphDB{
		hasDBResult: map[string]bool{"snap-old": true},
	}
	mgr := NewSnapshotManager(gdb, NewGraphLock(), snapDir, 5)
	mgr.SetRetentionDays(30)

	// 预热 metaCache
	if _, err := mgr.List(context.Background()); err != nil {
		t.Fatalf("List() error = %v", err)
	}

	// Create 触发 cleanupExpired
	if _, err := mgr.Create(context.Background(), "snap-now"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	// 验证: snap-old 被清理，snap-new 保留，snap-now 新建
	mgr.cacheMu.RLock()
	_, hasOld := mgr.metaCache["snap-old"]
	_, hasNew := mgr.metaCache["snap-new"]
	_, hasNow := mgr.metaCache["snap-now"]
	cacheLen := len(mgr.metaCache)
	mgr.cacheMu.RUnlock()

	if hasOld {
		t.Error("snap-old should have been cleaned up (60 days > 30 days TTL)")
	}
	if !hasNew {
		t.Error("snap-new should still be in metaCache (1 day < 30 days TTL)")
	}
	if !hasNow {
		t.Error("snap-now should be in metaCache (just created)")
	}
	if cacheLen != 2 {
		t.Errorf("metaCache len = %d, want 2", cacheLen)
	}

	// 验证 HasDB 被调用检查 snap-old
	var hasDBCalled bool
	for _, call := range gdb.clearDBCalls {
		if call == "snap-old" {
			hasDBCalled = true
		}
	}
	if !hasDBCalled {
		t.Error("ClearDB should have been called for snap-old")
	}
}

// TC-TTL03: auto_delete 审计日志记录
func TestCleanupExpired_AutoDeleteAuditLog(t *testing.T) {
	snapDir := t.TempDir()
	oldTime := time.Now().AddDate(0, 0, -60)

	writeTestSnapshotWithTime(t, snapDir, "snap-expired", oldTime,
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:001"}}, nil)

	gdb := &mockGraphDB{
		hasDBResult: map[string]bool{"snap-expired": true},
	}
	mgr := NewSnapshotManager(gdb, NewGraphLock(), snapDir, 5)
	mgr.SetRetentionDays(30)

	// 预热 metaCache
	if _, err := mgr.List(context.Background()); err != nil {
		t.Fatalf("List() error = %v", err)
	}

	// Create 触发 cleanupExpired
	if _, err := mgr.Create(context.Background(), "snap-now"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	// 验证: 审计日志包含 auto_delete 条目
	entries := mgr.AuditLog().Query(AuditFilter{Action: "auto_delete"})
	if len(entries) == 0 {
		t.Fatal("expected auto_delete audit entry, got none")
	}

	found := false
	for _, e := range entries {
		if e.Snapshot == "snap-expired" && e.Actor == "system" && e.Detail == "expired TTL cleanup" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected auto_delete entry for snap-expired, entries: %+v", entries)
	}
}

// TC-TTL04: 服务重启未预热 metaCache 时，磁盘上的历史超期文件仍能被正确扫描并清理
func TestCleanupExpired_UnwarmedDiskSnapshots_Cleaned(t *testing.T) {
	snapDir := t.TempDir()
	oldTime := time.Now().AddDate(0, 0, -60)

	writeTestSnapshotWithTime(t, snapDir, "snap-disk-old", oldTime,
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:001"}}, nil)

	gdb := &mockGraphDB{
		hasDBResult: map[string]bool{"snap-disk-old": true},
	}
	// 不调用 List()，模拟服务初次启动，此时 metaCache 为空且 cacheReady=false
	mgr := NewSnapshotManager(gdb, NewGraphLock(), snapDir, 5)
	mgr.SetRetentionDays(30)

	mgr.CleanupExpired(context.Background())

	// 验证磁盘上的 YAML 归档文件已被物理删除
	filePath := filepath.Join(snapDir, "snap-disk-old.yaml")
	if _, err := os.Stat(filePath); !os.IsNotExist(err) {
		t.Errorf("expired snapshot file %s should have been removed from disk", filePath)
	}

	// 验证审计日志记录了 auto_delete
	entries := mgr.AuditLog().Query(AuditFilter{Action: "auto_delete"})
	found := false
	for _, e := range entries {
		if e.Snapshot == "snap-disk-old" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected auto_delete audit entry for snap-disk-old, entries: %+v", entries)
	}
}

// TC-TTL05: 注入 Repository 场景下，超期快照从 Repository 和磁盘同步清理
func TestCleanupExpired_WithRepository(t *testing.T) {
	snapDir := t.TempDir()
	oldTime := time.Now().AddDate(0, 0, -60)

	writeTestSnapshotWithTime(t, snapDir, "snap-repo-old", oldTime,
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:001"}}, nil)

	repo := repository.NewMemSnapshotRepository()
	_ = repo.Create(context.Background(), &repository.SnapshotRecord{
		Name:      "snap-repo-old",
		CreatedAt: oldTime,
		FilePath:  filepath.Join(snapDir, "snap-repo-old.yaml"),
		Status:    "active",
	})

	gdb := &mockGraphDB{
		hasDBResult: map[string]bool{"snap-repo-old": true},
	}
	mgr := NewSnapshotManager(gdb, NewGraphLock(), snapDir, 5, WithSnapshotRepository(repo))
	mgr.SetRetentionDays(30)

	mgr.CleanupExpired(context.Background())

	// 验证 Repository 中的记录已被删除
	if _, err := repo.GetByName(context.Background(), "snap-repo-old"); !errors.Is(err, repository.ErrSnapshotNotFound) {
		t.Errorf("record should have been deleted from repository, got err: %v", err)
	}

	// 验证磁盘文件已被删除
	filePath := filepath.Join(snapDir, "snap-repo-old.yaml")
	if _, err := os.Stat(filePath); !os.IsNotExist(err) {
		t.Errorf("snapshot file %s should have been removed from disk", filePath)
	}
}

// ---------------------------------------------------------------------------
// V1-21: MetaCache 测试
// ---------------------------------------------------------------------------

// TC-MC01: List 第二次调用命中缓存，耗时 < 1ms。
func TestMetaCache_ListPerformance(t *testing.T) {
	snapDir := t.TempDir()
	for i := 0; i < 10; i++ {
		writeTestSnapshotWithTime(t, snapDir, fmt.Sprintf("snap-perf-%02d", i), time.Now(),
			[]yamlNodeItem{{Labels: []string{"Device"}, URI: fmt.Sprintf("device:%d", i)}}, nil)
	}

	gdb := &mockGraphDB{}
	mgr := NewSnapshotManager(gdb, NewGraphLock(), snapDir, 5)

	// 第一次 List() 触发 warmCache
	if _, err := mgr.List(context.Background()); err != nil {
		t.Fatalf("first List() error = %v", err)
	}

	// 第二次 List() 应命中缓存
	start := time.Now()
	metas, err := mgr.List(context.Background())
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("second List() error = %v", err)
	}
	if len(metas) != 10 {
		t.Errorf("List() returned %d, want 10", len(metas))
	}
	if elapsed >= time.Millisecond {
		t.Errorf("second List() took %v, want < 1ms (cache hit)", elapsed)
	}
}

// TC-MC02: Create 后 List 可见新快照。
func TestMetaCache_CreateInvalidates(t *testing.T) {
	snapDir := t.TempDir()
	writeTestSnapshotWithTime(t, snapDir, "snap-existing", time.Now(),
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:001"}}, nil)

	gdb := &mockGraphDB{}
	mgr := NewSnapshotManager(gdb, NewGraphLock(), snapDir, 5)

	// 预热缓存
	metas1, err := mgr.List(context.Background())
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(metas1) != 1 {
		t.Fatalf("List() returned %d, want 1", len(metas1))
	}

	// Create 新快照
	if _, err := mgr.Create(context.Background(), "snap-new"); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	// 再次 List() 应包含 snap-new
	metas2, err := mgr.List(context.Background())
	if err != nil {
		t.Fatalf("List() after Create error = %v", err)
	}
	found := false
	for _, m := range metas2 {
		if m.Name == "snap-new" {
			found = true
		}
	}
	if !found {
		t.Error("List() after Create should contain snap-new")
	}
	if len(metas2) != 2 {
		t.Errorf("List() after Create returned %d, want 2", len(metas2))
	}
}

// TC-MC03: Delete 后 List 不再包含已删除快照。
func TestMetaCache_DeleteInvalidates(t *testing.T) {
	snapDir := t.TempDir()
	writeTestSnapshotWithTime(t, snapDir, "snap-a", time.Now(),
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:001"}}, nil)
	writeTestSnapshotWithTime(t, snapDir, "snap-b", time.Now(),
		[]yamlNodeItem{{Labels: []string{"Device"}, URI: "device:002"}}, nil)

	gdb := &mockGraphDB{
		hasDBResult: map[string]bool{"snap-a": true, "snap-b": true},
	}
	mgr := NewSnapshotManager(gdb, NewGraphLock(), snapDir, 5)

	// 预热缓存
	metas1, err := mgr.List(context.Background())
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(metas1) != 2 {
		t.Fatalf("List() returned %d, want 2", len(metas1))
	}

	// Delete snap-a
	if err := mgr.Delete(context.Background(), "snap-a"); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}

	// 再次 List() 不应包含 snap-a
	metas2, err := mgr.List(context.Background())
	if err != nil {
		t.Fatalf("List() after Delete error = %v", err)
	}
	for _, m := range metas2 {
		if m.Name == "snap-a" {
			t.Error("List() after Delete should not contain snap-a")
		}
	}
	if len(metas2) != 1 {
		t.Errorf("List() after Delete returned %d, want 1", len(metas2))
	}
}

// BenchmarkList_100Snapshots 创建 100 个快照文件，warm cache 后 List 性能。
func BenchmarkList_100Snapshots(b *testing.B) {
	snapDir := b.TempDir()
	for i := 0; i < 100; i++ {
		name := fmt.Sprintf("snap-%03d", i)
		filePath := filepath.Join(snapDir, name+".yaml")
		f, err := os.Create(filePath)
		if err != nil {
			b.Fatalf("create file: %v", err)
		}
		enc := yaml.NewEncoder(f)
		meta := yamlMetaDoc{
			Kind: "SnapshotMeta", Name: name, CreatedAt: time.Now(),
			NodeCount: 1, RelCount: 0,
		}
		_ = enc.Encode(meta)
		_ = enc.Encode(yamlNodesDoc{Kind: "Nodes", Items: []yamlNodeItem{
			{Labels: []string{"Device"}, URI: fmt.Sprintf("device:%d", i)},
		}})
		_ = enc.Encode(yamlRelsDoc{Kind: "Relations"})
		enc.Close()
		f.Close()
	}

	gdb := &mockGraphDB{}
	mgr := NewSnapshotManager(gdb, NewGraphLock(), snapDir, 5)

	// 预热缓存
	_, _ = mgr.List(context.Background())

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		metas, err := mgr.List(context.Background())
		if err != nil {
			b.Fatalf("List() error = %v", err)
		}
		if len(metas) != 100 {
			b.Fatalf("List() returned %d, want 100", len(metas))
		}
	}
}

// TestSnapshotManager_PGMemoryGraph_FullLifecycle 验证 P2_spec_06 §8 #1:
// 在纯 PGMemoryGraph 下完成 Create → Upsert → Diff → ClearDB → EnsureLoaded(PG Gzip Blob) → UpdateDescription(无 YAML) → Restore 全生命周期。
func TestSnapshotManager_PGMemoryGraph_FullLifecycle(t *testing.T) {
	ctx := context.Background()
	gdb, err := graph.NewPGMemoryGraph(ctx, nil, 5)
	if err != nil {
		t.Fatalf("NewPGMemoryGraph() error = %v", err)
	}
	repo := repository.NewMemSnapshotRepository()
	snapDir := t.TempDir()
	mgr := NewSnapshotManager(gdb, NewGraphLock(), snapDir, 5, WithSnapshotRepository(repo))

	// 1. 填充 default 图并创建 snap-v1
	err = gdb.BulkCreate(ctx, "default",
		[]assembler.Node{
			{Labels: []string{"Resource", "Device"}, URI: "device:PE1", Props: map[string]any{"hostname": "PE-1", "ports": 48}},
			{Labels: []string{"Resource", "Device"}, URI: "device:PE2", Props: map[string]any{"hostname": "PE-2"}},
		},
		[]assembler.Relation{
			{Type: "CONNECTS_TO", From: "device:PE1", To: "device:PE2", Props: map[string]any{"bw": 1000}},
		},
	)
	if err != nil {
		t.Fatalf("BulkCreate() error = %v", err)
	}

	meta1, err := mgr.Create(ctx, "snap-v1", "initial baseline")
	if err != nil {
		t.Fatalf("Create(snap-v1) error = %v", err)
	}
	if meta1.NodeCount != 2 || meta1.RelCount != 1 {
		t.Fatalf("meta1 counts = (%d, %d), want (2, 1)", meta1.NodeCount, meta1.RelCount)
	}
	rec1, err := repo.GetByName(ctx, "snap-v1")
	if err != nil || rec1.GraphHash == "" || len(rec1.CompressedGraphBlob) == 0 {
		t.Fatalf("repo.GetByName(snap-v1) missing hash/blob: rec=%+v err=%v", rec1, err)
	}

	// 2. 变更图状态（改属性 + 增节点 + 删节点）并创建 snap-v2
	if err := gdb.Upsert(ctx, "default",
		[]assembler.Node{
			{Labels: []string{"Resource", "Device"}, URI: "device:PE1", Props: map[string]any{"hostname": "PE-1-NEW", "location": "BJ"}},
			{Labels: []string{"Resource", "Device"}, URI: "device:PE3", Props: map[string]any{"hostname": "PE-3"}},
		},
		[]assembler.Relation{
			{Type: "CONNECTS_TO", From: "device:PE1", To: "device:PE2", Props: map[string]any{"bw": 2000}},
			{Type: "CONNECTS_TO", From: "device:PE1", To: "device:PE3", Props: map[string]any{"bw": 500}},
		},
	); err != nil {
		t.Fatalf("Upsert() error = %v", err)
	}
	if _, err := mgr.Create(ctx, "snap-v2", "after change"); err != nil {
		t.Fatalf("Create(snap-v2) error = %v", err)
	}

	// 3. 删除本地 snap-v1.yaml 并清空逻辑 DB，验证 EnsureLoaded 优先从 PG Gzip Blob 恢复
	_ = os.Remove(filepath.Join(snapDir, "snap-v1.yaml"))
	_ = gdb.ClearDB(ctx, "snap-v1")

	diff, err := mgr.Diff(ctx, "snap-v1", "snap-v2")
	if err != nil {
		t.Fatalf("Diff(snap-v1, snap-v2) error = %v", err)
	}
	if len(diff.AddedNodes) != 1 || diff.AddedNodes[0].URI != "device:PE3" {
		t.Errorf("AddedNodes = %+v, want [device:PE3]", diff.AddedNodes)
	}
	if len(diff.ChangedNodes) != 1 || diff.ChangedNodes[0].URI != "device:PE1" {
		t.Errorf("ChangedNodes = %+v, want [device:PE1]", diff.ChangedNodes)
	}
	if len(diff.AddedRels) != 1 || diff.AddedRels[0].To != "device:PE3" {
		t.Errorf("AddedRels = %+v, want [PE1->PE3]", diff.AddedRels)
	}
	// snap-v1 从 Blob 解压恢复：整数应还原为 int64 并保持精确，不能退成 float64
	if len(diff.ChangedRels) != 1 || diff.ChangedRels[0].ModifiedFields["bw"].NewValue != int64(2000) {
		t.Errorf("ChangedRels = %+v, want bw=2000", diff.ChangedRels)
	}

	// 4. UpdateDescription 在本地 YAML 不存在时不报错，正确更新 PG 元数据与内存缓存
	if err := mgr.UpdateDescription(ctx, "snap-v1", "updated without yaml"); err != nil {
		t.Fatalf("UpdateDescription(no yaml) error = %v", err)
	}
	rec1Updated, err := repo.GetByName(ctx, "snap-v1")
	if err != nil || rec1Updated.Description != "updated without yaml" {
		t.Errorf("repo description = %q (err=%v), want 'updated without yaml'", rec1Updated.Description, err)
	}

	// 5. Restore snap-v1 后 default 逻辑 DB 完全回滚至初始态
	if err := mgr.Restore(ctx, "snap-v1"); err != nil {
		t.Fatalf("Restore(snap-v1) error = %v", err)
	}
	fg, err := gdb.GetFullGraph(ctx, "default")
	if err != nil {
		t.Fatalf("GetFullGraph(default) error = %v", err)
	}
	if len(fg.Nodes) != 2 || len(fg.Relations) != 1 {
		t.Fatalf("restored default counts = (%d, %d), want (2, 1)", len(fg.Nodes), len(fg.Relations))
	}
	pe1, _ := gdb.GetNodeByURI(ctx, "default", "device:PE1")
	if pe1 == nil || pe1.Props["hostname"] != "PE-1" {
		t.Errorf("restored PE1 = %+v, want hostname=PE-1", pe1)
	}
}

// TestSnapshotManager_CreateFromData_NoYAMLDir 验证未配置本地 YAML 目录时 file_path 写入空串，Blob 独立完成懒加载与描述更新。
func TestSnapshotManager_CreateFromData_NoYAMLDir(t *testing.T) {
	ctx := context.Background()
	gdb, err := graph.NewPGMemoryGraph(ctx, nil, 5)
	if err != nil {
		t.Fatalf("NewPGMemoryGraph() error = %v", err)
	}
	repo := repository.NewMemSnapshotRepository()
	mgr := NewSnapshotManager(gdb, NewGraphLock(), "", 5, WithSnapshotRepository(repo))

	nodes := []assembler.Node{{Labels: []string{"Device"}, URI: "device:D1", Props: map[string]any{"hostname": "D1"}}}
	rels := []assembler.Relation{}
	meta, err := mgr.CreateFromData(ctx, "snap-blob-only", nodes, rels, "blob only")
	if err != nil {
		t.Fatalf("CreateFromData() error = %v", err)
	}
	if meta.FilePath != "" {
		t.Errorf("meta.FilePath = %q, want empty string", meta.FilePath)
	}

	rec, err := repo.GetByName(ctx, "snap-blob-only")
	if err != nil || rec.FilePath != "" || rec.GraphHash == "" || len(rec.CompressedGraphBlob) == 0 {
		t.Fatalf("unexpected repo record: %+v, err=%v", rec, err)
	}

	if err := mgr.EnsureLoaded(ctx, "snap-blob-only"); err != nil {
		t.Fatalf("EnsureLoaded(blob-only) error = %v", err)
	}
	got, _ := gdb.GetNodeByURI(ctx, "snap-blob-only", "device:D1")
	if got == nil || got.Props["hostname"] != "D1" {
		t.Fatalf("loaded node = %+v, want D1", got)
	}

	if err := mgr.UpdateDescription(ctx, "snap-blob-only", "new desc"); err != nil {
		t.Fatalf("UpdateDescription() error = %v", err)
	}
	if err := mgr.UpdateDescription(ctx, "nonexistent-snap", "x"); err == nil {
		t.Fatal("UpdateDescription(nonexistent) should return error")
	}
}

type countingBulkGraphDB struct {
	graph.GraphDB
	bulkCount *atomic.Int32
}

func (c *countingBulkGraphDB) BulkCreate(ctx context.Context, db string, nodes []assembler.Node, rels []assembler.Relation) error {
	c.bulkCount.Add(1)
	time.Sleep(30 * time.Millisecond)
	return c.GraphDB.BulkCreate(ctx, db, nodes, rels)
}

// TestSnapshotManager_EnsureLoaded_ConcurrentSingleflight 验证同一快照的并发 EnsureLoaded（如前端同时查 Device+Link）
// 通过 singleflight 归并为单次 BulkCreate，彻底杜绝 PGMemoryGraph 主键冲突 (23505) 与 Neo4j 静默节点双写。
func TestSnapshotManager_EnsureLoaded_ConcurrentSingleflight(t *testing.T) {
	ctx := context.Background()
	snapDir := t.TempDir()
	meta := SnapshotMeta{
		Name:        "snap-concurrent",
		Description: "concurrent load test",
		CreatedAt:   time.Now().UTC(),
		NodeCount:   1,
		RelCount:    0,
	}
	if err := exportToYAML(
		filepath.Join(snapDir, "snap-concurrent.yaml"),
		meta,
		[]assembler.Node{{Labels: []string{"Resource", "Device"}, URI: "device:R1", Props: map[string]any{"hostname": "R1"}}},
		nil,
	); err != nil {
		t.Fatalf("exportToYAML() error = %v", err)
	}

	baseDB, err := graph.NewPGMemoryGraph(ctx, nil, 5)
	if err != nil {
		t.Fatalf("NewPGMemoryGraph() error = %v", err)
	}
	var bulkCount atomic.Int32
	gdb := &countingBulkGraphDB{GraphDB: baseDB, bulkCount: &bulkCount}

	mgr := NewSnapshotManager(gdb, NewGraphLock(), snapDir, 5)

	const workers = 10
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs <- mgr.EnsureLoaded(ctx, "snap-concurrent")
		}()
	}
	close(start)
	wg.Wait()
	close(errs)

	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent EnsureLoaded() error = %v", err)
		}
	}
	if got := bulkCount.Load(); got != 1 {
		t.Fatalf("expected BulkCreate to be called exactly once under concurrent EnsureLoaded, got %d", got)
	}
}

// TestSnapshotManager_EnsureLoaded_CorruptBlob 验证损坏的 Gzip Blob 返回错误而非静默吞错。
func TestSnapshotManager_EnsureLoaded_CorruptBlob(t *testing.T) {
	ctx := context.Background()
	gdb, _ := graph.NewPGMemoryGraph(ctx, nil, 5)
	repo := repository.NewMemSnapshotRepository()
	_ = repo.Create(ctx, &repository.SnapshotRecord{
		Name:                "snap-corrupt",
		CreatedAt:           time.Now(),
		Status:              "active",
		CompressedGraphBlob: []byte("not-valid-gzip"),
	})
	mgr := NewSnapshotManager(gdb, NewGraphLock(), t.TempDir(), 5, WithSnapshotRepository(repo))
	if err := mgr.EnsureLoaded(ctx, "snap-corrupt"); err == nil {
		t.Fatal("EnsureLoaded() should fail on corrupt gzip blob")
	}
}

// TestWithSnapshotRepositoryOption 验证 WithSnapshotRepository Option 注入。
func TestWithSnapshotRepositoryOption(t *testing.T) {
	gdb := &mockGraphDB{}
	repo := repository.NewMemSnapshotRepository()
	mgr := NewSnapshotManager(gdb, NewGraphLock(), t.TempDir(), 5, WithSnapshotRepository(repo))
	if mgr.repo == nil {
		t.Error("WithSnapshotRepository did not inject repo")
	}
}

// TestWithAuditRepositoryOption 验证 WithAuditRepository Option 注入。
func TestWithAuditRepositoryOption(t *testing.T) {
	gdb := &mockGraphDB{}
	auditRepo := repository.NewPGAuditLogRepository(nil)
	mgr := NewSnapshotManager(gdb, NewGraphLock(), t.TempDir(), 5, WithAuditRepository(auditRepo))
	if mgr.auditLog == nil {
		t.Error("WithAuditRepository did not inject audit repo")
	}
}

// TestYamlNodeItemImportGetLabels 验证 getLabels 各分支。
func TestYamlNodeItemImportGetLabels(t *testing.T) {
	t.Run("labels_priority", func(t *testing.T) {
		item := yamlNodeItemImport{Labels: []string{"Device", "Router"}, Label: "OldLabel"}
		got := item.getLabels()
		if len(got) != 2 || got[0] != "Device" {
			t.Errorf("getLabels() = %v, want [Device Router]", got)
		}
	})
	t.Run("label_fallback", func(t *testing.T) {
		item := yamlNodeItemImport{Label: "Fallback"}
		got := item.getLabels()
		if len(got) != 1 || got[0] != "Fallback" {
			t.Errorf("getLabels() = %v, want [Fallback]", got)
		}
	})
	t.Run("empty", func(t *testing.T) {
		item := yamlNodeItemImport{}
		got := item.getLabels()
		if got != nil {
			t.Errorf("getLabels() = %v, want nil", got)
		}
	})
}
