// Package snapshot 实现快照管理。
// archive_blob_order_test.go 验证 Blob 归档的规范排序：同一份图不论输入顺序如何，graph_hash 与归档里的顺序都相同。
package snapshot

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

// ---------------------------------------------------------------------------
// 规范排序。graph_hash 是对排序后的 JSON 求的 SHA-256，归档里的顺序也是排序后的。
// 排序一旦失效，同一份图换个输入顺序就得到另一个哈希和另一种解码顺序；
// 而加载时只拿哈希核对同一份 Blob，发现不了。这里钉住“结果与输入顺序无关”。
// ---------------------------------------------------------------------------

// archiveOrderInput 是同一份图的一种输入顺序：nodes、rels 是相对规范顺序的下标排列。
type archiveOrderInput struct {
	name      string
	canonical bool // 这种顺序是否就是规范顺序
	nodes     []int
	rels      []int
}

// archiveOrderNodeURIs 返回规范顺序（URI 升序）的节点 URI。
// URI 特意取成字典序与直觉不一致的一组：device:b1 与 device:b10 只差一个字符，
// 字典序里 b1 排在 b10 前、b10 排在 b2 前。
func archiveOrderNodeURIs() []string {
	return []string{
		"bgp:RR", "device:a", "device:b1", "device:b10", "device:b2", "device:d10",
		"iface:a_GE0", "iface:a_XGE1", "link:L1", "tunnel:T1", "tunnel:T2", "vpn:V1",
	}
}

// archiveOrderNodes 返回规范顺序的节点，标签按 URI 前缀取，每个节点带一个只属于它的 name 属性（URI 的后半段）。
// name 的字典序与 URI 不同（RR、GE0、L1 排在 a 前面），按 name 排序冒充不了规范排序。
func archiveOrderNodes() []assembler.Node {
	uris := archiveOrderNodeURIs()
	nodes := make([]assembler.Node, 0, len(uris))
	for _, uri := range uris {
		kind, id, _ := strings.Cut(uri, ":")
		nodes = append(nodes, assembler.Node{
			Labels: []string{"Resource", kind},
			URI:    uri,
			Props:  map[string]any{"name": id},
		})
	}
	return nodes
}

// archiveOrderTriples 返回规范顺序（类型、起点、终点）的关系，用的都是本体里有的关系类型。
// 比较器的三条分支各有一组只有它才分得开的关系：
//   - 终点：两条 HAS_INTERFACE 同类型同起点；
//   - 起点：两条 TUNNEL_FOR 同类型同终点，CONNECTS_TO 一对互为起终点的反向关系；
//   - 类型：ENDPOINT 与 HAS_INTERFACE 按类型排和按起点排，先后正好相反。
func archiveOrderTriples() []relTriple {
	return []relTriple{
		{"CONNECTS_TO", "device:a", "device:b1"},
		{"CONNECTS_TO", "device:b1", "device:a"},
		{"ENDPOINT", "link:L1", "iface:a_GE0"},
		{"HAS_BGP_PEER", "device:a", "bgp:RR"},
		{"HAS_INTERFACE", "device:a", "iface:a_GE0"},
		{"HAS_INTERFACE", "device:a", "iface:a_XGE1"},
		{"TUNNEL_FOR", "tunnel:T1", "vpn:V1"},
		{"TUNNEL_FOR", "tunnel:T2", "vpn:V1"},
	}
}

// archiveOrderRels 把关系三元组展开成图模型里的关系。
func archiveOrderRels(triples []relTriple) []assembler.Relation {
	rels := make([]assembler.Relation, 0, len(triples))
	for _, tr := range triples {
		rels = append(rels, assembler.Relation{Type: tr.typ, From: tr.from, To: tr.to})
	}
	return rels
}

// identityPerm 返回 0 到 n-1 的下标排列。
func identityPerm(n int) []int {
	perm := make([]int, n)
	for i := range perm {
		perm[i] = i
	}
	return perm
}

// reversedPerm 返回 0 到 n-1 的倒序排列。
func reversedPerm(n int) []int {
	perm := identityPerm(n)
	slices.Reverse(perm)
	return perm
}

// archiveOrderInputs 返回同一份图的三种输入顺序：已是规范顺序、整体倒序、交错打乱。
// 后两种的节点和关系都既不是规范顺序也不是升序，用例里有断言把这一点钉住。
func archiveOrderInputs() []archiveOrderInput {
	nodeCount, relCount := len(archiveOrderNodeURIs()), len(archiveOrderTriples())
	return []archiveOrderInput{
		{name: "already-sorted", canonical: true, nodes: identityPerm(nodeCount), rels: identityPerm(relCount)},
		{name: "reversed", nodes: reversedPerm(nodeCount), rels: reversedPerm(relCount)},
		{
			name:  "interleaved",
			nodes: []int{5, 7, 0, 11, 3, 8, 1, 10, 6, 4, 9, 2},
			rels:  []int{7, 0, 5, 2, 6, 1, 3, 4},
		},
	}
}

