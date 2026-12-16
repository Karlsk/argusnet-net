package graph

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

func TestPGMemoryGraph_BasicCRUDAndLifecycle(t *testing.T) {
	ctx := context.Background()
	g, err := NewPGMemoryGraph(ctx, nil, 0)
	if err != nil {
		t.Fatalf("NewPGMemoryGraph() unexpected error: %v", err)
	}

	if err := g.Ping(ctx); err != nil {
		t.Fatalf("Ping() unexpected error: %v", err)
	}
	if err := g.EnsureIndexes(ctx, []string{"Resource", "Device"}); err != nil {
		t.Fatalf("EnsureIndexes() unexpected error: %v", err)
	}
	if cypher, params := g.BuildCypher("create", "default", nil, nil, nil); cypher != "" || params != nil {
		t.Fatalf("BuildCypher() = (%q, %v), want empty", cypher, params)
	}

	// Query 遗留 Cypher 入口必须返回明确哨兵错误
	if _, err := g.Query(ctx, "default", "MATCH (n) RETURN n", nil); !errors.Is(err, ErrCypherUnsupportedInPGMemory) {
		t.Fatalf("Query() error = %v, want ErrCypherUnsupportedInPGMemory", err)
	}

	// 空库查询语义
	if got, err := g.GetNodeByURI(ctx, "default", "device:missing"); err != nil || got != nil {
		t.Fatalf("GetNodeByURI(missing) = (%v, %v), want (nil, nil)", got, err)
	}
	if nodes, total, err := g.ListNodes(ctx, "default", "Device", 0, 10); err != nil || total != 0 || len(nodes) != 0 {
		t.Fatalf("ListNodes(empty) = (%d, %d, %v), want (0, 0, nil)", len(nodes), total, err)
	}
	if edges, err := g.GetNeighbors(ctx, "default", "device:missing", nil, ""); err != nil || len(edges) != 0 {
		t.Fatalf("GetNeighbors(empty) = (%d, %v), want (0, nil)", len(edges), err)
	}
	if fg, err := g.GetFullGraph(ctx, "default"); err != nil || len(fg.Nodes) != 0 || len(fg.Relations) != 0 {
		t.Fatalf("GetFullGraph(empty) = (%+v, %v), want empty", fg, err)
	}
	if has, err := g.HasDB(ctx, "default"); err != nil || has {
		t.Fatalf("HasDB(empty) = (%v, %v), want (false, nil)", has, err)
	}

	// BulkCreate 多标签节点与关系
	nodes := []assembler.Node{
		{Labels: []string{"Resource", "Device"}, URI: "device:R2", Props: map[string]any{"hostname": "R2", "asn": 65002}},
		{Labels: []string{"Resource", "Device"}, URI: "device:R1", Props: map[string]any{"hostname": "R1", "asn": 65001}},
		{Labels: []string{"Resource", "Interface"}, URI: "iface:R1_GE0", Props: map[string]any{"speed": 10000}},
		{Labels: []string{"Resource", "Interface"}, URI: "iface:R2_GE0", Props: map[string]any{"speed": 10000}},
	}
	rels := []assembler.Relation{
		{Type: "HAS_INTERFACE", From: "device:R1", To: "iface:R1_GE0", Props: map[string]any{"slot": 0}},
		{Type: "HAS_INTERFACE", From: "device:R2", To: "iface:R2_GE0", Props: map[string]any{"slot": 0}},
		{Type: "CONNECTED_TO", From: "iface:R1_GE0", To: "iface:R2_GE0", Props: map[string]any{"latency_ms": 2}},
	}
	if err := g.BulkCreate(ctx, "default", nodes, rels); err != nil {
		t.Fatalf("BulkCreate() error: %v", err)
	}

	// HasDB & ListDBs
	if has, err := g.HasDB(ctx, "default"); err != nil || !has {
		t.Fatalf("HasDB(default) = (%v, %v), want (true, nil)", has, err)
	}
	dbs, err := g.ListDBs(ctx)
	if err != nil || len(dbs) != 1 || dbs[0] != "default" {
		t.Fatalf("ListDBs() = (%v, %v), want [default]", dbs, err)
	}

	// GetNodeByURI 精确查找
	n1, err := g.GetNodeByURI(ctx, "default", "device:R1")
	if err != nil || n1 == nil {
		t.Fatalf("GetNodeByURI(device:R1) = (%v, %v), want non-nil", n1, err)
	}
	if n1.URI != "device:R1" || n1.Props["hostname"] != "R1" || len(n1.Labels) != 2 {
		t.Fatalf("unexpected node: %+v", n1)
	}

	// ListNodes：多标签父类查询 + URI 升序 + limit <= 0 全量不截断 + 分页
	resAll, total, err := g.ListNodes(ctx, "default", "Resource", 0, 0)
	if err != nil || total != 4 || len(resAll) != 4 {
		t.Fatalf("ListNodes(Resource, limit=0) = (%d, %d, %v), want (4, 4, nil)", len(resAll), total, err)
	}
	if resAll[0].URI != "device:R1" || resAll[1].URI != "device:R2" || resAll[2].URI != "iface:R1_GE0" || resAll[3].URI != "iface:R2_GE0" {
		t.Fatalf("ListNodes not sorted by URI ascending: %+v", resAll)
	}

	// limit < 0 同样返回全量（配合 offset）
	resFromOffset, total, err := g.ListNodes(ctx, "default", "Resource", 2, -1)
	if err != nil || total != 4 || len(resFromOffset) != 2 || resFromOffset[0].URI != "iface:R1_GE0" {
		t.Fatalf("ListNodes(offset=2, limit=-1) = (%d, %d, %v), want len=2 total=4", len(resFromOffset), total, err)
	}

	// 分页查询 + offset 越界
	devPage, devTotal, err := g.ListNodes(ctx, "default", "Device", 0, 1)
	if err != nil || devTotal != 2 || len(devPage) != 1 || devPage[0].URI != "device:R1" {
		t.Fatalf("ListNodes(Device, 0, 1) = (%d, %d, %v), want len=1 total=2", len(devPage), devTotal, err)
	}
	emptyPage, devTotal, err := g.ListNodes(ctx, "default", "Device", 10, 5)
	if err != nil || devTotal != 2 || len(emptyPage) != 0 {
		t.Fatalf("ListNodes(offset>total) = (%d, %d, %v), want len=0 total=2", len(emptyPage), devTotal, err)
	}

	// 空 label 返回全量节点
	allNoLabel, allTotal, err := g.ListNodes(ctx, "default", "", -5, 0)
	if err != nil || allTotal != 4 || len(allNoLabel) != 4 {
		t.Fatalf("ListNodes(label='') = (%d, %d, %v), want (4, 4, nil)", len(allNoLabel), allTotal, err)
	}

	// GetNeighbors: OUT / IN / BOTH / 默认空方向 / relTypes 过滤
	outEdges, err := g.GetNeighbors(ctx, "default", "iface:R1_GE0", nil, DirectionOut)
	if err != nil || len(outEdges) != 1 || outEdges[0].Direction != DirectionOut || outEdges[0].Peer.URI != "iface:R2_GE0" {
		t.Fatalf("GetNeighbors(OUT) = (%+v, %v), want 1 OUT edge to iface:R2_GE0", outEdges, err)
	}
	inEdges, err := g.GetNeighbors(ctx, "default", "iface:R1_GE0", nil, DirectionIn)
	if err != nil || len(inEdges) != 1 || inEdges[0].Direction != DirectionIn || inEdges[0].Peer.URI != "device:R1" {
		t.Fatalf("GetNeighbors(IN) = (%+v, %v), want 1 IN edge from device:R1", inEdges, err)
	}
	bothEdges, err := g.GetNeighbors(ctx, "default", "iface:R1_GE0", nil, "")
	if err != nil || len(bothEdges) != 2 {
		t.Fatalf("GetNeighbors(default BOTH) = (%+v, %v), want 2 edges", bothEdges, err)
	}
	filteredEdges, err := g.GetNeighbors(ctx, "default", "iface:R1_GE0", []string{"CONNECTED_TO"}, DirectionBoth)
	if err != nil || len(filteredEdges) != 1 || filteredEdges[0].RelType != "CONNECTED_TO" {
		t.Fatalf("GetNeighbors(filtered) = (%+v, %v), want 1 CONNECTED_TO edge", filteredEdges, err)
	}

	// GetFullGraph
	fg, err := g.GetFullGraph(ctx, "default")
	if err != nil || len(fg.Nodes) != 4 || len(fg.Relations) != 3 {
		t.Fatalf("GetFullGraph() = (nodes=%d, rels=%d, err=%v), want (4, 3, nil)", len(fg.Nodes), len(fg.Relations), err)
	}

	// DeleteRelations 仅删关系不删节点
	if err := g.DeleteRelations(ctx, "default", []assembler.Relation{
		{Type: "CONNECTED_TO", From: "iface:R1_GE0", To: "iface:R2_GE0"},
	}); err != nil {
		t.Fatalf("DeleteRelations() error: %v", err)
	}
	fgAfterDelRel, _ := g.GetFullGraph(ctx, "default")
	if len(fgAfterDelRel.Nodes) != 4 || len(fgAfterDelRel.Relations) != 2 {
		t.Fatalf("after DeleteRelations: nodes=%d rels=%d, want 4/2", len(fgAfterDelRel.Nodes), len(fgAfterDelRel.Relations))
	}

	// ClearDB
	if err := g.ClearDB(ctx, "default"); err != nil {
		t.Fatalf("ClearDB() error: %v", err)
	}
	if has, _ := g.HasDB(ctx, "default"); has {
		t.Fatal("HasDB(default) should be false after ClearDB")
	}

	if err := g.Close(); err != nil {
		t.Fatalf("Close() unexpected error: %v", err)
	}
}

