import React from 'react';

export interface AlarmTopItem {
  id: string;
  deviceName: string;
  alarmTitle: string;
  severity: 'critical' | 'major' | 'important' | 'minor';
  count: number;
}

const DEFAULT_ALARM_TOP5: AlarmTopItem[] = [
  { id: '1', deviceName: 'NJ-SCT-R01', alarmTitle: 'BGP 邻居会话频繁震荡中断', severity: 'critical', count: 18 },
  { id: '2', deviceName: 'SH-SPINE-01', alarmTitle: 'GigabitEthernet0/0/2 丢包率 > 15%', severity: 'major', count: 12 },
  { id: '3', deviceName: 'BJ-LEAF-02', alarmTitle: 'CPU 利用率持续超过 92%', severity: 'important', count: 8 },
  { id: '4', deviceName: 'GZ-CORE-SW01', alarmTitle: '链路 CRC 校验错误计数激增', severity: 'important', count: 5 },
  { id: '5', deviceName: 'WH-EDGE-R01', alarmTitle: '光模块接收光衰耗过大告警', severity: 'minor', count: 3 },
];

export const DeviceAlarmTop5: React.FC<{
  items?: AlarmTopItem[];
  onSelectDevice?: (name: string) => void;
  /** 滚动单周期耗时(秒)，默认根据条目数自动计算（约 3.5s/条） */
  speed?: number;
}> = ({
  items = DEFAULT_ALARM_TOP5,
  onSelectDevice,
  speed,
}) => {
  const [isPaused, setIsPaused] = React.useState(false);

  const getSeverityStyle = (s: AlarmTopItem['severity']) => {
    switch (s) {
      case 'critical':
        return { color: '#ff4d4f', bg: 'rgba(255, 77, 79, 0.15)', text: '严重' };
      case 'major':
        return { color: '#fa8c16', bg: 'rgba(250, 140, 22, 0.15)', text: '重大' };
      case 'important':
        return { color: '#fadb14', bg: 'rgba(250, 219, 20, 0.15)', text: '重要' };
      case 'minor':
        return { color: '#20a0ff', bg: 'rgba(32, 160, 255, 0.15)', text: '次要' };
    }
  };

  // 超过 3 条告警时开启平滑无缝循环滚动
  const shouldScroll = items.length > 3;
  // 滚动动画时长：每条约 3.5 秒，保证在大屏上有充裕时间看清
  const duration = speed || Math.max(12, items.length * 3.5);

  // 渲染单条告警项
  const renderItem = (item: AlarmTopItem, displayIndex: number, uniqueKey: string) => {
    const sev = getSeverityStyle(item.severity);
    return (
      <div
        key={uniqueKey}
        onClick={() => onSelectDevice?.(item.deviceName)}
        style={{
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          cursor: onSelectDevice ? 'pointer' : 'default',
          padding: '8px 10px',
          borderRadius: 4,
          background: 'rgba(32, 160, 255, 0.04)',
          border: '1px solid rgba(32, 160, 255, 0.1)',
          transition: 'all 0.25s ease',
          marginBottom: 8,
          boxSizing: 'border-box',
        }}
        onMouseEnter={(e) => {
          e.currentTarget.style.background = 'rgba(32, 160, 255, 0.12)';
          e.currentTarget.style.borderColor = 'rgba(32, 160, 255, 0.35)';
          e.currentTarget.style.transform = 'translateX(2px)';
        }}
        onMouseLeave={(e) => {
          e.currentTarget.style.background = 'rgba(32, 160, 255, 0.04)';
          e.currentTarget.style.borderColor = 'rgba(32, 160, 255, 0.1)';
          e.currentTarget.style.transform = 'translateX(0)';
        }}
      >
        {/* 序号与设备告警描述 */}
        <div style={{ display: 'flex', alignItems: 'center', gap: 10, minWidth: 0, flex: 1 }}>
          <span
            style={{
              width: 18,
              height: 18,
              borderRadius: '50%',
              background: displayIndex < 3 ? 'rgba(255, 77, 79, 0.25)' : 'rgba(32, 160, 255, 0.15)',
              color: displayIndex < 3 ? '#ff4d4f' : '#20a0ff',
              fontSize: 10,
              fontWeight: 800,
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
              flexShrink: 0,
              fontFamily: 'monospace',
            }}
          >
            {displayIndex + 1}
          </span>

          <div style={{ minWidth: 0, display: 'flex', flexDirection: 'column', gap: 2 }}>
            <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
              <span style={{ fontSize: 12, fontWeight: 700, color: '#d0e8ff', fontFamily: 'monospace' }}>
                {item.deviceName}
              </span>
              <span
                style={{
                  fontSize: 9.5,
                  fontWeight: 600,
                  color: sev.color,
                  background: sev.bg,
                  border: `1px solid ${sev.color}40`,
                  padding: '0 4px',
                  borderRadius: 2,
                }}
              >
                {sev.text}
              </span>
            </div>
            <span
              style={{
                fontSize: 11,
                color: 'rgba(160, 210, 255, 0.65)',
                whiteSpace: 'nowrap',
                overflow: 'hidden',
                textOverflow: 'ellipsis',
              }}
              title={item.alarmTitle}
            >
              {item.alarmTitle}
            </span>
          </div>
        </div>

        {/* 告警频次徽标 */}
        <div style={{ display: 'flex', alignItems: 'center', gap: 4, flexShrink: 0, marginLeft: 8 }}>
          <span style={{ fontSize: 13, fontWeight: 800, color: '#ff4d4f', fontFamily: 'monospace' }}>
            {item.count}
          </span>
          <span style={{ fontSize: 10, color: 'rgba(160, 210, 255, 0.5)' }}>次</span>
        </div>
      </div>
    );
  };

  return (
    <div
      style={{
        position: 'relative',
        height: '100%',
        width: '100%',
        overflow: 'hidden',
        // 上下边缘渐变遮罩，营造科技感融入感
        maskImage: shouldScroll
          ? 'linear-gradient(to bottom, transparent 0%, black 10px, black calc(100% - 10px), transparent 100%)'
          : undefined,
        WebkitMaskImage: shouldScroll
          ? 'linear-gradient(to bottom, transparent 0%, black 10px, black calc(100% - 10px), transparent 100%)'
          : undefined,
      }}
      onMouseEnter={() => setIsPaused(true)}
      onMouseLeave={() => setIsPaused(false)}
    >
      <style>{`
        @keyframes topAlarmMarquee {
          0% {
            transform: translateY(0);
          }
          100% {
            transform: translateY(-50%);
          }
        }
      `}</style>

      {shouldScroll ? (
        <div
          style={{
            animationName: 'topAlarmMarquee',
            animationDuration: `${duration}s`,
            animationTimingFunction: 'linear',
            animationIterationCount: 'infinite',
            animationPlayState: isPaused ? 'paused' : 'running',
            willChange: 'transform',
          }}
        >
          {/* 第一组数据 */}
          {items.map((item, idx) => renderItem(item, idx, `orig-${item.id}-${idx}`))}
          {/* 第二组克隆数据（用于无缝衔接） */}
          {items.map((item, idx) => renderItem(item, idx, `clone-${item.id}-${idx}`))}
        </div>
      ) : (
        <div style={{ height: '100%', overflowY: 'auto' }}>
          {items.map((item, idx) => renderItem(item, idx, item.id))}
        </div>
      )}
    </div>
  );
};
