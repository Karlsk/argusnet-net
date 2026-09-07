import React from 'react';

interface TwinLogoProps {
  size?: number;
}

export const TwinLogo: React.FC<TwinLogoProps> = ({ size = 28 }) => {
  return (
    <div
      style={{
        width: size,
        height: size,
        position: 'relative',
        display: 'inline-flex',
        alignItems: 'center',
        justifyContent: 'center',
        flexShrink: 0,
      }}
    >
      <style>{`
        @keyframes twinRotateClockwise {
          from { transform: rotate(0deg); }
          to { transform: rotate(360deg); }
        }
        @keyframes twinRotateCounter {
          from { transform: rotate(0deg); }
          to { transform: rotate(-360deg); }
        }
        @keyframes twinPulse {
          0%, 100% {
            transform: scale(0.95);
            opacity: 0.85;
            filter: drop-shadow(0 0 3px rgba(22, 119, 255, 0.6));
          }
          50% {
            transform: scale(1.15);
            opacity: 1;
            filter: drop-shadow(0 0 8px rgba(19, 194, 194, 0.9));
          }
        }
        .twin-orbit-outer {
          animation: twinRotateClockwise 12s linear infinite;
          transform-origin: 24px 24px;
        }
        .twin-orbit-inner {
          animation: twinRotateCounter 7s linear infinite;
          transform-origin: 24px 24px;
        }
        .twin-core {
          animation: twinPulse 2.4s ease-in-out infinite;
          transform-origin: 24px 24px;
        }
      `}</style>

      <svg
        width={size}
        height={size}
        viewBox="0 0 48 48"
        fill="none"
        xmlns="http://www.w3.org/2000/svg"
      >
        <defs>
          <linearGradient id="twinGrad1" x1="0%" y1="0%" x2="100%" y2="100%">
            <stop offset="0%" stopColor="#1677ff" />
            <stop offset="100%" stopColor="#13c2c2" />
          </linearGradient>
          <linearGradient id="twinGrad2" x1="100%" y1="0%" x2="0%" y2="100%">
            <stop offset="0%" stopColor="#722ed1" />
            <stop offset="100%" stopColor="#1677ff" />
          </linearGradient>
          <filter id="twinGlow" x="-30%" y="-30%" width="160%" height="160%">
            <feGaussianBlur stdDeviation="1.5" result="blur" />
            <feComposite in="SourceGraphic" in2="blur" operator="over" />
          </filter>
        </defs>

        {/* 外层轨道：虚线环 + 巡航节点 */}
        <g className="twin-orbit-outer">
          <circle
            cx="24"
            cy="24"
            r="19"
            stroke="url(#twinGrad1)"
            strokeWidth="1.5"
            strokeDasharray="4 5"
            strokeOpacity="0.55"
          />
          <circle cx="24" cy="5" r="2.5" fill="#13c2c2" filter="url(#twinGlow)" />
          <circle cx="24" cy="43" r="2" fill="#1677ff" />
        </g>

        {/* 内层反向轨道：拓扑环 + 孪生感知点 */}
        <g className="twin-orbit-inner">
          <circle
            cx="24"
            cy="24"
            r="12.5"
            stroke="url(#twinGrad2)"
            strokeWidth="1.2"
            strokeDasharray="7 4"
            strokeOpacity="0.75"
          />
          <circle cx="11.5" cy="24" r="2" fill="#722ed1" filter="url(#twinGlow)" />
          <circle cx="36.5" cy="24" r="2" fill="#13c2c2" filter="url(#twinGlow)" />
        </g>

        {/* 中心数字孪生核心：发光多边形 + 脉冲微星 */}
        <g className="twin-core">
          <polygon
            points="24,16 31,24 24,32 17,24"
            fill="url(#twinGrad1)"
            opacity="0.85"
          />
          <circle cx="24" cy="24" r="3.2" fill="#ffffff" filter="url(#twinGlow)" />
        </g>
      </svg>
    </div>
  );
};