// TestPGMemoryGraph_UpsertMerge 验证 Spec §8 #1: Upsert 属性增量合并 (jsonb || 等价)。
func TestPGMemoryGraph_UpsertMerge(t *testing.T) {
	ctx := context.Background()
	g, err := NewPGMemoryGraph(ctx, nil, 5)
	if err != nil {
		t.Fatalf("NewPGMemoryGraph() error: %v", err)
	}

	// 初始写入
	err = g.BulkCreate(ctx, "default",
		[]assembler.Node{
			{Labels: []string{"Resource", "Device"}, URI: "device:PE1", Props: map[string]any{
				"hostname": "PE-1",
				"vendor":   "Huawei",
				"ports":    48,
			}},
			{Labels: []string{"Resource", "Interface"}, URI: "iface:PE1_GE0", Props: map[string]any{"status": "Up"}},
		},
		[]assembler.Relation{
			{Type: "HAS_INTERFACE", From: "device:PE1", To: "iface:PE1_GE0", Props: map[string]any{"slot": 0, "mtu": 1500}},
		},
	)
	if err != nil {
		t.Fatalf("BulkCreate() error: %v", err)
	}

	// 增量 Upsert：仅更新部分属性并新增属性，旧属性应完好保留
	err = g.Upsert(ctx, "default",
		[]assembler.Node{
			{Labels: []string{"Resource", "Router"}, URI: "device:PE1", Props: map[string]any{
				"vendor":   "Huawei-VRPv8",
				"location": "Beijing",
			}},
			{Labels: []string{"Resource", "Device"}, URI: "device:PE2", Props: map[string]any{"hostname": "PE-2"}},
		},
		[]assembler.Relation{
			{Type: "HAS_INTERFACE", From: "device:PE1", To: "iface:PE1_GE0", Props: map[string]any{"mtu": 9000, "desc": "uplink"}},
		},
	)
	if err != nil {
		t.Fatalf("Upsert() error: %v", err)
	}

	pe1, err := g.GetNodeByURI(ctx, "default", "device:PE1")
	if err != nil || pe1 == nil {
		t.Fatalf("GetNodeByURI(device:PE1) = (%v, %v)", pe1, err)
	}
	if pe1.Props["hostname"] != "PE-1" {
		t.Errorf("old prop hostname lost: got %v, want PE-1", pe1.Props["hostname"])
	}
	if pe1.Props["ports"] != 48 {
		t.Errorf("old prop ports lost: got %v, want 48", pe1.Props["ports"])
	}
	if pe1.Props["vendor"] != "Huawei-VRPv8" {
		t.Errorf("updated prop vendor = %v, want Huawei-VRPv8", pe1.Props["vendor"])
	}
	if pe1.Props["location"] != "Beijing" {
		t.Errorf("added prop location = %v, want Beijing", pe1.Props["location"])
	}

	// 标签更新后 byLabel 倒排索引同步更新
	routers, rTotal, _ := g.ListNodes(ctx, "default", "Router", 0, 0)
	if rTotal != 1 || routers[0].URI != "device:PE1" {
		t.Errorf("ListNodes(Router) = (%d, %+v), want device:PE1", rTotal, routers)
	}
	devices, dTotal, _ := g.ListNodes(ctx, "default", "Device", 0, 0)
	if dTotal != 1 || devices[0].URI != "device:PE2" {
		t.Errorf("ListNodes(Device) = (%d, %+v), want only device:PE2", dTotal, devices)
	}

	// 关系属性增量合并
	neighbors, err := g.GetNeighbors(ctx, "default", "device:PE1", []string{"HAS_INTERFACE"}, DirectionOut)
	if err != nil || len(neighbors) != 1 {
		t.Fatalf("GetNeighbors() = (%+v, %v)", neighbors, err)
	}
	if neighbors[0].RelProps["slot"] != 0 || neighbors[0].RelProps["mtu"] != 9000 || neighbors[0].RelProps["desc"] != "uplink" {
		t.Errorf("relation props not merged properly: %+v", neighbors[0].RelProps)
	}
}

