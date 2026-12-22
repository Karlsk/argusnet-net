// Package snapshot 实现快照管理。
// lifecycle_matrix_assert_test.go 提供生命周期矩阵的逐项断言：差异与全图先转成按 URI 或三元组索引的规范化形式，
// 再核对集合、标签、每个属性值的类型与内容，以及每个修改字段的新旧值。
package snapshot

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

// relTriple 唯一标识一条有向关系：类型、源节点、目标节点。
type relTriple struct{ typ, from, to string }

func (r relTriple) String() string { return fmt.Sprintf("%s %s -> %s", r.typ, r.from, r.to) }

func keyOf(r assembler.Relation) relTriple { return relTriple{r.Type, r.From, r.To} }

// nodeView 是一个节点的标签与属性。
type nodeView struct {
	labels []string
	props  map[string]any
}

// valueChange 是一个字段修改前后的值。
type valueChange struct{ from, to any }

// fieldChanges 是一个节点或关系的字段级差异：新增、删除与修改的属性。
type fieldChanges struct {
	label    string
	added    map[string]any
	removed  map[string]any
	modified map[string]valueChange
}

// diffView 是差异的规范化形式：新增、删除与变更各自按 URI 或三元组索引，空集合与 nil 等价。
type diffView struct {
	addedNodes, removedNodes map[string]nodeView
	addedRels, removedRels   map[relTriple]map[string]any
	changedNodes             map[string]fieldChanges
	changedRels              map[relTriple]fieldChanges
}

// mirror 返回反向对照的预期：新增与删除互换，修改字段的新旧值互换。
func (v diffView) mirror() diffView {
	return diffView{
		addedNodes:   v.removedNodes,
		removedNodes: v.addedNodes,
		addedRels:    v.removedRels,
		removedRels:  v.addedRels,
		changedNodes: mirrorChanges(v.changedNodes),
		changedRels:  mirrorChanges(v.changedRels),
	}
}

func mirrorChanges[K comparable](changes map[K]fieldChanges) map[K]fieldChanges {
	if changes == nil {
		return nil
	}
	out := make(map[K]fieldChanges, len(changes))
	for key, c := range changes {
		modified := make(map[string]valueChange, len(c.modified))
		for field, change := range c.modified {
			modified[field] = valueChange{from: change.to, to: change.from}
		}
		out[key] = fieldChanges{label: c.label, added: c.removed, removed: c.added, modified: modified}
	}
	return out
}

// nodeIndex 把节点按 URI 索引。
func nodeIndex(nodes []assembler.Node) map[string]nodeView {
	index := make(map[string]nodeView, len(nodes))
	for _, n := range nodes {
		index[n.URI] = nodeView{labels: n.Labels, props: n.Props}
	}
	return index
}

// relationIndex 把关系按三元组索引，值是关系属性。
func relationIndex(rels []assembler.Relation) map[relTriple]map[string]any {
	index := make(map[relTriple]map[string]any, len(rels))
	for _, r := range rels {
		index[keyOf(r)] = r.Props
	}
	return index
}

func valueChanges(fields map[string]FieldChange) map[string]valueChange {
	out := make(map[string]valueChange, len(fields))
	for name, c := range fields {
		out[name] = valueChange{from: c.OldValue, to: c.NewValue}
	}
	return out
}

// viewOf 把 SnapshotDiff 转成规范化形式。索引后的条目数少于列表长度，说明同一个 URI 或三元组出现了多次。
func viewOf(t *testing.T, diff *SnapshotDiff) diffView {
	t.Helper()
	v := diffView{
		addedNodes:   nodeIndex(diff.AddedNodes),
		removedNodes: nodeIndex(diff.RemovedNodes),
		addedRels:    relationIndex(diff.AddedRels),
		removedRels:  relationIndex(diff.RemovedRels),
		changedNodes: make(map[string]fieldChanges, len(diff.ChangedNodes)),
		changedRels:  make(map[relTriple]fieldChanges, len(diff.ChangedRels)),
	}
	for _, n := range diff.ChangedNodes {
		v.changedNodes[n.URI] = fieldChanges{label: n.Label, added: n.AddedFields, removed: n.RemovedFields, modified: valueChanges(n.ModifiedFields)}
	}
	for _, r := range diff.ChangedRels {
		key := relTriple{r.Type, r.From, r.To}
		v.changedRels[key] = fieldChanges{added: r.AddedFields, removed: r.RemovedFields, modified: valueChanges(r.ModifiedFields)}
	}
	if len(v.addedNodes) != len(diff.AddedNodes) || len(v.removedNodes) != len(diff.RemovedNodes) {
		t.Errorf("SnapshotDiff lists an added or removed node more than once")
	}
	if len(v.addedRels) != len(diff.AddedRels) || len(v.removedRels) != len(diff.RemovedRels) {
		t.Errorf("SnapshotDiff lists an added or removed relation more than once")
	}
	if len(v.changedNodes) != len(diff.ChangedNodes) || len(v.changedRels) != len(diff.ChangedRels) {
		t.Errorf("SnapshotDiff lists a changed node or relation more than once")
	}
	return v
}

func describeNode(uri string) string      { return "node " + uri }
func describeRelation(k relTriple) string { return "relation " + k.String() }

