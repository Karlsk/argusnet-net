import client from './client';
import type { SyncResultData } from './types';

/** 触发全量同步 — POST /api/v1/sync */
export async function triggerFullSync(): Promise<SyncResultData> {
  const { data } = await client.post<SyncResultData>('/api/v1/sync', {
    action: 'full',
  });
  return data;
}
