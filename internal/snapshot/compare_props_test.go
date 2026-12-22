// Package snapshot 实现快照管理。
// compare_props_test.go 验证快照差异（Diff）对属性值变化的精确报告、图驱动差异到 SnapshotDiff 的字段映射，
// 并提供基于内存图驱动的断言辅助。
package snapshot

import (
	"context"
	"reflect"
	"testing"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/graph"
)

// bigInt 是 2^53+1，即 float64 无法精确表示的最小正整数。
const bigInt = int64(1<<53 + 1)

// TestDiff_ReportsExactValueChanges 两份 YAML 归档经 Diff（图驱动 DiffDBs）对比，
// 同类型值的翻转（布尔、字符串、小数、2^53 以上仅末位不同的整数）、数值与其文本形式、
// 嵌套容器里的同类变化必须被报出，且新旧值保持精确、变更节点带有标签。
func TestDiff_ReportsExactValueChanges(t *testing.T) {
	snapDir := t.TempDir()
	writeTestSnapshot(t, snapDir, "snap-a",
		[]yamlNodeItem{
			{Labels: []string{"Resource", "Device"}, URI: "device:bigint", Props: map[string]any{"sn": int(1 << 53)}},
			{Labels: []string{"Resource", "Device"}, URI: "device:uint64", Props: map[string]any{"sn": uint64(1 << 63)}},
			{Labels: []string{"Resource", "Device"}, URI: "device:numstr", Props: map[string]any{"mtu": 1500}},
			{Labels: []string{"Resource", "Device"}, URI: "device:boolstr", Props: map[string]any{"admin": true}},
			{Labels: []string{"Resource", "Device"}, URI: "device:basic", Props: map[string]any{
				"admin_up": true,
				"hostname": "r1",
				"load":     12.5,
			}},
			{Labels: []string{"Resource", "Device"}, URI: "device:nested", Props: map[string]any{
				"meta": map[string]any{"id": 5, "tags": []any{1, "two"}},
			}},
			{Labels: []string{"Resource", "Device"}, URI: "device:unchanged", Props: map[string]any{
				"mtu":  1500,
				"meta": map[string]any{"a": 1, "b": 2},
			}},
		},
		[]yamlRelItem{
			{Type: "CONNECTS", From: "device:unchanged", To: "device:bigint", Props: map[string]any{"sn": int(1 << 53)}},
		},
	)
	writeTestSnapshot(t, snapDir, "snap-b",
		[]yamlNodeItem{
			{Labels: []string{"Resource", "Device"}, URI: "device:bigint", Props: map[string]any{"sn": int(1<<53) + 1}},
			{Labels: []string{"Resource", "Device"}, URI: "device:uint64", Props: map[string]any{"sn": uint64(1<<63) + 1}},
			{Labels: []string{"Resource", "Device"}, URI: "device:numstr", Props: map[string]any{"mtu": "1500"}},
			{Labels: []string{"Resource", "Device"}, URI: "device:boolstr", Props: map[string]any{"admin": "true"}},
			{Labels: []string{"Resource", "Device"}, URI: "device:basic", Props: map[string]any{
				"admin_up": false,
				"hostname": "r2",
				"load":     13.5,
			}},
			{Labels: []string{"Resource", "Device"}, URI: "device:nested", Props: map[string]any{
				"meta": map[string]any{"id": "5", "tags": []any{"one", 2}},
			}},
			{Labels: []string{"Resource", "Device"}, URI: "device:unchanged", Props: map[string]any{
				"meta": map[string]any{"b": 2, "a": 1},
				"mtu":  1500,
			}},
		},
		[]yamlRelItem{
			{Type: "CONNECTS", From: "device:unchanged", To: "device:bigint", Props: map[string]any{"sn": int(1<<53) + 1}},
		},
	)

	ctx := t.Context()
	g := newInMemoryGraph(t, ctx, 2)
	diff, err := NewSnapshotManager(g, NewGraphLock(), snapDir, 5).Diff(ctx, "snap-a", "snap-b")
	if err != nil {
		t.Fatalf("Diff() error = %v", err)
	}

	assertChangedNodes(t, diff, map[string][]string{
		"device:bigint":  {"sn"},
		"device:uint64":  {"sn"},
		"device:numstr":  {"mtu"},
		"device:boolstr": {"admin"},
		"device:basic":   {"admin_up", "hostname", "load"},
		"device:nested":  {"meta"},
	})
	assertNodeFieldChange(t, diff, "device:bigint", "sn", int(1<<53), int(1<<53)+1)
	assertNodeFieldChange(t, diff, "device:uint64", "sn", uint64(1<<63), uint64(1<<63)+1)
	assertNodeFieldChange(t, diff, "device:numstr", "mtu", 1500, "1500")
	assertNodeFieldChange(t, diff, "device:boolstr", "admin", true, "true")
	assertNodeFieldChange(t, diff, "device:basic", "admin_up", true, false)
	assertNodeFieldChange(t, diff, "device:basic", "hostname", "r1", "r2")
	assertNodeFieldChange(t, diff, "device:basic", "load", 12.5, 13.5)
	for _, nc := range diff.ChangedNodes {
		if nc.Label != "Device" {
			t.Errorf("%s: Label = %q, want %q", nc.URI, nc.Label, "Device")
		}
	}

	if len(diff.AddedNodes) != 0 || len(diff.RemovedNodes) != 0 || len(diff.AddedRels) != 0 || len(diff.RemovedRels) != 0 {
		t.Errorf("added/removed = %d/%d nodes, %d/%d rels, want all zero", len(diff.AddedNodes), len(diff.RemovedNodes), len(diff.AddedRels), len(diff.RemovedRels))
	}
	if len(diff.ChangedRels) != 1 {
		t.Fatalf("ChangedRels = %+v, want exactly one CONNECTS device:unchanged -> device:bigint", diff.ChangedRels)
	}
	rc := diff.ChangedRels[0]
	if rc.Type != "CONNECTS" || rc.From != "device:unchanged" || rc.To != "device:bigint" {
		t.Errorf("ChangedRels[0] = %+v, want CONNECTS device:unchanged -> device:bigint", rc)
	}
	fc, ok := rc.ModifiedFields["sn"]
	if !ok {
		t.Fatalf("ChangedRels[0].ModifiedFields = %v, want key %q", rc.ModifiedFields, "sn")
	}
	if fc.OldValue != int(1<<53) || fc.NewValue != int(1<<53)+1 {
		t.Errorf("ChangedRels[0] sn change = {%v, %v}, want {%d, %d}", fc.OldValue, fc.NewValue, int(1<<53), int(1<<53)+1)
	}
}

