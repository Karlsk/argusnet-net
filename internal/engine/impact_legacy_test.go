package engine

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// 当前引擎与旧版 golden 的常驻对比。
// golden 是旧版引擎（Neo4j 驱动时代）在真实 Neo4j 上的输出，采集步骤见 testdata/legacy/README.md。
// ---------------------------------------------------------------------------

// legacyGoldenCommit 是 testdata/legacy/golden 的采集提交。换提交重新采集时必须连同 README 一起改，不能悄悄换掉对比基线。
const legacyGoldenCommit = "d55f611"

// SPOF 告警的种类。
const (
	legacySpofDegradedDirect = "degraded-direct"  // 图边模型剩余 1 条
	legacySpofIsolatedDirect = "isolated-direct"  // 图边模型剩余 0 条
	legacySpofDegradedLink   = "degraded-link"    // Link 模型剩余 1 条
	legacySpofIsolatedLink   = "isolated-link"    // Link 模型剩余 0 条
	legacySpofLinkZeroKind   = "legacy-link-zero" // 旧版独有：Link 模型剩余 0 条仍报“退化”
)

// loadLegacyGolden 读取场景 name 的 golden，并核对采集提交与场景名。
func loadLegacyGolden(t *testing.T, name string) legacyGolden {
	t.Helper()
	var golden legacyGolden
	if err := readLegacyJSON(legacyGoldenPath(name), &golden); err != nil {
		t.Fatalf("load legacy golden %s: %v", name, err)
	}
	if golden.CapturedFrom != legacyGoldenCommit {
		t.Fatalf("golden %s 的采集提交是 %q，期望 %q", name, golden.CapturedFrom, legacyGoldenCommit)
	}
	if golden.Scenario != name {
		t.Fatalf("golden %s 记录的场景名是 %q", name, golden.Scenario)
	}
	return golden
}

// legacyGoldenIndex 以“源/深度”为键索引 golden 里的结果。
func legacyGoldenIndex(t *testing.T, golden legacyGolden) map[string]*legacyGoldenCase {
	t.Helper()
	cases := make(map[string]*legacyGoldenCase, len(golden.Results))
	for i := range golden.Results {
		gc := &golden.Results[i]
		key := fmt.Sprintf("%s/%d", gc.Source, gc.Depth)
		if _, dup := cases[key]; dup {
			t.Fatalf("golden %s 里 %s 有两条结果", golden.Scenario, key)
		}
		cases[key] = gc
	}
	return cases
}

// legacyTwins 返回“场景名 → 它的单标签对照图场景名”。
func legacyTwins(t testing.TB) map[string]string {
	t.Helper()
	scenarios := legacyScenarios(t)
	byName := make(map[string]bool, len(scenarios))
	for _, sc := range scenarios {
		byName[sc.Name] = true
	}
	twins := make(map[string]string)
	for _, sc := range scenarios {
		if sc.TwinOf == "" {
			continue
		}
		if !byName[sc.TwinOf] {
			t.Fatalf("场景 %s 是 %s 的对照图，但场景 %s 不存在", sc.Name, sc.TwinOf, sc.TwinOf)
		}
		if other, dup := twins[sc.TwinOf]; dup {
			t.Fatalf("场景 %s 有两个对照图: %s 与 %s", sc.TwinOf, other, sc.Name)
		}
		twins[sc.TwinOf] = sc.Name
	}
	return twins
}

// TestLegacyScenarios_ExportedFilesMatch 校验提交进仓库的场景文件与 legacyScenarios 的内存定义一致，
// 防止手改 JSON 之后 golden 与场景对不上。
func TestLegacyScenarios_ExportedFilesMatch(t *testing.T) {
	defined := legacyScenarios(t)
	names := make([]string, 0, len(defined))
	for _, sc := range defined {
		names = append(names, sc.Name)
	}
	slices.Sort(names)
	if want := legacyScenarioNames(t); !slices.Equal(names, want) {
		t.Fatalf("场景文件与 legacyScenarios 不一致\n  文件: %v\n  定义: %v\n请运行 go test -tags legacycapture -run TestLegacyExport_Scenarios 重新导出",
			want, names)
	}

	for _, sc := range defined {
		t.Run(sc.Name, func(t *testing.T) {
			file := loadLegacyScenario(t, sc.Name)
			fileNodes, fileRels := legacyGraphKeys(t, file.Graph)
			defNodes, defRels := legacyGraphKeys(t, sc.Graph)
			assertStringSet(t, "graph.nodes", fileNodes, defNodes)
			assertStringSet(t, "graph.relations", fileRels, defRels)
			if !reflect.DeepEqual(file.Queries, sc.Queries) {
				t.Errorf("场景文件里的请求与内存定义不一致\n  文件: %+v\n  定义: %+v", file.Queries, sc.Queries)
			}
			if file.Description != sc.Description {
				t.Errorf("场景描述不一致: 文件 %q, 定义 %q", file.Description, sc.Description)
			}
		})
	}
}

