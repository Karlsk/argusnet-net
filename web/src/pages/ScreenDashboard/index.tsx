import { useState, useCallback, useMemo } from 'react';
import './index.css';
import { Tag } from 'antd';
import {
  CloseOutlined,
  CompassOutlined,
  AlertOutlined,
  ThunderboltOutlined,
  AimOutlined,
  RightOutlined,
  CheckCircleOutlined,
  FileTextOutlined,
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
import { NetworkMap3D, isIncidentMatchesDevice } from './components/NetworkMap3D';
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

  // 当前选中设备所关联的活跃事件列表
  const selectedNodeIncidents = useMemo(() => {
    if (!selectedNode) return [];
    const name = String(selectedNode.name || selectedNode.id || '');
    const uri = String(selectedNode.uri || '');
    return incidents.filter((inc) => isIncidentMatchesDevice(inc, name, uri));
  }, [selectedNode, incidents]);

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
                incidents={incidents}
                onSelectNode={handleSelectNode}
              />

              {/* 选中设备专属全景健康画像与靶向排障中心 */}
              {selectedNode && (
                <div
                  style={{
                    position: 'absolute',
                    bottom: 14,
                    right: 14,
                    width: 380,
                    maxHeight: 480,
                    background: 'rgba(8, 16, 34, 0.96)',
                    backdropFilter: 'blur(16px)',
                    border: '1px solid rgba(0, 240, 255, 0.45)',
                    borderRadius: 8,
                    boxShadow: '0 12px 40px rgba(0, 0, 0, 0.85), inset 0 0 20px rgba(0, 240, 255, 0.08)',
                    padding: 14,
                    zIndex: 45,
                    display: 'flex',
                    flexDirection: 'column',
                    gap: 10,
                  }}
                >
                  {/* 1. 头部标题与告警徽标 */}
                  <div
                    style={{
                      display: 'flex',
                      justifyContent: 'space-between',
                      alignItems: 'center',
                      borderBottom: '1px solid rgba(0, 240, 255, 0.2)',
                      paddingBottom: 8,
                    }}
                  >
                    <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                      <CompassOutlined style={{ color: '#00f0ff', fontSize: 16 }} />
                      <span
                        style={{
                          color: '#ffffff',
                          fontWeight: 700,
                          fontSize: 14,
                          letterSpacing: 0.5,
                          maxWidth: 190,
                          overflow: 'hidden',
                          textOverflow: 'ellipsis',
                          whiteSpace: 'nowrap',
                        }}
                        title={String(selectedNode.name || selectedNode.id)}
                      >
                        {String(selectedNode.name || selectedNode.id || '设备画像')}
                      </span>
                    </div>

                    <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                      {selectedNodeIncidents.length > 0 ? (
                        <span
                          style={{
                            background: '#fa8c16',
                            color: '#ffffff',
                            fontSize: 11,
                            fontWeight: 700,
                            padding: '2px 8px',
                            borderRadius: 10,
                            boxShadow: '0 0 8px rgba(250, 140, 22, 0.65)',
                          }}
                        >
                          近24H {selectedNodeIncidents.length} 起异常
                        </span>
                      ) : (
                        <span
                          style={{
                            background: 'rgba(0, 255, 136, 0.15)',
                            color: '#00ff88',
                            border: '1px solid rgba(0, 255, 136, 0.4)',
                            fontSize: 11,
                            padding: '1px 8px',
                            borderRadius: 10,
                          }}
                        >
                          近24H 运行平稳
                        </span>
                      )}
                      <button
                        onClick={() => setSelectedNode(null)}
                        style={{
                          background: 'none',
                          border: 'none',
                          color: 'rgba(255, 255, 255, 0.55)',
                          cursor: 'pointer',
                          padding: 2,
                        }}
                      >
                        <CloseOutlined />
                      </button>
                    </div>
                  </div>

                  {/* 2. 设备基础参数简表 */}
                  <div
                    style={{
                      display: 'grid',
                      gridTemplateColumns: '1fr 1fr',
                      gap: 6,
                      background: 'rgba(15, 26, 48, 0.6)',
                      padding: '8px 10px',
                      borderRadius: 6,
                      fontSize: 11.5,
                      border: '1px solid rgba(32, 160, 255, 0.15)',
                    }}
                  >
                    <div>
                      <span style={{ color: 'rgba(255, 255, 255, 0.45)' }}>管理 IP: </span>
                      <span style={{ color: '#00ff88', fontFamily: 'monospace' }}>
                        {String(selectedNode.ip || selectedNode.management_ip || '10.x.x.x')}
                      </span>
                    </div>
                    <div>
                      <span style={{ color: 'rgba(255, 255, 255, 0.45)' }}>厂商/型号: </span>
                      <span style={{ color: 'rgba(255, 255, 255, 0.85)' }}>
                        {String(selectedNode.vendor || 'Huawei')} / {String(selectedNode.model || 'NE40E')}
                      </span>
                    </div>
                    <div>
                      <span style={{ color: 'rgba(255, 255, 255, 0.45)' }}>角色类型: </span>
                      <span style={{ color: '#00f0ff' }}>
                        {String(selectedNode.device_type || '核心骨干路由器')}
                      </span>
                    </div>
                    <div>
                      <span style={{ color: 'rgba(255, 255, 255, 0.45)' }}>健康状态: </span>
                      <Tag
                        style={{ margin: 0, padding: '0 6px', fontSize: 10, lineHeight: '18px' }}
                        color={
                          selectedNodeIncidents.length > 0
                            ? 'warning'
                            : selectedNode.status === 'down' || selectedNode.status === 'error'
                            ? 'error'
                            : 'success'
                        }
                      >
                        {selectedNodeIncidents.length > 0
                          ? '告警中'
                          : String(selectedNode.status || 'NORMAL').toUpperCase()}
                      </Tag>
                    </div>
                  </div>

                  {/* 3. 关联事件与智能排障靶向区 */}
                  <div style={{ display: 'flex', flexDirection: 'column', gap: 6, flex: 1, minHeight: 0 }}>
                    <div
                      style={{
                        display: 'flex',
                        justifyContent: 'space-between',
                        alignItems: 'center',
                        fontSize: 11.5,
                        color: '#ffd591',
                        fontWeight: 600,
                      }}
                    >
                      <div style={{ display: 'flex', alignItems: 'center', gap: 5 }}>
                        <ThunderboltOutlined style={{ color: '#fa8c16' }} />
                        <span>关联事件与智能排障</span>
                      </div>
                      <span style={{ color: 'rgba(255, 255, 255, 0.45)', fontSize: 10.5 }}>
                        近24H记录 ({selectedNodeIncidents.length} 条)
                      </span>
                    </div>

                    <div
                      style={{
                        display: 'flex',
                        flexDirection: 'column',
                        gap: 6,
                        overflowY: 'auto',
                        maxHeight: 180,
                        paddingRight: 4,
                      }}
                    >
                      {selectedNodeIncidents.length === 0 ? (
                        <div
                          style={{
                            display: 'flex',
                            flexDirection: 'column',
                            alignItems: 'center',
                            justifyContent: 'center',
                            padding: '18px 0',
                            gap: 6,
                            color: 'rgba(255, 255, 255, 0.45)',
                            background: 'rgba(15, 26, 48, 0.35)',
                            borderRadius: 6,
                          }}
                        >
                          <CheckCircleOutlined style={{ color: '#00ff88', fontSize: 20 }} />
                          <span style={{ fontSize: 11.5 }}>当前设备运行良好，近24小时内无活跃异常事件</span>
                        </div>
                      ) : (
                        selectedNodeIncidents.map((inc) => {
                          const isCritical = inc.severity === 'critical' || inc.severity === 'major';
                          return (
                            <div
                              key={inc.id}
                              style={{
                                background: 'rgba(15, 26, 48, 0.75)',
                                border: isCritical
                                  ? '1px solid rgba(255, 77, 79, 0.35)'
                                  : '1px solid rgba(250, 140, 22, 0.35)',
                                borderRadius: 6,
                                padding: '8px 10px',
                                display: 'flex',
                                flexDirection: 'column',
                                gap: 6,
                              }}
                            >
                              <div
                                style={{
                                  display: 'flex',
                                  justifyContent: 'space-between',
                                  alignItems: 'center',
                                }}
                              >
                                <Tag
                                  color={isCritical ? 'error' : 'warning'}
                                  style={{ margin: 0, padding: '0 6px', fontSize: 10.5, lineHeight: '18px' }}
                                >
                                  {inc.severity === 'critical'
                                    ? '紧急'
                                    : inc.severity === 'major'
                                    ? '主要'
                                    : '告警'}
                                </Tag>
                                <span style={{ fontSize: 10.5, color: 'rgba(255, 255, 255, 0.45)' }}>
                                  {inc.created_at ? inc.created_at.slice(11, 19) : '--:--'}
                                </span>
                              </div>

                              <div
                                style={{
                                  color: '#ffffff',
                                  fontSize: 11.5,
                                  fontWeight: 600,
                                  lineHeight: 1.4,
                                }}
                              >
                                {inc.title || '检测到网络异常波动'}
                              </div>

                              {/* 操作按钮栏 */}
                              <div style={{ display: 'flex', gap: 6, marginTop: 2 }}>
                                <button
                                  onClick={() => handleStartRCA(inc)}
                                  style={{
                                    flex: 1,
                                    background:
                                      'linear-gradient(135deg, rgba(250, 140, 22, 0.3) 0%, rgba(255, 77, 79, 0.3) 100%)',
                                    border: '1px solid rgba(250, 140, 22, 0.65)',
                                    color: '#ffd591',
                                    padding: '4px 8px',
                                    borderRadius: 4,
                                    fontSize: 11,
                                    fontWeight: 600,
                                    cursor: 'pointer',
                                    display: 'flex',
                                    alignItems: 'center',
                                    justifyContent: 'center',
                                    gap: 4,
                                  }}
                                >
                                  <ThunderboltOutlined style={{ color: '#fa8c16' }} />
                                  智能排障
                                </button>
                                {Boolean(inc.has_rca_report) && (
                                  <button
                                    onClick={() => handleViewReport(inc)}
                                    style={{
                                      background: 'rgba(32, 160, 255, 0.2)',
                                      border: '1px solid rgba(32, 160, 255, 0.5)',
                                      color: '#91d5ff',
                                      padding: '4px 8px',
                                      borderRadius: 4,
                                      fontSize: 11,
                                      fontWeight: 600,
                                      cursor: 'pointer',
                                      display: 'flex',
                                      alignItems: 'center',
                                      gap: 4,
                                    }}
                                  >
                                    <FileTextOutlined style={{ color: '#20a0ff' }} />
                                    SOP报告
                                  </button>
                                )}
                              </div>
                            </div>
                          );
                        })
                      )}
                    </div>
                  </div>

                  {/* 4. 底栏快捷入口 */}
                  <div
                    style={{
                      borderTop: '1px solid rgba(255, 255, 255, 0.08)',
                      paddingTop: 6,
                      display: 'flex',
                      justifyContent: 'flex-end',
                    }}
                  >
                    <button
                      onClick={() => setIncidentDrawerVisible(true)}
                      style={{
                        background: 'none',
                        border: 'none',
                        color: 'rgba(255, 213, 145, 0.8)',
                        fontSize: 11,
                        cursor: 'pointer',
                        display: 'flex',
                        alignItems: 'center',
                        gap: 4,
                      }}
                    >
                      前往事件中心全览 <RightOutlined style={{ fontSize: 9 }} />
                    </button>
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
                <div className="screen-card__title-wrap" style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                  <ThunderboltOutlined className="screen-card__icon" style={{ color: '#fa8c16' }} />
                  <span className="screen-card__title">实时排障动态</span>
                  <span
                    style={{
                      fontSize: 10.5,
                      color: '#00f0ff',
                      background: 'rgba(0, 240, 255, 0.12)',
                      border: '1px solid rgba(0, 240, 255, 0.3)',
                      padding: '0 6px',
                      borderRadius: 4,
                      lineHeight: '16px',
                      fontWeight: 600,
                    }}
                  >
                    近24小时
                  </span>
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
