import client from './client';
import type { SnapshotListData, SnapshotDiffData, SnapshotItem } from './types';

/** 列出所有快照 — GET /api/v1/snapshot */
export async function listSnapshots(): Promise<SnapshotItem[]> {
  const { data } = await client.get<SnapshotListData>('/api/v1/snapshot');
  return data.snapshots || [];
}

/** 创建快照 — POST /api/v1/snapshot */
export async function createSnapshot(name: string, description?: string): Promise<void> {
  await client.post('/api/v1/snapshot', { name, description });
}

/** 删除快照 — DELETE /api/v1/snapshot/:name */
export async function deleteSnapshot(name: string): Promise<void> {
  await client.delete(`/api/v1/snapshot/${encodeURIComponent(name)}`);
}

/** 恢复快照 — POST /api/v1/snapshot/restore */
export async function restoreSnapshot(name: string): Promise<void> {
  await client.post('/api/v1/snapshot/restore', { name });
}

/** 快照对比 — GET /api/v1/snapshot/diff */
export async function diffSnapshots(
  a: string,
  b: string
): Promise<SnapshotDiffData> {
  const { data } = await client.get<SnapshotDiffData>('/api/v1/snapshot/diff', {
    params: { a, b },
  });
  return data;
}

/** 修改快照描述 — PUT /api/v1/snapshot/:name */
export async function updateSnapshotDescription(
  name: string,
  description: string
): Promise<void> {
  await client.put(`/api/v1/snapshot/${encodeURIComponent(name)}`, {
    description,
  });
}