// pick 按 perm 里的下标从 items 里取元素，得到一份新的切片，不与 items 共用底层数组。
func pick[T any](items []T, perm []int) []T {
	out := make([]T, 0, len(perm))
	for _, i := range perm {
		out = append(out, items[i])
	}
	return out
}

// compareTriples 是测试侧独立写出的关系规范顺序：类型、起点、终点。
func compareTriples(a, b relTriple) int {
	if c := strings.Compare(a.typ, b.typ); c != 0 {
		return c
	}
	if c := strings.Compare(a.from, b.from); c != 0 {
		return c
	}
	return strings.Compare(a.to, b.to)
}

// nodeURIs 返回节点列表的 URI，保持原有顺序。
func nodeURIs(nodes []assembler.Node) []string {
	out := make([]string, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, n.URI)
	}
	return out
}

// relKeys 返回关系列表的（类型、起点、终点），保持原有顺序。
func relKeys(rels []assembler.Relation) []relTriple {
	out := make([]relTriple, 0, len(rels))
	for _, r := range rels {
		out = append(out, keyOf(r))
	}
	return out
}

// requirePermutation 断言 perm 是 0 到 n-1 的一个排列：长度是 n，排序后与 0..n-1 一一对应。
func requirePermutation(t *testing.T, label string, perm []int, n int) {
	t.Helper()
	sorted := slices.Clone(perm)
	slices.Sort(sorted)
	if !slices.Equal(sorted, identityPerm(n)) {
		t.Fatalf("%s permutation %v is not a permutation of 0..%d", label, perm, n-1)
	}
}

// requireArchiveOrderInput 钉住夹具本身：每种顺序装的都是规范夹具的那一批节点和关系；
// 规范顺序必须既等于规范顺序也升序，其余顺序必须两样都不是，否则“与输入顺序无关”无从检验。
func requireArchiveOrderInput(t *testing.T, in archiveOrderInput, nodes []string, rels []relTriple) {
	t.Helper()
	wantNodes, wantRels := archiveOrderNodeURIs(), archiveOrderTriples()
	if got := slices.Clone(nodes); !slices.Equal(got, wantNodes) {
		slices.Sort(got)
		if !slices.Equal(got, wantNodes) {
			t.Fatalf("%s: nodes are not the fixture's nodes: %v", in.name, nodes)
		}
	}
	if got := slices.Clone(rels); !slices.Equal(got, wantRels) {
		slices.SortFunc(got, compareTriples)
		if !slices.Equal(got, wantRels) {
			t.Fatalf("%s: relations are not the fixture's relations: %v", in.name, rels)
		}
	}
	isCanonical := slices.Equal(nodes, wantNodes) && slices.Equal(rels, wantRels)
	isAscending := slices.IsSorted(nodes) && slices.IsSortedFunc(rels, compareTriples)
	if isCanonical != in.canonical || isAscending != in.canonical {
		t.Fatalf("%s: canonical order = %t, ascending = %t, want both %t", in.name, isCanonical, isAscending, in.canonical)
	}
}

// canonicalArchive 返回规范顺序的图编码出的 JSON 及其 SHA-256 十六进制摘要。
// 这就是 graph_hash 的定义：对排序后的 JSON 字节求摘要。
func canonicalArchive(t *testing.T) (raw []byte, hash string) {
	t.Helper()
	raw, err := json.Marshal(assembler.GraphModel{Nodes: archiveOrderNodes(), Relations: archiveOrderRels(archiveOrderTriples())})
	if err != nil {
		t.Fatalf("marshal canonical graph model: %v", err)
	}
	sum := sha256.Sum256(raw)
	return raw, hex.EncodeToString(sum[:])
}

// gunzipArchive 解压一份归档 Blob，读到 EOF 以校验 gzip 尾部。
func gunzipArchive(t *testing.T, blob []byte) []byte {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(blob))
	if err != nil {
		t.Fatalf("open gzip reader: %v", err)
	}
	defer gz.Close()
	raw, err := io.ReadAll(gz)
	if err != nil {
		t.Fatalf("read gzip archive: %v", err)
	}
	return raw
}

