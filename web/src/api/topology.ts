import client from './client';
import type { TopologyData } from './types';

/** 查询图拓扑 — GET /api/v1/topology */
export async function fetchTopology(
  label: string = 'Device',
  limit: number = 100
): Promise<TopologyData> {
  const { data } = await client.get<TopologyData>('/api/v1/topology', {
    params: { label, limit },
  });
  return data;
}

/** 查询全部标签的拓扑节点（多 Label 批量查询） */
export async function fetchAllTopology(
  labels: string[],
  limit: number = 200
): Promise<TopologyData> {
  const results = await Promise.all(
    labels.map((label) => fetchTopology(label, limit))
  );

  const allNodes = results.flatMap((r) => r.nodes);
  return { nodes: allNodes, count: allNodes.length };
}
