import React from 'react';
import {
  ClusterOutlined,
  CheckCircleOutlined,
  AlertOutlined,
  WarningOutlined,
  DisconnectOutlined,
} from '@ant-design/icons';

interface NetworkStaticBarProps {
  total?: number;
  online?: number;
  warn?: number;
  error?: number;
  offline?: number;
}

export const NetworkStaticBar: React.FC<NetworkStaticBarProps> = ({
  total = 32,
  online = 28,
  warn = 3,
  error = 1,
  offline = 0,
}) => {
  const items = [
    { label: '网络设备总数', value: total, icon: <ClusterOutlined />, color: '#3b82f6' },
    { label: '在线正常', value: online, icon: <CheckCircleOutlined />, color: '#00ff88' },
    { label: '告警关注', value: warn, icon: <AlertOutlined />, color: '#fa8c16' },
    { label: '故障异常', value: error, icon: <WarningOutlined />, color: '#ff4d4f' },
    { label: '离线脱网', value: offline, icon: <DisconnectOutlined />, color: '#94a3b8' },
  ];

  return (
    <div
      style={{
        display: 'flex',
        alignItems: 'center',
        background: 'rgba(15, 23, 42, 0.85)',
        backdropFilter: 'blur(10px)',
        borderRadius: 8,
        border: '1px solid rgba(32, 160, 255, 0.18)',
        boxShadow: '0 8px 24px rgba(0, 0, 0, 0.4)',
        padding: '8px 24px',
        gap: 32,
        zIndex: 20,
        pointerEvents: 'auto',
        marginTop: 6,
      }}
    >
      {items.map((item) => (
        <div key={item.label} style={{ display: 'flex', alignItems: 'center', gap: 8, whiteSpace: 'nowrap' }}>
          <span style={{ fontSize: 16, color: item.color, filter: `drop-shadow(0 0 4px ${item.color}60)` }}>
            {item.icon}
          </span>
          <span style={{ fontSize: 12, color: 'rgba(160, 210, 255, 0.65)' }}>{item.label}</span>
          <span style={{ fontSize: 16, fontWeight: 800, color: item.color, fontFamily: 'monospace' }}>
            {item.value}
          </span>
        </div>
      ))}
    </div>
  );
};
