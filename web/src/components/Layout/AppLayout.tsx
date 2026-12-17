import { useState, useEffect, useCallback } from 'react';
import { Layout, Menu, Typography, Space, Button, Tooltip, Avatar, Dropdown, Tag, Popover, Divider } from 'antd';
import {
  DashboardOutlined,
  ApartmentOutlined,
  CameraOutlined,
  SyncOutlined,
  AlertOutlined,
  FireOutlined,
  SunOutlined,
  MoonOutlined,
  SettingOutlined,
  SlidersOutlined,
  BranchesOutlined,
  PlayCircleOutlined,
  FilterOutlined,
  ApiOutlined,
  UserOutlined,
  LogoutOutlined,
  KeyOutlined,
  TeamOutlined,
  FundProjectionScreenOutlined,
  LoadingOutlined,
  ReloadOutlined,
  CodeOutlined,
  DatabaseOutlined,
} from '@ant-design/icons';
import { useNavigate, useLocation, Outlet } from 'react-router-dom';
import { checkHealth } from '../../api/health';
import { useTheme } from '../../hooks/useTheme';
import { TwinLogo } from '../Common/TwinLogo';
import { getCachedUser, fetchCurrentUser, logout, type User } from '../../api/auth';
import ChangePasswordModal from '../Auth/ChangePasswordModal';

const { Sider, Header, Content } = Layout;
const { Text } = Typography;

const menuItems = [
  {
    key: '/',
    icon: <DashboardOutlined />,
    label: 'Dashboard',
  },
  {
    key: '/screen',
    icon: <FundProjectionScreenOutlined />,
    label: '大屏态势',
  },
  {
    key: '/topology',
    icon: <ApartmentOutlined />,
    label: '拓扑图',
  },
  {
    key: '/incidents',
    icon: <FireOutlined />,
    label: '事件中心',
  },
  {
    key: 'alerts-group',
    icon: <AlertOutlined />,
    label: '告警治理',
    children: [
      {
        key: '/alerts/feed',
        icon: <SyncOutlined />,
        label: '告警动态流',
      },
      {
        key: '/alerts/filter',
        icon: <FilterOutlined />,
        label: '告警过滤',
      },
      {
        key: '/alerts/dedup',
        icon: <SlidersOutlined />,
        label: '告警去重',
      },
      {
        key: '/alerts/correlation',
        icon: <BranchesOutlined />,
        label: '事件关联',
      },
      {
        key: '/alerts/simulator',
        icon: <PlayCircleOutlined />,
        label: '告警风暴模拟器',
      },
    ],
  },
  {
    key: '/providers',
    icon: <ApiOutlined />,
    label: '数据源',
  },
  {
    key: '/snapshots',
    icon: <CameraOutlined />,
    label: '快照管理',
  },
  {
    key: '/sync',
    icon: <SyncOutlined />,
    label: '同步控制',
  },
  {
    key: '/cmdb/devices',
    icon: <DatabaseOutlined />,
    label: '设备资产',
  },
  {
    key: '/bastion',
    icon: <CodeOutlined />,
    label: '堡垒机审计',
  },
  {
    key: '/users',
    icon: <TeamOutlined />,
    label: '用户管理',
  },
  {
    key: '/settings',
    icon: <SettingOutlined />,
    label: '系统设置',
  },
];

