package graph

import "testing"

// PropValuesEqual 是属性值判等对外的唯一口径，供快照本地对比等调用方复用；
// 这里固定它的契约，防止导出包装与 DiffDBs 的内部实现脱节。
func TestPropValuesEqual(t *testing.T) {
	for _, tc := range []struct {
		name      string
		a, b      any
		wantEqual bool
	}{
		{name: "nil vs nil", a: nil, b: nil, wantEqual: true},
		{name: "nil vs empty string", a: nil, b: "", wantEqual: false},
		{name: "int vs float64 same value", a: int(42), b: float64(42), wantEqual: true},
		{name: "int64 vs uint64 same value", a: bigInt, b: uint64(bigInt), wantEqual: true},
		{name: "int64 neighbors above 2^53", a: int64(1 << 53), b: bigInt, wantEqual: false},
		{name: "int vs numeric string", a: 5, b: "5", wantEqual: false},
		{name: "bool vs bool string", a: true, b: "true", wantEqual: false},
		{name: "nested map number vs string", a: map[string]any{"id": 5}, b: map[string]any{"id": "5"}, wantEqual: false},
		{name: "nested slice int vs float64", a: []any{1, 2}, b: []any{float64(1), float64(2)}, wantEqual: true},
	} {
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