// TestLegacyGolden_LabelDefect 固定旧版引擎在多标签节点上的缺陷，说明这几份 golden 为什么不能当对比基线。
//
// 旧版取 labels(n) 的最后一个元素当节点标签，而 Neo4j 不保证这个顺序。实测（Neo4j 5.26.25）带继承链的节点
// （Resource + Device 等）取回来的都是 Resource：归不进任何层，也不参与 SPOF 与评分。mock_netbox 三台设备作故障源，
// 旧版给出的都是 0 台设备、0 分、低风险。
//
// 所以带继承链标签的场景不直接比，改拿单标签对照图的 golden 当基线（见 legacyTwins）：两份图只差标签。
// 换 Neo4j 版本重新采集后如果这里失败，说明标签的返回顺序变了，对照关系要重新评估。
func TestLegacyGolden_LabelDefect(t *testing.T) {
	for baseline, twin := range legacyTwins(t) {
		t.Run(baseline, func(t *testing.T) {
			file := loadLegacyScenario(t, baseline)
			broken, fixed := loadLegacyGolden(t, baseline), loadLegacyGolden(t, twin)

			declared := make(map[string]string, len(file.Graph.Nodes))
			multiLabel := 0
			for _, n := range file.Graph.Nodes {
				declared[n.URI] = n.MostSpecificLabel()
				if len(n.Labels) > 1 {
					multiLabel++
				}
			}
			if multiLabel == 0 {
				t.Fatalf("%s 没有多标签节点，不应该配对照图", baseline)
			}

			model := file.Graph.model()
			e := NewImpactEngine(newTestEnginePGMemoryGraph(t, "default", model.Nodes, model.Relations))
			cases := legacyGoldenIndex(t, fixed)
			for _, gc := range broken.Results {
				res := gc.Result
				key := fmt.Sprintf("%s/%d", gc.Source, gc.Depth)
				twinCase, ok := cases[key]
				if !ok || twinCase.Result == nil {
					t.Fatalf("对照图 %s 的 golden 里没有 %s 的结果", twin, key)
				}

				mislabelled := 0
				for _, n := range res.AffectedNodes {
					if n.Label != declared[n.URI] {
						mislabelled++
					}
				}
				if mislabelled == 0 || len(res.PhysicalImpact.Devices) != 0 || len(twinCase.Result.PhysicalImpact.Devices) == 0 {
					t.Errorf("%s: 旧版在原图上标错 %d 个节点、归入设备层 %d 台；在同一份图的单标签对照图上归入设备层 %d 台。与记录的缺陷不符",
						key, mislabelled, len(res.PhysicalImpact.Devices), len(twinCase.Result.PhysicalImpact.Devices))
				}

				// 当前引擎按声明的最具体标签识别节点，不受 Neo4j 返回顺序影响
				cur := scenarioAnalyze(t, e, gc.Source, gc.Depth)
				if cur.SourceLabel != declared[cur.SourceNode] {
					t.Errorf("%s: 当前引擎的源节点标签是 %q, want %q", key, cur.SourceLabel, declared[cur.SourceNode])
				}
			}
		})
	}
}

