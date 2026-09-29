import React, { useMemo } from 'react';
import { Button, Tooltip } from 'antd';
import {
  ThunderboltOutlined,
  FileTextOutlined,
  ClockCircleOutlined,
  CompassOutlined,
  CheckCircleOutlined,
} from '@ant-design/icons';
import type { Incident, Severity } from '../../../api/alert';

interface LiveIncidentStreamProps {
  incidents?: Incident[];
  /** 当前后端正在运行 RCA 推演的事件 ID 集合，来自 effectiveRunningIds */
  runningIncidentIds?: Set<string>;
  onStartRCA: (incident: Incident) => void;
  onViewReport?: (incident: Incident) => void;
  onSelectDevice?: (nameOrUri: string) => void;
}

const severityConfig: Record<Severity, { label: string; color: string; bg: string; border: string }> = {
  critical: { label: '紧急', color: '#ff4d4f', bg: 'rgba(255, 77, 79, 0.15)', border: 'rgba(255, 77, 79, 0.35)' },
  major: { label: '主要', color: '#fa8c16', bg: 'rgba(250, 140, 22, 0.15)', border: 'rgba(250, 140, 22, 0.35)' },
  minor: { label: '次要', color: '#faad14', bg: 'rgba(250, 173, 20, 0.15)', border: 'rgba(250, 173, 20, 0.35)' },
  warning: { label: '告警', color: '#00f0ff', bg: 'rgba(0, 240, 255, 0.15)', border: 'rgba(0, 240, 255, 0.35)' },
  info: { label: '提示', color: '#52c41a', bg: 'rgba(82, 196, 26, 0.15)', border: 'rgba(82, 196, 26, 0.35)' },
};

// 辅助函数：从 URI 中提取易读的设备/实体名称
function extractEntityName(uri: string): string {
  if (!uri) return '未知实体';
  const parts = uri.split('/');
  return parts[parts.length - 1] || uri;
}

// 辅助函数：格式化发生时间为 HH:mm:ss 或 MM-DD HH:mm
function formatIncidentTime(timeStr?: string): string {
  if (!timeStr) return '--:--';
  try {
    const d = new Date(timeStr);
    if (isNaN(d.getTime())) return timeStr;
    const now = new Date();
    const isToday = d.toDateString() === now.toDateString();
    const hh = String(d.getHours()).padStart(2, '0');
    const mm = String(d.getMinutes()).padStart(2, '0');
    const ss = String(d.getSeconds()).padStart(2, '0');
    if (isToday) {
      return `${hh}:${mm}:${ss}`;
    }
    const mon = String(d.getMonth() + 1).padStart(2, '0');
    const day = String(d.getDate()).padStart(2, '0');
    return `${mon}-${day} ${hh}:${mm}`;
  } catch {
    return timeStr;
  }
}

