// Package graph 封装图数据库驱动层。
// diff.go 提供属性深拷贝、数值归一化与双驱动共用的 O(N) 属性级图 Diff 能力。
package graph

import (
	"reflect"
	"slices"
	"sort"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

func cloneNode(n assembler.Node) assembler.Node {
	return assembler.Node{
		Labels: slices.Clone(n.Labels),
		URI:    n.URI,
		Props:  cloneProps(n.Props),
	}
}

func cloneRelation(r assembler.Relation) assembler.Relation {
	return assembler.Relation{
		Type:      r.Type,
		From:      r.From,
		To:        r.To,
		FromLabel: r.FromLabel,
		ToLabel:   r.ToLabel,
		Props:     cloneOptionalProps(r.Props),
	}
}

func diffMemDBs(a, b *memDB) *GraphDiff {
	diff := &GraphDiff{}

	var aNodes map[string]*assembler.Node
	var bNodes map[string]*assembler.Node
	var aRels map[relKey]*assembler.Relation
	var bRels map[relKey]*assembler.Relation
	if a != nil {
		aNodes = a.nodes
		aRels = a.rels
	}
	if b != nil {
		bNodes = b.nodes
		bRels = b.rels
	}

	// 新增节点（b 有 a 无）
	for uri, nb := range bNodes {
		if _, ok := aNodes[uri]; !ok {
			diff.AddedNodes = append(diff.AddedNodes, cloneNode(*nb))
		}
	}
	// 删除节点与变更节点
	for uri, na := range aNodes {
		nb, ok := bNodes[uri]
		if !ok {
			diff.RemovedNodes = append(diff.RemovedNodes, cloneNode(*na))
			continue
		}
		added, removed, modified := compareProps(na.Props, nb.Props)
		if len(added) > 0 || len(removed) > 0 || len(modified) > 0 {
			diff.ChangedNodes = append(diff.ChangedNodes, NodeDiff{
				URI:            uri,
				Label:          nb.MostSpecificLabel(),
				AddedFields:    added,
				RemovedFields:  removed,
				ModifiedFields: modified,
			})
		}
	}

	// 新增关系（b 有 a 无）
	for k, rb := range bRels {
		if _, ok := aRels[k]; !ok {
			diff.AddedRels = append(diff.AddedRels, cloneRelation(*rb))
		}
	}
	// 删除关系与变更关系
	for k, ra := range aRels {
		rb, ok := bRels[k]
		if !ok {
			diff.RemovedRels = append(diff.RemovedRels, cloneRelation(*ra))
			continue
		}
		added, removed, modified := compareProps(ra.Props, rb.Props)
		if len(added) > 0 || len(removed) > 0 || len(modified) > 0 {
			diff.ChangedRels = append(diff.ChangedRels, RelDiff{
				Type:           k.Type,
				From:           k.From,
				To:             k.To,
				AddedFields:    added,
				RemovedFields:  removed,
				ModifiedFields: modified,
			})
		}
	}

	sort.Slice(diff.AddedNodes, func(i, j int) bool { return diff.AddedNodes[i].URI < diff.AddedNodes[j].URI })
	sort.Slice(diff.RemovedNodes, func(i, j int) bool { return diff.RemovedNodes[i].URI < diff.RemovedNodes[j].URI })
	sort.Slice(diff.ChangedNodes, func(i, j int) bool { return diff.ChangedNodes[i].URI < diff.ChangedNodes[j].URI })
	sort.Slice(diff.AddedRels, func(i, j int) bool { return compareRelOrder(diff.AddedRels[i], diff.AddedRels[j]) })
	sort.Slice(diff.RemovedRels, func(i, j int) bool { return compareRelOrder(diff.RemovedRels[i], diff.RemovedRels[j]) })
	sort.Slice(diff.ChangedRels, func(i, j int) bool {
		ri, rj := diff.ChangedRels[i], diff.ChangedRels[j]
		if ri.Type != rj.Type {
			return ri.Type < rj.Type
		}
		if ri.From != rj.From {
			return ri.From < rj.From
		}
		return ri.To < rj.To
	})

	return diff
}

// diffGraphModels 供 Neo4jClient.DiffDBs 复用，保证双驱动 DiffDBs 行为 100% 等价。
func diffGraphModels(a, b *assembler.GraphModel) *GraphDiff {
	ma := newMemDB()
	if a != nil {
		for _, n := range a.Nodes {
			ma.putNode(n)
		}
		for _, r := range a.Relations {
			ma.putRelation(r)
		}
	}
	mb := newMemDB()
	if b != nil {
		for _, n := range b.Nodes {
			mb.putNode(n)
		}
		for _, r := range b.Relations {
			mb.putRelation(r)
		}
	}
	return diffMemDBs(ma, mb)
}

func compareProps(a, b map[string]any) (added, removed map[string]any, modified map[string]FieldDiff) {
	matched := 0
	for k, aVal := range a {
		if k == "_db" {
			continue
		}
		bVal, ok := b[k]
		if !ok {
			if removed == nil {
				removed = make(map[string]any)
			}
			removed[k] = clonePropValue(aVal)
			continue
		}
		matched++
		if !valuesEqual(aVal, bVal) {
			if modified == nil {
				modified = make(map[string]FieldDiff)
			}
			modified[k] = FieldDiff{Old: clonePropValue(aVal), New: clonePropValue(bVal)}
		}
	}
	// 所有 b 的键均已在 a 中匹配，无需二次遍历 b
	if matched == len(b) {
		return added, removed, modified
	}
	for k, v := range b {
		if k == "_db" {
			continue
		}
		if _, ok := a[k]; !ok {
			if added == nil {
				added = make(map[string]any)
			}
			added[k] = clonePropValue(v)
		}
	}
	return added, removed, modified
}

// valuesEqual 归一化对比任意属性值（整数按精确值、其余数值按 float64，切片与嵌套 map 递归对比，防 PG JSONB 重载触发假 Diff）。
func valuesEqual(a, b any) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	if as, aok := a.(string); aok {
		bs, bok := b.(string)
		return bok && as == bs
	}
	if ab, aok := a.(bool); aok {
		bb, bok := b.(bool)
		return bok && ab == bb
	}
	if isInteger(a) && isInteger(b) {
		return integersEqual(a, b)
	}
	if af, aok := toFloat64(a); aok {
		if bf, bok := toFloat64(b); bok {
			return af == bf
		}
		return false
	}
	if am, aok := a.(map[string]any); aok {
		if bm, bok := b.(map[string]any); bok {
			if len(am) != len(bm) {
				return false
			}
			for k, av := range am {
				bv, exists := bm[k]
				if !exists || !valuesEqual(av, bv) {
					return false
				}
			}
			return true
		}
	}

	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	switch {
	case va.Kind() == reflect.Slice && vb.Kind() == reflect.Slice:
		if va.Len() != vb.Len() {
			return false
		}
		for i := 0; i < va.Len(); i++ {
			if !valuesEqual(va.Index(i).Interface(), vb.Index(i).Interface()) {
				return false
			}
		}
		return true
	case va.Kind() == reflect.Map && vb.Kind() == reflect.Map &&
		va.Type().Key().Kind() == reflect.String && vb.Type().Key().Kind() == reflect.String:
		if va.Len() != vb.Len() {
			return false
		}
		iter := va.MapRange()
		for iter.Next() {
			key := iter.Key().String()
			bVal := vb.MapIndex(reflect.ValueOf(key).Convert(vb.Type().Key()))
			if !bVal.IsValid() || !valuesEqual(iter.Value().Interface(), bVal.Interface()) {
				return false
			}
		}
		return true
	}

	return reflect.DeepEqual(a, b)
}