// TestPGMemoryGraph_DeleteByURIsCascade 验证 Spec §8 #2: 删除节点后 outEdges/inEdges 无残留悬空边。
func TestPGMemoryGraph_DeleteByURIsCascade(t *testing.T) {
	ctx := context.Background()
	g, err := NewPGMemoryGraph(ctx, nil, 5)
	if err != nil {
		t.Fatalf("NewPGMemoryGraph() error: %v", err)
	}

	err = g.BulkCreate(ctx, "default",
		[]assembler.Node{
			{Labels: []string{"Device"}, URI: "device:A"},
			{Labels: []string{"Device"}, URI: "device:B"},
			{Labels: []string{"Device"}, URI: "device:C"},
		},
		[]assembler.Relation{
			{Type: "LINK", From: "device:A", To: "device:B"},
			{Type: "LINK", From: "device:B", To: "device:C"},
			{Type: "BACKUP", From: "device:C", To: "device:B"},
			{Type: "LINK", From: "device:A", To: "device:C"},
		},
	)
	if err != nil {
		t.Fatalf("BulkCreate() error: %v", err)
	}

	if err := g.DeleteByURIs(ctx, "default", []string{"device:B", "device:NONEXISTENT"}); err != nil {
		t.Fatalf("DeleteByURIs() error: %v", err)
	}

	// 节点 B 已删，A 和 C 保留，仅剩 A->C 一条边
	fg, err := g.GetFullGraph(ctx, "default")
	if err != nil {
		t.Fatalf("GetFullGraph() error: %v", err)
	}
	if len(fg.Nodes) != 2 || len(fg.Relations) != 1 {
		t.Fatalf("after DeleteByURIs: nodes=%d rels=%d, want 2/1", len(fg.Nodes), len(fg.Relations))
	}
	if fg.Relations[0].From != "device:A" || fg.Relations[0].To != "device:C" {
		t.Fatalf("unexpected remaining relation: %+v", fg.Relations[0])
	}

	// 直接验证内部 outEdges / inEdges 无残留悬空边
	pgMem := g.(*pgMemoryGraph)
	pgMem.mu.RLock()
	mdb := pgMem.dbs["default"]
	if len(mdb.outEdges["device:B"]) != 0 || len(mdb.inEdges["device:B"]) != 0 {
		t.Errorf("device:B still has entries in outEdges/inEdges")
	}
	for from, m := range mdb.outEdges {
		for k := range m {
			if k.From == "device:B" || k.To == "device:B" {
				t.Errorf("dangling outEdge in %s: %+v", from, k)
			}
		}
	}
	for to, m := range mdb.inEdges {
		for k := range m {
			if k.From == "device:B" || k.To == "device:B" {
				t.Errorf("dangling inEdge in %s: %+v", to, k)
			}
		}
	}
	pgMem.mu.RUnlock()
}

func TestPGMemoryGraph_CloneDBAndIsolation(t *testing.T) {
	ctx := context.Background()
	g, err := NewPGMemoryGraph(ctx, nil, 5)
	if err != nil {
		t.Fatalf("NewPGMemoryGraph() error: %v", err)
	}

	err = g.BulkCreate(ctx, "default",
		[]assembler.Node{
			{Labels: []string{"Resource", "Device"}, URI: "device:1", Props: map[string]any{"status": "Active"}},
			{Labels: []string{"Resource", "Device"}, URI: "device:2", Props: map[string]any{"status": "Active"}},
		},
		[]assembler.Relation{
			{Type: "LINK", From: "device:1", To: "device:2", Props: map[string]any{"bw": 100}},
		},
	)
	if err != nil {
		t.Fatalf("BulkCreate() error: %v", err)
	}

	if err := g.CloneDB(ctx, "default", "snap-1"); err != nil {
		t.Fatalf("CloneDB() error: %v", err)
	}

	// 修改 default 不影响 snap-1
	if err := g.Upsert(ctx, "default",
		[]assembler.Node{{Labels: []string{"Resource", "Device"}, URI: "device:1", Props: map[string]any{"status": "Down"}}},
		nil,
	); err != nil {
		t.Fatalf("Upsert() error: %v", err)
	}

	// 自克隆 (from == to) 必须是安全 no-op，不能清空源库
	if err := g.CloneDB(ctx, "default", "default"); err != nil {
		t.Fatalf("CloneDB(self) error: %v", err)
	}
	selfNode, err := g.GetNodeByURI(ctx, "default", "device:1")
	if err != nil || selfNode == nil || selfNode.Props["status"] != "Down" {
		t.Fatalf("CloneDB(self) corrupted default db: %+v, err=%v", selfNode, err)
	}

	snapNode, err := g.GetNodeByURI(ctx, "snap-1", "device:1")
	if err != nil || snapNode == nil || snapNode.Props["status"] != "Active" {
		t.Fatalf("snap-1 node mutated unexpectedly: %+v, err=%v", snapNode, err)
	}
}

