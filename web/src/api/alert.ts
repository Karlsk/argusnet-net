import client from './client';

export type Severity = 'critical' | 'major' | 'minor' | 'warning' | 'info';
export type IncidentStatus = 'open' | 'analyzing' | 'mitigating' | 'resolved';

export interface RawAlert {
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

export interface AlertGovernanceConfig {
  dedup_window_minutes: number;
  group_window_minutes: number;
  fingerprint_fields: string[];
  ignored_labels: string[];
  max_alerts: number;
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
