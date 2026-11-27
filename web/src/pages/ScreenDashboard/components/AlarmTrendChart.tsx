import React from 'react';

export interface TrendPoint {
  time: string;
  critical: number;
  major: number;
  minor: number;
}

const EMPTY_TREND_DATA: TrendPoint[] = [
  { time: '00:00', critical: 0, major: 0, minor: 0 },
  { time: '04:00', critical: 0, major: 0, minor: 0 },
  { time: '08:00', critical: 0, major: 0, minor: 0 },
  { time: '12:00', critical: 0, major: 0, minor: 0 },
  { time: '16:00', critical: 0, major: 0, minor: 0 },
  { time: '20:00', critical: 0, major: 0, minor: 0 },
  { time: '24:00', critical: 0, major: 0, minor: 0 },
];

export const AlarmTrendChart: React.FC<{ data?: TrendPoint[] }> = ({
  data = EMPTY_TREND_DATA,
}) => {
  const width = 330;
  const height = 140;
  const padLeft = 24;
  const padRight = 10;
  const padTop = 15;
  const padBottom = 22;

  const chartW = width - padLeft - padRight;
  const chartH = height - padTop - padBottom;

  // 自适应 Y 轴上限（避免只有 1~2 条事件时曲线几乎贴底看不清）
  const hasCritical = data.some((d) => d.critical > 0);
  const hasMajor = data.some((d) => d.major > 0);
  const hasMinor = data.some((d) => d.minor > 0);
  const hasAnyEvent = hasCritical || hasMajor || hasMinor;

  const peakVal = data.reduce(
    (max, d) => Math.max(max, d.critical, d.major, d.minor),
    0
  );
  const maxVal = Math.max(4, Math.ceil((peakVal * 1.25) / 2) * 2);
  const yTicks = [0, Math.round(maxVal / 2), maxVal];

  // 坐标映射
  const getX = (index: number) =>
    data.length > 1 ? padLeft + (index / (data.length - 1)) * chartW : padLeft;
  const getY = (val: number) => padTop + chartH - (val / maxVal) * chartH;

  // 生成平滑贝塞尔曲线路径
  const makePath = (key: 'critical' | 'major' | 'minor') => {
    if (data.length === 0) return '';
    const points = data.map((d, i) => ({ x: getX(i), y: getY(d[key]) }));
    let d = `M ${points[0].x} ${points[0].y}`;
    for (let i = 0; i < points.length - 1; i++) {
      const p0 = points[i];
      const p1 = points[i + 1];
      const cx = (p0.x + p1.x) / 2;
      d += ` Q ${p0.x} ${p0.y}, ${cx} ${(p0.y + p1.y) / 2} T ${p1.x} ${p1.y}`;
    }
    return d;
  };

  const makeAreaPath = (key: 'critical' | 'major' | 'minor') => {
    const line = makePath(key);
    if (!line) return '';
    return `${line} L ${getX(data.length - 1)} ${padTop + chartH} L ${getX(0)} ${padTop + chartH} Z`;
  };

  return (
    <div style={{ width: '100%', height: '100%', display: 'flex', flexDirection: 'column' }}>
      {/* 顶部图例 */}
      <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 14, marginBottom: 4 }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 5 }}>
          <span style={{ width: 12, height: 2, background: '#ff4d4f' }} />
          <span style={{ fontSize: 10, color: 'rgba(160, 210, 255, 0.7)' }}>严重</span>
        </div>
        <div style={{ display: 'flex', alignItems: 'center', gap: 5 }}>
          <span style={{ width: 12, height: 2, background: '#fa8c16' }} />
          <span style={{ fontSize: 10, color: 'rgba(160, 210, 255, 0.7)' }}>重大</span>
        </div>
        <div style={{ display: 'flex', alignItems: 'center', gap: 5 }}>
          <span style={{ width: 12, height: 2, background: '#20a0ff' }} />
          <span style={{ fontSize: 10, color: 'rgba(160, 210, 255, 0.7)' }}>轻微</span>
        </div>
      </div>

      {/* SVG 曲线图 */}
      <div style={{ flex: 1, width: '100%', minHeight: 0 }}>
        <svg width="100%" height="100%" viewBox={`0 0 ${width} ${height}`} preserveAspectRatio="none">
          <defs>
            <linearGradient id="grad-critical" x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor="#ff4d4f" stopOpacity="0.35" />
              <stop offset="100%" stopColor="#ff4d4f" stopOpacity="0" />
            </linearGradient>
            <linearGradient id="grad-major" x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor="#fa8c16" stopOpacity="0.3" />
              <stop offset="100%" stopColor="#fa8c16" stopOpacity="0" />
            </linearGradient>
            <linearGradient id="grad-minor" x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor="#20a0ff" stopOpacity="0.25" />
              <stop offset="100%" stopColor="#20a0ff" stopOpacity="0" />
            </linearGradient>
          </defs>

          {/* 背景网格虚线与 Y 轴刻度 */}
          {yTicks.map((v) => (
            <g key={v}>
              <line
                x1={padLeft}
                y1={getY(v)}
                x2={width - padRight}
                y2={getY(v)}
                stroke="rgba(32, 160, 255, 0.08)"
                strokeDasharray="3 3"
              />
              <text
                x={padLeft - 5}
                y={getY(v) + 3}
                fill="rgba(160, 210, 255, 0.45)"
                fontSize="9"
                textAnchor="end"
                fontFamily="monospace"
              >
                {v}
              </text>
            </g>
          ))}

          {/* 仅渲染实际有数据的事件类型，避免全 0 类型在底边堆叠假折线 */}
          {hasMinor && (
            <>
              <path d={makeAreaPath('minor')} fill="url(#grad-minor)" />
              <path d={makePath('minor')} fill="none" stroke="#20a0ff" strokeWidth="1.8" />
            </>
          )}
          {hasMajor && (
            <>
              <path d={makeAreaPath('major')} fill="url(#grad-major)" />
              <path d={makePath('major')} fill="none" stroke="#fa8c16" strokeWidth="1.8" />
            </>
          )}
          {hasCritical && (
            <>
              <path d={makeAreaPath('critical')} fill="url(#grad-critical)" />
              <path
                d={makePath('critical')}
                fill="none"
                stroke="#ff4d4f"
                strokeWidth="2"
                style={{ filter: 'drop-shadow(0 0 4px rgba(255, 77, 79, 0.5))' }}
              />
            </>
          )}

          {/* 无事件时显示真实平稳基线提示 */}
          {!hasAnyEvent && (
            <text
              x={padLeft + chartW / 2}
              y={padTop + chartH / 2}
              fill="rgba(0, 255, 136, 0.55)"
              fontSize="11"
              textAnchor="middle"
            >
              近24小时无告警事件
            </text>
          )}

          {/* X 轴时间刻度文字 */}
          {data.map((d, i) => (
            <text
              key={d.time}
              x={getX(i)}
              y={height - 5}
              fill="rgba(160, 210, 255, 0.5)"
              fontSize="9.5"
              textAnchor="middle"
              fontFamily="monospace"
            >
              {d.time}
            </text>
          ))}
        </svg>
      </div>
    </div>
  );
};