// TestPGMemoryGraph_DiffDBs 验证属性级 Diff（含数值归一化与关系属性变更）。
func TestPGMemoryGraph_DiffDBs(t *testing.T) {
	ctx := context.Background()
	g, err := NewPGMemoryGraph(ctx, nil, 5)
	if err != nil {
		t.Fatalf("NewPGMemoryGraph() error: %v", err)
	}

	err = g.BulkCreate(ctx, "dbA",
		[]assembler.Node{
			{Labels: []string{"Resource", "Device"}, URI: "device:1", Props: map[string]any{
				"hostname": "R1",
				"ports":    int(48),
				"asn":      int64(65001),
				"hops":     []string{"10.0.0.1", "10.0.0.2"},
				"meta":     map[string]any{"weight": int(10), "tags": []string{"core"}},
				"old_only": "gone",
				"_db":      "dbA",
			}},
			{Labels: []string{"Resource", "Device"}, URI: "device:2", Props: map[string]any{"hostname": "R2"}},
		},
		[]assembler.Relation{
			{Type: "LINK", From: "device:1", To: "device:2", Props: map[string]any{"bw": int(1000), "old_rel": true}},
			{Type: "BACKUP", From: "device:2", To: "device:1"},
		},
	)
	if err != nil {
		t.Fatalf("BulkCreate(dbA) error: %v", err)
	}

	err = g.BulkCreate(ctx, "dbB",
		[]assembler.Node{
			{Labels: []string{"Resource", "Device"}, URI: "device:1", Props: map[string]any{
				"hostname": "R1-renamed",
				"ports":    float64(48.0),    // JSONB 重载后整数变 float64，不应触发假 Diff
				"asn":      float64(65001.0), // 同上
				"hops":     []any{"10.0.0.1", "10.0.0.2"},
				"meta":     map[string]any{"weight": float64(10), "tags": []any{"core"}},
				"new_only": "added",
				"_db":      "dbB",
			}},
			{Labels: []string{"Resource", "Device"}, URI: "device:3", Props: map[string]any{"hostname": "R3"}},
		},
		[]assembler.Relation{
			{Type: "LINK", From: "device:1", To: "device:2", Props: map[string]any{"bw": float64(1000.0), "new_rel": "ok"}},
			{Type: "LINK", From: "device:1", To: "device:3", Props: map[string]any{"bw": 100}},
		},
	)
	if err != nil {
		t.Fatalf("BulkCreate(dbB) error: %v", err)
	}

	diff, err := g.DiffDBs(ctx, "dbA", "dbB")
	if err != nil {
		t.Fatalf("DiffDBs() error: %v", err)
	}

	if len(diff.AddedNodes) != 1 || diff.AddedNodes[0].URI != "device:3" {
		t.Errorf("AddedNodes = %+v, want [device:3]", diff.AddedNodes)
	}
	if len(diff.RemovedNodes) != 1 || diff.RemovedNodes[0].URI != "device:2" {
		t.Errorf("RemovedNodes = %+v, want [device:2]", diff.RemovedNodes)
	}
	if len(diff.ChangedNodes) != 1 {
		t.Fatalf("ChangedNodes = %+v, want 1", diff.ChangedNodes)
	}
	cn := diff.ChangedNodes[0]
	if cn.URI != "device:1" || cn.Label != "Device" {
		t.Errorf("ChangedNodes[0] = (%s, %s), want (device:1, Device)", cn.URI, cn.Label)
	}
	if cn.AddedFields["new_only"] != "added" || len(cn.AddedFields) != 1 {
		t.Errorf("ChangedNodes[0].AddedFields = %+v, want {new_only: added}", cn.AddedFields)
	}
	if cn.RemovedFields["old_only"] != "gone" || len(cn.RemovedFields) != 1 {
		t.Errorf("ChangedNodes[0].RemovedFields = %+v, want {old_only: gone}", cn.RemovedFields)
	}
	// ports 和 asn 数值归一化后相等，ModifiedFields 仅包含 hostname
	if len(cn.ModifiedFields) != 1 || cn.ModifiedFields["hostname"].Old != "R1" || cn.ModifiedFields["hostname"].New != "R1-renamed" {
		t.Errorf("ChangedNodes[0].ModifiedFields = %+v, want only hostname", cn.ModifiedFields)
	}

	// 关系变更检测
	if len(diff.AddedRels) != 1 || diff.AddedRels[0].To != "device:3" {
		t.Errorf("AddedRels = %+v, want LINK 1->3", diff.AddedRels)
	}
	if len(diff.RemovedRels) != 1 || diff.RemovedRels[0].Type != "BACKUP" {
		t.Errorf("RemovedRels = %+v, want BACKUP 2->1", diff.RemovedRels)
	}
	if len(diff.ChangedRels) != 1 {
		t.Fatalf("ChangedRels = %+v, want 1", diff.ChangedRels)
	}
	cr := diff.ChangedRels[0]
	if cr.Type != "LINK" || cr.From != "device:1" || cr.To != "device:2" {
		t.Errorf("ChangedRels[0] = %+v", cr)
	}
	if len(cr.ModifiedFields) != 0 || cr.AddedFields["new_rel"] != "ok" || cr.RemovedFields["old_rel"] != true {
		t.Errorf("ChangedRels[0] fields mismatch: added=%+v removed=%+v mod=%+v", cr.AddedFields, cr.RemovedFields, cr.ModifiedFields)
	}
}

// TestPGMemoryGraph_DiffDBs1000NodesPerf 验证 Spec §8 #3: 1000 节点图 Diff 准确且耗时 < 5ms。
func TestPGMemoryGraph_DiffDBs1000NodesPerf(t *testing.T) {
	ctx := context.Background()
	g, err := NewPGMemoryGraph(ctx, nil, 5)
	if err != nil {
		t.Fatalf("NewPGMemoryGraph() error: %v", err)
	}

	const totalNodes = 1000
	nodesA := make([]assembler.Node, 0, totalNodes)
	relsA := make([]assembler.Relation, 0, totalNodes-1)
	for i := 0; i < totalNodes; i++ {
		uri := fmt.Sprintf("device:%04d", i)
		nodesA = append(nodesA, assembler.Node{
			Labels: []string{"Resource", "Device"},
			URI:    uri,
			Props:  map[string]any{"hostname": fmt.Sprintf("R-%04d", i), "cpu": i % 100, "role": "edge"},
		})
		if i > 0 {
			relsA = append(relsA, assembler.Relation{
				Type:  "CONNECTED_TO",
				From:  fmt.Sprintf("device:%04d", i-1),
				To:    uri,
				Props: map[string]any{"cost": 10},
			})
		}
	}

	if err := g.BulkCreate(ctx, "snapA", nodesA, relsA); err != nil {
		t.Fatalf("BulkCreate(snapA) error: %v", err)
	}
	if err := g.CloneDB(ctx, "snapA", "snapB"); err != nil {
		t.Fatalf("CloneDB() error: %v", err)
	}

	// 修改 50 个节点属性、20 条边属性、新增 10 个节点、删除 10 个节点
	modNodes := make([]assembler.Node, 0, 60)
	for i := 10; i < 60; i++ {
		modNodes = append(modNodes, assembler.Node{
			Labels: []string{"Resource", "Device"},
			URI:    fmt.Sprintf("device:%04d", i),
			Props:  map[string]any{"role": "core"},
		})
	}
	for i := totalNodes; i < totalNodes+10; i++ {
		modNodes = append(modNodes, assembler.Node{
			Labels: []string{"Resource", "Device"},
			URI:    fmt.Sprintf("device:%04d", i),
			Props:  map[string]any{"hostname": fmt.Sprintf("R-%04d", i)},
		})
	}
	modRels := make([]assembler.Relation, 0, 20)
	for i := 100; i < 120; i++ {
		modRels = append(modRels, assembler.Relation{
			Type:  "CONNECTED_TO",
			From:  fmt.Sprintf("device:%04d", i-1),
			To:    fmt.Sprintf("device:%04d", i),
			Props: map[string]any{"cost": 20},
		})
	}
	if err := g.Upsert(ctx, "snapB", modNodes, modRels); err != nil {
		t.Fatalf("Upsert(snapB) error: %v", err)
	}
	delURIs := make([]string, 0, 10)
	for i := 0; i < 10; i++ {
		delURIs = append(delURIs, fmt.Sprintf("device:%04d", i))
	}
	if err := g.DeleteByURIs(ctx, "snapB", delURIs); err != nil {
		t.Fatalf("DeleteByURIs(snapB) error: %v", err)
	}

	start := time.Now()
	diff, err := g.DiffDBs(ctx, "snapA", "snapB")
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("DiffDBs() error: %v", err)
	}

	if len(diff.AddedNodes) != 10 || len(diff.RemovedNodes) != 10 || len(diff.ChangedNodes) != 50 || len(diff.ChangedRels) != 20 {
		t.Fatalf("DiffDBs counts = (addedN=%d removedN=%d changedN=%d changedR=%d), want (10, 10, 50, 20)",
			len(diff.AddedNodes), len(diff.RemovedNodes), len(diff.ChangedNodes), len(diff.ChangedRels))
	}
	t.Logf("DiffDBs(1000 nodes) elapsed: %v (race=%v)", elapsed, raceDetectorEnabled)
	if !raceDetectorEnabled && elapsed >= 5*time.Millisecond {
		t.Errorf("DiffDBs(1000 nodes) elapsed %v >= 5ms target", elapsed)
	}
}

