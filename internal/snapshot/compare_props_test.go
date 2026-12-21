// Package snapshot 实现快照管理。
// compare_props_test.go 验证快照本地对比（LocalDiff）的属性值判等口径，以及它与图驱动 DiffDBs 的一致性。
package snapshot

import (
	"context"
	"fmt"
	"math"
	"reflect"
	"testing"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/graph"
)

// bigInt 是 2^53+1，即 float64 无法精确表示的最小正整数。
const bigInt = int64(1<<53 + 1)

// propValueCase 是一对属性值及其判等预期：wantEqual 为 true 时不能被报成 modified。
type propValueCase struct {
	name      string
	a, b      any
	wantEqual bool
}

// propValueCases 覆盖属性值判等的全部口径，compareProps 与图驱动 DiffDBs 必须给出相同结论。
func propValueCases() []propValueCase {
	return []propValueCase{
		// 数值归一化：同一个数的不同写法视为相等
		{name: "int vs float64", a: int(42), b: float64(42), wantEqual: true},
		{name: "int64 vs float64", a: int64(42), b: float64(42), wantEqual: true},
		{name: "int vs int64", a: int(42), b: int64(42), wantEqual: true},
		{name: "same large int64", a: bigInt, b: bigInt, wantEqual: true},
		{name: "int64 vs uint64 same value", a: bigInt, b: uint64(bigInt), wantEqual: true},
		{name: "nil vs nil", a: nil, b: nil, wantEqual: true},
		{name: "same string", a: "up", b: "up", wantEqual: true},
		{name: "same bool", a: true, b: true, wantEqual: true},
		// 整数按精确值：float64 无法区分的相邻整数必须判为不同
		{name: "int64 neighbors above 2^53", a: int64(1 << 53), b: bigInt, wantEqual: false},
		{name: "uint64 vs int64 neighbors above 2^53", a: uint64(1 << 53), b: bigInt, wantEqual: false},
		{name: "int64 -1 vs uint64 max", a: int64(-1), b: uint64(math.MaxUint64), wantEqual: false},
		{name: "int vs float64 different value", a: int(42), b: float64(43), wantEqual: false},
		// 类型不同即不同：数值与其文本形式不能判为相等
		{name: "int vs numeric string", a: 5, b: "5", wantEqual: false},
		{name: "numeric string vs int", a: "5", b: 5, wantEqual: false},
		{name: "float64 vs numeric string", a: 1.5, b: "1.5", wantEqual: false},
		{name: "int32 vs numeric string", a: int32(5), b: "5", wantEqual: false},
		{name: "bool vs bool string", a: true, b: "true", wantEqual: false},
		{name: "nil vs empty string", a: nil, b: "", wantEqual: false},
		{name: "different strings", a: "up", b: "down", wantEqual: false},
		// 嵌套容器递归使用同一口径
		{name: "nested map int vs float64", a: map[string]any{"a": 1, "b": 2}, b: map[string]any{"b": 2.0, "a": 1.0}, wantEqual: true},
		{name: "typed vs untyped slice", a: []string{"a", "b"}, b: []any{"a", "b"}, wantEqual: true},
		{name: "nested map number vs string", a: map[string]any{"id": 5}, b: map[string]any{"id": "5"}, wantEqual: false},
		{name: "nested slice swapped element types", a: []any{1, "2"}, b: []any{"1", 2}, wantEqual: false},
		{name: "nested large integers", a: map[string]any{"ts": int64(1 << 53)}, b: map[string]any{"ts": bigInt}, wantEqual: false},
		{name: "slice length differs", a: []any{1}, b: []any{1, 2}, wantEqual: false},
	}
}

// TestCompareProps_ValueSemantics 快照本地对比的判等口径：同一个数的整数与小数写法视为相等；
// 2^53 以上仅末位不同的整数、数值与其文本形式、仅文本相同的嵌套容器必须判为不同，且新旧值保持原值。
func TestCompareProps_ValueSemantics(t *testing.T) {
	for _, tc := range propValueCases() {
		t.Run(tc.name, func(t *testing.T) {
			added, removed, modified := compareProps(map[string]any{"v": tc.a}, map[string]any{"v": tc.b})
			if len(added) != 0 || len(removed) != 0 {
				t.Fatalf("added = %v, removed = %v, want both empty", added, removed)
			}
			fc, changed := modified["v"]
			if changed == tc.wantEqual {
				t.Fatalf("modified[v] present = %v, want %v (a = %#v, b = %#v)", changed, !tc.wantEqual, tc.a, tc.b)
			}
			if changed && (!reflect.DeepEqual(fc.OldValue, tc.a) || !reflect.DeepEqual(fc.NewValue, tc.b)) {
				t.Errorf("FieldChange = %#v, want {%#v, %#v}", fc, tc.a, tc.b)
			}
		})
	}
}

