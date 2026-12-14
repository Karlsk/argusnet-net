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
func decompressGraphModel(blob []byte) ([]assembler.Node, []assembler.Relation, error) {
	gz, err := gzip.NewReader(bytes.NewReader(blob))
	if err != nil {
		return nil, nil, fmt.Errorf("open gzip reader: %w", err)
	}
	defer gz.Close()

	var model assembler.GraphModel
	if err := json.NewDecoder(gz).Decode(&model); err != nil {
		return nil, nil, fmt.Errorf("decode graph model json: %w", err)
	}
	return model.Nodes, model.Relations, nil
}
