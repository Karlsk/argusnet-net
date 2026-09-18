import React, { useState, useEffect } from 'react';
import { Drawer, Tag, Button, Empty, Spin, Badge } from 'antd';
import {
  ThunderboltOutlined,
  ReloadOutlined,
  CloseOutlined,
  AlertOutlined,
  ClockCircleOutlined,
  CompassOutlined,
  FileTextOutlined,
} from '@ant-design/icons';
import { fetchIncidentsPaged, type Incident, type Severity } from '../../../api/alert';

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

export const IncidentDrawer: React.FC<IncidentDrawerProps> = ({
  visible,
  onClose,
  onStartRCA,
  onViewReport,
}) => {
  const [incidents, setIncidents] = useState<Incident[]>([]);
  const [loading, setLoading] = useState(false);
  const [selectedSeverity, setSelectedSeverity] = useState<string>('all');

  const loadIncidents = async () => {
    setLoading(true);
    try {
      const res = await fetchIncidentsPaged({
        page: 1,
        page_size: 50,
        severity: selectedSeverity === 'all' ? undefined : selectedSeverity,
      });
      setIncidents(res.items || []);
    } catch (err) {
      console.error('Failed to load incidents in screen drawer:', err);
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    if (visible) {
      loadIncidents();
    }
  }, [visible, selectedSeverity]);

  return (
    <Drawer
      open={visible}
      onClose={onClose}
      placement="right"
      width={540}
      closable={false}
      styles={{
        wrapper: { zIndex: 1100 },
        header: { display: 'none' },
        body: {
          background: 'rgba(10, 16, 30, 0.95)',
          backdropFilter: 'blur(16px)',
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
          padding: '16px 20px',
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
            网络故障事件中心 (INCIDENTS)
          </span>
          <Badge
            count={incidents.length}
            overflowCount={999}
            style={{
              backgroundColor: 'rgba(0, 240, 255, 0.2)',
              color: '#00f0ff',
              boxShadow: '0 0 8px rgba(0, 240, 255, 0.5)',
              border: '1px solid #00f0ff',
            }}
          />
        </div>

        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <button
            className="screen-btn"
            style={{ padding: '4px 10px', fontSize: 12 }}
            onClick={loadIncidents}
            title="刷新数据"
          >
            <ReloadOutlined spin={loading} style={{ marginRight: 4 }} />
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

      {/* 严重度过滤过滤栏 */}
      <div
        style={{
          padding: '12px 20px',
          borderBottom: '1px solid rgba(255, 255, 255, 0.08)',
          display: 'flex',
          gap: 8,
          flexWrap: 'wrap',
          background: 'rgba(0, 0, 0, 0.2)',
        }}
      >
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
                padding: '3px 12px',
                borderRadius: 4,
                cursor: 'pointer',
                fontSize: 12,
                transition: 'all 0.2s',
                boxShadow: active ? '0 0 8px rgba(0, 240, 255, 0.3)' : 'none',
              }}
            >
              {item.label}
            </button>
          );
        })}
      </div>

      {/* 事件列表 */}
      <div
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
            <Spin tip="正在拉取网络事件..." />
          </div>
        ) : incidents.length === 0 ? (
          <div style={{ textAlign: 'center', padding: '80px 0' }}>
            <Empty
              description={
                <span style={{ color: 'rgba(255, 255, 255, 0.45)' }}>暂无网络故障事件</span>
              }
            />
          </div>
        ) : (
          incidents.map((inc) => {
            const conf = severityConfig[inc.severity] || severityConfig.warning;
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

                {/* 标题行 */}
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
                <div style={{ display: 'flex', alignItems: 'center', gap: 10, fontSize: 12, color: 'rgba(255, 255, 255, 0.6)', flexWrap: 'wrap', marginBottom: 10 }}>
                  <span style={{ display: 'inline-flex', alignItems: 'center', gap: 4 }}>
                    <CompassOutlined style={{ color: '#00f0ff', fontSize: 11 }} />
                    <span style={{ color: '#00f0ff', fontFamily: 'monospace', fontWeight: 500 }}>
                      {inc.primary_uri || '未知'}
                    </span>
                  </span>
                  <span style={{ color: 'rgba(255,255,255,0.35)' }}>|</span>
                  <span>告警 {inc.alerts ? inc.alerts.length : 0}</span>
                  <span>影响 {inc.affected_uris ? inc.affected_uris.length : 0}</span>
                  <span style={{ display: 'inline-flex', alignItems: 'center', gap: 3, color: 'rgba(255,255,255,0.4)' }}>
                    <ClockCircleOutlined style={{ fontSize: 10 }} />
                    {new Date(inc.created_at).toLocaleTimeString()}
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
          })
        )}
      </div>
    </Drawer>
  );
};
