// Package snapshot 实现快照管理。
// archive_blob_test.go 验证 Gzip JSON 归档压缩、解压往返后数值保持精确，以及只从 Blob 加载的快照在 Diff 与 Restore 中的数值正确。
package snapshot

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

// nanoTS 是纳秒时间戳，超过 float64 能精确表示的整数范围（2^53）。
const nanoTS = int64(1797652533680298123)

// archiveNumberCase 是一个属性值及其解压后的预期值。
type archiveNumberCase struct {
	name string
	in   any
	want any
}

// archiveNumberCases 覆盖归档解压的数值口径，与图驱动从 PG 重载的规则一致：
// int64 范围内的整数字面量还原为 int64，其余还原为 float64。
func archiveNumberCases() []archiveNumberCase {
	return []archiveNumberCase{
		{name: "small_int", in: 1500, want: int64(1500)},
		{name: "int_just_above_2p53", in: bigInt, want: bigInt},
		{name: "int64_min", in: int64(math.MinInt64), want: int64(math.MinInt64)},
		{name: "int64_max", in: int64(math.MaxInt64), want: int64(math.MaxInt64)},
		{name: "nanosecond_timestamp", in: nanoTS, want: nanoTS},
		{name: "int32", in: int32(-7), want: int64(-7)},
		{name: "uint64_within_int64", in: uint64(bigInt), want: bigInt},
		// json.Marshal 把整数值的 float64 写成整数字面量（1500.0 → 1500），解压后无法再与整数区分
		{name: "integral_float64", in: float64(1500), want: int64(1500)},
		{name: "fractional_float64", in: 1.5, want: float64(1.5)},
		{name: "float64_beyond_int64", in: 1e21, want: float64(1e21)},
		{name: "numeric_string", in: "1500", want: "1500"},
		{name: "bool", in: true, want: true},
		{name: "nil", in: nil, want: nil},
		{name: "nested_map", in: map[string]any{"id": bigInt, "ratio": 0.5}, want: map[string]any{"id": bigInt, "ratio": float64(0.5)}},
		{name: "nested_slice", in: []any{int64(1 << 53), "x", nil}, want: []any{int64(1 << 53), "x", nil}},
	}
}

// TestCompressDecompress_KeepsExactNumbers 归档压缩再解压后，节点与关系属性里的整数必须保持精确值并还原为 int64，
// 不能退成 float64：默认的 JSON 解码会让 2^53 以上的整数失真，纳秒时间戳、64 位 ID 首当其冲。
func TestCompressDecompress_KeepsExactNumbers(t *testing.T) {
	cases := archiveNumberCases()
	nodes := make([]assembler.Node, 0, len(cases))
	want := make(map[string]any, len(cases))
	for _, tc := range cases {
		uri := "device:" + tc.name
		nodes = append(nodes, assembler.Node{Labels: []string{"Resource", "Device"}, URI: uri, Props: map[string]any{"v": tc.in}})
		want[uri] = tc.want
	}
	rels := []assembler.Relation{{Type: "CONNECTS", From: nodes[0].URI, To: nodes[1].URI, Props: map[string]any{"sn": bigInt}}}

	_, blob, err := compressGraphModel(nodes, rels)
	if err != nil {
		t.Fatalf("compressGraphModel() error = %v", err)
	}
	gotNodes, gotRels, err := decompressGraphModel(blob)
	if err != nil {
		t.Fatalf("decompressGraphModel() error = %v", err)
	}
	if len(gotNodes) != len(nodes) {
		t.Fatalf("decoded %d nodes, want %d", len(gotNodes), len(nodes))
	}
	for _, n := range gotNodes {
		t.Run(n.URI, func(t *testing.T) {
			if !reflect.DeepEqual(n.Props["v"], want[n.URI]) {
				t.Errorf("props[v] = %#v, want %#v", n.Props["v"], want[n.URI])
			}
		})
	}
	if len(gotRels) != 1 {
		t.Fatalf("decoded %d relations, want 1", len(gotRels))
	}
	if !reflect.DeepEqual(gotRels[0].Props["sn"], bigInt) {
		t.Errorf("relation props[sn] = %#v, want %d (int64)", gotRels[0].Props["sn"], bigInt)
	}
}

