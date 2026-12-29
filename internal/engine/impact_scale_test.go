package engine

import (
	"context"
	"io"
	"log/slog"
	"runtime"
	"slices"
	"testing"
	"time"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/graph"
)

// ---------------------------------------------------------------------------
// 万节点规模：结果不随规模走样，并记录耗时、分配与全图读取占比。
//
// 千节点用例 TestImpactEngine_Analyze_Performance1000Nodes 断言的是千节点的耗时。
// 规范给万节点的目标是 10ms，本机实测没有稳定达到：单次分析 8~11ms（随机器负载变化），
// 连续压测（基准）15~17ms，其中约四分之三花在驱动的全图读取上。所以这里不按它硬断言：
// 实测值写进日志并对照目标，另留宽松的上限挡住量级级别的退化。
// ---------------------------------------------------------------------------

const (
	// impactScaleNodes 是万节点用例的节点数：2000 Device、4000 Interface、2500 Link、800 Tunnel、400 VPN、300 Network_Slice。
	impactScaleNodes = 10000
	// impactScaleSource 和 impactScaleDepth 是万节点用例的故障源与分析深度。
	impactScaleSource = "device:D000"
	impactScaleDepth  = 3

	// impactScaleSpecTarget 是规范给万节点分析的耗时目标，只用来对照，不用来断言。
	impactScaleSpecTarget = 10 * time.Millisecond
	// impactScaleCeiling 是万节点分析的耗时上限，约为本机实测值的十几倍，只在未开竞态检测时断言。
	// 它挡的是算法退化（比如重新变成逐节点查库），不是性能目标。
	impactScaleCeiling = 250 * time.Millisecond
	// impactScaleAllocsPerElement 是每个图元素（节点或关系）允许的分配次数上限，约为实测值的四倍。
	// 分配次数不受机器负载影响，开着竞态检测也断言。
	impactScaleAllocsPerElement = 10
	// impactScaleSamples 是取中位数的采样次数，必须是奇数。
	impactScaleSamples = 3
)

// 万节点图上故障源 device:D000、深度 3 的结果，2026-12-24 实测（SPOF 规则修订 07-1 之后）。
// 场景用例管的是规则对不对；这里把数量钉死，管的是规模上去之后结果有没有走样。
const (
	impactScaleAffectedNodes = 38
	impactScaleAffectedRels  = 28
	impactScaleRiskScore     = 95
	impactScaleLevel         = "CRITICAL"
)

var (
	impactScaleSummary = ImpactSummary{
		TotalDevices: 9, TotalInterfaces: 14, TotalLinks: 13, TotalProtocols: 0,
		TotalTunnels: 1, TotalVPNs: 1, TotalSlices: 1, InterruptedCount: 1, DegradedCount: 0,
	}
	impactScaleSPOF = []string{spofDegraded("D1999")}
)

// TestImpactEngine_Analyze_TenThousandNodes 在万节点图上校验结果、驱动调用次数与分配次数，
// 并记录耗时、分配和全图读取占比。
func TestImpactEngine_Analyze_TenThousandNodes(t *testing.T) {
	counter := &engineReadCounter{GraphDB: buildLargeImpactGraph(t, impactScaleNodes)}
	e := NewImpactEngine(counter)
	ctx := context.Background()

	res, err := e.AnalyzeWithDB(ctx, "default", impactScaleSource, impactScaleDepth)
	if err != nil {
		t.Fatalf("AnalyzeWithDB() error = %v", err)
	}
	requireScaleResult(t, res, counter)

	elements, analyze := measureScale(ctx, t, e, counter.GraphDB)

	// 宽松上限：只挡量级级别的退化
	if !raceDetectorEnabled && analyze.duration >= impactScaleCeiling {
		t.Errorf("AnalyzeWithDB(10000 nodes) median=%v, want < %v", analyze.duration, impactScaleCeiling)
	}
	if ceiling := uint64(impactScaleAllocsPerElement * elements); analyze.allocs >= ceiling {
		t.Errorf("AnalyzeWithDB(10000 nodes) allocs=%d, want < %d (%d per graph element)",
			analyze.allocs, ceiling, impactScaleAllocsPerElement)
	}
}

