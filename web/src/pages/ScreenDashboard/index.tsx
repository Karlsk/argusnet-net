import { useState, useCallback } from 'react';
import './index.css';
import { Tag } from 'antd';
import {
  CloseOutlined,
  CompassOutlined,
  AlertOutlined,
  ThunderboltOutlined,
  AimOutlined,
  RightOutlined,
} from '@ant-design/icons';
import type { TopologyNode } from '../../api/types';
import type { Incident } from '../../api/alert';

// 导入大屏专属模块与实时数据编排
import { ScreenHeader } from './components/ScreenHeader';
import { ScreenFooter, type ScreenBottomNavKey } from './components/ScreenFooter';
import { NetworkStaticBar } from './components/NetworkStaticBar';
import { NetworkHealthChart } from './components/NetworkHealthChart';
import { AlarmTrendChart } from './components/AlarmTrendChart';
import { DeviceAlarmTop5 } from './components/DeviceAlarmTop5';
import { RCAMetricsCard } from './components/RCAMetricsCard';
import { LiveIncidentStream } from './components/LiveIncidentStream';
import { IncidentDrawer } from './components/IncidentDrawer';
import { RCADiagnosisModal } from './components/RCADiagnosisModal';
import { NetworkMap3D } from './components/NetworkMap3D';
import { useScreenData } from './hooks/useScreenData';

