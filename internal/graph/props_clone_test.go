package graph

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

func nestedProps() map[string]any {
	return map[string]any{
		"meta": map[string]any{"_db": "nested", "ports": []any{map[string]any{"speed": int64(1<<54 + 1)}, nil}},
		"tags": []string{"core"}, "labels": map[string]string{"site": "A"},
		"paths": []map[string]any{{"ids": []int{1, 2}}}, "raw": json.RawMessage(`123`),
	}
}

func mutateNested(p map[string]any) {
	meta := p["meta"].(map[string]any)
	meta["ports"].([]any)[0].(map[string]any)["speed"] = 0
	meta["ports"].([]any)[1] = true
	meta["_db"] = "changed"
	p["tags"].([]string)[0] = "changed"
	p["labels"].(map[string]string)["site"] = "changed"
	p["paths"].([]map[string]any)[0]["ids"].([]int)[0] = -1
	p["raw"].(json.RawMessage)[0] = '9'
}

func nestedBatch() ([]assembler.Node, []assembler.Relation) {
	return []assembler.Node{
		{URI: "a", Labels: []string{"Device"}, Props: nestedProps()},
		{URI: "b", Labels: []string{"Device"}, Props: nestedProps()},
	}, []assembler.Relation{{Type: "LINK", From: "a", To: "b", Props: nestedProps()}}
}

func requireNestedGraph(t *testing.T, g GraphDB) {
	t.Helper()
	got, err := g.GetFullGraph(t.Context(), "default")
	require.NoError(t, err)
	nodes, rels := nestedBatch()
	require.Equal(t, nodes, got.Nodes)
	require.Equal(t, rels, got.Relations)
}

func TestNestedPropsWriteIsolation(t *testing.T) {
	for _, mode := range []string{"bulk", "insert", "update"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			g, err := newPGMemoryGraphWithStore(ctx, nil, 2)
			require.NoError(t, err)
			nodes, rels := nestedBatch()
			if mode == "update" {
				seed, edges := nestedBatch()
				mutateNested(seed[0].Props)
				mutateNested(edges[0].Props)
				require.NoError(t, g.ReplaceGraph(ctx, "default", seed, edges))
			}
			if mode == "bulk" {
				require.NoError(t, g.BulkCreate(ctx, "default", nodes, rels))
			} else {
				require.NoError(t, g.Upsert(ctx, "default", nodes, rels))
			}
			mutateNested(nodes[0].Props)
			mutateNested(rels[0].Props)
			requireNestedGraph(t, g)
		})
	}
}

func TestNestedPropsReadIsolation(t *testing.T) {
	for _, read := range []string{"node", "list", "neighbors", "full", "diff"} {
		t.Run(read, func(t *testing.T) {
			ctx := t.Context()
			g, err := newPGMemoryGraphWithStore(ctx, nil, 2)
			require.NoError(t, err)
			nodes, rels := nestedBatch()
			require.NoError(t, g.ReplaceGraph(ctx, "default", nodes, rels))
			switch read {
			case "node":
				n, err := g.GetNodeByURI(ctx, "default", "a")
				require.NoError(t, err)
				mutateNested(n.Props)
			case "list":
				list, _, err := g.ListNodes(ctx, "default", "Device", 0, 0)
				require.NoError(t, err)
				mutateNested(list[0].Props)
			case "neighbors":
				edges, err := g.GetNeighbors(ctx, "default", "a", nil, DirectionOut)
				require.NoError(t, err)
				mutateNested(edges[0].Peer.Props)
				mutateNested(edges[0].RelProps)
			case "full":
				model, err := g.GetFullGraph(ctx, "default")
				require.NoError(t, err)
				mutateNested(model.Nodes[0].Props)
				mutateNested(model.Relations[0].Props)
			case "diff":
				d, err := g.DiffDBs(ctx, "empty", "default")
				require.NoError(t, err)
				mutateNested(d.AddedNodes[0].Props)
				mutateNested(d.AddedRels[0].Props)
			}
			requireNestedGraph(t, g)
		})
	}
}

func TestNestedPropsChangedFieldsIsolation(t *testing.T) {
	ctx := t.Context()
	g, err := newPGMemoryGraphWithStore(ctx, nil, 2)
	require.NoError(t, err)
	for _, db := range []string{"old", "new"} {
		props := func() map[string]any {
			return map[string]any{db: []string{db}, "both": []string{db}}
		}
		nodes := []assembler.Node{{URI: "a", Props: props()}, {URI: "b"}}
		rels := []assembler.Relation{{Type: "LINK", From: "a", To: "b", Props: props()}}
		require.NoError(t, g.BulkCreate(ctx, db, nodes, rels))
	}
	d, err := g.DiffDBs(ctx, "old", "new")
	require.NoError(t, err)
	change := func(added, removed map[string]any, modified map[string]FieldDiff) {
		for _, v := range []any{added["new"], removed["old"], modified["both"].Old, modified["both"].New} {
			v.([]string)[0] = "changed"
		}
	}
	n, r := d.ChangedNodes[0], d.ChangedRels[0]
	change(n.AddedFields, n.RemovedFields, n.ModifiedFields)
	change(r.AddedFields, r.RemovedFields, r.ModifiedFields)
	for _, db := range []string{"old", "new"} {
		model, err := g.GetFullGraph(ctx, db)
		require.NoError(t, err)
		for _, p := range []map[string]any{model.Nodes[0].Props, model.Relations[0].Props} {
			require.Equal(t, []string{db}, p[db])
			require.Equal(t, []string{db}, p["both"])
		}
	}
}

