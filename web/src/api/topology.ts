import client from './client';
import type { TopologyData, TopologyTimelineData, BlastRadiusResult } from './types';

/** 查询图拓扑 — GET /api/v1/topology，可指定 snapshot 历史快照 */
export async function fetchTopology(
  label: string = 'Device',
  limit: number = 100,
  snapshot?: string
): Promise<TopologyData> {
  const params: Record<string, unknown> = { label, limit };
  if (snapshot) {
    params.snapshot = snapshot;
  }
  const { data } = await client.get<TopologyData>('/api/v1/topology', { params });
  return data;
}

/** 查询全部标签的拓扑节点（多 Label 批量查询），支持历史快照 */
export async function fetchAllTopology(
  labels: string[],
  limit: number = 200,
  snapshot?: string
): Promise<TopologyData> {
  const results = await Promise.all(
    labels.map((label) => fetchTopology(label, limit, snapshot))
  );

  const allNodes = results.flatMap((r) => r.nodes);
  return {
    nodes: allNodes,
    count: allNodes.length,
    snapshot,
  };
}

/** 获取拓扑回放时间轴数据 — GET /api/v1/topology/timeline */
export async function fetchTopologyTimeline(params?: {
  start_time?: string;
  end_time?: string;
  limit?: number;
}): Promise<TopologyTimelineData> {
  const { data } = await client.get<TopologyTimelineData>('/api/v1/topology/timeline', {
    params,
  });
  return data;
}

/** 查询拓扑持久化坐标字典 — GET /api/v1/topology/layout */
export async function fetchTopologyLayout(view: string = 'default'): Promise<Record<string, { x: number; y: number }>> {
  const { data } = await client.get<{ view: string; positions: Record<string, { x: number; y: number }> }>('/api/v1/topology/layout', {
    params: { view },
  });
  return data?.positions || {};
}

/** 保存全局拓扑节点坐标 — POST /api/v1/topology/layout */
export async function saveTopologyLayout(
  positions: Record<string, { x: number; y: number }>,
  view: string = 'default'
): Promise<{ view: string; saved: number }> {
  const { data } = await client.post<{ view: string; saved: number }>('/api/v1/topology/layout', {
    view,
    positions,
  });
  return data;
}

/** 评估节点故障影响面与爆炸半径 — GET /api/v1/topology/blast-radius */
export async function fetchBlastRadius(
  uri: string,
  depth: number = 3,
  snapshot?: string
): Promise<BlastRadiusResult> {
  const params: Record<string, unknown> = { uri, depth };
  if (snapshot) {
    params.snapshot = snapshot;
  }
  const { data } = await client.get<BlastRadiusResult>('/api/v1/topology/blast-radius', {
    params,
  });
  return data;
}

