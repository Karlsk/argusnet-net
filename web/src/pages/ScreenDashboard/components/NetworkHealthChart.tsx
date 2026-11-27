import React from 'react';

interface NetworkHealthChartProps {
  score?: number;
  normalCount?: number;
  warnCount?: number;
  errorCount?: number;
}

export const NetworkHealthChart: React.FC<NetworkHealthChartProps> = ({
  score = 92,
  normalCount = 28,
  warnCount = 3,
  errorCount = 1,
}) => {
  const total = normalCount + warnCount + errorCount || 32;
  const normalPct = Math.round((normalCount / total) * 100);
  const warnPct = Math.round((warnCount / total) * 100);
  const errorPct = Math.round((errorCount / total) * 100);

  // SVG 环形参数
  const size = 150;
  const strokeWidth = 14;
  const radius = (size - strokeWidth) / 2;
  const circumference = 2 * Math.PI * radius;

  // 偏移计算
  const normalDash = (normalPct / 100) * circumference;
  const warnDash = (warnPct / 100) * circumference;
  const errorDash = (errorPct / 100) * circumference;

  const warnOffset = -normalDash;
  const errorOffset = -(normalDash + warnDash);

  // 按健康分区分颜色
  const scoreColor =
    score >= 90 ? '#00ff88' : score >= 70 ? '#fa8c16' : '#ff4d4f';
  const scoreGlow =
    score >= 90
      ? '0 0 10px rgba(0,255,136,0.6)'
      : score >= 70
      ? '0 0 10px rgba(250,140,22,0.6)'
      : '0 0 10px rgba(255,77,79,0.6)';

  return (
    <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', height: '100%', padding: '0 8px' }}>
      {/* 环形仪表盘 */}
      <div style={{ position: 'relative', width: size, height: size, flexShrink: 0 }}>
        <svg width={size} height={size} viewBox={`0 0 ${size} ${size}`}>
          {/* 底圈 */}
          <circle
            cx={size / 2}
            cy={size / 2}
            r={radius}
            fill="none"
            stroke="rgba(32, 160, 255, 0.08)"
            strokeWidth={strokeWidth}
          />

          {/* 正常段 (绿色) */}
          {normalPct > 0 && (
            <circle
              cx={size / 2}
              cy={size / 2}
              r={radius}
              fill="none"
              stroke="#00ff88"
              strokeWidth={strokeWidth}
              strokeDasharray={`${normalDash} ${circumference}`}
              strokeDashoffset={0}
              strokeLinecap="round"
              transform={`rotate(-90 ${size / 2} ${size / 2})`}
              style={{ filter: 'drop-shadow(0 0 6px rgba(0, 255, 136, 0.4))' }}
            />
          )}

          {/* 告警段 (橙黄色) */}
          {warnPct > 0 && (
            <circle
              cx={size / 2}
              cy={size / 2}
              r={radius}
              fill="none"
              stroke="#fa8c16"
              strokeWidth={strokeWidth}
              strokeDasharray={`${warnDash} ${circumference}`}
              strokeDashoffset={warnOffset}
              strokeLinecap="round"
              transform={`rotate(-90 ${size / 2} ${size / 2})`}
              style={{ filter: 'drop-shadow(0 0 6px rgba(250, 140, 22, 0.4))' }}
            />
          )}

          {/* 异常段 (红色) */}
          {errorPct > 0 && (
            <circle
              cx={size / 2}
              cy={size / 2}
              r={radius}
              fill="none"
              stroke="#ff4d4f"
              strokeWidth={strokeWidth}
              strokeDasharray={`${errorDash} ${circumference}`}
              strokeDashoffset={errorOffset}
              strokeLinecap="round"
              transform={`rotate(-90 ${size / 2} ${size / 2})`}
              style={{ filter: 'drop-shadow(0 0 6px rgba(255, 77, 79, 0.5))' }}
            />
          )}
        </svg>

        {/* 中心分数 */}
        <div
          style={{
            position: 'absolute',
            inset: 0,
            display: 'flex',
            flexDirection: 'column',
            alignItems: 'center',
            justifyContent: 'center',
          }}
        >
          <span style={{ fontSize: 28, fontWeight: 800, color: scoreColor, textShadow: scoreGlow, lineHeight: 1 }}>
            {score}
          </span>
          <span style={{ fontSize: 11, color: 'rgba(160, 210, 255, 0.65)', marginTop: 4 }}>健康指数</span>
        </div>
      </div>

      {/* 右侧图例与明细 */}
      <div style={{ display: 'flex', flexDirection: 'column', gap: 10, flex: 1, marginLeft: 20 }}>
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
            <span style={{ width: 8, height: 8, borderRadius: '50%', background: '#00ff88', boxShadow: '0 0 6px #00ff88' }} />
            <span style={{ fontSize: 12, color: 'rgba(200, 225, 255, 0.8)' }}>正常运行</span>
          </div>
          <span style={{ fontSize: 13, fontWeight: 700, color: '#00ff88', fontFamily: 'monospace' }}>{normalCount} 台</span>
        </div>

        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
            <span style={{ width: 8, height: 8, borderRadius: '50%', background: '#fa8c16', boxShadow: '0 0 6px #fa8c16' }} />
            <span style={{ fontSize: 12, color: 'rgba(200, 225, 255, 0.8)' }}>一般告警</span>
          </div>
          <span style={{ fontSize: 13, fontWeight: 700, color: '#fa8c16', fontFamily: 'monospace' }}>{warnCount} 台</span>
        </div>

        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
            <span style={{ width: 8, height: 8, borderRadius: '50%', background: '#ff4d4f', boxShadow: '0 0 6px #ff4d4f' }} />
            <span style={{ fontSize: 12, color: 'rgba(200, 225, 255, 0.8)' }}>故障异常</span>
          </div>
          <span style={{ fontSize: 13, fontWeight: 700, color: '#ff4d4f', fontFamily: 'monospace' }}>{errorCount} 台</span>
        </div>
      </div>
    </div>
  );
};
