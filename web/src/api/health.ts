import axios from 'axios';

export interface HealthInfo {
  status: string;
  timestamp: string;
  version: string;
}

export interface HealthCheckResult {
  ok: boolean;
  latency?: number;
  info?: HealthInfo;
}

/** 健康检查 — GET /health */
export async function checkHealth(): Promise<HealthCheckResult> {
  const start = performance.now();
  try {
    const res = await axios.get<HealthInfo>('/health', { timeout: 5000 });
    const latency = Math.round(performance.now() - start);
    return {
      ok: res.data?.status === 'ok',
      latency,
      info: res.data,
    };
  } catch {
    return {
      ok: false,
    };
  }
}
