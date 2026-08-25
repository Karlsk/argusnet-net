import { useState, useEffect, useRef } from 'react';
import {
  Modal,
  Card,
  Tag,
  Button,
  Space,
  Typography,
  Badge,
  Alert as AntdAlert,
  Row,
  Col,
  Select,
  Popconfirm,
  message,
} from 'antd';
import {
  AimOutlined,
  CheckCircleOutlined,
  LoadingOutlined,
  ClockCircleOutlined,
  CloseCircleOutlined,
  ThunderboltOutlined,
  SafetyCertificateOutlined,
  SendOutlined,
  ClusterOutlined,
  ToolOutlined,
  CodeOutlined,
  FileTextOutlined,
  RightOutlined,
  ReloadOutlined,
  HistoryOutlined,
} from '@ant-design/icons';
import {
  runRCAAnalysisStream,
  fetchRCAReportsList,
  fetchRCAReportDetail,
  type Incident,
  type RCASOPNode,
  type RCAResult,
  type RCAReportSummary,
} from '../../api/alert';

const { Text, Paragraph } = Typography;

function AnimatedDots() {
  const [count, setCount] = useState(1);
  useEffect(() => {
    const timer = setInterval(() => {
      setCount((c) => (c % 3) + 1);
    }, 450);
    return () => clearInterval(timer);
  }, []);
  return <span style={{ display: 'inline-block', width: 14, textAlign: 'left' }}>{'.'.repeat(count)}</span>;
}

interface RCAModalProps {
  open: boolean;
  incident: Incident | null;
  onClose: () => void;
}

