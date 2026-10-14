import client from './client';

export interface SystemConfig {
  sync_enabled: boolean;
  sync_interval: string;
  event_bus_mode: string;
  channel_buffer: number;
  device_config_sync_enabled?: boolean;
  // Kafka 拓扑数据源 (DataSource Layer) — 修改后需重启生效
  kafka_enabled: boolean;
  kafka_brokers: string;
  kafka_topic: string;
  kafka_group_id: string;
  // 监控告警 Kafka 数据源 (Alert Stream Layer) — 修改后需重启生效
  alert_kafka_enabled: boolean;
  alert_kafka_brokers: string;
  alert_kafka_topic: string;
  alert_kafka_group_id: string;
  // EventBus Kafka 配置 — 当 event_bus_mode="kafka" 时生效，修改后需重启生效
  event_bus_kafka_brokers: string;
  event_bus_kafka_topic: string;
  event_bus_kafka_group_id: string;
  // 快照管理
  snapshot_retention_days: number;
  snapshot_max_active: number;
  auto_checkpoint: boolean;
  // 安全与限流
  rate_limit_rps: number;
  rate_limit_burst: number;
  cb_failure_threshold: number;
  cb_cooldown_seconds: number;
  // 智能排障与 RCA 策略 (AIOps & Root Cause Analysis)
  rca_auto_analyze?: boolean;
  rca_strategy?: 'sop' | 'ai' | 'hybrid';
  rca_trigger_severity?: 'all' | 'critical_only' | 'major_critical';
  rca_timeout_seconds?: number;
  rca_max_concurrent_tasks?: number;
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
