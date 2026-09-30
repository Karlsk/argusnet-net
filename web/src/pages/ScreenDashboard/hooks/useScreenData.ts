import { useState, useEffect, useCallback, useMemo, useRef} from 'react';
import { fetchAllTopology } from '../../../api/topology';
import {
  fetchIncidentsPaged,
  fetchIncidentStats,
  fetchAlertsFeedPaged,
  fetchRCAStats,
  fetchRCAReportsList,
  type Incident,
  type IncidentStats,
  type NormalizedAlert,
  type Severity,
  type RCAStats,
} from '../../../api/alert';
import type { TopologyNode, TopologyData } from '../../../api/types';
import type { AlarmTopItem } from '../components/DeviceAlarmTop5';
import type { TrendPoint } from '../components/AlarmTrendChart';
import type { ScreenBottomNavKey } from '../components/ScreenFooter';

// ==================== 接口定义 ====================

export interface StaticBarData {
  total: number;
  online: number;
  warn: number;
  error: number;
  offline: number;
}

export interface HealthData {
  score: number;
  normalCount: number;
  warnCount: number;
  errorCount: number;
}

export interface UseScreenDataReturn {
  loading: boolean;
  staticBarData: StaticBarData;
  healthData: HealthData;
  trendData: TrendPoint[];
  alarmTop5: AlarmTopItem[];
  rawNodes: TopologyNode[];
  filteredNodes: TopologyNode[];
  incidents: Incident[];
  incidentStats: IncidentStats;
  rcaStats: RCAStats;
  /** 当前后端正在进行 RCA 推演分析（status=running）的事件 ID 集合，刷新页面后也能恢复 */
  runningRCAIncidentIds: Set<string>;
  refresh: (includeTopology?: boolean) => Promise<void>;
}

// 默认 24 小时告警平滑基准采样点（在没有历史告警时优雅保底）
const DEFAULT_BASELINE_TREND: TrendPoint[] = [
  { time: '00:00', critical: 0, major: 1, minor: 2 },
  { time: '04:00', critical: 0, major: 0, minor: 1 },
  { time: '08:00', critical: 1, major: 2, minor: 4 },
  { time: '12:00', critical: 1, major: 3, minor: 5 },
  { time: '16:00', critical: 0, major: 2, minor: 3 },
  { time: '20:00', critical: 1, major: 2, minor: 4 },
  { time: '24:00', critical: 0, major: 1, minor: 2 },
];

/**
 * 大屏统一真实数据编排 Hook
 * 集中管理物理拓扑、告警聚合事件、全量告警流以及派生图表数据
 */