export default function RCAModal({ open, incident, onClose }: RCAModalProps) {
  const [nodes, setNodes] = useState<RCASOPNode[]>([]);
  const [result, setResult] = useState<RCAResult | null>(null);
  const [analyzing, setAnalyzing] = useState(false);
  const [selectedNodeId, setSelectedNodeId] = useState<string | null>(null);
  const [executingMitigation, setExecutingMitigation] = useState(false);
  const [historyReports, setHistoryReports] = useState<RCAReportSummary[]>([]);
  const [selectedReportId, setSelectedReportId] = useState<number | 'live'>('live');
  const stepListRef = useRef<HTMLDivElement>(null);

  // 加载该事件的所有历史版本记录
  const refreshHistoryList = async (incidentId: string) => {
    try {
      const list = await fetchRCAReportsList(incidentId);
      setHistoryReports(list);
      return list;
    } catch {
      return [];
    }
  };

  // 发起/重新执行实时排障
  const startAnalysis = (force = false) => {
    if (!incident) return;
    setSelectedReportId('live');
    setNodes([]);
    setResult(null);
    setSelectedNodeId(null);
    setAnalyzing(true);

    runRCAAnalysisStream(
      incident,
      (updatedNode, allNodes, finalRes) => {
        setNodes([...allNodes]);
        if (updatedNode && updatedNode.id) {
          setSelectedNodeId((prev) => prev || updatedNode.id);
        }
        if (finalRes) {
          setResult(finalRes);
          setAnalyzing(false);
          refreshHistoryList(incident.id);
        }
      },
      force
    ).catch((err) => {
      message.error(`RCA 分析发生异常：${err instanceof Error ? err.message : '未知错误'}`);
      setAnalyzing(false);
    });
  };

  // 切换到查看某个历史版本
  const handleSelectHistoryReport = async (reportId: number, keepLive = false) => {
    if (!incident) return;
    try {
      setSelectedReportId(keepLive ? 'live' : reportId);
      const detail = await fetchRCAReportDetail(reportId);
      setResult(detail.result);
      setNodes(detail.nodes);
      if (detail.nodes.length > 0) {
        setSelectedNodeId(detail.nodes[0].id);
      }
    } catch (err) {
      message.error(`加载历史排障报告失败：${err instanceof Error ? err.message : '未知错误'}`);
    }
  };

  useEffect(() => {
    if (open && incident) {
      startAnalysis(false);
      refreshHistoryList(incident.id);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, incident]);

  // 当节点增加且未手动切换时，自动选中最后一个节点并平滑滚动
  useEffect(() => {
    if (nodes.length > 0 && (!selectedNodeId || !nodes.find((n) => n.id === selectedNodeId))) {
      setSelectedNodeId(nodes[nodes.length - 1].id);
    }
  }, [nodes, selectedNodeId]);

  if (!incident) return null;

  const handleExecuteMitigation = () => {
    setExecutingMitigation(true);
    setTimeout(() => {
      setExecutingMitigation(false);
      message.success('SOP 自愈预案已成功执行并下发控制器！已完成流量无损旁路。');
    }, 1200);
  };

  const getNodeIcon = (status: RCASOPNode['status']) => {
    switch (status) {
      case 'running':
        return <LoadingOutlined style={{ color: '#1677ff', fontSize: 14 }} />;
      case 'success':
      case 'completed': // treat completed as success
        return <CheckCircleOutlined style={{ color: '#52c41a', fontSize: 14 }} />;
      case 'failed':
        return <CloseCircleOutlined style={{ color: '#ff4d4f', fontSize: 14 }} />;
      default:
        return <ClockCircleOutlined style={{ color: 'var(--text-secondary)', fontSize: 14 }} />;
    }
  };

  const getNodeSummaryText = (node: RCASOPNode) => {
    if (node.summary && node.summary.trim()) {
      return node.summary;
    }
    switch (node.status) {
      case 'running':
        return '正在执行诊断...';
      case 'waiting':
        return '等待执行...';
      case 'failed':
        return '诊断异常或失败';
      case 'success':
      case 'completed': // completed 与 success 同义
        return '诊断执行完成';
      default:
        return '诊断执行完成';
    }
  };

  const getNodeStatusLabel = (status: RCASOPNode['status']) => {
    switch (status) {
      case 'running':
        return '正在执行';
      case 'success':
      case 'completed': // completed 与 success 同义
        return '执行完成';
      case 'failed':
        return '执行失败';
      default:
        return '等待中';
    }
  };

  const getCategoryColor = (category?: string) => {
    switch (category) {
      case 'topology':
        return 'purple';
      case 'telemetry':
        return 'blue';
      case 'protocol':
        return 'orange';
      case 'change':
        return 'cyan';
      case 'ai_decision':
        return 'green';
      default:
        return 'geekblue';
    }
  };

  // 当前选中的节点数据
  const activeNode = nodes.find((n) => n.id === selectedNodeId) || nodes[nodes.length - 1];

  return (
    <Modal
      open={open}
      title={
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', paddingRight: 28, flexWrap: 'wrap', gap: 8 }}>
          <Space size="middle">
            <AimOutlined style={{ color: '#ff4d4f', fontSize: 20 }} />
            <span style={{ fontSize: 16, fontWeight: 'bold', color: 'var(--text-primary)' }}>
              故障根因分析与 AIOps 排障流水线 (RCA Session)
            </span>
          </Space>

          <Space size="small" style={{ flexWrap: 'wrap' }}>
            {/* 历史诊断版本下拉切换器 */}
            {historyReports.length > 0 && (
              <Space size={4} style={{ marginRight: 4 }}>
                <HistoryOutlined style={{ color: 'var(--text-secondary)' }} />
                <Select
                  size="small"
                  value={selectedReportId}
                  onChange={(val) => {
                    if (val === 'live') {
                      // 直接加载最新一条历史报告，而非重新发起分析（避免数据不一致）
                      if (historyReports.length > 0) {
                        handleSelectHistoryReport(historyReports[0].id, true);
                      }
                    } else {
                      handleSelectHistoryReport(Number(val));
                    }
                  }}
                  style={{ width: 220 }}
                  options={[
                    {
                      label: `当前最新诊断 ${analyzing ? '(推导中...)' : ''}`,
                      value: 'live',
                    },
                    ...historyReports.map((rep, idx) => {
                      const timeStr = rep.completed_at
                        ? new Date(rep.completed_at).toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit', second: '2-digit' })
                        : new Date(rep.created_at).toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit', second: '2-digit' });
                      return {
                        label: `第 ${historyReports.length - idx} 次排查 (${timeStr}) [${rep.confidence}%]`,
                        value: rep.id,
                      };
                    }),
                  ]}
                />
              </Space>
            )}

            <Badge
              status={analyzing ? 'processing' : 'success'}
              text={
                <span style={{ fontSize: 13, color: analyzing ? '#1677ff' : '#52c41a', fontWeight: 500 }}>
                  {analyzing
                    ? '排障 Agent 实时推导中...'
                    : selectedReportId !== 'live'
                    ? '历史诊断快照'
                    : '排障诊断已完成'}
                </span>
              }
            />
            <Tag color="default">已执行 {nodes.length} 个 SOP 节点</Tag>
            <Popconfirm
              title="确认重新排查"
              description="将重新发起一次完整的 RCA 分析，当前进行中的排查过程将被放弃，是否继续？"
              onConfirm={() => startAnalysis(true)}
              okText="确认"
              cancelText="取消"
              okButtonProps={{ danger: true }}
            >
              <Button
                size="small"
                icon={<ReloadOutlined />}
                loading={analyzing}
              >
                重新排查
              </Button>
            </Popconfirm>
          </Space>
        </div>
      }
      onCancel={onClose}
      width={1180}
      footer={[
        // <Popconfirm
        //   key="reanalyze"
        //   title="确认重新排查"
        //   description="将重新发起一次完整的 RCA 分析，当前进行中的排查过程将被放弃，是否继续？"
        //   onConfirm={() => startAnalysis(true)}
        //   okText="确认"
        //   cancelText="取消"
        //   okButtonProps={{ danger: true }}
        // >
        //   <Button icon={<ReloadOutlined />} loading={analyzing}>
        //     重新排查
        //   </Button>
        // </Popconfirm>,
        <Button key="close" onClick={onClose}>
          关闭
        </Button>,
        // result && (
        //   <Button
        //     key="mitigate"
        //     type="primary"
        //     icon={<SendOutlined />}
        //     loading={executingMitigation}
        //     onClick={handleExecuteMitigation}
        //     style={{
        //       background: 'linear-gradient(135deg, #1677ff 0%, #36cfc9 100%)',
        //       borderColor: '#1677ff',
        //     }}
        //   >
        //     一键执行推荐自愈预案
        //   </Button>
        // ),
      ]}
      style={{ top: 20 }}
    >
      <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
        {/* 顶部事件上下文卡片 */}
        <div
          style={{
            padding: '10px 14px',
            background: 'rgba(255, 255, 255, 0.03)',
            border: '1px solid var(--border-color)',
            borderRadius: 8,
            display: 'flex',
            justifyContent: 'space-between',
            alignItems: 'center',
          }}
        >
          <div style={{ display: 'flex', alignItems: 'center', gap: 10, overflow: 'hidden' }}>
            <Tag color="volcano" style={{ margin: 0 }}>
              {incident.severity.toUpperCase()}
            </Tag>
            <strong style={{ fontSize: 13, color: 'var(--text-primary)', textOverflow: 'ellipsis', overflow: 'hidden', whiteSpace: 'nowrap' }}>
              {incident.title}
            </strong>
          </div>
          <Space size="small">
            <span style={{ fontSize: 12, color: 'var(--text-secondary)' }}>故障实体:</span>
            <Text code style={{ fontSize: 12 }}>{incident.primary_uri}</Text>
          </Space>
        </div>

        {/* 主工作区：左侧垂直流水线列表 + 右侧节点详情面板 */}
        <div style={{ display: 'flex', gap: 12, height: '58vh', minHeight: 460 }}>
          {/* 左侧：垂直流水线列表（可容纳任意多个节点，不挤压变形） */}
          <div
            ref={stepListRef}
            style={{
              width: 380,
              minWidth: 380,
              background: 'rgba(0, 0, 0, 0.15)',
              border: '1px solid var(--border-color)',
              borderRadius: 8,
              padding: '10px 8px',
              overflowY: 'auto',
              display: 'flex',
              flexDirection: 'column',
              gap: 8,
            }}
          >
            <div style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)', padding: '2px 6px', display: 'flex', justifyContent: 'space-between' }}>
              <span>SOP 排障步骤流水线</span>
              <span>{nodes.length} 步骤</span>
            </div>

            {nodes.length === 0 && (
              <div style={{ textAlign: 'center', padding: '40px 0', color: 'var(--text-secondary)', fontSize: 13 }}>
                <LoadingOutlined style={{ fontSize: 20, color: '#1677ff', marginBottom: 12 }} />
                <div>正在连接排障引擎并初始化节点...</div>
              </div>
            )}

            {nodes.map((node, idx) => {
              const isSelected = (selectedNodeId === node.id) || (!selectedNodeId && idx === nodes.length - 1);
              return (
                <div
                  key={node.id}
                  onClick={() => setSelectedNodeId(node.id)}
                  style={{
                    padding: '10px 12px',
                    borderRadius: 6,
                    cursor: 'pointer',
                    background: isSelected
                      ? 'rgba(22, 119, 255, 0.16)'
                      : 'rgba(255, 255, 255, 0.02)',
                    border: isSelected
                      ? '1px solid #1677ff'
                      : '1px solid rgba(255, 255, 255, 0.06)',
                    transition: 'all 0.2s ease',
                    display: 'flex',
                    flexDirection: 'column',
                    gap: 6,
                  }}
                >
                  <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                    <Space size={6} style={{ overflow: 'hidden' }}>
                      {getNodeIcon(node.status)}
                      <span style={{ fontSize: 12, fontWeight: 600, color: isSelected ? '#1677ff' : 'var(--text-primary)' }}>
                        步骤 {idx + 1}
                      </span>
                      <Tag color={getCategoryColor(node.category)} style={{ fontSize: 11, padding: '0 4px', margin: 0 }}>
                        {node.name.length > 14 ? `${node.name.slice(0, 14)}...` : node.name}
                      </Tag>
                    </Space>
                    <RightOutlined style={{ fontSize: 10, color: isSelected ? '#1677ff' : 'var(--text-secondary)' }} />
                  </div>

                  <div
                    style={{
                      fontSize: 12,
                      color: 'var(--text-secondary)',
                      overflow: 'hidden',
                      textOverflow: 'ellipsis',
                      whiteSpace: 'nowrap',
                      lineHeight: '1.4',
                    }}
                    title={node.summary || getNodeSummaryText(node)}
                  >
                    {node.summary && node.summary.trim() ? (
                      node.summary
                    ) : node.status === 'running' ? (
                      null  // 状态行已有"正在执行..."动画，摘要行不重复
                    ) : (
                      getNodeSummaryText(node)
                    )}
                  </div>

                  <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', fontSize: 11, color: 'var(--text-secondary)' }}>
                    <span>
                      {node.status === 'running' ? (
                        <span style={{ color: '#1677ff' }}>
                          正在执行
                          <AnimatedDots />
                        </span>
                      ) : (
                        getNodeStatusLabel(node.status)
                      )}
                    </span>
                    {node.duration_ms ? <span>{node.duration_ms} ms</span> : null}
                  </div>
                </div>
              );
            })}
          </div>

          {/* 右侧：选中节点深度诊断详情透视面板 */}
          <div
            style={{
              flex: 1,
              background: 'rgba(0, 0, 0, 0.18)',
              border: '1px solid var(--border-color)',
              borderRadius: 8,
              padding: 16,
              overflowY: 'auto',
              display: 'flex',
              flexDirection: 'column',
              gap: 14,
            }}
          >
            {activeNode ? (
              <>
                {/* 节点标题栏 */}
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start', borderBottom: '1px solid rgba(255,255,255,0.06)', paddingBottom: 12, transition: 'all 0.3s ease' }}>
                  <div>
                    <Space size="small">
                      <Tag color={getCategoryColor(activeNode.category)} style={{ fontSize: 12 }}>
                        {activeNode.category ? activeNode.category.toUpperCase() : 'SOP STEP'}
                      </Tag>
                      <h3 style={{ margin: 0, fontSize: 15, fontWeight: 'bold', color: 'var(--text-primary)' }}>
                        {activeNode.name}
                      </h3>
                    </Space>
                    <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginTop: 4 }}>
                      节点 ID: <Text code style={{ fontSize: 11 }}>{activeNode.id}</Text>
                    </div>
                  </div>

                  <Space>
                    {activeNode.status === 'running' && <Tag color="processing">正在执行</Tag>}
                    {(activeNode.status === 'success' || activeNode.status === 'completed') && <Tag color="success">执行成功</Tag>}
                    {activeNode.duration_ms && (
                      <Tag icon={<ClockCircleOutlined />} color="default">
                        耗时 {activeNode.duration_ms} ms
                      </Tag>
                    )}
                  </Space>
                </div>

                {/* 执行推导结论卡片 */}
                <Card
                  size="small"
                  bordered={false}
                  style={{
                    background: 'rgba(22, 119, 255, 0.05)',
                    border: '1px solid rgba(22, 119, 255, 0.2)',
                    borderRadius: 6,
                  }}
                  title={
                    <Space size={6}>
                      <FileTextOutlined style={{ color: '#1677ff' }} />
                      <span style={{ fontSize: 13, fontWeight: 600, color: 'var(--text-primary)' }}>
                        诊断输出与分析摘要 (Step Summary)
                      </span>
                    </Space>
                  }
                >
                  <Paragraph style={{ margin: 0, fontSize: 13, color: 'var(--text-primary)', lineHeight: 1.6 }}>
                    {activeNode.summary || '暂无诊断摘要'}
                  </Paragraph>
                </Card>

                {/* 结构化指标与提取字段 */}
                {activeNode.details && Object.keys(activeNode.details).length > 0 && (
                  <Card
                    size="small"
                    bordered={false}
                    style={{
                      background: 'rgba(255, 255, 255, 0.02)',
                      border: '1px solid var(--border-color)',
                      borderRadius: 6,
                    }}
                    title={
                      <Space size={6}>
                        <ToolOutlined style={{ color: '#52c41a' }} />
                        <span style={{ fontSize: 13, fontWeight: 600, color: 'var(--text-primary)' }}>
                          执行参数与结构化指标 (Extracted Attributes)
                        </span>
                      </Space>
                    }
                  >
                    <Row gutter={[12, 8]}>
                      {Object.entries(activeNode.details).map(([k, v]) => (
                        <Col span={12} key={k}>
                          <div
                            style={{
                              padding: '6px 10px',
                              background: 'rgba(0, 0, 0, 0.25)',
                              border: '1px solid rgba(255, 255, 255, 0.05)',
                              borderRadius: 4,
                              fontSize: 12,
                              display: 'flex',
                              justifyContent: 'space-between',
                              alignItems: 'center',
                            }}
                          >
                            <span style={{ color: 'var(--text-secondary)', fontFamily: 'monospace' }}>{k}</span>
                            <span style={{ color: '#52c41a', fontFamily: 'monospace', fontWeight: 500 }}>
                              {typeof v === 'object' ? JSON.stringify(v) : String(v)}
                            </span>
                          </div>
                        </Col>
                      ))}
                    </Row>
                  </Card>
                )}

                {/* 控制台排障日志 (终端视图) */}
                <div style={{ flex: 1, display: 'flex', flexDirection: 'column', gap: 6 }}>
                  <div style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)', display: 'flex', alignItems: 'center', gap: 6 }}>
                    <CodeOutlined /> 节点排查控制台日志 ({activeNode.logs?.length || 0})
                  </div>
                  <div
                    style={{
                      background: '#0d1117',
                      border: '1px solid #30363d',
                      borderRadius: 6,
                      padding: '10px 12px',
                      fontSize: 12,
                      color: '#58a6ff',
                      fontFamily: 'SFMono-Regular, Consolas, "Liberation Mono", Menlo, monospace',
                      minHeight: 110,
                      maxHeight: 160,
                      overflowY: 'auto',
                    }}
                  >
                    {activeNode.logs && activeNode.logs.length > 0 ? (
                      activeNode.logs.map((log, lIdx) => (
                        <div key={lIdx} style={{ lineHeight: 1.5 }}>
                          <span style={{ color: '#8b949e', marginRight: 8 }}>$</span>
                          <span>{log}</span>
                        </div>
                      ))
                    ) : (
                      <span style={{ color: '#8b949e' }}>等待日志输出...</span>
                    )}
                  </div>
                </div>
              </>
            ) : (
              <div style={{ textAlign: 'center', margin: 'auto', color: 'var(--text-secondary)' }}>
                请在左侧选择排障步骤查看详情
              </div>
            )}
          </div>
        </div>

        {/* 底部最终根因裁决与自愈预案报告 */}
        {result && (
          <Card
            size="small"
            bordered={false}
            style={{
              background: 'linear-gradient(135deg, rgba(22, 119, 255, 0.1) 0%, rgba(82, 196, 26, 0.1) 100%)',
              border: '1px solid rgba(22, 119, 255, 0.35)',
              borderRadius: 8,
              marginTop: 4,
            }}
          >
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 16 }}>
              <div style={{ flex: 1 }}>
                <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                  <SafetyCertificateOutlined style={{ color: '#52c41a', fontSize: 16 }} />
                  <strong style={{ fontSize: 14, color: 'var(--text-primary)' }}>
                    {result.title}
                  </strong>
                  <Tag color="success" style={{ marginLeft: 6 }}>
                    置信度 {result.confidence}%
                  </Tag>
                </div>
                <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginTop: 4, lineHeight: 1.5 }}>
                  {result.description}
                </div>
                <div style={{ marginTop: 6, display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                  <span style={{ fontSize: 11, color: 'var(--text-secondary)' }}>受影响范围:</span>
                  {result.impact_scope?.map((uri, uIdx) => (
                    <Tag key={uIdx} color="blue" icon={<ClusterOutlined />} style={{ fontSize: 11 }}>
                      {uri}
                    </Tag>
                  ))}
                </div>
              </div>

              <div style={{ textAlign: 'right', minWidth: 260 }}>
                <AntdAlert
                  type="info"
                  showIcon
                  icon={<ThunderboltOutlined style={{ color: '#1677ff' }} />}
                  message={<span style={{ fontSize: 12, fontWeight: 600 }}>推荐自愈预案</span>}
                  description={<span style={{ fontSize: 11 }}>{result.mitigation_action}</span>}
                  style={{ background: 'rgba(22, 119, 255, 0.08)', border: '1px solid rgba(22, 119, 255, 0.3)', padding: '6px 10px' }}
                />
              </div>
            </div>
          </Card>
        )}
      </div>
    </Modal>
  );
}
