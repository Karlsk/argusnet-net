import client from './client';

export type ProviderType = 'kafka' | 'influxdb' | 'prometheus' | 'webhook' | 'zabbix';
export type ProviderCategory = 'alert' | 'topology' | 'metric';

export interface KafkaConfig {
  brokers: string;
  topic: string;
  group_id: string;
  initial_offset?: 'oldest' | 'latest';
  sasl_user?: string;
  sasl_pass?: string;
}

export interface InfluxDBConfig {
  version?: 'v1' | 'v2' | 'auto';
  url: string;
  token?: string;
  org?: string;
  bucket?: string;
  database?: string;
  retention_policy?: string;
  username?: string;
  password?: string;
  timeout_seconds?: number;
}

export interface DataProvider {
  id: string;
  name: string;
  provider_type: ProviderType;
  category: ProviderCategory;
  enabled: boolean;
  config: string | Record<string, any>;
  status: 'HEALTHY' | 'ERROR' | 'DISCONNECTED' | 'IDLE';
  last_sync_at?: string;
  last_error?: string;
  description?: string;
  created_at: string;
  updated_at: string;
}

export interface CreateProviderPayload {
  name: string;
  provider_type: ProviderType;
  category: ProviderCategory;
  enabled: boolean;
  config: Record<string, any>;
  description?: string;
}

/** 获取所有数据源列表 */
export async function fetchProviders(): Promise<DataProvider[]> {
  const { data } = await client.get<DataProvider[]>('/api/v1/providers');
  return data;
}

/** 获取单个数据源详情 */
export async function fetchProvider(id: string): Promise<DataProvider> {
  const { data } = await client.get<DataProvider>(`/api/v1/providers/${id}`);
  return data;
}

/** 创建数据源 */
export async function createProvider(payload: CreateProviderPayload): Promise<DataProvider> {
  const { data } = await client.post<DataProvider>('/api/v1/providers', payload);
  return data;
}

/** 更新数据源 */
export async function updateProvider(id: string, payload: CreateProviderPayload): Promise<DataProvider> {
  const { data } = await client.put<DataProvider>(`/api/v1/providers/${id}`, payload);
  return data;
}

/** 删除数据源 */
export async function deleteProvider(id: string): Promise<void> {
  await client.delete(`/api/v1/providers/${id}`);
}

/** 测试数据源连通性 */
export async function testProvider(id: string): Promise<{ connected: boolean; message: string }> {
  const { data } = await client.post<{ connected: boolean; message: string }>(`/api/v1/providers/${id}/test`);
  return data;
}
