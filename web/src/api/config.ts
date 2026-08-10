import client from './client';

export interface SystemConfig {
  sync_enabled: boolean;
  sync_interval: string;
  event_bus_mode: string;
  channel_buffer: number;
  snapshot_retention_days: number;
  snapshot_max_active: number;
  auto_checkpoint: boolean;
  rate_limit_rps: number;
  rate_limit_burst: number;
  cb_failure_threshold: number;
  cb_cooldown_seconds: number;
}

/** 获取当前系统设置 — GET /api/v1/config */
export async function fetchSystemConfig(): Promise<SystemConfig> {
  const { data } = await client.get<SystemConfig>('/api/v1/config');
  return data;
}

/** 保存系统设置 — POST /api/v1/config */
export async function saveSystemConfig(cfg: SystemConfig): Promise<void> {
  await client.post('/api/v1/config', cfg);
}
