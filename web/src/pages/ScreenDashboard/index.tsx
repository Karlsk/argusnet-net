import { useState, useCallback, useMemo } from 'react';
import './index.css';
import { Tag } from 'antd';
import {
  CloseOutlined,
  CompassOutlined,
  AlertOutlined,
  ThunderboltOutlined,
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
    runningRCAIncidentIds,
    refresh,
  } = useScreenData(activeBottomNav);

  // 当前在沙盘中选中的设备节点
  const [selectedNode, setSelectedNode] = useState<TopologyNode | null>(null);

  // 运维事件抽屉与 RCA 诊断弹窗
  const [incidentDrawerVisible, setIncidentDrawerVisible] = useState<boolean>(false);
  const [selectedIncidentForRCA, setSelectedIncidentForRCA] = useState<Incident | null>(null);
  const [rcaModalVisible, setRcaModalVisible] = useState<boolean>(false);
  const [rcaModalMode, setRcaModalMode] = useState<'diagnose' | 'view'>('diagnose');

  // 将用户尚未轮询到的新发起 RCA 事件储存在此，与后端指标共同构成“正在诊断”集合
  // 注意：查看历史报告不会向此集合写入，所以不会误触发雷达波效果
  const [optimisticRunningIds, setOptimisticRunningIds] = useState<Set<string>>(new Set());

  // 合并后端真实状态 + 乐观状态，作为地图光效与卡片状态的唯一信源
  const effectiveRunningIds = useMemo(() => {
    if (optimisticRunningIds.size === 0) return runningRCAIncidentIds;
    const merged = new Set(runningRCAIncidentIds);
    optimisticRunningIds.forEach((id) => merged.add(id));
    return merged;
  }, [runningRCAIncidentIds, optimisticRunningIds]);

  // 底部维度栏切换联动 (物理 / 逻辑)
  const handleBottomNavChange = (key: ScreenBottomNavKey) => {
    setActiveBottomNav(key);
  };

  // 发起流式 RCA 智能排障 或 查看正在执行中的推演进度
  const handleStartRCA = (incident: Incident) => {
    setSelectedIncidentForRCA(incident);
    // 关键判断：如果该事件已经在排障运行中（如事件中心已发起，或沙盘节点正在推演）
    // 此时用户意图是“查看推演进度”，必须设为 'view' (force=false)，后端会自动附着到既有 Worker 续接进度，绝不重启！
    // 只有在空闲状态下，才设为 'diagnose' (force=true) 启动全新排查推演。
    const isAlreadyRunning = effectiveRunningIds.has(incident.id);
    setRcaModalMode(isAlreadyRunning ? 'view' : 'diagnose');
    setRcaModalVisible(true);
    if (!isAlreadyRunning) {
      // 乐观更新：立即展示雷达波效果，不等待 30秒轮询
      setOptimisticRunningIds((prev) => {
        const next = new Set(Array.from(prev));
        next.add(incident.id);
        return next;
      });
    }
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
    const rawName = String((selectedNode as any)?.rawName || '');
    const uri = String(selectedNode.uri || '');
    return incidents
      .filter(
        (inc) =>
          isIncidentMatchesDevice(inc, name, uri) ||
          (rawName && isIncidentMatchesDevice(inc, rawName, uri))
      )
      .sort((a, b) => {
        const ta = new Date(a.updated_at || a.created_at || 0).getTime();
        const tb = new Date(b.updated_at || b.created_at || 0).getTime();
        return tb - ta;
      });
  }, [selectedNode, incidents]);

  // 当前选中设备是否正在处于 RCA 智能推演排障中
  const isSelectedNodeDiagnosing = useMemo(() => {
    if (!selectedNode || effectiveRunningIds.size === 0) return false;
    const name = String(selectedNode.name || selectedNode.id || '');
    const rawName = String((selectedNode as any)?.rawName || '');
    const uri = String(selectedNode.uri || '');
    // 检查 selectedNode 对应的任意事件是否在 effectiveRunningIds 中
    return (
      selectedNodeIncidents.some((inc) => effectiveRunningIds.has(inc.id)) ||
      incidents.some(
        (inc) =>
          effectiveRunningIds.has(inc.id) &&
          (isIncidentMatchesDevice(inc, name, uri) || (rawName && isIncidentMatchesDevice(inc, rawName, uri)))
      )
    );
  }, [selectedNode, effectiveRunningIds, selectedNodeIncidents, incidents]);

  // 当前选中设备对应的正在运行的 RCA 事件（用于“查看进度”按钮的跳转）
  const activeDiagnosingIncidentForNode = useMemo(() => {
    if (!isSelectedNodeDiagnosing) return null;
    return (
      selectedNodeIncidents.find((inc) => effectiveRunningIds.has(inc.id)) ||
      incidents.find((inc) => {
        if (!effectiveRunningIds.has(inc.id)) return false;
        const name = String(selectedNode?.name || selectedNode?.id || '');
        const rawName = String((selectedNode as any)?.rawName || '');
        const uri = String(selectedNode?.uri || '');
        return isIncidentMatchesDevice(inc, name, uri) || (rawName && isIncidentMatchesDevice(inc, rawName, uri));
      }) ||
      null
    );
  }, [isSelectedNodeDiagnosing, selectedNodeIncidents, effectiveRunningIds, incidents, selectedNode]);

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
                runningIncidentIds={effectiveRunningIds}
                selectedNode={selectedNode}
                isLogicalMode={activeBottomNav === 'logical'}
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
                    border: isSelectedNodeDiagnosing
                      ? '1px solid rgba(179, 127, 235, 0.75)'
                      : '1px solid rgba(0, 240, 255, 0.45)',
                    borderRadius: 8,
                    boxShadow: isSelectedNodeDiagnosing
                      ? '0 12px 40px rgba(0, 0, 0, 0.85), inset 0 0 20px rgba(179, 127, 235, 0.2)'
                      : '0 12px 40px rgba(0, 0, 0, 0.85), inset 0 0 20px rgba(0, 240, 255, 0.08)',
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
                      <CompassOutlined
                        style={{
                          color: isSelectedNodeDiagnosing ? '#b37feb' : '#00f0ff',
                          fontSize: 16,
                        }}
                      />
                      <span
                        style={{
                          color: '#ffffff',
                          fontWeight: 700,
                          fontSize: 14,
                          letterSpacing: 0.5,
                          maxWidth: 160,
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
                      {isSelectedNodeDiagnosing && (
                        <span
                          onClick={() => {
                            if (activeDiagnosingIncidentForNode) {
                              handleStartRCA(activeDiagnosingIncidentForNode);
                            }
                          }}
                          style={{
                            background: 'linear-gradient(90deg, #722ed1 0%, #13c2c2 100%)',
                            color: '#ffffff',
                            fontSize: 11,
                            fontWeight: 700,
                            padding: '2px 8px',
                            borderRadius: 10,
                            boxShadow: '0 0 10px rgba(179, 127, 235, 0.85)',
                            cursor: 'pointer',
                            display: 'flex',
                            alignItems: 'center',
                            gap: 4,
                          }}
                          title="点击查看正在执行的流式排障推演"
                        >
                          <ThunderboltOutlined spin /> AI 诊断中
                        </span>
                      )}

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
                          isSelectedNodeDiagnosing
                            ? 'purple'
                            : selectedNodeIncidents.length > 0
                            ? 'warning'
                            : selectedNode.status === 'down' || selectedNode.status === 'error'
                            ? 'error'
                            : 'success'
                        }
                      >
                        {isSelectedNodeDiagnosing
                          ? 'AI 诊断中'
                          : selectedNodeIncidents.length > 0
                          ? '告警中'
                          : String(selectedNode.status || 'NORMAL').toUpperCase()}
                      </Tag>
                    </div>
                  </div>

                  {/* 2.2 逻辑拓扑维度专属：业务通道提示 */}
                  {activeBottomNav === 'logical' && (
                    <div
                      style={{
                        background: 'rgba(114, 46, 209, 0.15)',
                        border: '1px solid rgba(179, 127, 235, 0.35)',
                        borderRadius: 6,
                        padding: '6px 10px',
                        display: 'flex',
                        alignItems: 'center',
                        justifyContent: 'space-between',
                        fontSize: 11.5,
                      }}
                    >
                      <span style={{ color: '#d3adf7', fontWeight: 600 }}>✦ 逻辑业务通道 (Overlay)</span>
                      <span style={{ color: '#00f0ff', fontSize: 11, fontFamily: 'monospace' }}>
                        已在沙盘高亮直达隧道
                      </span>
                    </div>
                  )}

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
                          const isIncDiagnosing = effectiveRunningIds.has(inc.id);

                          return (
                            <div
                              key={inc.id}
                              style={{
                                background: isIncDiagnosing
                                  ? 'rgba(40, 16, 72, 0.85)'
                                  : 'rgba(15, 26, 48, 0.75)',
                                border: isIncDiagnosing
                                  ? '1px solid rgba(179, 127, 235, 0.75)'
                                  : isCritical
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
                                  color={isIncDiagnosing ? 'purple' : isCritical ? 'error' : 'warning'}
                                  style={{ margin: 0, padding: '0 6px', fontSize: 10.5, lineHeight: '18px' }}
                                >
                                  {isIncDiagnosing
                                    ? 'AI 诊断中'
                                    : inc.severity === 'critical'
                                    ? '紧急'
                                    : inc.severity === 'major'
                                    ? '主要'
                                    : '告警'}
                                </Tag>
                                <span
                                  style={{ fontSize: 10.5, color: 'rgba(255, 255, 255, 0.45)' }}
                                  title={
                                    (inc.updated_at || inc.created_at)
                                      ? `最近更新: ${(inc.updated_at || inc.created_at).replace('T', ' ').slice(0, 19)}`
                                      : undefined
                                  }
                                >
                                  {(inc.updated_at || inc.created_at)
                                    ? (inc.updated_at || inc.created_at).slice(11, 19)
                                    : '--:--'}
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
                                {isIncDiagnosing ? (
                                  <button
                                    onClick={() => handleStartRCA(inc)}
                                    style={{
                                      flex: 1,
                                      background:
                                        'linear-gradient(135deg, rgba(114, 46, 209, 0.55) 0%, rgba(19, 194, 194, 0.55) 100%)',
                                      border: '1px solid rgba(179, 127, 235, 0.85)',
                                      color: '#ffffff',
                                      padding: '4px 8px',
                                      borderRadius: 4,
                                      fontSize: 11,
                                      fontWeight: 600,
                                      cursor: 'pointer',
                                      display: 'flex',
                                      alignItems: 'center',
                                      justifyContent: 'center',
                                      gap: 4,
                                      boxShadow: '0 0 10px rgba(179, 127, 235, 0.45)',
                                    }}
                                  >
                                    <ThunderboltOutlined spin style={{ color: '#00f0ff' }} />
                                    诊断推演中... (查看进度)
                                  </button>
                                ) : (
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
                                )}
                                {Boolean(inc.has_rca_report) && (
                                  <button
                                    onClick={() => handleViewReport(inc)}
                                    style={{
                                      flex: 1,
                                      background: 'rgba(0, 240, 255, 0.12)',
                                      border: '1px solid rgba(0, 240, 255, 0.45)',
                                      color: '#00f0ff',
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
                                    <FileTextOutlined style={{ color: '#00f0ff' }} />
                                    查看历史报告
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

          {/* 右翼监控组 (固定 370px) */}
          <div className="screen-side-panel">
            {/* RCA 根因排障成效卡片 */}
            <div className="screen-card">
              <div className="corner corner--tl" />
              <div className="corner corner--tr" />
              <div className="corner corner--bl" />
              <div className="corner corner--br" />
              <div className="screen-card__header">
                <div className="screen-card__title-wrap">
                  <ThunderboltOutlined className="screen-card__icon" />
                  <span className="screen-card__title">根因排障分析</span>
                </div>
                <span className="screen-card__extra" style={{ color: '#00f0ff' }}>
                  智能 SOP 推演
                </span>
              </div>
              <div className="screen-card__body">
                <RCAMetricsCard stats={rcaStats} />
              </div>
            </div>

            {/* 实时活跃事件流与智能推演入口 */}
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
                    近24小时 ({incidents.length})
                  </span>
                </div>
                <div
                  onClick={() => setIncidentDrawerVisible(true)}
                  style={{
                    cursor: 'pointer',
                    display: 'flex',
                    alignItems: 'center',
                    gap: 6,
                    padding: '3px 10px',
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
                  title="点击展开全网运维事件中心，查看历史与更多事件"
                >
                  <ThunderboltOutlined style={{ color: '#fa8c16', fontSize: 11 }} />
                  <span style={{ fontSize: 11.5, fontWeight: 700, color: '#ffd591', letterSpacing: 0.5 }}>
                    事件中心
                  </span>
                  <RightOutlined style={{ fontSize: 9, color: 'rgba(255, 213, 145, 0.75)' }} />
                </div>
              </div>
              <div className="screen-card__body">
                <LiveIncidentStream
                  incidents={incidents}
                  runningIncidentIds={effectiveRunningIds}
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
        onDiagnosingChange={(diagnosing, inc) => {
          if (!diagnosing) {
            // RCA 结束：仅当处于有效运行状态时，才从乐观集合移除该事件
            let hadRunning = false;
            if (inc) {
              setOptimisticRunningIds((prev) => {
                if (!prev.has(inc.id)) return prev;
                hadRunning = true;
                const next = new Set(prev);
                next.delete(inc.id);
                return next;
              });
            } else {
              setOptimisticRunningIds(new Set());
              hadRunning = true;
            }
            // 仅在真实诊断任务结束（而非只读查看报告）时，触发轻量刷新更新告警事件与指标（不重新拉取静态拓扑）
            if (rcaModalMode === 'diagnose' || hadRunning || (inc && effectiveRunningIds.has(inc.id))) {
              refresh(false);
            }
          } else if (inc) {
            // RCA 开始（含"重新诊断"路径）：确保 id 在乐观集合中
            setOptimisticRunningIds((prev) => {
              if (prev.has(inc.id)) return prev;
              const next = new Set(Array.from(prev));
              next.add(inc.id);
              return next;
            });
          }
        }}
      />
    </div>
  );
}
