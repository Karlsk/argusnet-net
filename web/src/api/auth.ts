import client from './client';

export interface User {
  id: number;
  username: string;
  name: string;
  email?: string;
  avatar?: string;
  role: 'admin' | 'operator' | 'viewer';
  auth_source: string;
  created_at?: string;
}

export interface AuthPublicConfig {
  auth_enabled: boolean;
  dev_mode: boolean;
  oauth_enabled: boolean;
  oauth_provider: string;
}

export interface LoginResult {
  token: string;
  user: User;
}

/** 获取系统认证能力配置 */
export async function fetchAuthConfig(): Promise<AuthPublicConfig> {
  const { data } = await client.get<AuthPublicConfig>('/api/v1/auth/config');
  return data || {
    auth_enabled: false,
    dev_mode: false,
    oauth_enabled: false,
    oauth_provider: '',
  };
}

/** 获取 OAuth2 授权跳转地址 */
export async function getOAuthLoginUrl(state?: string): Promise<string> {
  const { data } = await client.get<{ url: string }>('/api/v1/auth/login-url', {
    params: { state },
  });
  return data?.url || '';
}

/** OAuth2 授权码换票 */
export async function oauthCallback(code: string): Promise<LoginResult> {
  const { data } = await client.post<LoginResult>('/api/v1/auth/callback', { code });
  if (data?.token) {
    localStorage.setItem('auth_token', data.token);
    localStorage.setItem('auth_user', JSON.stringify(data.user));
  }
  return data;
}

/** 本地用户名密码登录 */
export async function localLogin(username: string, password: string): Promise<LoginResult> {
  const { data } = await client.post<LoginResult>('/api/v1/auth/login', { username, password });
  if (data?.token) {
    localStorage.setItem('auth_token', data.token);
    localStorage.setItem('auth_user', JSON.stringify(data.user));
  }
  return data;
}

/** 开发模式一键登录 */
export async function devLogin(role: 'admin' | 'operator' | 'viewer'): Promise<LoginResult> {
  const { data } = await client.post<LoginResult>('/api/v1/auth/dev-login', { role });
  if (data?.token) {
    localStorage.setItem('auth_token', data.token);
    localStorage.setItem('auth_user', JSON.stringify(data.user));
  }
  return data;
}

/** 获取当前登录用户信息 */
export async function fetchCurrentUser(): Promise<User | null> {
  try {
    const { data } = await client.get<User>('/api/v1/auth/me');
    if (data) {
      localStorage.setItem('auth_user', JSON.stringify(data));
      return data;
    }
    return null;
  } catch {
    return null;
  }
}

/** 获取当前本地缓存的用户信息 */
export function getCachedUser(): User | null {
  const raw = localStorage.getItem('auth_user');
  if (!raw) return null;
  try {
    return JSON.parse(raw) as User;
  } catch {
    return null;
  }
}

/** 获取本地 Token */
export function getToken(): string | null {
  return localStorage.getItem('auth_token');
}

/** 退出登录 */
export function logout() {
  localStorage.removeItem('auth_token');
  localStorage.removeItem('auth_user');
  window.location.href = '/login';
}

/** 修改个人密码 */
export async function changePassword(oldPassword: string, newPassword: string): Promise<void> {
  await client.post('/api/v1/auth/change-password', {
    old_password: oldPassword,
    new_password: newPassword,
  });
}

export interface UserListResult {
  items: User[];
  total: number;
}

/** 管理员查询用户列表 */
export async function listUsers(params?: { limit?: number; offset?: number }): Promise<UserListResult> {
  const { data } = await client.get<UserListResult>('/api/v1/users', { params });
  return data || { items: [], total: 0 };
}

/** 管理员创建新用户 */
export async function createUser(payload: {
  username: string;
  name: string;
  email?: string;
  role: 'admin' | 'operator' | 'viewer';
  password: string;
}): Promise<User> {
  const { data } = await client.post<User>('/api/v1/users', payload);
  return data;
}

/** 管理员重置指定用户密码 */
export async function resetUserPassword(userId: number, password: string): Promise<void> {
  await client.put(`/api/v1/users/${userId}/password`, { password });
}

/** 管理员修改指定用户角色 */
export async function updateUserRole(userId: number, role: 'admin' | 'operator' | 'viewer'): Promise<void> {
  await client.put(`/api/v1/users/${userId}/role`, { role });
}

/** 管理员删除指定用户 */
export async function deleteUser(userId: number): Promise<void> {
  await client.delete(`/api/v1/users/${userId}`);
}

