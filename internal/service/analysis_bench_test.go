package service

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/snapshot"
)

// 分析读路径的基准：在线图分页、爆炸半径、快照热读和冷读。图与 analysis_lock_wait_test.go 相同。

// newAnalysisBench 构造带快照管理器的分析服务，在线图有 lockWaitDevices 台设备。
func newAnalysisBench(b *testing.B, maxActive int) (*AnalysisService, *snapshot.SnapshotManager) {
	b.Helper()
	gdb, err := graph.NewPGMemoryGraph(context.Background(), nil, 0)
	if err != nil {
		b.Fatalf("NewPGMemoryGraph() error = %v", err)
	}
	nodes, rels := lockWaitGraph(lockWaitDevices)
	if err := gdb.BulkCreate(context.Background(), "default", nodes, rels); err != nil {
		b.Fatalf("PGMemoryGraph.BulkCreate() error = %v", err)
	}
	lock := snapshot.NewGraphLock()
	mgr := snapshot.NewSnapshotManager(gdb, lock, "", maxActive,
		snapshot.WithSnapshotRepository(repository.NewMemSnapshotRepository()))
	silenceLog(b)
	return NewAnalysisService(gdb, lock, WithAnalysisSnapshotManager(mgr)), mgr
}

// createBenchSnapshot 用在线图的同一份数据建一个快照。
func createBenchSnapshot(b *testing.B, mgr *snapshot.SnapshotManager, name string) string {
	b.Helper()
	nodes, rels := lockWaitGraph(lockWaitDevices)
	if _, err := mgr.CreateFromData(context.Background(), name, nodes, rels); err != nil {
		b.Fatalf("CreateFromData(%q) error = %v", name, err)
	}
	return name
}

// silenceLog 丢弃默认 logger 的输出：分析服务和引擎每读一次都会打 INFO 日志，输出会盖过被测的耗时。
func silenceLog(b *testing.B) {
	b.Helper()
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	b.Cleanup(func() { slog.SetDefault(prev) })
}

// BenchmarkAnalysisService_TopologyPage 测量在线图上一页拓扑（100 台设备）的耗时与分配。
func BenchmarkAnalysisService_TopologyPage(b *testing.B) {
	svc, _ := newAnalysisBench(b, lockWaitMaxActive)
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := svc.QueryTopology(ctx, "Device", lockWaitLimit); err != nil {
			b.Fatalf("QueryTopology() error = %v", err)
		}
	}
}

// BenchmarkAnalysisService_BlastRadius 测量在线图上一次爆炸半径分析的耗时与分配。
func BenchmarkAnalysisService_BlastRadius(b *testing.B) {
	svc, _ := newAnalysisBench(b, lockWaitMaxActive)
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := svc.EvaluateBlastRadius(ctx, "", lockWaitSource, lockWaitDepth); err != nil {
			b.Fatalf("EvaluateBlastRadius() error = %v", err)
		}
	}
}

// BenchmarkAnalysisService_SnapshotReadWarm 测量读已加载快照上一页拓扑的耗时与分配。
func BenchmarkAnalysisService_SnapshotReadWarm(b *testing.B) {
	svc, mgr := newAnalysisBench(b, lockWaitMaxActive)
	ctx := context.Background()
	snap := createBenchSnapshot(b, mgr, "snap-warm")
	if _, err := svc.QueryTopologyWithSnapshot(ctx, snap, "Device", lockWaitLimit); err != nil {
		b.Fatalf("warm-up QueryTopologyWithSnapshot() error = %v", err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := svc.QueryTopologyWithSnapshot(ctx, snap, "Device", lockWaitLimit); err != nil {
			b.Fatalf("QueryTopologyWithSnapshot() error = %v", err)
		}
	}
}

// BenchmarkAnalysisService_SnapshotReadCold 测量读未加载快照上一页拓扑的耗时与分配。
// 容量设为 1，交替读两个快照，每次读都要先加载；加载持图写锁，这段时间其他读者都在排队。
func BenchmarkAnalysisService_SnapshotReadCold(b *testing.B) {
	svc, mgr := newAnalysisBench(b, 1)
	ctx := context.Background()
	snaps := []string{createBenchSnapshot(b, mgr, "snap-cold-a"), createBenchSnapshot(b, mgr, "snap-cold-b")}

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		if _, err := svc.QueryTopologyWithSnapshot(ctx, snaps[i%2], "Device", lockWaitLimit); err != nil {
			b.Fatalf("QueryTopologyWithSnapshot(%q) error = %v", snaps[i%2], err)
		}
	}
}
