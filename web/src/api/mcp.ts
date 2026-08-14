import client from './client';

export interface MCPParameter {
  name: string;
  type: string;
  required: boolean;
  description: string;
  example?: string;
}

export interface MCPToolItem {
  name: string;
  display_name: string;
  description: string;
  category: string;
  type: 'read_only' | 'write';
  risk_level: 'low' | 'medium' | 'high';
  parameters: MCPParameter[];
  example_usage: string;
}

export interface MCPToolsResponse {
  total_tools: number;
  read_only_count: number;
  write_count: number;
  protocol: string;
  tools: MCPToolItem[];
  client_configs: Record<string, any>;
}

/** 获取 MCP 工具列表与接入配置 — GET /api/v1/mcp/tools */
export async function fetchMCPTools(): Promise<MCPToolsResponse> {
  const { data } = await client.get<MCPToolsResponse>('/api/v1/mcp/tools');
  return data;
}