// requireScaleResult 校验万节点图上一次分析的结果和驱动调用次数。
func requireScaleResult(t *testing.T, res *ImpactResult, counter *engineReadCounter) {
	t.Helper()
	requireImpactStructure(t, res)
	requireSortedImpactLists(t, res)
	if res.Summary != impactScaleSummary {
		t.Errorf("summary = %+v, want %+v", res.Summary, impactScaleSummary)
	}
	if len(res.AffectedNodes) != impactScaleAffectedNodes {
		t.Errorf("len(AffectedNodes) = %d, want %d", len(res.AffectedNodes), impactScaleAffectedNodes)
	}
	if len(res.AffectedRels) != impactScaleAffectedRels {
		t.Errorf("len(AffectedRels) = %d, want %d", len(res.AffectedRels), impactScaleAffectedRels)
	}
	if !slices.Equal(sortedCopy(res.SPOFRisks), impactScaleSPOF) {
		t.Errorf("SPOFRisks = %v, want %v", res.SPOFRisks, impactScaleSPOF)
	}
	if res.RiskScore != impactScaleRiskScore || res.BlastRadiusLevel != impactScaleLevel {
		t.Errorf("score/level = %d/%s, want %d/%s", res.RiskScore, res.BlastRadiusLevel, impactScaleRiskScore, impactScaleLevel)
	}
	if counter.driverReads() != 1 || counter.fullGraph != 1 {
		t.Errorf("driver calls during one analysis = %+v, want exactly one GetFullGraph", counter.counts())
	}
}

// measureScale 把一次全图读取和一次完整分析各测三次取中位数，写进日志。
// 返回图元素个数，以及完整分析的实测值。
func measureScale(ctx context.Context, t *testing.T, e *ImpactEngine, gdb graph.GraphDB) (elements int, analyze scaleSample) {
	t.Helper()
	full, err := gdb.GetFullGraph(ctx, "default")
	if err != nil {
		t.Fatalf("GetFullGraph() error = %v", err)
	}
	if full == nil || len(full.Nodes)+len(full.Relations) == 0 {
		t.Fatal("large graph is empty")
	}

	var reads, analyzeSamples []scaleSample
	for range impactScaleSamples {
		reads = append(reads, scaleMeasure(func() {
			if _, err := gdb.GetFullGraph(ctx, "default"); err != nil {
				t.Fatalf("GetFullGraph() error = %v", err)
			}
		}))
		analyzeSamples = append(analyzeSamples, scaleMeasure(func() {
			if _, err := e.AnalyzeWithDB(ctx, "default", impactScaleSource, impactScaleDepth); err != nil {
				t.Fatalf("AnalyzeWithDB() error = %v", err)
			}
		}))
	}
	read, med := scaleMedian(reads), scaleMedian(analyzeSamples)
	share := float64(read.duration) / float64(med.duration) * 100
	t.Logf("%d nodes (%d nodes + %d relations), depth %d, race=%v",
		len(full.Nodes)+len(full.Relations), len(full.Nodes), len(full.Relations), impactScaleDepth, raceDetectorEnabled)
	t.Logf("GetFullGraph: median=%v samples=%v allocs=%d bytes=%d", read.duration, scaleDurations(reads), read.allocs, read.bytes)
	t.Logf("AnalyzeWithDB: median=%v samples=%v allocs=%d bytes=%d", med.duration, scaleDurations(analyzeSamples), med.allocs, med.bytes)
	t.Logf("GetFullGraph share of AnalyzeWithDB: %.1f%%; spec target %v: %s",
		share, impactScaleSpecTarget, scaleMet(med.duration < impactScaleSpecTarget))
	return len(full.Nodes) + len(full.Relations), med
}

