//go:build integration

package graph_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/graph"
)

// 运行方式（不带 -race，避免竞态检测干扰计时）：
//
//	go test -tags=integration -run '^$' -bench 'PGMemory' -benchmem ./internal/graph/

// benchWriteSizes 是整体替换基准使用的图规模（节点数）。
var benchWriteSizes = []int{1_000, 10_000, 50_000}

// BenchmarkPGMemoryWrites 测量写路径：整体替换（BulkCreate）、增量写（Upsert）与快照克隆，均包含 PG17 事务与内存图发布。
func BenchmarkPGMemoryWrites(b *testing.B) {
	_, g := openPG17Graph(b, context.Background(), 2)
	ctx := context.Background()

	for _, n := range benchWriteSizes {
		nodes, rels := chainGraph(fmt.Sprintf("b%d", n), n)
		b.Run(fmt.Sprintf("ReplaceGraph_%d", n), func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				if err := g.BulkCreate(ctx, "bench", nodes, rels); err != nil {
					b.Fatal(err)
				}
			}
		})
	}

	nodes, rels := chainGraph("base", 10_000)
	require.NoError(b, g.BulkCreate(ctx, "bench", nodes, rels))
	for _, n := range []int{10, 100, 1000} {
		patch, _ := chainGraph("base", n)
		b.Run(fmt.Sprintf("Upsert_%d", n), func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				if err := g.Upsert(ctx, "bench", patch, nil); err != nil {
					b.Fatal(err)
				}
			}
		})
	}

	b.Run("CloneDB_10000", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			if err := g.CloneDB(ctx, "bench", "bench-copy"); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// BenchmarkPGMemoryReads 测量读路径：整图读取、一跳邻居、快照对比，
// 以及容量为 1 时交替访问两个快照所强制触发的"淘汰 → 从 PG17 重新加载"。
func BenchmarkPGMemoryReads(b *testing.B) {
	_, g := openPG17Graph(b, context.Background(), 1)
	ctx := context.Background()

	nodes, rels := chainGraph("base", 10_000)
	for _, name := range []string{"snap-1", "snap-2"} {
		require.NoError(b, g.BulkCreate(ctx, name, nodes, rels))
	}
	require.NoError(b, g.CloneDB(ctx, "snap-1", "snap-copy"))

	b.Run("GetFullGraph_10000", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			if _, err := g.GetFullGraph(ctx, "snap-1"); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("GetNeighbors", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			if _, err := g.GetNeighbors(ctx, "snap-1", "base-n1", nil, graph.DirectionBoth); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("DiffDBs_10000", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			if _, err := g.DiffDBs(ctx, "snap-1", "snap-copy"); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("LazyLoad_10000", func(b *testing.B) {
		b.ReportAllocs()
		names := []string{"snap-1", "snap-2"}
		for i := range b.N {
			if _, err := g.GetFullGraph(ctx, names[i%2]); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// BenchmarkPGMemoryReadLatency 测量单次一跳邻居查询的延迟分布（微秒）：空闲时，
// 对比另一个逻辑库正在整体替换时——读取必须等待在全局写锁内执行的 PG17 事务结束。
func BenchmarkPGMemoryReadLatency(b *testing.B) {
	_, g := openPG17Graph(b, context.Background(), 2)
	ctx := context.Background()

	nodes, rels := chainGraph("lat", 10_000)
	require.NoError(b, g.BulkCreate(ctx, "bench", nodes, rels))

	for _, concurrentWrite := range []bool{false, true} {
		name := "idle"
		if concurrentWrite {
			name = "during_bulk_write_on_other_db"
		}
		b.Run(name, func(b *testing.B) {
			stop := func() {}
			if concurrentWrite {
				stop = startBulkWriter(ctx, b, g, nodes, rels)
			}
			latencies := make([]time.Duration, 0, b.N)
			b.ResetTimer()
			for range b.N {
				start := time.Now()
				_, err := g.GetNeighbors(ctx, "bench", "lat-n1", nil, graph.DirectionBoth)
				latencies = append(latencies, time.Since(start))
				if err != nil {
					b.Fatal(err)
				}
			}
			b.StopTimer()
			stop()
			reportLatency(b, latencies)
		})
	}
}

// BenchmarkPGMemoryInMemory 是不接 PG17 的纯内存基线，用于把内存图发布与深拷贝的成本从 PG 事务成本里分离出来。
func BenchmarkPGMemoryInMemory(b *testing.B) {
	g, err := graph.NewPGMemoryGraph(context.Background(), nil, 2)
	require.NoError(b, err)
	b.Cleanup(func() { require.NoError(b, g.Close()) })
	ctx := context.Background()

	nodes, rels := chainGraph("mem", 10_000)
	b.Run("ReplaceGraph_10000", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			if err := g.BulkCreate(ctx, "bench", nodes, rels); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("GetFullGraph_10000", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			if _, err := g.GetFullGraph(ctx, "bench"); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("GetNeighbors", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			if _, err := g.GetNeighbors(ctx, "bench", "mem-n1", nil, graph.DirectionBoth); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// startBulkWriter 在后台持续整体替换另一个逻辑库；返回的函数负责停止写入并确认没有写入失败。
func startBulkWriter(ctx context.Context, b *testing.B, g graph.GraphDB, nodes []assembler.Node, rels []assembler.Relation) func() {
	b.Helper()

	writeCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		done <- writeUntilStopped(writeCtx, g, nodes, rels)
	}()
	return func() {
		cancel()
		require.NoError(b, <-done)
	}
}

func writeUntilStopped(ctx context.Context, g graph.GraphDB, nodes []assembler.Node, rels []assembler.Relation) error {
	for {
		if err := g.BulkCreate(ctx, "churn", nodes, rels); err != nil {
			if errors.Is(err, context.Canceled) {
				return nil
			}
			return fmt.Errorf("background bulk create: %w", err)
		}
	}
}

// reportLatency 输出单次调用的延迟分布（微秒）：p50、p99 与最大值。
func reportLatency(b *testing.B, latencies []time.Duration) {
	b.Helper()

	if len(latencies) == 0 {
		return
	}
	slices.Sort(latencies)
	percentile := func(p float64) float64 {
		idx := min(len(latencies)-1, int(p*float64(len(latencies))))
		return float64(latencies[idx]) / 1e3
	}
	b.ReportMetric(percentile(0.50), "p50-us")
	b.ReportMetric(percentile(0.99), "p99-us")
	b.ReportMetric(float64(latencies[len(latencies)-1])/1e3, "max-us")
}
