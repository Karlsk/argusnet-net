import React from 'react';

export interface GaugeMetric {
  name: string;
  value: number; // 0 ~ 100
  color: string;
  unit: string;
}

const DEFAULT_METRICS: GaugeMetric[] = [
  { name: '骨干带宽利用率', value: 68, color: '#20a0ff', unit: '%' },
  { name: '端口连接饱和度', value: 84, color: '#fa8c16', unit: '%' },
  { name: '核心 CPU 负载', value: 46, color: '#00ff88', unit: '%' },
  { name: '内存占用率', value: 62, color: '#a855f7', unit: '%' },
];

export const BandwidthUsageChart: React.FC<{ metrics?: GaugeMetric[] }> = ({
  metrics = DEFAULT_METRICS,
}) => {
  const size = 68;
  const strokeWidth = 6;
  const radius = (size - strokeWidth) / 2;
  const circumference = 2 * Math.PI * radius;

  return (
    <div
      style={{
        display: 'grid',
        gridTemplateColumns: 'repeat(2, 1fr)',
        gridTemplateRows: 'repeat(2, 1fr)',
        gap: '8px 12px',
        height: '100%',
        alignItems: 'center',
        padding: '0 4px',
      }}
    >
      {metrics.map((m) => {
        const strokeDashoffset = circumference - (m.value / 100) * circumference;
        return (
          <div
            key={m.name}
            style={{
              display: 'flex',
              alignItems: 'center',
              gap: 10,
              padding: '6px 8px',
              borderRadius: 4,
              background: 'rgba(32, 160, 255, 0.03)',
              border: '1px solid rgba(32, 160, 255, 0.08)',
            }}
          >
            {/* 环形进度圈 */}
            <div style={{ position: 'relative', width: size, height: size, flexShrink: 0 }}>
              <svg width={size} height={size} viewBox={`0 0 ${size} ${size}`}>
                {/* 轨道背景 */}
                <circle
                  cx={size / 2}
                  cy={size / 2}
                  r={radius}
                  fill="none"
                  stroke="rgba(32, 160, 255, 0.1)"
                  strokeWidth={strokeWidth}
                />
                {/* 进度弧 */}
                <circle
                  cx={size / 2}
                  cy={size / 2}
                  r={radius}
                  fill="none"
                  stroke={m.color}
                  strokeWidth={strokeWidth}
                  strokeDasharray={circumference}
                  strokeDashoffset={strokeDashoffset}
                  strokeLinecap="round"
                  transform={`rotate(-90 ${size / 2} ${size / 2})`}
                  style={{ filter: `drop-shadow(0 0 4px ${m.color}60)` }}
                />
              </svg>
              {/* 中心数值 */}
              <div
                style={{
                  position: 'absolute',
                  inset: 0,
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'center',
                  fontSize: 12,
                  fontWeight: 800,
                  color: m.color,
                  fontFamily: 'monospace',
                }}
              >
                {m.value}%
              </div>
            </div>

            {/* 文字标签 */}
            <div style={{ display: 'flex', flexDirection: 'column', gap: 2, minWidth: 0 }}>
              <span
                style={{
                  fontSize: 11,
                  fontWeight: 600,
                  color: '#d0e8ff',
                  whiteSpace: 'nowrap',
                  overflow: 'hidden',
                  textOverflow: 'ellipsis',
                }}
                title={m.name}
              >
                {m.name}
              </span>
              <span style={{ fontSize: 9.5, color: 'rgba(160, 210, 255, 0.55)' }}>
                峰值利用
              </span>
            </div>
          </div>
        );
      })}
    </div>
  );
};
