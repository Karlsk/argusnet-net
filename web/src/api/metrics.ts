import client from './client';

export interface MetricDataPoint {
  time: string;
  value: number;
}

export interface MetricQueryResponse {
  target: string;
  metric: string;
  unit: string;
  source: 'influxdb' | 'mock';
  latest: number;
  peak: number;
  average: number;
  series: MetricDataPoint[];
}

/** 查询特定网络节点或接口的时序遥测指标 */
export async function fetchMetricSeries(
  target: string,
  metric: string = 'cpu',
  range: string = '1h'
): Promise<MetricQueryResponse> {
  const { data } = await client.get<MetricQueryResponse>('/api/v1/metrics/query', {
    params: { target, metric, range },
  });
  return data;
}
