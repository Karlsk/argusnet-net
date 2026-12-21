// Package graph 封装图数据库驱动层。
// json_numbers_test.go 固定跨包复用的数值还原规则 DecodeJSONNumbers：图驱动从 PG 重载与快照归档解压共用，
// 两边的整数口径不能漂移。
package graph

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestDecodeJSONNumbers 固定数值还原规则：int64 范围内的整数字面量为 int64，小数与超出 int64 的数为 float64；
// 嵌套的 map 与切片就地还原，不含数值的值原样返回，超出 float64 范围的字面量报错并指出位置。
func TestDecodeJSONNumbers(t *testing.T) {
	t.Run("integer literals become int64", func(t *testing.T) {
		for literal, want := range map[string]int64{
			"0": 0, "-7": -7, "9007199254740993": 9007199254740993,
			"9223372036854775807": math.MaxInt64, "-9223372036854775808": math.MinInt64,
		} {
			got, err := DecodeJSONNumbers(json.Number(literal))
			require.NoError(t, err, literal)
			require.Equal(t, want, got, literal)
		}
	})

	t.Run("other literals become float64", func(t *testing.T) {
		for literal, want := range map[string]float64{
			"1.5": 1.5, "2.0": 2, "1e3": 1000, "1e21": 1e21,
			// 超出 int64 的整数按浮点处理，与 unmarshalProps 的既有口径一致
			"9223372036854775808": 9223372036854775808,
		} {
			got, err := DecodeJSONNumbers(json.Number(literal))
			require.NoError(t, err, literal)
			require.Equal(t, want, got, literal)
		}
	})

	t.Run("nested containers are restored in place", func(t *testing.T) {
		props := map[string]any{
			"id":   json.Number("9007199254740993"),
			"list": []any{json.Number("1"), json.Number("1.5"), json.Number("-2")},
		}
		got, err := DecodeJSONNumbers(props)
		require.NoError(t, err)
		require.Equal(t, map[string]any{"id": int64(9007199254740993), "list": []any{int64(1), 1.5, int64(-2)}}, got)
	})

	t.Run("values without numbers pass through", func(t *testing.T) {
		for _, v := range []any{nil, "x", true, int64(1), 1.5, []string{"a"}, map[string]string{"k": "v"}} {
			got, err := DecodeJSONNumbers(v)
			require.NoError(t, err)
			require.Equal(t, v, got)
		}
	})

	t.Run("literal beyond float64 is rejected with its location", func(t *testing.T) {
		_, err := DecodeJSONNumbers(map[string]any{"ratio": []any{json.Number("1e400")}})
		require.Error(t, err)
		require.Contains(t, err.Error(), `field "ratio"`)
		require.Contains(t, err.Error(), "index 0")
		require.Contains(t, err.Error(), "1e400")
	})
}
