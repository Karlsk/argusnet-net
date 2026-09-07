import client from './client';

export interface ConnectorItem {
  name: string;
  type: string;
  config: any;
  entity_types: string[];
  priority: number;
  status: 'active' | 'disabled' | 'error';
  last_ping?: string;
}

/** 获取连接器列表 — GET /api/v1/connectors */
export async function fetchConnectors(): Promise<ConnectorItem[]> {
  const { data } = await client.get<ConnectorItem[]>('/api/v1/connectors');
  return data;
}

/** 保存/更新单个连接器配置 — PUT /api/v1/connectors/:name */
export async function updateConnector(
  name: string,
  payload: { config: any; entity_types: string[]; priority: number }
): Promise<void> {
  await client.put(`/api/v1/connectors/${name}`, {
    config: payload.config,
    entity_types: payload.entity_types,
    priority: payload.priority,
  });
}

/** 触发连接器连通性测试 — POST /api/v1/connectors/:name/test */
export async function testConnector(
  name: string,
  payload: { type: string; config: any; entity_types: string[] }
): Promise<void> {
  await client.post(`/api/v1/connectors/${name}/test`, payload);
}

/** 切换连接器启停状态 — PATCH /api/v1/connectors/:name/status */
export async function toggleConnectorStatus(
  name: string,
  enabled: boolean
): Promise<void> {
  await client.patch(`/api/v1/connectors/${name}/status`, { enabled });
}