func BenchmarkPGMemoryGraph_DiffDBs1000Nodes(b *testing.B) {
	ctx := context.Background()
	g, err := NewPGMemoryGraph(ctx, nil, 5)
	if err != nil {
		b.Fatalf("NewPGMemoryGraph() error: %v", err)
	}

	const totalNodes = 1000
	nodesA := make([]assembler.Node, 0, totalNodes)
	relsA := make([]assembler.Relation, 0, totalNodes-1)
	for i := 0; i < totalNodes; i++ {
		uri := fmt.Sprintf("device:%04d", i)
		nodesA = append(nodesA, assembler.Node{
			Labels: []string{"Resource", "Device"},
			URI:    uri,
			Props:  map[string]any{"hostname": fmt.Sprintf("R-%04d", i), "cpu": i % 100, "role": "edge"},
		})
		if i > 0 {
			relsA = append(relsA, assembler.Relation{
				Type:  "CONNECTED_TO",
				From:  fmt.Sprintf("device:%04d", i-1),
				To:    uri,
				Props: map[string]any{"cost": 10},
			})
		}
	}
	if err := g.BulkCreate(ctx, "snapA", nodesA, relsA); err != nil {
		b.Fatalf("BulkCreate(snapA) error: %v", err)
	}
	if err := g.CloneDB(ctx, "snapA", "snapB"); err != nil {
		b.Fatalf("CloneDB() error: %v", err)
	}
	modNodes := make([]assembler.Node, 0, 50)
	for i := 10; i < 60; i++ {
		modNodes = append(modNodes, assembler.Node{
			Labels: []string{"Resource", "Device"},
			URI:    fmt.Sprintf("device:%04d", i),
			Props:  map[string]any{"role": "core"},
		})
	}
	if err := g.Upsert(ctx, "snapB", modNodes, nil); err != nil {
		b.Fatalf("Upsert(snapB) error: %v", err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := g.DiffDBs(ctx, "snapA", "snapB"); err != nil {
			b.Fatalf("DiffDBs() error: %v", err)
		}
	}
}

func TestPGMemoryGraph_CopyOnReadIsolation(t *testing.T) {
	ctx := context.Background()
	g, err := NewPGMemoryGraph(ctx, nil, 5)
	if err != nil {
		t.Fatalf("NewPGMemoryGraph() error: %v", err)
	}

	inProps := map[string]any{"hostname": "R1"}
	inRelProps := map[string]any{"weight": 1}
	err = g.BulkCreate(ctx, "default",
		[]assembler.Node{
			{Labels: []string{"Resource", "Device"}, URI: "device:1", Props: inProps},
			{Labels: []string{"Resource", "Device"}, URI: "device:2", Props: map[string]any{"hostname": "R2"}},
		},
		[]assembler.Relation{
			{Type: "LINK", From: "device:1", To: "device:2", Props: inRelProps},
		},
	)
	if err != nil {
		t.Fatalf("BulkCreate() error: %v", err)
	}

	// 写入后篡改入参 map 不应影响内部状态
	inProps["hostname"] = "CORRUPTED"
	inRelProps["weight"] = 999

	// 读取后篡改返回 Props/Labels 不应影响内部状态
	n, _ := g.GetNodeByURI(ctx, "default", "device:1")
	n.Props["hostname"] = "MUTATED_BY_READER"
	n.Labels[0] = "MUTATED_LABEL"

	neighbors, _ := g.GetNeighbors(ctx, "default", "device:1", nil, DirectionOut)
	neighbors[0].RelProps["weight"] = 777
	neighbors[0].Peer.Props["hostname"] = "MUTATED_PEER"

	// 再次读取验证内部数据完好
	nCheck, _ := g.GetNodeByURI(ctx, "default", "device:1")
	if nCheck.Props["hostname"] != "R1" || nCheck.Labels[0] != "Resource" {
		t.Fatalf("internal node corrupted by mutation: %+v", nCheck)
	}
	nbCheck, _ := g.GetNeighbors(ctx, "default", "device:1", nil, DirectionOut)
	if nbCheck[0].RelProps["weight"] != 1 || nbCheck[0].Peer.Props["hostname"] != "R2" {
		t.Fatalf("internal relation/peer corrupted by mutation: %+v", nbCheck[0])
	}
}

// TestPGMemoryGraph_ConcurrentReadWriteRace 验证 Spec §8 #4: 50 协程并发读 + 定时写零竞态报警。
func TestPGMemoryGraph_ConcurrentReadWriteRace(t *testing.T) {
	ctx := context.Background()
	g, err := NewPGMemoryGraph(ctx, nil, 5)
	if err != nil {
		t.Fatalf("NewPGMemoryGraph() error: %v", err)
	}

	initNodes := make([]assembler.Node, 0, 20)
	initRels := make([]assembler.Relation, 0, 19)
	for i := 0; i < 20; i++ {
		initNodes = append(initNodes, assembler.Node{
			Labels: []string{"Resource", "Device"},
			URI:    fmt.Sprintf("device:%d", i),
			Props:  map[string]any{"ver": 0},
		})
		if i > 0 {
			initRels = append(initRels, assembler.Relation{
				Type:  "LINK",
				From:  fmt.Sprintf("device:%d", i-1),
				To:    fmt.Sprintf("device:%d", i),
				Props: map[string]any{"ver": 0},
			})
		}
	}
	if err := g.BulkCreate(ctx, "default", initNodes, initRels); err != nil {
		t.Fatalf("BulkCreate() error: %v", err)
	}
	if err := g.CloneDB(ctx, "default", "snap-base"); err != nil {
		t.Fatalf("CloneDB() error: %v", err)
	}

	stopCh := make(chan struct{})
	var wg sync.WaitGroup

	// 50 个并发读协程
	for r := 0; r < 50; r++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			targetURI := fmt.Sprintf("device:%d", id%20)
			for {
				select {
				case <-stopCh:
					return
				default:
					if n, err := g.GetNodeByURI(ctx, "default", targetURI); err == nil && n != nil {
						// 故意写入返回的 Props 副本，验证无竞态
						n.Props["local_tmp"] = id
					}
					_, _, _ = g.ListNodes(ctx, "default", "Resource", 0, 10)
					_, _ = g.GetNeighbors(ctx, "default", targetURI, nil, DirectionBoth)
					_, _ = g.GetFullGraph(ctx, "default")
					_, _ = g.DiffDBs(ctx, "snap-base", "default")
					_, _ = g.HasDB(ctx, "default")
					_, _ = g.ListDBs(ctx)
				}
			}
		}(r)
	}

	// 定时写协程
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 1; i <= 25; i++ {
			_ = g.Upsert(ctx, "default",
				[]assembler.Node{{Labels: []string{"Resource", "Device"}, URI: fmt.Sprintf("device:%d", i%20), Props: map[string]any{"ver": i}}},
				[]assembler.Relation{{Type: "LINK", From: "device:0", To: "device:1", Props: map[string]any{"ver": i}}},
			)
			if i%5 == 0 {
				_ = g.CloneDB(ctx, "default", "snap-tmp")
			}
			time.Sleep(2 * time.Millisecond)
		}
		close(stopCh)
	}()

	wg.Wait()
}

