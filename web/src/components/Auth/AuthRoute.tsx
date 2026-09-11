import { useEffect, useState } from 'react';
import { Navigate, Outlet, useLocation } from 'react-router-dom';
import { Spin } from 'antd';
import { getToken, fetchAuthConfig, fetchCurrentUser } from '../../api/auth';

export default function AuthRoute() {
  const location = useLocation();
  const [checking, setChecking] = useState(true);
  const [authorized, setAuthorized] = useState(false);

  useEffect(() => {
    let isMounted = true;

    async function checkAuth() {
      try {
        const token = getToken();

        // 1. 获取系统认证配置
        const cfg = await fetchAuthConfig().catch(() => null);
        if (cfg && !cfg.auth_enabled) {
          if (isMounted) {
            setAuthorized(true);
            setChecking(false);
          }
          return;
        }

        // 2. 若全局启用了认证，检查 Token
        if (!token) {
          if (isMounted) {
            setAuthorized(false);
            setChecking(false);
          }
          return;
        }

        // 3. 校验 Token 凭证有效性
        const u = await fetchCurrentUser().catch(() => null);
        if (isMounted) {
          // 如果拉到了用户，或者有本地 Token（弱网容错），则认证通过
          setAuthorized(Boolean(u || token));
          setChecking(false);
        }
      } catch {
        if (isMounted) {
          setAuthorized(Boolean(getToken()));
          setChecking(false);
        }
      }
    }

    checkAuth();

    return () => {
      isMounted = false;
    };
  }, [location.pathname]);

  if (checking) {
    return (
      <div style={{ height: '100vh', display: 'flex', alignItems: 'center', justifyContent: 'center', background: 'var(--bg-base)' }}>
        <Spin size="large" tip="正在校验身份授权..." />
      </div>
    );
  }

  if (!authorized) {
    const redirect = encodeURIComponent(location.pathname + location.search);
    return <Navigate to={`/login?redirect=${redirect}`} replace />;
  }

  return <Outlet />;
}
