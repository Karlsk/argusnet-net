import { useState, useEffect, useMemo, useRef, useCallback } from 'react';
import {
  Card,
  Table,
  Tag,
  Button,
  Space,
  Row,
  Col,
  Input,
  Select,
  Badge,
  Tooltip,
  Typography,
  message,
  Switch,
  Segmented,
  Popconfirm,
} from 'antd';
import {
  AlertOutlined,
  ReloadOutlined,
  ClearOutlined,
  ThunderboltOutlined,
  ApiOutlined,
  FireOutlined,
  SyncOutlined,
  RightOutlined,
  InfoCircleOutlined,
  StopOutlined,
  UndoOutlined,
  EyeInvisibleOutlined,
  CheckCircleOutlined,
} from '@ant-design/icons';
import { useNavigate } from 'react-router-dom';
import {
  fetchAlertsFeedPaged,
  dismissAlert,
  restoreAlert,
  batchDismissAlerts,
  batchRestoreAlerts,
  type NormalizedAlert,
  type Severity,
  type AlertQueryParams,
} from '../api/alert';
import { fetchProviders, type DataProvider } from '../api/provider';
import { useLocalStorage } from '../hooks/useLocalStorage';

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

export default function AlertFeed() {
  const navigate = useNavigate();
  const [alerts, setAlerts] = useState<NormalizedAlert[]>([]);
  const [total, setTotal] = useState<number>(0);
  const [page, setPage] = useState<number>(1);
  const [pageSize, setPageSize] = useState<number>(15);
  const [providers, setProviders] = useState<DataProvider[]>([]);
  const [loading, setLoading] = useState(false);

  // 过滤条件
  const [searchKeyword, setSearchKeyword] = useState('');
  const [severityFilter, setSeverityFilter] = useState('');
  const [providerFilter, setProviderFilter] = useState('');
  const [flappingOnly, setFlappingOnly] = useState(false);
  // Dismiss 三态过滤: 'false'(仅活跃,默认), 'true'(仅已忽略), 'all'(全部)
  const [dismissedFilter, setDismissedFilter] = useState<'false' | 'true' | 'all'>('false');
  const [activeTotal, setActiveTotal] = useState(0);
  const [dismissedTotal, setDismissedTotal] = useState(0);
  // 正在 dismiss/restore 操作中的指纹集合
  const [dismissingFPs, setDismissingFPs] = useState<Set<string>>(new Set());
  // 表格多选行 Key (使用 id 或 fingerprint)
  const [selectedRowKeys, setSelectedRowKeys] = useState<React.Key[]>([]);
  const [batchLoading, setBatchLoading] = useState<boolean>(false);

  // 自动刷新 (毫秒, 0 表示关闭，持久化到 localStorage)
  const [autoRefreshInterval, setAutoRefreshInterval] = useLocalStorage<number>(
    'alert_feed_auto_refresh_interval',
    10000
  );
  const timerRef = useRef<any>(null);

  const loadData = useCallback(async (
    targetPage = page,
    targetPageSize = pageSize,
    showLoading = true,
    overrideFilters?: {
      keyword?: string;
      severity?: string;
      provider?: string;
      flapping?: boolean;
      dismissed?: 'false' | 'true' | 'all';
    }
  ) => {
    if (showLoading) setLoading(true);
    try {
      const kw = overrideFilters && 'keyword' in overrideFilters ? overrideFilters.keyword : searchKeyword;
      const sev = overrideFilters && 'severity' in overrideFilters ? overrideFilters.severity : severityFilter;
      const prov = overrideFilters && 'provider' in overrideFilters ? overrideFilters.provider : providerFilter;
      const flap = overrideFilters && 'flapping' in overrideFilters ? overrideFilters.flapping : flappingOnly;
      const dis = overrideFilters && 'dismissed' in overrideFilters
        ? overrideFilters.dismissed
        : dismissedFilter;

      const params: AlertQueryParams = {
        page: targetPage,
        page_size: targetPageSize,
        severity: sev || undefined,
        provider_id: prov || undefined,
        keyword: kw ? kw.trim() : undefined,
        flapping_only: flap || undefined,
        dismissed: dis || undefined,
      };

      const [pagedRes, provData] = await Promise.all([
        fetchAlertsFeedPaged(params),
        fetchProviders().catch(() => []),
      ]);

      setAlerts(pagedRes.items || []);
      setTotal(pagedRes.total || 0);
      setActiveTotal(pagedRes.active_total ?? 0);
      setDismissedTotal(pagedRes.dismissed_total ?? 0);
      setPage(pagedRes.page || targetPage);
      setPageSize(pagedRes.page_size || targetPageSize);
      setProviders(provData || []);
    } catch (err) {
      if (showLoading) {
        message.error(`加载告警流失败: ${err instanceof Error ? err.message : String(err)}`);
      }
    } finally {
      if (showLoading) setLoading(false);
    }
  }, [page, pageSize, searchKeyword, severityFilter, providerFilter, flappingOnly, dismissedFilter]);

  // 处理 Dismiss 操作 (以实例唯一 ID 优先，兼容指纹)
  const handleDismiss = useCallback(async (identifier: string) => {
    setDismissingFPs(prev => new Set(prev).add(identifier));
    try {
      await dismissAlert(identifier);
      message.success('告警已忽略');
      setActiveTotal(prev => Math.max(0, prev - 1));
      setDismissedTotal(prev => prev + 1);
      if (dismissedFilter === 'all') {
        setAlerts(prev => prev.map(a => ((a.id && a.id === identifier) || a.fingerprint === identifier) ? { ...a, dismissed_at: new Date().toISOString() } : a));
      } else {
        setAlerts(prev => prev.filter(a => (a.id ? a.id !== identifier : a.fingerprint !== identifier)));
        setTotal(prev => Math.max(0, prev - 1));
      }
    } catch (err) {
      message.error(`忽略失败: ${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setDismissingFPs(prev => { const s = new Set(prev); s.delete(identifier); return s; });
    }
  }, [dismissedFilter]);

  // 处理 Restore 操作 (以实例唯一 ID 优先，兼容指纹)
  const handleRestore = useCallback(async (identifier: string) => {
    setDismissingFPs(prev => new Set(prev).add(identifier));
    try {
      await restoreAlert(identifier);
      message.success('已恢复告警');
      setActiveTotal(prev => prev + 1);
      setDismissedTotal(prev => Math.max(0, prev - 1));
      if (dismissedFilter === 'all') {
        setAlerts(prev => prev.map(a => ((a.id && a.id === identifier) || a.fingerprint === identifier) ? { ...a, dismissed_at: undefined, dismissed_by: undefined } : a));
      } else {
        setAlerts(prev => prev.filter(a => (a.id ? a.id !== identifier : a.fingerprint !== identifier)));
        setTotal(prev => Math.max(0, prev - 1));
      }
    } catch (err) {
      message.error(`恢复失败: ${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setDismissingFPs(prev => { const s = new Set(prev); s.delete(identifier); return s; });
    }
  }, [dismissedFilter]);

  // 批量忽略操作
  const handleBatchDismiss = useCallback(async () => {
    if (selectedRowKeys.length === 0) return;
    setBatchLoading(true);
    try {
      const keys = selectedRowKeys.map((k) => String(k));
      const res = await batchDismissAlerts(keys);
      message.success(`已批量忽略 ${res.count ?? keys.length} 条告警`);
      setSelectedRowKeys([]);
      loadData(page, pageSize, true);
    } catch (err) {
      message.error(`批量忽略失败: ${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBatchLoading(false);
    }
  }, [selectedRowKeys, page, pageSize, loadData]);

  // 批量恢复操作
  const handleBatchRestore = useCallback(async () => {
    if (selectedRowKeys.length === 0) return;
    setBatchLoading(true);
    try {
      const keys = selectedRowKeys.map((k) => String(k));
      const res = await batchRestoreAlerts(keys);
      message.success(`已批量恢复 ${res.count ?? keys.length} 条告警`);
      setSelectedRowKeys([]);
      loadData(page, pageSize, true);
    } catch (err) {
      message.error(`批量恢复失败: ${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBatchLoading(false);
    }
  }, [selectedRowKeys, page, pageSize, loadData]);

  useEffect(() => {
    loadData(1, pageSize, true);
  }, []);

  // 自动轮询
  useEffect(() => {
    if (timerRef.current) {
      clearInterval(timerRef.current);
      timerRef.current = null;
    }
    if (autoRefreshInterval > 0) {
      timerRef.current = setInterval(() => {
        loadData(page, pageSize, false);
      }, autoRefreshInterval);
    }
    return () => {
      if (timerRef.current) clearInterval(timerRef.current);
    };
  }, [autoRefreshInterval, loadData, page, pageSize]);

  // 提取动态 Provider 选项列表（优先 provider_name）
  const providerOptions = useMemo(() => {
    const map = new Map<string, string>();
    for (const p of providers) {
      map.set(p.name || p.id, `${p.name || p.id} (${p.category || 'alert'})`);
    }
    for (const a of alerts) {
      const name = a.provider_name || a.provider_id;
      if (name && !map.has(name)) {
        map.set(name, name);
      }
    }
    return [
      { label: '全部数据源 Provider', value: '' },
      ...Array.from(map.entries()).map(([val, label]) => ({
        label,
        value: val,
      })),
    ];
  }, [providers, alerts]);

  const hasActiveFilters = Boolean(searchKeyword || severityFilter || providerFilter || flappingOnly || dismissedFilter !== 'false');

  // 统计指标
  const criticalCount = alerts.filter((a) => a.severity === 'critical').length;
  const majorCount = alerts.filter((a) => a.severity === 'major').length;
  const flappingCount = alerts.filter((a) => a.flap_count && a.flap_count > 0).length;
  const rawSumCount = alerts.reduce((sum, a) => sum + (a.count || 1), 0);
  const totalCount = total;
  const incidentCount = useMemo(() => {
    const incSet = new Set<string>();
    for (const a of alerts) {
      if (a.incident_id) {
        incSet.add(a.incident_id);
      }
    }
    return incSet.size;
  }, [alerts]);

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
      title: '告警名称 / 指纹',
      dataIndex: 'name',
      key: 'name',
      width: 240,
      render: (name: string, record: NormalizedAlert) => (
        <div>
          <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
            <span
              style={{
                fontWeight: 600,
                color: record.dismissed_at ? 'var(--text-secondary)' : 'var(--text-primary)',
                fontSize: 14,
                textDecoration: record.dismissed_at ? 'line-through' : undefined,
              }}
            >
              {name}
            </span>
            {record.dismissed_at && (
              <Tag color="default" style={{ fontSize: 11, margin: 0 }}>
                已忽略
              </Tag>
            )}
          </div>
          <div style={{ fontSize: 11, color: 'var(--text-secondary)', marginTop: 2, fontFamily: 'monospace', display: 'flex', gap: 8 }}>
            {record.id && record.id !== record.fingerprint && (
              <span>ID: {record.id.length > 14 ? `${record.id.substring(0, 14)}...` : record.id}</span>
            )}
            <span>FP: {record.fingerprint ? `${record.fingerprint.substring(0, 10)}...` : '-'}</span>
          </div>
        </div>
      ),
    },
    {
      title: '严重级别',
      dataIndex: 'severity',
      key: 'severity',
      width: 100,
      render: (sev: Severity) => <Tag color={severityColor(sev)}>{sev.toUpperCase()}</Tag>,
    },
    {
      title: '目标实体 (Entity URI)',
      dataIndex: 'entity_uri',
      key: 'entity_uri',
      render: (uri: string, r: NormalizedAlert) => (
        <div>
          <span style={{ fontFamily: 'monospace', fontWeight: 600, color: 'var(--color-primary, #1677ff)' }}>
            {uri}
          </span>
          {r.entity_type && (
            <Tag color="cyan" style={{ marginLeft: 6, fontSize: 11, padding: '0 4px' }}>
              {r.entity_type}
            </Tag>
          )}
        </div>
      ),
    },
    {
      title: '数据源 (Provider)',
      key: 'provider',
      width: 160,
      render: (_: any, r: NormalizedAlert) => {
        const provName = r.provider_name || r.provider_id || '默认数据源';
        return (
          <Tag icon={<ApiOutlined />} color="purple">
            {provName}
          </Tag>
        );
      },
    },
    {
      title: '去重触发',
      dataIndex: 'count',
      key: 'count',
      width: 110,
      render: (c: number) => (
        <Tooltip title={`在去重时间窗口内连续拦截并折叠了 ${c || 1} 次重复上报`}>
          <Badge
            count={c || 1}
            overflowCount={999}
            style={{ backgroundColor: c > 1 ? '#fa8c16' : '#8c8c8c' }}
          />
        </Tooltip>
      ),
    },
    {
      title: (
        <Space size={4}>
          <span>震荡状态</span>
          <Tooltip title="【告警震荡 Flapping 说明】当同一监控对象在短时间内频繁发生状态翻转（如端口频繁 Up/Down 抖动、BGP/ISIS 邻居反复断连振荡、或告警在窗口期内反复触发与自愈/严重级别升降）时，系统会自动累计翻转频次并标记为震荡，防止告警风暴与误判。">
            <InfoCircleOutlined style={{ color: 'var(--text-secondary)', cursor: 'pointer', fontSize: 13 }} />
          </Tooltip>
        </Space>
      ),
      dataIndex: 'flap_count',
      key: 'flap_count',
      width: 125,
      render: (f: number) =>
        f > 0 ? (
          <Tooltip title={`该告警在聚合窗口期内已连续发生 ${f} 次状态翻转/复发`}>
            <Tag color="volcano" icon={<ThunderboltOutlined />} style={{ cursor: 'pointer' }}>
              {f} 次翻转
            </Tag>
          </Tooltip>
        ) : (
          <Tooltip title="状态持续平稳，未检测到短时间内的频繁状态翻转">
            <span style={{ color: 'var(--text-secondary)', fontSize: 12, cursor: 'default' }}>稳定</span>
          </Tooltip>
        ),
    },
    {
      title: '首次 / 最近上报时间',
      key: 'times',
      width: 200,
      render: (_: any, a: NormalizedAlert) => (
        <div style={{ fontSize: 12, lineHeight: 1.5 }}>
          <div>
            <span style={{ color: 'var(--text-secondary)' }}>最近: </span>
            <strong style={{ color: 'var(--text-primary)' }}>{formatDateTime(a.last_seen_at)}</strong>
          </div>
          <div>
            <span style={{ color: 'var(--text-secondary)' }}>首次: </span>
            <span>{formatDateTime(a.started_at)}</span>
          </div>
        </div>
      ),
    },
    {
      title: '所属事件 (Incident)',
      key: 'incident',
      width: 200,
      render: (_: any, a: NormalizedAlert) => {
        if (a.incident_id) {
          return (
            <Tooltip title={`点击跳转并定位事件: ${a.incident_title || a.incident_id}`}>
              <Button
                type="link"
                size="small"
                icon={<FireOutlined style={{ color: '#ff4d4f' }} />}
                style={{ padding: 0, fontWeight: 600, display: 'flex', alignItems: 'center', gap: 4 }}
                onClick={() => navigate(`/incidents?id=${encodeURIComponent(a.incident_id!)}`)}
              >
                <span>{a.incident_id.substring(0, 8)}...</span>
                <RightOutlined style={{ fontSize: 10 }} />
              </Button>
            </Tooltip>
          );
        }
        if (a.labels?.silenced === 'true') {
          return (
            <Tooltip title={`命中静默规则: ${a.labels.silence_rule || '未命名规则'}，已静默不生成事件`}>
              <Tag color="warning">
                🔇 已静默屏蔽
              </Tag>
            </Tooltip>
          );
        }
        return (
          <span style={{ color: 'var(--text-secondary)', fontSize: 12 }}>
            未聚类 (独立告警)
          </span>
        );
      },
    },
    {
      title: '操作',
      key: 'action',
      width: 90,
      render: (_: any, a: NormalizedAlert) => {
        const targetKey = a.id || a.fingerprint;
        const isBusy = dismissingFPs.has(targetKey);
        if (a.dismissed_at) {
          // 已 Dismiss → 显示「恢复」按钮
          return (
            <Tooltip title={`已于 ${formatDateTime(a.dismissed_at)} 忽略，点击恢复`}>
              <Button
                size="small"
                type="text"
                icon={<UndoOutlined style={{ color: '#52c41a' }} />}
                loading={isBusy}
                onClick={() => handleRestore(targetKey)}
                style={{ color: '#52c41a' }}
              >
                恢复
              </Button>
            </Tooltip>
          );
        }
        return (
          <Tooltip title="忽略此告警（Dismiss），使其不再显示在默认视图中，可随时恢复">
            <Button
              size="small"
              type="text"
              icon={<StopOutlined style={{ color: '#8c8c8c' }} />}
              loading={isBusy}
              onClick={() => handleDismiss(targetKey)}
              style={{ color: '#8c8c8c' }}
              danger
            >
              忽略
            </Button>
          </Tooltip>
        );
      },
    },
  ];

  return (
    <div style={{ padding: '0 0 24px 0' }}>
      <Space direction="vertical" size="large" style={{ width: '100%' }}>
        {/* 顶部标题与功能说明 */}
        <div
          style={{
            display: 'flex',
            justifyContent: 'space-between',
            alignItems: 'center',
            flexWrap: 'wrap',
            gap: 12,
          }}
        >
          <div style={{margin: 10}}>
            <h2 style={{ margin: 0, color: 'var(--text-primary)', display: 'flex', alignItems: 'center', gap: 8 }}>
              <AlertOutlined style={{ color: '#1677ff' }} />
              告警动态流 (Alerts Feed)
            </h2>
            <div style={{ color: 'var(--text-secondary)', fontSize: 13, marginTop: 4 }}>
              全量统一接入流大盘（Keep 风格） — 汇聚各 Provider 数据源的标准化告警流，实时跟踪去重与事件收敛状态
            </div>
          </div>
          <Space>
            <div style={{ display: 'flex', alignItems: 'center', gap: 8, marginRight: 8 }}>
              <span style={{ fontSize: 13, color: 'var(--text-secondary)' }}>自动刷新:</span>
              <Select
                value={autoRefreshInterval}
                onChange={(val) => setAutoRefreshInterval(val)}
                size="small"
                style={{ width: 100 }}
                options={[
                  { label: '关闭', value: 0 },
                  { label: '10 秒', value: 10000 },
                  { label: '30 秒', value: 30000 },
                  { label: '60 秒', value: 60000 },
                ]}
              />
            </div>
            <Button
              icon={<ReloadOutlined spin={loading} />}
              onClick={() => loadData(page, pageSize, true)}
              loading={loading}
            >
              刷新
            </Button>
          </Space>
        </div>

        {/* 统计指标卡片 */}
        <Row gutter={[16, 16]} style={{marginLeft: 10, marginRight: 10}}>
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
              <div style={{ color: 'var(--text-secondary)', fontSize: 13 }}>当前流式告警 (Feed Items)</div>
              <div style={{ fontSize: 24, fontWeight: 'bold', color: 'var(--text-primary)', marginTop: 4 }}>
                {totalCount}{' '}
                <span style={{ fontSize: 13, fontWeight: 'normal', color: 'var(--text-secondary)' }}>
                  条 (累计截获 {rawSumCount} 次)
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
              <div style={{ color: 'var(--text-secondary)', fontSize: 13 }}>Critical / Major 严重告警</div>
              <div style={{ fontSize: 24, fontWeight: 'bold', color: '#ff4d4f', marginTop: 4 }}>
                {criticalCount + majorCount}{' '}
                <span style={{ fontSize: 13, fontWeight: 'normal', color: 'var(--text-secondary)' }}>
                  (Critical: {criticalCount}, Major: {majorCount})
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
              <div style={{ color: 'var(--text-secondary)', fontSize: 13 }}>震荡抖动告警 (Flapping)</div>
              <div style={{ fontSize: 24, fontWeight: 'bold', color: '#fa8c16', marginTop: 4 }}>
                {flappingCount}{' '}
                <span style={{ fontSize: 13, fontWeight: 'normal', color: 'var(--text-secondary)' }}>
                  条处于翻转状态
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
              <div style={{ color: 'var(--text-secondary)', fontSize: 13 }}>已关联聚合事件 (Incidents)</div>
              <div style={{ fontSize: 24, fontWeight: 'bold', color: '#52c41a', marginTop: 4 }}>
                {incidentCount}{' '}
                <span style={{ fontSize: 13, fontWeight: 'normal', color: 'var(--text-secondary)' }}>
                  个活跃故障群
                </span>
              </div>
            </Card>
          </Col>
        </Row>

        {/* 告警流大盘与多维筛选卡片 */}
        <Card
          bordered={false}
          style={{ background: 'var(--bg-elevated, #141414)', borderRadius: 8 }}
          title={
            <Space>
              <SyncOutlined style={{ color: 'var(--color-primary, #1677ff)' }} />
              <span style={{ color: 'var(--text-primary)' }}>实时告警流大盘</span>
              {dismissedFilter === 'true' && (
                <Tag color="default" icon={<StopOutlined />} style={{ marginLeft: 8 }}>
                  仅展示已忽略告警 ({dismissedTotal})
                </Tag>
              )}
              {dismissedFilter === 'all' && (
                <Tag color="warning" icon={<EyeInvisibleOutlined />} style={{ marginLeft: 8 }}>
                  含已忽略告警 (全部)
                </Tag>
              )}
              {hasActiveFilters && (
                <Tag color="geekblue" style={{ marginLeft: 8 }}>
                  已过滤: 共检索到 {total} 条
                </Tag>
              )}
            </Space>
          }
        >
          {/* 筛选过滤工具栏 */}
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
            {/* 状态分段控制器 (仅活跃/仅已忽略/全部) */}
            <Segmented
              value={dismissedFilter}
              onChange={(val) => {
                const next = val as 'false' | 'true' | 'all';
                setDismissedFilter(next);
                setSelectedRowKeys([]);
                loadData(1, pageSize, true, { dismissed: next });
              }}
              options={[
                {
                  label: (
                    <span style={{ display: 'inline-flex', alignItems: 'center', gap: 4, padding: '0 4px' }}>
                      <ThunderboltOutlined style={{ color: '#1677ff' }} />
                      活跃 ({activeTotal})
                    </span>
                  ),
                  value: 'false',
                },
                {
                  label: (
                    <span style={{ display: 'inline-flex', alignItems: 'center', gap: 4, padding: '0 4px' }}>
                      <StopOutlined style={{ color: '#8c8c8c' }} />
                      已忽略 ({dismissedTotal})
                    </span>
                  ),
                  value: 'true',
                },
                {
                  label: <span style={{ padding: '0 4px' }}>全部</span>,
                  value: 'all',
                },
              ]}
            />

            <div style={{ width: 1, height: 20, background: 'var(--border-color, rgba(255,255,255,0.12))', margin: '0 2px' }} />

            {/* 关键词/实体搜索 */}
            <Input.Search
              placeholder="搜索告警名称 / 实体 URI / 指纹 / 描述"
              value={searchKeyword}
              onChange={(e) => setSearchKeyword(e.target.value)}
              onSearch={() => loadData(1, pageSize, true)}
              style={{ width: 280 }}
              allowClear
            />

            {/* 严重级别过滤 */}
            <Select
              placeholder="全部严重级别"
              value={severityFilter || undefined}
              onChange={(val) => {
                const s = val || '';
                setSeverityFilter(s);
                loadData(1, pageSize, true, { severity: s });
              }}
              style={{ width: 140 }}
              allowClear
              options={[
                { label: '全部严重级别', value: '' },
                { label: '🔴 CRITICAL', value: 'critical' },
                { label: '🟠 MAJOR', value: 'major' },
                { label: '🟡 MINOR', value: 'minor' },
                { label: '🔵 WARNING', value: 'warning' },
                { label: '⚪ INFO', value: 'info' },
              ]}
            />

            {/* 数据源 Provider 过滤 */}
            <Select
              placeholder="全部数据源 Provider"
              value={providerFilter || undefined}
              onChange={(val) => {
                const p = val || '';
                setProviderFilter(p);
                loadData(1, pageSize, true, { provider: p });
              }}
              style={{ width: 220 }}
              allowClear
              options={providerOptions}
            />

            {/* 仅看震荡 */}
            <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
              <Switch
                checked={flappingOnly}
                onChange={(checked) => {
                  setFlappingOnly(checked);
                  loadData(1, pageSize, true, { flapping: checked });
                }}
                size="small"
              />
              <span style={{ fontSize: 13, color: 'var(--text-secondary)' }}>仅看震荡 Flapping</span>
            </div>

            {/* 重置筛选 */}
            {hasActiveFilters && (
              <Button
                icon={<ClearOutlined />}
                onClick={() => {
                  setSelectedRowKeys([]);
                  setSearchKeyword('');
                  setSeverityFilter('');
                  setProviderFilter('');
                  setFlappingOnly(false);
                  setDismissedFilter('false');
                  loadData(1, pageSize, true, {
                    keyword: '',
                    severity: '',
                    provider: '',
                    flapping: false,
                    dismissed: 'false',
                  });
                }}
              >
                重置
              </Button>
            )}

            {/* 靠右对齐的纯图标刷新按钮 */}
            <div style={{ marginLeft: 'auto' }}>
              <Tooltip title="刷新告警流">
                <Button
                  icon={<ReloadOutlined />}
                  onClick={() => loadData(page, pageSize, true)}
                  loading={loading}
                />
              </Tooltip>
            </div>
          </div>

          {/* 批量操作工具栏 */}
          {selectedRowKeys.length > 0 && (
            <div
              style={{
                padding: '10px 16px',
                marginBottom: 16,
                background: 'rgba(22, 119, 255, 0.08)',
                border: '1px solid rgba(22, 119, 255, 0.3)',
                borderRadius: 8,
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'space-between',
                boxShadow: '0 2px 8px rgba(0, 0, 0, 0.15)',
              }}
            >
              <Space size="middle">
                <span style={{ fontSize: 13, color: 'var(--text-primary)' }}>
                  已选中 <strong style={{ color: '#1677ff' }}>{selectedRowKeys.length}</strong> 条告警
                </span>

                {/* 批量忽略：在活跃或全部视图下展示 */}
                {dismissedFilter !== 'true' && (
                  <Popconfirm
                    title="确认批量忽略"
                    description={`确定要忽略选中的 ${selectedRowKeys.length} 条告警吗？忽略后将从活跃流中移除。`}
                    onConfirm={handleBatchDismiss}
                    okText="确定忽略"
                    cancelText="取消"
                    okButtonProps={{ danger: true, loading: batchLoading }}
                  >
                    <Button
                      danger
                      icon={<EyeInvisibleOutlined />}
                      loading={batchLoading}
                    >
                      批量忽略 ({selectedRowKeys.length})
                    </Button>
                  </Popconfirm>
                )}

                {/* 批量恢复：在已忽略或全部视图下展示 */}
                {dismissedFilter !== 'false' && (
                  <Popconfirm
                    title="确认批量恢复"
                    description={`确定要恢复选中的 ${selectedRowKeys.length} 条已忽略告警吗？恢复后将重新纳入活跃监控流。`}
                    onConfirm={handleBatchRestore}
                    okText="确定恢复"
                    cancelText="取消"
                    okButtonProps={{ loading: batchLoading }}
                  >
                    <Button
                      type="primary"
                      icon={<UndoOutlined />}
                      loading={batchLoading}
                      style={{ background: '#52c41a', borderColor: '#52c41a' }}
                    >
                      批量恢复 ({selectedRowKeys.length})
                    </Button>
                  </Popconfirm>
                )}
              </Space>

              <Button
                type="link"
                size="small"
                onClick={() => setSelectedRowKeys([])}
                style={{ padding: 0 }}
              >
                取消选择
              </Button>
            </div>
          )}

          {/* 表格 */}
          <Table
            dataSource={alerts}
            columns={columns}
            rowKey={(record) => record.id || record.fingerprint}
            loading={loading}
            rowSelection={{
              selectedRowKeys,
              onChange: (keys) => setSelectedRowKeys(keys),
            }}
            onRow={(record) => ({
              style: record.dismissed_at
                ? {
                    opacity: 0.65,
                    backgroundColor: 'rgba(255, 255, 255, 0.02)',
                  }
                : undefined,
            })}
            pagination={{
              current: page,
              pageSize: pageSize,
              total: total,
              showSizeChanger: true,
              pageSizeOptions: ['15', '30', '50', '100'],
              showTotal: (t) => `共 ${t} 条告警流 (第 ${page} 页)`,
              onChange: (p, ps) => {
                loadData(p, ps, true);
              },
            }}
            size="middle"
            style={{ background: 'transparent' }}
            locale={{ emptyText: hasActiveFilters ? '未找到符合筛选条件的告警' : '暂无流式告警数据' }}
            expandable={{
              expandedRowRender: (record: NormalizedAlert) => (
                <div
                  style={{
                    padding: '12px 18px',
                    background: 'rgba(22, 119, 255, 0.03)',
                    border: '1px dashed rgba(22, 119, 255, 0.25)',
                    borderRadius: 8,
                  }}
                >
                  <Row gutter={[16, 12]}>
                    <Col span={12}>
                      <div style={{ fontWeight: 600, color: 'var(--text-primary)', marginBottom: 6, fontSize: 13 }}>
                        🏷️ 告警元数据标签 (Labels):
                      </div>
                      {record.labels && Object.keys(record.labels).length > 0 ? (
                        <Space wrap style={{ overflow: 'hidden' }}>
                          {Object.entries(record.labels).map(([k, v]) => (
                            <Tag
                              key={k}
                              color="blue"
                              style={{
                                maxWidth: 240,
                                overflow: 'hidden',
                                textOverflow: 'ellipsis',
                                whiteSpace: 'nowrap',
                                display: 'inline-flex',
                                alignItems: 'center',
                              }}
                              title={`${k}: ${v}`}
                            >
                              <strong>{k}</strong>:&nbsp;
                              <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                                {String(v)}
                              </span>
                            </Tag>
                          ))}
                        </Space>
                      ) : (
                        <span style={{ color: 'var(--text-secondary)' }}>无附加标签</span>
                      )}
                    </Col>
                    {/* <Col span={12}>
                      <div style={{ fontWeight: 600, color: 'var(--text-primary)', marginBottom: 6, fontSize: 13 }}>
                        📝 详细描述与上下文 (Description):
                      </div>
                      <Paragraph
                        style={{
                          margin: 0,
                          fontSize: 12,
                          color: 'var(--text-secondary)',
                          background: 'rgba(0, 0, 0, 0.2)',
                          padding: '6px 10px',
                          borderRadius: 4,
                        }}
                      >
                        {record.description || '无详细描述'}
                      </Paragraph>
                    </Col> */}
                  </Row>
                  <div style={{ marginTop: 10, fontSize: 12, color: 'var(--text-secondary)' }}>
                    唯一指纹 (Fingerprint): <Text code>{record.fingerprint}</Text>
                  </div>
                </div>
              ),
            }}
          />
        </Card>
      </Space>
    </div>
  );
}