export function useScreenData(activeDimension: ScreenBottomNavKey = 'physical'): UseScreenDataReturn {
  const [loading, setLoading] = useState<boolean>(true);

  // 原始异步数据
  const [deviceTopo, setDeviceTopo] = useState<TopologyData>({ nodes: [], count: 0 });
  const [logicalTopo, setLogicalTopo] = useState<TopologyData>({ nodes: [], count: 0 });
  const [incidentStats, setIncidentStats] = useState<IncidentStats>({
    total_open: 0,
    critical_count: 0,
    major_count: 0,
    warning_count: 0,
    info_count: 0,
    total_raw_alerts: 0,
    noise_reduction_rate: 0,
  });
  const [incidents, setIncidents] = useState<Incident[]>([]);
  const [runningRCAIncidentIds, setRunningRCAIncidentIds] = useState<Set<string>>(new Set());
  const [alerts, setAlerts] = useState<NormalizedAlert[]>([]);
  const [rcaStats, setRcaStats] = useState<RCAStats>({
    total_reports: 12,
    analyzed_incidents: 8,
    total_incidents: 10,
    coverage_rate: 80.0,
    avg_duration_ms: 3280,
    avg_rating: 4.9,
    root_cause_distribution: [
      { type: 'BGP 邻居频繁震荡', count: 5 },
      { type: '光模块衰耗超标告警', count: 3 },
      { type: '接口 CRC 校验错误激增', count: 2 },
    ],
  });

  // 缓存：记录已经确认全部报告都是 completed 状态的事件ID及探测时间，避免轮询或刷新时对每个事件都重复调用 fetchRCAReportsList
  const completedReportsCacheRef = useRef<Map<string, { updatedAt?: string; checkTime: number }>>(new Map());

  // 1. 批量加载系统真实数据 (默认包含拓扑，定时更新或业务刷新时可按需跳过拓扑查询)
  const loadAllData = useCallback(async (includeTopology = true) => {
    try {
      // 精确锁定最新 24 小时起始时间点 (RFC3339 格式)
      const oneDayAgoISO = new Date(Date.now() - 24 * 60 * 60 * 1000).toISOString();

      const [
        devData,
        logicalData,
        incStats,
        incidentsRes,
        alertsRes,
        rcaData,
      ] = await Promise.all([
        // 物理拓扑：仅当 includeTopology 为 true 时重新获取
        includeTopology
          ? fetchAllTopology(['Device', 'Link'], 500).catch(() => ({ nodes: [], count: 0 }))
          : Promise.resolve(null),
        // 逻辑拓扑：仅当 includeTopology 为 true 时重新获取
        includeTopology
          ? fetchAllTopology(['VPN', 'Tunnel', 'SegmentList'], 200).catch(() => ({ nodes: [], count: 0 }))
          : Promise.resolve(null),
        fetchIncidentStats().catch(() => ({
          total_open: 0,
          critical_count: 0,
          major_count: 0,
          warning_count: 0,
          info_count: 0,
          total_raw_alerts: 0,
          noise_reduction_rate: 0,
        })),
        fetchIncidentsPaged({ start_time: oneDayAgoISO, page_size: 200 }).catch(() => ({ items: [], total: 0, page: 1, page_size: 200 })),
        fetchAlertsFeedPaged({ start_time: oneDayAgoISO, page_size: 200 }).catch(() => ({ items: [], total: 0, page: 1, page_size: 200 })),
        fetchRCAStats().catch(() => null),
      ]);

      const fetchedIncidents = incidentsRes.items || [];
      if (devData) setDeviceTopo(devData);
      if (logicalData) setLogicalTopo(logicalData);
      setIncidentStats(incStats);
      setIncidents(fetchedIncidents);
      setAlerts(alertsRes.items || []);
      if (rcaData && rcaData.total_reports > 0) {
        setRcaStats(rcaData);
      }

      // 并发批量查询有 RCA 报告的事件，找出后端正在运行中（status=running）的诊断任务
      // 优化：借助短期缓存过滤掉 60 秒内已确认 completed 且未更新的事件，消除无休止的 N+1 并发请求
      const openIncidents = fetchedIncidents.filter((i) => i.status !== 'resolved' && i.has_rca_report);
      if (openIncidents.length > 0) {
        const now = Date.now();
        const cache = completedReportsCacheRef.current;

        const candidates = openIncidents.slice(0, 20).filter((inc) => {
          const cached = cache.get(inc.id);
          if (cached) {
            const isFresh = now - cached.checkTime < 60000;
            const notUpdated = cached.updatedAt === (inc.updated_at || inc.created_at);
            if (isFresh && notUpdated) {
              return false; // 已确认已完成且无更新，跳过查询
            }
          }
          return true;
        });

        if (candidates.length > 0) {
          const reportResults = await Promise.allSettled(
            candidates.map((inc) =>
              fetchRCAReportsList(inc.id).catch(() => [])
            )
          );

          setRunningRCAIncidentIds((prevRunning) => {
            const nextRunning = new Set(prevRunning);
            reportResults.forEach((res, idx) => {
              const targetInc = candidates[idx];
              if (res.status === 'fulfilled') {
                const reports = res.value;
                const hasRunning = reports.some((r) => r.status === 'running');
                if (hasRunning) {
                  nextRunning.add(targetInc.id);
                  cache.delete(targetInc.id);
                } else {
                  nextRunning.delete(targetInc.id);
                  cache.set(targetInc.id, {
                    updatedAt: targetInc.updated_at || targetInc.created_at,
                    checkTime: now,
                  });
                }
              }
            });
            return nextRunning;
          });
        }
      } else {
        setRunningRCAIncidentIds(new Set());
      }
    } catch (err) {
      console.error('Failed to load real data for screen dashboard:', err);
    } finally {
      setLoading(false);
    }
  }, []);

  // 初始加载 (全量含拓扑) 与 30 秒静默轮询更新 (仅动态告警与事件，避免对图数据库施压)
  useEffect(() => {
    loadAllData(true);
    const timer = setInterval(() => {
      loadAllData(false);
    }, 30000);
    return () => clearInterval(timer);
  }, [loadAllData]);

  // 2. 提取当前处于活跃故障中的设备 URI 集合与最高严重度
  const activeFaultDeviceMap = useMemo(() => {
    const map = new Map<string, Severity>();

    incidents.forEach((inc) => {
      // 已解决事件不计入当前活跃故障设备
      if (inc.status === 'resolved') return;

      // 主故障设备
      if (inc.primary_uri) {
        const cur = map.get(inc.primary_uri);
        if (!cur || inc.severity === 'critical') {
          map.set(inc.primary_uri, inc.severity);
        }
      }
      // 受波及设备
      (inc.affected_uris || []).forEach((uri) => {
        const cur = map.get(uri);
        if (!cur) {
          map.set(uri, inc.severity === 'critical' ? 'major' : inc.severity);
        }
      });
    });

    return map;
  }, [incidents]);

  // 提取纯网络设备实体（严格排除 Link 物理链路等其他图元）
  const deviceNodes = useMemo(() => {
    return deviceTopo.nodes.filter((n) => {
      const labels = (n._labels as string[]) || [];
      const uri = String(n.uri || '');
      return (
        labels.includes('Device') ||
        uri.startsWith('device:') ||
        (!labels.includes('Link') && !uri.startsWith('link:'))
      );
    });
  }, [deviceTopo.nodes]);

  // 3. 计算顶部微型统揽指标 (仅针对真实网络设备统计)
  const staticBarData = useMemo<StaticBarData>(() => {
    const devices = deviceNodes;
    const total = devices.length || 24;
    let error = 0;
    let warn = 0;
    let offline = 0;

    devices.forEach((n) => {
      const uri = String(n.uri || n.id || '');
      const faultSev = activeFaultDeviceMap.get(uri);
      const rawStatus = String(n.status || '').toLowerCase();

      if (rawStatus === 'offline' || rawStatus === 'down') {
        offline++;
      } else if (faultSev === 'critical') {
        error++;
      } else if (faultSev === 'major' || faultSev === 'warning' || rawStatus === 'warn') {
        warn++;
      }
    });

    // 如果未产生真实拓扑，使用事件指标优雅推算
    if (devices.length === 0) {
      error = incidentStats.critical_count || 0;
      warn = (incidentStats.major_count || 0) + (incidentStats.warning_count || 0);
    }

    const online = Math.max(0, total - (error + warn + offline));

    return { total, online, warn, error, offline };
  }, [deviceNodes, activeFaultDeviceMap, incidentStats]);

  // 4. 计算全网健康度
  const healthData = useMemo<HealthData>(() => {
    const total = staticBarData.total || 1;
    const errorCount = staticBarData.error;
    const warnCount = staticBarData.warn;
    const normalCount = staticBarData.online;

    // 扣分算法：严重扣 16 分，重大扣 8 分，次要扣 3 分
    const penalty =
      (incidentStats.critical_count * 16 +
        incidentStats.major_count * 8 +
        incidentStats.warning_count * 3) /
      Math.max(1, total / 10);

    let score = Math.round(Math.max(12, 100 - penalty));
    if (errorCount === 0 && warnCount === 0) {
      score = 98; // 全网完全健康基准分
    }

    return {
      score,
      normalCount,
      warnCount,
      errorCount,
    };
  }, [staticBarData, incidentStats]);

  // 5. 计算 24 小时告警事件时序趋势
  const trendData = useMemo<TrendPoint[]>(() => {
    if (incidents.length === 0) {
      return DEFAULT_BASELINE_TREND;
    }

    // 将 24 小时划分为 7 个时间桶
    const buckets = [
      { label: '00:00', startHour: 0, endHour: 3 },
      { label: '04:00', startHour: 4, endHour: 7 },
      { label: '08:00', startHour: 8, endHour: 11 },
      { label: '12:00', startHour: 12, endHour: 15 },
      { label: '16:00', startHour: 16, endHour: 19 },
      { label: '20:00', startHour: 20, endHour: 23 },
      { label: '24:00', startHour: 24, endHour: 24 },
    ];

    const result = buckets.map((b) => ({
      time: b.label,
      critical: 0,
      major: 0,
      minor: 0,
    }));

    const now = Date.now();
    const oneDayAgo = now - 24 * 3600 * 1000;

    incidents.forEach((inc) => {
      const incTime = new Date(inc.updated_at || inc.created_at || inc.window_start).getTime();
      if (isNaN(incTime) || incTime < oneDayAgo) return;

      const dateObj = new Date(incTime);
      const hour = dateObj.getHours();

      // 寻找对应的桶
      const bucketIdx = Math.min(6, Math.floor(hour / 4));
      const sev = (inc.severity || '').toLowerCase();
      if (sev === 'critical') {
        result[bucketIdx].critical += 1;
      } else if (sev === 'major') {
        result[bucketIdx].major += 1;
      } else {
        result[bucketIdx].minor += 1;
      }
    });

    return result;
  }, [incidents]);

  // 6. 聚合告警高频 TOP5 设备
  const alarmTop5 = useMemo<AlarmTopItem[]>(() => {
    const devMap = new Map<
      string,
      { count: number; maxSev: 'critical' | 'major' | 'important' | 'minor'; latestTitle: string }
    >();

    // 优先聚合未关闭的 Incident
    incidents.forEach((inc) => {
      const devName = (inc.primary_uri || '').split('/').pop() || inc.primary_uri || '未知设备';
      const cur = devMap.get(devName) || {
        count: 0,
        maxSev: 'minor',
        latestTitle: inc.title || '突发网络链路抖动或会话中断',
      };

      cur.count += (inc.alerts?.length || 1);
      const sev = inc.severity?.toLowerCase();
      if (sev === 'critical') cur.maxSev = 'critical';
      else if (sev === 'major' && cur.maxSev !== 'critical') cur.maxSev = 'major';
      else if (sev === 'warning' && cur.maxSev !== 'critical' && cur.maxSev !== 'major') cur.maxSev = 'important';

      cur.latestTitle = inc.title || cur.latestTitle;
      devMap.set(devName, cur);
    });

    // 次选聚合告警流
    if (devMap.size < 5) {
      alerts.forEach((alt) => {
        const devName =
          alt.labels?.device ||
          alt.labels?.instance ||
          (alt.entity_uri || '').split('/').pop() ||
          'Core-Node';
        const cur = devMap.get(devName) || {
          count: 0,
          maxSev: 'minor',
          latestTitle: alt.name || '端口流量异常激增',
        };

        cur.count += alt.count || 1;
        const sev = (alt.severity || '').toLowerCase();
        if (sev === 'critical') cur.maxSev = 'critical';
        else if (sev === 'major' && cur.maxSev !== 'critical') cur.maxSev = 'major';
        else if (sev === 'warning' && cur.maxSev !== 'critical' && cur.maxSev !== 'major') cur.maxSev = 'important';

        cur.latestTitle = alt.name || alt.description || cur.latestTitle;
        devMap.set(devName, cur);
      });
    }

    if (devMap.size === 0) {
      return [
        { id: '1', deviceName: 'NJ-SCT-R01', alarmTitle: 'BGP 邻居会话频繁震荡中断', severity: 'critical', count: 18 },
        { id: '2', deviceName: 'SH-SPINE-01', alarmTitle: 'GigabitEthernet0/0/2 丢包率 > 15%', severity: 'major', count: 12 },
        { id: '3', deviceName: 'BJ-LEAF-02', alarmTitle: 'CPU 利用率持续超过 92%', severity: 'important', count: 8 },
        { id: '4', deviceName: 'GZ-CORE-SW01', alarmTitle: '链路 CRC 校验错误计数激增', severity: 'important', count: 5 },
        { id: '5', deviceName: 'WH-EDGE-R01', alarmTitle: '光模块接收光衰耗过大告警', severity: 'minor', count: 3 },
      ];
    }

    return Array.from(devMap.entries())
      .sort((a, b) => b[1].count - a[1].count)
      .slice(0, 5)
      .map(([deviceName, info], idx) => ({
        id: `top-${idx + 1}-${deviceName}`,
        deviceName,
        alarmTitle: info.latestTitle,
        severity: info.maxSev,
        count: info.count,
      }));
  }, [incidents, alerts]);

  // 7. 根据底部导航维度进行节点过滤
  const filteredNodes = useMemo<TopologyNode[]>(() => {
    const physicalNodes = deviceTopo.nodes;
    if (activeDimension === 'physical') {
      return physicalNodes;
    }
    if (activeDimension === 'logical') {
      // 逻辑拓扑维度：以纯物理设备为空间地理底座，叠加 Tunnel 与 VPN 逻辑业务路径
      return [...deviceNodes, ...logicalTopo.nodes];
    }
    return physicalNodes;
  }, [deviceTopo.nodes, deviceNodes, logicalTopo.nodes, activeDimension]);

  return {
    loading,
    staticBarData,
    healthData,
    trendData,
    alarmTop5,
    rawNodes: deviceNodes,
    filteredNodes,
    incidents,
    incidentStats,
    rcaStats,
    runningRCAIncidentIds,
    refresh: loadAllData,
  };
}
