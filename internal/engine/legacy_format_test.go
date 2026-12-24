package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

// ---------------------------------------------------------------------------
// 旧版 golden 对比：场景文件与 golden 文件的格式、加载和校验。
// 本文件不依赖引擎实现，在当前代码和旧版提交 (d55f611) 下都能编译，常规测试也用：
// 采集 golden 时把它连同采集测试一起拷进旧版源码树，两个引擎读的是同一份场景文件。
// 只有采集和导出才用到的函数放在 impact_legacy_capture_test.go（legacycapture 标签）里。
// ---------------------------------------------------------------------------

// legacyDataDir 存放旧版对比用的场景与 golden，相对本包目录。
const legacyDataDir = "testdata/legacy"

// legacyQuery 描述一次爆炸半径分析请求，以及该请求下旧版与当前引擎之间预期的 SPOF 差异。
// SPOFRemoved 是旧版输出而当前不再输出的告警，SPOFAdded 是当前新增的告警，都写完整文案。
// 声明只覆盖 SPOF 规则修订 (07-1) 带来的差异，对比测试会逐条核对来源；
// 除此之外，当前输出必须与旧版 golden 逐项一致。声明不参与分析，只给对比测试读。
type legacyQuery struct {
	Source      string   `json:"source"`
	Depth       int      `json:"depth"`
	SPOFRemoved []string `json:"spof_removed,omitempty"`
	SPOFAdded   []string `json:"spof_added,omitempty"`
}

// legacyGraph 是场景文件里的图，结构与 assembler.GraphModel 相同，只是 JSON 键用小写。
type legacyGraph struct {
	Nodes     []assembler.Node     `json:"nodes"`
	Relations []assembler.Relation `json:"relations"`
}

// model 返回可直接交给图驱动的 GraphModel。
func (g legacyGraph) model() *assembler.GraphModel {
	return &assembler.GraphModel{Nodes: g.Nodes, Relations: g.Relations}
}

// legacyScenario 一份可复现的图和一组分析请求。Name 是场景名，对应文件名，不写进 JSON。
// TwinOf 非空表示本场景是那个场景的单标签对照图：节点、关系、属性和请求完全相同，
// 只把继承链标签换成最具体的一个。
type legacyScenario struct {
	Name        string        `json:"-"`
	Description string        `json:"description"`
	Graph       legacyGraph   `json:"graph"`
	Queries     []legacyQuery `json:"queries"`
	TwinOf      string        `json:"-"`
}

// legacyGolden 旧版引擎对一份场景的全部输出，按场景文件里的请求顺序排列。
type legacyGolden struct {
	CapturedFrom string             `json:"captured_from"` // 采集时所在的提交
	Scenario     string             `json:"scenario"`
	Results      []legacyGoldenCase `json:"results"`
}

// legacyGoldenCase 旧版引擎对单次请求的输出。
type legacyGoldenCase struct {
	Source string        `json:"source"`
	Depth  int           `json:"depth"`
	Result *ImpactResult `json:"result"`
}

// legacyScenarioPath 返回场景 name 对应的场景文件路径。
func legacyScenarioPath(name string) string {
	return filepath.Join(legacyDataDir, "scenarios", name+".json")
}

// legacyGoldenPath 返回场景 name 对应的 golden 文件路径。
func legacyGoldenPath(name string) string {
	return filepath.Join(legacyDataDir, "golden", name+".json")
}

// loadLegacyScenario 读取并校验场景文件，节点属性里的整数已统一成 int64。
func loadLegacyScenario(t testing.TB, name string) legacyScenario {
	t.Helper()
	path := legacyScenarioPath(name)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read legacy scenario %s: %v", name, err)
	}
	var sc legacyScenario
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&sc); err != nil {
		t.Fatalf("decode legacy scenario %s: %v", name, err)
	}
	sc.Name = name
	if err := sc.validate(); err != nil {
		t.Fatalf("legacy scenario %s is invalid: %v", name, err)
	}
	normalizeLegacyProps(sc.Graph.Nodes)
	return sc
}

