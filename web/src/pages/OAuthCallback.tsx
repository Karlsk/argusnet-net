import { useEffect, useState } from 'react';
import { useNavigate, useSearchParams } from 'react-router-dom';
import { Card, Spin, Result, Button } from 'antd';
import { oauthCallback } from '../api/auth';
import { TwinLogo } from '../components/Common/TwinLogo';

export default function OAuthCallback() {
  const navigate = useNavigate();
  const [searchParams] = useSearchParams();
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  useEffect(() => {
    const code = searchParams.get('code');
    const state = searchParams.get('state') || '';

    if (!code) {
      setErrorMsg('未检测到有效的授权码 (Authorization Code)');
      return;
    }

    // 解析目标回跳地址
    let targetRedirect = '/';
    if (state.includes('_')) {
      const parts = state.split('_');
      if (parts.length >= 3) {
        try {
          targetRedirect = decodeURIComponent(parts.slice(2).join('_')) || '/';
        } catch {
          targetRedirect = '/';
        }
      }
    }

    oauthCallback(code)
      .then((res) => {
        if (res?.token) {
          navigate(targetRedirect, { replace: true });
        } else {
          setErrorMsg('未获取到有效的登录令牌');
        }
      })
      .catch((err: unknown) => {
        setErrorMsg(err instanceof Error ? err.message : '授权码换票失败');
      });
  }, [searchParams, navigate]);

  return (
    <div
      style={{
        minHeight: '100vh',
        background: 'radial-gradient(ellipse at top, #142850 0%, #0a0d14 65%, #05070a 100%)',
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'center',
        padding: '24px',
      }}
    >
      <Card
        bordered={false}
        style={{
          width: '100%',
          maxWidth: 420,
          background: 'rgba(20, 24, 36, 0.85)',
          backdropFilter: 'blur(20px)',
          border: '1px solid rgba(255, 255, 255, 0.1)',
          borderRadius: 16,
          textAlign: 'center',
        }}
      >
        {errorMsg ? (
          <Result
            status="error"
            title="身份验证失败"
            subTitle={errorMsg}
            extra={[
              <Button type="primary" key="login" onClick={() => navigate('/login')}>
                返回登录页
              </Button>,
            ]}
          />
        ) : (
          <div style={{ padding: '32px 16px' }}>
            <div style={{ display: 'inline-block', marginBottom: 20 }}>
              <TwinLogo size={52} />
            </div>
            <Spin size="large" />
            <div style={{ color: '#fff', fontSize: 16, fontWeight: 500, marginTop: 24 }}>
              正在校验企业身份凭证...
            </div>
            <div style={{ color: 'rgba(255, 255, 255, 0.45)', fontSize: 13, marginTop: 8 }}>
              正在安全签发平台会话与权限上下文
            </div>
          </div>
        )}
      </Card>
    </div>
  );
}
