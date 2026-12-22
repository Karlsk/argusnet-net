// Package snapshot 实现快照管理。
// lifecycle_matrix_test.go 把生命周期用例扩成矩阵：归档形态 × 在线图变更 × 是否模拟重启。
// 每一格核对 Diff 的精确集合与反向对照、恢复后 default 全图与快照逐项相等（URI、标签、属性及其类型），以及重复恢复幂等。
package snapshot

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

// 快照名：base 是变更前的基线，head 是变更后的在线图。
const (
	baseSnapshot = "base"
	headSnapshot = "head"
)

// 基线里的节点与关系标识。
const (
	uriPE1, uriPE2, uriPE3 = "device:PE1", "device:PE2", "device:PE3"
	uriP4, uriPort, uriPE9 = "device:P4", "interface:PE1-1", "device:PE9"
	connects               = "CONNECTS_TO"
)

// bigIntTwin 是 2^53，与基线里的 bigInt（2^53+1）只差 1：转成 float64 后两者相同，
// Diff 只有按整数精确比较才能分辨这次修改。
const bigIntTwin = int64(1 << 53)

// storageVariant 是一条归档路径。配置仓储时以 Blob 为准，YAML 目录里只有副本；不配置仓储时只有 YAML。
type storageVariant struct {
	name     string
	withRepo bool
}

// storageVariants 列出矩阵覆盖的两条归档路径：Blob 加 YAML 副本（配置仓储时的形态）、仅 YAML（未配置仓储）。
func storageVariants() []storageVariant {
	return []storageVariant{{name: "blob", withRepo: true}, {name: "yaml"}}
}

// matrixStorage 保存跨“重启”保留的归档：YAML 目录，以及配置了仓储时的仓储对象。
type matrixStorage struct {
	dir  string
	repo repository.SnapshotRepository // 为 nil 时不配置仓储
}

func newMatrixStorage(t *testing.T, v storageVariant) *matrixStorage {
	t.Helper()
	s := &matrixStorage{dir: t.TempDir()}
	if v.withRepo {
		s.repo = repository.NewMemSnapshotRepository()
	}
	return s
}

// open 在同一份归档上新建驱动与管理器。首次调用是服务启动，之后的调用等同服务重启：
// 上一进程的驱动、图锁和缓存都不复用。
func (s *matrixStorage) open(t *testing.T) (*SnapshotManager, graph.GraphDB) {
	t.Helper()
	g := newInMemoryGraph(t, t.Context(), 5)
	var opts []Option
	if s.repo != nil {
		opts = append(opts, WithSnapshotRepository(s.repo))
	}
	return NewSnapshotManager(g, NewGraphLock(), s.dir, 5, opts...), g
}

// assertArchived 核对归档确实落成了这条路径应有的样子：目录里有 YAML 文件，配置了仓储时记录里还有 Blob。
func (s *matrixStorage) assertArchived(t *testing.T, ctx context.Context, names ...string) {
	t.Helper()
	for _, name := range names {
		path := filepath.Join(s.dir, name+".yaml")
		if _, err := os.Stat(path); err != nil {
			t.Errorf("archive of %q: YAML file is missing: %v", name, err)
		}
		if s.repo == nil {
			continue
		}
		rec, err := s.repo.GetByName(ctx, name)
		if err != nil {
			t.Errorf("archive of %q: repository record is missing: %v", name, err)
			continue
		}
		if len(rec.CompressedGraphBlob) == 0 {
			t.Errorf("archive of %q: repository record has an empty blob", name)
		}
	}
}

// matrixCase 是一种在线图变更。apply 在驱动上制造变更：入参 current 是变更前的在线图，返回值是变更后的在线图。
// want 给出“基线 → 变更后”的预期差异，from、to 分别把两端在线图里的取值换成该端的实际类型。
type matrixCase struct {
	name  string
	apply func(ctx context.Context, g graph.GraphDB, current *assembler.GraphModel) (*assembler.GraphModel, error)
	want  func(from, to typer) diffView
}