// TestCompareProps_MatchesDriverDiffDBs 同一对属性值交给 compareProps 与图驱动 DiffDBs 必须得出相同结论，
// 否则 LocalDiff 与 Diff 会对相同数据给出不同的结果（TC-D08）。
func TestCompareProps_MatchesDriverDiffDBs(t *testing.T) {
	ctx := t.Context()
	cases := propValueCases()
	g := newInMemoryGraph(t, ctx, 2*len(cases))

	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dbA, dbB := fmt.Sprintf("snap-a-%d", i), fmt.Sprintf("snap-b-%d", i)
			for db, value := range map[string]any{dbA: tc.a, dbB: tc.b} {
				nodes := []assembler.Node{{
					Labels: []string{"Resource", "Device"},
					URI:    "device:001",
					Props:  map[string]any{"v": value},
				}}
				if err := g.BulkCreate(ctx, db, nodes, nil); err != nil {
					t.Fatalf("BulkCreate(%q) error = %v", db, err)
				}
			}

			_, _, local := compareProps(map[string]any{"v": tc.a}, map[string]any{"v": tc.b})
			_, localChanged := local["v"]

			gd, err := g.DiffDBs(ctx, dbA, dbB)
			if err != nil {
				t.Fatalf("DiffDBs() error = %v", err)
			}
			if len(gd.AddedNodes) != 0 || len(gd.RemovedNodes) != 0 || len(gd.ChangedNodes) > 1 {
				t.Fatalf("DiffDBs() = %+v, want at most one changed node and no added/removed", gd)
			}
			var driverChanged bool
			if len(gd.ChangedNodes) == 1 {
				cn := gd.ChangedNodes[0]
				if cn.URI != "device:001" || len(cn.AddedFields) != 0 || len(cn.RemovedFields) != 0 {
					t.Fatalf("DiffDBs() changed node = %+v, want only modified fields on device:001", cn)
				}
				_, driverChanged = cn.ModifiedFields["v"]
			}

			if localChanged != driverChanged {
				t.Fatalf("compareProps changed = %v, DiffDBs changed = %v (a = %#v, b = %#v)",
					localChanged, driverChanged, tc.a, tc.b)
			}
		})
	}
}

// TestDiff_LocalAndDriverAgreeOnExactValueChanges 同一对 YAML 归档分别走 LocalDiff 与 Diff（图驱动 DiffDBs），
// 2^53 以上仅末位不同的整数、数值与其文本形式、嵌套容器里的同类变化必须被两边同时报出，且新旧值保持精确。
func TestDiff_LocalAndDriverAgreeOnExactValueChanges(t *testing.T) {
	snapDir := t.TempDir()
	writeTestSnapshot(t, snapDir, "snap-a",
		[]yamlNodeItem{
			{Labels: []string{"Resource", "Device"}, URI: "device:bigint", Props: map[string]any{"sn": int(1 << 53)}},
			{Labels: []string{"Resource", "Device"}, URI: "device:uint64", Props: map[string]any{"sn": uint64(1 << 63)}},
			{Labels: []string{"Resource", "Device"}, URI: "device:numstr", Props: map[string]any{"mtu": 1500}},
			{Labels: []string{"Resource", "Device"}, URI: "device:boolstr", Props: map[string]any{"admin": true}},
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
	local, err := NewSnapshotManager(&mockGraphDB{}, NewGraphLock(), snapDir, 5).LocalDiff("snap-a", "snap-b")
	if err != nil {
		t.Fatalf("LocalDiff() error = %v", err)
	}
	fromDriver, err := NewSnapshotManager(g, NewGraphLock(), snapDir, 5).Diff(ctx, "snap-a", "snap-b")
	if err != nil {
		t.Fatalf("Diff() error = %v", err)
	}

	for name, diff := range map[string]*SnapshotDiff{"LocalDiff": local, "Diff": fromDriver} {
		t.Run(name, func(t *testing.T) {
			assertChangedNodes(t, diff, map[string][]string{
				"device:bigint":  {"sn"},
				"device:uint64":  {"sn"},
				"device:numstr":  {"mtu"},
				"device:boolstr": {"admin"},
				"device:nested":  {"meta"},
			})
			assertNodeFieldChange(t, diff, "device:bigint", "sn", int(1<<53), int(1<<53)+1)
			assertNodeFieldChange(t, diff, "device:uint64", "sn", uint64(1<<63), uint64(1<<63)+1)
			assertNodeFieldChange(t, diff, "device:numstr", "mtu", 1500, "1500")
			assertNodeFieldChange(t, diff, "device:boolstr", "admin", true, "true")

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
		})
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