// TestDecompressGraphModel_RejectsUnrepresentableNumber 属性里超出 float64 范围的字面量必须让解压报错并指出位置，
// 不能变成 +Inf 混入图里；这与图驱动从 PG 重载时的处理一致。
func TestDecompressGraphModel_RejectsUnrepresentableNumber(t *testing.T) {
	huge := json.Number("1e400")
	peer := assembler.Node{Labels: []string{"Device"}, URI: "device:peer"}
	for name, tc := range map[string]struct {
		nodes []assembler.Node
		rels  []assembler.Relation
		want  string
	}{
		"node_property": {
			nodes: []assembler.Node{{Labels: []string{"Device"}, URI: "device:d1", Props: map[string]any{"ratio": huge}}},
			want:  `node "device:d1"`,
		},
		"relation_property": {
			nodes: []assembler.Node{peer, {Labels: []string{"Device"}, URI: "device:d2"}},
			rels:  []assembler.Relation{{Type: "CONNECTS", From: "device:peer", To: "device:d2", Props: map[string]any{"ratio": huge}}},
			want:  "relation CONNECTS",
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, blob, err := compressGraphModel(tc.nodes, tc.rels)
			if err != nil {
				t.Fatalf("compressGraphModel() error = %v", err)
			}
			_, _, err = decompressGraphModel(blob)
			if err == nil {
				t.Fatal("decompressGraphModel() error = nil, want out-of-range number error")
			}
			if !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "1e400") {
				t.Errorf("decompressGraphModel() error = %v, want it to mention %q and 1e400", err, tc.want)
			}
		})
	}
}

// TestDecompressGraphModel_InvalidJSON Gzip 完好但内容不是 JSON 时必须报错，且不能返回半截数据。
func TestDecompressGraphModel_InvalidJSON(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write([]byte("not json")); err != nil {
		t.Fatalf("gzip write error = %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip close error = %v", err)
	}

	nodes, rels, err := decompressGraphModel(buf.Bytes())
	if err == nil {
		t.Fatalf("decompressGraphModel() = %d nodes, %d rels, nil error, want error", len(nodes), len(rels))
	}
	if nodes != nil || rels != nil {
		t.Errorf("decompressGraphModel() returned %d nodes, %d rels with an error, want nil", len(nodes), len(rels))
	}
}

// newBlobOnlyManager 创建只启用 PG Blob 归档（未配置 YAML 目录）的快照管理器：
// 每次加载都从 Blob 解压，等同于服务重启后的首次访问。
func newBlobOnlyManager(t *testing.T) (*SnapshotManager, graph.GraphDB) {
	t.Helper()
	g := newInMemoryGraph(t, t.Context(), 5)
	mgr := NewSnapshotManager(g, NewGraphLock(), "", 5, WithSnapshotRepository(repository.NewMemSnapshotRepository()))
	return mgr, g
}

// precisionProps 是一组含大整数、嵌套容器与普通数值的属性，sn 与 ts 是 2^53 以上的整数。
func precisionProps(sn, ts int64) map[string]any {
	return map[string]any{
		"sn":   sn,
		"ts":   ts,
		"mtu":  1500,
		"rate": 1.5,
		"meta": map[string]any{"id": sn, "tags": []any{1, "two"}},
	}
}

// createBlobSnapshot 用给定的节点与关系属性创建一个仅有 Blob 归档的快照。
func createBlobSnapshot(t *testing.T, ctx context.Context, mgr *SnapshotManager, name string, props, relProps map[string]any) {
	t.Helper()
	nodes := []assembler.Node{
		{Labels: []string{"Resource", "Device"}, URI: "device:bigint", Props: props},
		{Labels: []string{"Resource", "Device"}, URI: "device:peer", Props: map[string]any{"hostname": "peer"}},
	}
	rels := []assembler.Relation{{Type: "CONNECTS", From: "device:bigint", To: "device:peer", Props: relProps}}
	if _, err := mgr.CreateFromData(ctx, name, nodes, rels, "blob precision"); err != nil {
		t.Fatalf("CreateFromData(%q) error = %v", name, err)
	}
}