func TestPGMemoryGraph_LRUEvictionLocked(t *testing.T) {
	ctx := context.Background()
	g, err := NewPGMemoryGraph(ctx, nil, 2)
	if err != nil {
		t.Fatalf("NewPGMemoryGraph() error: %v", err)
	}
	pgMem := g.(*pgMemoryGraph)

	for _, name := range []string{"default", "snap-1", "snap-2", "snap-3"} {
		if err := g.BulkCreate(ctx, name, []assembler.Node{{Labels: []string{"Device"}, URI: "device:" + name}}, nil); err != nil {
			t.Fatalf("BulkCreate(%s) error: %v", name, err)
		}
	}

	// 显式设置访问时间，验证 evictLRULocked 保留 default 与最近使用的 2 个快照
	now := time.Now()
	pgMem.lruMu.Lock()
	pgMem.lastAccess["snap-1"] = now.Add(-3 * time.Minute)
	pgMem.lastAccess["snap-2"] = now.Add(-1 * time.Minute)
	pgMem.lastAccess["snap-3"] = now
	pgMem.lruMu.Unlock()

	pgMem.mu.Lock()
	pgMem.evictLRULocked("snap-3")
	pgMem.mu.Unlock()

	pgMem.mu.RLock()
	defer pgMem.mu.RUnlock()
	if _, ok := pgMem.dbs["default"]; !ok {
		t.Error("default DB must never be evicted")
	}
	if _, ok := pgMem.dbs["snap-1"]; ok {
		t.Error("oldest snapshot snap-1 should have been evicted")
	}
	if _, ok := pgMem.dbs["snap-2"]; !ok {
		t.Error("snap-2 should remain resident")
	}
	if _, ok := pgMem.dbs["snap-3"]; !ok {
		t.Error("excluded snap-3 should remain resident")
	}
}

// ---------------------------------------------------------------------------
// Fake pgStore — 无 Docker 验证 PG17 事务先提交再改内存、预热、懒加载与 LRU 重载
// ---------------------------------------------------------------------------

type fakeRow struct {
	scanFn func(dest ...any) error
}

func (r *fakeRow) Scan(dest ...any) error { return r.scanFn(dest...) }

type fakeRows struct {
	data   [][]any
	idx    int
	err    error
	closed bool
}

func (r *fakeRows) Close()                                       { r.closed = true }
func (r *fakeRows) Err() error                                   { return r.err }
func (r *fakeRows) CommandTag() pgconn.CommandTag                { return pgconn.CommandTag{} }
func (r *fakeRows) FieldDescriptions() []pgconn.FieldDescription { return nil }
func (r *fakeRows) Next() bool {
	if r.idx < len(r.data) {
		r.idx++
		return true
	}
	return false
}
func (r *fakeRows) Scan(dest ...any) error {
	row := r.data[r.idx-1]
	for i := range dest {
		switch d := dest[i].(type) {
		case *string:
			*d = row[i].(string)
		case *[]string:
			*d = row[i].([]string)
		case *[]byte:
			*d = row[i].([]byte)
		case *bool:
			*d = row[i].(bool)
		}
	}
	return nil
}
func (r *fakeRows) Values() ([]any, error) { return nil, nil }
func (r *fakeRows) RawValues() [][]byte    { return nil }
func (r *fakeRows) Conn() *pgx.Conn        { return nil }

type fakePGTx struct {
	execCalls    []string
	copyTables   []string
	execErr      error
	copyErr      error
	commitErr    error
	committed    bool
	rolledBack   bool
	onCommit     func()
	copyPayloads map[string][][]any
}

func (t *fakePGTx) Exec(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
	t.execCalls = append(t.execCalls, sql)
	if t.execErr != nil {
		return pgconn.CommandTag{}, t.execErr
	}
	return pgconn.CommandTag{}, nil
}

func (t *fakePGTx) CopyFrom(_ context.Context, tableName pgx.Identifier, _ []string, rowSrc pgx.CopyFromSource) (int64, error) {
	tbl := tableName.Sanitize()
	t.copyTables = append(t.copyTables, tbl)
	if t.copyErr != nil {
		return 0, t.copyErr
	}
	var count int64
	for rowSrc.Next() {
		vals, err := rowSrc.Values()
		if err != nil {
			return count, err
		}
		if t.copyPayloads != nil {
			t.copyPayloads[tbl] = append(t.copyPayloads[tbl], vals)
		}
		count++
	}
	return count, rowSrc.Err()
}

func (t *fakePGTx) Commit(_ context.Context) error {
	if t.commitErr != nil {
		return t.commitErr
	}
	t.committed = true
	if t.onCommit != nil {
		t.onCommit()
	}
	return nil
}

func (t *fakePGTx) Rollback(_ context.Context) error {
	t.rolledBack = true
	return nil
}

type fakePGStore struct {
	pingErr   error
	beginErr  error
	tx        *fakePGTx
	nodesByDB map[string][][]any
	relsByDB  map[string][][]any
	dbs       []string
	hasDBMap  map[string]bool
	queryErr  error
	hasDBErr  error
}

func (s *fakePGStore) Ping(_ context.Context) error { return s.pingErr }

func (s *fakePGStore) Begin(_ context.Context) (pgTx, error) {
	if s.beginErr != nil {
		return nil, s.beginErr
	}
	if s.tx != nil {
		return s.tx, nil
	}
	return &fakePGTx{}, nil
}

func (s *fakePGStore) Query(_ context.Context, sql string, args ...any) (pgx.Rows, error) {
	if s.queryErr != nil {
		return nil, s.queryErr
	}
	switch {
	case strings.Contains(sql, "SELECT DISTINCT db_name"):
		rows := make([][]any, 0, len(s.dbs))
		for _, d := range s.dbs {
			rows = append(rows, []any{d})
		}
		return &fakeRows{data: rows}, nil
	case strings.Contains(sql, "FROM graph_nodes"):
		db := args[0].(string)
		return &fakeRows{data: s.nodesByDB[db]}, nil
	case strings.Contains(sql, "FROM graph_relations"):
		db := args[0].(string)
		return &fakeRows{data: s.relsByDB[db]}, nil
	default:
		return &fakeRows{}, nil
	}
}

