import React, { useState, useEffect } from 'react';
import { Modal, Spin, Tag, Space, Button, Empty, message, Typography } from 'antd';
import { CopyOutlined, CheckCircleOutlined, DiffOutlined } from '@ant-design/icons';
import { diffDeviceConfigs, type DeviceConfigDiffResult } from '../../api/deviceConfig';

const { Text } = Typography;

interface DeviceConfigDiffModalProps {
  open: boolean;
  onClose: () => void;
  deviceURI?: string;
  deviceName?: string;
  snapshotA?: string;
  snapshotB?: string;
  hashA?: string;
  hashB?: string;
}

export const DeviceConfigDiffModal: React.FC<DeviceConfigDiffModalProps> = ({
  open,
  onClose,
  deviceURI,
  deviceName,
  snapshotA,
  snapshotB,
  hashA,
  hashB,
}) => {
  const [loading, setLoading] = useState(false);
  const [diffResult, setDiffResult] = useState<DeviceConfigDiffResult | null>(null);

  useEffect(() => {
    if (!open) return;

    const loadDiff = async () => {
      setLoading(true);
      try {
        const res = await diffDeviceConfigs({
          device_uri: deviceURI,
          snapshot_a: snapshotA,
          snapshot_b: snapshotB,
          a: hashA,
          b: hashB,
        });
        setDiffResult(res);
      } catch (err: unknown) {
        message.error(`获取配置比对差异失败：${err instanceof Error ? err.message : '未知错误'}`);
        setDiffResult(null);
      } finally {
        setLoading(false);
      }
    };

    loadDiff();
  }, [open, deviceURI, snapshotA, snapshotB, hashA, hashB]);

  const handleCopyDiff = () => {
    if (!diffResult?.diff_text) return;
    navigator.clipboard.writeText(diffResult.diff_text);
    message.success('差异文本已复制到剪贴板');
  };

  // 统计增删行数
  const stats = React.useMemo(() => {
    if (!diffResult?.diff_text) return { added: 0, removed: 0, total: 0 };
    const lines = diffResult.diff_text.split('\n');
    let added = 0;
    let removed = 0;
    for (const l of lines) {
      if (l.startsWith('+') && !l.startsWith('+++')) added++;
      if (l.startsWith('-') && !l.startsWith('---')) removed++;
    }
    return { added, removed, total: lines.length };
  }, [diffResult?.diff_text]);

  return (
    <Modal
      open={open}
      onCancel={onClose}
      footer={[
        <Button key="close" onClick={onClose}>
          关闭
        </Button>,
        <Button
          key="copy"
          type="primary"
          icon={<CopyOutlined />}
          onClick={handleCopyDiff}
          disabled={!diffResult?.diff_text || diffResult.is_equal}
        >
          复制 Diff
        </Button>,
      ]}
      width={900}
      title={
        <Space size="middle">
          <DiffOutlined style={{ color: 'var(--color-primary)' }} />
          <span>
            设备配置变更差异 (Config Diff) —{' '}
            <Text strong style={{ color: 'var(--color-primary)' }}>
              {deviceName || deviceURI || 'Device'}
            </Text>
          </span>
        </Space>
      }
      styles={{
        body: { padding: '12px 0 0 0' },
      }}
    >
      {/* 顶部版本标识栏 */}
      <div
        style={{
          padding: '8px 24px 12px 24px',
          borderBottom: '1px solid var(--border-color)',
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
        }}
      >
        <Space size="middle" wrap>
          <Space size={4}>
            <Text type="secondary" style={{ fontSize: 12 }}>
              基准版本 (A):
            </Text>
            <Tag color="volcano" style={{ fontFamily: 'monospace' }}>
              {snapshotA ? `[快照: ${snapshotA}] ` : ''}
              {diffResult?.hash_a ? diffResult.hash_a.slice(0, 8) : hashA?.slice(0, 8) || 'N/A'}
            </Tag>
          </Space>

          <span style={{ color: 'var(--text-secondary)' }}>vs</span>

          <Space size={4}>
            <Text type="secondary" style={{ fontSize: 12 }}>
              对比版本 (B):
            </Text>
            <Tag color="green" style={{ fontFamily: 'monospace' }}>
              {snapshotB ? `[快照: ${snapshotB}] ` : ''}
              {diffResult?.hash_b ? diffResult.hash_b.slice(0, 8) : hashB?.slice(0, 8) || 'N/A'}
            </Tag>
          </Space>
        </Space>

        <Space size={6}>
          {diffResult?.is_equal ? (
            <Tag icon={<CheckCircleOutlined />} color="success">
              两份配置完全相同 (无变化)
            </Tag>
          ) : (
            <>
              {stats.added > 0 && <Tag color="green">+{stats.added} 行新增</Tag>}
              {stats.removed > 0 && <Tag color="red">-{stats.removed} 行删除</Tag>}
            </>
          )}
        </Space>
      </div>

      {/* Diff 内容区 */}
      <div style={{ height: 480, overflowY: 'auto', background: '#1e1e1e', padding: '12px 0' }}>
        {loading ? (
          <div style={{ textAlign: 'center', padding: '120px 0' }}>
            <Spin tip="正在提取并计算设备运行配置差异..." />
          </div>
        ) : diffResult?.is_equal ? (
          <div style={{ padding: '100px 0', textAlign: 'center' }}>
            <Empty
              image={Empty.PRESENTED_IMAGE_SIMPLE}
              description={<span style={{ color: '#aaa' }}>该设备在两期快照间的配置内容完全一致，未发生变更</span>}
            />
          </div>
        ) : diffResult?.diff_text ? (
          <div
            style={{
              fontFamily: 'Consolas, Monaco, "Courier New", monospace',
              fontSize: 12,
              lineHeight: 1.6,
            }}
          >
            {diffResult.diff_text.split('\n').map((line, idx) => {
              let bg = 'transparent';
              let color = '#d4d4d4';
              let prefix = '';

              if (line.startsWith('+++') || line.startsWith('---')) {
                color = '#9cdcfe';
                bg = 'rgba(156, 220, 254, 0.1)';
              } else if (line.startsWith('@@')) {
                color = '#ce9178';
                bg = 'rgba(206, 145, 120, 0.15)';
              } else if (line.startsWith('+')) {
                color = '#4ade80';
                bg = 'rgba(74, 222, 128, 0.15)';
                prefix = '+';
              } else if (line.startsWith('-')) {
                color = '#f87171';
                bg = 'rgba(248, 113, 113, 0.15)';
                prefix = '-';
              }

              return (
                <div
                  key={idx}
                  style={{
                    display: 'flex',
                    background: bg,
                    padding: '0 12px',
                    borderLeft: prefix ? `3px solid ${color}` : '3px solid transparent',
                  }}
                >
                  <span
                    style={{
                      width: 44,
                      color: '#6e7681',
                      textAlign: 'right',
                      paddingRight: 12,
                      userSelect: 'none',
                      flexShrink: 0,
                    }}
                  >
                    {idx + 1}
                  </span>
                  <span style={{ whiteSpace: 'pre-wrap', color, flex: 1, wordBreak: 'break-all' }}>
                    {line || ' '}
                  </span>
                </div>
              );
            })}
          </div>
        ) : (
          <div style={{ padding: '100px 0', textAlign: 'center' }}>
            <Empty
              image={Empty.PRESENTED_IMAGE_SIMPLE}
              description={<span style={{ color: '#aaa' }}>未能获取到配置差异内容</span>}
            />
          </div>
        )}
      </div>
    </Modal>
  );
};
