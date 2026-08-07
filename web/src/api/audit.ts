import client from './client';
import type { AuditData, AuditEntry } from './types';

/** 查询审计日志 — GET /api/v1/audit */
export async function fetchAudit(
  limit: number = 50,
  action?: string,
  snapshot?: string
): Promise<AuditEntry[]> {
  const params: Record<string, string | number> = { limit };
  if (action) params.action = action;
  if (snapshot) params.snapshot = snapshot;

  const { data } = await client.get<AuditData>('/api/v1/audit', { params });
  return data.audit || [];
}