func (s *fakePGStore) QueryRow(_ context.Context, _ string, args ...any) pgx.Row {
	db := args[0].(string)
	return &fakeRow{scanFn: func(dest ...any) error {
		if s.hasDBErr != nil {
			return s.hasDBErr
		}
		*(dest[0].(*bool)) = s.hasDBMap[db]
		return nil
	}}
}

func TestPGMemoryGraph_StorePersistenceAndTxSafety(t *testing.T) {
	ctx := context.Background()
	st := &fakePGStore{
		nodesByDB: map[string][][]any{
			"default": {
				{"device:R1", "Device", []string{"Resource", "Device"}, []byte(`{"hostname":"R1","ports":48}`)},
			},
			"snap-lazy": {
				{"device:S1", "Device", []string{}, []byte(`{"hostname":"S1"}`)},
			},
		},
		relsByDB: map[string][][]any{
			"default": {
				{"LINK", "device:R1", "device:R1", []byte(`{"cost":1}`)},
			},
		},
		dbs:      []string{"default", "snap-lazy"},
		hasDBMap: map[string]bool{"snap-lazy": true},
	}

	g, err := newPGMemoryGraphWithStore(ctx, st, 1)
	if err != nil {
		t.Fatalf("newPGMemoryGraphWithStore() error: %v", err)
	}

	// 启动预热已加载 default
	n, err := g.GetNodeByURI(ctx, "default", "device:R1")
	if err != nil || n == nil || n.Props["hostname"] != "R1" {
		t.Fatalf("preloaded default node mismatch: %+v, err=%v", n, err)
	}

	// Ping 成功与失败路径
	if err := g.Ping(ctx); err != nil {
		t.Fatalf("Ping() error: %v", err)
	}
	st.pingErr = errors.New("pg down")
	if err := g.Ping(ctx); err == nil {
		t.Fatal("Ping() should fail when store ping fails")
	}
	st.pingErr = nil

	// HasDB & ListDBs 走 PG 查询
	if has, err := g.HasDB(ctx, "snap-lazy"); err != nil || !has {
		t.Fatalf("HasDB(snap-lazy) = (%v, %v), want (true, nil)", has, err)
	}
	dbs, err := g.ListDBs(ctx)
	if err != nil || len(dbs) != 2 || dbs[0] != "default" || dbs[1] != "snap-lazy" {
		t.Fatalf("ListDBs() = (%v, %v), want [default snap-lazy]", dbs, err)
	}

	// 懒加载非 default 快照（包含空 labels 回退 label 字段）
	sn, err := g.GetNodeByURI(ctx, "snap-lazy", "device:S1")
	if err != nil || sn == nil || len(sn.Labels) != 1 || sn.Labels[0] != "Device" {
		t.Fatalf("lazy loaded node mismatch: %+v, err=%v", sn, err)
	}

	// BulkCreate 事务成功：使用 CopyFrom
	tx := &fakePGTx{copyPayloads: make(map[string][][]any)}
	st.tx = tx
	err = g.BulkCreate(ctx, "snap-new",
		[]assembler.Node{{Labels: []string{"Device"}, URI: "device:N1", Props: map[string]any{"k": "v"}}},
		[]assembler.Relation{{Type: "LINK", From: "device:N1", To: "device:N1"}},
	)
	if err != nil || !tx.committed || len(tx.copyTables) != 2 {
		t.Fatalf("BulkCreate pg tx failed: err=%v committed=%v tables=%v", err, tx.committed, tx.copyTables)
	}

	// 写事务强一致：PG 事务提交失败时，内存图必须保持原样不脏写
	st.tx = &fakePGTx{commitErr: errors.New("commit failed")}
	if err := g.Upsert(ctx, "default",
		[]assembler.Node{{Labels: []string{"Device"}, URI: "device:R1", Props: map[string]any{"hostname": "DIRTY"}}},
		nil,
	); err == nil {
		t.Fatal("Upsert() should return error when tx commit fails")
	}
	nAfterFail, _ := g.GetNodeByURI(ctx, "default", "device:R1")
	if nAfterFail.Props["hostname"] != "R1" {
		t.Fatalf("memory polluted after failed PG tx: got %v, want R1", nAfterFail.Props["hostname"])
	}

	// Upsert 成功验证 SQL 包含 jsonb || 合并语义
	upsertTx := &fakePGTx{}
	st.tx = upsertTx
	if err := g.Upsert(ctx, "default",
		[]assembler.Node{{Labels: []string{"Resource", "Device"}, URI: "device:R1", Props: map[string]any{"vendor": "Huawei"}}},
		[]assembler.Relation{{Type: "LINK", From: "device:R1", To: "device:R1", Props: map[string]any{"bw": 10}}},
	); err != nil {
		t.Fatalf("Upsert() error: %v", err)
	}
	if len(upsertTx.execCalls) != 2 || !strings.Contains(upsertTx.execCalls[0], "props_jsonb || EXCLUDED.props_jsonb") || !strings.Contains(upsertTx.execCalls[1], "props_jsonb || EXCLUDED.props_jsonb") {
		t.Fatalf("Upsert SQL missing jsonb || merge: %+v", upsertTx.execCalls)
	}

	// DeleteRelations / DeleteByURIs / CloneDB / ClearDB PG 事务路径
	st.tx = &fakePGTx{}
	if err := g.DeleteRelations(ctx, "default", []assembler.Relation{{Type: "LINK", From: "device:R1", To: "device:R1"}}); err != nil {
		t.Fatalf("DeleteRelations() error: %v", err)
	}
	// 自克隆 (from == to) 不得开启 PG 事务或执行 DELETE
	selfTx := &fakePGTx{}
	st.tx = selfTx
	if err := g.CloneDB(ctx, "default", "default"); err != nil {
		t.Fatalf("CloneDB(self) error: %v", err)
	}
	if len(selfTx.execCalls) != 0 || selfTx.committed {
		t.Fatalf("CloneDB(self) must not touch PG, got execCalls=%v committed=%v", selfTx.execCalls, selfTx.committed)
	}

	st.tx = &fakePGTx{}
	if err := g.CloneDB(ctx, "default", "snap-clone"); err != nil {
		t.Fatalf("CloneDB() error: %v", err)
	}
	st.tx = &fakePGTx{}
	if err := g.DeleteByURIs(ctx, "snap-clone", []string{"device:R1"}); err != nil {
		t.Fatalf("DeleteByURIs() error: %v", err)
	}
	st.tx = &fakePGTx{}
	if err := g.ClearDB(ctx, "snap-clone"); err != nil {
		t.Fatalf("ClearDB() error: %v", err)
	}

	// 事务错误分支覆盖：Begin 失败
	st.beginErr = errors.New("pool exhausted")
	if err := g.BulkCreate(ctx, "default", nil, nil); err == nil {
		t.Error("BulkCreate should fail on Begin error")
	}
	if err := g.DeleteByURIs(ctx, "default", []string{"device:R1"}); err == nil {
		t.Error("DeleteByURIs should fail on Begin error")
	}
	if err := g.DeleteRelations(ctx, "default", []assembler.Relation{{Type: "LINK", From: "a", To: "b"}}); err == nil {
		t.Error("DeleteRelations should fail on Begin error")
	}
	if err := g.ClearDB(ctx, "default"); err == nil {
		t.Error("ClearDB should fail on Begin error")
	}
	if err := g.CloneDB(ctx, "default", "snap-err"); err == nil {
		t.Error("CloneDB should fail on Begin error")
	}
	st.beginErr = nil

	// 预热失败
	st.queryErr = errors.New("query failed")
	if _, err := newPGMemoryGraphWithStore(ctx, st, 5); err == nil {
		t.Error("newPGMemoryGraphWithStore should fail when preload query fails")
	}
}