// TestDiff_FromBlobReportsExactIntegerChanges 两个快照都只从 Blob 加载（未配置 YAML 目录，等同于重启后的首次访问）时，
// 2^53 以上仅末位不同的整数及其嵌套字段必须被报为变更，且新旧值保持精确；未变的属性不能被误报。
func TestDiff_FromBlobReportsExactIntegerChanges(t *testing.T) {
	ctx := t.Context()
	mgr, _ := newBlobOnlyManager(t)
	// 相邻整数：2^53 与 2^53+1、纳秒时间戳与其加 1，转成 float64 后两两相同
	createBlobSnapshot(t, ctx, mgr, "snap-a", precisionProps(bigInt-1, nanoTS), map[string]any{"sn": bigInt - 1})
	createBlobSnapshot(t, ctx, mgr, "snap-b", precisionProps(bigInt, nanoTS+1), map[string]any{"sn": bigInt})

	diff, err := mgr.Diff(ctx, "snap-a", "snap-b")
	if err != nil {
		t.Fatalf("Diff() error = %v", err)
	}
	if len(diff.AddedNodes) != 0 || len(diff.RemovedNodes) != 0 || len(diff.AddedRels) != 0 || len(diff.RemovedRels) != 0 {
		t.Errorf("added/removed = %d/%d nodes, %d/%d rels, want all zero", len(diff.AddedNodes), len(diff.RemovedNodes), len(diff.AddedRels), len(diff.RemovedRels))
	}

	assertChangedNodes(t, diff, map[string][]string{"device:bigint": {"sn", "ts", "meta"}})
	assertNodeFieldChange(t, diff, "device:bigint", "sn", bigInt-1, bigInt)
	assertNodeFieldChange(t, diff, "device:bigint", "ts", nanoTS, nanoTS+1)
	for _, nc := range diff.ChangedNodes {
		if nc.URI != "device:bigint" {
			continue
		}
		fc := nc.ModifiedFields["meta"]
		wantOld := map[string]any{"id": bigInt - 1, "tags": []any{int64(1), "two"}}
		wantNew := map[string]any{"id": bigInt, "tags": []any{int64(1), "two"}}
		if !reflect.DeepEqual(fc.OldValue, wantOld) || !reflect.DeepEqual(fc.NewValue, wantNew) {
			t.Errorf("device:bigint meta change = {%#v, %#v}, want {%#v, %#v}", fc.OldValue, fc.NewValue, wantOld, wantNew)
		}
	}

	if len(diff.ChangedRels) != 1 {
		t.Fatalf("ChangedRels = %+v, want exactly one CONNECTS device:bigint -> device:peer", diff.ChangedRels)
	}
	if fc := diff.ChangedRels[0].ModifiedFields["sn"]; fc.OldValue != bigInt-1 || fc.NewValue != bigInt {
		t.Errorf("ChangedRels[0] sn change = {%#v, %#v}, want {%d, %d}", fc.OldValue, fc.NewValue, bigInt-1, bigInt)
	}
}

// TestRestore_FromBlobKeepsExactIntegers 从 Blob 加载再恢复到 default 的快照，属性里的整数必须与归档时完全一致：
// 解压失真会把被改写的值写回当前图，之后的查询与再次快照都会带着错误的数。
func TestRestore_FromBlobKeepsExactIntegers(t *testing.T) {
	ctx := t.Context()
	mgr, g := newBlobOnlyManager(t)
	createBlobSnapshot(t, ctx, mgr, "snap-a", precisionProps(bigInt, nanoTS), map[string]any{"sn": bigInt})

	if err := mgr.Restore(ctx, "snap-a"); err != nil {
		t.Fatalf("Restore(snap-a) error = %v", err)
	}
	node, err := g.GetNodeByURI(ctx, "default", "device:bigint")
	if err != nil || node == nil {
		t.Fatalf("GetNodeByURI(default, device:bigint) = %+v, %v", node, err)
	}
	want := map[string]any{
		"sn":   bigInt,
		"ts":   nanoTS,
		"mtu":  int64(1500),
		"rate": float64(1.5),
		"meta": map[string]any{"id": bigInt, "tags": []any{int64(1), "two"}},
	}
	for k, w := range want {
		if !reflect.DeepEqual(node.Props[k], w) {
			t.Errorf("restored props[%q] = %#v, want %#v", k, node.Props[k], w)
		}
	}
}
