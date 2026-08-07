import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { ConfigProvider, theme } from 'antd';
import zhCN from 'antd/locale/zh_CN';
import App from './App';
import { ThemeProvider, useTheme } from './hooks/useTheme';
import './styles/index.css';

const darkTokens = {
  colorPrimary: '#1677ff',
  colorBgContainer: '#111827',
  colorBgElevated: '#1a2332',
  colorBorder: 'rgba(255,255,255,0.06)',
  colorText: '#e8eaed',
  colorTextSecondary: '#9ca3af',
  borderRadius: 8,
  fontFamily:
    "'Inter', -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif",
};

const lightTokens = {
  colorPrimary: '#1677ff',
  borderRadius: 8,
  fontFamily:
    "'Inter', -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif",
};

const sharedComponents = {
  Card: {
    colorBgContainer: 'var(--bg-elevated)',
  },
};

function ThemeWrapper() {
  const { resolvedMode } = useTheme();

  // 同步 data-theme 到 <html>，供 CSS 变量切换
  document.documentElement.dataset.theme = resolvedMode;

  const isDark = resolvedMode === 'dark';

  return (
    <ConfigProvider
      locale={zhCN}
      theme={{
        algorithm: isDark ? theme.darkAlgorithm : theme.defaultAlgorithm,
        token: isDark ? darkTokens : lightTokens,
        components: {
          Layout: {
            siderBg: isDark ? '#111827' : '#ffffff',
            headerBg: isDark ? '#111827' : '#ffffff',
            bodyBg: isDark ? '#0a0e1a' : '#f5f7fa',
          },
          Menu: isDark
            ? {
                darkItemBg: 'transparent',
                darkSubMenuItemBg: 'transparent',
                darkItemSelectedBg: 'rgba(22, 119, 255, 0.15)',
                darkItemColor: '#9ca3af',
                darkItemSelectedColor: '#1677ff',
              }
            : {
                itemBg: 'transparent',
                subMenuItemBg: 'transparent',
                itemSelectedBg: 'rgba(22, 119, 255, 0.08)',
                itemColor: '#6b7280',
                itemSelectedColor: '#1677ff',
              },
          Table: {
            headerBg: isDark ? '#1a2332' : '#fafafa',
            rowHoverBg: 'rgba(22, 119, 255, 0.06)',
          },
          ...sharedComponents,
          Modal: {
            contentBg: isDark ? '#111827' : '#ffffff',
            headerBg: isDark ? '#111827' : '#ffffff',
          },
          Drawer: {
            colorBgElevated: isDark ? '#111827' : '#ffffff',
          },
          Input: {
            colorBgContainer: isDark ? '#1a2332' : '#ffffff',
          },
          Select: {
            colorBgContainer: isDark ? '#1a2332' : '#ffffff',
          },
          InputNumber: {
            colorBgContainer: isDark ? '#1a2332' : '#ffffff',
          },
        },
      }}
    >
      <App />
    </ConfigProvider>
  );
}

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <ThemeProvider>
      <ThemeWrapper />
    </ThemeProvider>
  </StrictMode>
);