func TestHelpers_MarshalUnmarshalAndNumericNormalization(t *testing.T) {
	b, err := marshalProps(nil)
	if err != nil || string(b) != "{}" {
		t.Fatalf("marshalProps(nil) = (%q, %v), want {}", string(b), err)
	}
	b, err = marshalProps(map[string]any{"_db": "default", "k": "v"})
	if err != nil || strings.Contains(string(b), "_db") {
		t.Fatalf("marshalProps should strip _db, got %q err=%v", string(b), err)
	}

	m, err := unmarshalProps(nil)
	if err != nil || len(m) != 0 {
		t.Fatalf("unmarshalProps(nil) = (%v, %v)", m, err)
	}
	m, err = unmarshalProps([]byte(`null`))
	if err != nil || len(m) != 0 {
		t.Fatalf("unmarshalProps(null) = (%v, %v)", m, err)
	}
	if _, err := unmarshalProps([]byte(`{bad`)); err == nil {
		t.Fatal("unmarshalProps invalid json should error")
	}

	// toFloat64 全数值类型归一化覆盖
	nums := []any{
		int(7), int8(7), int16(7), int32(7), int64(7),
		uint(7), uint8(7), uint16(7), uint32(7), uint64(7),
		float32(7), float64(7),
	}
	for _, n := range nums {
		if !valuesEqual(n, float64(7)) {
			t.Errorf("valuesEqual(%T(%v), float64(7)) = false, want true", n, n)
		}
	}
	if valuesEqual("7", 7) {
		t.Error("string '7' must not equal int 7")
	}

	// 嵌套切片与 map 归一化（防 PG JSONB 重载后 []string -> []any、int -> float64 触发假 Diff）
	if !valuesEqual([]string{"a", "b"}, []any{"a", "b"}) {
		t.Error("[]string and equivalent []any should be equal")
	}
	if !valuesEqual([]int{1, 2, 3}, []any{float64(1), float64(2), float64(3)}) {
		t.Error("[]int and equivalent []any{float64} should be equal")
	}
	if valuesEqual([]string{"a", "b"}, []any{"a", "c"}) {
		t.Error("different slice elements must not be equal")
	}
	if valuesEqual([]string{"a"}, []any{"a", "b"}) {
		t.Error("different slice lengths must not be equal")
	}
	if !valuesEqual(
		map[string]any{"hop": int(1), "labels": []string{"core", "pe"}, "nested": map[string]int{"asn": 65001}},
		map[string]any{"hop": float64(1), "labels": []any{"core", "pe"}, "nested": map[string]any{"asn": float64(65001)}},
	) {
		t.Error("equivalent nested maps/slices should be equal")
	}
	if valuesEqual(
		map[string]any{"hop": int(1), "nested": map[string]int{"asn": 65001}},
		map[string]any{"hop": float64(1), "nested": map[string]any{"asn": float64(65002)}},
	) {
		t.Error("different nested map values must not be equal")
	}
	if !valuesEqual(nil, nil) || valuesEqual(nil, "x") || valuesEqual("x", nil) {
		t.Error("nil comparison semantics broken")
	}
}

// TestPGMemoryGraph_BulkCreate_IdempotentAndDedup 验证 pgBulkCreate 先清空目标逻辑 DB 并按主键去重，
// 防止旧 Neo4j 导出 YAML 含重复节点/边或重载同快照时撞 graph_nodes_pkey (23505)。
func TestPGMemoryGraph_BulkCreate_IdempotentAndDedup(t *testing.T) {
	ctx := context.Background()
	st := &fakePGStore{}
	g, err := newPGMemoryGraphWithStore(ctx, st, 5)
	if err != nil {
		t.Fatalf("newPGMemoryGraphWithStore() error: %v", err)
	}

	tx := &fakePGTx{copyPayloads: make(map[string][][]any)}
	st.tx = tx

	err = g.BulkCreate(ctx, "snap-dup",
		[]assembler.Node{
			{Labels: []string{"Device"}, URI: "device:R1", Props: map[string]any{"hostname": "R1-old"}},
			{Labels: []string{"Device"}, URI: "device:R1", Props: map[string]any{"hostname": "R1-new"}},
		},
		[]assembler.Relation{
			{Type: "CONNECTS_TO", From: "device:R1", To: "device:R2", Props: map[string]any{"bw": 10}},
			{Type: "CONNECTS_TO", From: "device:R1", To: "device:R2", Props: map[string]any{"bw": 100}},
		},
	)
	if err != nil {
		t.Fatalf("BulkCreate() error: %v", err)
	}
	if !tx.committed {
		t.Fatal("expected BulkCreate tx to commit")
	}
	// 验证同事务先清理目标 db_name 残留行
	if len(tx.execCalls) != 2 || !strings.Contains(tx.execCalls[0], "DELETE FROM graph_relations") || !strings.Contains(tx.execCalls[1], "DELETE FROM graph_nodes") {
		t.Fatalf("expected DELETE graph_relations/graph_nodes before CopyFrom, got %+v", tx.execCalls)
	}
	// 验证 CopyFrom 批次内已按唯一键去重（各仅 1 行）
	if got := len(tx.copyPayloads[pgx.Identifier{"graph_nodes"}.Sanitize()]); got != 1 {
		t.Fatalf("expected 1 deduped graph_nodes row, got %d (keys=%v)", got, tx.copyTables)
	}
	if got := len(tx.copyPayloads[pgx.Identifier{"graph_relations"}.Sanitize()]); got != 1 {
		t.Fatalf("expected 1 deduped graph_relations row, got %d (keys=%v)", got, tx.copyTables)
	}
}
