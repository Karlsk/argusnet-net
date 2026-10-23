import React, { useState, useEffect, useMemo } from 'react';
import {
  Select,
  Spin,
  Space,
  Tag,
  Button,
  Input,
  Empty,
  message,
  Typography,
  Tooltip,
} from 'antd';
import {
  CopyOutlined,
  SearchOutlined,
  ReloadOutlined,
  HistoryOutlined,
} from '@ant-design/icons';
import {
  fetchDeviceConfigHistory,
  fetchDeviceConfigBlob,
  type DeviceConfigHistory,
  type DeviceConfigBlob,
} from '../../api/deviceConfig';
import dayjs from 'dayjs';

const { Text } = Typography;

interface DeviceConfigViewerProps {
  deviceURI: string;
  deviceName?: string;
}

export const DeviceConfigViewer: React.FC<DeviceConfigViewerProps> = ({
  deviceURI,
  deviceName,
}) => {
  const [loadingHistory, setLoadingHistory] = useState(false);
  const [loadingBlob, setLoadingBlob] = useState(false);
  const [history, setHistory] = useState<DeviceConfigHistory[]>([]);
  const [selectedHash, setSelectedHash] = useState<string>('');
  const [currentBlob, setCurrentBlob] = useState<DeviceConfigBlob | null>(null);
  const [searchKeyword, setSearchKeyword] = useState<string>('');

  const loadHistory = async () => {
    if (!deviceURI) return;
    setLoadingHistory(true);
    try {
      const res = await fetchDeviceConfigHistory(deviceURI, 50);
      const list = res.history || [];
      setHistory(list);
      if (list.length > 0) {
        setSelectedHash(list[0].config_hash);
        loadBlob(list[0].config_hash);
      } else {
        setSelectedHash('');
        setCurrentBlob(null);
      }
    } catch (err: unknown) {
      message.error(`加载配置历史失败：${err instanceof Error ? err.message : '未知错误'}`);
    } finally {
      setLoadingHistory(false);
    }
  };

  const loadBlob = async (hash: string) => {
    if (!hash) return;
    setLoadingBlob(true);
    try {
      const blob = await fetchDeviceConfigBlob(hash);
      setCurrentBlob(blob);
    } catch (err: unknown) {
      message.error(`加载配置内容失败：${err instanceof Error ? err.message : '未知错误'}`);
    } finally {
      setLoadingBlob(false);
    }
  };

  useEffect(() => {
    loadHistory();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [deviceURI]);

  const handleVersionChange = (hash: string) => {
    setSelectedHash(hash);
    loadBlob(hash);
  };

  const handleCopy = () => {
    if (!currentBlob?.content) return;
    navigator.clipboard.writeText(currentBlob.content);
    message.success('配置已复制到剪贴板');
  };

  // 过滤并添加行号
  const displayedLines = useMemo(() => {
    if (!currentBlob?.content) return [];
    const rawLines = currentBlob.content.split('\n');
    const kw = searchKeyword.trim().toLowerCase();

    return rawLines.map((line, idx) => {
      const lineNum = idx + 1;
      const isMatch = kw ? line.toLowerCase().includes(kw) : false;
      return {
        lineNum,
        text: line,
        isMatch,
      };
    });
  }, [currentBlob?.content, searchKeyword]);

  const matchCount = useMemo(() => {
    if (!searchKeyword.trim()) return 0;
    return displayedLines.filter((l) => l.isMatch).length;
  }, [displayedLines, searchKeyword]);

  if (loadingHistory) {
    return (
      <div style={{ textAlign: 'center', padding: '60px 0' }}>
        <Spin tip="正在读取设备运行配置版本库..." />
      </div>
    );
  }

  if (history.length === 0) {
    return (
      <div style={{ padding: 24, textAlign: 'center' }}>
        <Empty
          image={Empty.PRESENTED_IMAGE_SIMPLE}
          description="该设备暂无已备份的运行配置 (Running-Config)"
        />
        <Text type="secondary" style={{ fontSize: 12, display: 'block', marginTop: 8 }}>
          请在系统设置中开启「同步设备全量配置」并在拓扑同步时自动采集
        </Text>
        <Button
          icon={<ReloadOutlined />}
          size="small"
          onClick={loadHistory}
          style={{ marginTop: 16 }}
        >
          重新检查
        </Button>
      </div>
    );
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', height: '100%' }}>
      {/* 顶部控制栏 */}
      <div
        style={{
          padding: '12px 16px',
          borderBottom: '1px solid var(--border-color)',
          background: 'var(--bg-card)',
          display: 'flex',
          flexDirection: 'column',
          gap: 10,
        }}
      >
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'space-between',
            gap: 10,
            flexWrap: 'wrap',
          }}
        >
          {/* 左侧：图标 + 设备名 (弹性截断) + 版本选择器 */}
          <div
            style={{
              display: 'flex',
              alignItems: 'center',
              gap: 8,
              flex: 1,
              minWidth: 260,
              overflow: 'hidden',
            }}
          >
            <HistoryOutlined style={{ color: 'var(--color-primary)', flexShrink: 0 }} />
            {deviceName && (
              <Tooltip title={deviceName}>
                <Tag
                  color="blue"
                  style={{
                    fontWeight: 600,
                    maxWidth: 160,
                    overflow: 'hidden',
                    textOverflow: 'ellipsis',
                    whiteSpace: 'nowrap',
                    margin: 0,
                    verticalAlign: 'bottom',
                  }}
                >
                  {deviceName}
                </Tag>
              </Tooltip>
            )}
            <Text
              strong
              style={{
                fontSize: 13,
                color: 'var(--text-primary)',
                flexShrink: 0,
                whiteSpace: 'nowrap',
              }}
            >
              版本:
            </Text>
            <Select
              value={selectedHash}
              onChange={handleVersionChange}
              style={{ minWidth: 160, flex: 1, maxWidth: 260 }}
              size="small"
              options={history.map((h, idx) => ({
                label: `${h.snapshot_name ? `[${h.snapshot_name}] ` : ''}${dayjs(h.collected_at).format('YYYY-MM-DD HH:mm:ss')}${idx === 0 ? ' (最新)' : ''}`,
                value: h.config_hash,
              }))}
            />
          </div>

          {/* 右侧：复制与刷新操作按钮（固定不被挤压） */}
          <Space size="small" style={{ flexShrink: 0 }}>
            <Button
              size="small"
              icon={<CopyOutlined />}
              onClick={handleCopy}
              disabled={!currentBlob?.content}
            >
              复制
            </Button>
            <Button size="small" icon={<ReloadOutlined />} onClick={loadHistory} />
          </Space>
        </div>

        {/* 检索框与元数据标签 */}
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
          <Input
            size="small"
            placeholder="搜索配置指令 (如 interface, bgp, acl...)"
            prefix={<SearchOutlined style={{ color: 'var(--text-secondary)' }} />}
            value={searchKeyword}
            onChange={(e) => setSearchKeyword(e.target.value)}
            allowClear
            style={{ maxWidth: 280 }}
            suffix={
              searchKeyword.trim() ? (
                <Tag color={matchCount > 0 ? 'blue' : 'default'} style={{ margin: 0 }}>
                  {matchCount} 匹配
                </Tag>
              ) : null
            }
          />

          <Space size={4} wrap>
            {currentBlob && (
              <>
                <Tag color="cyan" style={{ fontFamily: 'monospace', fontSize: 11 }}>
                  {currentBlob.line_count} 行
                </Tag>
                <Tag color="geekblue" style={{ fontFamily: 'monospace', fontSize: 11 }}>
                  {(currentBlob.content_size / 1024).toFixed(1)} KB
                </Tag>
                <Tag
                  color="purple"
                  style={{ fontFamily: 'monospace', fontSize: 11 }}
                  title={currentBlob.config_hash}
                >
                  SHA: {currentBlob.config_hash.slice(0, 8)}
                </Tag>
              </>
            )}
          </Space>
        </div>
      </div>

      {/* 文本内容代码区 */}
      <div style={{ flex: 1, position: 'relative', overflow: 'hidden', minHeight: 350 }}>
        {loadingBlob ? (
          <div style={{ textAlign: 'center', padding: '60px 0' }}>
            <Spin tip="加载配置内容中..." />
          </div>
        ) : (
          <div
            style={{
              height: '100%',
              overflowY: 'auto',
              overflowX: 'auto',
              background: '#1e1e1e',
              color: '#d4d4d4',
              fontFamily: 'Consolas, Monaco, "Courier New", monospace',
              fontSize: 12,
              lineHeight: '1.6',
              padding: '8px 0',
            }}
          >
            {displayedLines.map(({ lineNum, text, isMatch }) => (
              <div
                key={lineNum}
                style={{
                  display: 'flex',
                  background: isMatch ? 'rgba(234, 179, 8, 0.25)' : 'transparent',
                  borderLeft: isMatch ? '3px solid #eab308' : '3px solid transparent',
                  padding: '0 8px',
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
                  {lineNum}
                </span>
                <span style={{ whiteSpace: 'pre', flex: 1, color: isMatch ? '#fff' : '#d4d4d4' }}>
                  {text || ' '}
                </span>
              </div>
            ))}
          </div>
        )}
      </div>
    </div>
  );
};
