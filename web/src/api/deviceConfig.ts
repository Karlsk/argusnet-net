import client from './client';

export interface DeviceConfigBlob {
  config_hash: string;
  content: string;
  content_size: number;
  line_count: number;
  created_at: string;
}

export interface DeviceConfigHistory {
  id: number;
  device_uri: string;
  device_name: string;
  snapshot_name?: string;
  sync_id?: string;
  config_hash: string;
  collected_at: string;
}

export interface DeviceConfigRecord {
  device_uri: string;
  device_name: string;
  snapshot_name?: string;
  sync_id?: string;
  config_hash: string;
  content: string;
  content_size: number;
  line_count: number;
  collected_at: string;
}

export interface DeviceConfigDiffResult {
  hash_a: string;
  hash_b: string;
  is_equal: boolean;
  diff_text: string;
}

/** 获取设备最新运行配置 — GET /api/v1/devices/config/latest?uri=xxx */
export async function fetchLatestDeviceConfig(uri: string): Promise<DeviceConfigRecord> {
  const { data } = await client.get<DeviceConfigRecord>('/api/v1/devices/config/latest', {
    params: { uri },
  });
  return data;
}

/** 获取设备配置历史版本列表 — GET /api/v1/devices/config/history?uri=xxx&limit=50 */
export async function fetchDeviceConfigHistory(
  uri: string,
  limit = 50
): Promise<{ device_uri: string; history: DeviceConfigHistory[]; total: number }> {
  const { data } = await client.get<{
    device_uri: string;
    history: DeviceConfigHistory[];
    total: number;
  }>('/api/v1/devices/config/history', {
    params: { uri, limit },
  });
  return data;
}

/** 根据 Hash 查看配置原始内容 — GET /api/v1/devices/config/blob/:hash */
export async function fetchDeviceConfigBlob(hash: string): Promise<DeviceConfigBlob> {
  const { data } = await client.get<DeviceConfigBlob>(`/api/v1/devices/config/blob/${hash}`);
  return data;
}

/** 对比两份配置的 Diff 差异 — GET /api/v1/devices/config/diff */
export async function diffDeviceConfigs(params: {
  a?: string;
  b?: string;
  device_uri?: string;
  snapshot_a?: string;
  snapshot_b?: string;
}): Promise<DeviceConfigDiffResult> {
  const { data } = await client.get<DeviceConfigDiffResult>('/api/v1/devices/config/diff', {
    params,
  });
  return data;
}

export interface SnapshotDeviceConfigDiffItem {
  device_uri: string;
  device_name: string;
  status: 'modified' | 'added' | 'removed' | 'unchanged';
  hash_a?: string;
  hash_b?: string;
  collected_at_a?: string;
  collected_at_b?: string;
}

export interface SnapshotDeviceConfigDiffResponse {
  snapshot_a: string;
  snapshot_b: string;
  total_devices: number;
  changed_count: number;
  devices: SnapshotDeviceConfigDiffItem[];
}

/** 汇总比对两个快照间所有设备的配置差异 — GET /api/v1/devices/config/snapshot-diff */
export async function fetchSnapshotConfigDiff(
  snapshotA: string,
  snapshotB: string
): Promise<SnapshotDeviceConfigDiffResponse> {
  const { data } = await client.get<SnapshotDeviceConfigDiffResponse>(
    '/api/v1/devices/config/snapshot-diff',
    {
      params: { snapshot_a: snapshotA, snapshot_b: snapshotB },
    }
  );
  return data;
}

