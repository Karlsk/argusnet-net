import React, { useState, useEffect, useMemo } from 'react';
import { Space, Radio, Button, Typography, Tag, Segmented, Tooltip } from 'antd';
import {
  ReloadOutlined,
  ThunderboltOutlined,
  AppstoreOutlined,
  DashboardOutlined,
  ApiOutlined,
  ClusterOutlined,
  InfoCircleOutlined,
} from '@ant-design/icons';
import { fetchMetricSeries, type MetricQueryResponse } from '../../api/metrics';
import { MiniTrendChart } from './MiniTrendChart';

const { Text } = Typography;

export interface MetricDefinition {
  key: string;
  name: string;
  table: string; // InfluxDB measurement
  unit: string;
  color: 'cyan' | 'purple' | 'volcano' | 'blue' | 'green';
  defaultEnabled?: boolean;
}

export type TelemetryTier = 'tier1' | 'tier2' | 'tier3';

export interface TierConfig {
  key: TelemetryTier;
  label: string;
  badge: string;
  title: string;
  icon: React.ReactNode;
  description: string;
  metrics: MetricDefinition[];
}

// ── 遥测分层体系定义 ──

// 第 1 层：硬件与系统健康 (Hardware & System Health)
export const TIER1_HARDWARE_METRICS: MetricDefinition[] = [
  { key: 'cpu', name: 'CPU 利用率', table: 'dev_cpu_monitor', unit: '%', color: 'cyan', defaultEnabled: true },
  { key: 'mem', name: '内存利用率', table: 'dev_mem_monitor', unit: '%', color: 'purple', defaultEnabled: true },
  { key: 'temp', name: '设备板卡温度', table: 'dev_temp_monitor', unit: '°C', color: 'volcano', defaultEnabled: true },
  { key: 'disk', name: '磁盘空间占用', table: 'dev_disk_monitor', unit: '%', color: 'blue', defaultEnabled: false },
];

// 第 2 层：接口与物理链路 (Interface & Physical Link Performance)
export const TIER2_LINK_METRICS: MetricDefinition[] = [
  { key: 'traffic_in', name: '入向流量速率', table: 'xr_intf_stats', unit: 'Mbps', color: 'cyan', defaultEnabled: true },
  { key: 'traffic_out', name: '出向流量速率', table: 'xr_intf_stats', unit: 'Mbps', color: 'blue', defaultEnabled: true },
  { key: 'loss', name: '链路丢包率', table: 'pe_link_stats', unit: '%', color: 'volcano', defaultEnabled: true },
  { key: 'jitter', name: '时延与抖动', table: 'pe_link_stats', unit: 'ms', color: 'purple', defaultEnabled: true },
  { key: 'optical', name: '光模块收光功率', table: 'port_physical_stats', unit: 'dBm', color: 'green', defaultEnabled: false },
];

// 第 3 层：业务切片与流量工程 (TE Tunnel & Slice SLA)
export const TIER3_SLICE_METRICS: MetricDefinition[] = [
  { key: 'te_tunnel', name: 'SR/TE 隧道流量', table: 'te_tunnel_stats', unit: 'Mbps', color: 'blue', defaultEnabled: true },
  { key: 'vpn_slice', name: 'VPN 专线切片业务流量', table: 'vpn_intf_stats', unit: 'Mbps', color: 'purple', defaultEnabled: true },
  { key: 'twamp', name: 'TWAMP 双向高精时延', table: 'telemetry_twamp', unit: 'ms', color: 'green', defaultEnabled: true },
];

export const TELEMETRY_TIERS: Record<TelemetryTier, TierConfig> = {
  tier1: {
    key: 'tier1',
    label: 'L1: 硬件系统健康',
    badge: 'L1',
    title: '硬件与系统健康',
    icon: <DashboardOutlined />,
    description: '主控板卡、CPU 算力、内存利用及 Flash 存储健康度',
    metrics: TIER1_HARDWARE_METRICS,
  },
  tier2: {
    key: 'tier2',
    label: 'L2: 接口链路性能',
    badge: 'L2',
    title: '接口与物理链路',
    icon: <ApiOutlined />,
    description: '端口带宽吞吐、物理丢包率、传输时延抖动与收发光功率',
    metrics: TIER2_LINK_METRICS,
  },
  tier3: {
    key: 'tier3',
    label: 'L3: 业务切片与隧道',
    badge: 'L3',
    title: '业务切片与流量工程',
    icon: <ClusterOutlined />,
    description: 'SR-TE/MPLS 流量工程隧道负载、VPN 业务切片及 TWAMP 高精 SLA 探测',
    metrics: TIER3_SLICE_METRICS,
  },
};

