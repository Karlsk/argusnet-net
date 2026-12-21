// Package graph 封装图数据库驱动层。
// pg_memory_precision_test.go 验证属性的数值保真：从 PG 重载的整数必须精确，
// 快照对比必须区分 float64 无法表示的不同整数。
package graph

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"
	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

// bigInt 是 2^53+1，即 float64 无法精确表示的最小正整数。
const bigInt = int64(1<<53 + 1)

// 从 PG 重载属性时整数字面量必须保持精确：默认的 float64 解码会让 2^53 以上的整数
// （64 位 ID、纳秒时间戳）失真，小数与超出 int64 的数仍按浮点处理。
func TestUnmarshalPropsKeepsIntegerPrecision(t *testing.T) {
	props, err := unmarshalProps([]byte(`{
		"big": 9007199254740993,
		"neg": -9007199254740993,
		"nano": 1797652533680298123,
		"small": 42,
		"float": 1.5,
		"whole_float": 42.0,
		"exp": 1e3,
		"huge": 123456789012345678901234567890,
		"nested": {"n": 9007199254740993, "list": [9007199254740993, 1.5]},
		"owner": null,
		"_db": "default"
	}`))
	require.NoError(t, err)
	require.Equal(t, map[string]any{
		"big":         int64(9007199254740993),
		"neg":         int64(-9007199254740993),
		"nano":        int64(1797652533680298123),
		"small":       int64(42),
		"float":       1.5,
		"whole_float": float64(42),
		"exp":         float64(1000),
		"huge":        float64(123456789012345678901234567890),
		"nested": map[string]any{
			"n":    int64(9007199254740993),
			"list": []any{int64(9007199254740993), 1.5},
		},
		"owner": nil,
	}, props)
}

// 无法表示为 float64 的数值必须让重载明确失败，而不是把 +Inf 放进内存图。
func TestUnmarshalPropsRejectsUnrepresentableNumber(t *testing.T) {
	_, err := unmarshalProps([]byte(`{"ratio": 1e400}`))
	require.Error(t, err)
}

// 逻辑库被 LRU 淘汰后重新加载，节点与关系上超过 2^53 的整数属性必须与写入时完全一致。
func TestPGMemoryGraph_ReloadKeepsLargeIntegersExact(t *testing.T) {
	ctx := t.Context()
	pgMem := newStoredGraph(ctx, t, newMemStore(), 1)

	require.NoError(t, pgMem.Upsert(ctx, "snap-big",
		[]assembler.Node{
			{
				Labels: []string{"Resource", "Device"},
				URI:    "device:big",
				Props:  map[string]any{"id": bigInt, "meta": map[string]any{"ts": bigInt + 1}},
			},
			{Labels: []string{"Resource", "Device"}, URI: "device:peer"},
		},
		[]assembler.Relation{{
			Type:  "LINK",
			From:  "device:big",
			To:    "device:peer",
			Props: map[string]any{"sn": bigInt + 2},
		}},
	))

	// 写入另一个快照，把 snap-big 淘汰出内存
	require.NoError(t, pgMem.Upsert(ctx, "snap-other", chainNodes("other", 3), nil))
	require.Equal(t, []string{"snap-other"}, residentDBs(pgMem))

	node, err := pgMem.GetNodeByURI(ctx, "snap-big", "device:big")
	require.NoError(t, err)
	require.Equal(t, map[string]any{"id": bigInt, "meta": map[string]any{"ts": bigInt + 1}}, node.Props)

	edges, err := pgMem.GetNeighbors(ctx, "snap-big", "device:big", nil, DirectionOut)
	require.NoError(t, err)
	require.Len(t, edges, 1)
	require.Equal(t, map[string]any{"sn": bigInt + 2}, edges[0].RelProps)
}

// 快照对比不能把 2^53 以上仅末位不同的整数判为相同；同一个数的整数与小数写法仍然视为相等。
func TestCompareProps_DistinguishesLargeIntegers(t *testing.T) {
	for _, pair := range [][2]any{
		{int64(1 << 53), bigInt},
		{uint64(1 << 53), bigInt},
		{bigInt, uint64(1<<53 + 2)},
	} {
		_, _, modified := compareProps(map[string]any{"id": pair[0]}, map[string]any{"id": pair[1]})
		require.Contains(t, modified, "id", "%v (%T) vs %v (%T)", pair[0], pair[0], pair[1], pair[1])
	}

	for _, pair := range [][2]any{
		{int64(1 << 53), float64(1 << 53)},
		{bigInt, int(bigInt)},
		{int32(22), int64(22)},
		{uint64(1000), 1000.0},
		{uint64(math.MaxUint64), uint64(math.MaxUint64)},
	} {
		require.True(t, valuesEqual(pair[0], pair[1]), "%v (%T) vs %v (%T)", pair[0], pair[0], pair[1], pair[1])
	}
	require.False(t, valuesEqual(int64(-1), uint64(math.MaxUint64)))
}