// legacyGraphKeys 把图的节点和关系各转成排好序的 JSON 文本，返回的切片可以直接比较。
// 组装器遍历 map 产出关系，mock_netbox 这类场景的顺序每次运行都不同，所以不能按下标比。
func legacyGraphKeys(t testing.TB, g legacyGraph) (nodes, rels []string) {
	t.Helper()
	key := func(v any) string {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("marshal legacy graph entry: %v", err)
		}
		return string(raw)
	}
	nodes = make([]string, 0, len(g.Nodes))
	for _, n := range g.Nodes {
		nodes = append(nodes, key(n))
	}
	rels = make([]string, 0, len(g.Relations))
	for _, r := range g.Relations {
		rels = append(rels, key(r))
	}
	slices.Sort(nodes)
	slices.Sort(rels)
	return nodes, rels
}

// normalizeLegacyProps 把每个节点属性里 JSON 解码出的整数值 float64 换成 int64。
// 图库里的整数读出来是 int64：旧版从 Neo4j 读，当前从内存图读，先在这里统一，两个引擎读到的才是同一种类型。
func normalizeLegacyProps(nodes []assembler.Node) {
	for i := range nodes {
		props := nodes[i].Props
		for k, v := range props {
			props[k] = legacyNormalizeProp(v)
		}
	}
}

// legacyMaxIntegralFloat 是可以安全换成 int64 的浮点数上限。
const legacyMaxIntegralFloat = 1 << 52

// legacyNormalizeProp 递归地把 JSON 解码出的整数值 float64 换成 int64，其余类型原样返回。
func legacyNormalizeProp(v any) any {
	switch tv := v.(type) {
	case float64:
		if math.Abs(tv) < legacyMaxIntegralFloat && tv == math.Trunc(tv) {
			return int64(tv)
		}
		return tv
	case []any:
		out := make([]any, len(tv))
		for i, it := range tv {
			out[i] = legacyNormalizeProp(it)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(tv))
		for k, it := range tv {
			out[k] = legacyNormalizeProp(it)
		}
		return out
	default:
		return v
	}
}

// validate 校验场景自洽：节点 URI 唯一且带标签，关系端点都指向已有节点，
// 请求的源节点存在且深度在 1~5。旧版驱动的 BulkCreate 会静默丢弃端点对不上的关系，
// 场景文件必须先在这里挡住，否则 golden 会带着一份缺边的图被采集。
func (s legacyScenario) validate() error {
	if len(s.Graph.Nodes) == 0 {
		return errors.New("no nodes")
	}
	uris := make(map[string]bool, len(s.Graph.Nodes))
	for i, n := range s.Graph.Nodes {
		switch {
		case n.URI == "":
			return fmt.Errorf("node %d: empty uri", i)
		case len(n.Labels) == 0:
			return fmt.Errorf("node %s: no labels", n.URI)
		case uris[n.URI]:
			return fmt.Errorf("node %s: duplicate uri", n.URI)
		}
		uris[n.URI] = true
	}
	for i, r := range s.Graph.Relations {
		if r.Type == "" {
			return fmt.Errorf("relation %d: empty type", i)
		}
		for _, end := range []string{r.From, r.To} {
			if !uris[end] {
				return fmt.Errorf("relation %s: endpoint %q is not a node", r.Type, end)
			}
		}
	}
	if len(s.Queries) == 0 {
		return errors.New("no queries")
	}
	for i, q := range s.Queries {
		if !uris[q.Source] {
			return fmt.Errorf("query %d: source %q is not a node", i, q.Source)
		}
		if q.Depth < 1 || q.Depth > 5 {
			return fmt.Errorf("query %d: depth %d out of range 1..5", i, q.Depth)
		}
	}
	return nil
}

// readLegacyJSON 读取并解码一个 JSON 文件。
func readLegacyJSON(path string, v any) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("decode %s: %w", filepath.Base(path), err)
	}
	return nil
}

// legacyScenarioNames 列出场景目录下的全部场景名，升序。
func legacyScenarioNames(t testing.TB) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(legacyDataDir, "scenarios"))
	if err != nil {
		t.Fatalf("read legacy scenarios: %v", err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
			names = append(names, strings.TrimSuffix(e.Name(), ".json"))
		}
	}
	slices.Sort(names)
	return names
}
