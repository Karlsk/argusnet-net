// Package service 实现业务编排层
package service

import (
	"context"
	"fmt"
	"log/slog"

	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/snapshot"
)

// TopologyResult 拓扑查询结果。
type TopologyResult struct {
	Nodes []map[string]any // 查询返回的节点数据
	Count int              // 节点数量
}

// AnalysisService 分析服务编排层。
// 封装图数据库查询操作，内部管理读锁（RLock），对外提供拓扑查询能力。
type AnalysisService struct {
	graph graph.GraphDB
	lock  *snapshot.GraphLock
}

// NewAnalysisService 创建 AnalysisService 实例。
func NewAnalysisService(gdb graph.GraphDB, lock *snapshot.GraphLock) *AnalysisService {
	return &AnalysisService{
		graph: gdb,
		lock:  lock,
	}
}

// QueryTopology 查询网络拓扑数据。
// 内部管理 RLock，构建 Cypher 并调用 graph.Query。
// label 为空时默认 "Device"，limit <= 0 时默认 100。
func (s *AnalysisService) QueryTopology(ctx context.Context, label string, limit int) (*TopologyResult, error) {
	s.lock.RLock()
	defer s.lock.RUnlock()

	if label == "" {
		label = "Device"
	}
	if limit <= 0 {
		limit = 100
	}

	// 联合查询节点和它的一步出向关系（关系的目标节点需在相同 db 中）
	cypher := fmt.Sprintf(
		"MATCH (n:%s) WHERE n._db = $_db "+
			"OPTIONAL MATCH (n)-[r]->(m) WHERE m._db = $_db "+
			"RETURN properties(n) AS props, labels(n) AS labels, type(r) AS rel_type, m.uri AS target_uri LIMIT %d",
		label, limit,
	)
	rows, err := s.graph.Query(ctx, "default", cypher, map[string]any{
		"_db": "default",
	})
	if err != nil {
		return nil, fmt.Errorf("query topology: %w", err)
	}

	type nodeTemp struct {
		props  map[string]any
		labels any
		rels   map[string][]string
	}
	nodeMap := make(map[string]*nodeTemp)
	var orderedURIs []string

	for _, row := range rows {
		props, _ := row["props"].(map[string]any)
		if props == nil {
			continue
		}
		uri, _ := props["uri"].(string)
		if uri == "" {
			continue
		}

		labels := row["labels"]
		relType, _ := row["rel_type"].(string)
		targetURI, _ := row["target_uri"].(string)

		item, exists := nodeMap[uri]
		if !exists {
			item = &nodeTemp{
				props:  props,
				labels: labels,
				rels:   make(map[string][]string),
			}
			nodeMap[uri] = item
			orderedURIs = append(orderedURIs, uri)
		}

		if relType != "" && targetURI != "" {
			// 去重记录关系对端
			existsTarget := false
			for _, t := range item.rels[relType] {
				if t == targetURI {
					existsTarget = true
					break
				}
			}
			if !existsTarget {
				item.rels[relType] = append(item.rels[relType], targetURI)
			}
		}
	}

	results := make([]map[string]any, 0, len(nodeMap))
	for _, uri := range orderedURIs {
		item := nodeMap[uri]
		if item.labels != nil {
			item.props["_labels"] = item.labels
		}
		// 将物理关系重新注入为属性，兼容前端推导连线的机制
		for relType, targets := range item.rels {
			if len(targets) == 1 {
				item.props[relType] = targets[0]
			} else {
				item.props[relType] = targets
			}
		}
		results = append(results, item.props)
	}

	slog.Info("query_topology completed", "label", label, "count", len(results))
	return &TopologyResult{Nodes: results, Count: len(results)}, nil
}
