import client from './client';
import type { SyncResultData } from './types';

/** 触发全量同步 — POST /api/v1/sync */
export async function triggerFullSync(): Promise<SyncResultData> {
  const { data } = await client.post<SyncResultData>('/api/v1/sync', {
    action: 'full',
  });
  return data;
}

export interface SyncLog {
  ID: number;
  SyncType: 'full' | 'incremental';
  Status: 'success' | 'failed';
  NodesCreated: number;
  RelationsCreated: number;
  OrphanEdges: number;
  ErrorMessage: string;
  StartedAt: string;
  CompletedAt: string;
  DurationMs: number;
}

/** 获取同步历史日志记录 — GET /api/v1/sync/logs */
export async function fetchSyncLogs(limit: number = 100): Promise<SyncLog[]> {
  const { data } = await client.get<{ logs: SyncLog[] }>('/api/v1/sync/logs', {
    params: { limit },
  });
  return data.logs || [];
}
