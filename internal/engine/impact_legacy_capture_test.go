//go:build legacycapture

package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gitlab.com/pml/network-digital-twin/internal/config"
	"gitlab.com/pml/network-digital-twin/internal/graph"
)

// ---------------------------------------------------------------------------
// 只有导出场景和采集 golden 才用到的函数。导出测试 (impact_legacy_export_test.go) 留在当前代码里，
// 本文件采集时要拷进被采集的源码树，所以两个文件共用的 writeLegacyJSON 放在这里。
// ---------------------------------------------------------------------------

// legacyGoldenResult 把引擎输出整理成可以写进 golden 的形式，返回副本，入参不动。
// 去掉节点属性快照 (details)：属性直接来自图库、不含引擎逻辑，两个驱动返回的数值类型又不同，所以不写进 golden。
// 各切片按 URI 排序：两个引擎的节点与关系都出自 map 遍历，不排序的话每次采集的文件都不一样。
func legacyGoldenResult(res *ImpactResult) *ImpactResult {
	sortNodes := func(nodes []AffectedNode) []AffectedNode {
		if nodes == nil {
			return nil
		}
		out := slices.Clone(nodes)
		for i := range out {
			out[i].Details = nil
		}
		slices.SortFunc(out, func(a, b AffectedNode) int { return strings.Compare(a.URI, b.URI) })
		return out
	}
	out := *res
	out.AffectedNodes = sortNodes(res.AffectedNodes)
	out.PhysicalImpact = PhysicalImpact{
		Devices:    sortNodes(res.PhysicalImpact.Devices),
		Interfaces: sortNodes(res.PhysicalImpact.Interfaces),
		Links:      sortNodes(res.PhysicalImpact.Links),
	}
	out.ProtocolImpact = ProtocolImpact{
		ISIS: sortNodes(res.ProtocolImpact.ISIS),
		BGP:  sortNodes(res.ProtocolImpact.BGP),
	}
	out.ServiceImpact = ServiceImpact{
		InterruptedSlices: sortNodes(res.ServiceImpact.InterruptedSlices),
		DegradedSlices:    sortNodes(res.ServiceImpact.DegradedSlices),
		AffectedTunnels:   sortNodes(res.ServiceImpact.AffectedTunnels),
		AffectedVPNs:      sortNodes(res.ServiceImpact.AffectedVPNs),
	}
	out.SPOFRisks = slices.Clone(res.SPOFRisks)
	slices.Sort(out.SPOFRisks)
	out.AffectedRels = slices.Clone(res.AffectedRels)
	slices.SortFunc(out.AffectedRels, func(a, b AffectedRel) int {
		return strings.Compare(a.Type+":"+a.From+"->"+a.To, b.Type+":"+b.From+"->"+b.To)
	})
	return &out
}

// writeLegacyJSON 把 v 以两个空格缩进写成 JSON 文件，末尾带换行。
func writeLegacyJSON(path string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal %s: %w", filepath.Base(path), err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create dir for %s: %w", filepath.Base(path), err)
	}
	if err := os.WriteFile(path, append(raw, '\n'), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", filepath.Base(path), err)
	}
	return nil
}

// TestLegacyCapture_Golden 用本源码树里的引擎对 Neo4j 逐个场景采集输出，写成 golden 文件。
// 一次性采集，不进常规测试：要留存哪个提交的输出，就在那个提交的源码树下运行，需要显式加编译标签并设置环境变量：
//
//	NDT_LEGACY_NEO4J_URI=bolt://127.0.0.1:17687 NDT_LEGACY_NEO4J_PASSWORD=<密码> NDT_LEGACY_CAPTURE_COMMIT=<提交> \
//	go test -tags legacycapture -run TestLegacyCapture_Golden ./internal/engine/
//
// 密码只从环境变量读取，不写日志也不落盘。
func TestLegacyCapture_Golden(t *testing.T) {
	uri := os.Getenv("NDT_LEGACY_NEO4J_URI")
	password := os.Getenv("NDT_LEGACY_NEO4J_PASSWORD")
	commit := os.Getenv("NDT_LEGACY_CAPTURE_COMMIT")
	if uri == "" || password == "" {
		t.Skip("NDT_LEGACY_NEO4J_URI / NDT_LEGACY_NEO4J_PASSWORD not set; one-time capture only")
	}
	if commit == "" {
		t.Fatal("NDT_LEGACY_CAPTURE_COMMIT must name the commit being captured")
	}

	gdb, err := graph.NewNeo4jClient(config.Neo4JConfig{
		URI:       uri,
		User:      "neo4j",
		Password:  password,
		DefaultDB: "default",
	})
	if err != nil {
		t.Fatalf("create neo4j client: %v", err)
	}
	t.Cleanup(func() {
		if err := gdb.Close(); err != nil {
			t.Errorf("close neo4j: %v", err)
		}
	})

	for _, name := range legacyScenarioNames(t) {
		t.Run(name, func(t *testing.T) {
			sc := loadLegacyScenario(t, name)
			model := sc.Graph.model()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()

			if err := gdb.ClearDB(ctx, "default"); err != nil {
				t.Fatalf("clear db: %v", err)
			}
			if err := gdb.BulkCreate(ctx, "default", model.Nodes, model.Relations); err != nil {
				t.Fatalf("bulk create: %v", err)
			}

			golden := legacyGolden{CapturedFrom: commit, Scenario: name}
			e := NewImpactEngine(gdb)
			for _, q := range sc.Queries {
				res, err := e.AnalyzeWithDB(ctx, "default", q.Source, q.Depth)
				if err != nil {
					t.Fatalf("AnalyzeWithDB(%q, depth=%d): %v", q.Source, q.Depth, err)
				}
				golden.Results = append(golden.Results, legacyGoldenCase{
					Source: q.Source,
					Depth:  q.Depth,
					Result: legacyGoldenResult(res),
				})
			}
			if err := writeLegacyJSON(legacyGoldenPath(name), golden); err != nil {
				t.Fatalf("write golden: %v", err)
			}
		})
	}
}
