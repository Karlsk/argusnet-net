import React, { useState, useMemo, useRef } from 'react';
import { Typography, Spin } from 'antd';
import type { MetricDataPoint } from '../../api/metrics';

const { Text } = Typography;

interface MiniTrendChartProps {
  data: MetricDataPoint[];
  title?: string;
  unit?: string;
  color?: 'cyan' | 'blue' | 'volcano' | 'green' | 'purple';
  height?: number;
  loading?: boolean;
  latest?: number;
  peak?: number;
  average?: number;
  source?: 'influxdb' | 'mock';
}

const colorMap = {
  cyan: {
    stroke: '#06b6d4',
    fillStart: 'rgba(6, 182, 212, 0.35)',
    fillEnd: 'rgba(6, 182, 212, 0.02)',
    point: '#22d3ee',
  },
  blue: {
    stroke: '#3b82f6',
    fillStart: 'rgba(59, 130, 246, 0.35)',
    fillEnd: 'rgba(59, 130, 246, 0.02)',
    point: '#60a5fa',
  },
  volcano: {
    stroke: '#f97316',
    fillStart: 'rgba(249, 115, 22, 0.35)',
    fillEnd: 'rgba(249, 115, 22, 0.02)',
    point: '#fb923c',
  },
  green: {
    stroke: '#10b981',
    fillStart: 'rgba(16, 185, 129, 0.35)',
    fillEnd: 'rgba(16, 185, 129, 0.02)',
    point: '#34d399',
  },
  purple: {
    stroke: '#a855f7',
    fillStart: 'rgba(168, 85, 247, 0.35)',
    fillEnd: 'rgba(168, 85, 247, 0.02)',
    point: '#c084fc',
  },
};

