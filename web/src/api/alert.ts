import client from './client';

export type Severity = 'critical' | 'major' | 'minor' | 'warning' | 'info';
export type IncidentStatus = 'open' | 'analyzing' | 'mitigating' | 'resolved';

export interface RawAlert {
  provider_id?: string;
  provider_name?: string;
  source: string;
  name: string;
  severity: Severity;
  entity_name: string;
  entity_type?: string;
  started_at?: string;
  labels?: Record<string, string>;
  description?: string;
}

export interface NormalizedAlert {
  id?: string;
  fingerprint: string;
  provider_id?: string;
  provider_name?: string;
  entity_uri: string;
  entity_type: string;
  source: string;
  name: string;
  severity: Severity;
  started_at: string;
  last_seen_at: string;
  count: number;
  flap_count: number;
  labels: Record<string, string>;
  description?: string;
  incident_id?: string;
  incident_title?: string;
  /** 软屏蔽时间，有值表示已被 Dismiss */
  dismissed_at?: string;
  /** Dismiss 操作人 */
  dismissed_by?: string;
}

export interface Incident {
  id: string;
  title: string;
  severity: Severity;
  primary_uri: string;
  affected_uris: string[];
  alerts: NormalizedAlert[];
  created_at: string;
  updated_at: string;
  window_start: string;
  window_end: string;
  status: IncidentStatus;
  has_rca_report?: boolean;
  rca_report_count?: number;
}

export interface FilterRule {
  id: string;
  name: string;
  enabled: boolean;
  provider_ids?: string[];
  sources?: string[];
  alert_names?: string[];
  severities?: Severity[];
  entity_pattern?: string;
  label_match?: Record<string, string>;
  action: 'drop' | 'silence';
  description: string;
}

export interface CorrelationRule {
  id: string;
  name: string;
  enabled: boolean;
  provider_ids?: string[];
  alert_names: string[];
  incident_prefix?: string;
  group_by: string;
  window_minutes?: number;
  description: string;
}

export interface ProviderDedupRule {
  id: string;
  provider_id: string;
  enabled: boolean;
  dedup_window_minutes: number;
  fingerprint_fields: string[];
  ignored_labels?: string[];
  description?: string;
}

export interface AlertGovernanceConfig {
  provider_dedup_rules?: ProviderDedupRule[];
  filter_rules?: FilterRule[];
  rules?: CorrelationRule[];
  unmatched_alert_strategy?: 'fallback_incident' | 'ignore';
}

/** 获取告警去重与治理规则配置 — GET /api/v1/alerts/config */
export async function fetchAlertConfig(): Promise<AlertGovernanceConfig> {
  const { data } = await client.get<AlertGovernanceConfig>('/api/v1/alerts/config');
  return data;
}

/** 更新告警去重与治理规则配置 — PUT /api/v1/alerts/config */
export async function updateAlertConfig(cfg: AlertGovernanceConfig): Promise<AlertGovernanceConfig> {
  const { data } = await client.put<AlertGovernanceConfig>('/api/v1/alerts/config', cfg);
  return data;
}

export interface IncidentStats {
  total_open: number;
  critical_count: number;
  major_count: number;
  warning_count: number;
  info_count: number;
  total_raw_alerts: number;
  noise_reduction_rate: number;
}

export interface IncidentQueryParams {
  page?: number;
  page_size?: number;
  limit?: number;
  status?: string;
  severity?: string;
  primary_uri?: string;
  keyword?: string;
  start_time?: string;
  end_time?: string;
  has_rca?: boolean;
}

export interface IncidentPageResult {
  items: Incident[];
  total: number;
  page: number;
  page_size: number;
}

/** 分页与多维过滤查询聚合事件 (Incidents) 列表 — GET /api/v1/incidents */
export async function fetchIncidentsPaged(params: IncidentQueryParams = {}): Promise<IncidentPageResult> {
  const { data } = await client.get<IncidentPageResult>('/api/v1/incidents', { params });
  return data || { items: [], total: 0, page: 1, page_size: 20 };
}

/** 查询聚合事件 (Incidents) 列表 (兼容包装) — GET /api/v1/incidents */
export async function fetchIncidents(limit = 50, status?: string): Promise<Incident[]> {
  const res = await fetchIncidentsPaged({ page: 1, page_size: limit, status });
  return res.items || [];
}

