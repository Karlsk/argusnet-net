import axios from 'axios';
import type { ApiResponse } from './types';

/**
 * Axios 实例 — 统一 API 请求客户端
 * 
 * 开发环境通过 Vite proxy 转发到 Go 后端 (:8080)
 * 生产环境同源部署，baseURL 为空
 */
const client = axios.create({
  timeout: 30000,
  headers: {
    'Content-Type': 'application/json',
  },
});

/**
 * 请求拦截器 — 自动附加本地存储的 JWT Token
 */
client.interceptors.request.use((config) => {
  const token = localStorage.getItem('auth_token');
  if (token) {
    config.headers.Authorization = `Bearer ${token}`;
  }
  return config;
});

/**
 * 响应拦截器 — 解包后端统一格式 {code, message, data}
 * 
 * code === 0 → 返回 data
 * code !== 0 → 抛出带 message 的错误
 */
client.interceptors.response.use(
  (response) => {
    const body = response.data as ApiResponse;

    // 健康检查等非标准响应直接透传
    if (body.code === undefined) {
      return response;
    }

    if (body.code !== 0) {
      return Promise.reject(new Error(body.message || 'unknown error'));
    }

    // 解包 data 层，让调用方直接拿到业务数据
    return { ...response, data: body.data };
  },
  (error) => {
    if (error.response) {
      // 捕获 401 未认证
      if (error.response.status === 401) {
        localStorage.removeItem('auth_token');
        localStorage.removeItem('auth_user');
        const currentPath = window.location.pathname;
        if (currentPath !== '/login' && !currentPath.startsWith('/oauth/callback')) {
          const redirect = encodeURIComponent(currentPath + window.location.search);
          window.location.href = `/login?redirect=${redirect}`;
        }
      }

      const body = error.response.data as ApiResponse;
      return Promise.reject(new Error(body?.message || error.message));
    }
    return Promise.reject(error);
  }
);

export default client;
