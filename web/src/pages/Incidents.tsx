import { useState, useEffect } from 'react';
import {
  Card,
  Table,
  Tag,
  Button,
  Space,
  Row,
  Col,
  message,
  Typography,
  Badge,
  Popconfirm,
  Select,
  Modal,
} from 'antd';
import {
  FireOutlined,
  ReloadOutlined,
  CheckCircleOutlined,
  SafetyCertificateOutlined,
  ExclamationCircleOutlined,
  AimOutlined,
  ClockCircleOutlined,
} from '@ant-design/icons';
import {
  fetchIncidents,
  resolveIncident,
  fetchRCAReportsList,
  type Incident,
  type NormalizedAlert,
  type Severity,
} from '../api/alert';
import RCAModal from '../components/RCA/RCAModal';

const { Text } = Typography;

function formatDateTime(dateStr?: string): string {
  if (!dateStr) return '-';
  const d = new Date(dateStr);
  if (isNaN(d.getTime())) return dateStr;
  const pad = (n: number) => (n < 10 ? `0${n}` : `${n}`);
  const YYYY = d.getFullYear();
  const MM = pad(d.getMonth() + 1);
  const DD = pad(d.getDate());
  const hh = pad(d.getHours());
  const mm = pad(d.getMinutes());
  const ss = pad(d.getSeconds());
  return `${YYYY}-${MM}-${DD} ${hh}:${mm}:${ss}`;
}

