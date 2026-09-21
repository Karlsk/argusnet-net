import React from 'react';
import {
  ApartmentOutlined,
  NodeIndexOutlined,
} from '@ant-design/icons';

export type ScreenBottomNavKey = 'physical' | 'logical';

interface ScreenFooterProps {
  activeBottomNav: ScreenBottomNavKey;
  onBottomNavChange: (key: ScreenBottomNavKey) => void;
}

const FOOTER_ITEMS: { key: ScreenBottomNavKey; label: string; icon: React.ReactNode }[] = [
  { key: 'physical', label: '物理拓扑', icon: <ApartmentOutlined /> },
  { key: 'logical', label: '逻辑拓扑', icon: <NodeIndexOutlined /> },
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

      {/* 右侧微型提示说明 */}
      <div
        style={{
          position: 'absolute',
          right: 24,
          display: 'flex',
          alignItems: 'center',
          gap: 12,
          fontSize: 11,
          color: 'rgba(255, 255, 255, 0.45)',
        }}
      >
        <span style={{ display: 'flex', alignItems: 'center', gap: 5 }}>
          <span
            style={{
              display: 'inline-block',
              width: 7,
              height: 7,
              borderRadius: '50%',
              background: '#fa8c16',
              boxShadow: '0 0 6px #fa8c16',
            }}
          />
          设备角标: 近24小时关联告警数
        </span>
      </div>
    </footer>
  );
};
