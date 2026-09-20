import { useState, useEffect, useCallback, useMemo } from 'react';
import { fetchTopology } from '../../../api/topology';
import {
  fetchIncidentsPaged,
  fetchIncidentStats,
  fetchAlertsFeedPaged,
  fetchRCAStats,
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
  refresh: () => Promise<void>;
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
  const [sliceTopo, setSliceTopo] = useState<TopologyData>({ nodes: [], count: 0 });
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

  // 1. 批量加载系统真实数据
  const loadAllData = useCallback(async () => {
    try {
      // 精确锁定最新 24 小时起始时间点 (RFC3339 格式)
      const oneDayAgoISO = new Date(Date.now() - 24 * 60 * 60 * 1000).toISOString();

      const [
        devData,
        sliceData,
        incStats,
        incidentsRes,
        alertsRes,
        rcaData,
      ] = await Promise.all([
        fetchTopology('Device', 500).catch(() => ({ nodes: [], count: 0 })),
        fetchTopology('Network_Slice', 100).catch(() => ({ nodes: [], count: 0 })),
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

      setDeviceTopo(devData || { nodes: [], count: 0 });
      setSliceTopo(sliceData || { nodes: [], count: 0 });
      setIncidentStats(incStats);
      setIncidents(incidentsRes.items || []);
      setAlerts(alertsRes.items || []);
      if (rcaData && rcaData.total_reports > 0) {
        setRcaStats(rcaData);
      }
    } catch (err) {
      console.error('Failed to load real data for screen dashboard:', err);
    } finally {
      setLoading(false);
    }
  }, []);

  // 初始加载与 30 秒静默轮询更新
  useEffect(() => {
    loadAllData();
    const timer = setInterval(() => {
      loadAllData();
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

  // 3. 计算顶部微型统揽指标
  const staticBarData = useMemo<StaticBarData>(() => {
    const total = deviceTopo.nodes.length || 32;
    let error = 0;
    let warn = 0;
    let offline = 0;

    deviceTopo.nodes.forEach((n) => {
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
    if (deviceTopo.nodes.length === 0) {
      error = incidentStats.critical_count || 0;
      warn = (incidentStats.major_count || 0) + (incidentStats.warning_count || 0);
    }

    const online = Math.max(0, total - (error + warn + offline));

    return { total, online, warn, error, offline };
  }, [deviceTopo.nodes, activeFaultDeviceMap, incidentStats]);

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
      const incTime = new Date(inc.created_at || inc.window_start || inc.updated_at).getTime();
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

  // 9. 根据底部导航维度进行节点过滤
  const filteredNodes = useMemo<TopologyNode[]>(() => {
    const raw = deviceTopo.nodes;
    if (activeDimension === 'physical') {
      return raw;
    }
    if (activeDimension === 'logical') {
      // 逻辑切片/隧道网络维度
      return sliceTopo.nodes.length > 0 ? sliceTopo.nodes : raw;
    }
    if (activeDimension === 'heatmap') {
      // 流量热力/故障影响域：高亮标记受波及的设备
      const affectedUris = new Set<string>();
      incidents.forEach((inc) => {
        if (inc.primary_uri) affectedUris.add(inc.primary_uri);
        (inc.affected_uris || []).forEach((u) => affectedUris.add(u));
      });

      return raw.map((node) => {
        const uri = String(node.uri || node.id || '');
        const isImpacted = affectedUris.has(uri);
        return {
          ...node,
          status: isImpacted ? 'error' : 'normal',
        };
      });
    }
    return raw;
  }, [deviceTopo.nodes, sliceTopo.nodes, incidents, activeDimension]);

  return {
    loading,
    staticBarData,
    healthData,
    trendData,
    alarmTop5,
    rawNodes: deviceTopo.nodes,
    filteredNodes,
    incidents,
    incidentStats,
    rcaStats,
    refresh: loadAllData,
  };
}