/** 获取未关闭事件宏观统计与降噪比 — GET /api/v1/incidents/stats */
export async function fetchIncidentStats(): Promise<IncidentStats> {
  const { data } = await client.get<IncidentStats>('/api/v1/incidents/stats');
  return data || {
    total_open: 0,
    critical_count: 0,
    major_count: 0,
    warning_count: 0,
    info_count: 0,
    total_raw_alerts: 0,
    noise_reduction_rate: 0,
  };
}

/** 获取单个 Incident 详情 — GET /api/v1/incidents/:id */
export async function fetchIncidentDetail(id: string): Promise<Incident> {
  const { data } = await client.get<Incident>(`/api/v1/incidents/${id}`);
  return data;
}

/** 标记事件为已解决 — POST /api/v1/incidents/:id/resolve */
export async function resolveIncident(id: string): Promise<void> {
  await client.post(`/api/v1/incidents/${id}/resolve`);
}

/** 物理删除事件 — DELETE /api/v1/incidents/:id */
export async function deleteIncident(id: string): Promise<void> {
  await client.delete(`/api/v1/incidents/${id}`);
}

/** 模拟投递告警 Webhook — POST /api/v1/alerts/ingest */
export async function ingestAlerts(alerts: RawAlert[]): Promise<Incident[]> {
  const { data } = await client.post<Incident[]>('/api/v1/alerts/ingest', alerts);
  return data || [];
}

// ==================== RCA & SOP 诊断流水线类型 ====================

export type RCANodeStatus = 'waiting' | 'running' | 'success' | 'failed' | 'completed';

export interface RCASOPNode {
  id: string;
  name: string;
  category: 'topology' | 'telemetry' | 'protocol' | 'change' | 'ai_decision';
  node_type?: 'llm' | 'mcp' | 'system' | 'plan' | 'python' | 'workflow' | 'cancel' | string;
  exec_type?: string;
  mcp_tool?: string;
  llm_model?: string;
  status: RCANodeStatus;
  duration_ms?: number;
  summary: string;
  sub_workflow_id?: string | null;
  stage?: 'triage' | 'diagnosis' | 'summary' | string;
  command?: string;
  details?: Record<string, any>;
  logs: string[];
}

/**
 * 解析并格式化子工作流元数据（标题、简明徽标文本、专属 AntD 色彩）
 * 支持已知网络协议规则匹配与任意未知类型的自适应动态格式化
 */
export interface SubWorkflowInfo {
  id: string;
  title: string;
  badge: string;
  color: string;
}