// TestLifecycleMatrix 把生命周期用例扩成矩阵：归档形态 × 在线图变更 × 是否模拟重启。
func TestLifecycleMatrix(t *testing.T) {
	for _, v := range storageVariants() {
		for _, c := range matrixCases() {
			t.Run(v.name+"/"+c.name, func(t *testing.T) { runMatrixCell(t, v, c) })
		}
	}
}

// runMatrixCell 跑一格矩阵。先在同一进程内走完 建快照 → 在线图变更 → 再建快照 → Diff → Restore，
// 再在同一份归档上新建驱动与管理器，模拟重启后从冷状态重走一遍。
func runMatrixCell(t *testing.T, v storageVariant, c matrixCase) {
	base, storage := matrixBaseline(), newMatrixStorage(t, v)

	t.Run("same_process", func(t *testing.T) {
		ctx := t.Context()
		mgr, g := storage.open(t)
		seedLiveGraph(t, ctx, g, base)
		createSnapshot(t, ctx, mgr, baseSnapshot, base)
		changed := applyChange(t, ctx, g, c)
		createSnapshot(t, ctx, mgr, headSnapshot, changed)
		storage.assertArchived(t, ctx, baseSnapshot, headSnapshot)
		assertLifecycle(t, ctx, mgr, g, v.withRepo, c, base, changed)
	})

	t.Run("restarted", func(t *testing.T) {
		ctx := t.Context()
		mgr, g := storage.open(t)
		// 前提：重启后在线图为空，归档和当前快照标记保留
		if model := fullGraph(t, ctx, g, ReservedDBName); len(model.Nodes) != 0 || len(model.Relations) != 0 {
			t.Fatalf("online graph after restart has %d nodes, %d rels, want an empty graph", len(model.Nodes), len(model.Relations))
		}
		if active := mgr.ActiveSnapshot(); active != baseSnapshot {
			t.Errorf("ActiveSnapshot() after restart = %q, want %q", active, baseSnapshot)
		}
		// 重启后第一次恢复：快照在本进程里第一次从归档加载
		restore(t, ctx, mgr, baseSnapshot)
		assertGraphEqual(t, "default restored from base after restart", fullGraph(t, ctx, g, ReservedDBName), typedModel(base, archiveTypes(v.withRepo)))
		changed := applyChange(t, ctx, g, c)
		assertLifecycle(t, ctx, mgr, g, v.withRepo, c, base, changed)
	})
}

