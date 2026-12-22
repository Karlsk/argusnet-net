// Package snapshot 实现快照管理。
// lifecycle_matrix_helpers_test.go 提供生命周期矩阵的辅助：归档重载后的类型换算、在线图模型的派生，
// 以及对驱动与管理器的操作。
package snapshot

import (
	"context"
	"slices"
	"testing"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/graph"
)

// typer 把在线图里的属性值换成某一端的实际类型。
type typer func(any) any

// liveTypes 原样保留在线图里的类型。
func liveTypes(v any) any { return v }

// archiveTypes 返回归档重载后的值：Blob 解压把 int64 范围内的整数还原为 int64，YAML 解码得到 int；
// 小数、字符串、布尔、空值与容器的形状不变。2^53 以上的整数同样保持精确，不能退成 float64。
func archiveTypes(fromBlob bool) typer {
	return func(v any) any { return retype(v, fromBlob) }
}

func retype(v any, fromBlob bool) any {
	switch x := v.(type) {
	case int:
		if fromBlob {
			return int64(x)
		}
	case int64:
		if !fromBlob {
			return int(x)
		}
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, item := range x {
			out[k] = retype(item, fromBlob)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = retype(item, fromBlob)
		}
		return out
	}
	return v
}

// typedProps 把每个属性值经 f 换算，nil 保持为 nil。
func typedProps(f typer, props map[string]any) map[string]any {
	if props == nil {
		return nil
	}
	out := make(map[string]any, len(props))
	for name, v := range props {
		out[name] = f(v)
	}
	return out
}

// typedModel 把整张图的属性值经 f 换算。
func typedModel(model *assembler.GraphModel, f typer) *assembler.GraphModel {
	nodes := make([]assembler.Node, len(model.Nodes))
	for i, n := range model.Nodes {
		nodes[i] = assembler.Node{Labels: n.Labels, URI: n.URI, Props: typedProps(f, n.Props)}
	}
	rels := make([]assembler.Relation, len(model.Relations))
	for i, r := range model.Relations {
		rels[i] = assembler.Relation{Type: r.Type, From: r.From, To: r.To, Props: typedProps(f, r.Props)}
	}
	return &assembler.GraphModel{Nodes: nodes, Relations: rels}
}

func deviceLabels() []string { return []string{"Resource", "Device"} }

// nodeProps 取模型里节点的属性。
func nodeProps(model *assembler.GraphModel, uri string) map[string]any {
	for _, n := range model.Nodes {
		if n.URI == uri {
			return n.Props
		}
	}
	return nil
}

// relationProps 取模型里关系的属性。
func relationProps(model *assembler.GraphModel, key relTriple) map[string]any {
	for _, r := range model.Relations {
		if keyOf(r) == key {
			return r.Props
		}
	}
	return nil
}

// merged 返回 base 的副本并写入 overrides，与驱动的增量合并同义：同名字段整体替换，不深入嵌套结构。
func merged(base, overrides map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(overrides))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range overrides {
		out[k] = v
	}
	return out
}

// withNodeProps 返回把节点 uri 的属性整体换成 props 的模型，其余节点与关系沿用 base。
func withNodeProps(base *assembler.GraphModel, uri string, props map[string]any) *assembler.GraphModel {
	nodes := slices.Clone(base.Nodes)
	for i := range nodes {
		if nodes[i].URI == uri {
			nodes[i].Props = props
		}
	}
	return &assembler.GraphModel{Nodes: nodes, Relations: base.Relations}
}

// withRelationProps 返回把一条关系的属性整体换成 props 的模型，其余沿用 base。
func withRelationProps(base *assembler.GraphModel, key relTriple, props map[string]any) *assembler.GraphModel {
	rels := slices.Clone(base.Relations)
	for i := range rels {
		if keyOf(rels[i]) == key {
			rels[i].Props = props
		}
	}
	return &assembler.GraphModel{Nodes: base.Nodes, Relations: rels}
}

// withAdditions 返回追加节点与关系后的模型。
func withAdditions(base *assembler.GraphModel, nodes []assembler.Node, rels []assembler.Relation) *assembler.GraphModel {
	return &assembler.GraphModel{
		Nodes:     append(slices.Clone(base.Nodes), nodes...),
		Relations: append(slices.Clone(base.Relations), rels...),
	}
}

