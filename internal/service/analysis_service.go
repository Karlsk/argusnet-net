// Package service 实现业务编排层
package service

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"time"

	"gitlab.com/pml/network-digital-twin/internal/alert"
	"gitlab.com/pml/network-digital-twin/internal/engine"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/snapshot"
)

// TopologyResult 拓扑查询结果。
type TopologyResult struct {
	Nodes []map[string]any // 查询返回的节点数据
	Count int              // 节点数量
}

// AnalysisOption 分析服务选项函数。
type AnalysisOption func(*AnalysisService)

// WithAnalysisSnapshotManager 注入 SnapshotManager 用于加载快照。
func WithAnalysisSnapshotManager(mgr *snapshot.SnapshotManager) AnalysisOption {
	return func(s *AnalysisService) {
		s.snapMgr = mgr
	}
}

// alertTimelineProvider 时间轴事件提供者接口。
type alertTimelineProvider interface {
	ListIncidents(ctx context.Context, limit int, status string) ([]*alert.Incident, error)
}

// WithAnalysisAlertService 注入告警/故障服务用于时间轴事件打点。
func WithAnalysisAlertService(svc alertTimelineProvider) AnalysisOption {
	return func(s *AnalysisService) {
		s.alertSvc = svc
	}
}

// WithAnalysisImpactEngine 注入自定义 ImpactEngine。
func WithAnalysisImpactEngine(eng *engine.ImpactEngine) AnalysisOption {
	return func(s *AnalysisService) {
		s.impactEngine = eng
	}
}

// TimelineItem 快照时序关键帧信息。
type TimelineItem struct {
	SnapshotName string    `json:"snapshot_name"`
	Timestamp    time.Time `json:"timestamp"`
	NodeCount    int       `json:"node_count"`
	RelCount     int       `json:"rel_count"`
	Description  string    `json:"description,omitempty"`
	IsCurrent    bool      `json:"is_current"`
}

// TimelineEvent 时间轴关键事件点（如告警或故障）。
type TimelineEvent struct {
	ID          string    `json:"id"`
	Type        string    `json:"type"` // "incident" | "alert"
	Title       string    `json:"title"`
	Severity    string    `json:"severity"`
	Timestamp   time.Time `json:"timestamp"`
	RelatedNode string    `json:"related_node,omitempty"`
}

// TopologyTimelineResult 时间轴聚合数据结果。
type TopologyTimelineResult struct {
	Timeline []TimelineItem  `json:"timeline"`
	Events   []TimelineEvent `json:"events"`
}

// topologyNodeCollector 用于内部聚合拓扑节点信息与出向关系。
type topologyNodeCollector struct {
	props  map[string]any
	labels any
	rels   map[string][]string
}

// AnalysisService 分析服务编排层。
// 封装图数据库查询操作，内部管理读锁（RLock），对外提供拓扑查询能力与爆炸半径分析。
type AnalysisService struct {
	graph        graph.GraphDB
	lock         *snapshot.GraphLock
	snapMgr      *snapshot.SnapshotManager
	alertSvc     alertTimelineProvider
	impactEngine *engine.ImpactEngine
}