export const LiveIncidentStream: React.FC<LiveIncidentStreamProps> = ({
  incidents = [],
  runningIncidentIds,
  onStartRCA,
  onViewReport,
  onSelectDevice,
}) => {
  // 按最近更新/发生时间倒序排列，优先展示最新活跃告警事件
  const sortedIncidents = useMemo(() => {
    return [...incidents].sort((a, b) => {
      const ta = new Date(a.updated_at || a.created_at || a.window_start || 0).getTime();
      const tb = new Date(b.updated_at || b.created_at || b.window_start || 0).getTime();
      return tb - ta;
    });
  }, [incidents]);

  if (sortedIncidents.length === 0) {
    return (
      <div
        style={{
          display: 'flex',
          flexDirection: 'column',
          alignItems: 'center',
          justifyContent: 'center',
          height: '100%',
          color: 'rgba(255, 255, 255, 0.45)',
          gap: 8,
        }}
      >
        <CheckCircleOutlined style={{ fontSize: 28, color: '#00ff88' }} />
        <span style={{ fontSize: 12 }}>全网事件监控中，近24小时内暂无未排障故障</span>
      </div>
    );
  }

  return (
    <div
      style={{
        display: 'flex',
        flexDirection: 'column',
        gap: 6,
        height: '100%',
        overflowY: 'auto',
        paddingRight: 4,
      }}
    >
      {sortedIncidents.map((inc) => {
        const sev = severityConfig[inc.severity] || severityConfig.warning;
        const entityName = extractEntityName(inc.primary_uri);
        const hasReport = Boolean(inc.has_rca_report || (inc.rca_report_count && inc.rca_report_count > 0));
        const isDiagnosing = Boolean(runningIncidentIds?.has(inc.id));
        const timeText = formatIncidentTime(inc.updated_at || inc.created_at || inc.window_start);

        return (
          <div
            key={inc.id}
            style={{
              display: 'flex',
              flexDirection: 'column',
              gap: 4,
              padding: '7px 9px',
              borderRadius: 4,
              background: isDiagnosing ? 'rgba(114, 46, 209, 0.08)' : 'rgba(32, 160, 255, 0.04)',
              border: isDiagnosing ? '1px solid rgba(179, 127, 235, 0.35)' : '1px solid rgba(32, 160, 255, 0.1)',
              transition: 'all 0.2s cubic-bezier(0.4, 0, 0.2, 1)',
            }}
            onMouseEnter={(e) => {
              e.currentTarget.style.background = 'rgba(32, 160, 255, 0.08)';
              e.currentTarget.style.borderColor = 'rgba(32, 160, 255, 0.25)';
            }}
            onMouseLeave={(e) => {
              e.currentTarget.style.background = 'rgba(32, 160, 255, 0.04)';
              e.currentTarget.style.borderColor = 'rgba(32, 160, 255, 0.1)';
            }}
          >
            {/* 上行：严重等级 + 标题 + 发生时间 */}
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 6 }}>
              <div style={{ display: 'flex', alignItems: 'center', gap: 6, minWidth: 0 }}>
                {/* 严重等级徽标 */}
                <span
                  style={{
                    fontSize: 9,
                    fontWeight: 700,
                    padding: '1px 5px',
                    borderRadius: 2,
                    color: sev.color,
                    background: sev.bg,
                    border: `1px solid ${sev.border}`,
                    flexShrink: 0,
                  }}
                >
                  {sev.label}
                </span>

                {/* 标题 */}
                <Tooltip title={inc.title} placement="topLeft">
                  <span
                    style={{
                      fontSize: 12,
                      fontWeight: 600,
                      color: '#e6f4ff',
                      overflow: 'hidden',
                      textOverflow: 'ellipsis',
                      whiteSpace: 'nowrap',
                    }}
                  >
                    {inc.title}
                  </span>
                </Tooltip>
              </div>

              {/* 时间 */}
              <div
                style={{
                  display: 'flex',
                  alignItems: 'center',
                  gap: 3,
                  fontSize: 10,
                  color: 'rgba(160, 210, 255, 0.5)',
                  fontFamily: 'monospace',
                  flexShrink: 0,
                }}
              >
                <ClockCircleOutlined style={{ fontSize: 10 }} />
                <span>{timeText}</span>
              </div>
            </div>

            {/* 下行：根因实体链接 + RCA 操作按钮 */}
            <div
              style={{
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'space-between',
                paddingTop: 2,
              }}
            >
              {/* 关联根因核心实体 */}
              <div
                onClick={() => onSelectDevice?.(entityName)}
                style={{
                  display: 'inline-flex',
                  alignItems: 'center',
                  gap: 4,
                  fontSize: 11,
                  color: 'rgba(32, 160, 255, 0.85)',
                  cursor: onSelectDevice ? 'pointer' : 'default',
                  padding: '1px 4px',
                  borderRadius: 2,
                  background: 'rgba(32, 160, 255, 0.08)',
                  maxWidth: 190,
                  overflow: 'hidden',
                  textOverflow: 'ellipsis',
                  whiteSpace: 'nowrap',
                }}
                title={`点击在沙盘中聚焦实体: ${inc.primary_uri}`}
              >
                <CompassOutlined style={{ fontSize: 10, color: '#20a0ff' }} />
                <span style={{ fontFamily: 'monospace' }}>{entityName}</span>
              </div>

              {/* 操作状态与按钮：运行中 > 有报告 > 可发起 */}
              <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                {isDiagnosing ? (
                  <Button
                    size="small"
                    type="primary"
                    icon={<ThunderboltOutlined spin style={{ color: '#00f0ff' }} />}
                    onClick={() => onStartRCA(inc)}
                    style={{
                      fontSize: 11,
                      height: 22,
                      padding: '0 8px',
                      background: 'linear-gradient(135deg, #722ed1 0%, #13c2c2 100%)',
                      borderColor: '#b37feb',
                      borderRadius: 3,
                      display: 'inline-flex',
                      alignItems: 'center',
                      boxShadow: '0 0 10px rgba(179, 127, 235, 0.65)',
                      color: '#ffffff',
                      fontWeight: 600,
                    }}
                    title="正在实时排障推演中，点击查看详情"
                  >
                    诊断推演中...
                  </Button>
                ) : hasReport ? (
                  <Button
                    size="small"
                    type="link"
                    icon={<FileTextOutlined style={{ fontSize: 11 }} />}
                    onClick={() => onViewReport ? onViewReport(inc) : onStartRCA(inc)}
                    style={{
                      fontSize: 11,
                      height: 22,
                      padding: '0 6px',
                      color: '#00ff88',
                      background: 'rgba(0, 255, 136, 0.08)',
                      border: '1px solid rgba(0, 255, 136, 0.25)',
                      borderRadius: 3,
                      display: 'inline-flex',
                      alignItems: 'center',
                    }}
                  >
                    诊断报告
                  </Button>
                ) : (
                  <Button
                    size="small"
                    type="primary"
                    icon={<ThunderboltOutlined style={{ fontSize: 11 }} />}
                    onClick={() => onStartRCA(inc)}
                    style={{
                      fontSize: 11,
                      height: 22,
                      padding: '0 8px',
                      background: 'linear-gradient(135deg, #fa8c16 0%, #d46b08 100%)',
                      borderColor: '#fa8c16',
                      borderRadius: 3,
                      display: 'inline-flex',
                      alignItems: 'center',
                      boxShadow: '0 2px 6px rgba(250, 140, 22, 0.25)',
                    }}
                  >
                    智能排障
                  </Button>
                )}
              </div>
            </div>
          </div>
        );
      })}
    </div>
  );
};
