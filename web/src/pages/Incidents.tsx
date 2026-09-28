import { useState, useEffect, useMemo, useCallback } from 'react';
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
  Alert as AntdAlert,
} from 'antd';
import {
  FireOutlined,
  ReloadOutlined,
  CheckCircleOutlined,
  SafetyCertificateOutlined,
  ExclamationCircleOutlined,
  AimOutlined,
  ClockCircleOutlined,
  ClearOutlined,
  DeleteOutlined,
  FileSearchOutlined,
  SyncOutlined,
  ThunderboltOutlined,
  LoadingOutlined,
} from '@ant-design/icons';
import type { Dayjs } from 'dayjs';
import {
  fetchIncidentsPaged,
  fetchIncidentStats,
  resolveIncident,
  deleteIncident,
  fetchRCAReportsList,
  type Incident,
  type NormalizedAlert,
  type Severity,
  type IncidentStats,
  type IncidentQueryParams,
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

  // 分页列表数据与状态
  const [incidents, setIncidents] = useState<Incident[]>([]);
  const [total, setTotal] = useState<number>(0);
  const [page, setPage] = useState<number>(1);
  const [pageSize, setPageSize] = useState<number>(20);
  const [loading, setLoading] = useState<boolean>(false);
  const [stats, setStats] = useState<IncidentStats | null>(null);

  // 多维度过滤条件状态
  const [searchKeyword, setSearchKeyword] = useState<string>(targetIncidentId || '');
  const [primaryURIFilter, setPrimaryURIFilter] = useState<string>(targetPrimaryURI || '');
  const [severityFilter, setSeverityFilter] = useState<string>('');
  const [statusFilter, setStatusFilter] = useState<string>('');
  const [rcaFilter, setRcaFilter] = useState<string>('');
  const [timeRange, setTimeRange] = useState<[Dayjs | null, Dayjs | null] | null>(null);
  const [expandedRowKeys, setExpandedRowKeys] = useState<string[]>(targetIncidentId ? [targetIncidentId] : []);

  // RCA 模态窗状态
  const [rcaOpen, setRcaOpen] = useState(false);
  const [selectedIncident, setSelectedIncident] = useState<Incident | null>(null);

  // 记录当前全链路正在排查中的 Incident ID 集合
  const [activeRCAIncidentIds, setActiveRCAIncidentIds] = useState<Set<string>>(new Set());

  const handleAnalyzingChange = useCallback((incidentId: string, analyzing: boolean) => {
    setActiveRCAIncidentIds((prev) => {
      const next = new Set(prev);
      if (analyzing) {
        next.add(incidentId);
      } else {
        next.delete(incidentId);
      }
      return next;
    });
  }, []);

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

  // 动态提取已知故障源选项
  const primaryURIOptions = useMemo(() => {
    const uris = new Set<string>();
    incidents.forEach((inc) => {
      if (inc.primary_uri) {
        uris.add(inc.primary_uri);
      }
    });
    if (primaryURIFilter) {
      uris.add(primaryURIFilter);
    }

    const getEntityIcon = (uri: string) => {
      const lower = uri.toLowerCase();
      if (lower.startsWith('device:')) return '🖥️';
      if (lower.startsWith('interface:')) return '🔌';
      if (lower.startsWith('link:')) return '🔗';
      if (lower.startsWith('slice:') || lower.startsWith('network_slice:')) return '🌐';
      if (lower.startsWith('isis:') || lower.startsWith('bgp:') || lower.startsWith('ospf:')) return '📡';
      return '📍';
    };

    const list = Array.from(uris).map((uri) => ({
      label: `${getEntityIcon(uri)} ${uri}`,
      value: uri,
      searchStr: uri,
    }));

    return [
      { label: '全部疑似故障源', value: '', searchStr: '全部' },
      ...list,
    ];
  }, [incidents, primaryURIFilter]);

  const loadData = useCallback(async (
    targetPage = page,
    targetPageSize = pageSize,
    overrideFilters?: {
      keyword?: string;
      primary_uri?: string;
      severity?: string;
      status?: string;
      rca?: string;
      timeRange?: [Dayjs | null, Dayjs | null] | null;
    }
  ) => {
    setLoading(true);
    try {
      const kw = overrideFilters && 'keyword' in overrideFilters ? overrideFilters.keyword : searchKeyword;
      const pri = overrideFilters && 'primary_uri' in overrideFilters ? overrideFilters.primary_uri : primaryURIFilter;
      const sev = overrideFilters && 'severity' in overrideFilters ? overrideFilters.severity : severityFilter;
      const st = overrideFilters && 'status' in overrideFilters ? overrideFilters.status : statusFilter;
      const rca = overrideFilters && 'rca' in overrideFilters ? overrideFilters.rca : rcaFilter;
      const tr = overrideFilters && 'timeRange' in overrideFilters ? overrideFilters.timeRange : timeRange;

      let hasRCAVal: boolean | undefined = undefined;
      if (rca === 'analyzed') hasRCAVal = true;
      if (rca === 'not_analyzed') hasRCAVal = false;

      const params: IncidentQueryParams = {
        page: targetPage,
        page_size: targetPageSize,
        status: st || undefined,
        severity: sev || undefined,
        primary_uri: pri || undefined,
        keyword: kw ? kw.trim() : undefined,
        start_time: tr && tr[0] ? tr[0].toISOString() : undefined,
        end_time: tr && tr[1] ? tr[1].toISOString() : undefined,
        has_rca: hasRCAVal,
      };

      const [pagedRes, statsRes] = await Promise.all([
        fetchIncidentsPaged(params),
        fetchIncidentStats().catch(() => null),
      ]);

      const items = pagedRes.items || [];
      setIncidents(items);
      setTotal(pagedRes.total || 0);
      setPage(pagedRes.page || targetPage);
      setPageSize(pagedRes.page_size || targetPageSize);
      if (statsRes) {
        setStats(statsRes);
      }

      // 探查活跃事件是否有后台正在运行中的 RCA 排查任务 (status=running)
      const openCandidates = items.filter((i) => i.status !== 'resolved');
      if (openCandidates.length > 0) {
        Promise.allSettled(
          openCandidates.slice(0, 15).map((inc) => fetchRCAReportsList(inc.id).catch(() => []))
        ).then((results) => {
          setActiveRCAIncidentIds((prev) => {
            const next = new Set(prev);
            results.forEach((res, idx) => {
              if (res.status === 'fulfilled') {
                const isRunning = res.value.some((r) => r.status === 'running');
                if (isRunning) {
                  next.add(openCandidates[idx].id);
                }
              }
            });
            return next;
          });
        });
      }
    } catch (err: unknown) {
      message.error(`加载聚合事件失败：${err instanceof Error ? err.message : '未知错误'}`);
    } finally {
      setLoading(false);
    }
  }, [page, pageSize, searchKeyword, primaryURIFilter, severityFilter, statusFilter, rcaFilter, timeRange]);

  useEffect(() => {
    loadData(1, pageSize);
  }, []);

  const handleOpenRCA = async (inc: Incident) => {
    // 若已知已有排障报告，直接进入 RCA 抽屉展示诊断报告
    if (inc.has_rca_report) {
      setSelectedIncident(inc);
      setRcaOpen(true);
      return;
    }

    try {
      const history = await fetchRCAReportsList(inc.id);
      if (history && history.length > 0) {
        setSelectedIncident(inc);
        setRcaOpen(true);
        return;
      }
    } catch {
      // 网络异常时忽略
    }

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

  const handleResolveIncident = async (id: string) => {
    try {
      await resolveIncident(id);
      message.success('聚合事件已标记为已解决');
      loadData(page, pageSize);
    } catch (err: unknown) {
      message.error(`操作失败：${err instanceof Error ? err.message : '未知错误'}`);
    }
  };

  const handleDeleteIncident = async (id: string) => {
    try {
      await deleteIncident(id);
      message.success('聚合事件已删除');
      loadData(page, pageSize);
    } catch (err: unknown) {
      message.error(`删除失败：${err instanceof Error ? err.message : '未知错误'}`);
    }
  };

  const handleResetFilters = () => {
    setSearchKeyword('');
    setPrimaryURIFilter('');
    setSeverityFilter('');
    setStatusFilter('');
    setRcaFilter('');
    setTimeRange(null);
    setExpandedRowKeys([]);
    if (searchParams.get('id') || searchParams.get('primary_uri')) {
      setSearchParams({});
    }
    loadData(1, pageSize, {
      keyword: '',
      primary_uri: '',
      severity: '',
      status: '',
      rca: '',
      timeRange: null,
    });
  };

  const hasActiveFilters = Boolean(searchKeyword || primaryURIFilter || severityFilter || statusFilter || rcaFilter || timeRange);


  // 全局统计指标（优先取服务端全局统计，无则取本地 fallback）
  const activeIncidentsCount = stats ? stats.total_open : incidents.filter((i) => i.status !== 'resolved').length;
  const totalAlertsCount = stats ? stats.total_raw_alerts : incidents.reduce((acc, cur) => acc + (cur.alerts ? cur.alerts.length : 0), 0);
  const reductionRatio = stats ? stats.noise_reduction_rate.toFixed(1) : '90.0';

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
        const isAnalyzing = activeRCAIncidentIds.has(r.id) || r.status === 'analyzing';
        return (
          <div style={{ opacity: isResolved ? 0.75 : 1 }}>
            <div style={{ display: 'flex', alignItems: 'center', flexWrap: 'wrap', gap: 6 }}>
              <strong style={{ color: isResolved ? 'var(--text-secondary)' : 'var(--text-primary)', fontSize: 14 }}>
                {title}
              </strong>
              {isAnalyzing && (
                <Tag
                  color="purple"
                  icon={<SyncOutlined spin />}
                  style={{
                    borderRadius: 10,
                    fontSize: 11,
                    border: '1px solid rgba(146, 84, 222, 0.5)',
                    background: 'rgba(114, 46, 209, 0.18)',
                    color: '#d3adf7',
                    fontWeight: 500,
                  }}
                >
                  AI 正在排查
                </Tag>
              )}
            </div>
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
              loadData(1, pageSize, { primary_uri: uri });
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
      title: '状态 / RCA 诊断',
      key: 'status_rca',
      width: 170,
      render: (_: any, r: Incident) => {
        const isAnalyzing = activeRCAIncidentIds.has(r.id) || r.status === 'analyzing';
        const hasRCA = r.has_rca_report;
        const reportCount = r.rca_report_count || 0;
        return (
          <Space direction="vertical" size={4} style={{ display: 'flex' }}>
            <div>
              {isAnalyzing ? (
                <Tag color="purple" icon={<SyncOutlined spin />} style={{ fontWeight: 600 }}>
                  ANALYZING
                </Tag>
              ) : r.status === 'resolved' ? (
                <Tag color="default">RESOLVED</Tag>
              ) : (
                <Tag color="error">OPEN</Tag>
              )}
            </div>
            <div>
              {isAnalyzing ? (
                <Tooltip title="AI 专家系统正在分析遥测拓扑与链路指标，推导根本原因中... 点击直接查看推导进程">
                  <Tag
                    color="purple"
                    icon={<LoadingOutlined />}
                    style={{
                      margin: 0,
                      fontSize: 11,
                      cursor: 'pointer',
                      background: 'rgba(114, 46, 209, 0.2)',
                      border: '1px solid #722ed1',
                      color: '#d3adf7',
                      fontWeight: 600,
                    }}
                    onClick={() => handleOpenRCA(r)}
                  >
                    AI 实时推导中
                  </Tag>
                </Tooltip>
              ) : hasRCA ? (
                <Tooltip title={`已完成根因分析推导，累计生成 ${reportCount} 个排障诊断版本`}>
                  <Tag
                    color="cyan"
                    icon={<CheckCircleOutlined />}
                    style={{
                      margin: 0,
                      fontSize: 11,
                      cursor: 'pointer',
                      border: '1px solid rgba(19, 194, 194, 0.4)',
                    }}
                    onClick={() => handleOpenRCA(r)}
                  >
                    已诊断 {reportCount > 0 ? `(${reportCount})` : ''}
                  </Tag>
                </Tooltip>
              ) : (
                <Tooltip title="尚未进行过 RCA 根因排查">
                  <Tag
                    color="warning"
                    icon={<ClockCircleOutlined />}
                    style={{
                      margin: 0,
                      fontSize: 11,
                      border: '1px dashed rgba(250, 140, 22, 0.4)',
                    }}
                  >
                    待诊断
                  </Tag>
                </Tooltip>
              )}
            </div>
          </Space>
        );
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
      width: 190,
      render: (_: any, r: Incident) => {
        const isAnalyzing = activeRCAIncidentIds.has(r.id) || r.status === 'analyzing';
        const hasRCA = r.has_rca_report;
        return (
          <Space size="small">
            {isAnalyzing ? (
              <Button
                type="primary"
                size="small"
                icon={<SyncOutlined spin />}
                onClick={() => handleOpenRCA(r)}
                style={{
                  background: 'linear-gradient(135deg, #722ed1 0%, #1677ff 100%)',
                  borderColor: '#722ed1',
                  boxShadow: '0 0 10px rgba(114, 46, 209, 0.5)',
                  fontWeight: 600,
                }}
              >
                排查中 (查看)
              </Button>
            ) : hasRCA ? (
              <Button
                type="primary"
                size="small"
                icon={<FileSearchOutlined />}
                onClick={() => handleOpenRCA(r)}
                style={{
                  background: 'linear-gradient(135deg, #13c2c2 0%, #52c41a 100%)',
                  borderColor: '#13c2c2',
                  boxShadow: '0 2px 4px rgba(19, 194, 194, 0.25)',
                }}
              >
                查看报告
              </Button>
            ) : (
              <Button
                type="primary"
                size="small"
                icon={<AimOutlined />}
                onClick={() => handleOpenRCA(r)}
                style={{
                  background: 'linear-gradient(135deg, #1677ff 0%, #36cfc9 100%)',
                  borderColor: '#1677ff',
                }}
              >
                开始排查
              </Button>
            )}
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
        );
      },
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
                  (Keep 流式收敛)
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
                    loadData(1, pageSize, { primary_uri: '' });
                  }}
                  style={{ marginLeft: 8, fontSize: 12, padding: '2px 8px' }}
                >
                  📍 故障源: <code>{primaryURIFilter}</code>
                </Tag>
              )}
              {hasActiveFilters && !targetIncidentId && !primaryURIFilter && (
                <Tag color="geekblue" style={{ marginLeft: 8 }}>
                  已过滤: 共检索到 {total} 项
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
            <Input.Search
              placeholder="搜索事件标题 / 实体 URI / ID"
              value={searchKeyword}
              onChange={(e) => setSearchKeyword(e.target.value)}
              onSearch={() => loadData(1, pageSize)}
              style={{ width: 280 }}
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
                loadData(1, pageSize, { primary_uri: val });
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
              onChange={(val) => {
                setSeverityFilter(val);
                loadData(1, pageSize, { severity: val });
              }}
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
              onChange={(val) => {
                setStatusFilter(val);
                loadData(1, pageSize, { status: val });
              }}
              style={{ width: 135 }}
              placeholder="全部状态"
              options={[
                { label: '全部状态', value: '' },
                { label: '🔴 未恢复 (Open)', value: 'open' },
                { label: '🟡 分析中 (Analyzing)', value: 'analyzing' },
                { label: '⚪ 已恢复 (Resolved)', value: 'resolved' },
              ]}
            />

            {/* RCA 诊断状态过滤 */}
            <Select
              value={rcaFilter}
              onChange={(val) => {
                setRcaFilter(val);
                loadData(1, pageSize, { rca: val });
              }}
              style={{ width: 155 }}
              placeholder="全部诊断状态"
              options={[
                { label: '全部诊断状态', value: '' },
                { label: '🔍 已诊断 (有报告)', value: 'analyzed' },
                { label: '⏳ 待诊断 (无报告)', value: 'not_analyzed' },
              ]}
            />

            {/* 时间范围过滤 */}
            <DatePicker.RangePicker
              showTime
              format="YYYY-MM-DD HH:mm:ss"
              value={timeRange}
              onChange={(dates) => {
                const tr = dates as [Dayjs | null, Dayjs | null] | null;
                setTimeRange(tr);
                loadData(1, pageSize, { timeRange: tr });
              }}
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
                  onClick={() => loadData(page, pageSize)}
                  loading={loading}
                />
              </Tooltip>
            </div>
          </div>

          {/* 排查中事件专属呼吸发光动画样式 */}
          <style>{`
            @keyframes rcaPulseGlow {
              0% {
                box-shadow: inset 4px 0 0 #722ed1, 0 0 0 rgba(114, 46, 209, 0);
              }
              50% {
                box-shadow: inset 4px 0 0 #b37feb, 0 0 14px rgba(114, 46, 209, 0.45);
              }
              100% {
                box-shadow: inset 4px 0 0 #722ed1, 0 0 0 rgba(114, 46, 209, 0);
              }
            }
            .highlight-rca-analyzing-incident {
              background: rgba(114, 46, 209, 0.08) !important;
              animation: rcaPulseGlow 2.5s infinite ease-in-out;
            }
            .highlight-rca-analyzing-incident td {
              background: transparent !important;
            }
            .highlight-rca-analyzing-incident:hover td {
              background: rgba(114, 46, 209, 0.15) !important;
            }
          `}</style>

          {/* 正在排障中事件全局感知提示横幅 */}
          {activeRCAIncidentIds.size > 0 && (
            <AntdAlert
              style={{
                marginBottom: 16,
                background: 'rgba(114, 46, 209, 0.12)',
                border: '1px solid rgba(146, 84, 222, 0.45)',
                borderRadius: 8,
              }}
              message={
                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: 10 }}>
                  <Space>
                    <ThunderboltOutlined style={{ color: '#b37feb', fontSize: 16 }} />
                    <span style={{ color: '#d3adf7', fontWeight: 600 }}>
                      当前有 {activeRCAIncidentIds.size} 个运维事件正在执行 AI 根因推导 (RCA)
                    </span>
                  </Space>
                  <Space wrap size={8}>
                    {Array.from(activeRCAIncidentIds).map((id) => {
                      const inc = incidents.find((i) => i.id === id);
                      const displayTitle = inc ? (inc.title.length > 22 ? inc.title.substring(0, 22) + '...' : inc.title) : `${id.substring(0, 8)}...`;
                      return (
                        <Button
                          key={id}
                          size="small"
                          icon={<SyncOutlined spin />}
                          style={{
                            borderColor: '#722ed1',
                            color: '#d3adf7',
                            background: 'rgba(114, 46, 209, 0.25)',
                            fontSize: 12,
                            fontWeight: 500,
                          }}
                          onClick={() => {
                            if (inc) {
                              handleOpenRCA(inc);
                            } else {
                              setSearchKeyword(id);
                              loadData(1, pageSize, { keyword: id });
                            }
                          }}
                        >
                          {displayTitle} (查看推导)
                        </Button>
                      );
                    })}
                  </Space>
                </div>
              }
              type="info"
            />
          )}

          <Table
            dataSource={incidents}
            columns={columns}
            rowKey="id"
            loading={loading}
            pagination={{
              current: page,
              pageSize: pageSize,
              total: total,
              showSizeChanger: true,
              pageSizeOptions: ['10', '20', '50', '100'],
              showTotal: (t) => `共 ${t} 个事件 (第 ${page} 页)`,
              onChange: (p, ps) => {
                loadData(p, ps);
              },
            }}
            size="middle"
            style={{ background: 'transparent' }}
            locale={{ emptyText: hasActiveFilters ? '未找到符合筛选条件的运维事件' : '暂无聚合运维事件' }}
            rowClassName={(record) => {
              const isAnalyzing = activeRCAIncidentIds.has(record.id) || record.status === 'analyzing';
              if (isAnalyzing) return 'highlight-rca-analyzing-incident';
              if (record.id === targetIncidentId) return 'highlight-target-incident';
              return '';
            }}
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
        onAnalyzingChange={handleAnalyzingChange}
        onClose={() => {
          setRcaOpen(false);
          setSelectedIncident(null);
          loadData(page, pageSize);
        }}
      />
    </div>
  );
}

