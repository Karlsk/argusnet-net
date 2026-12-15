import client from './client';

export interface SSHCredential {
  id: number;
  cred_name: string;
  ssh_port: number;
  username: string;
  auth_type: 'PASSWORD' | 'PRIVATE_KEY';
  has_secret: boolean;
  privilege_level: 'READ_ONLY' | 'READ_WRITE';
  created_by: string;
  created_at: string;
  updated_at: string;
}

export interface SSHCredentialPayload {
  cred_name: string;
  ssh_port: number;
  username: string;
  auth_type: 'PASSWORD' | 'PRIVATE_KEY';
  secret?: string;
  privilege_level: 'READ_ONLY' | 'READ_WRITE';
}

export interface DeviceExtAttr {
  device_uid: string;
  ssh_credential_id?: number | null;
  mgmt_ip_override: string;
  site_location: string;
  owner_team: string;
  custom_tags: Record<string, unknown>;
  updated_by: string;
  created_at: string;
  updated_at: string;
}

export interface SSHExecAudit {
  id: number;
  trace_id: string;
  actor_type: 'AI_AGENT' | 'HUMAN_WEBSSH' | string;
  actor_id: string;
  device_uid: string;
  hostname: string;
  mgmt_ip: string;
  command_text: string;
  exec_status: string;
  cost_ms: number;
  raw_output: string;
  parsed_json?: Record<string, unknown> | null;
  cast_file_path: string;
  created_at: string;
}

export interface BastionAuditQuery {
  trace_id?: string;
  device_uid?: string;
  actor_type?: string;
  exec_status?: string;
  limit?: number;
  offset?: number;
}

export interface WebSSHTicketResponse {
  ticket: string;
  expires_in_sec: number;
}

function getAuthHeaders(): Record<string, string> {
  const token = localStorage.getItem('auth_token');
  return token ? { Authorization: `Bearer ${token}` } : {};
}

export function normalizeDeviceUid(raw: string): string {
  const trimmed = raw.trim();
  return trimmed.startsWith('device:') ? trimmed.slice('device:'.length) : trimmed;
}

export async function listCredentials(): Promise<SSHCredential[]> {
  const res = await client.get<SSHCredential[]>('/api/v1/bastion/credentials');
  return Array.isArray(res.data) ? res.data : [];
}

export async function createCredential(payload: SSHCredentialPayload): Promise<SSHCredential> {
  const res = await client.post<SSHCredential>('/api/v1/bastion/credentials', payload);
  return res.data;
}

export async function updateCredential(
  id: number,
  payload: SSHCredentialPayload
): Promise<SSHCredential> {
  const res = await client.put<SSHCredential>(`/api/v1/bastion/credentials/${id}`, payload);
  return res.data;
}

export async function deleteCredential(id: number, force = false): Promise<void> {
  const query = force ? '?force=true' : '';
  await client.delete(`/api/v1/bastion/credentials/${id}${query}`);
}

export async function getDeviceExt(deviceUid: string): Promise<DeviceExtAttr> {
  const uid = encodeURIComponent(normalizeDeviceUid(deviceUid));
  const res = await client.get<DeviceExtAttr>(`/api/v1/devices/${uid}/ext`);
  return res.data;
}

export async function upsertDeviceExt(
  deviceUid: string,
  payload: Partial<DeviceExtAttr>
): Promise<DeviceExtAttr> {
  const uid = encodeURIComponent(normalizeDeviceUid(deviceUid));
  const res = await client.put<DeviceExtAttr>(`/api/v1/devices/${uid}/ext`, payload);
  return res.data;
}

export async function issueWebSSHTicket(
  deviceUid: string,
  traceId?: string
): Promise<WebSSHTicketResponse> {
  const res = await client.post<WebSSHTicketResponse>('/api/v1/webssh/tickets', {
    device_uid: normalizeDeviceUid(deviceUid),
    trace_id: traceId || '',
  });
  return res.data;
}

export function buildWebSSHUrl(
  deviceUid: string,
  ticket: string,
  cols: number,
  rows: number
): string {
  const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
  const uid = encodeURIComponent(normalizeDeviceUid(deviceUid));
  const params = new URLSearchParams({
    ticket,
    cols: String(cols),
    rows: String(rows),
  });
  return `${proto}//${window.location.host}/api/v1/webssh/${uid}?${params.toString()}`;
}

/**
 * 分页拉取 SSH 执行与 WebSSH 审计日志。
 * 直接使用 fetch 保留后端 PageResponse 的顶层 total 字段。
 */
export async function listBastionAudits(
  query: BastionAuditQuery
): Promise<{ items: SSHExecAudit[]; total: number }> {
  const params = new URLSearchParams();
  if (query.trace_id) params.set('trace_id', query.trace_id);
  if (query.device_uid) params.set('device_uid', normalizeDeviceUid(query.device_uid));
  if (query.actor_type) params.set('actor_type', query.actor_type);
  if (query.exec_status) params.set('exec_status', query.exec_status);
  if (query.limit) params.set('limit', String(query.limit));
  if (query.offset !== undefined) params.set('offset', String(query.offset));

  const qs = params.toString();
  const resp = await fetch(`/api/v1/bastion/audits${qs ? `?${qs}` : ''}`, {
    method: 'GET',
    headers: {
      Accept: 'application/json',
      ...getAuthHeaders(),
    },
  });

  if (resp.status === 401) {
    localStorage.removeItem('auth_token');
    localStorage.removeItem('auth_user');
    window.location.href = `/login?redirect=${encodeURIComponent(window.location.pathname)}`;
    throw new Error('登录已过期，请重新登录');
  }

  const body = (await resp.json()) as {
    code?: number;
    message?: string;
    data?: SSHExecAudit[];
    total?: number;
  };
  if (!resp.ok || (body.code !== undefined && body.code !== 0)) {
    throw new Error(body.message || `查询审计日志失败 (${resp.status})`);
  }

  return {
    items: Array.isArray(body.data) ? body.data : [],
    total: typeof body.total === 'number' ? body.total : 0,
  };
}

/**
 * 携带 Authorization Header 拉取指定审计记录的 Asciinema v2 .cast 录像纯文本，
 * 供前端构造 Blob URL 传给 asciinema-player 回放。
 */
export async function fetchAuditCast(auditId: number): Promise<string> {
  const resp = await fetch(`/api/v1/bastion/audits/${auditId}/cast`, {
    method: 'GET',
    headers: {
      ...getAuthHeaders(),
    },
  });

  if (!resp.ok) {
    let errMsg = `加载录像失败 (${resp.status})`;
    try {
      const errBody = (await resp.json()) as { message?: string };
      if (errBody.message) {
        errMsg = errBody.message;
      }
    } catch {
      // ignore non-json error body
    }
    throw new Error(errMsg);
  }

  return resp.text();
}
