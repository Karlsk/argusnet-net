import React, { useState, useEffect } from 'react';
import { useNavigate } from 'react-router-dom';
import {
  GlobalOutlined,
  FullscreenOutlined,
  FullscreenExitOutlined,
  RollbackOutlined,
} from '@ant-design/icons';

interface ScreenHeaderProps {}

export const ScreenHeader: React.FC<ScreenHeaderProps> = () => {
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
        height: 64,
        position: 'relative',
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'space-between',
        padding: '0 24px',
        flexShrink: 0,
        zIndex: 25,
        borderBottom: '1px solid rgba(32, 160, 255, 0.18)',
        background: 'linear-gradient(180deg, rgba(10, 18, 36, 0.98) 0%, rgba(3, 11, 26, 0.96) 100%)',
        boxShadow: '0 4px 24px rgba(0, 0, 0, 0.6)',
      }}
    >
      {/* 头部底部光辉流光导轨 */}
      <div
        style={{
          position: 'absolute',
          bottom: 0,
          left: '5%',
          right: '5%',
          height: 1,
          background: 'linear-gradient(90deg, transparent 0%, rgba(32, 160, 255, 0.3) 25%, #00f0ff 50%, rgba(32, 160, 255, 0.3) 75%, transparent 100%)',
          boxShadow: '0 0 12px rgba(0, 240, 255, 0.6)',
        }}
      />

      {/* 1. 左侧：平台 Logo 与双核心引擎状态胶囊 */}
      <div style={{ display: 'flex', alignItems: 'center', gap: 14, minWidth: 320 }}>
        <div
          style={{
            width: 34,
            height: 34,
            borderRadius: 7,
            background: 'linear-gradient(135deg, rgba(32, 160, 255, 0.35) 0%, #20a0ff 100%)',
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'center',
            color: '#fff',
            fontSize: 19,
            boxShadow: '0 0 14px rgba(32, 160, 255, 0.7)',
            flexShrink: 0,
          }}
        >
          <GlobalOutlined />
        </div>

        <div style={{ display: 'flex', flexDirection: 'column', gap: 2 }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
            <span
              style={{
                fontSize: 16,
                fontWeight: 800,
                color: '#f8fafc',
                letterSpacing: 1.2,
                textShadow: '0 0 12px rgba(32, 160, 255, 0.75)',
              }}
            >
              NetBrain
            </span>
          </div>

          {/* 实时引擎健康指示 */}
          <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
            <div style={{ display: 'flex', alignItems: 'center', gap: 4 }}>
              <span
                style={{
                  width: 6,
                  height: 6,
                  borderRadius: '50%',
                  background: '#00ff88',
                  boxShadow: '0 0 6px #00ff88',
                  display: 'inline-block',
                }}
              />
              <span style={{ fontSize: 10.5, color: 'rgba(160, 210, 255, 0.75)' }}>图孪生引擎</span>
            </div>
            <div style={{ display: 'flex', alignItems: 'center', gap: 4 }}>
              <span
                style={{
                  width: 6,
                  height: 6,
                  borderRadius: '50%',
                  background: '#00f0ff',
                  boxShadow: '0 0 6px #00f0ff',
                  display: 'inline-block',
                }}
              />
              <span style={{ fontSize: 10.5, color: 'rgba(160, 210, 255, 0.75)' }}>AIOps 推理</span>
            </div>
          </div>
        </div>
      </div>

      {/* 2. 中间：大屏科技主标题与立体装饰 */}
      <div
        style={{
          position: 'absolute',
          left: '50%',
          transform: 'translateX(-50%)',
          display: 'flex',
          flexDirection: 'column',
          alignItems: 'center',
          pointerEvents: 'none',
        }}
      >
        <div style={{ display: 'flex', alignItems: 'center', gap: 16 }}>
          {/* 左侧装饰翼展 */}
          <div
            style={{
              width: 48,
              height: 2,
              background: 'linear-gradient(90deg, transparent, #20a0ff)',
              boxShadow: '0 0 8px #20a0ff',
            }}
          />

          {/* 大屏主标题 */}
          <h1
            style={{
              margin: 0,
              padding: 0,
              fontSize: 20,
              fontWeight: 800,
              letterSpacing: 2.2,
              background: 'linear-gradient(180deg, #ffffff 30%, #b8e2ff 100%)',
              WebkitBackgroundClip: 'text',
              WebkitTextFillColor: 'transparent',
              textShadow: '0 0 20px rgba(32, 160, 255, 0.8)',
              fontFamily: '"PingFang SC", "Microsoft YaHei", sans-serif',
            }}
          >
           智能排障全景态势
          </h1>

          {/* 右侧装饰翼展 */}
          <div
            style={{
              width: 48,
              height: 2,
              background: 'linear-gradient(270deg, transparent, #20a0ff)',
              boxShadow: '0 0 8px #20a0ff',
            }}
          />
        </div>

        {/* 英文副标 */}
        <span
          style={{
            fontSize: 9,
            color: 'rgba(160, 210, 255, 0.55)',
            letterSpacing: 1.8,
            fontFamily: 'monospace',
            marginTop: 2,
          }}
        >
          NETWORK DIGITAL TWIN &amp; AIOPS COGNITIVE PLATFORM
        </span>
      </div>

      {/* 3. 右侧：实时时钟 + 窗口控制 */}
      <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>

        {/* 实时高精度科技时钟 */}
        <div
          style={{
            fontSize: 12,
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

        {/* 全屏控制 */}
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
          <span>{isFullscreen ? '窗口' : '全屏'}</span>
        </button>

        {/* 返回主站控制台 */}
        <button
          className="screen-header-btn screen-header-btn--return"
          onClick={() => navigate('/')}
          title="返回系统控制台"
        >
          <RollbackOutlined style={{ fontSize: 13, color: '#38bdf8' }} />
          <span>返回主站</span>
        </button>
      </div>
    </header>
  );
};
