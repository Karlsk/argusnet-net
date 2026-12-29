// API 响应类型定义 — 与后端 response.go 统一格式 1:1 映射

/** 后端统一响应结构 */
export interface ApiResponse<T = unknown> {
  code: number;
  message: string;
  data?: T;
}

/** 拓扑查询响应 */
export interface TopologyData {
  nodes: TopologyNode[];
  count: number;
  snapshot?: string;
}

/** 拓扑节点（Neo4j 返回的 map） */
export interface TopologyNode {
  uri?: string;
  _db?: string;
  [key: string]: unknown;
}

/** 快照列表响应 */
export interface SnapshotListData {
  snapshots: SnapshotItem[];
  active_snapshot?: string;
}

/** 快照元数据 */
export interface SnapshotItem {
  name: string;
  description?: string;
  created_at: string;
  node_count: number;
  rel_count: number;
  is_active?: boolean;
}

export interface FieldChange {
  old_value: unknown;
  new_value: unknown;
}

export interface NodeChange {
  uri: string;
  label: string;
  added_fields?: Record<string, unknown>;
  removed_fields?: Record<string, unknown>;
  modified_fields?: Record<string, FieldChange>;
}

export interface RelChange {
  type: string;
  from: string;
  to: string;
  added_fields?: Record<string, unknown>;
  removed_fields?: Record<string, unknown>;
  modified_fields?: Record<string, FieldChange>;
}

export interface DiffNode {
  labels: string[];
  uri: string;
  props?: Record<string, unknown>;
}

export interface DiffRelation {
  type: string;
  from: string;
  to: string;
  props?: Record<string, unknown>;
}

/** 快照 Diff 响应 */
export interface SnapshotDiffData {
  added_nodes: number;
  removed_nodes: number;
  added_rels: number;
  removed_rels: number;
  changed_nodes: number;
  changed_rels: number;
  added_nodes_detail?: DiffNode[];
  removed_nodes_detail?: DiffNode[];
  added_rels_detail?: DiffRelation[];
  removed_rels_detail?: DiffRelation[];
  changed_nodes_detail?: NodeChange[];
  changed_rels_detail?: RelChange[];
}

/** 同步结果响应 */
export interface SyncResultData {
  nodes_created: number;
  relations_created: number;
  orphan_edges_skipped: number;
  duration: string;
}

/** 审计日志响应 */
export interface AuditData {
  audit: AuditEntry[];
  count: number;
}

/** 审计日志条目 */
export interface AuditEntry {
  action: string;
  snapshot: string;
  timestamp: string;
  detail: string;
  actor?: string;
  error?: string;
}

/** 健康检查响应（Gin 返回原始格式） */
export interface HealthData {
  status: string;
}

/** 拓扑回放时间轴关键帧 */
export interface TopologyTimelineItem {
  snapshot_name: string;
  timestamp: string;
  node_count: number;
  rel_count: number;
  description?: string;
  is_current: boolean;
}

/** 拓扑回放时间轴关键事件打点 */
export interface TopologyTimelineEvent {
  id: string;
  type: string; // incident | alert
  title: string;
  severity: string;
  timestamp: string;
  related_node?: string;
}

/** 拓扑时间轴数据响应 */
export interface TopologyTimelineData {
  timeline: TopologyTimelineItem[];
  events: TopologyTimelineEvent[];
}

/** 爆炸半径分析受影响节点 */
export interface AffectedNode {
  uri: string;
  label: string;
  distance: number;
  details?: Record<string, unknown>;
}

/** 爆炸半径分析受影响关系 */
export interface AffectedRel {
  type: string;
  from: string;
  to: string;
}

/** 影响统计概览 */
export interface BlastRadiusSummary {
  total_devices: number;
  total_interfaces: number;
  total_links: number;
  total_protocols: number;
  total_tunnels: number;
  total_vpns: number;
  total_slices: number;
  interrupted_services: number;
  degraded_services: number;
}

/** 物理层影响 */
export interface PhysicalImpact {
  devices: AffectedNode[];
  interfaces: AffectedNode[];
  links: AffectedNode[];
}

/** 路由协议层影响 */
export interface ProtocolImpact {
  isis: AffectedNode[];
  bgp: AffectedNode[];
}

/** 业务与切片层影响 */
export interface ServiceImpact {
  interrupted_slices: AffectedNode[];
  degraded_slices: AffectedNode[];
  affected_tunnels: AffectedNode[];
  affected_vpns: AffectedNode[];
}

/** 爆炸半径与影响面分析结果 */
export interface BlastRadiusResult {
  source_node: string;
  source_label: string;
  blast_radius_level: 'CRITICAL' | 'HIGH' | 'MEDIUM' | 'LOW';
  risk_score: number;
  max_depth: number;
  summary: BlastRadiusSummary;
  physical_impact: PhysicalImpact;
  protocol_impact: ProtocolImpact;
  service_layer: ServiceImpact;
  /** 失去冗余后退化为单挂或完全失联的告警文案，给人看的，不是节点 URI */
  spof_risks: string[];
  /** spof_risks 各条告警对应的设备 URI，下标相同；拓扑页按它定位并高亮节点 */
  spof_devices: string[];
  suggested_actions: string[];
  affected_nodes: AffectedNode[];
  affected_rels: AffectedRel[];
}

