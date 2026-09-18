import { useState, useEffect, useCallback } from 'react';
import './index.css';
import { Tag } from 'antd';
import {
  CloseOutlined,
  CompassOutlined,
  AlertOutlined,
  ThunderboltOutlined,
  BranchesOutlined,
  GlobalOutlined,
} from '@ant-design/icons';
import { fetchAllTopology } from '../../api/topology';
import type { TopologyNode, TopologyData } from '../../api/types';
import type { Incident } from '../../api/alert';

// 导入大屏专属模块
import { ScreenHeader, type ScreenTopNavKey } from './components/ScreenHeader';
import { ScreenFooter, type ScreenBottomNavKey } from './components/ScreenFooter';
import { NetworkStaticBar } from './components/NetworkStaticBar';
import { NetworkHealthChart } from './components/NetworkHealthChart';
import { AlarmTrendChart } from './components/AlarmTrendChart';
import { DeviceAlarmTop5 } from './components/DeviceAlarmTop5';
import { BandwidthUsageChart } from './components/BandwidthUsageChart';
import { DeviceStatusList, type DeviceItem } from './components/DeviceStatusList';
import { IncidentDrawer } from './components/IncidentDrawer';
import { RCADiagnosisModal } from './components/RCADiagnosisModal';
import { NetworkGlobe3D } from './components/NetworkGlobe3D';

export default function ScreenDashboard() {
  // 导航与维度状态
  const [activeTopNav, setActiveTopNav] = useState<ScreenTopNavKey>('global');
  const [activeBottomNav, setActiveBottomNav] = useState<ScreenBottomNavKey>('physical');

  // 拓扑数据与状态
  const [topoData, setTopoData] = useState<TopologyData>({ nodes: [], count: 0 });
  const [selectedNode, setSelectedNode] = useState<TopologyNode | null>(null);

  // 运维事件抽屉与 RCA 诊断弹窗
  const [incidentDrawerVisible, setIncidentDrawerVisible] = useState<boolean>(false);
  const [selectedIncidentForRCA, setSelectedIncidentForRCA] = useState<Incident | null>(null);
  const [rcaModalVisible, setRcaModalVisible] = useState<boolean>(false);
  const [rcaModalMode, setRcaModalMode] = useState<'diagnose' | 'view'>('diagnose');

  // 批量拉取全网拓扑节点与链路数据
  const loadTopology = useCallback(async () => {
    try {
      const data = await fetchAllTopology(['Device', 'Link'], 250);
      setTopoData(data || { nodes: [], count: 0 });
    } catch (err) {
      console.error('Failed to load topology for screen dashboard:', err);
    }
  }, []);

  useEffect(() => {
    loadTopology();
  }, [loadTopology]);

  // 顶部导航点击联动
  const handleTopNavChange = (key: ScreenTopNavKey) => {
    setActiveTopNav(key);
    if (key === 'operation') {
      setIncidentDrawerVisible(true);
    }
  };

  // 底部维度栏切换联动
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

  // 统计指标
  const deviceCount = topoData.nodes.filter(
    (n) => (n._labels as string[])?.includes('Device')
  ).length;

  return (
    <div className="screen-dashboard">
      {/* 1. 背景网格层 */}
      <div className="screen-bg-grid" />

      {/* 2. 主体覆盖容器 */}
      <div className="screen-overlay">
        {/* 顶部科技标题与时钟导航栏 */}
        <ScreenHeader
          activeTopNav={activeTopNav}
          onTopNavChange={handleTopNavChange}
        />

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
                  <span className="screen-card__title">全网数字孪生健康评估</span>
                </div>
                <span className="screen-card__extra" style={{ color: '#00ff88' }}>实时遥测</span>
              </div>
              <div className="screen-card__body">
                <NetworkHealthChart score={94.6} />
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
                  <span className="screen-card__title">24小时全网告警趋势</span>
                </div>
                <span className="screen-card__extra">动态监测</span>
              </div>
              <div className="screen-card__body">
                <AlarmTrendChart />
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
                  onSelectDevice={(name: string) => {
                    console.log('Selected alarm device:', name);
                  }}
                />
              </div>
            </div>
          </div>

          {/* 中间核心数字孪生视窗 (纯 3D 全景旋转数字地球态势) */}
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
                  total={deviceCount || 32}
                  online={Math.max(1, (deviceCount || 32) - 4)}
                  warn={3}
                  error={1}
                  offline={0}
                />
              </div>

              {/* 核心全景：纯净 3D 数字地球态势 */}
              <NetworkGlobe3D
                nodes={topoData.nodes}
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
                        <Tag color={String(selectedNode.status) === 'active' || String(selectedNode.status) === 'up' ? 'success' : 'error'}>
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
            {/* 带宽与综合资源利用率 */}
            <div className="screen-card">
              <div className="corner corner--tl" />
              <div className="corner corner--tr" />
              <div className="corner corner--bl" />
              <div className="corner corner--br" />
              <div className="screen-card__header">
                <div className="screen-card__title-wrap">
                  <BranchesOutlined className="screen-card__icon" />
                  <span className="screen-card__title">全网带宽与资源利用率</span>
                </div>
                <span className="screen-card__extra" style={{ color: '#00ff88' }}>实时遥测</span>
              </div>
              <div className="screen-card__body">
                <BandwidthUsageChart />
              </div>
            </div>

            {/* 设备运行状态矩阵列表 */}
            <div className="screen-card" style={{ flex: 1.4 }}>
              <div className="corner corner--tl" />
              <div className="corner corner--tr" />
              <div className="corner corner--bl" />
              <div className="corner corner--br" />
              <div className="screen-card__header">
                <div className="screen-card__title-wrap">
                  <GlobalOutlined className="screen-card__icon" />
                  <span className="screen-card__title">核心设备实时状态矩阵</span>
                </div>
                <span className="screen-card__extra" style={{ color: '#00ff88' }}>心跳正常</span>
              </div>
              <div className="screen-card__body">
                <DeviceStatusList
                  onSelectDevice={(device: DeviceItem) => {
                    console.log('Selected device from matrix:', device.name);
                  }}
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
        onClose={() => setIncidentDrawerVisible(false)}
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