// assertLifecycle 要求在线图已是变更后的内容，快照 base 与 head 已归档。核对差异的精确集合与反向对照，
// 再恢复并逐项比较 default 全图与快照，重复恢复结果不变。
// base、changed 是基线和变更后的模型，只含用例写入的取值，类型由 arch 换算。
func assertLifecycle(t *testing.T, ctx context.Context, mgr *SnapshotManager, g graph.GraphDB, fromBlob bool, c matrixCase, base, changed *assembler.GraphModel) {
	t.Helper()
	arch, live := archiveTypes(fromBlob), liveTypes

	// 同一份变更比了四次：快照之间、快照与在线图之间，以及各自的反向。
	// 与在线图比较时，变更写入的取值保持在线图里的类型，没有改动的值不出现在差异里。
	betweenSnapshots := c.want(arch, arch)
	againstLive := c.want(arch, live)
	assertDiff(t, ctx, mgr, baseSnapshot, headSnapshot, betweenSnapshots)
	assertDiff(t, ctx, mgr, headSnapshot, baseSnapshot, betweenSnapshots.mirror())
	assertDiff(t, ctx, mgr, baseSnapshot, ReservedDBName, againstLive)
	assertDiff(t, ctx, mgr, ReservedDBName, baseSnapshot, againstLive.mirror())
	assertDiff(t, ctx, mgr, headSnapshot, ReservedDBName, diffView{}) // 刚归档的快照与它取自的在线图没有差异
	assertDiff(t, ctx, mgr, baseSnapshot, baseSnapshot, diffView{})   // 自己与自己没有差异

	// 恢复后的在线图沿用归档里的类型，所以期望值一律按归档重载后的类型给出
	wantBase, wantHead := typedModel(base, arch), typedModel(changed, arch)
	restore(t, ctx, mgr, baseSnapshot)
	assertGraphEqual(t, "default restored from base", fullGraph(t, ctx, g, ReservedDBName), wantBase)
	// 重复恢复幂等：在线图没变时再恢复一次，结果相同
	restore(t, ctx, mgr, baseSnapshot)
	assertGraphEqual(t, "default restored from base twice", fullGraph(t, ctx, g, ReservedDBName), wantBase)
	restore(t, ctx, mgr, headSnapshot)
	assertGraphEqual(t, "default restored from head", fullGraph(t, ctx, g, ReservedDBName), wantHead)

	// 回到基线后在线图再次变更，然后恢复同一快照：结果与第一次恢复相同，快照库不受在线图变更的影响
	restore(t, ctx, mgr, baseSnapshot)
	applyChange(t, ctx, g, c)
	restore(t, ctx, mgr, baseSnapshot)
	assertGraphEqual(t, "default restored from base after another change", fullGraph(t, ctx, g, ReservedDBName), wantBase)
	assertGraphEqual(t, "snapshot base after the online graph changed", snapshotGraph(t, ctx, mgr, g, baseSnapshot), wantBase)
}

// matrixBaseline 是矩阵共用的在线图基线：多标签节点、无属性关系，
// 以及 2^53 以上的整数、小数、布尔、空值、切片和嵌套结构。
func matrixBaseline() *assembler.GraphModel {
	return &assembler.GraphModel{
		Nodes: []assembler.Node{
			{Labels: deviceLabels(), URI: uriPE1, Props: map[string]any{
				"hostname": "PE-1",
				"serial":   bigInt,
				"mtu":      1500,
				"admin":    true,
				"rate":     1.5,
				"legacy":   "old",
				"rack":     nil,
				"peers":    []any{"PE2", "PE3"},
				"meta":     baseMeta(),
			}},
			{Labels: deviceLabels(), URI: uriPE2, Props: map[string]any{"hostname": "PE-2"}},
			{Labels: deviceLabels(), URI: uriPE3, Props: map[string]any{"hostname": "PE-3"}},
			{Labels: deviceLabels(), URI: uriP4, Props: map[string]any{"hostname": "P-4"}},
			{Labels: []string{"Resource", "Interface"}, URI: uriPort, Props: map[string]any{"name": "GE0/0/1", "index": 1}},
		},
		Relations: []assembler.Relation{
			{Type: connects, From: uriPE1, To: uriPE2, Props: map[string]any{"bw": 1000, "sn": bigInt, "util": 0.25}},
			{Type: connects, From: uriPE1, To: uriPE3, Props: map[string]any{"bw": 500}},
			{Type: "HAS_PORT", From: uriPE1, To: uriPort},
			{Type: connects, From: uriP4, To: uriPE2, Props: map[string]any{"bw": 100}},
			{Type: connects, From: uriPE3, To: uriP4, Props: map[string]any{"bw": 100}},
		},
	}
}

// baseMeta 是基线里的嵌套属性：2^53 以上的整数、混合切片、再嵌套一层映射和空值。
func baseMeta() map[string]any {
	return map[string]any{"id": bigInt, "tags": []any{1, "two"}, "opts": map[string]any{"a": true, "b": nil}}
}

// upsertedMeta 是增量合并后的嵌套属性：只有切片里的一个元素变了，其余与基线相同。
func upsertedMeta() map[string]any {
	return map[string]any{"id": bigInt, "tags": []any{1, "tres"}, "opts": map[string]any{"a": true, "b": nil}}
}