export default function AppLayout() {
  const navigate = useNavigate();
  const location = useLocation();
  const [collapsed, setCollapsed] = useState(false);
  const [healthy, setHealthy] = useState<boolean | null>(null);
  const [healthLatency, setHealthLatency] = useState<number | undefined>(undefined);
  const [healthVersion, setHealthVersion] = useState<string>('v2.0.0');
  const [lastCheckedTime, setLastCheckedTime] = useState<string>('');
  const [isCheckingHealth, setIsCheckingHealth] = useState(false);
  const [currentUser, setCurrentUser] = useState<User | null>(getCachedUser());
  const [changePasswordOpen, setChangePasswordOpen] = useState(false);
  const { resolvedMode, toggleTheme } = useTheme();

  useEffect(() => {
    fetchCurrentUser().then((u) => {
      if (u) setCurrentUser(u);
    });
  }, []);

  const pollHealth = useCallback(async () => {
    setIsCheckingHealth(true);
    try {
      const res = await checkHealth();
      setHealthy(res.ok);
      setHealthLatency(res.latency);
      if (res.info?.version) {
        setHealthVersion(res.info.version);
      }
      const now = new Date();
      const hh = String(now.getHours()).padStart(2, '0');
      const mm = String(now.getMinutes()).padStart(2, '0');
      const ss = String(now.getSeconds()).padStart(2, '0');
      setLastCheckedTime(`${hh}:${mm}:${ss}`);
    } finally {
      setIsCheckingHealth(false);
    }
  }, []);

  useEffect(() => {
    pollHealth();
    const timer = setInterval(pollHealth, 60000);
    return () => clearInterval(timer);
  }, [pollHealth]);

  return (
    <Layout style={{ height: '100vh' }}>
      <Sider
        theme={resolvedMode}
        collapsible
        collapsed={collapsed}
        onCollapse={setCollapsed}
        width={220}
        style={{
          borderRight: '1px solid var(--border-color)',
        }}
      >
        {/* Logo */}
        <div
          style={{
            height: 64,
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'center',
            borderBottom: '1px solid var(--border-color)',
            gap: 10,
          }}
        >
          <TwinLogo size={26} />
          {!collapsed && (
            <Text
              strong
              style={{
                color: 'var(--text-primary)',
                fontSize: 15,
                whiteSpace: 'nowrap',
              }}
            >
              网络智能运维平台
            </Text>
          )}
        </div>

        <Menu
          theme={resolvedMode}
          mode="inline"
          selectedKeys={[location.pathname]}
          defaultOpenKeys={['alerts-group']}
          items={menuItems}
          onClick={({ key }) => navigate(key)}
          style={{
            background: 'transparent',
            borderRight: 'none',
            marginTop: 8,
          }}
        />
      </Sider>

      <Layout>
        <Header
          style={{
            background: 'var(--bg-elevated)',
            borderBottom: '1px solid var(--border-color)',
            padding: '0 24px',
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'flex-end',
            height: 56,
            lineHeight: '56px',
          }}
        >
          <Space size={16}>
            {/* <Tooltip title="以深色大屏态势展示网络孪生拓扑与故障推演">
              <Button
                type="primary"
                ghost
                size="small"
                icon={<FundProjectionScreenOutlined />}
                onClick={() => window.open('/screen', '_blank')}
                style={{
                  fontSize: 12,
                  borderColor: '#1890ff',
                }}
              >
                大屏态势
              </Button>
            </Tooltip> */}
            <Tooltip title={resolvedMode === 'dark' ? '切换浅色模式' : '切换深色模式'}>
              <Button
                type="text"
                icon={resolvedMode === 'dark' ? <SunOutlined /> : <MoonOutlined />}
                onClick={toggleTheme}
                style={{ color: 'var(--text-secondary)', fontSize: 16 }}
              />
            </Tooltip>
            {/* 系统服务健康状态 (现代化 Popover 卡片式指示器) */}
            <Popover
              placement="bottomRight"
              arrow
              content={
                <div style={{ width: 230, padding: '4px 0' }}>
                  <div
                    style={{
                      display: 'flex',
                      alignItems: 'center',
                      justifyContent: 'space-between',
                      marginBottom: 10,
                      paddingBottom: 8,
                      borderBottom: '1px solid var(--border-color)',
                    }}
                  >
                    <Space size={6}>
                      <span
                        className={`status-dot ${healthy === true ? 'online' : healthy === false ? 'offline' : ''}`}
                        style={{ margin: 0 }}
                      />
                      <Text strong style={{ fontSize: 13, color: 'var(--text-primary)' }}>
                        {healthy === null
                          ? '正在检测服务...'
                          : healthy
                            ? '系统运行正常'
                            : '后端服务无法连接'}
                      </Text>
                    </Space>
                    {isCheckingHealth && <LoadingOutlined style={{ fontSize: 12, color: 'var(--text-secondary)' }} />}
                  </div>

                  <div style={{ display: 'flex', flexDirection: 'column', gap: 7, fontSize: 12 }}>
                    <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                      <Text style={{ color: 'var(--text-secondary)' }}>API 网关</Text>
                      <Tag
                        color={healthy ? 'success' : healthy === false ? 'error' : 'default'}
                        style={{ margin: 0, padding: '0 6px', fontSize: 11, borderRadius: 4 }}
                      >
                        {healthy === null ? '检测中' : healthy ? 'Connected' : 'Disconnected'}
                      </Tag>
                    </div>

                    <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                      <Text style={{ color: 'var(--text-secondary)' }}>响应时延 (RTT)</Text>
                      <Text style={{ fontFamily: 'monospace', fontWeight: 600, color: healthLatency && healthLatency < 100 ? '#52c41a' : 'var(--text-primary)' }}>
                        {healthLatency !== undefined ? `${healthLatency} ms` : '-'}
                      </Text>
                    </div>

                    <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                      <Text style={{ color: 'var(--text-secondary)' }}>核心引擎版本</Text>
                      <Text code style={{ fontSize: 11, margin: 0 }}>
                        {healthVersion}
                      </Text>
                    </div>

                    <div
                      style={{
                        display: 'flex',
                        justifyContent: 'space-between',
                        alignItems: 'center',
                        marginTop: 4,
                        paddingTop: 8,
                        borderTop: '1px dashed var(--border-color)',
                      }}
                    >
                      <Text style={{ color: 'var(--text-secondary)', fontSize: 11 }}>
                        检测于 {lastCheckedTime || '-'}
                      </Text>
                      <Button
                        type="link"
                        size="small"
                        icon={<ReloadOutlined style={{ fontSize: 11 }} />}
                        loading={isCheckingHealth}
                        style={{ padding: 0, height: 'auto', fontSize: 11 }}
                        onClick={(e) => {
                          e.stopPropagation();
                          pollHealth();
                        }}
                      >
                        刷新
                      </Button>
                    </div>
                  </div>
                </div>
              }
            >
              <div
                style={{
                  display: 'flex',
                  alignItems: 'center',
                  gap: 6,
                  padding: '4px 8px',
                  borderRadius: 6,
                  cursor: 'pointer',
                  transition: 'all 0.2s',
                  background: healthy === false ? 'rgba(239, 68, 68, 0.12)' : 'rgba(255, 255, 255, 0.03)',
                  border: healthy === false ? '1px solid rgba(239, 68, 68, 0.3)' : '1px solid transparent',
                }}
              >
                <span
                  className={`status-dot ${healthy === true ? 'online' : healthy === false ? 'offline' : ''}`}
                  style={{ margin: 0 }}
                />
                {healthy === false && (
                  <Text style={{ color: '#ff4d4f', fontSize: 12, fontWeight: 500 }}>服务离线</Text>
                )}
                {healthy === null && (
                  <Text style={{ color: 'var(--text-secondary)', fontSize: 12 }}>检测中...</Text>
                )}
              </div>
            </Popover>

            <Divider type="vertical" style={{ height: 18, margin: '0 4px', borderColor: 'var(--border-color)' }} />

            {/* 用户身份与退出菜单 */}
            {currentUser && (
              <Dropdown
                menu={{
                  items: [
                    {
                      key: 'user-info',
                      label: (
                        <div style={{ padding: '4px 0' }}>
                          <div style={{ fontWeight: 600, color: 'var(--text-primary)' }}>{currentUser.name}</div>
                          <div style={{ fontSize: 12, color: 'var(--text-secondary)' }}>@{currentUser.username}</div>
                        </div>
                      ),
                      disabled: true,
                    },
                    {
                      key: 'change-password',
                      icon: <KeyOutlined />,
                      label: '修改密码',
                      onClick: () => setChangePasswordOpen(true),
                    },
                    { type: 'divider' },
                    {
                      key: 'logout',
                      icon: <LogoutOutlined />,
                      danger: true,
                      label: '退出登录',
                      onClick: logout,
                    },
                  ],
                }}
                placement="bottomRight"
                arrow
              >
                <div
                  style={{
                    display: 'flex',
                    alignItems: 'center',
                    gap: 8,
                    cursor: 'pointer',
                    padding: '4px 8px',
                    borderRadius: 6,
                    background: 'rgba(255, 255, 255, 0.04)',
                    border: '1px solid var(--border-color)',
                  }}
                >
                  <Avatar
                    size="small"
                    icon={<UserOutlined />}
                    src={currentUser.avatar || undefined}
                    style={{ backgroundColor: '#1677ff' }}
                  />
                  <Text style={{ color: 'var(--text-primary)', fontSize: 13, fontWeight: 500 }}>
                    {currentUser.name || currentUser.username}
                  </Text>
                  <Tag
                    color={
                      currentUser.role === 'admin'
                        ? 'gold'
                        : currentUser.role === 'operator'
                          ? 'cyan'
                          : 'default'
                    }
                    style={{ margin: 0, fontSize: 11, padding: '0 6px', textTransform: 'capitalize' }}
                  >
                    {currentUser.role}
                  </Tag>
                </div>
              </Dropdown>
            )}
          </Space>
        </Header>

        <Content
          style={{
            background: 'var(--bg-base)',
            overflow: 'auto',
          }}
        >
          <Outlet />
        </Content>
      </Layout>

      {/* 修改密码弹窗 */}
      <ChangePasswordModal
        open={changePasswordOpen}
        onCancel={() => setChangePasswordOpen(false)}
      />
    </Layout>
  );
}