export function parseSubWorkflowInfo(subId?: string | null, details?: Record<string, any>): SubWorkflowInfo {
  if (!subId) {
    return { id: '', title: '主流程', badge: '主流程', color: 'default' };
  }

  // 1. 去除末尾的随机哈希（如 _5b43ac35，匹配 6~12 位 16 进制或字母数字）
  const cleanId = subId.replace(/_[0-9a-fA-F]{6,12}$/, '');
  const lower = cleanId.toLowerCase();

  // 2. 检查是否有 explicit 传入的 fault_type 或 runbook_id
  const faultType = (details?.fault_type || details?.runbook_id || '') as string;

  // 3. 常见网络运维协议与故障场景匹配
  if (lower.includes('bgp') || faultType.toLowerCase().includes('bgp')) {
    return { id: subId, title: 'BGP 邻居故障排查分支', badge: 'BGP分支', color: 'cyan' };
  }
  if (lower.includes('isis') || lower.includes('is_is') || faultType.toLowerCase().includes('isis')) {
    return { id: subId, title: 'IS-IS 邻居故障排查分支', badge: 'IS-IS分支', color: 'purple' };
  }
  if (lower.includes('ospf') || faultType.toLowerCase().includes('ospf')) {
    return { id: subId, title: 'OSPF 路由故障排查分支', badge: 'OSPF分支', color: 'geekblue' };
  }
  if (lower.includes('bfd') || faultType.toLowerCase().includes('bfd')) {
    return { id: subId, title: 'BFD 会话链路排查分支', badge: 'BFD分支', color: 'blue' };
  }
  if (lower.includes('srv6') || lower.includes('mpls') || lower.includes('tunnel')) {
    return { id: subId, title: '隧道与 SRv6 策略排查分支', badge: 'SRv6隧道', color: 'magenta' };
  }
  if (lower.includes('optical') || lower.includes('transceiver') || lower.includes('power')) {
    return { id: subId, title: '光模块与功率衰减排查分支', badge: '光功率分支', color: 'volcano' };
  }
  if (lower.includes('interface') || lower.includes('port') || lower.includes('link') || lower.includes('phy')) {
    return { id: subId, title: '端口与物理链路排查分支', badge: '物理链路', color: 'orange' };
  }
  if (lower.includes('crc') || lower.includes('drop') || lower.includes('packet')) {
    return { id: subId, title: '错包与丢包排查分支', badge: '丢包排查', color: 'red' };
  }
  if (lower.includes('cpu') || lower.includes('mem') || lower.includes('hardware')) {
    return { id: subId, title: '设备硬件与负荷排查分支', badge: '硬件负荷', color: 'gold' };
  }
  if (lower.includes('slice') || lower.includes('sla') || lower.includes('qos')) {
    return { id: subId, title: '网络切片与 SLA 排查分支', badge: '切片SLA', color: 'green' };
  }
  if (lower.includes('route') || lower.includes('blackhole')) {
    return { id: subId, title: '路由震荡与黑洞排查分支', badge: '路由排查', color: 'lime' };
  }

  // 4. 未知/新类型通用自适应解析：提取前缀，将下划线格式化为人性化短语
  const words = cleanId.split('_').filter(Boolean);
  const formattedName = words.map((w) => w.charAt(0).toUpperCase() + w.slice(1)).join(' ');
  const badgeName = words.slice(0, 2).map((w) => w.toUpperCase()).join('_') || '子任务';

  // 根据字符串 hash 选择稳定颜色
  const colorPool = ['cyan', 'purple', 'geekblue', 'blue', 'magenta', 'volcano', 'orange', 'green'];
  let hashVal = 0;
  for (let i = 0; i < subId.length; i++) {
    hashVal = (hashVal << 5) - hashVal + subId.charCodeAt(i);
  }
  const autoColor = colorPool[Math.abs(hashVal) % colorPool.length];

  return {
    id: subId,
    title: `${formattedName} 排障分支`,
    badge: `${badgeName}分支`,
    color: autoColor,
  };
}

export interface RCAResult {
  report_id?: number;
  incident_id: string;
  root_cause_uri: string;
  root_cause_type: string;
  title: string;
  description: string;
  confidence: number; // 0 ~ 100
  impact_scope: string[];
  mitigation_action: string;
  user_rating?: number;
  user_feedback?: string;
  rated_at?: string;
  nodes: RCASOPNode[];
  completed_at: string;
}

/**
 * 启动针对 Incident 的 RCA SOP 节点逐步执行流。
 * 优先调用后端 SSE /api/v1/rca/analyze/stream 实时接收外部/本地 SOP 逐步输出；
 * force: 是否强制重新排障（默认 false 时优先读取数据库历史秒开缓存）。
 */
export async function runRCAAnalysisStream(
  incident: Incident,
  onNodeUpdate: (updatedNode: RCASOPNode, allNodes: RCASOPNode[], result?: RCAResult) => void,
  force = false,
  signal?: AbortSignal
): Promise<RCAResult> {
  const nodesMap = new Map<string, RCASOPNode>();

  const getOrderedNodes = () => Array.from(nodesMap.values());

  try {
    const url = `/api/v1/rca/analyze/stream?incident_id=${encodeURIComponent(incident.id)}${
      force ? '&force=true' : ''
    }`;
    const token = localStorage.getItem('auth_token');
    const headers: HeadersInit = {};
    if (token) {
      headers['Authorization'] = `Bearer ${token}`;
    }
    const response = await fetch(url, { headers, signal });
    if (!response.ok || !response.body) {
      throw new Error(`SSE stream failed with status ${response.status}`);
    }

    const reader = response.body.getReader();
    const decoder = new TextDecoder('utf-8');
    let buffer = '';
    let finalResult: RCAResult | undefined;

    while (true) {
      const { done, value } = await reader.read();
      if (done) break;

      buffer += decoder.decode(value, { stream: true });
      const lines = buffer.split('\n');
      buffer = lines.pop() || '';

      for (const line of lines) {
        const trimmed = line.trim();
        if (!trimmed.startsWith('data:')) continue;
        const jsonStr = trimmed.replace(/^data:\s*/, '');
        if (!jsonStr) continue;

        let payload: any;
        try {
          payload = JSON.parse(jsonStr);
        } catch {
          // ignore malformed line
          continue;
        }

        if (payload.event === 'node_start' && payload.node) {
          nodesMap.set(payload.node.id, payload.node);
          onNodeUpdate(payload.node, getOrderedNodes());
        } else if (payload.event === 'node_complete' && payload.node) {
          nodesMap.set(payload.node.id, payload.node);
          onNodeUpdate(payload.node, getOrderedNodes());
        } else if (payload.event === 'rca_finished' && payload.result) {
          finalResult = payload.result;
          // 确保 nodes 包含所有节点
          if (payload.result.nodes && payload.result.nodes.length > 0) {
            payload.result.nodes.forEach((n: RCASOPNode) => nodesMap.set(n.id, n));
          }
          onNodeUpdate(
            getOrderedNodes()[getOrderedNodes().length - 1] || ({} as RCASOPNode),
            getOrderedNodes(),
            finalResult
          );
        } else if (payload.event === 'error') {
          throw new Error(payload.error || 'SOP 流式排障发生异常');
        }
      }
    }

    if (finalResult) {
      return finalResult;
    }
    throw new Error('未收到外部 SOP 排障服务的最终根因判定结论');
  } catch (err) {
    throw err instanceof Error ? err : new Error(String(err));
  }
}