// replacedMeta 是整体替换后的嵌套属性：最里层映射多一个键。
func replacedMeta() map[string]any {
	return map[string]any{"id": bigInt, "tags": []any{1, "two"}, "opts": map[string]any{"a": true, "b": nil, "c": 3}}
}

// matrixCases 列出矩阵覆盖的在线图变更。每个用例都从未经修改的基线出发。
func matrixCases() []matrixCase {
	return []matrixCase{
		relationRemovedCase(),
		nodeRemovedCase(),
		propsChangedCase(),
		nodeAddedCase(),
		propsReplacedCase(),
	}
}

// relationRemovedCase 增量同步只删一条关系：节点与其余关系不受影响。
func relationRemovedCase() matrixCase {
	gone := relTriple{connects, uriPE1, uriPE3}
	return matrixCase{
		name: "relation_removed",
		apply: func(ctx context.Context, g graph.GraphDB, current *assembler.GraphModel) (*assembler.GraphModel, error) {
			target := assembler.Relation{Type: gone.typ, From: gone.from, To: gone.to}
			if err := g.DeleteRelations(ctx, ReservedDBName, []assembler.Relation{target}); err != nil {
				return nil, err
			}
			return withoutRelations(current, gone), nil
		},
		want: func(from, _ typer) diffView {
			return diffView{removedRels: map[relTriple]map[string]any{
				gone: typedProps(from, map[string]any{"bw": 500}),
			}}
		},
	}
}

// nodeRemovedCase 按 URI 删除一个节点，驱动级联删除它的全部出入边。
func nodeRemovedCase() matrixCase {
	return matrixCase{
		name: "node_removed_cascade",
		apply: func(ctx context.Context, g graph.GraphDB, current *assembler.GraphModel) (*assembler.GraphModel, error) {
			if err := g.DeleteByURIs(ctx, ReservedDBName, []string{uriP4}); err != nil {
				return nil, err
			}
			return withoutNodes(current, uriP4), nil
		},
		want: func(from, _ typer) diffView {
			return diffView{
				removedNodes: map[string]nodeView{
					uriP4: {labels: deviceLabels(), props: typedProps(from, map[string]any{"hostname": "P-4"})},
				},
				removedRels: map[relTriple]map[string]any{
					{connects, uriP4, uriPE2}: typedProps(from, map[string]any{"bw": 100}),
					{connects, uriPE3, uriP4}: typedProps(from, map[string]any{"bw": 100}),
				},
			}
		},
	}
}

// propsChangedCase 增量同步合并属性：字符串、布尔、普通整数、2^53 以上仅末位不同的整数、小数、空值、
// 切片长度、切片元素和嵌套结构各有修改，并新增属性。每种取值各占一个字段，Diff 漏报任何一种都会让预期的修改字段对不上。
// 关系只下发改动的字段：没有下发的字段保持原值，不被合并抹掉。
func propsChangedCase() matrixCase {
	link := relTriple{connects, uriPE1, uriPE2}
	return matrixCase{
		name: "props_changed",
		apply: func(ctx context.Context, g graph.GraphDB, current *assembler.GraphModel) (*assembler.GraphModel, error) {
			node := assembler.Node{Labels: deviceLabels(), URI: uriPE1, Props: map[string]any{
				"hostname": "PE-1-NEW", "serial": bigIntTwin, "mtu": 9000, "admin": false,
				"rack": "R1", "peers": []any{"PE2", "PE3", "PE9"}, "location": "BJ", "meta": upsertedMeta(),
			}}
			rel := assembler.Relation{Type: link.typ, From: link.from, To: link.to, Props: map[string]any{"sn": bigIntTwin, "util": 0.5, "note": "new"}}
			if err := g.Upsert(ctx, ReservedDBName, []assembler.Node{node}, []assembler.Relation{rel}); err != nil {
				return nil, err
			}
			changed := withNodeProps(current, uriPE1, merged(nodeProps(current, uriPE1), node.Props))
			return withRelationProps(changed, link, merged(relationProps(current, link), rel.Props)), nil
		},
		want: func(from, to typer) diffView {
			return diffView{
				changedNodes: map[string]fieldChanges{uriPE1: {
					label: "Device",
					added: typedProps(to, map[string]any{"location": "BJ"}),
					modified: map[string]valueChange{
						"hostname": {from("PE-1"), to("PE-1-NEW")},
						"serial":   {from(bigInt), to(bigIntTwin)},
						"mtu":      {from(1500), to(9000)},
						"admin":    {from(true), to(false)},
						"rack":     {from(nil), to("R1")},
						"peers":    {from([]any{"PE2", "PE3"}), to([]any{"PE2", "PE3", "PE9"})},
						"meta":     {from(baseMeta()), to(upsertedMeta())},
					},
				}},
				changedRels: map[relTriple]fieldChanges{link: {
					added: typedProps(to, map[string]any{"note": "new"}),
					modified: map[string]valueChange{
						"sn":   {from(bigInt), to(bigIntTwin)},
						"util": {from(0.25), to(0.5)},
					},
				}},
			}
		},
	}
}

