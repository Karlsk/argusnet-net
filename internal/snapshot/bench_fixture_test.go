// Package snapshot 实现快照管理。
// bench_fixture_test.go 提供基准夹具：链式设备拓扑、变化间隔固定的后续版本，以及两条归档路径上的快照环境。
package snapshot

import (
	"context"
	"fmt"
	"os"
	"testing"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

const (
	// 后续版本的变化间隔：每 benchChangedEvery 个节点改一个的属性，每 benchRemovedEvery 个节点移除一个并补入一个新节点，
	// 每 benchRelChangedEvery 条关系改一个的属性。差异数量随规模等比增长，比较结果既非空也非全量。
	benchChangedEvery    = 20
	benchRemovedEvery    = 100
	benchRemovedOffset   = benchRemovedEvery / 2
	benchRelChangedEvery = 25

	benchRelType   = "CONNECTED_TO"
	benchDeviceURI = "device:%06d"
	benchBaseName  = "bench-base"
	benchNextName  = "bench-next"
	// benchActive 是基准里管理器与驱动的驻留上限，与默认配置 snapshot.max_active 相同：
	// 两个快照能同时驻留，Diff 走读锁路径。
	benchActive = 5
)

// benchArchive 是快照的归档形态，决定冷加载走哪条路径。
type benchArchive string

const (
	// benchArchiveBlob 只有 Gzip Blob，不写 YAML 副本，冷加载解压 Blob。
	benchArchiveBlob benchArchive = "blob"
	// benchArchiveYAML 只有本地 YAML 多文档归档，冷加载解析 YAML。
	benchArchiveYAML benchArchive = "yaml"
)

// benchArchives 是基准对照的两条归档路径。
var benchArchives = []benchArchive{benchArchiveBlob, benchArchiveYAML}

// benchPair 是 Diff 的两端。
type benchPair string

const (
	// benchPairSnapshots 两个快照互比，冷加载时两端都要从归档恢复。
	benchPairSnapshots benchPair = "snapshots"
	// benchPairLive 在线图对快照，冷加载时只恢复快照一端。
	benchPairLive benchPair = "live"
)

// benchPairs 是基准对照的两种比较方式。
var benchPairs = []benchPair{benchPairSnapshots, benchPairLive}

// benchNodes 是基准对照的两种规模：1k 与 10k 节点。
var benchNodes = []int{1000, 10000}

// benchDelta 是后续版本相对基准版本应有的差异数量，基准用它确认测到的是有差异的比较。
type benchDelta struct {
	changedNodes, removedNodes, addedNodes int
	changedRels, removedRels, addedRels    int
}

// check 核对 Diff 结果的六项数量。
func (d benchDelta) check(tb testing.TB, diff *SnapshotDiff) {
	tb.Helper()
	got := [...]int{
		len(diff.ChangedNodes), len(diff.RemovedNodes), len(diff.AddedNodes),
		len(diff.ChangedRels), len(diff.RemovedRels), len(diff.AddedRels),
	}
	want := [...]int{d.changedNodes, d.removedNodes, d.addedNodes, d.changedRels, d.removedRels, d.addedRels}
	if got != want {
		tb.Fatalf("diff counts (changed, removed, added nodes; changed, removed, added relations) = %v, want %v", got, want)
	}
}

// benchModel 生成 n 个设备首尾相连的链式拓扑：第 k 条关系连接第 k 与第 k+1 个设备。
// 属性含字符串、整数、小数、布尔和一层嵌套 map，与采集器写入的形状相近。
func benchModel(n int) *assembler.GraphModel {
	nodes := make([]assembler.Node, 0, n)
	for i := range n {
		nodes = append(nodes, benchDevice(i))
	}
	return &assembler.GraphModel{Nodes: nodes, Relations: benchChain(0, n-1)}
}

// benchDevice 返回链上第 i 个设备。
func benchDevice(i int) assembler.Node {
	status := "up"
	if i%3 == 0 {
		status = "down"
	}
	return assembler.Node{
		Labels: []string{"Resource", "Device"},
		URI:    fmt.Sprintf(benchDeviceURI, i),
		Props: map[string]any{
			"hostname":      fmt.Sprintf("dev-%06d.lab.example.com", i),
			"serial_number": fmt.Sprintf("SN%07d", i),
			"vendor":        "huawei",
			"status":        status,
			"managed":       i%2 == 0,
			"uptime":        86400 + i*7,
			"metrics":       map[string]any{"cpu": float64(i%40) + 0.5, "mem": i % 30},
		},
	}
}

// benchChain 返回把第 from 到第 to 个设备依次连起来的 to-from 条关系。
func benchChain(from, to int) []assembler.Relation {
	rels := make([]assembler.Relation, 0, to-from)
	for i := from; i < to; i++ {
		rels = append(rels, assembler.Relation{
			Type: benchRelType,
			From: fmt.Sprintf(benchDeviceURI, i),
			To:   fmt.Sprintf(benchDeviceURI, i+1),
			Props: map[string]any{
				"bandwidth":  100_000,
				"latency_ms": i % 7,
				"state":      "up",
			},
		})
	}
	return rels
}

// benchSuccessor 返回 base 的后续版本及其应有的差异数量：按固定间隔改节点属性、移除节点及其两条关系、
// 改关系属性，最后在链尾补入同样数量的新节点。链尾的节点不移除，新节点接在它后面。
func benchSuccessor(base *assembler.GraphModel) (*assembler.GraphModel, benchDelta) {
	var delta benchDelta
	last := len(base.Nodes) - 1
	removed := make(map[string]bool)
	nodes := make([]assembler.Node, 0, len(base.Nodes))
	for i, node := range base.Nodes {
		if i < last && i%benchRemovedEvery == benchRemovedOffset {
			removed[node.URI] = true
			delta.removedNodes++
			continue
		}
		if i%benchChangedEvery == 0 {
			node.Props = merged(node.Props, map[string]any{
				"uptime":  node.Props["uptime"].(int) + 3600,
				"metrics": map[string]any{"cpu": 99.5, "mem": 7},
			})
			delta.changedNodes++
		}
		nodes = append(nodes, node)
	}

	// benchModel 里第 k 条关系的源节点序号也是 k，间隔按序号计算。
	rels := make([]assembler.Relation, 0, len(base.Relations))
	for k, rel := range base.Relations {
		switch {
		case removed[rel.From] || removed[rel.To]:
			delta.removedRels++
		case k%benchRelChangedEvery == 0:
			rel.Props = merged(rel.Props, map[string]any{"bandwidth": 200_000, "state": "down"})
			delta.changedRels++
			rels = append(rels, rel)
		default:
			rels = append(rels, rel)
		}
	}
	added := len(base.Nodes) / benchRemovedEvery
	for i := len(base.Nodes); i < len(base.Nodes)+added; i++ {
		nodes = append(nodes, benchDevice(i))
	}
	rels = append(rels, benchChain(last, last+added)...)
	delta.addedNodes, delta.addedRels = added, added
	return &assembler.GraphModel{Nodes: nodes, Relations: rels}, delta
}

// benchEnv 是一组基准的运行环境。快照建成后都不在内存里，首次访问从归档加载。
type benchEnv struct {
	g     graph.GraphDB
	mgr   *SnapshotManager
	repo  repository.SnapshotRepository // 仅 Blob 路径
	dir   string                        // 仅 YAML 路径
	a, b  string                        // Diff 的两端，a 是基准版本
	delta benchDelta
}

// newBenchEnv 按归档形态建好后续版本的快照。两个快照互比时基准版本也建成快照；
// 在线图对快照时基准版本直接发布为在线图，等同一次全量同步之后的状态。
func newBenchEnv(b *testing.B, pair benchPair, archive benchArchive, n int) *benchEnv {
	b.Helper()
	ctx := context.Background()
	g, err := graph.NewPGMemoryGraph(ctx, nil, benchActive)
	if err != nil {
		b.Fatalf("NewPGMemoryGraph() error = %v", err)
	}
	lock := NewGraphLock()
	env := &benchEnv{g: g, b: benchNextName}
	var mgr *SnapshotManager
	switch archive {
	case benchArchiveBlob:
		env.repo = repository.NewMemSnapshotRepository()
		mgr = NewSnapshotManager(g, lock, "", benchActive, WithSnapshotRepository(env.repo))
	case benchArchiveYAML:
		env.dir = b.TempDir()
		mgr = NewSnapshotManager(g, lock, env.dir, benchActive)
	default:
		b.Fatalf("unknown archive %q", archive)
	}
	env.mgr = mgr

	base := benchModel(n)
	next, delta := benchSuccessor(base)
	env.delta = delta
	archiveSnapshot := func(name string, model *assembler.GraphModel) {
		b.Helper()
		if _, err := mgr.CreateFromData(ctx, name, model.Nodes, model.Relations); err != nil {
			b.Fatalf("CreateFromData(%q) error = %v", name, err)
		}
	}
	archiveSnapshot(benchNextName, next)
	if pair == benchPairLive {
		if err := g.BulkCreate(ctx, ReservedDBName, base.Nodes, base.Relations); err != nil {
			b.Fatalf("BulkCreate(default) error = %v", err)
		}
		env.a = ReservedDBName
	} else {
		archiveSnapshot(benchBaseName, base)
		env.a = benchBaseName
	}
	return env
}

// diff 比较两端，出错时终止基准。
func (e *benchEnv) diff(b *testing.B, ctx context.Context) *SnapshotDiff {
	b.Helper()
	diff, err := e.mgr.Diff(ctx, e.a, e.b)
	if err != nil {
		b.Fatalf("Diff(%q, %q) error = %v", e.a, e.b, err)
	}
	return diff
}

// evictable 返回冷加载前要淘汰的快照库。在线图常驻，不淘汰。
func (e *benchEnv) evictable() []string {
	if e.a == ReservedDBName {
		return []string{e.b}
	}
	return []string{e.a, e.b}
}

// evict 模拟 LRU 淘汰：清掉逻辑库并撤销管理器的加载登记，与 cleanup 淘汰单个库的做法一致。
// 淘汰不计入基准耗时。
func (e *benchEnv) evict(b *testing.B, names ...string) {
	b.Helper()
	for _, name := range names {
		if err := e.g.ClearDB(context.Background(), name); err != nil {
			b.Fatalf("ClearDB(%q) error = %v", name, err)
		}
		e.mgr.forgetLoaded(name)
	}
}

// archiveBytes 返回后续版本快照归档的大小：Blob 取压缩后的字节数，YAML 取归档文件大小。
func (e *benchEnv) archiveBytes(b *testing.B) int {
	b.Helper()
	if e.repo != nil {
		rec, err := e.repo.GetByName(context.Background(), benchNextName)
		if err != nil {
			b.Fatalf("GetByName(%q) error = %v", benchNextName, err)
		}
		if len(rec.CompressedGraphBlob) == 0 {
			b.Fatalf("snapshot %q has no compressed blob", benchNextName)
		}
		return len(rec.CompressedGraphBlob)
	}
	path, ok := e.mgr.yamlPath(benchNextName)
	if !ok {
		b.Fatalf("snapshot %q has no yaml archive path", benchNextName)
	}
	info, err := os.Stat(path)
	if err != nil {
		b.Fatalf("stat yaml archive of %q: %v", benchNextName, err)
	}
	return int(info.Size())
}
