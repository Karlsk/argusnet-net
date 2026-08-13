import { useState, useEffect } from 'react';
import {
  Button,
  Card,
  Row,
  Col,
  Statistic,
  Space,
  message,
  Alert,
  Table,
  Tag,
  Tooltip,
  Modal,
  Tabs,
  Select,
  Badge,
} from 'antd';
import {
  SyncOutlined,
  CheckCircleOutlined,
  WarningOutlined,
  ClockCircleOutlined,
  NodeIndexOutlined,
  ApartmentOutlined,
  HistoryOutlined,
  CloseCircleOutlined,
  ReloadOutlined,
} from '@ant-design/icons';
import { triggerFullSync, fetchSyncLogs, type SyncLog } from '../api/sync';
import type { SyncResultData } from '../api/types';

export default function Sync() {
  const [syncing, setSyncing] = useState(false);
  const [result, setResult] = useState<SyncResultData | null>(null);
  const [error, setError] = useState<string | null>(null);
  
  // 日志列表状态
  const [logs, setLogs] = useState<SyncLog[]>([]);
  const [loadingLogs, setLoadingLogs] = useState(false);
  const [logLimit, setLogLimit] = useState(100);
  const [activeTab, setActiveTab] = useState<'all' | 'full' | 'incremental'>('all');

  const loadLogs = async (limit: number = logLimit) => {
    setLoadingLogs(true);
    try {
      const data = await fetchSyncLogs(limit);
      setLogs(data);
    } catch (err: unknown) {
      console.error('Failed to load sync logs', err);
    } finally {
      setLoadingLogs(false);
    }
  };

  useEffect(() => {
    loadLogs(logLimit);
  }, [logLimit]);

  const fullLogs = logs.filter((l) => l.SyncType === 'full');
  const incLogs = logs.filter((l) => l.SyncType === 'incremental');

  const displayLogs = logs.filter((l) => {
    if (activeTab === 'full') return l.SyncType === 'full';
    if (activeTab === 'incremental') return l.SyncType === 'incremental';
    return true;
  });

  const handleSync = () => {
    Modal.confirm({
      title: '确认执行全量同步？',
      content: '此操作将清除当前图数据库中的所有数据并从 Connector 重新拉取。同步期间会持有写锁，阻塞增量同步和快照恢复。',
      okText: '确认同步',
      cancelText: '取消',
      okButtonProps: { danger: true },
      onOk: async () => {
        setSyncing(true);
        setError(null);
        setResult(null);
        try {
          const data = await triggerFullSync();
          setResult(data);
          message.success('全量同步完成');
          loadLogs();
        } catch (err: unknown) {
          const msg = err instanceof Error ? err.message : '未知错误';
          setError(msg);
          message.error(`同步失败：${msg}`);
          loadLogs();
        } finally {
          setSyncing(false);
        }
      },
    });
  };

  // 格式化时间字符串
  const formatTime = (timeStr: string) => {
    if (!timeStr) return '-';
    try {
      const date = new Date(timeStr);
      return date.toLocaleString('zh-CN', { hour12: false });
    } catch {
      return timeStr;
    }
  };

  // Table 列定义
  const columns = [
    {
      title: '状态',
      dataIndex: 'Status',
      key: 'Status',
      render: (status: string, record: SyncLog) => {
        if (status === 'success') {
          if (record.ErrorMessage) {
            return (
              <Tooltip
                overlayStyle={{ maxWidth: '600px' }}
                title={
                  <div style={{ whiteSpace: 'pre-line', fontSize: '13px' }}>
                    {record.ErrorMessage}
                  </div>
                }
              >
                <Tag color="warning" style={{ cursor: 'pointer' }}>
                  PARTIAL <WarningOutlined />
                </Tag>
              </Tooltip>
            );
          }
          return <Tag color="success">SUCCESS</Tag>;
        }
        return (
          <Tooltip
            overlayStyle={{ maxWidth: '600px' }}
            title={
              <div style={{ whiteSpace: 'pre-line', fontSize: '13px' }}>
                {record.ErrorMessage || '未记录详细报错'}
              </div>
            }
          >
            <Tag color="error" style={{ cursor: 'pointer' }}>
              FAILED <CloseCircleOutlined />
            </Tag>
          </Tooltip>
        );
      },
    },
    {
      title: '类型',
      dataIndex: 'SyncType',
      key: 'SyncType',
      render: (type: string) => {
        return type === 'full' ? (
          <Tag color="blue">全量同步</Tag>
        ) : (
          <Tag color="cyan">增量同步</Tag>
        );
      },
    },
    {
      title: '节点创建',
      dataIndex: 'NodesCreated',
      key: 'NodesCreated',
      render: (val: number) => <span style={{ color: val > 0 ? '#3b82f6' : 'inherit' }}>+{val}</span>,
    },
    {
      title: '关系创建',
      dataIndex: 'RelationsCreated',
      key: 'RelationsCreated',
      render: (val: number) => <span style={{ color: val > 0 ? '#10b981' : 'inherit' }}>+{val}</span>,
    },
    {
      title: '跳过孤儿边',
      dataIndex: 'OrphanEdges',
      key: 'OrphanEdges',
      render: (val: number) => (
        <span style={{ color: val > 0 ? '#f59e0b' : 'inherit', fontWeight: val > 0 ? 'bold' : 'normal' }}>
          {val}
        </span>
      ),
    },
    {
      title: '耗时',
      dataIndex: 'DurationMs',
      key: 'DurationMs',
      render: (val: number) => `${val}ms`,
    },
    {
      title: '执行时间',
      dataIndex: 'StartedAt',
      key: 'StartedAt',
      render: (val: string) => formatTime(val),
    },
  ];

  return (
    <div className="page-content">
      <div className="page-header">
        <h1 className="page-title">同步控制</h1>
      </div>

      <div style={{ display: 'flex', flexDirection: 'column', gap: '24px', width: '100%' }}>
        {/* 同步操作卡片 */}
        <div className="stat-card">
          <h3 style={{ color: 'var(--text-primary)', marginBottom: 8, fontSize: 16, fontWeight: 600 }}>
            全量同步
          </h3>
          <p style={{ color: 'var(--text-secondary)', marginBottom: 20, fontSize: 14 }}>
            从所有已注册的 Connector 拉取全量数据，清除当前图数据并重建。
            此操作会持有写锁，阻塞其他写操作。
          </p>
          <Button
            type="primary"
            size="large"
            icon={<SyncOutlined spin={syncing} />}
            loading={syncing}
            onClick={handleSync}
            style={{ minWidth: 160 }}
          >
            {syncing ? '同步中...' : '开始全量同步'}
          </Button>
        </div>

        {/* 错误提示 */}
        {error && (
          <Alert
            message="同步失败"
            description={error}
            type="error"
            showIcon
            closable
            onClose={() => setError(null)}
          />
        )}

        {/* 联调单次结果 */}
        {result && (
          <Card
            title={
              <Space>
                <CheckCircleOutlined style={{ color: '#10b981' }} />
                <span style={{ color: 'var(--text-primary)' }}>本次同步统计</span>
              </Space>
            }
            style={{
              background: 'var(--bg-elevated)',
              border: '1px solid var(--border-color)',
            }}
            styles={{
              header: {
                borderBottom: '1px solid var(--border-color)',
              },
            }}
          >
            <Row gutter={[24, 24]}>
              <Col span={6}>
                <Statistic
                  title="创建节点"
                  value={result.nodes_created}
                  prefix={<ApartmentOutlined />}
                  valueStyle={{ color: '#3b82f6' }}
                />
              </Col>
              <Col span={6}>
                <Statistic
                  title="创建关系"
                  value={result.relations_created}
                  prefix={<NodeIndexOutlined />}
                  valueStyle={{ color: '#10b981' }}
                />
              </Col>
              <Col span={6}>
                <Statistic
                  title="跳过孤儿边"
                  value={result.orphan_edges_skipped}
                  prefix={<WarningOutlined />}
                  valueStyle={{
                    color: result.orphan_edges_skipped > 0 ? '#f59e0b' : '#10b981',
                  }}
                />
              </Col>
              <Col span={6}>
                <Statistic
                  title="耗时"
                  value={result.duration}
                  prefix={<ClockCircleOutlined />}
                  valueStyle={{ color: 'var(--text-secondary)' }}
                />
              </Col>
            </Row>
          </Card>
        )}

        {/* 同步历史日志 Table */}
        <Card
          title={
            <Space style={{ color: 'var(--text-primary)' }}>
              <HistoryOutlined />
              <span>同步历史日志</span>
            </Space>
          }
          extra={
            <Space>
              <span style={{ fontSize: 13, color: 'var(--text-secondary)' }}>获取数量:</span>
              <Select
                value={logLimit}
                onChange={(val) => {
                  setLogLimit(val);
                  loadLogs(val);
                }}
                style={{ width: 100 }}
                size="small"
                options={[
                  { label: '50 条', value: 50 },
                  { label: '100 条', value: 100 },
                  { label: '200 条', value: 200 },
                  { label: '500 条', value: 500 },
                ]}
              />
              <Button
                size="small"
                icon={<ReloadOutlined />}
                loading={loadingLogs}
                onClick={() => loadLogs(logLimit)}
              >
                刷新
              </Button>
            </Space>
          }
          style={{
            background: 'var(--bg-elevated)',
            border: '1px solid var(--border-color)',
          }}
          styles={{
            header: {
              borderBottom: '1px solid var(--border-color)',
            },
          }}
        >
          <Tabs
            activeKey={activeTab}
            onChange={(key) => setActiveTab(key as 'all' | 'full' | 'incremental')}
            items={[
              {
                key: 'all',
                label: (
                  <Space>
                    <span>全部记录</span>
                    <Badge count={logs.length} overflowCount={999} style={{ backgroundColor: 'var(--text-tertiary)' }} />
                  </Space>
                ),
              },
              {
                key: 'full',
                label: (
                  <Space>
                    <span>全量同步</span>
                    <Badge count={fullLogs.length} overflowCount={999} style={{ backgroundColor: '#3b82f6' }} />
                  </Space>
                ),
              },
              {
                key: 'incremental',
                label: (
                  <Space>
                    <span>增量同步</span>
                    <Badge count={incLogs.length} overflowCount={999} style={{ backgroundColor: '#06b6d4' }} />
                  </Space>
                ),
              },
            ]}
            style={{ marginBottom: 12 }}
          />

          <Table
            dataSource={displayLogs}
            columns={columns}
            rowKey={(record) => record.ID || record.StartedAt}
            loading={loadingLogs}
            pagination={{
              pageSize: 10,
              showSizeChanger: true,
              pageSizeOptions: ['10', '20', '50', '100'],
              showTotal: (total) => `共 ${total} 条记录 (全量 ${fullLogs.length} / 增量 ${incLogs.length})`,
            }}
            locale={{ emptyText: '暂无符合条件的同步历史记录' }}
          />
        </Card>
      </div>
    </div>
  );
}
