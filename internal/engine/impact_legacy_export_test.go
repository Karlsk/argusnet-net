//go:build legacycapture

package engine

import (
	"slices"
	"strings"
	"testing"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

// TestLegacyExport_Scenarios 把 legacyScenarios 的场景写成 testdata/legacy/scenarios/*.json。
// 一次性导出，不进常规测试。场景定义改动后运行
//
//	go test -tags legacycapture -run TestLegacyExport_Scenarios ./internal/engine/
//
// 再按 testdata/legacy/README.md 重新采集 golden。导出文件提交进仓库，
// 常规测试 TestLegacyScenarios_ExportedFilesMatch 校验它与内存定义一致。
func TestLegacyExport_Scenarios(t *testing.T) {
	for _, sc := range legacyScenarios(t) {
		if err := sc.validate(); err != nil {
			t.Fatalf("legacy scenario %s is invalid: %v", sc.Name, err)
		}
		if err := writeLegacyJSON(legacyScenarioPath(sc.Name), legacyExportable(sc)); err != nil {
			t.Fatalf("export legacy scenario: %v", err)
		}
	}
}

// legacyExportable 返回场景的导出副本：节点按 URI、关系按端点和类型排序，空关系写成 []。
// 顺序固定，导出文件才不会随组装器的 map 遍历顺序变化；
// 旧版驱动按节点顺序给同一组节点套第一个节点的标签链，顺序固定，采集出的 golden 才可复现。
func legacyExportable(sc legacyScenario) legacyScenario {
	out := sc
	out.Graph = legacyGraph{
		Nodes:     slices.Clone(sc.Graph.Nodes),
		Relations: slices.Clone(sc.Graph.Relations),
	}
	if out.Graph.Relations == nil {
		out.Graph.Relations = []assembler.Relation{}
	}
	slices.SortFunc(out.Graph.Nodes, func(a, b assembler.Node) int { return strings.Compare(a.URI, b.URI) })
	slices.SortFunc(out.Graph.Relations, func(a, b assembler.Relation) int {
		if c := strings.Compare(a.From, b.From); c != 0 {
			return c
		}
		if c := strings.Compare(a.To, b.To); c != 0 {
			return c
		}
		return strings.Compare(a.Type, b.Type)
	})
	return out
}
