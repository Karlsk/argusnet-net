// Package snapshot 实现快照管理。
// bench_diff_test.go 对照快照比较与冷加载的开销：比较的两端、规模、归档路径和冷热。
package snapshot

import (
	"context"
	"fmt"
	"testing"
)

// BenchmarkSnapshotDiff 对照快照比较的开销：两个快照互比或在线图对快照，1k 与 10k 节点，
// Blob 与 YAML 两条归档路径，冷与热。冷表示比较前快照已被淘汰，两端要从归档重新加载；热表示快照已在内存。
// 归档仓储与图驱动都在内存里，不含 PostgreSQL 往返。
func BenchmarkSnapshotDiff(b *testing.B) {
	for _, pair := range benchPairs {
		b.Run(string(pair), func(b *testing.B) {
			for _, n := range benchNodes {
				b.Run(fmt.Sprintf("nodes=%d", n), func(b *testing.B) {
					for _, archive := range benchArchives {
						b.Run("archive="+string(archive), func(b *testing.B) {
							b.Run("cold", func(b *testing.B) { runDiffBench(b, pair, archive, n, true) })
							b.Run("hot", func(b *testing.B) { runDiffBench(b, pair, archive, n, false) })
						})
					}
				})
			}
		})
	}
}

// runDiffBench 先比较一次并核对差异数量，确认测到的是有差异的比较，再按冷热计时。
func runDiffBench(b *testing.B, pair benchPair, archive benchArchive, n int, cold bool) {
	env := newBenchEnv(b, pair, archive, n)
	ctx := context.Background()
	env.delta.check(b, env.diff(b, ctx))
	if cold {
		env.evict(b, env.evictable()...)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		diff := env.diff(b, ctx)
		if !cold {
			continue
		}
		b.StopTimer()
		env.delta.check(b, diff)
		env.evict(b, env.evictable()...)
		b.StartTimer()
	}
}

// BenchmarkSnapshotLoad 对照单个快照冷加载的开销：EnsureLoaded 把一个被淘汰的快照从归档恢复到内存的时间，
// 按 1k 与 10k 节点、Blob 与 YAML 两条归档路径对照。archive-KB 是该快照归档的大小，供解释两条路径的差距。
// 归档仓储与图驱动都在内存里，不含 PostgreSQL 往返。
func BenchmarkSnapshotLoad(b *testing.B) {
	for _, n := range benchNodes {
		b.Run(fmt.Sprintf("nodes=%d", n), func(b *testing.B) {
			for _, archive := range benchArchives {
				b.Run("archive="+string(archive), func(b *testing.B) { runLoadBench(b, archive, n) })
			}
		})
	}
}

// runLoadBench 每轮淘汰快照后计时一次 EnsureLoaded，淘汰与核对都不计入耗时。
func runLoadBench(b *testing.B, archive benchArchive, n int) {
	env := newBenchEnv(b, benchPairSnapshots, archive, n)
	ctx := context.Background()
	env.evict(b, benchNextName)

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if err := env.mgr.EnsureLoaded(ctx, benchNextName); err != nil {
			b.Fatalf("EnsureLoaded(%q) error = %v", benchNextName, err)
		}
		b.StopTimer()
		if !env.mgr.resident(benchNextName) {
			b.Fatalf("snapshot %q is not resident after EnsureLoaded", benchNextName)
		}
		env.evict(b, benchNextName)
		b.StartTimer()
	}
	// ResetTimer 会清掉已上报的自定义指标，归档大小放在计时结束后上报。
	b.ReportMetric(float64(env.archiveBytes(b))/1024, "archive-KB")
}
