import React, { useState, useEffect } from 'react';
import {
  Card,
  Tag,
  Progress,
  Button,
  Segmented,
  Tooltip,
  Space,
  Typography,
  Alert,
  Tabs,
  List,
  Spin,
  Empty,
  Badge,
} from 'antd';
import {
  ThunderboltOutlined,
  AlertOutlined,
  AimOutlined,
  ClearOutlined,
  SafetyCertificateOutlined,
  CloseCircleOutlined,
  ExclamationCircleOutlined,
  CheckCircleOutlined,
  BranchesOutlined,
  CompassOutlined,
} from '@ant-design/icons';
import { fetchBlastRadius } from '../../api/topology';
import type { BlastRadiusResult } from '../../api/types';

const { Text } = Typography;

export interface BlastRadiusPanelProps {
  nodeURI: string;
  nodeName?: string;
  snapshotName?: string;
  onHighlightTopology?: (result: BlastRadiusResult | null) => void;
  isHighlighted?: boolean;
}

const LEVEL_CONFIG: Record<
  string,
  { color: string; label: string; icon: React.ReactNode; bg: string }
> = {
  CRITICAL: {
    color: '#ef4444',
    label: '极高风险 (CRITICAL)',
    icon: <CloseCircleOutlined />,
    bg: 'rgba(239, 68, 68, 0.12)',
  },
  HIGH: {
    color: '#f97316',
    label: '高风险 (HIGH)',
    icon: <AlertOutlined />,
    bg: 'rgba(249, 115, 22, 0.12)',
  },
  MEDIUM: {
    color: '#eab308',
    label: '中等风险 (MEDIUM)',
    icon: <ExclamationCircleOutlined />,
    bg: 'rgba(234, 179, 8, 0.12)',
  },
  LOW: {
    color: '#10b981',
    label: '低风险 (LOW)',
    icon: <CheckCircleOutlined />,
    bg: 'rgba(16, 185, 129, 0.12)',
  },
};

