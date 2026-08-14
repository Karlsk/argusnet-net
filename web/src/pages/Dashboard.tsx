import { useState, useEffect } from 'react';
import { Row, Col, Spin } from 'antd';
import {
  ApartmentOutlined,
  NodeIndexOutlined,
  CameraOutlined,
  CheckCircleOutlined,
} from '@ant-design/icons';
import { useNavigate } from 'react-router-dom';
import { fetchTopology } from '../api/topology';
import { listSnapshots } from '../api/snapshot';

interface Stats {
  nodeCount: number;
  snapshotCount: number;
  healthy: boolean;
}

export default function Dashboard() {
  const navigate = useNavigate();
  const [stats, setStats] = useState<Stats>({
    nodeCount: 0,
    snapshotCount: 0,
    healthy: true,
  });
  const [loading, setLoading] = useState(true);

  const loadStats = async () => {
    setLoading(true);
    try {
      const [topo, snapshots] = await Promise.all([
        fetchTopology('Device', 500).catch(() => ({ nodes: [], count: 0 })),
        listSnapshots().catch(() => ({ snapshots: [], active_snapshot: undefined })),
      ]);
      setStats({
        nodeCount: topo.count,
        snapshotCount: snapshots.snapshots?.length ?? 0,
        healthy: true,
      });
    } catch {
      setStats((prev) => ({ ...prev, healthy: false }));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    loadStats();
  }, []);

  const cards = [
    {
      icon: <ApartmentOutlined style={{ color: '#3b82f6' }} />,
      value: stats.nodeCount,
      label: '网络设备',
      color: '#3b82f6',
    },
    {
      icon: <NodeIndexOutlined style={{ color: '#10b981' }} />,
      value: '-',
      label: '网络关系',
      color: '#10b981',
    },
    {
      icon: <CameraOutlined style={{ color: '#f59e0b' }} />,
      value: stats.snapshotCount,
      label: '快照数量',
      color: '#f59e0b',
    },
    {
      icon: <CheckCircleOutlined style={{ color: stats.healthy ? '#10b981' : '#ef4444' }} />,
      value: stats.healthy ? '正常' : '异常',
      label: '服务状态',
      color: stats.healthy ? '#10b981' : '#ef4444',
    },
  ];

  return (
    <div className="page-content">
      <div className="page-header">
        <h1 className="page-title">Dashboard</h1>
      </div>

      <Spin spinning={loading}>
        <Row gutter={[20, 20]}>
          {cards.map((card, idx) => (
            <Col xs={24} sm={12} lg={6} key={idx}>
              <div className="stat-card">
                <div className="stat-icon">{card.icon}</div>
                <div
                  className="stat-value"
                  style={{
                    background: `linear-gradient(135deg, ${card.color}, var(--text-primary))`,
                    WebkitBackgroundClip: 'text',
                    WebkitTextFillColor: 'transparent',
                    backgroundClip: 'text',
                  }}
                >
                  {card.value}
                </div>
                <div className="stat-label">{card.label}</div>
              </div>
            </Col>
          ))}
        </Row>
      </Spin>

      {/* 快捷入口 */}
      <Row gutter={[20, 20]} style={{ marginTop: 32 }}>
        <Col xs={24} md={12}>
          <div
            className="stat-card"
            style={{ cursor: 'pointer' }}
            onClick={() => navigate('/topology')}
          >
            <ApartmentOutlined
              style={{ fontSize: 40, color: '#1677ff', opacity: 0.6 }}
            />
            <h3
              style={{
                color: 'var(--text-primary)',
                marginTop: 16,
                fontSize: 18,
                fontWeight: 600,
              }}
            >
              拓扑可视化
            </h3>
            <p style={{ color: 'var(--text-secondary)', marginTop: 8 }}>
              查看网络设备、接口、链路的图拓扑关系
            </p>
          </div>
        </Col>
        <Col xs={24} md={12}>
          <div
            className="stat-card"
            style={{ cursor: 'pointer' }}
            onClick={() => navigate('/snapshots')}
          >
            <CameraOutlined
              style={{ fontSize: 40, color: '#f59e0b', opacity: 0.6 }}
            />
            <h3
              style={{
                color: 'var(--text-primary)',
                marginTop: 16,
                fontSize: 18,
                fontWeight: 600,
              }}
            >
              快照管理
            </h3>
            <p style={{ color: 'var(--text-secondary)', marginTop: 8 }}>
              创建、恢复、对比网络拓扑快照
            </p>
          </div>
        </Col>
      </Row>
    </div>
  );
}