// 保持对旧代码导入常量的兼容
export const DEVICE_METRICS = TIER1_HARDWARE_METRICS;
export const INTERFACE_METRICS = TIER2_LINK_METRICS;

interface TelemetryMetricCardProps {
  target: string;
  targetType?: 'device' | 'interface' | 'link';
  defaultTier?: TelemetryTier;
  compact?: boolean;
}

export const TelemetryMetricCard: React.FC<TelemetryMetricCardProps> = ({
  target,
  targetType = 'device',
  defaultTier,
  compact = false,
}) => {
  // 根据目标类型自动推导默认层级：接口/链路默认为 L2，设备默认为 L1
  const initialTier: TelemetryTier = useMemo(() => {
    if (defaultTier) return defaultTier;
    if (targetType === 'interface' || targetType === 'link') return 'tier2';
    return 'tier1';
  }, [defaultTier, targetType]);

  const [activeTier, setActiveTier] = useState<TelemetryTier>(initialTier);
  const [timeRange, setTimeRange] = useState<string>('1h');
  const [loading, setLoading] = useState<boolean>(false);
  const [metricsData, setMetricsData] = useState<Record<string, MetricQueryResponse | null>>({});

  // 响应 targetType 或 defaultTier 外部变更
  useEffect(() => {
    if (defaultTier) {
      setActiveTier(defaultTier);
    } else if (targetType === 'interface' || targetType === 'link') {
      setActiveTier('tier2');
    } else {
      setActiveTier('tier1');
    }
  }, [targetType, defaultTier, target]);

  // 当前层级配置
  const currentTierConfig = TELEMETRY_TIERS[activeTier];
  const currentMetrics = currentTierConfig.metrics;

  // 记录每个 Tier 选中的 key 列表
  const [selectedKeysByTier, setSelectedKeysByTier] = useState<Record<TelemetryTier, string[]>>({
    tier1: TIER1_HARDWARE_METRICS.filter((m) => m.defaultEnabled).map((m) => m.key),
    tier2: TIER2_LINK_METRICS.filter((m) => m.defaultEnabled).map((m) => m.key),
    tier3: TIER3_SLICE_METRICS.filter((m) => m.defaultEnabled).map((m) => m.key),
  });

  const activeSelectedKeys = selectedKeysByTier[activeTier] || [];

  // 批量拉取当前层所有已勾选指标的时序数据
  const loadMetrics = async () => {
    if (!target || activeSelectedKeys.length === 0) return;
    setLoading(true);
    try {
      const results = await Promise.all(
        activeSelectedKeys.map(async (key) => {
          try {
            const data = await fetchMetricSeries(target, key, timeRange);
            return { key, data };
          } catch {
            return { key, data: null };
          }
        })
      );

      setMetricsData((prev) => {
        const next = { ...prev };
        results.forEach(({ key, data }) => {
          next[key] = data;
        });
        return next;
      });
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    loadMetrics();
  }, [target, timeRange, activeTier, activeSelectedKeys.join(',')]);

  const handleToggleMetric = (key: string, checked: boolean) => {
    setSelectedKeysByTier((prev) => {
      const currentList = prev[activeTier] || [];
      if (checked) {
        return { ...prev, [activeTier]: [...currentList, key] };
      } else {
        if (currentList.length > 1) {
          return { ...prev, [activeTier]: currentList.filter((k) => k !== key) };
        }
        return prev;
      }
    });
  };

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
      {/* 顶部标题与时间范围工具栏 */}
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: 8 }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <div
            style={{
              width: 24,
              height: 24,
              borderRadius: 6,
              background: 'rgba(6, 182, 212, 0.15)',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
              color: '#06b6d4',
            }}
          >
            <ThunderboltOutlined style={{ fontSize: 13 }} />
          </div>
          <div>
            <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
              <Text strong style={{ fontSize: 13 }}>
                多维时序遥测
              </Text>
              <Tag
                color="cyan"
                bordered={false}
                style={{ fontSize: 10, padding: '0 6px', borderRadius: 4, lineHeight: '18px' }}
              >
                {currentTierConfig.badge}
              </Tag>
            </div>
          </div>
        </div>

        <Space size="small">
          <Radio.Group
            size="small"
            value={timeRange}
            onChange={(e) => setTimeRange(e.target.value)}
            buttonStyle="solid"
          >
            <Radio.Button value="15m">15分</Radio.Button>
            <Radio.Button value="1h">1小时</Radio.Button>
            <Radio.Button value="6h">6小时</Radio.Button>
          </Radio.Group>
          <Tooltip title="刷新采样">
            <Button
              size="small"
              type="text"
              icon={<ReloadOutlined spin={loading} />}
              onClick={loadMetrics}
            />
          </Tooltip>
        </Space>
      </div>

      {/* 核心三层分段选择器 (Segmented 导航) */}
      <Segmented
        block
        value={activeTier}
        onChange={(val) => setActiveTier(val as TelemetryTier)}
        options={[
          {
            value: 'tier1',
            label: (
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'center', gap: 5, padding: '2px 0' }}>
                <DashboardOutlined style={{ color: activeTier === 'tier1' ? '#06b6d4' : undefined }} />
                <span style={{ fontWeight: activeTier === 'tier1' ? 600 : 400, fontSize: 12 }}>
                  L1 硬件系统健康
                </span>
                <span style={{ fontSize: 10, opacity: 0.55, marginLeft: 2 }}>
                  ({TIER1_HARDWARE_METRICS.length})
                </span>
              </div>
            ),
          },
          {
            value: 'tier2',
            label: (
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'center', gap: 5, padding: '2px 0' }}>
                <ApiOutlined style={{ color: activeTier === 'tier2' ? '#3b82f6' : undefined }} />
                <span style={{ fontWeight: activeTier === 'tier2' ? 600 : 400, fontSize: 12 }}>
                  L2 接口链路性能
                </span>
                <span style={{ fontSize: 10, opacity: 0.55, marginLeft: 2 }}>
                  ({TIER2_LINK_METRICS.length})
                </span>
              </div>
            ),
          },
          {
            value: 'tier3',
            label: (
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'center', gap: 5, padding: '2px 0' }}>
                <ClusterOutlined style={{ color: activeTier === 'tier3' ? '#a855f7' : undefined }} />
                <span style={{ fontWeight: activeTier === 'tier3' ? 600 : 400, fontSize: 12 }}>
                  L3 业务切片与隧道
                </span>
                <span style={{ fontSize: 10, opacity: 0.55, marginLeft: 2 }}>
                  ({TIER3_SLICE_METRICS.length})
                </span>
              </div>
            ),
          },
        ]}
      />

      {/* 当前层级说明与维度过滤胶囊栏 */}
      <div
        style={{
          display: 'flex',
          flexDirection: 'column',
          gap: 6,
          padding: '8px 12px',
          background: 'rgba(255, 255, 255, 0.02)',
          borderRadius: 8,
          border: '1px solid rgba(255, 255, 255, 0.06)',
        }}
      >
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
          <span style={{ fontSize: 11, color: 'var(--text-secondary)', display: 'flex', alignItems: 'center', gap: 4 }}>
            <InfoCircleOutlined style={{ fontSize: 11, color: '#06b6d4' }} /> {currentTierConfig.description}
          </span>
          <span style={{ fontSize: 11, color: 'var(--text-secondary)', opacity: 0.8 }}>
            已激活 {activeSelectedKeys.length} / {currentMetrics.length} 项
          </span>
        </div>

        <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap', paddingTop: 2 }}>
          <span style={{ fontSize: 11, color: 'var(--text-secondary)', display: 'flex', alignItems: 'center', gap: 4 }}>
            <AppstoreOutlined style={{ fontSize: 10 }} /> 观测维度:
          </span>
          {currentMetrics.map((m) => {
            const isChecked = activeSelectedKeys.includes(m.key);
            return (
              <Tag.CheckableTag
                key={m.key}
                checked={isChecked}
                onChange={(checked) => handleToggleMetric(m.key, checked)}
                style={{
                  fontSize: 11,
                  padding: '1px 10px',
                  borderRadius: 12,
                  cursor: 'pointer',
                  border: isChecked ? 'none' : '1px solid rgba(255, 255, 255, 0.1)',
                  transition: 'all 0.2s',
                  background: isChecked ? undefined : 'transparent',
                }}
              >
                {m.name}
              </Tag.CheckableTag>
            );
          })}
        </div>
      </div>

      {/* 迷你趋势图循环渲染 */}
      <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
        {currentMetrics
          .filter((m) => activeSelectedKeys.includes(m.key))
          .map((m) => {
            const data = metricsData[m.key];
            return (
              <MiniTrendChart
                key={m.key}
                title={`${m.name} (${m.table})`}
                unit={m.unit || data?.unit || '%'}
                data={data?.series || []}
                latest={data?.latest}
                peak={data?.peak}
                average={data?.average}
                source={data?.source}
                color={m.color}
                height={compact ? 80 : 100}
                loading={loading}
              />
            );
          })}
      </div>
    </div>
  );
};

export default TelemetryMetricCard;
