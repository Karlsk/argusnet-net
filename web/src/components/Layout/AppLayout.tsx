import { useState, useEffect } from 'react';
import { Layout, Menu, Typography, Space, Button, Tooltip } from 'antd';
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
  ClusterOutlined,
  SlidersOutlined,
  BranchesOutlined,
  PlayCircleOutlined,
  FilterOutlined,
  ApiOutlined,
} from '@ant-design/icons';
import { useNavigate, useLocation, Outlet } from 'react-router-dom';
import { checkHealth } from '../../api/health';
import { useTheme } from '../../hooks/useTheme';

const { Sider, Header, Content } = Layout;
const { Text } = Typography;

const menuItems = [
  {
    key: '/',
    icon: <DashboardOutlined />,
    label: 'Dashboard',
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
        label: '告警动态流 (Feed)',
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
    label: '数据源 (Providers)',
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
  const { resolvedMode, toggleTheme } = useTheme();

  useEffect(() => {
    const poll = async () => {
      const ok = await checkHealth();
      setHealthy(ok);
    };
    poll();
    const timer = setInterval(poll, 60000);
    return () => clearInterval(timer);
  }, []);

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
          <ClusterOutlined
            style={{ fontSize: 24, color: 'var(--color-primary)' }}
          />
          {!collapsed && (
            <Text
              strong
              style={{
                color: 'var(--text-primary)',
                fontSize: 15,
                whiteSpace: 'nowrap',
              }}
            >
              Network Twin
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
            justifyContent: 'space-between',
            height: 56,
            lineHeight: '56px',
          }}
        >
          <Text style={{ color: 'var(--text-secondary)', fontSize: 14 }}>
            网络数字孪生平台
          </Text>
          <Space size={12}>
            <Tooltip title={resolvedMode === 'dark' ? '切换浅色模式' : '切换深色模式'}>
              <Button
                type="text"
                icon={resolvedMode === 'dark' ? <SunOutlined /> : <MoonOutlined />}
                onClick={toggleTheme}
                style={{ color: 'var(--text-secondary)', fontSize: 16 }}
              />
            </Tooltip>
            <Space size={6}>
              <span
                className={`status-dot ${healthy === true ? 'online' : healthy === false ? 'offline' : ''}`}
              />
              <Text style={{ color: 'var(--text-secondary)', fontSize: 13 }}>
                {healthy === null
                  ? '检测中...'
                  : healthy
                    ? '服务在线'
                    : '服务离线'}
              </Text>
            </Space>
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
    </Layout>
  );
}
