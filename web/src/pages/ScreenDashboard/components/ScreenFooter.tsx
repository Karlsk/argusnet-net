import React from 'react';
import {
  ApartmentOutlined,
  NodeIndexOutlined,
  FireOutlined,
  AuditOutlined,
} from '@ant-design/icons';

export type ScreenBottomNavKey = 'physical' | 'logical' | 'heatmap' | 'config';

interface ScreenFooterProps {
  activeBottomNav: ScreenBottomNavKey;
  onBottomNavChange: (key: ScreenBottomNavKey) => void;
}

const FOOTER_ITEMS: { key: ScreenBottomNavKey; label: string; icon: React.ReactNode }[] = [
  { key: 'physical', label: '物理拓扑', icon: <ApartmentOutlined /> },
  { key: 'logical', label: '逻辑隧道', icon: <NodeIndexOutlined /> },
  { key: 'heatmap', label: '流量热力', icon: <FireOutlined /> },
  { key: 'config', label: '配置审计', icon: <AuditOutlined /> },
];

export const ScreenFooter: React.FC<ScreenFooterProps> = ({
  activeBottomNav,
  onBottomNavChange,
}) => {
  return (
    <footer
      style={{
        height: 48,
        position: 'fixed',
        bottom: 0,
        left: 0,
        right: 0,
        zIndex: 20,
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'center',
        background: 'linear-gradient(0deg, rgba(15, 23, 42, 0.95) 0%, rgba(3, 11, 26, 0.6) 100%)',
        borderTop: '1px solid rgba(32, 160, 255, 0.12)',
        backdropFilter: 'blur(8px)',
      }}
    >
      <div style={{ display: 'flex', alignItems: 'center', gap: 32 }}>
        {FOOTER_ITEMS.map((item) => {
          const isActive = activeBottomNav === item.key;
          return (
            <div
              key={item.key}
              onClick={() => onBottomNavChange(item.key)}
              style={{
                display: 'flex',
                alignItems: 'center',
                gap: 8,
                fontSize: 12.5,
                fontWeight: 600,
                cursor: 'pointer',
                padding: '4px 16px',
                borderRadius: 4,
                transition: 'all 0.3s ease',
                color: isActive ? '#00ff88' : 'rgba(160, 210, 255, 0.6)',
                borderBottom: isActive ? '2px solid #00ff88' : '2px solid transparent',
                textShadow: isActive ? '0 0 8px rgba(0, 255, 136, 0.6)' : 'none',
              }}
            >
              <span style={{ fontSize: 14 }}>{item.icon}</span>
              <span>{item.label}</span>
            </div>
          );
        })}
      </div>
    </footer>
  );
};