// TestDiff_ReportsAddedAndRemovedFields a 有而 b 没有的属性必须报为 RemovedFields，b 有而 a 没有的报为 AddedFields，
// 值保持原值；同一批里未变的节点不能出现在变更列表里，关系上的增删也要一并报出。
func TestDiff_ReportsAddedAndRemovedFields(t *testing.T) {
	snapDir := t.TempDir()
	writeTestSnapshot(t, snapDir, "snap-a",
		[]yamlNodeItem{
			{Labels: []string{"Resource", "Device"}, URI: "device:dropped", Props: map[string]any{"serial": "SN-1", "mtu": 1500}},
			{Labels: []string{"Resource", "Device"}, URI: "device:added", Props: map[string]any{"mtu": 1500}},
			{Labels: []string{"Resource", "Device"}, URI: "device:same", Props: map[string]any{"mtu": 1500}},
		},
		[]yamlRelItem{
			{Type: "CONNECTS", From: "device:same", To: "device:dropped", Props: map[string]any{"bandwidth": 1000, "note": "old"}},
		},
	)
	writeTestSnapshot(t, snapDir, "snap-b",
		[]yamlNodeItem{
			{Labels: []string{"Resource", "Device"}, URI: "device:dropped", Props: map[string]any{"mtu": 1500}},
			{Labels: []string{"Resource", "Device"}, URI: "device:added", Props: map[string]any{"mtu": 1500, "serial": "SN-2"}},
			{Labels: []string{"Resource", "Device"}, URI: "device:same", Props: map[string]any{"mtu": 1500}},
		},
		[]yamlRelItem{
			{Type: "CONNECTS", From: "device:same", To: "device:dropped", Props: map[string]any{"bandwidth": 1000, "desc": "new"}},
		},
	)

	ctx := t.Context()
	g := newInMemoryGraph(t, ctx, 2)
	diff, err := NewSnapshotManager(g, NewGraphLock(), snapDir, 5).Diff(ctx, "snap-a", "snap-b")
	if err != nil {
		t.Fatalf("Diff() error = %v", err)
	}
	if len(diff.AddedNodes) != 0 || len(diff.RemovedNodes) != 0 || len(diff.AddedRels) != 0 || len(diff.RemovedRels) != 0 {
		t.Fatalf("added/removed = %d/%d nodes, %d/%d rels, want all zero",
			len(diff.AddedNodes), len(diff.RemovedNodes), len(diff.AddedRels), len(diff.RemovedRels))
	}

	// ChangedNodes 按 URI 排序：device:added 在前，device:dropped 在后
	wantNodes := []struct {
		uri            string
		added, removed map[string]any
	}{
		{uri: "device:added", added: map[string]any{"serial": "SN-2"}},
		{uri: "device:dropped", removed: map[string]any{"serial": "SN-1"}},
	}
	if len(diff.ChangedNodes) != len(wantNodes) {
		t.Fatalf("ChangedNodes = %+v, want exactly device:added and device:dropped", diff.ChangedNodes)
	}
	for i, want := range wantNodes {
		nc := diff.ChangedNodes[i]
		if nc.URI != want.uri {
			t.Errorf("ChangedNodes[%d].URI = %q, want %q", i, nc.URI, want.uri)
			continue
		}
		if nc.Label != "Device" {
			t.Errorf("%s: Label = %q, want %q", nc.URI, nc.Label, "Device")
		}
		if len(nc.AddedFields) != len(want.added) || len(nc.RemovedFields) != len(want.removed) || len(nc.ModifiedFields) != 0 {
			t.Errorf("%s: added = %+v, removed = %+v, modified = %+v; want added %+v, removed %+v, nothing modified",
				nc.URI, nc.AddedFields, nc.RemovedFields, nc.ModifiedFields, want.added, want.removed)
			continue
		}
		for k, v := range want.added {
			if !reflect.DeepEqual(nc.AddedFields[k], v) {
				t.Errorf("%s: AddedFields[%q] = %#v, want %#v", nc.URI, k, nc.AddedFields[k], v)
			}
		}
		for k, v := range want.removed {
			if !reflect.DeepEqual(nc.RemovedFields[k], v) {
				t.Errorf("%s: RemovedFields[%q] = %#v, want %#v", nc.URI, k, nc.RemovedFields[k], v)
			}
		}
	}

	if len(diff.ChangedRels) != 1 {
		t.Fatalf("ChangedRels = %+v, want exactly one CONNECTS device:same -> device:dropped", diff.ChangedRels)
	}
	rc := diff.ChangedRels[0]
	if rc.Type != "CONNECTS" || rc.From != "device:same" || rc.To != "device:dropped" {
		t.Errorf("ChangedRels[0] = %+v, want CONNECTS device:same -> device:dropped", rc)
	}
	if len(rc.AddedFields) != 1 || !reflect.DeepEqual(rc.AddedFields["desc"], "new") {
		t.Errorf("ChangedRels[0] AddedFields = %+v, want {desc: new}", rc.AddedFields)
	}
	if len(rc.RemovedFields) != 1 || !reflect.DeepEqual(rc.RemovedFields["note"], "old") {
		t.Errorf("ChangedRels[0] RemovedFields = %+v, want {note: old}", rc.RemovedFields)
	}
	if len(rc.ModifiedFields) != 0 {
		t.Errorf("ChangedRels[0] ModifiedFields = %+v, want empty", rc.ModifiedFields)
	}
}