// NewAnalysisService 创建 AnalysisService 实例。
func NewAnalysisService(gdb graph.GraphDB, lock *snapshot.GraphLock, opts ...AnalysisOption) *AnalysisService {
	s := &AnalysisService{
		graph:        gdb,
		lock:         lock,
		impactEngine: engine.NewImpactEngine(gdb),
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// isValidLabel 校验 Label 是否为合法标识符，防止 Cypher 注入。
func isValidLabel(label string) bool {
	if label == "" {
		return false
	}
	for _, r := range label {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_') {
			return false
		}
	}
	return true
}

// QueryTopology 查询网络拓扑数据（查询默认实时 default 数据库）。
// label 为空时默认 "Device"，limit <= 0 时默认 100。
func (s *AnalysisService) QueryTopology(ctx context.Context, label string, limit int) (*TopologyResult, error) {
	return s.QueryTopologyPaged(ctx, "default", label, limit, 0)
}

// QueryTopologyWithSnapshot 查询指定快照（或默认库）的网络拓扑数据。
// 当 snapshotName 不为空且不为 "default" 时，若注入了 SnapshotManager 则先 EnsureLoaded，然后按指定快照 DB 查询。
func (s *AnalysisService) QueryTopologyWithSnapshot(ctx context.Context, snapshotName string, label string, limit int) (*TopologyResult, error) {
	return s.QueryTopologyPaged(ctx, snapshotName, label, limit, 0)
}

// QueryTopologyPaged 支持指定快照、Label 以及 offset + limit 分页查询网络拓扑数据。
// 解决分页漏洞：通过 WITH n ORDER BY n.uri SKIP $offset LIMIT $limit 精确限制节点数量，
// 避免因 OPTIONAL MATCH 展开关系导致结果行数提前达到 LIMIT 而把其它节点截断的问题。
func (s *AnalysisService) QueryTopologyPaged(ctx context.Context, snapshotName string, label string, limit int, offset int) (*TopologyResult, error) {
	dbName := "default"
	if snapshotName != "" {
		dbName = snapshotName
	}

	if dbName != "default" && s.snapMgr != nil {
		if err := s.snapMgr.EnsureLoaded(ctx, dbName); err != nil {
			return nil, fmt.Errorf("ensure snapshot %q loaded: %w", dbName, err)
		}
	}

	if s.lock != nil {
		s.lock.RLock()
		defer s.lock.RUnlock()
	}

	if label == "" {
		label = "Device"
	}
	if !isValidLabel(label) {
		return nil, fmt.Errorf("invalid entity label %q: must contain only alphanumeric characters and underscores", label)
	}
	if limit <= 0 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}

	params := map[string]any{
		"_db":    dbName,
		"limit":  limit,
		"offset": offset,
	}

	// 核心修复：
	// 先在节点级进行精确截断与排序（Node-level Pagination），确保返回完整的 $limit 个节点，
	// 再展开关系（OPTIONAL MATCH），防止行级 LIMIT 截断同节点的边或截断其它节点。
	var cypher string
	if offset > 0 {
		cypher = fmt.Sprintf(
			"MATCH (n:%s) WHERE n._db = $_db "+
				"WITH n ORDER BY n.uri SKIP $offset LIMIT $limit "+
				"OPTIONAL MATCH (n)-[r]->(m) WHERE m._db = $_db "+
				"RETURN properties(n) AS props, labels(n) AS labels, type(r) AS rel_type, m.uri AS target_uri",
			label,
		)
	} else {
		cypher = fmt.Sprintf(
			"MATCH (n:%s) WHERE n._db = $_db "+
				"WITH n ORDER BY n.uri LIMIT $limit "+
				"OPTIONAL MATCH (n)-[r]->(m) WHERE m._db = $_db "+
				"RETURN properties(n) AS props, labels(n) AS labels, type(r) AS rel_type, m.uri AS target_uri",
			label,
		)
	}

	rows, err := s.graph.Query(ctx, dbName, cypher, params)
	if err != nil {
		return nil, fmt.Errorf("query topology: %w", err)
	}

	nodeMap := make(map[string]*topologyNodeCollector)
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
			item = &topologyNodeCollector{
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

	slog.Info("query_topology completed", "db", dbName, "label", label, "count", len(results))
	return &TopologyResult{Nodes: results, Count: len(results)}, nil
}

// GetTopologyTimeline 获取拓扑回放时间轴数据，聚合有序快照列表与关键事件。
func (s *AnalysisService) GetTopologyTimeline(ctx context.Context, startTime, endTime string, limit int) (*TopologyTimelineResult, error) {
	res := &TopologyTimelineResult{
		Timeline: make([]TimelineItem, 0),
		Events:   make([]TimelineEvent, 0),
	}

	var startT, endT time.Time
	if startTime != "" {
		if t, err := time.Parse(time.RFC3339, startTime); err == nil {
			startT = t
		}
	}
	if endTime != "" {
		if t, err := time.Parse(time.RFC3339, endTime); err == nil {
			endT = t
		}
	}
	if limit <= 0 {
		limit = 50
	}

	if s.snapMgr != nil {
		metas, err := s.snapMgr.List(ctx)
		if err == nil {
			active := s.snapMgr.ActiveSnapshot()
			// 按 CreatedAt 升序排序
			sort.Slice(metas, func(i, j int) bool {
				return metas[i].CreatedAt.Before(metas[j].CreatedAt)
			})

			for _, m := range metas {
				if !startT.IsZero() && m.CreatedAt.Before(startT) {
					continue
				}
				if !endT.IsZero() && m.CreatedAt.After(endT) {
					continue
				}
				res.Timeline = append(res.Timeline, TimelineItem{
					SnapshotName: m.Name,
					Timestamp:    m.CreatedAt,
					NodeCount:    m.NodeCount,
					RelCount:     m.RelCount,
					Description:  m.Description,
					IsCurrent:    m.Name == active || (active == "" && m.Name == "default"),
				})
			}
			if len(res.Timeline) > limit {
				// 截取最近 limit 个
				res.Timeline = res.Timeline[len(res.Timeline)-limit:]
			}
		} else {
			slog.Warn("list snapshots for timeline failed", "error", err)
		}
	}

	// 聚合告警/故障事件
	if s.alertSvc != nil {
		incidents, err := s.alertSvc.ListIncidents(ctx, 100, "")
		if err == nil {
			for _, inc := range incidents {
				if inc == nil {
					continue
				}
				ts := inc.CreatedAt
				if ts.IsZero() {
					ts = inc.WindowStart
				}
				if !startT.IsZero() && ts.Before(startT) {
					continue
				}
				if !endT.IsZero() && ts.After(endT) {
					continue
				}
				res.Events = append(res.Events, TimelineEvent{
					ID:          inc.ID,
					Type:        "incident",
					Title:       inc.Title,
					Severity:    string(inc.Severity),
					Timestamp:   ts,
					RelatedNode: inc.PrimaryURI,
				})
			}
		}
	}

	return res, nil
}

// EvaluateBlastRadius 评估指定节点的故障影响面与爆炸半径。
// 支持指定快照（为空则使用 default 实时数据库），depth 为 BFS 分析深度（默认 3）。
func (s *AnalysisService) EvaluateBlastRadius(ctx context.Context, snapshotName, nodeURI string, depth int) (*engine.ImpactResult, error) {
	dbName := "default"
	if snapshotName != "" {
		dbName = snapshotName
	}

	if dbName != "default" && s.snapMgr != nil {
		if err := s.snapMgr.EnsureLoaded(ctx, dbName); err != nil {
			return nil, fmt.Errorf("ensure snapshot %q loaded: %w", dbName, err)
		}
	}

	if s.lock != nil {
		s.lock.RLock()
		defer s.lock.RUnlock()
	}

	if s.impactEngine == nil {
		return nil, fmt.Errorf("impact engine not initialized")
	}

	res, err := s.impactEngine.AnalyzeWithDB(ctx, dbName, nodeURI, depth)
	if err != nil {
		return nil, fmt.Errorf("evaluate blast radius for %q: %w", nodeURI, err)
	}
	slog.Info("evaluate_blast_radius completed", "db", dbName, "node", nodeURI, "risk_level", res.BlastRadiusLevel, "risk_score", res.RiskScore)
	return res, nil
}
