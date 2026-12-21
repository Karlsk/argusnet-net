// Package graph 封装图数据库驱动层。
// mem_db.go 实现单个逻辑 DB 的内存节点表、多标签倒排索引与出入边邻接表。
package graph

import (
	"slices"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
)

// relKey 唯一标识逻辑 DB 内的一条有向关系。
type relKey struct {
	Type string
	From string
	To   string
}

// memDB 保存单个逻辑 DB 的内存图结构与倒排/邻接索引。
type memDB struct {
	nodes    map[string]*assembler.Node
	byLabel  map[string]map[string]struct{}
	rels     map[relKey]*assembler.Relation
	outEdges map[string]map[relKey]*assembler.Relation
	inEdges  map[string]map[relKey]*assembler.Relation
}

func newMemDB() *memDB {
	return &memDB{
		nodes:    make(map[string]*assembler.Node),
		byLabel:  make(map[string]map[string]struct{}),
		rels:     make(map[relKey]*assembler.Relation),
		outEdges: make(map[string]map[relKey]*assembler.Relation),
		inEdges:  make(map[string]map[relKey]*assembler.Relation),
	}
}

func (m *memDB) isEmpty() bool {
	return len(m.nodes) == 0 && len(m.rels) == 0
}

func (m *memDB) putNode(n assembler.Node) {
	cn := cloneNode(n)
	if old, exists := m.nodes[cn.URI]; exists {
		m.unindexLabels(old.URI, old.Labels)
	}
	m.nodes[cn.URI] = &cn
	m.indexLabels(cn.URI, cn.Labels)
}

func (m *memDB) upsertNode(n assembler.Node) {
	if existing, exists := m.nodes[n.URI]; exists {
		if len(n.Labels) > 0 {
			m.unindexLabels(existing.URI, existing.Labels)
			existing.Labels = slices.Clone(n.Labels)
			m.indexLabels(existing.URI, existing.Labels)
		}
		if existing.Props == nil {
			existing.Props = make(map[string]any)
		}
		for k, v := range n.Props {
			if k == "_db" {
				continue
			}
			existing.Props[k] = clonePropValue(v)
		}
		return
	}
	m.putNode(n)
}

func (m *memDB) indexLabels(uri string, labels []string) {
	for _, lbl := range labels {
		if lbl == "" {
			continue
		}
		set, ok := m.byLabel[lbl]
		if !ok {
			set = make(map[string]struct{})
			m.byLabel[lbl] = set
		}
		set[uri] = struct{}{}
	}
}

func (m *memDB) unindexLabels(uri string, labels []string) {
	for _, lbl := range labels {
		if set, ok := m.byLabel[lbl]; ok {
			delete(set, uri)
			if len(set) == 0 {
				delete(m.byLabel, lbl)
			}
		}
	}
}

func (m *memDB) putRelation(r assembler.Relation) {
	cr := cloneRelation(r)
	k := relKey{Type: cr.Type, From: cr.From, To: cr.To}
	m.rels[k] = &cr
	if m.outEdges[cr.From] == nil {
		m.outEdges[cr.From] = make(map[relKey]*assembler.Relation)
	}
	m.outEdges[cr.From][k] = &cr
	if m.inEdges[cr.To] == nil {
		m.inEdges[cr.To] = make(map[relKey]*assembler.Relation)
	}
	m.inEdges[cr.To][k] = &cr
}

func (m *memDB) upsertRelation(r assembler.Relation) {
	k := relKey{Type: r.Type, From: r.From, To: r.To}
	if existing, exists := m.rels[k]; exists {
		if existing.Props == nil {
			existing.Props = make(map[string]any)
		}
		for pk, pv := range r.Props {
			if pk == "_db" {
				continue
			}
			existing.Props[pk] = clonePropValue(pv)
		}
		return
	}
	m.putRelation(r)
}

func (m *memDB) deleteRelationKey(k relKey) {
	if _, ok := m.rels[k]; !ok {
		return
	}
	delete(m.rels, k)
	if out, ok := m.outEdges[k.From]; ok {
		delete(out, k)
		if len(out) == 0 {
			delete(m.outEdges, k.From)
		}
	}
	if in, ok := m.inEdges[k.To]; ok {
		delete(in, k)
		if len(in) == 0 {
			delete(m.inEdges, k.To)
		}
	}
}

func (m *memDB) deleteByURIs(uris []string) {
	for _, uri := range uris {
		if n, exists := m.nodes[uri]; exists {
			m.unindexLabels(uri, n.Labels)
			delete(m.nodes, uri)
		}
		if out, ok := m.outEdges[uri]; ok {
			keys := make([]relKey, 0, len(out))
			for k := range out {
				keys = append(keys, k)
			}
			for _, k := range keys {
				m.deleteRelationKey(k)
			}
		}
		if in, ok := m.inEdges[uri]; ok {
			keys := make([]relKey, 0, len(in))
			for k := range in {
				keys = append(keys, k)
			}
			for _, k := range keys {
				m.deleteRelationKey(k)
			}
		}
	}
}

func (m *memDB) clone() *memDB {
	cp := newMemDB()
	for _, n := range m.nodes {
		cp.putNode(*n)
	}
	for _, r := range m.rels {
		cp.putRelation(*r)
	}
	return cp
}
