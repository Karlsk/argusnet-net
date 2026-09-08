import { useState, useEffect, useMemo } from 'react';
import { useSearchParams } from 'react-router-dom';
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
  Input,
  DatePicker,
  Tooltip,
} from 'antd';
import {
  FireOutlined,
  ReloadOutlined,
  CheckCircleOutlined,
  SafetyCertificateOutlined,
  ExclamationCircleOutlined,
  AimOutlined,
  ClockCircleOutlined,
  SearchOutlined,
  ClearOutlined,
  DeleteOutlined,
} from '@ant-design/icons';
import type { Dayjs } from 'dayjs';
import {
  fetchIncidents,
  resolveIncident,
  deleteIncident,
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
  const [searchParams, setSearchParams] = useSearchParams();
  const targetIncidentId = searchParams.get('id');
  const targetPrimaryURI = searchParams.get('primary_uri');

  const [incidents, setIncidents] = useState<Incident[]>([]);
  const [loading, setLoading] = useState(false);

  // 多维度过滤条件状态
  const [searchKeyword, setSearchKeyword] = useState<string>(targetIncidentId || '');
  const [primaryURIFilter, setPrimaryURIFilter] = useState<string>(targetPrimaryURI || '');
  const [severityFilter, setSeverityFilter] = useState<string>('');
  const [statusFilter, setStatusFilter] = useState<string>('');
  const [timeRange, setTimeRange] = useState<[Dayjs | null, Dayjs | null] | null>(null);
  const [expandedRowKeys, setExpandedRowKeys] = useState<string[]>(targetIncidentId ? [targetIncidentId] : []);

  // RCA 模态窗状态
  const [rcaOpen, setRcaOpen] = useState(false);
  const [selectedIncident, setSelectedIncident] = useState<Incident | null>(null);

  // 当 URL 中的参数变动时同步定位并展开
  useEffect(() => {
    if (targetIncidentId) {
      setSearchKeyword(targetIncidentId);
      setExpandedRowKeys([targetIncidentId]);
    }
    if (targetPrimaryURI) {
      setPrimaryURIFilter(targetPrimaryURI);
    }
  }, [targetIncidentId, targetPrimaryURI]);

  // 动态提取所有疑似故障源并统计其当前活跃事件数
  const primaryURIOptions = useMemo(() => {
    const counts = new Map<string, number>();
    incidents.forEach((inc) => {
      if (inc.primary_uri) {
        counts.set(inc.primary_uri, (counts.get(inc.primary_uri) || 0) + 1);
      }
    });

    const getEntityIcon = (uri: string) => {
      const lower = uri.toLowerCase();
      if (lower.startsWith('device:')) return '🖥️';
      if (lower.startsWith('interface:')) return '🔌';
      if (lower.startsWith('link:')) return '🔗';
      if (lower.startsWith('slice:') || lower.startsWith('network_slice:')) return '🌐';
      if (lower.startsWith('isis:') || lower.startsWith('bgp:') || lower.startsWith('ospf:')) return '📡';
      return '📍';
    };

    const list = Array.from(counts.entries()).map(([uri, count]) => ({
      label: `${getEntityIcon(uri)} ${uri} (${count})`,
      value: uri,
      searchStr: uri,
      count,
    }));

    list.sort((a, b) => b.count - a.count);
    return [
      { label: '全部疑似故障源', value: '', searchStr: '全部' },
      ...list,
    ];
  }, [incidents]);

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
            排障 Agent 将根据网络本体拓扑、遥测时序指标与控制面协议状态开展全链路分析推导。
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
      // 获取全量事件供前端多维极速检索
      const data = await fetchIncidents(100);
      setIncidents(data);
    } catch (err: unknown) {
      message.error(`加载聚合事件失败：${err instanceof Error ? err.message : '未知错误'}`);
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    loadIncidents();
  }, []);

  const handleResolveIncident = async (id: string) => {
    try {
      await resolveIncident(id);
      message.success('聚合事件已标记为已解决');
      loadIncidents();
    } catch (err: unknown) {
      message.error(`操作失败：${err instanceof Error ? err.message : '未知错误'}`);
    }
  };

  const handleDeleteIncident = async (id: string) => {
    try {
      await deleteIncident(id);
      message.success('聚合事件已删除');
      loadIncidents();
    } catch (err: unknown) {
      message.error(`删除失败：${err instanceof Error ? err.message : '未知错误'}`);
    }
  };

  const handleResetFilters = () => {
    setSearchKeyword('');
    setPrimaryURIFilter('');
    setSeverityFilter('');
    setStatusFilter('');
    setTimeRange(null);
    setExpandedRowKeys([]);
    if (searchParams.get('id') || searchParams.get('primary_uri')) {
      setSearchParams({});
    }
  };

  const severityWeight = (sev?: string) => {
    switch (sev?.toLowerCase()) {
      case 'critical':
        return 1;
      case 'major':
        return 2;
      case 'minor':
        return 3;
      case 'warning':
        return 4;
      default:
        return 5;
    }
  };

  // 前端多维联合过滤与智能排序（未解决优先，严重度优先，最新时间优先）
  const filteredIncidents = useMemo(() => {
    const list = incidents.filter((inc) => {
      // 1. 状态过滤
      if (statusFilter && inc.status !== statusFilter) {
        return false;
      }
      // 2. 严重级别过滤
      if (severityFilter && inc.severity !== severityFilter) {
        return false;
      }
      // 3. 疑似故障源过滤
      if (primaryURIFilter && inc.primary_uri !== primaryURIFilter) {
        return false;
      }
      // 4. 关键字/实体搜索 (标题、PrimaryURI、AffectedURIs、ID、内部告警名)
      if (searchKeyword.trim()) {
        const kw = searchKeyword.trim().toLowerCase();
        const matchTitle = inc.title?.toLowerCase().includes(kw);
        const matchPrimary = inc.primary_uri?.toLowerCase().includes(kw);
        const matchID = inc.id?.toLowerCase().includes(kw);
        const matchAffected = inc.affected_uris?.some((uri) => uri.toLowerCase().includes(kw));
        const matchAlertName = inc.alerts?.some((a) => a.name?.toLowerCase().includes(kw));
        if (!matchTitle && !matchPrimary && !matchID && !matchAffected && !matchAlertName) {
          return false;
        }
      }
      // 5. 时间范围过滤 (创建时间或最近更新时间在区间内)
      if (timeRange && timeRange[0] && timeRange[1]) {
        const startTime = timeRange[0].valueOf();
        const endTime = timeRange[1].valueOf();
        const incCreatedAt = new Date(inc.created_at).getTime();
        const incUpdatedAt = new Date(inc.updated_at).getTime();
        const inRange =
          (incCreatedAt >= startTime && incCreatedAt <= endTime) ||
          (incUpdatedAt >= startTime && incUpdatedAt <= endTime);
        if (!inRange) {
          return false;
        }
      }
      return true;
    });

    // 智能排序：
    // 1. 未解决事件 (open / in_progress) 优先排在已解决 (resolved) 之前；
    // 2. 严重级别高者优先 (critical > major > minor > warning > info)；
    // 3. 最新更新/发生时间倒序。
    return list.sort((a, b) => {
      const aResolved = a.status === 'resolved';
      const bResolved = b.status === 'resolved';
      if (aResolved !== bResolved) {
        return aResolved ? 1 : -1;
      }
      const weightA = severityWeight(a.severity);
      const weightB = severityWeight(b.severity);
      if (weightA !== weightB) {
        return weightA - weightB;
      }
      const timeA = new Date(a.updated_at || a.created_at).getTime();
      const timeB = new Date(b.updated_at || b.created_at).getTime();
      return timeB - timeA;
    });
  }, [incidents, statusFilter, severityFilter, primaryURIFilter, searchKeyword, timeRange]);

  const hasActiveFilters = Boolean(searchKeyword || primaryURIFilter || severityFilter || statusFilter || timeRange);

  // 全局统计指标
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
      render: (title: string, r: Incident) => {
        const isResolved = r.status === 'resolved';
        return (
          <div style={{ opacity: isResolved ? 0.75 : 1 }}>
            <strong style={{ color: isResolved ? 'var(--text-secondary)' : 'var(--text-primary)', fontSize: 14 }}>
              {title}
            </strong>
            <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginTop: 2 }}>
              ID: <Text copyable={{ text: r.id }} style={{ fontSize: 11, color: 'var(--text-secondary)' }}>{r.id.substring(0, 12)}...</Text>
            </div>
          </div>
        );
      },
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
        <Tooltip title="点击快速筛选此疑似故障源的所有事件">
          <Button
            type="link"
            size="small"
            style={{
              padding: 0,
              fontFamily: 'monospace',
              fontWeight: 600,
              color: 'var(--color-primary, #1677ff)',
            }}
            onClick={() => {
              setPrimaryURIFilter(uri);
              setSearchParams((prev) => {
                const next = new URLSearchParams(prev);
                next.set('primary_uri', uri);
                return next;
              });
            }}
          >
            {uri}
          </Button>
        </Tooltip>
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
      title: '最近更新时间',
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
          <Popconfirm
            title="确定物理删除此聚合事件？"
            description="删除后将一并清理关联的 RCA 排障报告与告警收敛关系，且不可恢复。"
            onConfirm={() => handleDeleteIncident(r.id)}
            okText="删除"
            cancelText="取消"
            okButtonProps={{ danger: true }}
          >
            <Button type="link" size="small" danger icon={<DeleteOutlined />}>
              删除
            </Button>
          </Popconfirm>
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

        {/* 聚合事件列表与多维检索栏 */}
        <Card
          bordered={false}
          style={{ background: 'var(--bg-elevated, #141414)', borderRadius: 8 }}
          title={
            <Space>
              <ExclamationCircleOutlined style={{ color: 'var(--color-primary, #1677ff)' }} />
              <span style={{ color: 'var(--text-primary)' }}>网络运维事件列表</span>
              {targetIncidentId && (
                <Tag
                  color="magenta"
                  closable
                  onClose={handleResetFilters}
                  style={{ marginLeft: 8, fontSize: 12, padding: '2px 8px' }}
                >
                  🎯 定位事件: <code>{targetIncidentId.substring(0, 8)}...</code>
                </Tag>
              )}
              {primaryURIFilter && !targetIncidentId && (
                <Tag
                  color="cyan"
                  closable
                  onClose={() => {
                    setPrimaryURIFilter('');
                    setSearchParams((prev) => {
                      const next = new URLSearchParams(prev);
                      next.delete('primary_uri');
                      return next;
                    });
                  }}
                  style={{ marginLeft: 8, fontSize: 12, padding: '2px 8px' }}
                >
                  📍 故障源: <code>{primaryURIFilter}</code>
                </Tag>
              )}
              {hasActiveFilters && !targetIncidentId && !primaryURIFilter && (
                <Tag color="geekblue" style={{ marginLeft: 8 }}>
                  已过滤: 显示 {filteredIncidents.length} / 共 {incidents.length} 项
                </Tag>
              )}
            </Space>
          }
        >
          {/* 顶栏多维检索筛选器 */}
          <div
            style={{
              padding: '12px 16px',
              marginBottom: 16,
              background: 'rgba(255, 255, 255, 0.02)',
              border: '1px solid var(--border-color)',
              borderRadius: 8,
              display: 'flex',
              flexWrap: 'wrap',
              gap: 12,
              alignItems: 'center',
            }}
          >
            {/* 关键词/实体搜索 */}
            <Input
              placeholder="搜索事件标题 / 实体 URI / ID"
              prefix={<SearchOutlined style={{ color: 'var(--text-secondary)' }} />}
              value={searchKeyword}
              onChange={(e) => setSearchKeyword(e.target.value)}
              style={{ width: 260 }}
              allowClear
            />

            {/* 疑似故障源过滤 */}
            <Select
              showSearch
              value={primaryURIFilter}
              onChange={(val) => {
                setPrimaryURIFilter(val);
                setSearchParams((prev) => {
                  const next = new URLSearchParams(prev);
                  if (val) {
                    next.set('primary_uri', val);
                  } else {
                    next.delete('primary_uri');
                  }
                  return next;
                });
              }}
              style={{ width: 230 }}
              placeholder="全部疑似故障源"
              filterOption={(input, option) =>
                (option?.searchStr || option?.label || '')
                  .toString()
                  .toLowerCase()
                  .includes(input.toLowerCase())
              }
              options={primaryURIOptions}
              allowClear
            />

            {/* 严重级别过滤 */}
            <Select
              value={severityFilter}
              onChange={setSeverityFilter}
              style={{ width: 145 }}
              placeholder="全部严重级别"
              options={[
                { label: '全部严重级别', value: '' },
                { label: '🔴 紧急 (Critical)', value: 'critical' },
                { label: '🟠 高危 (Major)', value: 'major' },
                { label: '🟡 中危 (Minor)', value: 'minor' },
                { label: '🔵 警告 (Warning)', value: 'warning' },
                { label: '⚪ 信息 (Info)', value: 'info' },
              ]}
            />

            {/* 状态过滤 */}
            <Select
              value={statusFilter}
              onChange={setStatusFilter}
              style={{ width: 135 }}
              placeholder="全部状态"
              options={[
                { label: '全部状态', value: '' },
                { label: '🔴 未恢复 (Open)', value: 'open' },
                { label: '🟡 分析中 (Analyzing)', value: 'analyzing' },
                { label: '⚪ 已恢复 (Resolved)', value: 'resolved' },
              ]}
            />

            {/* 时间范围过滤 */}
            <DatePicker.RangePicker
              showTime
              format="YYYY-MM-DD HH:mm:ss"
              value={timeRange}
              onChange={(dates) => setTimeRange(dates as [Dayjs | null, Dayjs | null] | null)}
              placeholder={['发生/更新时间 (起)', '发生/更新时间 (止)']}
              style={{ width: 340 }}
            />

            {/* 重置筛选 */}
            {hasActiveFilters && (
              <Button icon={<ClearOutlined />} onClick={handleResetFilters}>
                重置
              </Button>
            )}

            {/* 靠右对齐的纯图标刷新按钮 */}
            <div style={{ marginLeft: 'auto' }}>
              <Tooltip title="刷新事件列表">
                <Button
                  icon={<ReloadOutlined />}
                  onClick={loadIncidents}
                  loading={loading}
                />
              </Tooltip>
            </div>
          </div>

          <Table
            dataSource={filteredIncidents}
            columns={columns}
            rowKey="id"
            loading={loading}
            pagination={{
              pageSize: 10,
              showSizeChanger: true,
              pageSizeOptions: ['10', '20', '50', '100'],
              showTotal: (total) => `共 ${total} 个事件`,
            }}
            size="middle"
            style={{ background: 'transparent' }}
            locale={{ emptyText: hasActiveFilters ? '未找到符合筛选条件的运维事件' : '暂无聚合运维事件' }}
            rowClassName={(record) => (record.id === targetIncidentId ? 'highlight-target-incident' : '')}
            expandable={{
              expandedRowKeys: expandedRowKeys,
              onExpandedRowsChange: (keys) => setExpandedRowKeys(keys as string[]),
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