// PropValuesEqual 按与 DiffDBs 相同的口径比较两个属性值：nil、字符串、布尔严格按类型比较，
// 整数比较精确值，其余数值按 float64，切片与 map 递归比较。
// 需要对属性值判等的调用方（如快照归档的本地差异 LocalDiff）应复用它，避免与图驱动的口径漂移。
func PropValuesEqual(a, b any) bool {
	return valuesEqual(a, b)
}

// isInteger 判断数值是否为整数类型。整数之间必须按精确值比较：
// 转成 float64 再比，会把 2^53 以上仅末位不同的整数判为相等。
func isInteger(v any) bool {
	switch reflect.ValueOf(v).Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return true
	}
	return false
}

// integersEqual 按精确值比较两个整数；有符号与无符号混比时，负数只与负数相等。
func integersEqual(a, b any) bool {
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	aSigned, bSigned := va.Kind() <= reflect.Int64, vb.Kind() <= reflect.Int64
	switch {
	case aSigned && bSigned:
		return va.Int() == vb.Int()
	case !aSigned && !bSigned:
		return va.Uint() == vb.Uint()
	case aSigned:
		return va.Int() >= 0 && uint64(va.Int()) == vb.Uint()
	default:
		return vb.Int() >= 0 && uint64(vb.Int()) == va.Uint()
	}
}

func toFloat64(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int8:
		return float64(n), true
	case int16:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint:
		return float64(n), true
	case uint8:
		return float64(n), true
	case uint16:
		return float64(n), true
	case uint32:
		return float64(n), true
	case uint64:
		return float64(n), true
	case float32:
		return float64(n), true
	case float64:
		return n, true
	default:
		return 0, false
	}
}

func compareRelOrder(a, b assembler.Relation) bool {
	if a.Type != b.Type {
		return a.Type < b.Type
	}
	if a.From != b.From {
		return a.From < b.From
	}
	return a.To < b.To
}
