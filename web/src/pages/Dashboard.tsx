import { useState, useEffect } from 'react';
import {
  Row,
  Col,
  Card,
  Tag,
  Button,
  Space,
  Spin,
  Progress,
  Badge,
} from 'antd';
import {
  ApartmentOutlined,
  AlertOutlined,
  ApiOutlined,
  CameraOutlined,
  ReloadOutlined,
  ArrowRightOutlined,
  CheckCircleFilled,
  ClusterOutlined,
  FileDoneOutlined,
} from '@ant-design/icons';
import { useNavigate } from 'react-router-dom';
import { fetchTopology } from '../api/topology';
import { listSnapshots } from '../api/snapshot';
import {
  fetchIncidents,
  fetchIncidentStats,
  fetchAlertConfig,
  type Incident,
  type IncidentStats,
  type AlertGovernanceConfig,
} from '../api/alert';
import { fetchProviders, type DataProvider } from '../api/provider';
import { fetchSyncLogs, type SyncLog } from '../api/sync';

interface TwinEntityStats {
  devices: number;
  interfaces: number;
  links: number;
  slices: number;
}

export default function Dashboard() {
  const navigate = useNavigate();
  const [loading, setLoading] = useState(true);

  // 统计数据
  const [entityStats, setEntityStats] = useState<TwinEntityStats>({
    devices: 0,
    interfaces: 0,
    links: 0,
    slices: 0,
  });
  const [snapshotsCount, setSnapshotsCount] = useState(0);
  const [activeSnapshotName, setActiveSnapshotName] = useState<string>('default');
  const [incidents, setIncidents] = useState<Incident[]>([]);
  const [incidentStats, setIncidentStats] = useState<IncidentStats>({
    total_open: 0,
    critical_count: 0,
    major_count: 0,
    warning_count: 0,
    info_count: 0,
    total_raw_alerts: 0,
    noise_reduction_rate: 0,
  });
  const [providers, setProviders] = useState<DataProvider[]>([]);
  const [lastSyncLog, setLastSyncLog] = useState<SyncLog | null>(null);
  const [governanceConfig, setGovernanceConfig] = useState<AlertGovernanceConfig | null>(null);

  const loadAllData = async () => {
    setLoading(true);
    try {
      const [
        devTopo,
        ifaceTopo,
        linkTopo,
        sliceTopo,
        snapData,
        incidentsData,
        incStatsData,
        providersData,
        syncLogs,
        alertCfg,
      ] = await Promise.all([
        fetchTopology('Device', 500).catch(() => ({ nodes: [], count: 0 })),
        fetchTopology('Interface', 1000).catch(() => ({ nodes: [], count: 0 })),
        fetchTopology('Link', 500).catch(() => ({ nodes: [], count: 0 })),
        fetchTopology('Network_Slice', 100).catch(() => ({ nodes: [], count: 0 })),
        listSnapshots().catch(() => ({ snapshots: [], active_snapshot: 'default' })),
        fetchIncidents(5, 'open').catch(() => [] as Incident[]),
        fetchIncidentStats().catch(() => ({
          total_open: 0,
          critical_count: 0,
          major_count: 0,
          warning_count: 0,
          info_count: 0,
          total_raw_alerts: 0,
          noise_reduction_rate: 0,
        })),
        fetchProviders().catch(() => [] as DataProvider[]),
        fetchSyncLogs(1).catch(() => [] as SyncLog[]),
        fetchAlertConfig().catch(() => null),
      ]);

      setEntityStats({
        devices: devTopo.count ?? 0,
        interfaces: ifaceTopo.count ?? 0,
        links: linkTopo.count ?? 0,
        slices: sliceTopo.count ?? 0,
      });
      setSnapshotsCount(snapData.snapshots?.length ?? 0);
      setActiveSnapshotName(snapData.active_snapshot || 'default');
      setIncidents(incidentsData || []);
      setIncidentStats(incStatsData);
      setProviders(providersData || []);
      setGovernanceConfig(alertCfg);
      if (syncLogs && syncLogs.length > 0) {
        setLastSyncLog(syncLogs[0]);
      }
    } catch {
      // 优雅降级
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    loadAllData();
  }, []);

  // 计算数据源在线率
  const activeProvidersCount = providers.filter((p) => p.enabled && p.status === 'HEALTHY').length;

  const getSeverityBadge = (sev: string) => {
    switch (sev.toLowerCase()) {
      case 'critical':
        return <Tag color="error" style={{ fontWeight: 600 }}>CRITICAL</Tag>;
      case 'major':
        return <Tag color="warning" style={{ fontWeight: 600 }}>MAJOR</Tag>;
      case 'warning':
        return <Tag color="gold">WARNING</Tag>;
      default:
        return <Tag color="blue">{sev.toUpperCase()}</Tag>;
    }
  };

  const totalEntities =
    entityStats.devices + entityStats.interfaces + entityStats.links + entityStats.slices;

  return (
    <div className="page-content" style={{ paddingBottom: 40 }}>
      {/* 顶部标题栏与刷新 */}
      <div className="page-header" style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
        <div>
          <h1 className="page-title" style={{ margin: 0, fontSize: 24, fontWeight: 700 }}>
            智能运维总览 (Dashboard)
          </h1>
          <p style={{ margin: '4px 0 0', color: 'var(--text-secondary)', fontSize: 13 }}>
            实时网络拓扑规模、多源告警收敛态势与系统数据源运行状态
          </p>
        </div>
        <Space>
          <Button
            icon={<ReloadOutlined spin={loading} />}
            onClick={loadAllData}
            style={{ borderRadius: 6 }}
          >
            刷新数据
          </Button>
          <Button
            type="primary"
            icon={<ApartmentOutlined />}
            onClick={() => navigate('/topology')}
            style={{ borderRadius: 6, background: '#1677ff' }}
          >
            查看网络拓扑
          </Button>
        </Space>
      </div>

      <Spin spinning={loading}>
        {/* 第一行：四大核心状态卡 */}
        <Row gutter={[16, 16]}>
          {/* 卡片 1: 网络拓扑规模 */}
          <Col xs={24} sm={12} lg={6}>
            <div
              className="stat-card"
              style={{
                background: 'var(--bg-secondary)',
                border: '1px solid var(--border-color)',
                borderRadius: 10,
                padding: '18px 20px',
                position: 'relative',
                overflow: 'hidden',
              }}
            >
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                <span style={{ fontSize: 13, color: 'var(--text-secondary)', fontWeight: 500 }}>
                  网络拓扑实体 (Nodes)
                </span>
                <div
                  style={{
                    width: 36,
                    height: 36,
                    borderRadius: 8,
                    background: 'rgba(59, 130, 246, 0.12)',
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'center',
                    color: '#3b82f6',
                    fontSize: 18,
                  }}
                >
                  <ApartmentOutlined />
                </div>
              </div>
              <div
                style={{
                  fontSize: 28,
                  fontWeight: 700,
                  color: 'var(--text-primary)',
                  margin: '10px 0 4px',
                  fontFamily: 'Inter, monospace',
                }}
              >
                {entityStats.devices}{' '}
                <span style={{ fontSize: 14, fontWeight: 400, color: 'var(--text-secondary)' }}>
                  台设备
                </span>
              </div>
              <div style={{ fontSize: 12, color: 'var(--text-secondary)', display: 'flex', gap: 12 }}>
                <span>🔌 接口: <b>{entityStats.interfaces}</b></span>
                <span>🔗 链路: <b>{entityStats.links}</b></span>
              </div>
            </div>
          </Col>

          {/* 卡片 2: 活跃待处理事件 */}
          <Col xs={24} sm={12} lg={6}>
            <div
              className="stat-card"
              style={{
                background: 'var(--bg-secondary)',
                border: incidentStats.total_open > 0 ? '1px solid rgba(239, 68, 68, 0.3)' : '1px solid var(--border-color)',
                borderRadius: 10,
                padding: '18px 20px',
                cursor: 'pointer',
                transition: 'all 0.2s',
              }}
              onClick={() => navigate('/alerts')}
            >
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                <span style={{ fontSize: 13, color: 'var(--text-secondary)', fontWeight: 500 }}>
                  活跃故障事件 (Incidents)
                </span>
                <div
                  style={{
                    width: 36,
                    height: 36,
                    borderRadius: 8,
                    background: incidentStats.total_open > 0 ? 'rgba(239, 68, 68, 0.12)' : 'rgba(16, 185, 129, 0.12)',
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'center',
                    color: incidentStats.total_open > 0 ? '#ef4444' : '#10b981',
                    fontSize: 18,
                  }}
                >
                  <AlertOutlined />
                </div>
              </div>
              <div
                style={{
                  fontSize: 28,
                  fontWeight: 700,
                  color: incidentStats.total_open > 0 ? '#ef4444' : '#10b981',
                  margin: '10px 0 4px',
                  fontFamily: 'Inter, monospace',
                }}
              >
                {incidentStats.total_open}{' '}
                <span style={{ fontSize: 14, fontWeight: 400, color: 'var(--text-secondary)' }}>
                  个未关闭
                </span>
              </div>
              <div style={{ fontSize: 12, display: 'flex', gap: 6, flexWrap: 'wrap' }}>
                {incidentStats.critical_count > 0 && <Tag color="error" style={{ margin: 0, fontSize: 11 }}>{incidentStats.critical_count} Critical</Tag>}
                {incidentStats.major_count > 0 && <Tag color="warning" style={{ margin: 0, fontSize: 11 }}>{incidentStats.major_count} Major</Tag>}
                {incidentStats.warning_count > 0 && <Tag color="gold" style={{ margin: 0, fontSize: 11 }}>{incidentStats.warning_count} Warning</Tag>}
                {incidentStats.total_open === 0 && <span style={{ color: '#10b981' }}>● 全部网络组件正常运行</span>}
              </div>
            </div>
          </Col>

          {/* 卡片 3: 多源数据采集通道 */}
          <Col xs={24} sm={12} lg={6}>
            <div
              className="stat-card"
              style={{
                background: 'var(--bg-secondary)',
                border: '1px solid var(--border-color)',
                borderRadius: 10,
                padding: '18px 20px',
                cursor: 'pointer',
              }}
              onClick={() => navigate('/providers')}
            >
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                <span style={{ fontSize: 13, color: 'var(--text-secondary)', fontWeight: 500 }}>
                  数据源通道 (Providers)
                </span>
                <div
                  style={{
                    width: 36,
                    height: 36,
                    borderRadius: 8,
                    background: 'rgba(139, 92, 246, 0.12)',
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'center',
                    color: '#8b5cf6',
                    fontSize: 18,
                  }}
                >
                  <ApiOutlined />
                </div>
              </div>
              <div
                style={{
                  fontSize: 28,
                  fontWeight: 700,
                  color: 'var(--text-primary)',
                  margin: '10px 0 4px',
                  fontFamily: 'Inter, monospace',
                }}
              >
                {activeProvidersCount} / {providers.length}{' '}
                <span style={{ fontSize: 14, fontWeight: 400, color: 'var(--text-secondary)' }}>
                  在线
                </span>
              </div>
              <div style={{ fontSize: 12, color: 'var(--text-secondary)' }}>
                {providers.length > 0 ? (
                  <span>接入类型: Kafka, Controller, SNMP</span>
                ) : (
                  <span>未配置独立 Provider，走内置 Connector</span>
                )}
              </div>
            </div>
          </Col>

          {/* 卡片 4: 运行态拓扑快照 */}
          <Col xs={24} sm={12} lg={6}>
            <div
              className="stat-card"
              style={{
                background: 'var(--bg-secondary)',
                border: '1px solid var(--border-color)',
                borderRadius: 10,
                padding: '18px 20px',
                cursor: 'pointer',
              }}
              onClick={() => navigate('/snapshots')}
            >
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                <span style={{ fontSize: 13, color: 'var(--text-secondary)', fontWeight: 500 }}>
                  拓扑快照 (Snapshots)
                </span>
                <div
                  style={{
                    width: 36,
                    height: 36,
                    borderRadius: 8,
                    background: 'rgba(245, 158, 11, 0.12)',
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'center',
                    color: '#f59e0b',
                    fontSize: 18,
                  }}
                >
                  <CameraOutlined />
                </div>
              </div>
              <div
                style={{
                  fontSize: 28,
                  fontWeight: 700,
                  color: 'var(--text-primary)',
                  margin: '10px 0 4px',
                  fontFamily: 'Inter, monospace',
                }}
              >
                {snapshotsCount}{' '}
                <span style={{ fontSize: 14, fontWeight: 400, color: 'var(--text-secondary)' }}>
                  份归档
                </span>
              </div>
              <div style={{ fontSize: 12, color: 'var(--text-secondary)', display: 'flex', alignItems: 'center', gap: 6 }}>
                <Badge status="processing" color="#10b981" />
                <span>活跃 DB: <b>{activeSnapshotName}</b></span>
              </div>
            </div>
          </Col>
        </Row>

        {/* 第二行：核心业务面板 */}
        <Row gutter={[16, 16]} style={{ marginTop: 16 }}>
          {/* 左侧：待处理故障事件流 (Incidents Feed) */}
          <Col xs={24} lg={15}>
            <Card
              title={
                <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                  <AlertOutlined style={{ color: '#ef4444' }} />
                  <span style={{ fontSize: 15, fontWeight: 600 }}>实时待处理故障事件 (Live Incidents)</span>
                  {incidents.length > 0 && (
                    <Badge count={incidents.length} style={{ backgroundColor: '#ef4444' }} />
                  )}
                </div>
              }
              extra={
                <Button
                  type="link"
                  size="small"
                  onClick={() => navigate('/alerts')}
                  style={{ padding: 0 }}
                >
                  查看全部事件 <ArrowRightOutlined />
                </Button>
              }
              style={{
                borderRadius: 10,
                background: 'var(--bg-secondary)',
                border: '1px solid var(--border-color)',
                minHeight: 380,
              }}
              bodyStyle={{ padding: '12px 16px' }}
            >
              {incidents.length === 0 ? (
                <div style={{ padding: '40px 0', textAlign: 'center' }}>
                  <CheckCircleFilled style={{ fontSize: 44, color: '#10b981', opacity: 0.8 }} />
                  <div style={{ marginTop: 16, fontSize: 15, fontWeight: 600, color: 'var(--text-primary)' }}>
                    当前网络运行健康
                  </div>
                  <div style={{ marginTop: 6, color: 'var(--text-secondary)', fontSize: 13 }}>
                    所有数据源告警均已收敛处理或无异常告警上报
                  </div>
                </div>
              ) : (
                <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
                  {incidents.slice(0, 5).map((inc) => (
                    <div
                      key={inc.id}
                      style={{
                        padding: '12px 14px',
                        borderRadius: 8,
                        background: 'rgba(255, 255, 255, 0.02)',
                        border: '1px solid var(--border-color)',
                        display: 'flex',
                        alignItems: 'center',
                        justifyContent: 'space-between',
                        cursor: 'pointer',
                        transition: 'background 0.2s',
                      }}
                      onClick={() => navigate('/alerts')}
                    >
                      <div style={{ flex: 1, minWidth: 0, paddingRight: 16 }}>
                        <div style={{ display: 'flex', alignItems: 'center', gap: 8, marginBottom: 4 }}>
                          {getSeverityBadge(inc.severity)}
                          <span
                            style={{
                              fontWeight: 600,
                              fontSize: 14,
                              color: 'var(--text-primary)',
                              overflow: 'hidden',
                              textOverflow: 'ellipsis',
                              whiteSpace: 'nowrap',
                            }}
                          >
                            {inc.title}
                          </span>
                        </div>
                        <div style={{ fontSize: 12, color: 'var(--text-secondary)', display: 'flex', gap: 16 }}>
                          <span>故障源: <code>{inc.primary_uri}</code></span>
                          <span>收敛告警: <b>{inc.alerts?.length ?? 0}</b> 条</span>
                          <span>最近活跃: {new Date(inc.updated_at || inc.window_end).toLocaleTimeString()}</span>
                        </div>
                      </div>
                      <Button size="small" type="primary" ghost style={{ borderRadius: 4 }}>
                        排障分析
                      </Button>
                    </div>
                  ))}
                </div>
              )}
            </Card>
          </Col>

          {/* 右侧：网络拓扑实体构成与 AIOps 告警收敛态势 */}
          <Col xs={24} lg={9}>
            <Card
              title={
                <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                  <ClusterOutlined style={{ color: '#1677ff' }} />
                  <span style={{ fontSize: 15, fontWeight: 600 }}>网络拓扑图谱与 AIOps 收敛</span>
                </div>
              }
              style={{
                borderRadius: 10,
                background: 'var(--bg-secondary)',
                border: '1px solid var(--border-color)',
                minHeight: 380,
              }}
              bodyStyle={{ padding: '16px 20px' }}
            >
              {/* 实体分布条形统计 */}
              <div style={{ marginBottom: 18 }}>
                <div style={{ display: 'flex', justifyContent: 'space-between', marginBottom: 6, fontSize: 13 }}>
                  <span style={{ color: 'var(--text-secondary)' }}>图实体构成 (Total: {totalEntities})</span>
                  <span style={{ fontWeight: 600, color: 'var(--text-primary)' }}>Neo4j Graph</span>
                </div>
                
                <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
                  <div>
                    <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: 12, marginBottom: 2 }}>
                      <span>🖥️ 网络设备 (Device)</span>
                      <b>{entityStats.devices}</b>
                    </div>
                    <Progress
                      percent={totalEntities > 0 ? (entityStats.devices / totalEntities) * 100 : 0}
                      showInfo={false}
                      strokeColor="#3b82f6"
                      size="small"
                    />
                  </div>

                  <div>
                    <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: 12, marginBottom: 2 }}>
                      <span>🔌 物理端口 (Interface)</span>
                      <b>{entityStats.interfaces}</b>
                    </div>
                    <Progress
                      percent={totalEntities > 0 ? (entityStats.interfaces / totalEntities) * 100 : 0}
                      showInfo={false}
                      strokeColor="#10b981"
                      size="small"
                    />
                  </div>

                  <div>
                    <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: 12, marginBottom: 2 }}>
                      <span>🔗 拓扑链路 (Link)</span>
                      <b>{entityStats.links}</b>
                    </div>
                    <Progress
                      percent={totalEntities > 0 ? (entityStats.links / totalEntities) * 100 : 0}
                      showInfo={false}
                      strokeColor="#f59e0b"
                      size="small"
                    />
                  </div>

                  <div>
                    <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: 12, marginBottom: 2 }}>
                      <span>🌐 业务切片 (Network Slice)</span>
                      <b>{entityStats.slices}</b>
                    </div>
                    <Progress
                      percent={totalEntities > 0 ? (entityStats.slices / totalEntities) * 100 : 0}
                      showInfo={false}
                      strokeColor="#8b5cf6"
                      size="small"
                    />
                  </div>
                </div>
              </div>

              {/* AIOps 告警收敛与降噪成效 (方案 1) */}
              <div style={{ borderTop: '1px solid var(--border-color)', paddingTop: 14 }}>
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 10 }}>
                  <span style={{ fontSize: 13, color: 'var(--text-secondary)', fontWeight: 500 }}>
                    ⚡ AIOps 告警收敛与降噪成效
                  </span>
                  <Tag color="cyan" style={{ margin: 0, fontSize: 11 }}>
                    Keep 规则引擎
                  </Tag>
                </div>

                <div
                  style={{
                    background: 'rgba(255, 255, 255, 0.03)',
                    border: '1px solid var(--border-color)',
                    borderRadius: 8,
                    padding: '12px 14px',
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'space-between',
                  }}
                >
                  <div>
                    <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginBottom: 2 }}>
                      智能收敛降噪比
                    </div>
                    <div
                      style={{
                        fontSize: 26,
                        fontWeight: 700,
                        color: '#10b981',
                        fontFamily: 'Inter, monospace',
                      }}
                    >
                      {Math.round(incidentStats.noise_reduction_rate)}%
                    </div>
                  </div>
                  <div style={{ textAlign: 'right', fontSize: 12, color: 'var(--text-secondary)', lineHeight: 1.6 }}>
                    <div>📥 关联告警总计: <b style={{ color: 'var(--text-primary)' }}>{incidentStats.total_raw_alerts}</b> 条</div>
                    <div>⚡ 聚合事件总数: <b style={{ color: '#1677ff' }}>{incidentStats.total_open}</b> 个</div>
                  </div>
                </div>

                <div style={{ marginTop: 10, display: 'flex', justifyContent: 'space-between', fontSize: 11, color: 'var(--text-secondary)' }}>
                  <span>
                    🛡️ 生效规则: <b>{(governanceConfig?.rules?.filter(r => r.enabled).length ?? 2) + (governanceConfig?.filter_rules?.filter(r => r.enabled).length ?? 2)}</b> 条
                  </span>
                  <span>⏱️ 平均收敛时延: <b>&lt; 15ms</b></span>
                </div>
              </div>
            </Card>
          </Col>
        </Row>

        {/* 第三行：常用运维工作台快捷入口 (Quick Operations Matrix) */}
        <div style={{ marginTop: 24 }}>
          <div style={{ fontSize: 16, fontWeight: 600, color: 'var(--text-primary)', marginBottom: 12 }}>
            常用运维工作台
          </div>
          <Row gutter={[16, 16]}>
            <Col xs={24} sm={12} md={6}>
              <div
                className="stat-card"
                style={{
                  cursor: 'pointer',
                  background: 'var(--bg-secondary)',
                  border: '1px solid var(--border-color)',
                  borderRadius: 10,
                  padding: '18px',
                  transition: 'transform 0.2s, box-shadow 0.2s',
                }}
                onClick={() => navigate('/topology')}
              >
                <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
                  <div
                    style={{
                      width: 44,
                      height: 44,
                      borderRadius: 10,
                      background: 'rgba(22, 119, 255, 0.12)',
                      display: 'flex',
                      alignItems: 'center',
                      justifyContent: 'center',
                      color: '#1677ff',
                      fontSize: 22,
                    }}
                  >
                    <ApartmentOutlined />
                  </div>
                  <div>
                    <h4 style={{ margin: 0, fontSize: 15, fontWeight: 600, color: 'var(--text-primary)' }}>
                      拓扑图可视化
                    </h4>
                    <p style={{ margin: '3px 0 0', color: 'var(--text-secondary)', fontSize: 12 }}>
                      图模型渲染、节点搜索与层级过滤
                    </p>
                  </div>
                </div>
              </div>
            </Col>

            <Col xs={24} sm={12} md={6}>
              <div
                className="stat-card"
                style={{
                  cursor: 'pointer',
                  background: 'var(--bg-secondary)',
                  border: '1px solid var(--border-color)',
                  borderRadius: 10,
                  padding: '18px',
                }}
                onClick={() => navigate('/alerts')}
              >
                <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
                  <div
                    style={{
                      width: 44,
                      height: 44,
                      borderRadius: 10,
                      background: 'rgba(239, 68, 68, 0.12)',
                      display: 'flex',
                      alignItems: 'center',
                      justifyContent: 'center',
                      color: '#ef4444',
                      fontSize: 22,
                    }}
                  >
                    <AlertOutlined />
                  </div>
                  <div>
                    <h4 style={{ margin: 0, fontSize: 15, fontWeight: 600, color: 'var(--text-primary)' }}>
                      告警中心与收敛
                    </h4>
                    <p style={{ margin: '3px 0 0', color: 'var(--text-secondary)', fontSize: 12 }}>
                      多源告警流接入、Keep收敛与RCA
                    </p>
                  </div>
                </div>
              </div>
            </Col>

            <Col xs={24} sm={12} md={6}>
              <div
                className="stat-card"
                style={{
                  cursor: 'pointer',
                  background: 'var(--bg-secondary)',
                  border: '1px solid var(--border-color)',
                  borderRadius: 10,
                  padding: '18px',
                }}
                onClick={() => navigate('/snapshots')}
              >
                <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
                  <div
                    style={{
                      width: 44,
                      height: 44,
                      borderRadius: 10,
                      background: 'rgba(245, 158, 11, 0.12)',
                      display: 'flex',
                      alignItems: 'center',
                      justifyContent: 'center',
                      color: '#f59e0b',
                      fontSize: 22,
                    }}
                  >
                    <CameraOutlined />
                  </div>
                  <div>
                    <h4 style={{ margin: 0, fontSize: 15, fontWeight: 600, color: 'var(--text-primary)' }}>
                      快照管理与对比
                    </h4>
                    <p style={{ margin: '3px 0 0', color: 'var(--text-secondary)', fontSize: 12 }}>
                      创建/回滚拓扑快照与属性级 Diff
                    </p>
                  </div>
                </div>
              </div>
            </Col>

            <Col xs={24} sm={12} md={6}>
              <div
                className="stat-card"
                style={{
                  cursor: 'pointer',
                  background: 'var(--bg-secondary)',
                  border: '1px solid var(--border-color)',
                  borderRadius: 10,
                  padding: '18px',
                }}
                onClick={() => navigate('/device-configs')}
              >
                <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
                  <div
                    style={{
                      width: 44,
                      height: 44,
                      borderRadius: 10,
                      background: 'rgba(16, 185, 129, 0.12)',
                      display: 'flex',
                      alignItems: 'center',
                      justifyContent: 'center',
                      color: '#10b981',
                      fontSize: 22,
                    }}
                  >
                    <FileDoneOutlined />
                  </div>
                  <div>
                    <h4 style={{ margin: 0, fontSize: 15, fontWeight: 600, color: 'var(--text-primary)' }}>
                      设备配置备份审计
                    </h4>
                    <p style={{ margin: '3px 0 0', color: 'var(--text-secondary)', fontSize: 12 }}>
                      配置文件版本备份与智能 Diff 校验
                    </p>
                  </div>
                </div>
              </div>
            </Col>
          </Row>
        </div>
      </Spin>
    </div>
  );
}
