import axios from 'axios';

/** 健康检查 — GET /health */
export async function checkHealth(): Promise<boolean> {
  try {
    await axios.get('/health', { timeout: 5000 });
    return true;
  } catch {
    return false;
  }
}
