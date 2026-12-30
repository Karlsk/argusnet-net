// Package service 实现业务编排层
package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sort"
	"time"

	"gitlab.com/pml/network-digital-twin/internal/alert"
	"gitlab.com/pml/network-digital-twin/internal/engine"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/snapshot"
	"gitlab.com/pml/network-digital-twin/pkg/utils"
)

// ErrInvalidEntityLabel 表示传入的实体标签包含非法字符。
var ErrInvalidEntityLabel = errors.New("invalid entity label")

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

// WithAnalysisBastionRepo 注入 BastionRepository，用于在查询 Device 拓扑时自动左联合入人工扩展属性 (_ext)。
func WithAnalysisBastionRepo(repo repository.BastionRepository) AnalysisOption {
	return func(s *AnalysisService) {
		s.bastionRepo = repo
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

// AnalysisService 分析服务编排层。
// 封装图数据库查询操作：读图期间持 GraphLock 读锁，快照经 SnapshotManager.AcquireRead 加载并复核；
// 对外提供拓扑查询能力与爆炸半径分析。
type AnalysisService struct {
	graph        graph.GraphDB
	lock         *snapshot.GraphLock
	snapMgr      *snapshot.SnapshotManager
	alertSvc     alertTimelineProvider
	impactEngine *engine.ImpactEngine
	bastionRepo  repository.BastionRepository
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
// label 为空时默认 "Device"；limit 不大于 0 时取 DefaultTopologyLimit，超过 MaxTopologyLimit 时按它截断。
func (s *AnalysisService) QueryTopology(ctx context.Context, label string, limit int) (*TopologyResult, error) {
	return s.QueryTopologyPaged(ctx, "default", label, limit, 0)
}

// QueryTopologyWithSnapshot 查询指定快照（或默认库）的网络拓扑数据。
// 当 snapshotName 不为空且不为 "default" 时，若注入了 SnapshotManager 则先加载快照并在读锁内复核，再按指定快照 DB 查询。
// limit 的默认值和上限同 QueryTopology。
func (s *AnalysisService) QueryTopologyWithSnapshot(ctx context.Context, snapshotName string, label string, limit int) (*TopologyResult, error) {
	return s.QueryTopologyPaged(ctx, snapshotName, label, limit, 0)
}

// QueryTopologyPaged 支持指定快照、Label 以及 offset + limit 分页查询网络拓扑数据。
// limit 不大于 0 时取 DefaultTopologyLimit，超过 MaxTopologyLimit 时按它截断——REST 和 MCP 的拓扑查询都经过这里，
// 上限因此对三个入口一并生效。
// 使用 GraphDB 强类型 ListNodes（按 URI 升序节点级精确分页）+ GetNeighbors(DirectionOut) 聚合出向关系，
// 避免边展开截断节点，同时对节点属性做浅拷贝防止污染内存图内部状态。
func (s *AnalysisService) QueryTopologyPaged(ctx context.Context, snapshotName string, label string, limit int, offset int) (*TopologyResult, error) {
	dbName := "default"
	if snapshotName != "" {
		dbName = snapshotName
	}

	if label == "" {
		label = "Device"
	}
	if !isValidLabel(label) {
		return nil, fmt.Errorf("%w %q: must contain only alphanumeric characters and underscores", ErrInvalidEntityLabel, label)
	}
	limit = clampTopologyLimit(limit)
	if offset < 0 {
		offset = 0
	}

	results, err := func() ([]map[string]any, error) {
		release, err := s.acquireGraphRead(ctx, dbName)
		if err != nil {
			return nil, err
		}
		defer release()

		nodes, _, err := s.graph.ListNodes(ctx, dbName, label, offset, limit)
		if err != nil {
			return nil, fmt.Errorf("query topology: %w", err)
		}

		out := make([]map[string]any, 0, len(nodes))
		for _, node := range nodes {
			props := maps.Clone(node.Props)
			if props == nil {
				props = make(map[string]any)
			}
			// PGMemoryGraph 的 Node.Props 不自带 uri，显式注入以保持前后端契约一致
			props["uri"] = node.URI
			if len(node.Labels) > 0 {
				props["_labels"] = slices.Clone(node.Labels)
			}

			edges, err := s.graph.GetNeighbors(ctx, dbName, node.URI, nil, graph.DirectionOut)
			if err != nil {
				return nil, fmt.Errorf("query topology neighbors for %s: %w", node.URI, err)
			}

			rels := make(map[string][]string)
			for _, edge := range edges {
				if edge.RelType == "" || edge.Peer.URI == "" {
					continue
				}
				if !slices.Contains(rels[edge.RelType], edge.Peer.URI) {
					rels[edge.RelType] = append(rels[edge.RelType], edge.Peer.URI)
				}
			}

			// 将物理出向关系注入为属性，兼容前端推导连线的机制
			for relType, targets := range rels {
				if len(targets) == 1 {
					props[relType] = targets[0]
				} else {
					props[relType] = targets
				}
			}

			out = append(out, props)
		}
		return out, nil
	}()
	if err != nil {
		return nil, err
	}

	// 释放 GraphLock 后按页内设备集合左联合入人工扩展属性 (_ext)；失败仅降级告警，绝不阻断拓扑主查询
	if label == "Device" && s.bastionRepo != nil && len(results) > 0 {
		uids := make([]string, 0, len(results))
		nodeUIDs := make([]string, len(results))
		for i, props := range results {
			uid := extractDeviceExtUID(props)
			nodeUIDs[i] = uid
			if uid != "" {
				uids = append(uids, uid)
			}
		}
		if len(uids) > 0 {
			extMap, extErr := s.bastionRepo.BatchGetDeviceExtAttrs(ctx, uids)
			if extErr != nil {
				slog.Warn("batch get device ext attrs failed, degrading gracefully", "db", dbName, "error", extErr)
			} else {
				for i, uid := range nodeUIDs {
					if ext, ok := extMap[uid]; ok && ext != nil {
						results[i]["_ext"] = ext
					}
				}
			}
		}
	}

	slog.Info("query_topology completed", "db", dbName, "label", label, "count", len(results))
	return &TopologyResult{Nodes: results, Count: len(results)}, nil
}

// extractDeviceExtUID 优先使用 serial_number，其次回退 NormalizeDeviceUID(uri)。
func extractDeviceExtUID(props map[string]any) string {
	if sn, ok := props["serial_number"].(string); ok {
		if uid := utils.NormalizeDeviceUID(sn); uid != "" {
			return uid
		}
	}
	uri, _ := props["uri"].(string)
	return utils.NormalizeDeviceUID(uri)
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

	release, err := s.acquireGraphRead(ctx, dbName)
	if err != nil {
		return nil, err
	}
	defer release()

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

func (s *AnalysisService) acquireGraphRead(ctx context.Context, name string) (func(), error) {
	if name != snapshot.ReservedDBName && s.snapMgr != nil {
		release, err := s.snapMgr.AcquireRead(ctx, name)
		if err != nil {
			return nil, fmt.Errorf("ensure snapshot %q loaded: %w", name, err)
		}
		return release, nil
	}
	if s.lock == nil {
		return func() {}, nil
	}
	s.lock.RLock()
	return s.lock.RUnlock, nil
}