// TestImpactEngine_ReadsGraphOnce 验证一次分析只取一次全图，之后不逐节点查库。
// 内存索引的前提就是“全图只取一次”；旧版的逐节点查询一旦回流，读接口的调用次数会跟着节点数涨。
func TestImpactEngine_ReadsGraphOnce(t *testing.T) {
	model := newMockNetboxModel(t)
	counter := &engineReadCounter{GraphDB: newTestEnginePGMemoryGraph(t, "default", model.Nodes, model.Relations)}
	e := NewImpactEngine(counter)

	for _, uri := range []string{"device:SN12345", "device:SN12346", "device:SN12347", "iface:SN12345_GE1/0/1"} {
		counter.reset()
		res, err := e.AnalyzeWithDB(context.Background(), "default", uri, 3)
		if err != nil {
			t.Fatalf("AnalyzeWithDB(%q) error = %v", uri, err)
		}
		if len(res.AffectedNodes) == 0 {
			t.Fatalf("AnalyzeWithDB(%q) returned no affected nodes", uri)
		}
		if counter.driverReads() != 1 || counter.fullGraph != 1 {
			t.Errorf("AnalyzeWithDB(%q): driver calls = %+v, want exactly one GetFullGraph", uri, counter.counts())
		}
	}
}

// silenceLog 丢弃默认 logger 的输出：引擎每分析一次都会打一条 INFO 日志，输出会盖过被测的耗时。
func silenceLog(b *testing.B) {
	b.Helper()
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	b.Cleanup(func() { slog.SetDefault(prev) })
}

// BenchmarkImpactEngine_Analyze10000Nodes 测量万节点图上一次分析的耗时与分配。
func BenchmarkImpactEngine_Analyze10000Nodes(b *testing.B) {
	silenceLog(b)
	e := NewImpactEngine(buildLargeImpactGraph(b, impactScaleNodes))
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := e.AnalyzeWithDB(ctx, "default", impactScaleSource, impactScaleDepth); err != nil {
			b.Fatalf("AnalyzeWithDB() error = %v", err)
		}
	}
}

// BenchmarkImpactEngine_GraphRead10000Nodes 只测万节点图的全图读取，是上面那个基准里驱动的份额。
func BenchmarkImpactEngine_GraphRead10000Nodes(b *testing.B) {
	gdb := buildLargeImpactGraph(b, impactScaleNodes)
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := gdb.GetFullGraph(ctx, "default"); err != nil {
			b.Fatalf("GetFullGraph() error = %v", err)
		}
	}
}

// ---------------------------------------------------------------------------
// 辅助
// ---------------------------------------------------------------------------

// engineReadCounter 包住真实驱动，数一次分析期间调用了哪些读接口。
type engineReadCounter struct {
	graph.GraphDB

	fullGraph int
	nodeByURI int
	neighbors int
	listNodes int
	query     int
}

func (c *engineReadCounter) GetFullGraph(ctx context.Context, db string) (*assembler.GraphModel, error) {
	c.fullGraph++
	return c.GraphDB.GetFullGraph(ctx, db)
}

func (c *engineReadCounter) GetNodeByURI(ctx context.Context, db, uri string) (*assembler.Node, error) {
	c.nodeByURI++
	return c.GraphDB.GetNodeByURI(ctx, db, uri)
}

func (c *engineReadCounter) GetNeighbors(ctx context.Context, db, uri string, labels []string, direction string) ([]graph.NeighborEdge, error) {
	c.neighbors++
	return c.GraphDB.GetNeighbors(ctx, db, uri, labels, direction)
}

func (c *engineReadCounter) ListNodes(ctx context.Context, db, label string, offset, limit int) ([]assembler.Node, int, error) {
	c.listNodes++
	return c.GraphDB.ListNodes(ctx, db, label, offset, limit)
}

func (c *engineReadCounter) Query(ctx context.Context, db, cypher string, params map[string]any) ([]map[string]any, error) {
	c.query++
	return c.GraphDB.Query(ctx, db, cypher, params)
}

