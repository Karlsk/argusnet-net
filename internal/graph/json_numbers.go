package graph

import (
	"encoding/json"
	"fmt"
)

// DecodeJSONNumbers 把 json.Decoder(UseNumber) 产出的 json.Number 还原为具体数值，递归处理 map 与切片：
// int64 范围内的整数字面量还原为 int64，其余还原为 float64，超出 float64 范围的字面量报错。
// encoding/json 默认把所有数值解码为 float64，会让超过 2^53 的整数（64 位 ID、纳秒时间戳）失真。
// 入参应是刚解码、尚未共享的容器：map 与切片会被就地修改。
// 图驱动从 PG 重载属性与快照归档解压共用这一规则，其他需要对图属性做 JSON 解码的路径也应复用它。
func DecodeJSONNumbers(value any) (any, error) {
	switch v := value.(type) {
	case json.Number:
		if i, err := v.Int64(); err == nil {
			return i, nil
		}
		f, err := v.Float64()
		if err != nil {
			return nil, fmt.Errorf("number %s: %w", v, err)
		}
		return f, nil
	case map[string]any:
		for k, item := range v {
			decoded, err := DecodeJSONNumbers(item)
			if err != nil {
				return nil, fmt.Errorf("field %q: %w", k, err)
			}
			v[k] = decoded
		}
	case []any:
		for i, item := range v {
			decoded, err := DecodeJSONNumbers(item)
			if err != nil {
				return nil, fmt.Errorf("index %d: %w", i, err)
			}
			v[i] = decoded
		}
	}
	return value, nil
}