// TestMapGraphDiff_MapsEveryField 验证图驱动的差异映射到对外的 SnapshotDiff 时不丢字段：
// 节点和关系的新增、删除、属性变更，以及每条属性变更里的新增、删除、修改，都必须原样出现。
// 任何一项在映射时丢失，接口就会静默地少报一类差异。
func TestMapGraphDiff_MapsEveryField(t *testing.T) {
	gd := &graph.GraphDiff{
		AddedNodes:   []assembler.Node{{Labels: []string{"Device"}, URI: "device:new"}},
		RemovedNodes: []assembler.Node{{Labels: []string{"Device"}, URI: "device:gone"}},
		AddedRels:    []assembler.Relation{{Type: "CONNECTS", From: "device:001", To: "device:new"}},
		RemovedRels:  []assembler.Relation{{Type: "CONNECTS", From: "device:001", To: "device:gone"}},
		ChangedNodes: []graph.NodeDiff{{
			URI:            "device:001",
			Label:          "Device",
			AddedFields:    map[string]any{"mtu": 1500},
			RemovedFields:  map[string]any{"serial": "SN-OLD"},
			ModifiedFields: map[string]graph.FieldDiff{"status": {Old: "up", New: "down"}},
		}},
		ChangedRels: []graph.RelDiff{{
			Type:           "CONNECTS",
			From:           "device:001",
			To:             "device:002",
			AddedFields:    map[string]any{"mtu": 1500},
			RemovedFields:  map[string]any{"old": true},
			ModifiedFields: map[string]graph.FieldDiff{"bandwidth": {Old: 100, New: 200}},
		}},
	}
	want := &SnapshotDiff{
		AddedNodes:   gd.AddedNodes,
		RemovedNodes: gd.RemovedNodes,
		AddedRels:    gd.AddedRels,
		RemovedRels:  gd.RemovedRels,
		ChangedNodes: []NodeChange{{
			URI:            "device:001",
			Label:          "Device",
			AddedFields:    map[string]any{"mtu": 1500},
			RemovedFields:  map[string]any{"serial": "SN-OLD"},
			ModifiedFields: map[string]FieldChange{"status": {OldValue: "up", NewValue: "down"}},
		}},
		ChangedRels: []RelChange{{
			Type:           "CONNECTS",
			From:           "device:001",
			To:             "device:002",
			AddedFields:    map[string]any{"mtu": 1500},
			RemovedFields:  map[string]any{"old": true},
			ModifiedFields: map[string]FieldChange{"bandwidth": {OldValue: 100, NewValue: 200}},
		}},
	}
	if got := mapGraphDiff(gd); !reflect.DeepEqual(got, want) {
		t.Errorf("mapGraphDiff() = %+v\nwant %+v", got, want)
	}
	if got := mapGraphDiff(nil); !reflect.DeepEqual(got, &SnapshotDiff{}) {
		t.Errorf("mapGraphDiff(nil) = %+v, want an empty diff", got)
	}
}