export const MiniTrendChart: React.FC<MiniTrendChartProps> = ({
  data = [],
  title,
  unit = '%',
  color = 'cyan',
  height = 110,
  loading = false,
  latest,
  peak,
  average,
  source,
}) => {
  const containerRef = useRef<HTMLDivElement>(null);
  const [hoverIndex, setHoverIndex] = useState<number | null>(null);

  const theme = colorMap[color] || colorMap.cyan;
  const gradientId = useMemo(() => `trend-grad-${Math.random().toString(36).substring(2, 9)}`, []);

  // 计算几何坐标
  const viewBoxWidth = 400;
  const paddingX = 10;
  const paddingTop = 12;
  const paddingBottom = 16;
  const chartHeight = height - paddingTop - paddingBottom;

  const { pointsCoords, pathD, areaD } = useMemo(() => {
    if (!data || data.length === 0) {
      return { pointsCoords: [], pathD: '', areaD: '' };
    }

    const values = data.map((d) => d.value);
    let min = Math.min(...values);
    let max = Math.max(...values);
    if (min === max) {
      min = Math.max(0, min - 5);
      max = max + 5;
    }
    // 留出 10% 顶部间距
    const range = (max - min) * 1.15 || 1;

    const coords = data.map((d, i) => {
      const x = paddingX + (i / Math.max(1, data.length - 1)) * (viewBoxWidth - paddingX * 2);
      const y = paddingTop + chartHeight - ((d.value - min) / range) * chartHeight;
      return { x, y, value: d.value, time: d.time };
    });

    // 生成平滑贝塞尔曲线
    let pD = `M ${coords[0].x.toFixed(1)} ${coords[0].y.toFixed(1)}`;
    for (let i = 0; i < coords.length - 1; i++) {
      const curr = coords[i];
      const next = coords[i + 1];
      const cpX1 = curr.x + (next.x - curr.x) / 2;
      const cpY1 = curr.y;
      const cpX2 = curr.x + (next.x - curr.x) / 2;
      const cpY2 = next.y;
      pD += ` C ${cpX1.toFixed(1)} ${cpY1.toFixed(1)}, ${cpX2.toFixed(1)} ${cpY2.toFixed(1)}, ${next.x.toFixed(1)} ${next.y.toFixed(1)}`;
    }

    const lastX = coords[coords.length - 1].x;
    const firstX = coords[0].x;
    const baselineY = paddingTop + chartHeight;
    const aD = `${pD} L ${lastX.toFixed(1)} ${baselineY} L ${firstX.toFixed(1)} ${baselineY} Z`;

    return { pointsCoords: coords, pathD: pD, areaD: aD };
  }, [data, chartHeight]);

  const handleMouseMove = (e: React.MouseEvent<SVGSVGElement>) => {
    if (pointsCoords.length === 0) return;
    const rect = e.currentTarget.getBoundingClientRect();
    const ratio = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width));
    const index = Math.round(ratio * (pointsCoords.length - 1));
    setHoverIndex(index);
  };

  const handleMouseLeave = () => {
    setHoverIndex(null);
  };

  const hoveredPoint = hoverIndex !== null && pointsCoords[hoverIndex] ? pointsCoords[hoverIndex] : null;

  return (
    <div
      ref={containerRef}
      style={{
        background: 'rgba(255, 255, 255, 0.02)',
        border: '1px solid var(--border-color)',
        borderRadius: 8,
        padding: '10px 12px',
        position: 'relative',
        display: 'flex',
        flexDirection: 'column',
        justifyContent: 'space-between',
      }}
    >
      {/* 头部标题与关键指标统计 */}
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 6 }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
          {title && <Text strong style={{ fontSize: 12 }}>{title}</Text>}
          {source && (
            <span
              style={{
                fontSize: 9,
                padding: '1px 5px',
                borderRadius: 4,
                background: data.length > 0
                  ? (source === 'influxdb' ? 'rgba(16, 185, 129, 0.15)' : 'rgba(148, 163, 184, 0.15)')
                  : 'rgba(255, 255, 255, 0.05)',
                color: data.length > 0
                  ? (source === 'influxdb' ? '#10b981' : 'var(--text-secondary)')
                  : 'var(--text-tertiary)',
                fontWeight: 600,
                letterSpacing: 0.2,
              }}
            >
              {data.length > 0
                ? (source === 'influxdb' ? '● InfluxDB 实时' : '○ 拟真遥测')
                : '○ 无采样数据'}
            </span>
          )}
        </div>

        {data.length > 0 && (
          <div style={{ display: 'flex', alignItems: 'center', gap: 10, fontSize: 11 }}>
            {latest !== undefined && (
              <span>
                <span style={{ color: 'var(--text-secondary)' }}>实时: </span>
                <Text strong style={{ color: theme.point }}>{latest} {unit}</Text>
              </span>
            )}
            {peak !== undefined && (
              <span>
                <span style={{ color: 'var(--text-secondary)' }}>峰值: </span>
                <span style={{ color: unit === '%' && peak >= 85 ? '#f43f5e' : 'var(--text-primary)' }}>
                  {peak} {unit}
                </span>
              </span>
            )}
            {average !== undefined && (
              <span>
                <span style={{ color: 'var(--text-secondary)' }}>均值: </span>
                <span style={{ color: 'var(--text-secondary)' }}>{average} {unit}</span>
              </span>
            )}
          </div>
        )}
      </div>

      {/* SVG 迷你折线图画布 */}
      <div style={{ position: 'relative', height, width: '100%' }}>
        {loading ? (
          <div style={{ display: 'flex', height: '100%', alignItems: 'center', justifyContent: 'center' }}>
            <Spin size="small" />
          </div>
        ) : pointsCoords.length > 0 ? (
          <>
            <svg
              viewBox={`0 0 ${viewBoxWidth} ${height}`}
              style={{ width: '100%', height: '100%', overflow: 'visible', cursor: 'crosshair' }}
              preserveAspectRatio="none"
              onMouseMove={handleMouseMove}
              onMouseLeave={handleMouseLeave}
            >
              <defs>
                <linearGradient id={gradientId} x1="0" y1="0" x2="0" y2="1">
                  <stop offset="0%" stopColor={theme.fillStart} />
                  <stop offset="100%" stopColor={theme.fillEnd} />
                </linearGradient>
              </defs>

              {/* 面积填充 */}
              <path d={areaD} fill={`url(#${gradientId})`} />

              {/* 折线轮廓 */}
              <path
                d={pathD}
                fill="none"
                stroke={theme.stroke}
                strokeWidth="2"
                strokeLinecap="round"
                strokeLinejoin="round"
              />

              {/* Hover 交互态垂直虚线与当前点 */}
              {hoveredPoint && (
                <>
                  <line
                    x1={hoveredPoint.x}
                    y1={paddingTop}
                    x2={hoveredPoint.x}
                    y2={paddingTop + chartHeight}
                    stroke="var(--border-color)"
                    strokeWidth="1"
                    strokeDasharray="2,2"
                  />
                  <circle
                    cx={hoveredPoint.x}
                    cy={hoveredPoint.y}
                    r="4"
                    fill={theme.stroke}
                    stroke="#ffffff"
                    strokeWidth="1.5"
                    style={{ filter: 'drop-shadow(0 0 4px rgba(0,0,0,0.5))' }}
                  />
                </>
              )}
            </svg>

            {/* 浮动 Tooltip */}
            {hoveredPoint && (
              <div
                style={{
                  position: 'absolute',
                  left: `${(hoveredPoint.x / viewBoxWidth) * 100}%`,
                  top: Math.max(0, hoveredPoint.y - 32),
                  transform: 'translateX(-50%)',
                  background: 'var(--bg-elevated)',
                  border: '1px solid var(--border-color)',
                  boxShadow: '0 4px 12px rgba(0,0,0,0.2)',
                  borderRadius: 4,
                  padding: '2px 6px',
                  fontSize: 10,
                  pointerEvents: 'none',
                  whiteSpace: 'nowrap',
                  zIndex: 10,
                  display: 'flex',
                  alignItems: 'center',
                  gap: 6,
                }}
              >
                <span style={{ color: 'var(--text-secondary)' }}>
                  {hoveredPoint.time?.split('T')[1]?.substring(0, 5) || ''}
                </span>
                <span style={{ fontWeight: 700, color: theme.point }}>
                  {hoveredPoint.value} {unit}
                </span>
              </div>
            )}
          </>
        ) : (
          <div style={{ display: 'flex', height: '100%', alignItems: 'center', justifyContent: 'center' }}>
            <Text type="secondary" style={{ fontSize: 11 }}>暂无时序指标采样</Text>
          </div>
        )}
      </div>
    </div>
  );
};

export default MiniTrendChart;