// withoutRelations 返回去掉这些关系后的模型，节点不受影响。
func withoutRelations(base *assembler.GraphModel, keys ...relTriple) *assembler.GraphModel {
	rels := make([]assembler.Relation, 0, len(base.Relations))
	for _, r := range base.Relations {
		if !slices.Contains(keys, keyOf(r)) {
			rels = append(rels, r)
		}
	}
	return &assembler.GraphModel{Nodes: base.Nodes, Relations: rels}
}

// withoutNodes 返回去掉这些节点及其全部出入边后的模型，即驱动按 URI 删除节点时的级联结果。
func withoutNodes(base *assembler.GraphModel, uris ...string) *assembler.GraphModel {
	gone := make(map[string]bool, len(uris))
	for _, uri := range uris {
		gone[uri] = true
	}
	model := &assembler.GraphModel{}
	for _, n := range base.Nodes {
		if !gone[n.URI] {
			model.Nodes = append(model.Nodes, n)
		}
	}
	for _, r := range base.Relations {
		if !gone[r.From] && !gone[r.To] {
			model.Relations = append(model.Relations, r)
		}
	}
	return model
}

// fullGraph 读取一个逻辑库的全图。
func fullGraph(t *testing.T, ctx context.Context, g graph.GraphDB, db string) *assembler.GraphModel {
	t.Helper()
	model, err := g.GetFullGraph(ctx, db)
	if err != nil {
		t.Fatalf("GetFullGraph(%q) error = %v", db, err)
	}
	return model
}

// seedLiveGraph 用模型整体替换在线图，等同一次全量同步的发布。
func seedLiveGraph(t *testing.T, ctx context.Context, g graph.GraphDB, model *assembler.GraphModel) {
	t.Helper()
	if err := g.BulkCreate(ctx, ReservedDBName, model.Nodes, model.Relations); err != nil {
		t.Fatalf("BulkCreate(default) error = %v", err)
	}
}

// createSnapshot 从在线图创建快照，并核对元数据里的计数。
func createSnapshot(t *testing.T, ctx context.Context, mgr *SnapshotManager, name string, model *assembler.GraphModel) {
	t.Helper()
	meta, err := mgr.Create(ctx, name)
	if err != nil {
		t.Fatalf("Create(%q) error = %v", name, err)
	}
	if meta.NodeCount != len(model.Nodes) || meta.RelCount != len(model.Relations) {
		t.Errorf("Create(%q) counted %d nodes, %d rels, want %d, %d", name, meta.NodeCount, meta.RelCount, len(model.Nodes), len(model.Relations))
	}
}

// applyChange 在在线图上制造变更：变更后的在线图由变更前的在线图派生，并核对驱动里的结果与之一致。
// 变更前的在线图取自驱动，因为恢复之后它沿用归档里的类型，与同步写入时的类型不一定相同。
func applyChange(t *testing.T, ctx context.Context, g graph.GraphDB, c matrixCase) *assembler.GraphModel {
	t.Helper()
	before := fullGraph(t, ctx, g, ReservedDBName)
	changed, err := c.apply(ctx, g, before)
	if err != nil {
		t.Fatalf("%s: apply change: %v", c.name, err)
	}
	assertGraphEqual(t, "default after "+c.name, fullGraph(t, ctx, g, ReservedDBName), changed)
	return changed
}

// snapshotGraph 先加载快照，再在读锁内读取快照库的全图。
func snapshotGraph(t *testing.T, ctx context.Context, mgr *SnapshotManager, g graph.GraphDB, name string) *assembler.GraphModel {
	t.Helper()
	release, err := mgr.AcquireRead(ctx, name)
	if err != nil {
		t.Fatalf("AcquireRead(%q) error = %v", name, err)
	}
	snapshot, err := g.GetFullGraph(ctx, name)
	release()
	if err != nil {
		t.Fatalf("GetFullGraph(%q) error = %v", name, err)
	}
	return snapshot
}

// restore 把快照恢复到在线图。
func restore(t *testing.T, ctx context.Context, mgr *SnapshotManager, name string) {
	t.Helper()
	if err := mgr.Restore(ctx, name); err != nil {
		t.Fatalf("Restore(%q) error = %v", name, err)
	}
}
