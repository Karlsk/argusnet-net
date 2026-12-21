// Package snapshot 实现快照管理。
// archive_blob.go 提供 assembler.GraphModel 的规范化 Gzip JSON 序列化/反序列化与 SHA-256 哈希计算。
package snapshot

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/graph"
)

// compressGraphModel 将节点与关系规范排序后编码为 Gzip 压缩的 JSON，
// 并返回基于规范 JSON 字节计算的 SHA-256 十六进制摘要（graph_hash）。
func compressGraphModel(nodes []assembler.Node, rels []assembler.Relation) (graphHash string, compressed []byte, err error) {
	sortedNodes := make([]assembler.Node, len(nodes))
	copy(sortedNodes, nodes)
	sort.Slice(sortedNodes, func(i, j int) bool {
		return sortedNodes[i].URI < sortedNodes[j].URI
	})

	sortedRels := make([]assembler.Relation, len(rels))
	copy(sortedRels, rels)
	sort.Slice(sortedRels, func(i, j int) bool {
		if sortedRels[i].Type != sortedRels[j].Type {
			return sortedRels[i].Type < sortedRels[j].Type
		}
		if sortedRels[i].From != sortedRels[j].From {
			return sortedRels[i].From < sortedRels[j].From
		}
		return sortedRels[i].To < sortedRels[j].To
	})

	raw, err := json.Marshal(assembler.GraphModel{
		Nodes:     sortedNodes,
		Relations: sortedRels,
	})
	if err != nil {
		return "", nil, fmt.Errorf("marshal graph model: %w", err)
	}

	sum := sha256.Sum256(raw)
	graphHash = hex.EncodeToString(sum[:])

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write(raw); err != nil {
		_ = gz.Close()
		return "", nil, fmt.Errorf("gzip write graph model: %w", err)
	}
	if err := gz.Close(); err != nil {
		return "", nil, fmt.Errorf("gzip close graph model: %w", err)
	}

	return graphHash, buf.Bytes(), nil
}

// decompressGraphModel 将 Gzip 压缩的 JSON 二进制解压并反序列化为节点与关系切片。
// 属性里的数值保持精确：以 json.Number 读取原文后按图驱动的规则还原，int64 范围内的整数还原为 int64。
// 默认解码会把所有数值变成 float64，2^53 以上的整数（64 位 ID、纳秒时间戳）因此失真，
// 从 Blob 加载的快照在 Diff 中会漏报这类变更，Restore 会把失真的值写回 default。
func decompressGraphModel(blob []byte) ([]assembler.Node, []assembler.Relation, error) {
	gz, err := gzip.NewReader(bytes.NewReader(blob))
	if err != nil {
		return nil, nil, fmt.Errorf("open gzip reader: %w", err)
	}
	defer gz.Close()

	dec := json.NewDecoder(gz)
	dec.UseNumber()
	var model assembler.GraphModel
	if err := dec.Decode(&model); err != nil {
		return nil, nil, fmt.Errorf("decode graph model json: %w", err)
	}
	if err := restoreModelNumbers(model.Nodes, model.Relations); err != nil {
		return nil, nil, fmt.Errorf("decode graph model json: %w", err)
	}
	return model.Nodes, model.Relations, nil
}

// restoreModelNumbers 就地还原节点与关系属性里的 json.Number，出错时指出所在的节点或关系。
func restoreModelNumbers(nodes []assembler.Node, rels []assembler.Relation) error {
	for _, n := range nodes {
		if err := restorePropsNumbers(n.Props); err != nil {
			return fmt.Errorf("node %q: %w", n.URI, err)
		}
	}
	for _, r := range rels {
		if err := restorePropsNumbers(r.Props); err != nil {
			return fmt.Errorf("relation %s %q->%q: %w", r.Type, r.From, r.To, err)
		}
	}
	return nil
}

// restorePropsNumbers 还原一个属性 map 里的全部数值，规则与图驱动从 PG 重载属性时一致。
func restorePropsNumbers(props map[string]any) error {
	for k, v := range props {
		decoded, err := graph.DecodeJSONNumbers(v)
		if err != nil {
			return fmt.Errorf("property %q: %w", k, err)
		}
		props[k] = decoded
	}
	return nil
}
