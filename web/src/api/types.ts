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

/** 快照 Diff 响应 */
export interface SnapshotDiffData {
  added_nodes: number;
  removed_nodes: number;
  added_rels: number;
  removed_rels: number;
  changed_nodes: number;
  changed_rels: number;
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