// newInMemoryGraph 创建不依赖 PostgreSQL 的内存图驱动，并在测试结束时关闭。
func newInMemoryGraph(t *testing.T, ctx context.Context, maxActiveDBs int) graph.GraphDB {
	t.Helper()
	g, err := graph.NewPGMemoryGraph(ctx, nil, maxActiveDBs)
	if err != nil {
		t.Fatalf("NewPGMemoryGraph() error = %v", err)
	}
	t.Cleanup(func() {
		if err := g.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	})
	return g
}

// assertChangedNodes 断言差异结果恰好包含 wantModified 列出的节点及其被修改的属性。
func assertChangedNodes(t *testing.T, diff *SnapshotDiff, wantModified map[string][]string) {
	t.Helper()
	if len(diff.ChangedNodes) != len(wantModified) {
		t.Errorf("ChangedNodes = %d, want %d: %+v", len(diff.ChangedNodes), len(wantModified), diff.ChangedNodes)
	}
	for _, nc := range diff.ChangedNodes {
		want, ok := wantModified[nc.URI]
		if !ok {
			t.Errorf("unexpected changed node %q", nc.URI)
			continue
		}
		if len(nc.AddedFields) != 0 || len(nc.RemovedFields) != 0 {
			t.Errorf("%s: added = %v, removed = %v, want both empty", nc.URI, nc.AddedFields, nc.RemovedFields)
		}
		if len(nc.ModifiedFields) != len(want) {
			t.Errorf("%s: ModifiedFields = %d (%v), want %d (%v)", nc.URI, len(nc.ModifiedFields), nc.ModifiedFields, len(want), want)
			continue
		}
		for _, k := range want {
			if _, ok := nc.ModifiedFields[k]; !ok {
				t.Errorf("%s: ModifiedFields[%q] missing", nc.URI, k)
			}
		}
	}
}

// assertNodeFieldChange 断言节点 uri 的属性 key 被报为修改，且新旧值与期望值完全一致。
func assertNodeFieldChange(t *testing.T, diff *SnapshotDiff, uri, key string, wantOld, wantNew any) {
	t.Helper()
	for _, nc := range diff.ChangedNodes {
		if nc.URI != uri {
			continue
		}
		fc, ok := nc.ModifiedFields[key]
		if !ok {
			t.Errorf("%s: ModifiedFields[%q] missing, got %v", uri, key, nc.ModifiedFields)
			return
		}
		if fc.OldValue != wantOld || fc.NewValue != wantNew {
			t.Errorf("%s: %s change = {%#v, %#v}, want {%#v, %#v}", uri, key, fc.OldValue, fc.NewValue, wantOld, wantNew)
		}
		return
	}
}
