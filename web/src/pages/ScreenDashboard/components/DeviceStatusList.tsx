import React from 'react';

export interface DeviceItem {
  id: string;
  name: string;
  role: 'Core' | 'Spine' | 'Leaf' | 'Agg' | 'Access';
  status: 'normal' | 'warn' | 'error';
  health: number;
}

const DEFAULT_DEVICES: DeviceItem[] = [
  { id: '1', name: 'NJ-SCT-R01', role: 'Core', status: 'normal', health: 98 },
  { id: '2', name: 'NJ-SCT-R02', role: 'Core', status: 'normal', health: 95 },
  { id: '3', name: 'SH-SPINE-01', role: 'Spine', status: 'warn', health: 78 },
  { id: '4', name: 'SH-SPINE-02', role: 'Spine', status: 'normal', health: 92 },
  { id: '5', name: 'BJ-LEAF-01', role: 'Leaf', status: 'normal', health: 99 },
  { id: '6', name: 'BJ-LEAF-02', role: 'Leaf', status: 'error', health: 42 },
  { id: '7', name: 'GZ-AGG-SW01', role: 'Agg', status: 'normal', health: 91 },
  { id: '8', name: 'GZ-AGG-SW02', role: 'Agg', status: 'normal', health: 88 },
];

export const DeviceStatusList: React.FC<{
  devices?: DeviceItem[];
  onSelectDevice?: (device: DeviceItem) => void;
}> = ({
  devices = DEFAULT_DEVICES,
  onSelectDevice,
}) => {
  const getStatusBadge = (status: DeviceItem['status']) => {
    switch (status) {
      case 'normal':
        return { color: '#00ff88', text: '正常', bg: 'rgba(0, 255, 136, 0.12)' };
      case 'warn':
        return { color: '#fa8c16', text: '告警', bg: 'rgba(250, 140, 22, 0.12)' };
      case 'error':
        return { color: '#ff4d4f', text: '异常', bg: 'rgba(255, 77, 79, 0.15)' };
    }
  };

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
      {devices.map((dev) => {
        const badge = getStatusBadge(dev.status);
        return (
          <div
            key={dev.id}
            onClick={() => onSelectDevice?.(dev)}
            style={{
              cursor: onSelectDevice ? 'pointer' : 'default',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'space-between',
              padding: '6px 10px',
              borderRadius: 4,
              background: 'rgba(32, 160, 255, 0.04)',
              border: '1px solid rgba(32, 160, 255, 0.08)',
              transition: 'background 0.2s',
            }}
          >
            {/* 左侧设备名与角色 */}
            <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
              <span
                style={{
                  fontSize: 10,
                  fontWeight: 700,
                  padding: '1px 5px',
                  borderRadius: 3,
                  background: 'rgba(32, 160, 255, 0.15)',
                  color: '#20a0ff',
                  fontFamily: 'monospace',
                }}
              >
                {dev.role}
              </span>
              <span style={{ fontSize: 12, fontWeight: 600, color: '#d0e8ff', fontFamily: 'monospace' }}>
                {dev.name}
              </span>
            </div>

            {/* 右侧状态徽标与健康进度 */}
            <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
              {/* 健康条 */}
              <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                <div style={{ width: 44, height: 4, borderRadius: 2, background: 'rgba(255, 255, 255, 0.1)', overflow: 'hidden' }}>
                  <div
                    style={{
                      width: `${dev.health}%`,
                      height: '100%',
                      background: badge.color,
                      boxShadow: `0 0 4px ${badge.color}`,
                    }}
                  />
                </div>
                <span style={{ fontSize: 10, color: 'rgba(160, 210, 255, 0.6)', fontFamily: 'monospace', width: 22 }}>
                  {dev.health}%
                </span>
              </div>

              {/* 状态 Tag */}
              <span
                style={{
                  fontSize: 10,
                  fontWeight: 600,
                  color: badge.color,
                  background: badge.bg,
                  border: `1px solid ${badge.color}40`,
                  padding: '1px 6px',
                  borderRadius: 3,
                  whiteSpace: 'nowrap',
                }}
              >
                {badge.text}
              </span>
            </div>
          </div>
        );
      })}
    </div>
  );
};
