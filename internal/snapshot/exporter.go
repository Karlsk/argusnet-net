// Package snapshot 实现快照管理。
package snapshot

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"gopkg.in/yaml.v3"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

// YAML 多文档中间结构体。
type yamlMetaDoc struct {
	Replica     bool      `yaml:"repository_replica,omitempty"`
	Kind        string    `yaml:"kind"`
	Name        string    `yaml:"name"`
	Description string    `yaml:"description,omitempty"`
	CreatedAt   time.Time `yaml:"created_at"`
	NodeCount   int       `yaml:"node_count"`
	RelCount    int       `yaml:"rel_count"`
}

type yamlNodeItem struct {
	Labels []string       `yaml:"labels"`
	URI    string         `yaml:"uri"`
	Props  map[string]any `yaml:"props,omitempty"`
}

type yamlNodesDoc struct {
	Kind  string         `yaml:"kind"`
	Items []yamlNodeItem `yaml:"items"`
}

type yamlRelItem struct {
	Type  string         `yaml:"type"`
	From  string         `yaml:"from"`
	To    string         `yaml:"to"`
	Props map[string]any `yaml:"props,omitempty"`
}

type yamlRelsDoc struct {
	Kind  string        `yaml:"kind"`
	Items []yamlRelItem `yaml:"items"`
}

// exportToYAML 将快照数据导出为 YAML 多文档文件。
// 文件包含三个 YAML 文档: SnapshotMeta → Nodes → Relations。
func exportToYAML(filePath string, meta SnapshotMeta, nodes []assembler.Node, rels []assembler.Relation) error {
	return publishYAML(filePath, meta, nodes, rels, false, false)
}

// publishYAML 在同一目录写完临时文件。仅 YAML 模式下新建使用不覆盖目标的原子链接。
func publishYAML(path string, meta SnapshotMeta, nodes []assembler.Node, rels []assembler.Relation, replica, exclusive bool) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("create snapshot dir: %w", err)
	}
	f, err := os.CreateTemp(dir, ".snapshot-*")
	if err != nil {
		return fmt.Errorf("create temporary archive: %w", err)
	}
	defer func() {
		if err := os.Remove(f.Name()); err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Warn("remove temporary archive failed", "error", err)
		}
	}()
	err = encodeYAML(f, meta, nodes, rels, replica)
	if err := errors.Join(err, f.Close()); err != nil {
		return fmt.Errorf("write yaml: %w", err)
	}
	if exclusive {
		err = os.Link(f.Name(), path)
		if errors.Is(err, os.ErrExist) {
			return repository.ErrSnapshotAlreadyExists
		}
	} else {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		return fmt.Errorf("publish yaml: %w", err)
	}
	return nil
}

func encodeYAML(w io.Writer, meta SnapshotMeta, nodes []assembler.Node, rels []assembler.Relation, replica bool) (err error) {
	enc := yaml.NewEncoder(w)
	defer func() { err = errors.Join(err, enc.Close()) }()
	// 文档 1: 元数据
	metaDoc := yamlMetaDoc{
		Replica:     replica,
		Kind:        "SnapshotMeta",
		Name:        meta.Name,
		Description: meta.Description,
		CreatedAt:   meta.CreatedAt,
		NodeCount:   meta.NodeCount,
		RelCount:    meta.RelCount,
	}
	if err := enc.Encode(metaDoc); err != nil {
		return fmt.Errorf("encode meta doc: %w", err)
	}

	// 文档 2: 节点
	nodeItems := make([]yamlNodeItem, 0, len(nodes))
	for _, n := range nodes {
		nodeItems = append(nodeItems, yamlNodeItem{
			Labels: n.Labels,
			URI:    n.URI,
			Props:  n.Props,
		})
	}
	nodesDoc := yamlNodesDoc{Kind: "Nodes", Items: nodeItems}
	if err := enc.Encode(nodesDoc); err != nil {
		return fmt.Errorf("encode nodes doc: %w", err)
	}

	// 文档 3: 关系
	relItems := make([]yamlRelItem, 0, len(rels))
	for _, r := range rels {
		relItems = append(relItems, yamlRelItem{
			Type:  r.Type,
			From:  r.From,
			To:    r.To,
			Props: r.Props,
		})
	}
	relsDoc := yamlRelsDoc{Kind: "Relations", Items: relItems}
	if err := enc.Encode(relsDoc); err != nil {
		return fmt.Errorf("encode rels doc: %w", err)
	}

	return nil
}
