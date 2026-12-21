package graph

import (
	"strings"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

// groupNodesByLabels 按 MostSpecificLabel 分组节点。
// 用于 BulkCreate/Upsert 将相同最具体 Label 的节点合并到同一条 UNWIND Cypher 中。
func groupNodesByLabels(nodes []assembler.Node) map[string][]assembler.Node {
	groups := make(map[string][]assembler.Node)
	for _, n := range nodes {
		groups[n.MostSpecificLabel()] = append(groups[n.MostSpecificLabel()], n)
	}
	return groups
}

// joinLabels 将标签列表拼接为 Cypher 多标签格式。
// 例如 ["Resource", "Device"] -> ":Resource:Device"
func joinLabels(labels []string) string {
	if len(labels) == 0 {
		return ""
	}
	return ":" + strings.Join(labels, ":")
}

// relGroupKey 定义关系分组复合键 (RelType, FromLabel, ToLabel)。
// 用于将相同类型和端点标签的关系聚合到一条 UNWIND Cypher 中，
// 使得 Cypher 能够显式携带 Label（如 a:Device, b:Interface），精准命中 (_db, uri) 复合索引。
type relGroupKey struct {
	RelType   string
	FromLabel string
	ToLabel   string
}

// groupRelsByLabels 按 (RelType, FromLabel, ToLabel) 分组关系。
// 若 r.FromLabel 或 r.ToLabel 为空，尝试从 uriToLabel 查找补充。
func groupRelsByLabels(rels []assembler.Relation, uriToLabel map[string]string) map[relGroupKey][]assembler.Relation {
	groups := make(map[relGroupKey][]assembler.Relation)
	for _, r := range rels {
		fromLabel := r.FromLabel
		if fromLabel == "" && uriToLabel != nil {
			fromLabel = uriToLabel[r.From]
		}
		toLabel := r.ToLabel
		if toLabel == "" && uriToLabel != nil {
			toLabel = uriToLabel[r.To]
		}
		key := relGroupKey{
			RelType:   r.Type,
			FromLabel: fromLabel,
			ToLabel:   toLabel,
		}
		groups[key] = append(groups[key], r)
	}
	return groups
}

// groupRelsByType 按关系类型分组。
// 用于保持向后兼容。
func groupRelsByType(rels []assembler.Relation) map[string][]assembler.Relation {
	groups := make(map[string][]assembler.Relation)
	for _, r := range rels {
		groups[r.Type] = append(groups[r.Type], r)
	}
	return groups
}

func extractLabelsSlice(val any) []string {
	switch v := val.(type) {
	case []string:
		out := make([]string, len(v))
		copy(out, v)
		return out
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func extractNodeProps(val any) map[string]any {
	m, _ := val.(map[string]any)
	return cloneProps(m)
}
