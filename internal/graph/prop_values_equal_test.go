package graph

import (
	"fmt"
	"math"
	"reflect"
	"testing"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

// propValueCase 是一对属性值及其判等预期：wantEqual 为 true 时不能被报成 modified。
type propValueCase struct {
	name      string
	a, b      any
	wantEqual bool
}

// propValueCases 覆盖属性值判等的全部口径，PropValuesEqual 与 DiffDBs 必须给出相同结论。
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
		// 同类型但值不同必须判为不同：布尔翻转是网络孪生里最常见的状态变化
		{name: "different strings", a: "up", b: "down", wantEqual: false},
		{name: "different bools", a: true, b: false, wantEqual: false},
		// 嵌套容器递归使用同一口径
		{name: "nested map int vs float64", a: map[string]any{"a": 1, "b": 2}, b: map[string]any{"b": 2.0, "a": 1.0}, wantEqual: true},
		{name: "nested slice int vs float64", a: []any{1, 2}, b: []any{float64(1), float64(2)}, wantEqual: true},
		{name: "typed vs untyped slice", a: []string{"a", "b"}, b: []any{"a", "b"}, wantEqual: true},
		{name: "nested map number vs string", a: map[string]any{"id": 5}, b: map[string]any{"id": "5"}, wantEqual: false},
		{name: "nested map extra key", a: map[string]any{"id": 5}, b: map[string]any{"id": 5, "note": "new"}, wantEqual: false},
		{name: "nested map different keys", a: map[string]any{"id": 5}, b: map[string]any{"sn": 5}, wantEqual: false},
		{name: "nested slice swapped element types", a: []any{1, "2"}, b: []any{"1", 2}, wantEqual: false},
		{name: "nested large integers", a: map[string]any{"ts": int64(1 << 53)}, b: map[string]any{"ts": bigInt}, wantEqual: false},
		{name: "slice length differs", a: []any{1}, b: []any{1, 2}, wantEqual: false},
	}
}

// PropValuesEqual 是属性值判等对外的唯一口径；这里固定它的契约，防止导出包装与 DiffDBs 的内部实现脱节。
// 同一个数的整数与小数写法视为相等；2^53 以上仅末位不同的整数、数值与其文本形式、同类型但值不同的
// 字符串与布尔、键集合不同或仅文本相同的嵌套容器必须判为不同，且结论与参数顺序无关。
func TestPropValuesEqual(t *testing.T) {
	for _, tc := range propValueCases() {
		t.Run(tc.name, func(t *testing.T) {
			if got := PropValuesEqual(tc.a, tc.b); got != tc.wantEqual {
				t.Errorf("PropValuesEqual(%#v, %#v) = %v, want %v", tc.a, tc.b, got, tc.wantEqual)
			}
			if got := PropValuesEqual(tc.b, tc.a); got != tc.wantEqual {
				t.Errorf("PropValuesEqual(%#v, %#v) = %v, want %v (对称)", tc.b, tc.a, got, tc.wantEqual)
			}
		})
	}
}

// TestPGMemoryGraph_DiffDBsValueSemantics 同一对属性值交给 DiffDBs：判等口径认定相等的不能被报成变更，
// 认定不同的必须报成 modified，且新旧值保持原值。
func TestPGMemoryGraph_DiffDBsValueSemantics(t *testing.T) {
	ctx := t.Context()
	cases := propValueCases()
	g, err := NewPGMemoryGraph(ctx, nil, 2*len(cases))
	if err != nil {
		t.Fatalf("NewPGMemoryGraph() error = %v", err)
	}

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

			gd, err := g.DiffDBs(ctx, dbA, dbB)
			if err != nil {
				t.Fatalf("DiffDBs() error = %v", err)
			}
			if len(gd.AddedNodes) != 0 || len(gd.RemovedNodes) != 0 ||
				len(gd.AddedRels) != 0 || len(gd.RemovedRels) != 0 || len(gd.ChangedRels) != 0 {
				t.Fatalf("DiffDBs() = %+v, want no added/removed nodes or relation changes (a = %#v, b = %#v)",
					gd, tc.a, tc.b)
			}
			if tc.wantEqual {
				if len(gd.ChangedNodes) != 0 {
					t.Fatalf("DiffDBs() changed nodes = %+v, want none (a = %#v, b = %#v)", gd.ChangedNodes, tc.a, tc.b)
				}
				return
			}
			if len(gd.ChangedNodes) != 1 {
				t.Fatalf("DiffDBs() changed nodes = %+v, want exactly device:001 (a = %#v, b = %#v)",
					gd.ChangedNodes, tc.a, tc.b)
			}
			cn := gd.ChangedNodes[0]
			if cn.URI != "device:001" || len(cn.AddedFields) != 0 || len(cn.RemovedFields) != 0 || len(cn.ModifiedFields) != 1 {
				t.Fatalf("DiffDBs() changed node = %+v, want only a modified v on device:001", cn)
			}
			fd := cn.ModifiedFields["v"]
			if !reflect.DeepEqual(fd.Old, tc.a) || !reflect.DeepEqual(fd.New, tc.b) {
				t.Errorf("v change = {%#v, %#v}, want {%#v, %#v}", fd.Old, fd.New, tc.a, tc.b)
			}
		})
	}
}
