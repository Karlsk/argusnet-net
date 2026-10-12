import { useState, useEffect } from 'react';
import { useNavigate, useSearchParams } from 'react-router-dom';
import { Card, Button, Typography, Space, Divider, message, Tag, Spin, Form, Input } from 'antd';
import {
  SafetyCertificateOutlined,
  LoginOutlined,
  ThunderboltOutlined,
  EyeOutlined,
  CrownOutlined,
  UserOutlined,
  LockOutlined,
} from '@ant-design/icons';
import { TwinLogo } from '../components/Common/TwinLogo';
import {
  fetchAuthConfig,
  getOAuthLoginUrl,
  devLogin,
  localLogin,
  getToken,
  type AuthPublicConfig,
} from '../api/auth';

const { Title } = Typography;

export default function Login() {
  const navigate = useNavigate();
  const [searchParams] = useSearchParams();
  const redirectUrl = searchParams.get('redirect') || '/';

  const [loading, setLoading] = useState(true);
  const [authConfig, setAuthConfig] = useState<AuthPublicConfig | null>(null);
  const [loginLoading, setLoginLoading] = useState(false);

  // 若已登录，直接重定向
  useEffect(() => {
    if (getToken()) {
      navigate(redirectUrl, { replace: true });
      return;
    }

    fetchAuthConfig()
      .then((cfg) => {
        setAuthConfig(cfg);
        // 若系统全局未开启认证，直接进入系统
        if (cfg && !cfg.auth_enabled) {
          navigate(redirectUrl, { replace: true });
        }
      })
      .catch(() => {
        // 网络异常时降级允许使用
      })
      .finally(() => {
        setLoading(false);
      });
  }, [navigate, redirectUrl]);

  // 本地账号密码登录
  const handleLocalLogin = async (values: { username: string; password: string }) => {
    setLoginLoading(true);
    try {
      const res = await localLogin(values.username.trim(), values.password);
      message.success(`欢迎回来，[${res.user.name || res.user.username}]！`);
      navigate(redirectUrl, { replace: true });
    } catch (err: unknown) {
      message.error(`登录失败：${err instanceof Error ? err.message : '账号或密码错误'}`);
    } finally {
      setLoginLoading(false);
    }
  };

  // 发起 OAuth2 授权登录跳转
  const handleOAuthLogin = async () => {
    setLoginLoading(true);
    try {
      const state = `st_${Date.now()}_${encodeURIComponent(redirectUrl)}`;
      const url = await getOAuthLoginUrl(state);
      if (url) {
        window.location.href = url;
      } else {
        message.error('未获取到有效的 OAuth2 授权跳转链接');
      }
    } catch (err: unknown) {
      message.error(`发起 OAuth2 登录失败：${err instanceof Error ? err.message : '网络异常'}`);
    } finally {
      setLoginLoading(false);
    }
  };

  // 开发体验快捷登录
  const handleDevLogin = async (role: 'admin' | 'operator' | 'viewer') => {
    setLoginLoading(true);
    try {
      const res = await devLogin(role);
      message.success(`已作为 [${res.user.name}] 成功登录平台`);
      navigate(redirectUrl, { replace: true });
    } catch (err: unknown) {
      message.error(`开发登录失败：${err instanceof Error ? err.message : '未知错误'}`);
    } finally {
      setLoginLoading(false);
    }
  };

  if (loading) {
    return (
      <div style={{ height: '100vh', display: 'flex', alignItems: 'center', justifyContent: 'center', background: '#0a0d14' }}>
        <Spin size="large" tip="系统加载中..." />
      </div>
    );
  }

  return (
    <div
      style={{
        minHeight: '100vh',
        background: 'radial-gradient(ellipse at top, #142850 0%, #0a0d14 65%, #05070a 100%)',
        display: 'flex',
        flexDirection: 'column',
        alignItems: 'center',
        justifyContent: 'center',
        padding: '24px',
        position: 'relative',
        overflow: 'hidden',
      }}
    >
      {/* 科技背景光效 */}
      <div
        style={{
          position: 'absolute',
          top: '-10%',
          left: '50%',
          transform: 'translateX(-50%)',
          width: 600,
          height: 350,
          background: 'radial-gradient(circle, rgba(22, 119, 255, 0.25) 0%, rgba(19, 194, 194, 0.05) 50%, transparent 70%)',
          pointerEvents: 'none',
          filter: 'blur(40px)',
        }}
      />

      <Card
        bordered={false}
        style={{
          width: '100%',
          maxWidth: 440,
          background: 'rgba(20, 24, 36, 0.82)',
          backdropFilter: 'blur(20px)',
          border: '1px solid rgba(255, 255, 255, 0.1)',
          borderRadius: 16,
          boxShadow: '0 20px 50px rgba(0, 0, 0, 0.5), 0 0 30px rgba(22, 119, 255, 0.1)',
          position: 'relative',
          zIndex: 1,
        }}
      >
        <div style={{ textAlign: 'center', marginBottom: 24 }}>
          <div style={{ display: 'inline-block', marginBottom: 14 }}>
            <TwinLogo size={52} />
          </div>
          <Title level={3} style={{ color: '#fff', margin: 0, letterSpacing: '0.5px' }}>
            网络智能运维平台
          </Title>
          <div style={{ color: 'rgba(255, 255, 255, 0.55)', fontSize: 13, marginTop: 6, letterSpacing: '0.2px' }}>
            AI-Native Network Intelligent Operations Platform
          </div>
        </div>

        {/* 账号密码登录表单 */}
        <Form
          layout="vertical"
          onFinish={handleLocalLogin}
          initialValues={{ username: 'admin', password: '' }}
          requiredMark={false}
        >
          <Form.Item
            name="username"
            rules={[{ required: true, message: '请输入用户名' }]}
            style={{ marginBottom: 16 }}
          >
            <Input
              size="large"
              prefix={<UserOutlined style={{ color: 'rgba(255, 255, 255, 0.45)', marginRight: 6 }} />}
              placeholder="用户名（默认：admin）"
              style={{
                background: 'rgba(255, 255, 255, 0.05)',
                borderColor: 'rgba(255, 255, 255, 0.15)',
                color: '#fff',
                height: 44,
              }}
            />
          </Form.Item>

          <Form.Item
            name="password"
            rules={[{ required: true, message: '请输入登录密码' }]}
            style={{ marginBottom: 20 }}
          >
            <Input.Password
              size="large"
              prefix={<LockOutlined style={{ color: 'rgba(255, 255, 255, 0.45)', marginRight: 6 }} />}
              placeholder="密码（默认：admin123）"
              style={{
                background: 'rgba(255, 255, 255, 0.05)',
                borderColor: 'rgba(255, 255, 255, 0.15)',
                color: '#fff',
                height: 44,
              }}
            />
          </Form.Item>

          <Button
            type="primary"
            htmlType="submit"
            size="large"
            block
            loading={loginLoading}
            icon={<LoginOutlined />}
            style={{
              height: 44,
              fontSize: 15,
              fontWeight: 600,
              background: 'linear-gradient(135deg, #1677ff 0%, #13c2c2 100%)',
              border: 'none',
              boxShadow: '0 4px 14px rgba(22, 119, 255, 0.35)',
            }}
          >
            登 录
          </Button>
        </Form>

        {/* 初始密码提示与加密标识 */}
        <div
          style={{
            display: 'flex',
            justifyContent: 'space-between',
            alignItems: 'center',
            marginTop: 12,
            padding: '0 2px',
            fontSize: 12,
            color: 'rgba(255, 255, 255, 0.45)',
          }}
        >
          <span>初始超管：<span style={{ color: '#13c2c2', fontFamily: 'monospace' }}>admin / admin123</span></span>
          <span>
            <SafetyCertificateOutlined style={{ color: '#52c41a', marginRight: 4 }} />
            bcrypt 安全加密
          </span>
        </div>

        {/* OAuth2 身份登录入口（若配置启用） */}
        {authConfig?.oauth_enabled && (
          <div style={{ marginTop: 20 }}>
            <Divider style={{ borderColor: 'rgba(255, 255, 255, 0.12)', margin: '14px 0', fontSize: 12 }}>
              <span style={{ color: 'rgba(255, 255, 255, 0.45)', fontWeight: 'normal' }}>
                或使用企业单点登录
              </span>
            </Divider>
            <Button
              size="large"
              block
              loading={loginLoading}
              onClick={handleOAuthLogin}
              style={{
                height: 40,
                background: 'rgba(255, 255, 255, 0.04)',
                borderColor: 'rgba(255, 255, 255, 0.2)',
                color: '#fff',
              }}
            >
              企业统一身份登录 (SSO)
            </Button>
          </div>
        )}

        {/* 开发与沙盒模拟一键切换模式 */}
        {authConfig?.dev_mode && (
          <div style={{ marginTop: 20 }}>
            <Divider style={{ borderColor: 'rgba(255, 255, 255, 0.12)', margin: '14px 0', fontSize: 12 }}>
              <span style={{ color: 'rgba(255, 255, 255, 0.45)', fontWeight: 'normal' }}>
                开发环境快捷体验 (Dev Mode)
              </span>
            </Divider>

            <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
              <Button
                block
                loading={loginLoading}
                onClick={() => handleDevLogin('admin')}
                style={{
                  background: 'rgba(255, 255, 255, 0.03)',
                  borderColor: 'rgba(24, 144, 255, 0.25)',
                  color: '#fff',
                  height: 38,
                  textAlign: 'left',
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'space-between',
                }}
              >
                <Space>
                  <CrownOutlined style={{ color: '#faad14' }} />
                  <span style={{ fontWeight: 500 }}>系统管理员 (Admin)</span>
                </Space>
                <Tag color="gold" style={{ margin: 0 }}>一键登录</Tag>
              </Button>

              <Button
                block
                loading={loginLoading}
                onClick={() => handleDevLogin('operator')}
                style={{
                  background: 'rgba(255, 255, 255, 0.03)',
                  borderColor: 'rgba(19, 194, 194, 0.25)',
                  color: '#fff',
                  height: 38,
                  textAlign: 'left',
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'space-between',
                }}
              >
                <Space>
                  <ThunderboltOutlined style={{ color: '#13c2c2' }} />
                  <span style={{ fontWeight: 500 }}>运维工程师 (Operator)</span>
                </Space>
                <Tag color="cyan" style={{ margin: 0 }}>排障与自愈</Tag>
              </Button>

              <Button
                block
                loading={loginLoading}
                onClick={() => handleDevLogin('viewer')}
                style={{
                  background: 'rgba(255, 255, 255, 0.03)',
                  borderColor: 'rgba(255, 255, 255, 0.15)',
                  color: 'rgba(255, 255, 255, 0.8)',
                  height: 38,
                  textAlign: 'left',
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'space-between',
                }}
              >
                <Space>
                  <EyeOutlined style={{ color: '#bfbfbf' }} />
                  <span>值班观察员 (Viewer)</span>
                </Space>
                <Tag color="default" style={{ margin: 0 }}>只读浏览</Tag>
              </Button>
            </div>
          </div>
        )}
      </Card>

      {/* 底部系统信息 */}
      <div style={{ marginTop: 32, textAlign: 'center', color: 'rgba(255, 255, 255, 0.35)', fontSize: 12 }}>
        <div>Network Digital Twin Platform · v2.1.0-alpha</div>
      </div>
    </div>
  );
}