export const BlastRadiusPanel: React.FC<BlastRadiusPanelProps> = ({
  nodeURI,
  nodeName,
  snapshotName,
  onHighlightTopology,
  isHighlighted = false,
}) => {
  const [depth, setDepth] = useState<number>(3);
  const [loading, setLoading] = useState<boolean>(false);
  const [result, setResult] = useState<BlastRadiusResult | null>(null);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  // 加载爆炸半径数据
  const loadBlastRadius = async (targetDepth = depth) => {
    if (!nodeURI) return;
    setLoading(true);
    setErrorMsg(null);
    try {
      const data = await fetchBlastRadius(nodeURI, targetDepth, snapshotName);
      setResult(data);
      // 若当前处于高亮模式，则同步刷新高亮数据
      if (isHighlighted && onHighlightTopology) {
        onHighlightTopology(data);
      }
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : '推导故障影响面失败';
      setErrorMsg(msg);
      setResult(null);
    } finally {
      setLoading(false);
    }
  };

  // 节点变化时自动推导
  useEffect(() => {
    if (nodeURI) {
      loadBlastRadius(depth);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [nodeURI, snapshotName]);

  const handleToggleHighlight = () => {
    if (!onHighlightTopology) return;
    if (isHighlighted) {
      onHighlightTopology(null);
    } else if (result) {
      onHighlightTopology(result);
    }
  };

  const levelInfo = result ? LEVEL_CONFIG[result.blast_radius_level] || LEVEL_CONFIG.LOW : LEVEL_CONFIG.LOW;

  return (
    <div style={{ display: 'flex', flexDirection: 'column', height: '100%', gap: 12 }}>
      {/* 顶部控制栏 */}
      <Card
        size="small"
        style={{
          background: 'var(--bg-elevated)',
          borderColor: 'var(--border-color)',
          borderRadius: 10,
          boxShadow: '0 1px 3px rgba(0, 0, 0, 0.04)',
        }}
        styles={{ body: { padding: '12px 14px' } }}
      >
        {/* 第一行：目标对象与操作按钮 */}
        <div
          style={{
            display: 'flex',
            justifyContent: 'space-between',
            alignItems: 'center',
            marginBottom: 10,
            gap: 12,
          }}
        >
          <div style={{ display: 'flex', alignItems: 'center', gap: 8, minWidth: 0 }}>
            <div
              style={{
                width: 24,
                height: 24,
                borderRadius: 6,
                background: 'rgba(22, 119, 255, 0.1)',
                color: '#1677ff',
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'center',
                fontSize: 13,
                flexShrink: 0,
              }}
            >
              <CompassOutlined />
            </div>
            <div style={{ display: 'flex', alignItems: 'center', gap: 6, minWidth: 0, overflow: 'hidden' }}>
              <Text strong style={{ fontSize: 13, color: 'var(--text-primary)', whiteSpace: 'nowrap' }}>
                分析目标:
              </Text>
              <Tooltip title={`URI: ${nodeURI}`} placement="topLeft">
                <Tag
                  color="blue"
                  style={{
                    fontSize: 12,
                    fontWeight: 600,
                    margin: 0,
                    maxWidth: 160,
                    overflow: 'hidden',
                    textOverflow: 'ellipsis',
                    whiteSpace: 'nowrap',
                    cursor: 'default',
                  }}
                >
                  {nodeName || nodeURI}
                </Tag>
              </Tooltip>
              {snapshotName && (
                <Tag color="purple" style={{ fontSize: 10, margin: 0, flexShrink: 0 }}>
                  快照: {snapshotName}
                </Tag>
              )}
            </div>
          </div>

          <Space size={8} style={{ flexShrink: 0 }}>
            <Button
              size="small"
              type="primary"
              icon={<ThunderboltOutlined />}
              onClick={() => loadBlastRadius(depth)}
              loading={loading}
              style={{ borderRadius: 6 }}
            >
              重新推导
            </Button>
            {onHighlightTopology && (
              <Button
                size="small"
                type={isHighlighted ? 'primary' : 'default'}
                danger={isHighlighted}
                icon={isHighlighted ? <ClearOutlined /> : <AimOutlined />}
                onClick={handleToggleHighlight}
                disabled={!result}
                style={{ borderRadius: 6 }}
              >
                {isHighlighted ? '取消高亮' : '高亮范围'}
              </Button>
            )}
          </Space>
        </div>

        {/* 第二行：分析深度控制器 (Segmented) */}
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'space-between',
            background: 'var(--bg-container, rgba(0, 0, 0, 0.02))',
            padding: '4px 8px',
            borderRadius: 8,
            border: '1px solid var(--border-color, rgba(0, 0, 0, 0.06))',
            gap: 12,
          }}
        >
          <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexShrink: 0 }}>
            <BranchesOutlined style={{ color: '#1677ff', fontSize: 13 }} />
            <Text style={{ fontSize: 12, color: 'var(--text-secondary)', fontWeight: 500 }}>
              分析深度 (BFS 跳数):
            </Text>
          </div>
          <Segmented
            size="small"
            value={depth}
            onChange={(val) => {
              const newDepth = Number(val);
              setDepth(newDepth);
              loadBlastRadius(newDepth);
            }}
            options={[
              { label: '1度 · 直连', value: 1 },
              { label: '2度', value: 2 },
              { label: '3度 · 推荐', value: 3 },
              { label: '4度', value: 4 },
              { label: '5度 · 深钻', value: 5 },
            ]}
            style={{
              fontWeight: 500,
            }}
          />
        </div>
      </Card>

      {/* 结果呈现区 */}
      <div style={{ flex: 1, overflowY: 'auto' }}>
        {loading ? (
          <div style={{ textAlign: 'center', padding: '60px 0' }}>
            <Spin size="large" tip="正在通过数字孪生图谱多层穿透推导爆炸半径..." />
          </div>
        ) : errorMsg ? (
          <Alert
            type="error"
            message="爆炸半径推导异常"
            description={errorMsg}
            showIcon
            style={{ margin: 8 }}
          />
        ) : !result ? (
          <Empty description="暂无爆炸半径分析数据" style={{ marginTop: 40 }} />
        ) : (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 12, paddingBottom: 20 }}>
            {/* 核心风险与仪表盘 */}
            <Card
              size="small"
              style={{
                background: levelInfo.bg,
                borderColor: levelInfo.color,
                borderRadius: 8,
              }}
            >
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                <div>
                  <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginBottom: 2 }}>
                    爆炸半径等级判定
                  </div>
                  <Tag
                    color={levelInfo.color}
                    icon={levelInfo.icon}
                    style={{
                      fontSize: 14,
                      padding: '4px 10px',
                      borderRadius: 16,
                      fontWeight: 700,
                    }}
                  >
                    {levelInfo.label}
                  </Tag>
                </div>
                <div style={{ textAlign: 'right', minWidth: 140 }}>
                  <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginBottom: 2 }}>
                    综合风险指数
                  </div>
                  <div style={{ display: 'flex', alignItems: 'center', gap: 8, justifyContent: 'flex-end' }}>
                    <Progress
                      percent={result.risk_score}
                      strokeColor={levelInfo.color}
                      size="small"
                      style={{ width: 100, margin: 0 }}
                    />
                    <Text strong style={{ fontSize: 16, color: levelInfo.color }}>
                      {result.risk_score}
                    </Text>
                  </div>
                </div>
              </div>
            </Card>

            {/* 关键统计指标指标卡 */}
            <div style={{ display: 'grid', gridTemplateColumns: 'repeat(5, 1fr)', gap: 8 }}>
              <div
                style={{
                  background: 'var(--bg-card)',
                  border: '1px solid var(--border-color)',
                  borderRadius: 6,
                  padding: '8px 10px',
                  textAlign: 'center',
                }}
              >
                <div style={{ fontSize: 11, color: 'var(--text-tertiary)' }}>波及设备</div>
                <div style={{ fontSize: 18, fontWeight: 700, color: 'var(--text-primary)' }}>
                  {result.summary.total_devices}
                </div>
              </div>
              <div
                style={{
                  background: 'var(--bg-card)',
                  border: '1px solid var(--border-color)',
                  borderRadius: 6,
                  padding: '8px 10px',
                  textAlign: 'center',
                }}
              >
                <div style={{ fontSize: 11, color: 'var(--text-tertiary)' }}>波及链路</div>
                <div style={{ fontSize: 18, fontWeight: 700, color: 'var(--text-primary)' }}>
                  {result.summary.total_links}
                </div>
              </div>
              <div
                style={{
                  background: result.summary.interrupted_services > 0 ? 'rgba(239, 68, 68, 0.15)' : 'var(--bg-card)',
                  border: `1px solid ${result.summary.interrupted_services > 0 ? '#ef4444' : 'var(--border-color)'}`,
                  borderRadius: 6,
                  padding: '8px 10px',
                  textAlign: 'center',
                }}
              >
                <div style={{ fontSize: 11, color: result.summary.interrupted_services > 0 ? '#ef4444' : 'var(--text-tertiary)' }}>
                  硬中断切片
                </div>
                <div
                  style={{
                    fontSize: 18,
                    fontWeight: 700,
                    color: result.summary.interrupted_services > 0 ? '#ef4444' : 'var(--text-primary)',
                  }}
                >
                  {result.summary.interrupted_services}
                </div>
              </div>
              <div
                style={{
                  background: 'var(--bg-card)',
                  border: '1px solid var(--border-color)',
                  borderRadius: 6,
                  padding: '8px 10px',
                  textAlign: 'center',
                }}
              >
                <div style={{ fontSize: 11, color: 'var(--text-tertiary)' }}>降级切片</div>
                <div style={{ fontSize: 18, fontWeight: 700, color: '#f59e0b' }}>
                  {result.summary.degraded_services}
                </div>
              </div>
              <div
                style={{
                  background: result.spof_risks.length > 0 ? 'rgba(234, 179, 8, 0.15)' : 'var(--bg-card)',
                  border: `1px solid ${result.spof_risks.length > 0 ? '#eab308' : 'var(--border-color)'}`,
                  borderRadius: 6,
                  padding: '8px 10px',
                  textAlign: 'center',
                }}
              >
                <div style={{ fontSize: 11, color: result.spof_risks.length > 0 ? '#eab308' : 'var(--text-tertiary)' }}>
                  SPOF风险点
                </div>
                <div
                  style={{
                    fontSize: 18,
                    fontWeight: 700,
                    color: result.spof_risks.length > 0 ? '#eab308' : 'var(--text-primary)',
                  }}
                >
                  {result.spof_risks.length}
                </div>
              </div>
            </div>

            {/* SPOF 风险提示 */}
            {result.spof_risks.length > 0 && (
              <Alert
                type="warning"
                showIcon
                message={
                  <span style={{ fontWeight: 600 }}>
                    单点故障 (SPOF) 退化风险告警 ({result.spof_risks.length} 处)
                  </span>
                }
                description={
                  <div>
                    <div style={{ fontSize: 12, marginBottom: 4 }}>
                      以下设备节点在失去当前路径后将退化为单挂状态，严禁并发对其执行下线或断开操作：
                    </div>
                    <div style={{ display: 'flex', flexWrap: 'wrap', gap: 4 }}>
                      {result.spof_risks.map((risk) => (
                        <Tag key={risk} color="warning" style={{ fontSize: 11 }}>
                          {risk}
                        </Tag>
                      ))}
                    </div>
                  </div>
                }
                style={{ borderRadius: 6 }}
              />
            )}

            {/* 算法推荐处置操作 (Suggested Actions) */}
            {result.suggested_actions && result.suggested_actions.length > 0 && (
              <Card
                size="small"
                title={
                  <Space>
                    <SafetyCertificateOutlined style={{ color: '#10b981' }} />
                    <span style={{ fontSize: 13, color: 'var(--text-primary)' }}>推荐应急/割接处置方案</span>
                  </Space>
                }
                style={{
                  background: 'var(--bg-card)',
                  borderColor: 'var(--border-color)',
                  borderRadius: 8,
                }}
              >
                <List
                  size="small"
                  dataSource={result.suggested_actions}
                  renderItem={(item, idx) => (
                    <List.Item style={{ padding: '6px 0', borderBottom: '1px dashed var(--border-color)' }}>
                      <Text style={{ fontSize: 12, color: 'var(--text-primary)' }}>
                        <span
                          style={{
                            display: 'inline-block',
                            width: 18,
                            height: 18,
                            lineHeight: '18px',
                            borderRadius: '50%',
                            background: 'var(--bg-elevated)',
                            border: '1px solid var(--border-color)',
                            textAlign: 'center',
                            fontSize: 10,
                            fontWeight: 700,
                            marginRight: 8,
                            color: 'var(--text-secondary)',
                          }}
                        >
                          {idx + 1}
                        </span>
                        {item}
                      </Text>
                    </List.Item>
                  )}
                />
              </Card>
            )}

            {/* 分层波及明细下钻 */}
            <Card
              size="small"
              title={
                <Space>
                  <BranchesOutlined style={{ color: '#3b82f6' }} />
                  <span style={{ fontSize: 13, color: 'var(--text-primary)' }}>多层受影响实体下钻</span>
                </Space>
              }
              style={{
                background: 'var(--bg-card)',
                borderColor: 'var(--border-color)',
                borderRadius: 8,
              }}
            >
              <Tabs
                size="small"
                items={[
                  {
                    key: 'slice',
                    label: (
                      <span>
                        网络切片{' '}
                        <Badge
                          count={result.summary.total_slices}
                          style={{
                            backgroundColor:
                              result.summary.interrupted_services > 0 ? '#ef4444' : '#3b82f6',
                          }}
                        />
                      </span>
                    ),
                    children: (
                      <div>
                        {result.service_layer.interrupted_slices.length > 0 && (
                          <div style={{ marginBottom: 12 }}>
                            <div style={{ color: '#ef4444', fontWeight: 600, fontSize: 12, marginBottom: 4 }}>
                              🚨 完全中断切片 (硬损伤 / 无可用备路):
                            </div>
                            <List
                              size="small"
                              bordered
                              dataSource={result.service_layer.interrupted_slices}
                              renderItem={(n) => (
                                <List.Item style={{ padding: '4px 8px' }}>
                                  <Space>
                                    <Tag color="red">Interrupted</Tag>
                                    <Text style={{ fontSize: 12 }}>{n.uri}</Text>
                                  </Space>
                                </List.Item>
                              )}
                            />
                          </div>
                        )}

                        {result.service_layer.degraded_slices.length > 0 && (
                          <div>
                            <div style={{ color: '#f59e0b', fontWeight: 600, fontSize: 12, marginBottom: 4 }}>
                              ⚠️ 降级保护切片 (已主备倒换 / 流量未断):
                            </div>
                            <List
                              size="small"
                              bordered
                              dataSource={result.service_layer.degraded_slices}
                              renderItem={(n) => (
                                <List.Item style={{ padding: '4px 8px' }}>
                                  <Space>
                                    <Tag color="orange">Degraded</Tag>
                                    <Text style={{ fontSize: 12 }}>{n.uri}</Text>
                                  </Space>
                                </List.Item>
                              )}
                            />
                          </div>
                        )}

                        {result.summary.total_slices === 0 && (
                          <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="无网络切片直接波及" />
                        )}
                      </div>
                    ),
                  },
                  {
                    key: 'physical',
                    label: (
                      <span>
                        物理设备与链路{' '}
                        <Badge
                          count={result.summary.total_devices + result.summary.total_links}
                          style={{ backgroundColor: '#6366f1' }}
                        />
                      </span>
                    ),
                    children: (
                      <div>
                        <div style={{ fontWeight: 600, fontSize: 12, marginBottom: 4, color: 'var(--text-secondary)' }}>
                          波及设备 ({result.physical_impact.devices.length}):
                        </div>
                        <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6, marginBottom: 12 }}>
                          {result.physical_impact.devices.map((d) => (
                            <Tag key={d.uri} color="blue" style={{ fontSize: 11 }}>
                              {d.uri} ({d.distance}度)
                            </Tag>
                          ))}
                        </div>

                        <div style={{ fontWeight: 600, fontSize: 12, marginBottom: 4, color: 'var(--text-secondary)' }}>
                          波及链路 ({result.physical_impact.links.length}):
                        </div>
                        <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6 }}>
                          {result.physical_impact.links.map((l) => (
                            <Tag key={l.uri} color="cyan" style={{ fontSize: 11 }}>
                              {l.uri}
                            </Tag>
                          ))}
                        </div>
                      </div>
                    ),
                  },
                  {
                    key: 'protocol',
                    label: (
                      <span>
                        路由协议{' '}
                        <Badge
                          count={result.summary.total_protocols}
                          style={{ backgroundColor: '#8b5cf6' }}
                        />
                      </span>
                    ),
                    children: (
                      <div>
                        <div style={{ fontWeight: 600, fontSize: 12, marginBottom: 4, color: 'var(--text-secondary)' }}>
                          受波及 ISIS 会话 ({result.protocol_impact.isis.length}):
                        </div>
                        <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6, marginBottom: 12 }}>
                          {result.protocol_impact.isis.map((item) => (
                            <Tag key={item.uri} color="purple" style={{ fontSize: 11 }}>
                              {item.uri}
                            </Tag>
                          ))}
                        </div>

                        <div style={{ fontWeight: 600, fontSize: 12, marginBottom: 4, color: 'var(--text-secondary)' }}>
                          受波及 BGP 对等体 ({result.protocol_impact.bgp.length}):
                        </div>
                        <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6 }}>
                          {result.protocol_impact.bgp.map((item) => (
                            <Tag key={item.uri} color="magenta" style={{ fontSize: 11 }}>
                              {item.uri}
                            </Tag>
                          ))}
                        </div>
                      </div>
                    ),
                  },
                  {
                    key: 'transport',
                    label: (
                      <span>
                        隧道与VPN{' '}
                        <Badge
                          count={result.summary.total_tunnels + result.summary.total_vpns}
                          style={{ backgroundColor: '#06b6d4' }}
                        />
                      </span>
                    ),
                    children: (
                      <div>
                        <div style={{ fontWeight: 600, fontSize: 12, marginBottom: 4, color: 'var(--text-secondary)' }}>
                          受影响 SR/TE 隧道 ({result.service_layer.affected_tunnels.length}):
                        </div>
                        <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6, marginBottom: 12 }}>
                          {result.service_layer.affected_tunnels.map((t) => (
                            <Tag key={t.uri} color="geekblue" style={{ fontSize: 11 }}>
                              {t.uri}
                            </Tag>
                          ))}
                        </div>

                        <div style={{ fontWeight: 600, fontSize: 12, marginBottom: 4, color: 'var(--text-secondary)' }}>
                          受影响 VPN 专线 ({result.service_layer.affected_vpns.length}):
                        </div>
                        <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6 }}>
                          {result.service_layer.affected_vpns.map((v) => (
                            <Tag key={v.uri} color="cyan" style={{ fontSize: 11 }}>
                              {v.uri}
                            </Tag>
                          ))}
                        </div>
                      </div>
                    ),
                  },
                ]}
              />
            </Card>
          </div>
        )}
      </div>
    </div>
  );
};