// TestImpactEngine_LegacyGolden 把当前引擎的输出与旧版 golden 逐项对比。
// 带继承链标签的场景拿单标签对照图的 golden 当基线：当前引擎读原图，旧版读对照图，两边只差标签。
func TestImpactEngine_LegacyGolden(t *testing.T) {
	twins := legacyTwins(t)
	for _, sc := range legacyScenarios(t) {
		t.Run(sc.Name, func(t *testing.T) {
			baseline := sc.Name
			if twin, ok := twins[sc.Name]; ok {
				baseline = twin
			}
			file := loadLegacyScenario(t, sc.Name)
			cases := legacyGoldenIndex(t, loadLegacyGolden(t, baseline))
			model := file.Graph.model()
			e := NewImpactEngine(newTestEnginePGMemoryGraph(t, "default", model.Nodes, model.Relations))
			for _, q := range file.Queries {
				t.Run(fmt.Sprintf("%s/depth=%d", q.Source, q.Depth), func(t *testing.T) {
					gc, ok := cases[fmt.Sprintf("%s/%d", q.Source, q.Depth)]
					if !ok || gc.Result == nil {
						t.Fatalf("golden %s 里没有这个请求的结果；场景请求改动后要重新采集", baseline)
					}
					assertLegacyEquivalent(t, scenarioAnalyze(t, e, q.Source, q.Depth), gc.Result, q)
				})
			}
		})
	}
}

// legacyView 是与输出顺序无关的结果视图：各层节点记成 "label:uri:distance"，关系记成 "type:from->to"。
type legacyView struct {
	source      string
	label       string
	maxDepth    int
	score       int
	level       string
	summary     ImpactSummary
	nodes       []string
	rels        []string
	devices     []string
	interfaces  []string
	links       []string
	isis        []string
	bgp         []string
	tunnels     []string
	vpns        []string
	interrupted []string
	degraded    []string
	spof        []string
	actions     []string
}

// legacyViewOf 把结果转成集合视图，各切片升序。
func legacyViewOf(res *ImpactResult) legacyView {
	view := func(nodes []AffectedNode) []string {
		out := make([]string, 0, len(nodes))
		for _, n := range nodes {
			out = append(out, fmt.Sprintf("%s:%s:%d", n.Label, n.URI, n.Distance))
		}
		slices.Sort(out)
		return out
	}
	rels := make([]string, 0, len(res.AffectedRels))
	for _, r := range res.AffectedRels {
		rels = append(rels, r.Type+":"+r.From+"->"+r.To)
	}
	slices.Sort(rels)
	return legacyView{
		source:      res.SourceNode,
		label:       res.SourceLabel,
		maxDepth:    res.MaxDepth,
		score:       res.RiskScore,
		level:       res.BlastRadiusLevel,
		summary:     res.Summary,
		nodes:       view(res.AffectedNodes),
		rels:        rels,
		devices:     view(res.PhysicalImpact.Devices),
		interfaces:  view(res.PhysicalImpact.Interfaces),
		links:       view(res.PhysicalImpact.Links),
		isis:        view(res.ProtocolImpact.ISIS),
		bgp:         view(res.ProtocolImpact.BGP),
		tunnels:     view(res.ServiceImpact.AffectedTunnels),
		vpns:        view(res.ServiceImpact.AffectedVPNs),
		interrupted: view(res.ServiceImpact.InterruptedSlices),
		degraded:    view(res.ServiceImpact.DegradedSlices),
		spof:        sortedCopy(res.SPOFRisks),
		actions:     res.SuggestedActions,
	}
}