export interface RCAReportSummary {
  id: number;
  incident_id: string;
  task_id?: string;
  workflow_id: string;
  root_cause_uri: string;
  root_cause_type: string;
  title: string;
  conclusion: string;
  confidence: number;
  impact_scope: string[];
  mitigation_action: string;
  status: 'running' | 'completed' | 'failed';
  duration_ms: number;
  user_rating?: number;
  user_feedback?: string;
  rated_at?: string;
  created_at: string;
  completed_at?: string;
}

/**
 * 获取指定 Incident 的所有历史排障诊断版本列表
 */
export async function fetchRCAReportsList(incidentId: string): Promise<RCAReportSummary[]> {
  const { data } = await client.get<RCAReportSummary[]>('/api/v1/rca/reports', {
    params: { incident_id: incidentId },
  });
  return data || [];
}

/**
 * 获取指定历史排障版本的完整节点与根因结论
 */
export async function fetchRCAReportDetail(reportId: number): Promise<{
  result: RCAResult;
  nodes: RCASOPNode[];
}> {
  const { data } = await client.get<{
    result: RCAResult;
    nodes: RCASOPNode[];
  }>(`/api/v1/rca/reports/${reportId}`);
  return data;
}

/**
 * 中途取消正在运行中的 Incident 排障分析 — POST /api/v1/rca/analyze/cancel
 */
export async function cancelRCAAnalysis(incidentId: string): Promise<void> {
  await client.post('/api/v1/rca/analyze/cancel', null, {
    params: { incident_id: incidentId },
  });
}

/**
 * 提交针对指定 RCA 排障版本的运维专家评分与评价 — POST /api/v1/rca/reports/:id/feedback
 */
export async function submitRCAFeedback(
  reportId: number,
  rating: number,
  feedback?: string
): Promise<void> {
  await client.post(`/api/v1/rca/reports/${reportId}/feedback`, {
    rating,
    feedback: feedback || '',
  });
}

export type DismissedFilter = 'false' | 'true' | 'all' | 'only';

export interface AlertQueryParams {
  page?: number;
  page_size?: number;
  limit?: number;
  severity?: string;
  provider_id?: string;
  provider_name?: string;
  keyword?: string;
  flapping?: boolean;
  flapping_only?: boolean;
  /** true 时返回包含已 Dismiss 的全部告警 (兼容保留) */
  include_dismissed?: boolean;
  /** 仅返回被 Dismiss 的告警 */
  dismissed_only?: boolean;
  /** 三态过滤: 'false'(默认仅活跃), 'true'/'only'(仅已忽略), 'all'(全部未忽略+已忽略) */
  dismissed?: DismissedFilter | string;
  start_time?: string;
  end_time?: string;
}

export interface AlertPageResult {
  items: NormalizedAlert[];
  total: number;
  active_total?: number;
  dismissed_total?: number;
  page: number;
  page_size: number;
}

/**
 * 分页与多维检索获取全量告警动态流 (Alerts Feed) — GET /api/v1/alerts/feed
 */
