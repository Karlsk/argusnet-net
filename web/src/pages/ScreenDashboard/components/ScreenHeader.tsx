import React, { useState, useEffect } from 'react';
import { useNavigate } from 'react-router-dom';
import {
  GlobalOutlined,
  BranchesOutlined,
  AlertOutlined,
  ToolOutlined,
  FullscreenOutlined,
  FullscreenExitOutlined,
  RollbackOutlined,
} from '@ant-design/icons';

export type ScreenTopNavKey = 'global' | 'links' | 'alarm' | 'operation';

interface ScreenHeaderProps {
  activeTopNav: ScreenTopNavKey;
  onTopNavChange: (key: ScreenTopNavKey) => void;
}

const NAV_ITEMS: { key: ScreenTopNavKey; label: string; icon: React.ReactNode }[] = [
  { key: 'global', label: '全网态势', icon: <GlobalOutlined /> },
  { key: 'links', label: '干线监控', icon: <BranchesOutlined /> },
  { key: 'alarm', label: '告警中心', icon: <AlertOutlined /> },
  { key: 'operation', label: '运维管理', icon: <ToolOutlined /> },
];

export const ScreenHeader: React.FC<ScreenHeaderProps> = ({
  activeTopNav,
  onTopNavChange,
}) => {
  const navigate = useNavigate();
  const [timeStr, setTimeStr] = useState('');
  const [isFullscreen, setIsFullscreen] = useState(false);

  useEffect(() => {
    const pad = (n: number) => n.toString().padStart(2, '0');
    const update = () => {
      const d = new Date();
      setTimeStr(
        `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
      );
    };
    update();
    const timer = setInterval(update, 1000);
    return () => clearInterval(timer);
  }, []);

  const toggleFullscreen = () => {
    if (!document.fullscreenElement) {
      document.documentElement.requestFullscreen().then(() => setIsFullscreen(true)).catch(() => {});
    } else {
      document.exitFullscreen().then(() => setIsFullscreen(false)).catch(() => {});
    }
  };

  return (
    <header
      style={{
        height: 60,
        position: 'relative',
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'space-between',
        padding: '0 24px',
        flexShrink: 0,
        zIndex: 25,
        borderBottom: '1px solid rgba(32, 160, 255, 0.15)',
        background: 'linear-gradient(180deg, rgba(15, 23, 42, 0.95) 0%, rgba(3, 11, 26, 0.8) 100%)',
        backdropFilter: 'blur(10px)',
      }}
    >
      {/* 头部底部光辉流光线 */}
      <div
        style={{
          position: 'absolute',
          bottom: 0,
          left: '10%',
          right: '10%',
          height: 1,
          background: 'linear-gradient(90deg, transparent 0%, #20a0ff 50%, transparent 100%)',
          boxShadow: '0 0 10px #20a0ff',
        }}
      />

      {/* 左侧：Logo 与标题 */}
      <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
        <div
          style={{
            width: 32,
            height: 32,
            borderRadius: 6,
            background: 'linear-gradient(135deg, rgba(32, 160, 255, 0.3) 0%, #20a0ff 100%)',
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'center',
            color: '#fff',
            fontSize: 18,
            boxShadow: '0 0 12px rgba(32, 160, 255, 0.6)',
          }}
        >
          <GlobalOutlined />
        </div>
        <div style={{ display: 'flex', flexDirection: 'column' }}>
          <span style={{ fontSize: 16, fontWeight: 800, color: '#f8fafc', letterSpacing: 1.5, textShadow: '0 0 12px rgba(32, 160, 255, 0.8)' }}>
            网络数字孪生智能运维大屏
          </span>
          <span style={{ fontSize: 9.5, color: 'rgba(160, 210, 255, 0.6)', letterSpacing: 0.5, fontFamily: 'monospace' }}>
            NETWORK OPERATIONS DIGITAL TWIN PLATFORM
          </span>
        </div>
      </div>

      {/* 中间：4 个核心导航项 */}
      <nav style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
        {NAV_ITEMS.map((item) => {
          const isActive = activeTopNav === item.key;
          return (
            <div
              key={item.key}
              onClick={() => onTopNavChange(item.key)}
              style={{
                display: 'flex',
                alignItems: 'center',
                gap: 8,
                padding: '7px 20px',
                fontSize: 13,
                fontWeight: 600,
                borderRadius: 4,
                cursor: 'pointer',
                transition: 'all 0.3s ease',
                color: isActive ? '#ffffff' : 'rgba(160, 210, 255, 0.75)',
                background: isActive
                  ? 'radial-gradient(ellipse at center, rgba(32, 160, 255, 0.45) 0%, rgba(32, 160, 255, 0.15) 50%, transparent 100%)'
                  : 'transparent',
                boxShadow: isActive ? '0 0 24px rgba(32, 160, 255, 0.55)' : 'none',
                filter: isActive ? 'drop-shadow(0 0 4px rgba(32, 160, 255, 0.8))' : 'none',
                animation: isActive ? 'centerGlowPulse 3s ease-in-out infinite alternate' : 'none',
              }}
            >
              <span style={{ fontSize: 15, color: isActive ? '#20a0ff' : 'inherit' }}>{item.icon}</span>
              <span>{item.label}</span>
            </div>
          );
        })}
      </nav>

      {/* 右侧：时钟与控制按钮 */}
      <div style={{ display: 'flex', alignItems: 'center', gap: 16 }}>
        <div
          style={{
            fontSize: 12.5,
            color: '#a0d2ff',
            fontFamily: 'SFMono-Regular, Consolas, "Liberation Mono", Menlo, monospace',
            letterSpacing: 0.8,
            padding: '3px 10px',
            background: 'rgba(32, 160, 255, 0.06)',
            border: '1px solid rgba(32, 160, 255, 0.2)',
            borderRadius: 4,
          }}
        >
          {timeStr}
        </div>

        <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
          <button
            className="screen-header-btn"
            onClick={toggleFullscreen}
            title="全屏切换"
          >
            {isFullscreen ? (
              <FullscreenExitOutlined style={{ fontSize: 13, color: '#00f0ff' }} />
            ) : (
              <FullscreenOutlined style={{ fontSize: 13, color: '#00f0ff' }} />
            )}
            <span>{isFullscreen ? '窗口模式' : '全屏模式'}</span>
          </button>

          <button
            className="screen-header-btn screen-header-btn--return"
            onClick={() => navigate('/')}
            title="返回系统控制台"
          >
            <RollbackOutlined style={{ fontSize: 13, color: '#38bdf8' }} />
            <span>返回主站</span>
          </button>
        </div>
      </div>
    </header>
  );
};