// assertLegacyEquivalent 断言当前结果与旧版 golden 一致，允许的差异只有场景请求里声明的 SPOF 条目。
func assertLegacyEquivalent(t *testing.T, cur, legacy *ImpactResult, q legacyQuery) {
	t.Helper()
	got, want := legacyViewOf(cur), legacyViewOf(legacy)
	want.spof = legacyExpectedSPOF(t, legacy.SPOFRisks, q)

	for _, f := range []struct {
		name      string
		got, want []string
	}{
		{"affected_nodes", got.nodes, want.nodes},
		{"affected_rels", got.rels, want.rels},
		{"physical_impact.devices", got.devices, want.devices},
		{"physical_impact.interfaces", got.interfaces, want.interfaces},
		{"physical_impact.links", got.links, want.links},
		{"protocol_impact.isis", got.isis, want.isis},
		{"protocol_impact.bgp", got.bgp, want.bgp},
		{"service_layer.affected_tunnels", got.tunnels, want.tunnels},
		{"service_layer.affected_vpns", got.vpns, want.vpns},
		{"service_layer.interrupted_slices", got.interrupted, want.interrupted},
		{"service_layer.degraded_slices", got.degraded, want.degraded},
		{"spof_risks", got.spof, want.spof},
	} {
		assertStringSet(t, f.name, f.got, f.want)
	}
	if got.source != want.source {
		t.Errorf("source_node = %q, want %q", got.source, want.source)
	}
	if got.label != want.label {
		t.Errorf("source_label = %q, want %q", got.label, want.label)
	}
	if got.maxDepth != want.maxDepth {
		t.Errorf("max_depth = %d, want %d", got.maxDepth, want.maxDepth)
	}
	if got.summary != want.summary {
		t.Errorf("summary = %+v, want %+v", got.summary, want.summary)
	}

	if len(q.SPOFRemoved)+len(q.SPOFAdded) == 0 {
		// 没有声明差异时，评分、级别与处置建议必须与旧版完全相同
		if got.score != want.score || got.level != want.level || !slices.Equal(got.actions, want.actions) {
			t.Errorf("评分 / 级别 / 处置建议与旧版不一致:\n  got  %d %s %v\n  want %d %s %v",
				got.score, got.level, got.actions, want.score, want.level, want.actions)
		}
	} else {
		// 声明了差异时，把声明的 SPOF 差异套到旧版结果上，按旧版权重公式复算，必须就是当前的评分、级别与处置建议
		withDiff := *legacy
		withDiff.SPOFRisks = want.spof
		score, level, actions := legacyRescore(&withDiff)
		if got.score != score || got.level != level || !slices.Equal(got.actions, actions) {
			t.Errorf("评分 / 级别 / 处置建议与“旧版结果 + 声明的 SPOF 差异”不一致:\n  got  %d %s %v\n  want %d %s %v",
				got.score, got.level, got.actions, score, level, actions)
		}
	}
	// 两边各按旧版权重公式复算一遍：旧版输出吻合，说明复算公式就是旧版自己的算法；当前输出吻合，说明评分逻辑没有变
	for _, side := range []struct {
		name string
		res  *ImpactResult
	}{{"legacy", legacy}, {"current", cur}} {
		score, level, actions := legacyRescore(side.res)
		if score != side.res.RiskScore || level != side.res.BlastRadiusLevel || !slices.Equal(actions, side.res.SuggestedActions) {
			t.Errorf("%s 的评分 / 级别 / 处置建议与旧版权重公式复算不一致: got %d %s %v, want %d %s %v",
				side.name, side.res.RiskScore, side.res.BlastRadiusLevel, side.res.SuggestedActions, score, level, actions)
		}
	}
}

// legacyExpectedSPOF 由旧版 SPOF 和场景里声明的差异推出当前引擎应输出的 SPOF 集合，
// 并核对每条声明都是 SPOF 规则修订 (07-1) 的已知后果：
//
//   - Link 模型剩余 0 条：同一台设备的措辞由“退化为单点故障”换成“完全失联”，一删一增；
//   - 图边模型剩余 0 条：旧版不告警，当前新增“完全失联”，只增不删。
func legacyExpectedSPOF(t *testing.T, legacy []string, q legacyQuery) []string {
	t.Helper()
	want := make([]string, 0, len(legacy)+len(q.SPOFAdded))
	for _, msg := range legacy {
		if !slices.Contains(q.SPOFRemoved, msg) {
			want = append(want, msg)
		}
	}

	reworded := make(map[string]int) // 设备 ID -> 失去的链路数
	for _, msg := range q.SPOFRemoved {
		kind, dev, lost := legacySPOFKind(t, msg)
		switch {
		case !slices.Contains(legacy, msg):
			t.Errorf("spof_removed 声明的条目不在旧版输出里: %q", msg)
		case kind != legacySpofLinkZeroKind:
			t.Errorf("spof_removed 只能声明旧版 Link 模型剩余 0 条的措辞: %q", msg)
		default:
			reworded[dev] = lost
		}
	}

	paired := 0
	for _, msg := range q.SPOFAdded {
		kind, dev, lost := legacySPOFKind(t, msg)
		switch {
		case slices.Contains(legacy, msg):
			t.Errorf("spof_added 声明的条目已经在旧版输出里: %q", msg)
		case kind == legacySpofIsolatedLink && lost > 0 && reworded[dev] == lost:
			paired++
		case kind == legacySpofIsolatedDirect && !legacyMentionsDevice(legacy, dev):
			// 图边模型新增的失联告警
		default:
			t.Errorf("spof_added 声明的差异不属于 SPOF 规则修订: %q", msg)
		}
		want = append(want, msg)
	}
	if paired != len(reworded) {
		t.Errorf("Link 模型措辞替换必须同一台设备一删一增: 删了 %d 台, 配上 %d 台", len(reworded), paired)
	}

	slices.Sort(want)
	return want
}