func TestNestedPropsTypes(t *testing.T) {
	type ports []map[string][]int
	input := map[string]any{
		"_db": "private", "nil": nil, "nilMap": map[string]any(nil), "nilSlice": []any(nil),
		"emptyMap": map[string]any{}, "emptySlice": []any{}, "ports": ports{{"ids": {1}}},
	}
	out := cloneProps(input)
	require.NotContains(t, out, "_db")
	require.Equal(t, "private", input["_db"])
	for key, value := range input {
		if key != "_db" {
			require.Contains(t, out, key)
			require.Equal(t, value, out[key])
		}
	}
	out["ports"].(ports)[0]["ids"][0]++
	require.Equal(t, 1, input["ports"].(ports)[0]["ids"][0])
	require.Nil(t, cloneOptionalProps(nil))
	require.NotNil(t, cloneProps(nil))
}

func TestNestedPropsRejectUnsafeWrites(t *testing.T) {
	type opaque struct{ private []byte }
	ctx := t.Context()
	g, err := newPGMemoryGraphWithStore(ctx, nil, 2)
	require.NoError(t, err)
	nodes, rels := nestedBatch()
	require.NoError(t, g.BulkCreate(ctx, "default", nodes, rels))
	key := 42
	loop := map[string]any{}
	loop["self"] = loop
	for _, v := range []any{map[*int]string{&key: "bad"}, &opaque{[]byte{1}}, loop} {
		bad := map[string]any{"outer": []any{v}}
		require.Error(t, g.Upsert(ctx, "default", nil, []assembler.Relation{{Type: "LINK", From: "a", To: "b", Props: bad}}))
		require.Error(t, g.BulkCreate(ctx, "default", []assembler.Node{{URI: "a", Props: bad}}, nil))
		requireNestedGraph(t, g)
	}
}

func TestNestedPropsTypedValues(t *testing.T) {
	type metadata struct {
		When  time.Time
		Ports [2][]int
	}
	ctx := t.Context()
	g, err := newPGMemoryGraphWithStore(ctx, nil, 2)
	require.NoError(t, err)
	ids := []int{42}
	stamp := time.Unix(123, 0).UTC()
	info := &metadata{When: stamp, Ports: [2][]int{ids, ids}}
	props := map[string]any{"info": info, "_db": "internal", "optional": (*int)(nil)}
	require.NoError(t, g.Upsert(ctx, "default", []assembler.Node{{URI: "a", Props: props}}, nil))
	ids[0]++
	n, err := g.GetNodeByURI(ctx, "default", "a")
	require.NoError(t, err)
	require.NotContains(t, n.Props, "_db")
	require.Equal(t, (*int)(nil), n.Props["optional"])
	got := n.Props["info"].(*metadata)
	require.Equal(t, stamp, got.When)
	require.Equal(t, [2][]int{{42}, {42}}, got.Ports)
}

func TestNestedPropsReferences(t *testing.T) {
	type payload struct {
		Ports [1][]int
		Next  *payload
	}
	p := &payload{Ports: [1][]int{{42}}}
	p.Next = p
	copied := clonePropValue(p).(*payload)
	require.Same(t, copied, copied.Next)
	copied.Ports[0][0]++
	require.Equal(t, 42, p.Ports[0][0])

	items := []any{1, 2}
	obj := map[string]any{"short": items[:1], "long": items}
	obj["self"] = obj
	items[1] = items
	dst := clonePropValue(obj).(map[string]any)
	require.Len(t, dst["short"], 1)
	long := dst["long"].([]any)
	require.Len(t, long, 2)
	long[1].([]any)[0] = 3
	require.Equal(t, 3, long[0])
	require.Equal(t, 1, items[0])
	dst["self"].(map[string]any)["flag"] = true
	require.Equal(t, true, dst["flag"])
	_, changed := obj["flag"]
	require.False(t, changed)
}

func TestNestedPropsParallelReaders(t *testing.T) {
	ctx := t.Context()
	g, err := newPGMemoryGraphWithStore(ctx, nil, 2)
	require.NoError(t, err)
	nodes, rels := nestedBatch()
	require.NoError(t, g.BulkCreate(ctx, "default", nodes, rels))
	for range 4 {
		t.Run("reader", func(t *testing.T) {
			t.Parallel()
			for range 20 {
				model, err := g.GetFullGraph(t.Context(), "default")
				require.NoError(t, err)
				mutateNested(model.Nodes[0].Props)
				mutateNested(model.Relations[0].Props)
				requireNestedGraph(t, g)
			}
		})
	}
}

func BenchmarkNestedProps(b *testing.B) {
	for name, props := range map[string]map[string]any{"nested": nestedProps(), "flat": {"name": "r1", "count": 42}} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				cloneProps(props)
			}
		})
	}
}