// nodeAddedCase 增量同步新增一个节点和一条从既有节点出发的关系，两者都带 2^53 以上的整数和嵌套结构。
func nodeAddedCase() matrixCase {
	link := relTriple{connects, uriPE2, uriPE9}
	props := map[string]any{"hostname": "PE-9", "serial": bigIntTwin, "meta": baseMeta()}
	linkProps := map[string]any{"bw": 10, "sn": bigInt}
	return matrixCase{
		name: "node_added",
		apply: func(ctx context.Context, g graph.GraphDB, current *assembler.GraphModel) (*assembler.GraphModel, error) {
			node := assembler.Node{Labels: deviceLabels(), URI: uriPE9, Props: props}
			rel := assembler.Relation{Type: link.typ, From: link.from, To: link.to, Props: linkProps}
			if err := g.Upsert(ctx, ReservedDBName, []assembler.Node{node}, []assembler.Relation{rel}); err != nil {
				return nil, err
			}
			return withAdditions(current, []assembler.Node{node}, []assembler.Relation{rel}), nil
		},
		want: func(_, to typer) diffView {
			return diffView{
				addedNodes: map[string]nodeView{uriPE9: {labels: deviceLabels(), props: typedProps(to, props)}},
				addedRels:  map[relTriple]map[string]any{link: typedProps(to, linkProps)},
			}
		},
	}
}

// propsReplacedCase 全量同步用新图整体替换在线图：旧字段消失，一个整数改成同值的字符串，嵌套结构里多一个键。
func propsReplacedCase() matrixCase {
	props := map[string]any{
		"hostname": "PE-1", "serial": bigInt, "mtu": "1500", "admin": true, "rate": 1.5, "meta": replacedMeta(),
	}
	return matrixCase{
		name: "props_replaced",
		apply: func(ctx context.Context, g graph.GraphDB, current *assembler.GraphModel) (*assembler.GraphModel, error) {
			next := withNodeProps(current, uriPE1, props)
			if err := g.BulkCreate(ctx, ReservedDBName, next.Nodes, next.Relations); err != nil {
				return nil, err
			}
			return next, nil
		},
		want: func(from, to typer) diffView {
			return diffView{changedNodes: map[string]fieldChanges{uriPE1: {
				label:   "Device",
				removed: typedProps(from, map[string]any{"legacy": "old", "rack": nil, "peers": []any{"PE2", "PE3"}}),
				modified: map[string]valueChange{
					"mtu":  {from(1500), to("1500")},
					"meta": {from(baseMeta()), to(replacedMeta())},
				},
			}}}
		},
	}
}