// legacyMentionsDevice 判断 SPOF 列表里是否有提到某台设备（ID 不带 device: 前缀）的告警。
func legacyMentionsDevice(spof []string, device string) bool {
	for _, msg := range spof {
		if _, dev, _ := legacySPOFKind(nil, msg); dev == device {
			return true
		}
	}
	return false
}

// legacySPOFKind 识别一条 SPOF 告警的措辞，返回种类、设备 ID（不带 device: 前缀）和失去的链路数。
// t 为 nil 时遇到无法识别的文案返回空种类。
func legacySPOFKind(t *testing.T, msg string) (kind, device string, lost int) {
	var dev string
	var n int
	switch {
	case legacyScanMatch(msg, spofMsgDegradedDirect, &dev):
		kind = legacySpofDegradedDirect
	case legacyScanMatch(msg, spofMsgIsolatedDirect, &dev):
		kind = legacySpofIsolatedDirect
	case legacyScanMatch(msg, spofMsgDegradedLink, &dev, &n):
		kind, lost = legacySpofDegradedLink, n
	case legacyScanMatch(msg, spofMsgIsolatedLink, &dev, &n):
		kind, lost = legacySpofIsolatedLink, n
	case legacyScanMatch(msg, legacySpofLinkRemainingZero, &dev, &n):
		kind, lost = legacySpofLinkZeroKind, n
	default:
		if t != nil {
			t.Fatalf("无法识别的 SPOF 告警文案: %q", msg)
		}
		return "", "", 0
	}
	return kind, strings.TrimPrefix(dev, "device:"), lost
}

// legacyScanMatch 判断 msg 是否由 format 填充 args 得到，并顺带把参数读出来。
// format 里的动词可以比 args 多：多出来的动词读不到参数，整条就不算匹配。
func legacyScanMatch(msg, format string, args ...any) bool {
	n, err := fmt.Sscanf(msg, format, args...)
	return err == nil && n == len(args)
}

// legacyRescore 按旧版权重公式由结果里的各层列表复算评分、级别与处置建议。
func legacyRescore(res *ImpactResult) (int, string, []string) {
	score := len(res.ServiceImpact.InterruptedSlices)*30 + len(res.ServiceImpact.DegradedSlices)*15 +
		len(res.ServiceImpact.AffectedVPNs)*10 + len(res.ProtocolImpact.ISIS)*5 + len(res.ProtocolImpact.BGP)*5 +
		len(res.SPOFRisks)*10 + len(res.PhysicalImpact.Devices)*5
	if score > 100 {
		score = 100
	}

	var level string
	switch {
	case len(res.ServiceImpact.InterruptedSlices) > 0 || score >= 75:
		level = "CRITICAL"
	case len(res.ServiceImpact.DegradedSlices) > 0 || score >= 45:
		level = "HIGH"
	case score >= 20:
		level = "MEDIUM"
	default:
		level = "LOW"
	}

	var actions []string
	if n := len(res.ServiceImpact.InterruptedSlices); n > 0 {
		actions = append(actions, fmt.Sprintf(wantActionInterrupted, n))
	}
	if n := len(res.ServiceImpact.DegradedSlices); n > 0 {
		actions = append(actions, fmt.Sprintf(wantActionDegraded, n))
	}
	if len(res.SPOFRisks) > 0 {
		actions = append(actions, wantActionSPOF)
	}
	if len(actions) == 0 {
		actions = append(actions, wantActionLowRisk)
	}
	return score, level, actions
}
