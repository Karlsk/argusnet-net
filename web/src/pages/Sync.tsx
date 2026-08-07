import { useState } from 'react';
import { Button, Card, Row, Col, Statistic, Space, message, Alert } from 'antd';
import {
  SyncOutlined,
  CheckCircleOutlined,
  WarningOutlined,
  ClockCircleOutlined,
  NodeIndexOutlined,
  ApartmentOutlined,
} from '@ant-design/icons';
import { triggerFullSync } from '../api/sync';
import type { SyncResultData } from '../api/types';

export default function Sync() {
  const [syncing, setSyncing] = useState(false);
  const [result, setResult] = useState<SyncResultData | null>(null);
  const [error, setError] = useState<string | null>(null);

  const handleSync = async () => {
    setSyncing(true);
    setError(null);
    setResult(null);
    try {
      const data = await triggerFullSync();
      setResult(data);
      message.success('全量同步完成');
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : '未知错误';
      setError(msg);
      message.error(`同步失败：${msg}`);
    } finally {
      setSyncing(false);
    }
  };

  return (
    <div className="page-content">
      <div className="page-header">
        <h1 className="page-title">同步控制</h1>
      </div>

      <Space direction="vertical" size="large" style={{ width: '100%' }}>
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

        {/* 同步结果 */}
        {result && (
          <Card
            title={
              <Space>
                <CheckCircleOutlined style={{ color: '#10b981' }} />
                <span style={{ color: 'var(--text-primary)' }}>同步结果</span>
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
      </Space>
    </div>
  );
}