// TestCompressGraphModel_CanonicalOrder 同一份图按三种输入顺序归档，结果与输入顺序无关：
// graph_hash 相同，解压出的 JSON 逐字节相同并且就是规范顺序的编码，
// 解码后的节点和关系都排在规范顺序上；入参不会被就地排序。
func TestCompressGraphModel_CanonicalOrder(t *testing.T) {
	wantNodes, wantRels := archiveOrderNodes(), archiveOrderRels(archiveOrderTriples())
	wantRaw, wantHash := canonicalArchive(t)

	for _, in := range archiveOrderInputs() {
		t.Run(in.name, func(t *testing.T) {
			requirePermutation(t, "nodes", in.nodes, len(wantNodes))
			requirePermutation(t, "relations", in.rels, len(wantRels))
			nodes, rels := pick(wantNodes, in.nodes), pick(wantRels, in.rels)
			requireArchiveOrderInput(t, in, nodeURIs(nodes), relKeys(rels))
			nodesBefore, relsBefore := slices.Clone(nodes), slices.Clone(rels)

			gotHash, blob, err := compressGraphModel(nodes, rels)
			if err != nil {
				t.Fatalf("compressGraphModel() error = %v", err)
			}
			if gotHash != wantHash {
				t.Errorf("graph_hash = %s, want %s (the hash of the canonical JSON)", gotHash, wantHash)
			}
			if raw := gunzipArchive(t, blob); !bytes.Equal(raw, wantRaw) {
				t.Errorf("archive content is not the canonical JSON\n got: %s\nwant: %s", raw, wantRaw)
			}

			gotNodes, gotRels, err := decompressGraphModel(blob)
			if err != nil {
				t.Fatalf("decompressGraphModel() error = %v", err)
			}
			if got := nodeURIs(gotNodes); !slices.Equal(got, archiveOrderNodeURIs()) {
				t.Errorf("decoded node order = %v, want %v", got, archiveOrderNodeURIs())
			}
			if got := relKeys(gotRels); !slices.Equal(got, archiveOrderTriples()) {
				t.Errorf("decoded relation order = %v, want %v", got, archiveOrderTriples())
			}
			if !reflect.DeepEqual(gotNodes, wantNodes) {
				t.Errorf("decoded nodes differ from the canonical nodes\n got: %+v\nwant: %+v", gotNodes, wantNodes)
			}
			if !reflect.DeepEqual(gotRels, wantRels) {
				t.Errorf("decoded relations differ from the canonical relations\n got: %+v\nwant: %+v", gotRels, wantRels)
			}
			if !reflect.DeepEqual(nodes, nodesBefore) {
				t.Errorf("compressGraphModel sorted the nodes argument in place: %v", nodeURIs(nodes))
			}
			if !reflect.DeepEqual(rels, relsBefore) {
				t.Errorf("compressGraphModel sorted the rels argument in place: %v", relKeys(rels))
			}
		})
	}
}

// TestCreateFromData_HashIndependentOfInputOrder 走快照管理器落库：同一份图按三种输入顺序各建一个快照，
// 仓储里三条记录的 graph_hash 相同，Blob 解压后的 JSON 也相同。线上 snapshots.graph_hash 写的就是这个值。
func TestCreateFromData_HashIndependentOfInputOrder(t *testing.T) {
	inputs := archiveOrderInputs()
	ctx := t.Context()
	repo := repository.NewMemSnapshotRepository()
	mgr := NewSnapshotManager(newInMemoryGraph(t, ctx, len(inputs)), NewGraphLock(), "", len(inputs), WithSnapshotRepository(repo))
	wantNodes, wantRels := archiveOrderNodes(), archiveOrderRels(archiveOrderTriples())
	wantRaw, wantHash := canonicalArchive(t)

	for i, in := range inputs {
		name := "order-" + strconv.Itoa(i)
		nodes, rels := pick(wantNodes, in.nodes), pick(wantRels, in.rels)
		requireArchiveOrderInput(t, in, nodeURIs(nodes), relKeys(rels))
		if _, err := mgr.CreateFromData(ctx, name, nodes, rels, in.name); err != nil {
			t.Fatalf("CreateFromData(%q) error = %v", name, err)
		}
		rec, err := repo.GetByName(ctx, name)
		if err != nil {
			t.Fatalf("GetByName(%q) error = %v", name, err)
		}
		if rec.GraphHash != wantHash {
			t.Errorf("snapshot %q (%s order): stored graph_hash = %s, want %s", name, in.name, rec.GraphHash, wantHash)
		}
		if raw := gunzipArchive(t, rec.CompressedGraphBlob); !bytes.Equal(raw, wantRaw) {
			t.Errorf("snapshot %q (%s order): stored blob is not the canonical JSON", name, in.name)
		}
	}
}
