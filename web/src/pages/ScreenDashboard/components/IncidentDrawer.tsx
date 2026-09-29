import React, { useState, useEffect, useRef, useCallback } from 'react';
import { Drawer, Tag, Button, Empty, Spin, Badge, Input, Tooltip } from 'antd';
import {
  ThunderboltOutlined,
  ReloadOutlined,
  CloseOutlined,
  AlertOutlined,
  ClockCircleOutlined,
  CompassOutlined,
  FileTextOutlined,
  SearchOutlined,
  LoadingOutlined,
} from '@ant-design/icons';
import { fetchIncidentsPaged, type Incident, type Severity, type IncidentStatus } from '../../../api/alert';

interface IncidentDrawerProps {
  visible: boolean;
  onClose: () => void;
  onStartRCA: (incident: Incident) => void;
  onViewReport?: (incident: Incident) => void;
}

const severityConfig: Record<Severity, { label: string; color: string; bg: string; border: string }> = {
  critical: { label: '紧急', color: '#ff4d4f', bg: 'rgba(255, 77, 79, 0.15)', border: 'rgba(255, 77, 79, 0.4)' },
  major: { label: '主要', color: '#fa8c16', bg: 'rgba(250, 140, 22, 0.15)', border: 'rgba(250, 140, 22, 0.4)' },
  minor: { label: '次要', color: '#faad14', bg: 'rgba(250, 173, 20, 0.15)', border: 'rgba(250, 173, 20, 0.4)' },
  warning: { label: '告警', color: '#00f0ff', bg: 'rgba(0, 240, 255, 0.15)', border: 'rgba(0, 240, 255, 0.4)' },
  info: { label: '提示', color: '#52c41a', bg: 'rgba(82, 196, 26, 0.15)', border: 'rgba(82, 196, 26, 0.4)' },
};

const statusConfig: Record<IncidentStatus, { label: string; color: string; bg: string; border: string }> = {
  open: { label: '待处理', color: '#ff4d4f', bg: 'rgba(255, 77, 79, 0.12)', border: 'rgba(255, 77, 79, 0.35)' },
  analyzing: { label: '分析中', color: '#fa8c16', bg: 'rgba(250, 140, 22, 0.12)', border: 'rgba(250, 140, 22, 0.35)' },
  mitigating: { label: '抑制中', color: '#faad14', bg: 'rgba(250, 173, 20, 0.12)', border: 'rgba(250, 173, 20, 0.35)' },
  resolved: { label: '已解决', color: '#52c41a', bg: 'rgba(82, 196, 26, 0.12)', border: 'rgba(82, 196, 26, 0.35)' },
};

const PAGE_SIZE = 25;