export async function fetchAlertsFeedPaged(params: AlertQueryParams = {}): Promise<AlertPageResult> {
  const query = new URLSearchParams();
  if (params.page) query.set('page', String(params.page));
  if (params.page_size) query.set('page_size', String(params.page_size));
  if (params.limit) query.set('limit', String(params.limit));
  if (params.severity) query.set('severity', params.severity);
  if (params.provider_id) query.set('provider_id', params.provider_id);
  if (params.provider_name) query.set('provider_name', params.provider_name);
  if (params.keyword) query.set('keyword', params.keyword);
  if (params.flapping !== undefined) query.set('flapping', String(params.flapping));
  if (params.flapping_only !== undefined) query.set('flapping_only', String(params.flapping_only));
  if (params.dismissed) query.set('dismissed', params.dismissed);
  if (params.dismissed_only) query.set('dismissed_only', 'true');
  if (params.include_dismissed) query.set('include_dismissed', 'true');
  if (params.start_time) query.set('start_time', params.start_time);
  if (params.end_time) query.set('end_time', params.end_time);

  const url = `/api/v1/alerts/feed${query.toString() ? `?${query.toString()}` : ''}`;
  const { data } = await client.get<AlertPageResult>(url);
  return data || { items: [], total: 0, active_total: 0, dismissed_total: 0, page: 1, page_size: 20 };
}

/**
 * 获取全量告警动态流 (兼容列表包装器) — GET /api/v1/alerts/feed
 */
export async function fetchAlertsFeed(params?: {
  limit?: number;
  severity?: string;
  provider_id?: string;
  provider_name?: string;
  keyword?: string;
}): Promise<NormalizedAlert[]> {
  const res = await fetchAlertsFeedPaged({
    page: 1,
    page_size: params?.limit || 100,
    severity: params?.severity,
    provider_id: params?.provider_id,
    provider_name: params?.provider_name,
    keyword: params?.keyword,
  });
  return res.items || [];
}
/**
 * 软屏蔽指定告警 — POST /api/v1/alerts/{id}/dismiss
 * 被屏蔽的告警不再出现在默认 Feed 视图，操作可逆。支持告警实例唯一 ID (优先) 或指纹。
 */
export async function dismissAlert(id: string, by?: string): Promise<void> {
  const params = by ? `?by=${encodeURIComponent(by)}` : '';
  await client.post(`/api/v1/alerts/${encodeURIComponent(id)}/dismiss${params}`);
}

/**
 * 取消告警的 Dismiss 状态，使其重新出现在 Feed 中 — POST /api/v1/alerts/{id}/restore
 * 支持告警实例唯一 ID (优先) 或指纹。
 */
export async function restoreAlert(id: string): Promise<void> {
  await client.post(`/api/v1/alerts/${encodeURIComponent(id)}/restore`);
}

/**
 * 批量软屏蔽告警 — POST /api/v1/alerts/batch-dismiss
 * 支持传入告警唯一实例 ID (优先) 或指纹数组。
 */
export async function batchDismissAlerts(identifiers: string[], by?: string): Promise<{ count: number; requested: number; affected?: number }> {
  const { data } = await client.post<{ count: number; requested: number }>('/api/v1/alerts/batch-dismiss', {
    identifiers,
    by,
  });
  if (data) {
    return { ...data, affected: data.count };
  }
  return { count: identifiers.length, requested: identifiers.length, affected: identifiers.length };
}

/**
 * 批量恢复已屏蔽告警 — POST /api/v1/alerts/batch-restore
 * 支持传入告警唯一实例 ID (优先) 或指纹数组。
 */
export async function batchRestoreAlerts(identifiers: string[]): Promise<{ count: number; requested: number; affected?: number }> {
  const { data } = await client.post<{ count: number; requested: number }>('/api/v1/alerts/batch-restore', {
    identifiers,
  });
  if (data) {
    return { ...data, affected: data.count };
  }
  return { count: identifiers.length, requested: identifiers.length, affected: identifiers.length };
}

// ==================== RCA 宏观统计 API ====================

export interface RootCauseDistributionItem {
  type: string;
  count: number;
}

export interface RCAStats {
  total_reports: number;
  analyzed_incidents: number;
  total_incidents: number;
  coverage_rate: number;
  avg_duration_ms: number;
  avg_rating: number;
  root_cause_distribution: RootCauseDistributionItem[];
}

/** 获取全网 RCA 排障成效宏观统计与根因分布 — GET /api/v1/rca/stats */
export async function fetchRCAStats(): Promise<RCAStats> {
  const { data } = await client.get<RCAStats>('/api/v1/rca/stats');
  return data;
}
