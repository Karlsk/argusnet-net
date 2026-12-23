package snapshot

import (
	"context"
	"fmt"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/observability"
)

// SnapshotDiff 快照对比结果。
// 由 SnapshotManager.Diff 产出，用于两个快照之间的差异分析。
type SnapshotDiff struct {
	AddedNodes   []assembler.Node     `json:"added_nodes_detail,omitempty"`   // 新增节点
	RemovedNodes []assembler.Node     `json:"removed_nodes_detail,omitempty"` // 删除节点
	AddedRels    []assembler.Relation `json:"added_rels_detail,omitempty"`    // 新增关系
	RemovedRels  []assembler.Relation `json:"removed_rels_detail,omitempty"`  // 删除关系
	ChangedNodes []NodeChange         `json:"changed_nodes_detail,omitempty"` // 属性变更节点
	ChangedRels  []RelChange          `json:"changed_rels_detail,omitempty"`  // 属性变更关系
}

// NodeChange 节点属性级变更。
type NodeChange struct {
	URI            string                 `json:"uri"`                       // 节点 URI
	Label          string                 `json:"label"`                     // 节点标签（MostSpecificLabel）
	AddedFields    map[string]any         `json:"added_fields,omitempty"`    // 新增的属性 (b 有 a 无)
	RemovedFields  map[string]any         `json:"removed_fields,omitempty"`  // 删除的属性 (a 有 b 无)
	ModifiedFields map[string]FieldChange `json:"modified_fields,omitempty"` // 修改的属性 (a 和 b 都有但值不同)
}

// FieldChange 单个字段的变更详情。
type FieldChange struct {
	OldValue any `json:"old_value"` // 旧值 (快照 a)
	NewValue any `json:"new_value"` // 新值 (快照 b)
}

// RelChange 关系属性级变更。
type RelChange struct {
	Type           string                 `json:"type"`                      // 关系类型
	From           string                 `json:"from"`                      // 源节点 URI
	To             string                 `json:"to"`                        // 目标节点 URI
	AddedFields    map[string]any         `json:"added_fields,omitempty"`    // 新增的属性
	RemovedFields  map[string]any         `json:"removed_fields,omitempty"`  // 删除的属性
	ModifiedFields map[string]FieldChange `json:"modified_fields,omitempty"` // 修改的属性
}

// Diff 通过强类型 GraphDB.DiffDBs 对比两个快照，返回 b 相对于 a 的节点与关系属性级差异。
// 比较期间两端都受图锁保护，见 diffGraphs。
// 任一名称为 default 时表示在线图；其余名称非法时返回 ErrInvalidSnapshotName。
func (sm *SnapshotManager) Diff(ctx context.Context, a, b string) (diff *SnapshotDiff, err error) {
	// default 表示在线图（前端"实时"选项），其余名称必须通过快照名校验
	if err := validateGraphName(a); err != nil {
		return nil, fmt.Errorf("diff a: %w", err)
	}
	if err := validateGraphName(b); err != nil {
		return nil, fmt.Errorf("diff b: %w", err)
	}

	// V2-15: Prometheus 指标上报
	defer func() {
		if err != nil {
			observability.SnapshotOperationsTotal.WithLabelValues("diff", "error").Inc()
		} else {
			observability.SnapshotOperationsTotal.WithLabelValues("diff", "success").Inc()
		}
	}()

	gDiff, diffErr := sm.diffGraphs(ctx, a, b)
	if diffErr != nil {
		return nil, fmt.Errorf("diff dbs %q -> %q: %w", a, b, diffErr)
	}

	return mapGraphDiff(gDiff), nil
}

// mapGraphDiff 将强类型 graph.GraphDiff 1:1 映射为对外兼容的 SnapshotDiff。
func mapGraphDiff(gd *graph.GraphDiff) *SnapshotDiff {
	diff := &SnapshotDiff{}
	if gd == nil {
		return diff
	}

	diff.AddedNodes = gd.AddedNodes
	diff.RemovedNodes = gd.RemovedNodes
	diff.AddedRels = gd.AddedRels
	diff.RemovedRels = gd.RemovedRels

	if len(gd.ChangedNodes) > 0 {
		diff.ChangedNodes = make([]NodeChange, 0, len(gd.ChangedNodes))
		for _, cn := range gd.ChangedNodes {
			var mod map[string]FieldChange
			if len(cn.ModifiedFields) > 0 {
				mod = make(map[string]FieldChange, len(cn.ModifiedFields))
				for k, fd := range cn.ModifiedFields {
					mod[k] = FieldChange{OldValue: fd.Old, NewValue: fd.New}
				}
			}
			diff.ChangedNodes = append(diff.ChangedNodes, NodeChange{
				URI:            cn.URI,
				Label:          cn.Label,
				AddedFields:    cn.AddedFields,
				RemovedFields:  cn.RemovedFields,
				ModifiedFields: mod,
			})
		}
	}

	if len(gd.ChangedRels) > 0 {
		diff.ChangedRels = make([]RelChange, 0, len(gd.ChangedRels))
		for _, cr := range gd.ChangedRels {
			var mod map[string]FieldChange
			if len(cr.ModifiedFields) > 0 {
				mod = make(map[string]FieldChange, len(cr.ModifiedFields))
				for k, fd := range cr.ModifiedFields {
					mod[k] = FieldChange{OldValue: fd.Old, NewValue: fd.New}
				}
			}
			diff.ChangedRels = append(diff.ChangedRels, RelChange{
				Type:           cr.Type,
				From:           cr.From,
				To:             cr.To,
				AddedFields:    cr.AddedFields,
				RemovedFields:  cr.RemovedFields,
				ModifiedFields: mod,
			})
		}
	}

	return diff
}