// assertSameKeys 报告 got 相对 want 缺少或多余的条目。
func assertSameKeys[K comparable, V any](t *testing.T, what string, got, want map[K]V, describe func(K) string) {
	t.Helper()
	for key := range want {
		if _, ok := got[key]; !ok {
			t.Errorf("%s: missing %s", what, describe(key))
		}
	}
	for key := range got {
		if _, ok := want[key]; !ok {
			t.Errorf("%s: unexpected %s", what, describe(key))
		}
	}
}

// assertPropsEqual 逐个属性比较类型与内容：nil 与空映射等价，整数按具体类型区分。
func assertPropsEqual(t *testing.T, what string, got, want map[string]any) {
	t.Helper()
	for name, wantValue := range want {
		gotValue, ok := got[name]
		if !ok {
			t.Errorf("%s: property %q missing, want %#v", what, name, wantValue)
			continue
		}
		if !reflect.DeepEqual(gotValue, wantValue) {
			t.Errorf("%s: property %q = %#v, want %#v", what, name, gotValue, wantValue)
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			t.Errorf("%s: unexpected property %q = %#v", what, name, got[name])
		}
	}
}

// assertNodeSets 断言节点集合逐项相等：URI 集合、每个节点的标签与属性。
func assertNodeSets(t *testing.T, what string, got, want map[string]nodeView) {
	t.Helper()
	assertSameKeys(t, what, got, want, describeNode)
	for uri, w := range want {
		g, ok := got[uri]
		if !ok {
			continue
		}
		if !slices.Equal(g.labels, w.labels) {
			t.Errorf("%s: node %s labels = %v, want %v", what, uri, g.labels, w.labels)
		}
		assertPropsEqual(t, what+" node "+uri, g.props, w.props)
	}
}

// assertRelationSets 断言关系集合逐项相等：三元组集合与每条关系的属性。
func assertRelationSets(t *testing.T, what string, got, want map[relTriple]map[string]any) {
	t.Helper()
	assertSameKeys(t, what, got, want, describeRelation)
	for key, w := range want {
		if g, ok := got[key]; ok {
			assertPropsEqual(t, what+" "+key.String(), g, w)
		}
	}
}

// assertChanges 断言字段级差异逐项相等：涉及的对象、新增、删除与修改的属性，以及每个修改的新旧值。
func assertChanges[K comparable](t *testing.T, what string, got, want map[K]fieldChanges, describe func(K) string) {
	t.Helper()
	assertSameKeys(t, what, got, want, describe)
	for key, w := range want {
		g, ok := got[key]
		if !ok {
			continue
		}
		target := what + " " + describe(key)
		if g.label != w.label {
			t.Errorf("%s: label = %q, want %q", target, g.label, w.label)
		}
		assertPropsEqual(t, target+" added fields", g.added, w.added)
		assertPropsEqual(t, target+" removed fields", g.removed, w.removed)
		for field, wantChange := range w.modified {
			if gotChange := g.modified[field]; !reflect.DeepEqual(gotChange, wantChange) {
				t.Errorf("%s: modified field %q = %#v, want %#v", target, field, gotChange, wantChange)
			}
		}
		for field := range g.modified {
			if _, ok := w.modified[field]; !ok {
				t.Errorf("%s: unexpected modified field %q = %#v", target, field, g.modified[field])
			}
		}
	}
}

// assertDiffView 断言差异的六个集合与预期逐项相等。
func assertDiffView(t *testing.T, what string, got, want diffView) {
	t.Helper()
	assertNodeSets(t, what+" AddedNodes", got.addedNodes, want.addedNodes)
	assertNodeSets(t, what+" RemovedNodes", got.removedNodes, want.removedNodes)
	assertRelationSets(t, what+" AddedRels", got.addedRels, want.addedRels)
	assertRelationSets(t, what+" RemovedRels", got.removedRels, want.removedRels)
	assertChanges(t, what+" ChangedNodes", got.changedNodes, want.changedNodes, describeNode)
	assertChanges(t, what+" ChangedRels", got.changedRels, want.changedRels, describeRelation)
}

// assertDiff 比较两个库并核对差异。default 表示在线图。
func assertDiff(t *testing.T, ctx context.Context, mgr *SnapshotManager, a, b string, want diffView) {
	t.Helper()
	diff, err := mgr.Diff(ctx, a, b)
	if err != nil {
		t.Fatalf("Diff(%q, %q) error = %v", a, b, err)
	}
	assertDiffView(t, fmt.Sprintf("Diff(%q, %q)", a, b), viewOf(t, diff), want)
}

// assertGraphEqual 断言两张图逐项相等：节点与关系的集合、每个节点的标签、每个属性值的类型与内容。
func assertGraphEqual(t *testing.T, what string, got, want *assembler.GraphModel) {
	t.Helper()
	gotNodes, wantNodes := nodeIndex(got.Nodes), nodeIndex(want.Nodes)
	if len(gotNodes) != len(got.Nodes) || len(wantNodes) != len(want.Nodes) {
		t.Errorf("%s: a node URI appears more than once", what)
	}
	assertNodeSets(t, what, gotNodes, wantNodes)
	gotRels, wantRels := relationIndex(got.Relations), relationIndex(want.Relations)
	if len(gotRels) != len(got.Relations) || len(wantRels) != len(want.Relations) {
		t.Errorf("%s: a relation appears more than once", what)
	}
	assertRelationSets(t, what, gotRels, wantRels)
}