export const IncidentDrawer: React.FC<IncidentDrawerProps> = ({
  visible,
  onClose,
  onStartRCA,
  onViewReport,
}) => {
  const [incidents, setIncidents] = useState<Incident[]>([]);
  const [total, setTotal] = useState<number>(0);
  const [page, setPage] = useState<number>(1);
  const [loading, setLoading] = useState(false);
  const [loadingMore, setLoadingMore] = useState(false);

  // 筛选状态
  const [selectedSeverity, setSelectedSeverity] = useState<string>('all');
  const [selectedStatus, setSelectedStatus] = useState<string>('all');
  const [keywordInput, setKeywordInput] = useState<string>('');
  const [debouncedKeyword, setDebouncedKeyword] = useState<string>('');
  const [onlyHasRCA, setOnlyHasRCA] = useState<boolean>(false);

  const listContainerRef = useRef<HTMLDivElement>(null);

  // 搜索关键字防抖 (350ms)
  useEffect(() => {
    const timer = setTimeout(() => {
      setDebouncedKeyword(keywordInput.trim());
    }, 350);
    return () => clearTimeout(timer);
  }, [keywordInput]);

  // 加载数据（第 1 页为全量覆盖，第 >1 页为追加模式）
  const fetchIncidentsData = useCallback(async (
    targetPage: number,
    isAppend = false
  ) => {
    if (isAppend) {
      setLoadingMore(true);
    } else {
      setLoading(true);
    }

    try {
      const res = await fetchIncidentsPaged({
        page: targetPage,
        page_size: PAGE_SIZE,
        severity: selectedSeverity === 'all' ? undefined : selectedSeverity,
        status: selectedStatus === 'all' ? undefined : selectedStatus,
        keyword: debouncedKeyword || undefined,
        has_rca: onlyHasRCA ? true : undefined,
      });

      const newItems = res.items || [];
      setTotal(res.total || 0);
      setPage(targetPage);

      if (isAppend) {
        setIncidents((prev) => [...prev, ...newItems]);
      } else {
        setIncidents(newItems);
        // 重置滚动条至顶部
        if (listContainerRef.current) {
          listContainerRef.current.scrollTop = 0;
        }
      }
    } catch (err) {
      console.error('Failed to load incidents in screen drawer:', err);
    } finally {
      setLoading(false);
      setLoadingMore(false);
    }
  }, [selectedSeverity, selectedStatus, debouncedKeyword, onlyHasRCA]);

  // 当筛选条件或可见性变化时，重新请求第 1 页
  useEffect(() => {
    if (visible) {
      fetchIncidentsData(1, false);
    }
  }, [visible, selectedSeverity, selectedStatus, debouncedKeyword, onlyHasRCA, fetchIncidentsData]);

  // 加载更多（下一页）
  const handleLoadMore = () => {
    if (loading || loadingMore || incidents.length >= total) return;
    fetchIncidentsData(page + 1, true);
  };

  // 滚动触底检测自动加载
  const handleScroll = (e: React.UIEvent<HTMLDivElement>) => {
    const target = e.currentTarget;
    if (loading || loadingMore || incidents.length >= total) return;

    const reachBottom = target.scrollTop + target.clientHeight >= target.scrollHeight - 40;
    if (reachBottom) {
      handleLoadMore();
    }
  };

  const hasMore = incidents.length < total;

  return (
    <Drawer
      open={visible}
      onClose={onClose}
      placement="right"
      width={560}
      closable={false}
      styles={{
        wrapper: { zIndex: 1100 },
        header: { display: 'none' },
        body: {
          background: 'rgba(10, 16, 30, 0.96)',
          backdropFilter: 'blur(20px)',
          borderLeft: '1px solid rgba(0, 240, 255, 0.3)',
          padding: 0,
          color: '#e6f7ff',
          display: 'flex',
          flexDirection: 'column',
          height: '100%',
        },
      }}
    >
      {/* 顶部标题栏 */}
      <div
        style={{
          padding: '14px 20px',
          borderBottom: '1px solid rgba(0, 240, 255, 0.2)',
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          background: 'rgba(0, 240, 255, 0.05)',
        }}
      >
        <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
          <AlertOutlined style={{ color: '#00f0ff', fontSize: 20 }} />
          <span
            style={{
              fontSize: 16,
              fontWeight: 700,
              letterSpacing: 1,
              color: '#00f0ff',
              textShadow: '0 0 10px rgba(0, 240, 255, 0.5)',
            }}
          >
            网络故障事件中心
          </span>
          <Tooltip title={`总共 ${total} 条事件，当前已展示 ${incidents.length} 条`}>
            <Badge
              count={total}
              overflowCount={9999}
              style={{
                backgroundColor: 'rgba(0, 240, 255, 0.2)',
                color: '#00f0ff',
                boxShadow: '0 0 8px rgba(0, 240, 255, 0.5)',
                border: '1px solid #00f0ff',
              }}
            />
          </Tooltip>
        </div>

        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <button
            className="screen-btn"
            style={{ padding: '4px 10px', fontSize: 12 }}
            onClick={() => fetchIncidentsData(1, false)}
            disabled={loading || loadingMore}
            title="刷新数据"
          >
            <ReloadOutlined spin={loading && !loadingMore} style={{ marginRight: 4 }} />
            刷新
          </button>
          <button
            className="screen-btn"
            style={{
              padding: '4px 8px',
              fontSize: 14,
              borderColor: 'rgba(255, 77, 79, 0.4)',
              color: '#ff7875',
            }}
            onClick={onClose}
            title="关闭面板"
          >
            <CloseOutlined />
          </button>
        </div>
      </div>

      {/* 搜索与高级过滤栏 */}
      <div
        style={{
          padding: '12px 20px',
          borderBottom: '1px solid rgba(255, 255, 255, 0.08)',
          background: 'rgba(0, 0, 0, 0.35)',
          display: 'flex',
          flexDirection: 'column',
          gap: 10,
        }}
      >
        {/* 关键字搜索输入框 */}
        <Input
          placeholder="搜索事件标题 / 故障设备 / URI / 事件ID..."
          value={keywordInput}
          onChange={(e) => setKeywordInput(e.target.value)}
          allowClear
          prefix={<SearchOutlined style={{ color: 'rgba(0, 240, 255, 0.7)', marginRight: 4 }} />}
          style={{
            background: 'rgba(15, 23, 42, 0.8)',
            borderColor: 'rgba(0, 240, 255, 0.35)',
            color: '#e6f7ff',
            borderRadius: 6,
            height: 34,
            boxShadow: 'inset 0 0 8px rgba(0, 240, 255, 0.1)',
          }}
        />

        {/* 过滤标签区 */}
        <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
          {/* 状态过滤 */}
          <div style={{ display: 'flex', alignItems: 'center', gap: 6, fontSize: 12 }}>
            <span style={{ color: 'rgba(255, 255, 255, 0.45)', flexShrink: 0 }}>状态:</span>
            <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
              {[
                { key: 'all', label: '全部' },
                { key: 'open', label: '待处理' },
                { key: 'analyzing', label: '分析中' },
                { key: 'resolved', label: '已解决' },
              ].map((item) => {
                const active = selectedStatus === item.key;
                return (
                  <button
                    key={item.key}
                    onClick={() => setSelectedStatus(item.key)}
                    style={{
                      background: active ? 'rgba(0, 240, 255, 0.25)' : 'rgba(255, 255, 255, 0.04)',
                      border: active ? '1px solid #00f0ff' : '1px solid rgba(255, 255, 255, 0.12)',
                      color: active ? '#00f0ff' : 'rgba(255, 255, 255, 0.65)',
                      padding: '2px 8px',
                      borderRadius: 4,
                      cursor: 'pointer',
                      fontSize: 11,
                      transition: 'all 0.2s',
                    }}
                  >
                    {item.label}
                  </button>
                );
              })}
            </div>

            {/* 是否已有 RCA 报告开关 */}
            <button
              onClick={() => setOnlyHasRCA(!onlyHasRCA)}
              style={{
                marginLeft: 'auto',
                background: onlyHasRCA ? 'rgba(82, 196, 26, 0.2)' : 'rgba(255, 255, 255, 0.04)',
                border: onlyHasRCA ? '1px solid #52c41a' : '1px solid rgba(255, 255, 255, 0.12)',
                color: onlyHasRCA ? '#52c41a' : 'rgba(255, 255, 255, 0.55)',
                padding: '2px 8px',
                borderRadius: 4,
                cursor: 'pointer',
                fontSize: 11,
                display: 'inline-flex',
                alignItems: 'center',
                gap: 4,
              }}
            >
              <FileTextOutlined style={{ fontSize: 10 }} />
              仅有报告
            </button>
          </div>

          {/* 严重度过滤 */}
          <div style={{ display: 'flex', alignItems: 'center', gap: 6, fontSize: 12 }}>
            <span style={{ color: 'rgba(255, 255, 255, 0.45)', flexShrink: 0 }}>等级:</span>
            <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
              {[
                { key: 'all', label: '全部' },
                { key: 'critical', label: '紧急' },
                { key: 'major', label: '主要' },
                { key: 'minor', label: '次要' },
                { key: 'warning', label: '告警' },
              ].map((item) => {
                const active = selectedSeverity === item.key;
                return (
                  <button
                    key={item.key}
                    onClick={() => setSelectedSeverity(item.key)}
                    style={{
                      background: active ? 'rgba(0, 240, 255, 0.2)' : 'rgba(255, 255, 255, 0.04)',
                      border: active ? '1px solid #00f0ff' : '1px solid rgba(255, 255, 255, 0.12)',
                      color: active ? '#00f0ff' : 'rgba(255, 255, 255, 0.65)',
                      padding: '2px 8px',
                      borderRadius: 4,
                      cursor: 'pointer',
                      fontSize: 11,
                      transition: 'all 0.2s',
                    }}
                  >
                    {item.label}
                  </button>
                );
              })}
            </div>
          </div>
        </div>
      </div>

      {/* 事件列表容器 */}
      <div
        ref={listContainerRef}
        onScroll={handleScroll}
        style={{
          flex: 1,
          overflowY: 'auto',
          padding: '16px 20px',
          display: 'flex',
          flexDirection: 'column',
          gap: 12,
        }}
      >
        {loading && incidents.length === 0 ? (
          <div style={{ textAlign: 'center', padding: '60px 0' }}>
            <Spin tip="正在检索网络事件..." />
          </div>
        ) : incidents.length === 0 ? (
          <div style={{ textAlign: 'center', padding: '80px 0' }}>
            <Empty
              description={
                <span style={{ color: 'rgba(255, 255, 255, 0.45)' }}>
                  未检索到符合条件的网络故障事件
                </span>
              }
            />
          </div>
        ) : (
          <>
            {incidents.map((inc) => {
              const conf = severityConfig[inc.severity] || severityConfig.warning;
              const sConf = statusConfig[inc.status] || statusConfig.open;

              return (
                <div
                  key={inc.id}
                  style={{
                    background: 'rgba(15, 23, 42, 0.75)',
                    border: `1px solid ${conf.border}`,
                    borderRadius: 6,
                    padding: '14px 16px 12px 20px',
                    position: 'relative',
                    overflow: 'hidden',
                    transition: 'all 0.25s',
                    boxShadow: `inset 0 0 15px ${conf.bg}`,
                    flexShrink: 0,
                  }}
                >
                  {/* 严重度标识条 */}
                  <div
                    style={{
                      position: 'absolute',
                      top: 0,
                      left: 0,
                      bottom: 0,
                      width: 4,
                      background: conf.color,
                      boxShadow: `0 0 10px ${conf.color}`,
                    }}
                  />

                  {/* 标题与状态行 */}
                  <div style={{ display: 'flex', alignItems: 'center', gap: 8, marginBottom: 8 }}>
                    <Tag
                      style={{
                        background: conf.bg,
                        color: conf.color,
                        borderColor: conf.border,
                        margin: 0,
                        fontWeight: 600,
                        fontSize: 11,
                        flexShrink: 0,
                      }}
                    >
                      {conf.label}
                    </Tag>

                    {/* 状态 Badge */}
                    <Tag
                      style={{
                        background: sConf.bg,
                        color: sConf.color,
                        borderColor: sConf.border,
                        margin: 0,
                        fontSize: 11,
                        flexShrink: 0,
                      }}
                    >
                      {sConf.label}
                    </Tag>

                    <span
                      style={{
                        fontWeight: 600,
                        fontSize: 14,
                        color: '#ffffff',
                        overflow: 'hidden',
                        textOverflow: 'ellipsis',
                        whiteSpace: 'nowrap',
                        flex: 1,
                        minWidth: 0,
                      }}
                      title={inc.title}
                    >
                      {inc.title}
                    </span>
                  </div>

                  {/* 影响实体与时间 */}
                  <div
                    style={{
                      display: 'flex',
                      alignItems: 'center',
                      gap: 10,
                      fontSize: 12,
                      color: 'rgba(255, 255, 255, 0.6)',
                      flexWrap: 'wrap',
                      marginBottom: 10,
                    }}
                  >
                    <span style={{ display: 'inline-flex', alignItems: 'center', gap: 4 }}>
                      <CompassOutlined style={{ color: '#00f0ff', fontSize: 11 }} />
                      <span style={{ color: '#00f0ff', fontFamily: 'monospace', fontWeight: 500 }}>
                        {inc.primary_uri || '未知'}
                      </span>
                    </span>
                    <span style={{ color: 'rgba(255,255,255,0.35)' }}>|</span>
                    <span>告警 {inc.alerts ? inc.alerts.length : 0}</span>
                    <span>影响 {inc.affected_uris ? inc.affected_uris.length : 0}</span>
                    <span
                      style={{ display: 'inline-flex', alignItems: 'center', gap: 3, color: 'rgba(255,255,255,0.4)' }}
                      title={`最近更新: ${new Date(inc.updated_at || inc.created_at).toLocaleString()}`}
                    >
                      <ClockCircleOutlined style={{ fontSize: 10 }} />
                      {new Date(inc.updated_at || inc.created_at).toLocaleTimeString()}
                    </span>
                  </div>

                  {/* 操作按钮行 */}
                  <div
                    style={{
                      display: 'flex',
                      justifyContent: 'flex-end',
                      alignItems: 'center',
                      gap: 8,
                      borderTop: '1px solid rgba(255, 255, 255, 0.06)',
                      paddingTop: 10,
                    }}
                  >
                    <Button
                      size="small"
                      icon={<FileTextOutlined />}
                      disabled={!inc.has_rca_report}
                      onClick={() => {
                        if (onViewReport) {
                          onViewReport(inc);
                        } else {
                          onStartRCA(inc);
                        }
                      }}
                      style={{
                        background: inc.has_rca_report ? 'rgba(82, 196, 26, 0.15)' : 'rgba(255, 255, 255, 0.04)',
                        border: inc.has_rca_report ? '1px solid rgba(82, 196, 26, 0.5)' : '1px solid rgba(255, 255, 255, 0.12)',
                        color: inc.has_rca_report ? '#52c41a' : 'rgba(255, 255, 255, 0.3)',
                        fontWeight: 600,
                        fontSize: 12,
                        height: 28,
                      }}
                    >
                      查看报告
                    </Button>
                    <Button
                      type="primary"
                      size="small"
                      icon={<ThunderboltOutlined />}
                      onClick={() => onStartRCA(inc)}
                      style={{
                        background: 'linear-gradient(135deg, rgba(0, 240, 255, 0.3) 0%, rgba(0, 114, 255, 0.6) 100%)',
                        border: '1px solid #00f0ff',
                        color: '#ffffff',
                        boxShadow: '0 0 10px rgba(0, 240, 255, 0.3)',
                        fontWeight: 600,
                        fontSize: 12,
                        height: 28,
                      }}
                    >
                      故障分析
                    </Button>
                  </div>
                </div>
              );
            })}

            {/* 列表底部：加载中 / 加载更多 / 全部加载完毕 */}
            <div style={{ textAlign: 'center', padding: '10px 0 16px', color: 'rgba(255, 255, 255, 0.45)', fontSize: 12 }}>
              {loadingMore ? (
                <div style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
                  <Spin indicator={<LoadingOutlined style={{ fontSize: 14, color: '#00f0ff' }} spin />} />
                  <span style={{ color: '#00f0ff' }}>加载更多事件中...</span>
                </div>
              ) : hasMore ? (
                <button
                  className="screen-btn"
                  onClick={handleLoadMore}
                  style={{
                    padding: '4px 14px',
                    fontSize: 12,
                    background: 'rgba(0, 240, 255, 0.1)',
                    borderColor: 'rgba(0, 240, 255, 0.3)',
                  }}
                >
                  点击或继续下滑加载更多 (已展示 {incidents.length}/{total})
                </button>
              ) : (
                <span>已加载全部 {total} 条事件</span>
              )}
            </div>
          </>
        )}
      </div>
    </Drawer>
  );
};