export default function Incidents() {
  const [incidents, setIncidents] = useState<Incident[]>([]);
  const [loading, setLoading] = useState(false);
  const [statusFilter, setStatusFilter] = useState<string>('');

  // RCA 模态窗状态
  const [rcaOpen, setRcaOpen] = useState(false);
  const [selectedIncident, setSelectedIncident] = useState<Incident | null>(null);

  const handleOpenRCA = async (inc: Incident) => {
    try {
      // 检查是否已有历史分析记录
      const history = await fetchRCAReportsList(inc.id);
      if (history && history.length > 0) {
        // 已有记录，直接打开秒开查看
        setSelectedIncident(inc);
        setRcaOpen(true);
        return;
      }
    } catch {
      // 网络异常时忽略，直接继续
    }

    // 尚未进行分析，弹出友好确认提示
    Modal.confirm({
      title: '该事件尚未进行过 RCA 根因排查',
      icon: <ClockCircleOutlined style={{ color: '#fa8c16' }} />,
      content: (
        <div style={{ marginTop: 8, lineHeight: 1.6, fontSize: 13, color: 'var(--text-secondary)' }}>
          <div>
            排障 Agent 将根据网络数字孪生本体拓扑、遥测时序指标与控制面协议状态开展全链路分析推导。
          </div>
          <div style={{ marginTop: 6, color: '#fa8c16' }}>
            ⏳ 整个排障与因果推理过程可能需要耗费一些时间，是否立即启动？
          </div>
        </div>
      ),
      okText: '立即启动排查',
      cancelText: '稍后再说',
      okButtonProps: {
        style: { background: 'linear-gradient(135deg, #1677ff 0%, #36cfc9 100%)', borderColor: '#1677ff' },
      },
      onOk: () => {
        setSelectedIncident(inc);
        setRcaOpen(true);
      },
    });
  };

  const loadIncidents = async () => {
    setLoading(true);
    try {
      const data = await fetchIncidents(50, statusFilter || undefined);
      setIncidents(data);
    } catch (err: unknown) {
      message.error(`加载聚合事件失败：${err instanceof Error ? err.message : '未知错误'}`);
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    loadIncidents();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [statusFilter]);

  const handleResolveIncident = async (id: string) => {
    try {
      await resolveIncident(id);
      message.success('聚合事件已标记为已解决');
      loadIncidents();
    } catch (err: unknown) {
      message.error(`操作失败：${err instanceof Error ? err.message : '未知错误'}`);
    }
  };

  // 统计指标
  const activeIncidentsCount = incidents.filter((i) => i.status !== 'resolved').length;
  const totalAlertsCount = incidents.reduce((acc, cur) => acc + (cur.alerts ? cur.alerts.length : 0), 0);
  const totalRawCount = incidents.reduce(
    (acc, cur) => acc + (cur.alerts ? cur.alerts.reduce((a, b) => a + (b.count || 1), 0) : 0),
    0
  );
  const reductionRatio = totalRawCount > 0 ? Math.round(((totalRawCount - incidents.length) / totalRawCount) * 100) : 0;

  const severityColor = (sev: Severity) => {
    switch (sev) {
      case 'critical':
        return 'error';
      case 'major':
        return 'volcano';
      case 'minor':
        return 'warning';
      case 'warning':
        return 'gold';
      default:
        return 'blue';
    }
  };

  const columns = [
    {
      title: '事件摘要 / 故障描述',
      dataIndex: 'title',
      key: 'title',
      render: (title: string, r: Incident) => (
        <div>
          <strong style={{ color: 'var(--text-primary)', fontSize: 14 }}>{title}</strong>
          <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginTop: 2 }}>
            ID: <Text code>{r.id.substring(0, 8)}...</Text>
          </div>
        </div>
      ),
    },
    {
      title: '最高严重级',
      dataIndex: 'severity',
      key: 'severity',
      width: 120,
      render: (sev: Severity) => <Tag color={severityColor(sev)}>{sev.toUpperCase()}</Tag>,
    },
    {
      title: '疑似故障源 (Primary URI)',
      dataIndex: 'primary_uri',
      key: 'primary_uri',
      width: 240,
      render: (uri: string) => (
        <span style={{ fontFamily: 'monospace', fontWeight: 600, color: 'var(--color-primary, #1677ff)' }}>
          {uri}
        </span>
      ),
    },
    {
      title: '收敛告警 / 受波及实体',
      key: 'counts',
      width: 180,
      render: (_: any, r: Incident) => (
        <Space size="small">
          <Badge count={r.alerts?.length || 0} style={{ backgroundColor: '#52c41a' }} title="收敛告警条数" />
          <span style={{ color: 'var(--text-secondary)', fontSize: 12 }}>告警</span>
          <Badge count={r.affected_uris?.length || 0} style={{ backgroundColor: '#1677ff' }} title="受波及实体数" />
          <span style={{ color: 'var(--text-secondary)', fontSize: 12 }}>实体</span>
        </Space>
      ),
    },
    {
      title: '状态',
      dataIndex: 'status',
      key: 'status',
      width: 110,
      render: (st: string) => {
        if (st === 'resolved') return <Tag color="default">RESOLVED</Tag>;
        if (st === 'analyzing') return <Tag color="processing">ANALYZING</Tag>;
        return <Tag color="error">OPEN</Tag>;
      },
    },
    {
      title: '最近更新',
      dataIndex: 'updated_at',
      key: 'updated_at',
      width: 170,
      render: (t: string) => (
        <span style={{ fontSize: 13, color: 'var(--text-secondary)' }}>
          {formatDateTime(t)}
        </span>
      ),
    },
    {
      title: '操作',
      key: 'action',
      width: 180,
      render: (_: any, r: Incident) => (
        <Space size="small">
          <Button
            type="primary"
            size="small"
            icon={<AimOutlined />}
            onClick={() => handleOpenRCA(r)}
            style={{ background: 'linear-gradient(135deg, #1677ff 0%, #36cfc9 100%)', borderColor: '#1677ff' }}
          >
            RCA 分析
          </Button>
          {r.status !== 'resolved' && (
            <Popconfirm
              title="确定将此聚合事件标记为已解决？"
              onConfirm={() => handleResolveIncident(r.id)}
              okText="解决"
              cancelText="取消"
            >
              <Button type="link" size="small" icon={<CheckCircleOutlined />}>
                解决
              </Button>
            </Popconfirm>
          )}
        </Space>
      ),
    },
  ];

  return (
    <div className="page-content">
      <div className="page-header">
        <h1 className="page-title">
          <Space>
            <FireOutlined style={{ color: '#ff4d4f' }} />
            事件中心
          </Space>
        </h1>
      </div>

      <div style={{ display: 'flex', flexDirection: 'column', gap: 20 }}>
        {/* 指标统计卡片 */}
        <Row gutter={16}>
          <Col span={6}>
            <Card
              size="small"
              bordered={false}
              style={{
                background: 'rgba(255, 255, 255, 0.02)',
                border: '1px solid var(--border-color)',
                borderRadius: 8,
              }}
            >
              <div style={{ color: 'var(--text-secondary)', fontSize: 13 }}>活跃聚合事件 (Open)</div>
              <div style={{ fontSize: 24, fontWeight: 'bold', color: '#ff4d4f', marginTop: 4 }}>
                {activeIncidentsCount}{' '}
                <span style={{ fontSize: 13, fontWeight: 'normal', color: 'var(--text-secondary)' }}>个</span>
              </div>
            </Card>
          </Col>
          <Col span={6}>
            <Card
              size="small"
              bordered={false}
              style={{
                background: 'rgba(255, 255, 255, 0.02)',
                border: '1px solid var(--border-color)',
                borderRadius: 8,
              }}
            >
              <div style={{ color: 'var(--text-secondary)', fontSize: 13 }}>收敛归一化告警</div>
              <div style={{ fontSize: 24, fontWeight: 'bold', color: 'var(--text-primary)', marginTop: 4 }}>
                {totalAlertsCount}{' '}
                <span style={{ fontSize: 13, fontWeight: 'normal', color: 'var(--text-secondary)' }}>条</span>
              </div>
            </Card>
          </Col>
          <Col span={6}>
            <Card
              size="small"
              bordered={false}
              style={{
                background: 'rgba(255, 255, 255, 0.02)',
                border: '1px solid var(--border-color)',
                borderRadius: 8,
              }}
            >
              <div style={{ color: 'var(--text-secondary)', fontSize: 13 }}>去重降噪压缩率</div>
              <div style={{ fontSize: 24, fontWeight: 'bold', color: '#52c41a', marginTop: 4 }}>
                {reductionRatio}%{' '}
                <span style={{ fontSize: 13, fontWeight: 'normal', color: 'var(--text-secondary)' }}>
                  (拦截重复 {totalRawCount - totalAlertsCount} 次)
                </span>
              </div>
            </Card>
          </Col>
          <Col span={6}>
            <Card
              size="small"
              bordered={false}
              style={{
                background: 'rgba(255, 255, 255, 0.02)',
                border: '1px solid var(--border-color)',
                borderRadius: 8,
              }}
            >
              <div style={{ color: 'var(--text-secondary)', fontSize: 13 }}>告警收敛引擎</div>
              <div style={{ fontSize: 14, fontWeight: 600, color: '#1677ff', marginTop: 8 }}>
                <SafetyCertificateOutlined /> 运行中 (Keep 流式聚合)
              </div>
            </Card>
          </Col>
        </Row>

        {/* 聚合事件列表 */}
        <Card
          bordered={false}
          style={{ background: 'transparent' }}
          title={
            <Space>
              <ExclamationCircleOutlined style={{ color: 'var(--color-primary, #1677ff)' }} />
              <span style={{ color: 'var(--text-primary)' }}>网络运维事件列表</span>
            </Space>
          }
          extra={
            <Space>
              <Select
                value={statusFilter}
                onChange={setStatusFilter}
                style={{ width: 140 }}
                size="small"
                options={[
                  { label: '全部状态', value: '' },
                  { label: '仅活动 (Open)', value: 'open' },
                  { label: '已解决 (Resolved)', value: 'resolved' },
                ]}
              />
              <Button icon={<ReloadOutlined />} onClick={loadIncidents} loading={loading} size="small">
                刷新
              </Button>
            </Space>
          }
        >
          <Table
            dataSource={incidents}
            columns={columns}
            rowKey="id"
            loading={loading}
            pagination={{ pageSize: 10 }}
            size="middle"
            style={{ background: 'transparent' }}
            expandable={{
              expandedRowRender: (record: Incident) => (
                <div
                  style={{
                    padding: '12px 18px',
                    background: 'rgba(22, 119, 255, 0.03)',
                    border: '1px dashed rgba(22, 119, 255, 0.25)',
                    borderRadius: 8,
                  }}
                >
                  <h4 style={{ margin: '0 0 10px 0', color: 'var(--text-primary)', fontSize: 13 }}>
                    本事件聚合的告警明细 ({record.alerts?.length || 0} 项):
                  </h4>
                  <Table
                    dataSource={record.alerts || []}
                    rowKey="fingerprint"
                    pagination={false}
                    size="small"
                    columns={[
                      {
                        title: '告警名称',
                        dataIndex: 'name',
                        key: 'name',
                        render: (n: string) => <strong style={{ color: 'var(--text-primary)' }}>{n}</strong>,
                      },
                      {
                        title: '级别',
                        dataIndex: 'severity',
                        key: 'severity',
                        width: 100,
                        render: (sev: Severity) => <Tag color={severityColor(sev)}>{sev.toUpperCase()}</Tag>,
                      },
                      {
                        title: '目标实体 URI',
                        dataIndex: 'entity_uri',
                        key: 'entity_uri',
                        render: (u: string) => <Text code>{u}</Text>,
                      },
                      {
                        title: '重复触发次数',
                        dataIndex: 'count',
                        key: 'count',
                        width: 120,
                        render: (c: number) => (
                          <Badge count={c} overflowCount={999} style={{ backgroundColor: '#fa8c16' }} />
                        ),
                      },
                      {
                        title: 'Flap 震荡频次',
                        dataIndex: 'flap_count',
                        key: 'flap_count',
                        width: 120,
                        render: (f: number) =>
                          f > 0 ? <Tag color="volcano">{f} 次翻转</Tag> : <span style={{ color: 'var(--text-secondary)' }}>稳定</span>,
                      },
                      {
                        title: '首次 / 最近收到时间',
                        key: 'time',
                        width: 220,
                        render: (_: any, a: NormalizedAlert) => (
                          <div style={{ fontSize: 12, lineHeight: 1.5 }}>
                            <div>
                              <span style={{ color: 'var(--text-secondary)' }}>首次: </span>
                              <span>{formatDateTime(a.started_at)}</span>
                            </div>
                            <div>
                              <span style={{ color: 'var(--text-secondary)' }}>最近: </span>
                              <span>{formatDateTime(a.last_seen_at)}</span>
                            </div>
                          </div>
                        ),
                      },
                    ]}
                  />
                </div>
              ),
            }}
          />
        </Card>
      </div>

      <RCAModal
        open={rcaOpen}
        incident={selectedIncident}
        onClose={() => {
          setRcaOpen(false);
          setSelectedIncident(null);
        }}
      />
    </div>
  );
}