export default function ScreenDashboard() {
  // 底部视图维度状态 (物理 / 逻辑)
  const [activeBottomNav, setActiveBottomNav] = useState<ScreenBottomNavKey>('physical');

  // 大屏统一真实数据编排
  const {
    staticBarData,
    healthData,
    trendData,
    alarmTop5,
    rawNodes,
    filteredNodes,
    incidents,
    incidentStats,
    rcaStats,
    refresh,
  } = useScreenData(activeBottomNav);

  // 当前在沙盘中选中的设备节点
  const [selectedNode, setSelectedNode] = useState<TopologyNode | null>(null);

  // 运维事件抽屉与 RCA 诊断弹窗
  const [incidentDrawerVisible, setIncidentDrawerVisible] = useState<boolean>(false);
  const [selectedIncidentForRCA, setSelectedIncidentForRCA] = useState<Incident | null>(null);
  const [rcaModalVisible, setRcaModalVisible] = useState<boolean>(false);
  const [rcaModalMode, setRcaModalMode] = useState<'diagnose' | 'view'>('diagnose');

  // 底部维度栏切换联动 (物理 / 逻辑)
  const handleBottomNavChange = (key: ScreenBottomNavKey) => {
    setActiveBottomNav(key);
  };

  // 发起流式 RCA 智能排障
  const handleStartRCA = (incident: Incident) => {
    setSelectedIncidentForRCA(incident);
    setRcaModalMode('diagnose');
    setRcaModalVisible(true);
  };

  // 查看已归档的 RCA 历史报告
  const handleViewReport = (incident: Incident) => {
    setSelectedIncidentForRCA(incident);
    setRcaModalMode('view');
    setRcaModalVisible(true);
  };

  // 稳定节点点击选择回调，杜绝内联函数导致 3D 组件无效重绘
  const handleSelectNode = useCallback((node: TopologyNode) => {
    setSelectedNode(node);
  }, []);

  // 根据设备名（例如从 TOP5 或设备矩阵）联动聚焦沙盘并选中
  const handleSelectDeviceByName = useCallback((name: string) => {
    const clean = name.trim().toUpperCase();
    const match = rawNodes.find((n) => {
      const nName = String(n.name || n.id || '').toUpperCase();
      const nUri = String(n.uri || '').toUpperCase();
      return nName === clean || nName.includes(clean) || nUri.endsWith(`/${clean}`) || nUri.includes(clean);
    });

    if (match) {
      setSelectedNode(match);
    } else {
      // 构造临时展示卡片
      setSelectedNode({
        id: name,
        name,
        uri: `topology://device/${name}`,
        status: 'error',
      });
    }
  }, [rawNodes]);

  return (
    <div className="screen-dashboard">
      {/* 1. 背景网格层 */}
      <div className="screen-bg-grid" />

      {/* 2. 主体覆盖容器 */}
      <div className="screen-overlay">
        {/* 顶部科技标题与指挥监控控制台 */}
        <ScreenHeader />

        {/* 主体三栏布局 */}
        <div className="screen-body">
          {/* 左翼仪表组 (固定 370px) */}
          <div className="screen-side-panel">
            {/* 全网健康度环形仪表 */}
            <div className="screen-card">
              <div className="corner corner--tl" />
              <div className="corner corner--tr" />
              <div className="corner corner--bl" />
              <div className="corner corner--br" />
              <div className="screen-card__header">
                <div className="screen-card__title-wrap">
                  <CompassOutlined className="screen-card__icon" />
                  <span className="screen-card__title">健康评估</span>
                </div>
                <span className="screen-card__extra" style={{ color: '#00ff88' }}>实时评估</span>
              </div>
              <div className="screen-card__body">
                <NetworkHealthChart
                  score={healthData.score}
                  normalCount={healthData.normalCount}
                  warnCount={healthData.warnCount}
                  errorCount={healthData.errorCount}
                />
              </div>
            </div>

            {/* 24H 告警时序波形图 */}
            <div className="screen-card">
              <div className="corner corner--tl" />
              <div className="corner corner--tr" />
              <div className="corner corner--bl" />
              <div className="corner corner--br" />
              <div className="screen-card__header">
                <div className="screen-card__title-wrap">
                  <AlertOutlined className="screen-card__icon" />
                  <span className="screen-card__title">24小时全网告警事件趋势</span>
                </div>
                <span className="screen-card__extra">
                  {incidentStats.critical_count > 0 ? `累计 ${incidentStats.critical_count} 异常事件` : '动态监测'}
                </span>
              </div>
              <div className="screen-card__body">
                <AlarmTrendChart data={trendData} />
              </div>
            </div>

            {/* 今日告警高频 TOP5 */}
            <div className="screen-card" style={{ flex: 1.15 }}>
              <div className="corner corner--tl" />
              <div className="corner corner--tr" />
              <div className="corner corner--bl" />
              <div className="corner corner--br" />
              <div className="screen-card__header">
                <div className="screen-card__title-wrap">
                  <ThunderboltOutlined className="screen-card__icon" />
                  <span className="screen-card__title">告警高频设备 TOP 5</span>
                </div>
                <span className="screen-card__extra" style={{ color: '#fa8c16' }}>重点关注</span>
              </div>
              <div className="screen-card__body">
                <DeviceAlarmTop5
                  items={alarmTop5}
                  onSelectDevice={handleSelectDeviceByName}
                />
              </div>
            </div>
          </div>

          {/* 中间核心数字孪生视窗 (2D 态势地图) */}
          <div className="screen-center-area">
            <div className="screen-center-canvas">
              {/* 中间上方居中微型统计胶囊 */}
              <div
                style={{
                  position: 'absolute',
                  top: 12,
                  left: '50%',
                  transform: 'translateX(-50%)',
                  zIndex: 25,
                  pointerEvents: 'auto',
                }}
              >
                <NetworkStaticBar
                  total={staticBarData.total}
                  online={staticBarData.online}
                  warn={staticBarData.warn}
                  error={staticBarData.error}
                  offline={staticBarData.offline}
                />
              </div>

              {/* 核心全景：3D 科技倾斜立体沙盘态势 */}
              <NetworkMap3D
                nodes={filteredNodes}
                onSelectNode={handleSelectNode}
              />

              {/* 选中节点详情半透明悬浮卡片 */}
              {selectedNode && (
                <div
                  style={{
                    position: 'absolute',
                    bottom: 14,
                    right: 14,
                    width: 310,
                    maxHeight: 260,
                    background: 'rgba(10, 18, 36, 0.94)',
                    backdropFilter: 'blur(14px)',
                    border: '1px solid rgba(32, 160, 255, 0.4)',
                    borderRadius: 6,
                    boxShadow: '0 8px 30px rgba(0, 0, 0, 0.7)',
                    padding: 14,
                    zIndex: 45,
                    overflowY: 'auto',
                  }}
                >
                  <div
                    style={{
                      display: 'flex',
                      justifyContent: 'space-between',
                      alignItems: 'center',
                      marginBottom: 10,
                      borderBottom: '1px solid rgba(32, 160, 255, 0.2)',
                      paddingBottom: 6,
                    }}
                  >
                    <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                      <CompassOutlined style={{ color: '#20a0ff' }} />
                      <span style={{ color: '#fff', fontWeight: 600, fontSize: 13 }}>
                        {String(selectedNode.name || selectedNode.id || '节点属性')}
                      </span>
                    </div>
                    <button
                      onClick={() => setSelectedNode(null)}
                      style={{
                        background: 'none',
                        border: 'none',
                        color: 'rgba(255, 255, 255, 0.5)',
                        cursor: 'pointer',
                      }}
                    >
                      <CloseOutlined />
                    </button>
                  </div>

                  <div style={{ fontSize: 12, color: 'rgba(255, 255, 255, 0.75)', display: 'flex', flexDirection: 'column', gap: 6 }}>
                    <div>
                      <span style={{ color: 'rgba(255, 255, 255, 0.45)' }}>实体 URI: </span>
                      <span style={{ color: '#20a0ff', fontFamily: 'monospace' }}>
                        {String(selectedNode.uri || selectedNode.id || '-')}
                      </span>
                    </div>
                    {Boolean(selectedNode.ip) && (
                      <div>
                        <span style={{ color: 'rgba(255, 255, 255, 0.45)' }}>管理 IP: </span>
                        <span style={{ color: '#00ff88', fontFamily: 'monospace' }}>
                          {String(selectedNode.ip)}
                        </span>
                      </div>
                    )}
                    {Boolean(selectedNode.status) && (
                      <div>
                        <span style={{ color: 'rgba(255, 255, 255, 0.45)' }}>状态: </span>
                        <Tag color={String(selectedNode.status) === 'active' || String(selectedNode.status) === 'up' || String(selectedNode.status) === 'normal' ? 'success' : 'error'}>
                          {String(selectedNode.status).toUpperCase()}
                        </Tag>
                      </div>
                    )}
                    {Boolean(selectedNode.vendor) && (
                      <div>
                        <span style={{ color: 'rgba(255, 255, 255, 0.45)' }}>厂商/型号: </span>
                        <span>{String(selectedNode.vendor)} / {String(selectedNode.model || '-')}</span>
                      </div>
                    )}
                  </div>
                </div>
              )}
            </div>
          </div>

          {/* 右翼仪表组 (固定 370px) */}
          <div className="screen-side-panel">
            {/* RCA 智能排障与根因分析成效 */}
            <div className="screen-card">
              <div className="corner corner--tl" />
              <div className="corner corner--tr" />
              <div className="corner corner--bl" />
              <div className="corner corner--br" />
              <div className="screen-card__header">
                <div className="screen-card__title-wrap">
                  <AimOutlined className="screen-card__icon" />
                  <span className="screen-card__title">RCA 智能排障与根因分析</span>
                </div>
                <span className="screen-card__extra" style={{ color: '#00ff88' }}>自主诊断</span>
              </div>
              <div className="screen-card__body">
                <RCAMetricsCard stats={rcaStats} />
              </div>
            </div>

            {/* 实时排障动态与故障流水 */}
            <div className="screen-card" style={{ flex: 1.4 }}>
              <div className="corner corner--tl" />
              <div className="corner corner--tr" />
              <div className="corner corner--bl" />
              <div className="corner corner--br" />
              <div className="screen-card__header">
                <div className="screen-card__title-wrap">
                  <ThunderboltOutlined className="screen-card__icon" style={{ color: '#fa8c16' }} />
                  <span className="screen-card__title">实时排障动态与故障流水</span>
                </div>
                <div
                  onClick={() => setIncidentDrawerVisible(true)}
                  style={{
                    cursor: 'pointer',
                    display: 'flex',
                    alignItems: 'center',
                    gap: 6,
                    padding: '2px 9px',
                    borderRadius: 14,
                    background: 'linear-gradient(135deg, rgba(250, 140, 22, 0.18) 0%, rgba(32, 160, 255, 0.1) 100%)',
                    border: '1px solid rgba(250, 140, 22, 0.45)',
                    boxShadow: '0 0 10px rgba(250, 140, 22, 0.25)',
                    transition: 'all 0.25s cubic-bezier(0.4, 0, 0.2, 1)',
                  }}
                  onMouseEnter={(e) => {
                    e.currentTarget.style.borderColor = '#fa8c16';
                    e.currentTarget.style.boxShadow = '0 0 16px rgba(250, 140, 22, 0.55)';
                    e.currentTarget.style.transform = 'translateY(-1px)';
                  }}
                  onMouseLeave={(e) => {
                    e.currentTarget.style.borderColor = 'rgba(250, 140, 22, 0.45)';
                    e.currentTarget.style.boxShadow = '0 0 10px rgba(250, 140, 22, 0.25)';
                    e.currentTarget.style.transform = 'none';
                  }}
                  title="点击展开全网运维事件中心与流式排障"
                >
                  <ThunderboltOutlined style={{ color: '#fa8c16', fontSize: 11 }} />
                  <span style={{ fontSize: 11.5, fontWeight: 700, color: '#ffd591', letterSpacing: 0.5 }}>
                    事件中心
                  </span>
                  <span
                    style={{
                      background: incidents.length > 0 ? '#fa8c16' : 'rgba(32, 160, 255, 0.3)',
                      color: '#ffffff',
                      fontSize: 10,
                      fontWeight: 800,
                      padding: '0 5px',
                      borderRadius: 8,
                      lineHeight: '15px',
                      boxShadow: incidents.length > 0 ? '0 0 6px rgba(250, 140, 22, 0.7)' : 'none',
                    }}
                  >
                    {incidents.length}
                  </span>
                  <RightOutlined style={{ fontSize: 9, color: 'rgba(255, 213, 145, 0.75)' }} />
                </div>
              </div>
              <div className="screen-card__body">
                <LiveIncidentStream
                  incidents={incidents}
                  onStartRCA={handleStartRCA}
                  onViewReport={handleViewReport}
                  onSelectDevice={handleSelectDeviceByName}
                />
              </div>
            </div>
          </div>
        </div>
      </div>

      {/* 3. 底部视图维度切换器 */}
      <ScreenFooter
        activeBottomNav={activeBottomNav}
        onBottomNavChange={handleBottomNavChange}
      />

      {/* 4. 运维管理事件中心抽屉 */}
      <IncidentDrawer
        visible={incidentDrawerVisible}
        onClose={() => {
          setIncidentDrawerVisible(false);
          refresh();
        }}
        onStartRCA={handleStartRCA}
        onViewReport={handleViewReport}
      />

      {/* 5. 流式 RCA 智能排障弹窗 */}
      <RCADiagnosisModal
        visible={rcaModalVisible}
        incident={selectedIncidentForRCA}
        mode={rcaModalMode}
        onClose={() => setRcaModalVisible(false)}
      />
    </div>
  );
}