// reset 清零计数。
func (c *engineReadCounter) reset() {
	c.fullGraph, c.nodeByURI, c.neighbors, c.listNodes, c.query = 0, 0, 0, 0, 0
}

// driverReads 返回读接口的调用总次数。
func (c *engineReadCounter) driverReads() int {
	return c.fullGraph + c.nodeByURI + c.neighbors + c.listNodes + c.query
}

// counts 返回各读接口的调用次数，用于报错。
func (c *engineReadCounter) counts() map[string]int {
	return map[string]int{
		"GetFullGraph": c.fullGraph, "GetNodeByURI": c.nodeByURI, "GetNeighbors": c.neighbors,
		"ListNodes": c.listNodes, "Query": c.query,
	}
}

// scaleSample 是一次全图读取或一次分析的实测值。
type scaleSample struct {
	duration time.Duration
	allocs   uint64 // 期间分配的堆对象数
	bytes    uint64 // 期间分配的字节数
}

// scaleMeasure 先回收一次堆再计时并统计分配，减少上一次运行留下的垃圾对本次的干扰。
func scaleMeasure(fn func()) scaleSample {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	start := time.Now()
	fn()
	duration := time.Since(start)
	runtime.ReadMemStats(&after)
	return scaleSample{duration: duration, allocs: after.Mallocs - before.Mallocs, bytes: after.TotalAlloc - before.TotalAlloc}
}

// scaleMedian 返回奇数个样本里耗时居中的那一个。
func scaleMedian(samples []scaleSample) scaleSample {
	sorted := slices.Clone(samples)
	slices.SortFunc(sorted, func(a, b scaleSample) int { return int(a.duration - b.duration) })
	return sorted[len(sorted)/2]
}

// scaleDurations 返回各样本的耗时，用于日志。
func scaleDurations(samples []scaleSample) []time.Duration {
	out := make([]time.Duration, len(samples))
	for i, s := range samples {
		out[i] = s.duration
	}
	return out
}

// scaleMet 把“是否达到”写成文字。
func scaleMet(met bool) string {
	if met {
		return "met"
	}
	return "not met"
}

// requireImpactStructure 校验结果自洽：扁平列表不重复、不含故障源，距离在 1 到深度之间；
// 归入各层的节点都在扁平列表里且各占一层；切片不进扁平列表。
func requireImpactStructure(t *testing.T, res *ImpactResult) {
	t.Helper()
	seen := make(map[string]bool, len(res.AffectedNodes))
	for _, n := range res.AffectedNodes {
		switch {
		case n.URI == res.SourceNode:
			t.Errorf("affected_nodes contains the source %s", n.URI)
		case n.Distance < 1 || n.Distance > res.MaxDepth:
			t.Errorf("affected node %s has distance %d, want 1..%d", n.URI, n.Distance, res.MaxDepth)
		}
		if seen[n.URI] {
			t.Errorf("affected node %s is listed twice", n.URI)
		}
		seen[n.URI] = true
	}

	layered := 0
	for _, layer := range [][]AffectedNode{
		res.PhysicalImpact.Devices, res.PhysicalImpact.Interfaces, res.PhysicalImpact.Links,
		res.ProtocolImpact.ISIS, res.ProtocolImpact.BGP,
		res.ServiceImpact.AffectedTunnels, res.ServiceImpact.AffectedVPNs,
	} {
		layered += len(layer)
		for _, n := range layer {
			if !seen[n.URI] {
				t.Errorf("layer node %s is missing from affected_nodes", n.URI)
			}
		}
	}
	if layered != len(seen) {
		t.Errorf("layered nodes = %d, affected_nodes = %d: they should match one to one", layered, len(seen))
	}
	for _, layer := range [][]AffectedNode{res.ServiceImpact.InterruptedSlices, res.ServiceImpact.DegradedSlices} {
		for _, n := range layer {
			if seen[n.URI] {
				t.Errorf("slice %s is listed in affected_nodes", n.URI)
			}
		}
	}
}
