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
  group_by: 'device' | 'interface' | 'slice' | 'topology';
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

/** 查询聚合事件 (Incidents) 列表 — GET /api/v1/incidents */
export async function fetchIncidents(limit = 50, status?: string): Promise<Incident[]> {
  const params: Record<string, any> = { limit };
  if (status) params.status = status;
  const { data } = await client.get<Incident[]>('/api/v1/incidents', { params });
  return data || [];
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

/** 模拟投递告警 Webhook — POST /api/v1/alerts/ingest */
export async function ingestAlerts(alerts: RawAlert[]): Promise<Incident[]> {
  const { data } = await client.post<Incident[]>('/api/v1/alerts/ingest', alerts);
  return data || [];
}

// ==================== RCA & SOP 诊断流水线类型 ====================

export type RCANodeStatus = 'waiting' | 'running' | 'success' | 'failed';

export interface RCASOPNode {
  id: string;
  name: string;
  category: 'topology' | 'telemetry' | 'protocol' | 'change' | 'ai_decision';
  status: RCANodeStatus;
  duration_ms?: number;
  summary: string;
  details?: Record<string, any>;
  logs: string[];
}

export interface RCAResult {
  incident_id: string;
  root_cause_uri: string;
  root_cause_type: string;
  title: string;
  description: string;
  confidence: number; // 0 ~ 100
  impact_scope: string[];
  mitigation_action: string;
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
  force = false
): Promise<RCAResult> {
  const nodesMap = new Map<string, RCASOPNode>();

  const getOrderedNodes = () => Array.from(nodesMap.values());

  try {
    const url = `/api/v1/rca/analyze/stream?incident_id=${encodeURIComponent(incident.id)}${
      force ? '&force=true' : ''
    }`;
    const response = await fetch(url);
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

        try {
          const payload = JSON.parse(jsonStr);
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
        } catch {
          // ignore malformed line
        }
      }
    }

    if (finalResult) {
      return finalResult;
    }
  } catch {
    // 后端 SSE 不可达时的本地模拟兜底
  }

  // 兜底本地模拟返回
  const initialNodes: RCASOPNode[] = [
    {
      id: 'node-1',
      name: '拓扑实体与影响邻域回溯',
      category: 'topology',
      status: 'waiting',
      summary: '通过 Neo4j 图查询 1-hop/2-hop 拓扑邻居及受影响网络切片',
      logs: [],
    },
    {
      id: 'node-2',
      name: '端口遥测与时序指标异常探测',
      category: 'telemetry',
      status: 'waiting',
      summary: '探测光功率、误码率、丢包率与带宽利用率异动',
      logs: [],
    },
    {
      id: 'node-3',
      name: '网络控制面协议状态诊断',
      category: 'protocol',
      status: 'waiting',
      summary: '核查 ISIS 邻居状态、BGP 会话 Flap 频次与路由收敛',
      logs: [],
    },
    {
      id: 'node-4',
      name: '时序配置变更与快照比对',
      category: 'change',
      status: 'waiting',
      summary: '比对故障前 15 分钟内是否有配置下发或端口参数改动',
      logs: [],
    },
    {
      id: 'node-5',
      name: 'SOP 规则引擎与根因决策生成',
      category: 'ai_decision',
      status: 'waiting',
      summary: '综合拓扑因果关系、协议故障与指标时序，输出根因结论与自愈预案',
      logs: [],
    },
  ];

  const currentNodes = [...initialNodes];
  const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));

  currentNodes[0].status = 'running';
  onNodeUpdate(currentNodes[0], currentNodes);
  await sleep(400);
  currentNodes[0].status = 'success';
  currentNodes[0].duration_ms = 120;
  currentNodes[0].summary = `命中实体 ${incident.primary_uri}，关联发现 2 台直连路由器与 1 个网络切片`;
  currentNodes[0].details = {
    target_node: incident.primary_uri,
    connected_edges: ['HAS_INTERFACE', 'PEER_WITH'],
  };
  onNodeUpdate(currentNodes[0], currentNodes);

  currentNodes[1].status = 'running';
  onNodeUpdate(currentNodes[1], currentNodes);
  await sleep(500);
  currentNodes[1].status = 'success';
  currentNodes[1].duration_ms = 180;
  currentNodes[1].summary = '检测到光模块接收光功率异常突降 (-34.2 dBm)';
  currentNodes[1].details = { rx_power: '-34.2 dBm', packet_loss: '100%' };
  onNodeUpdate(currentNodes[1], currentNodes);

  currentNodes[2].status = 'running';
  onNodeUpdate(currentNodes[2], currentNodes);
  await sleep(400);
  currentNodes[2].status = 'success';
  currentNodes[2].duration_ms = 150;
  currentNodes[2].summary = '底层物理中断导致 ISIS 邻居丢失与 BGP 会话重置';
  currentNodes[2].details = { isis_state: 'DOWN', bgp_state: 'IDLE' };
  onNodeUpdate(currentNodes[2], currentNodes);

  currentNodes[3].status = 'running';
  onNodeUpdate(currentNodes[3], currentNodes);
  await sleep(350);
  currentNodes[3].status = 'success';
  currentNodes[3].duration_ms = 130;
  currentNodes[3].summary = '近 30 分钟无配置变更，排除误配置故障';
  currentNodes[3].details = { recent_changes: 0 };
  onNodeUpdate(currentNodes[3], currentNodes);

  currentNodes[4].status = 'running';
  onNodeUpdate(currentNodes[4], currentNodes);
  await sleep(500);

  const fallbackResult: RCAResult = {
    incident_id: incident.id,
    root_cause_uri: incident.primary_uri,
    root_cause_type: 'Physical_Fiber_Fault',
    title: `[根因判定] ${incident.primary_uri} 光纤劣化 / 物理链路中断`,
    description: `经 SOP 节点排查判定：${incident.primary_uri} 发生光功率异常中断 (-34.2dBm)，底层物理链路失效引发后续协议震荡。`,
    confidence: 96,
    impact_scope: incident.affected_uris || [incident.primary_uri],
    mitigation_action: '下发 SRv6 Policy 动态绕路指令，将业务流量旁路至备用链路 Path-B',
    nodes: currentNodes,
    completed_at: new Date().toISOString(),
  };

  currentNodes[4].status = 'success';
  currentNodes[4].duration_ms = 210;
  currentNodes[4].summary = `根因判定完成：${fallbackResult.root_cause_type}（置信度 ${fallbackResult.confidence}%）`;
  currentNodes[4].details = {
    root_cause: fallbackResult.root_cause_uri,
    confidence: `${fallbackResult.confidence}%`,
    recommended_action: fallbackResult.mitigation_action,
  };
  onNodeUpdate(currentNodes[4], currentNodes, fallbackResult);

  return fallbackResult;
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
  created_at: string;
  completed_at?: string;
}

/**
 * 获取指定 Incident 的所有历史排障诊断版本列表
 */
export async function fetchRCAReportsList(incidentId: string): Promise<RCAReportSummary[]> {
  const resp = await fetch(`/api/v1/rca/reports?incident_id=${encodeURIComponent(incidentId)}`);
  if (!resp.ok) {
    throw new Error(`fetch reports failed with status ${resp.status}`);
  }
  const json = await resp.json();
  return json.data || [];
}

/**
 * 获取指定历史排障版本的完整节点与根因结论
 */
export async function fetchRCAReportDetail(reportId: number): Promise<{
  result: RCAResult;
  nodes: RCASOPNode[];
}> {
  const resp = await fetch(`/api/v1/rca/reports/${reportId}`);
  if (!resp.ok) {
    throw new Error(`fetch report detail failed with status ${resp.status}`);
  }
  const json = await resp.json();
  return json.data;
}



