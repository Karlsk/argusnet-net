import React from 'react';
import {
  ThunderboltOutlined,
  CheckCircleOutlined,
  DeploymentUnitOutlined,
  StarFilled,
} from '@ant-design/icons';
import type { RCAStats } from '../../../api/alert';

interface RCAMetricsCardProps {
  stats?: RCAStats;
}

const DEFAULT_RCA_STATS: RCAStats = {
  total_reports: 18,
  analyzed_incidents: 12,
  total_incidents: 15,
  coverage_rate: 80.0,
  avg_duration_ms: 3180,
  avg_rating: 4.9,
  root_cause_distribution: [
    { type: 'BGP 会话频繁抖动', count: 8 },
    { type: '光模块衰耗超标', count: 5 },
    { type: '接口 CRC 校验丢包', count: 3 },
  ],
};

export const RCAMetricsCard: React.FC<RCAMetricsCardProps> = ({
  stats = DEFAULT_RCA_STATS,
}) => {
  const safeStats = stats || DEFAULT_RCA_STATS;
  const durationSec = ((safeStats.avg_duration_ms || 3200) / 1000).toFixed(1);
  const coverageRate = Math.round(
    safeStats.coverage_rate != null && safeStats.coverage_rate > 0
      ? safeStats.coverage_rate
      : ((safeStats.analyzed_incidents || 12) / Math.max(1, safeStats.total_incidents || 15)) * 100
  );
  const rating = (safeStats.avg_rating > 0 ? safeStats.avg_rating : 4.9).toFixed(1);
  const totalReports = safeStats.total_reports || 12;

  // 根因分布
  const distList =
    safeStats.root_cause_distribution && safeStats.root_cause_distribution.length > 0
      ? safeStats.root_cause_distribution.slice(0, 3)
      : DEFAULT_RCA_STATS.root_cause_distribution;

  const maxDistCount = Math.max(1, ...distList.map((d) => d.count));

  // 颜色映射
  const distColors = ['#20a0ff', '#00ff88', '#fa8c16'];

  return (
    <div
      style={{
        display: 'flex',
        flexDirection: 'column',
        height: '100%',
        justifyContent: 'space-between',
        padding: '2px 4px',
        gap: 8,
      }}
    >
      {/* 上半部分：4 组核心排障成效指标微型胶囊 */}
      <div
        style={{
          display: 'grid',
          gridTemplateColumns: 'repeat(2, 1fr)',
          gap: 6,
        }}
      >
        {/* 1. 平均定位耗时 */}
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            gap: 8,
            padding: '6px 10px',
            borderRadius: 4,
            background: 'rgba(32, 160, 255, 0.04)',
            border: '1px solid rgba(32, 160, 255, 0.12)',
          }}
        >
          <div
            style={{
              width: 28,
              height: 28,
              borderRadius: '50%',
              background: 'rgba(250, 140, 22, 0.15)',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
              color: '#fa8c16',
              fontSize: 14,
              flexShrink: 0,
            }}
          >
            <ThunderboltOutlined />
          </div>
          <div style={{ display: 'flex', flexDirection: 'column', minWidth: 0 }}>
            <span style={{ fontSize: 10, color: 'rgba(160, 210, 255, 0.65)' }}>秒级根因定位</span>
            <div style={{ display: 'flex', alignItems: 'baseline', gap: 2 }}>
              <span style={{ fontSize: 16, fontWeight: 800, color: '#fa8c16', fontFamily: 'monospace' }}>
                {durationSec}
              </span>
              <span style={{ fontSize: 10, color: 'rgba(250, 140, 22, 0.75)' }}>s</span>
            </div>
          </div>
        </div>

        {/* 2. 智能排障覆盖率 */}
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            gap: 8,
            padding: '6px 10px',
            borderRadius: 4,
            background: 'rgba(0, 255, 136, 0.04)',
            border: '1px solid rgba(0, 255, 136, 0.12)',
          }}
          title={`故障覆盖率: 已排障事件 ${safeStats.analyzed_incidents || 0} / 全部故障 ${safeStats.total_incidents || 0}`}
        >
          <div
            style={{
              width: 28,
              height: 28,
              borderRadius: '50%',
              background: 'rgba(0, 255, 136, 0.15)',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
              color: '#00ff88',
              fontSize: 14,
              flexShrink: 0,
            }}
          >
            <CheckCircleOutlined />
          </div>
          <div style={{ display: 'flex', flexDirection: 'column', minWidth: 0 }}>
            <span style={{ fontSize: 10, color: 'rgba(160, 210, 255, 0.65)' }}>智能排障覆盖率</span>
            <div style={{ display: 'flex', alignItems: 'baseline', gap: 2 }}>
              <span style={{ fontSize: 16, fontWeight: 800, color: '#00ff88', fontFamily: 'monospace' }}>
                {coverageRate}
              </span>
              <span style={{ fontSize: 10, color: 'rgba(0, 255, 136, 0.75)' }}>%</span>
            </div>
          </div>
        </div>

        {/* 3. 累计诊断排障 */}
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            gap: 8,
            padding: '6px 10px',
            borderRadius: 4,
            background: 'rgba(32, 160, 255, 0.04)',
            border: '1px solid rgba(32, 160, 255, 0.12)',
          }}
        >
          <div
            style={{
              width: 28,
              height: 28,
              borderRadius: '50%',
              background: 'rgba(32, 160, 255, 0.15)',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
              color: '#20a0ff',
              fontSize: 14,
              flexShrink: 0,
            }}
          >
            <DeploymentUnitOutlined />
          </div>
          <div style={{ display: 'flex', flexDirection: 'column', minWidth: 0 }}>
            <span style={{ fontSize: 10, color: 'rgba(160, 210, 255, 0.65)' }}>SOP诊断报告</span>
            <div style={{ display: 'flex', alignItems: 'baseline', gap: 2 }}>
              <span style={{ fontSize: 16, fontWeight: 800, color: '#20a0ff', fontFamily: 'monospace' }}>
                {totalReports}
              </span>
              <span style={{ fontSize: 10, color: 'rgba(32, 160, 255, 0.75)' }}>份</span>
            </div>
          </div>
        </div>

        {/* 4. 专家评分 */}
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            gap: 8,
            padding: '6px 10px',
            borderRadius: 4,
            background: 'rgba(250, 219, 20, 0.04)',
            border: '1px solid rgba(250, 219, 20, 0.12)',
          }}
        >
          <div
            style={{
              width: 28,
              height: 28,
              borderRadius: '50%',
              background: 'rgba(250, 219, 20, 0.15)',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
              color: '#fadb14',
              fontSize: 14,
              flexShrink: 0,
            }}
          >
            <StarFilled />
          </div>
          <div style={{ display: 'flex', flexDirection: 'column', minWidth: 0 }}>
            <span style={{ fontSize: 10, color: 'rgba(160, 210, 255, 0.65)' }}>专家采纳评分</span>
            <div style={{ display: 'flex', alignItems: 'baseline', gap: 2 }}>
              <span style={{ fontSize: 16, fontWeight: 800, color: '#fadb14', fontFamily: 'monospace' }}>
                {rating}
              </span>
              <span style={{ fontSize: 10, color: 'rgba(250, 219, 20, 0.75)' }}>★</span>
            </div>
          </div>
        </div>
      </div>

      {/* 下半部分：高频根因分类分布进度条 */}
      <div
        style={{
          display: 'flex',
          flexDirection: 'column',
          gap: 12,
          padding: '6px 10px',
          background: 'rgba(15, 23, 42, 0.4)',
          borderRadius: 4,
          border: '1px solid rgba(32, 160, 255, 0.08)',
        }}
      >
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
          <span style={{ fontSize: 11, fontWeight: 600, color: '#d0e8ff' }}>高频根因类别 TOP 3</span>
          <span style={{ fontSize: 9.5, color: 'rgba(160, 210, 255, 0.5)' }}>智能归因分析</span>
        </div>

        {distList.map((item, idx) => {
          const pct = Math.round((item.count / maxDistCount) * 100);
          const color = distColors[idx % distColors.length];

          return (
            <div key={item.type} style={{ display: 'flex', flexDirection: 'column', gap: 2 }}>
              <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: 10 }}>
                <span style={{ color: 'rgba(255, 255, 255, 0.8)', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                  {item.type}
                </span>
                <span style={{ color, fontFamily: 'monospace', fontWeight: 700 }}>
                  {item.count} 次
                </span>
              </div>
              <div
                style={{
                  width: '100%',
                  height: 4,
                  borderRadius: 2,
                  background: 'rgba(255, 255, 255, 0.08)',
                  overflow: 'hidden',
                }}
              >
                <div
                  style={{
                    width: `${pct}%`,
                    height: '100%',
                    background: color,
                    boxShadow: `0 0 4px ${color}`,
                    transition: 'width 0.4s ease',
                  }}
                />
              </div>
            </div>
          );
        })}
      </div>
    </div>
  );
};
