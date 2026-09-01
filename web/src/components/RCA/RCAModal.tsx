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
  Tooltip,
  Table,
  Rate,
  Popover,
  Input,
} from 'antd';
import {
  AimOutlined,
  CheckCircleOutlined,
  LoadingOutlined,
  ClockCircleOutlined,
  CloseCircleOutlined,
  ThunderboltOutlined,
  ReloadOutlined,
  HistoryOutlined,
  CopyOutlined,
  StopOutlined,
  FormOutlined,
} from '@ant-design/icons';
import {
  runRCAAnalysisStream,
  cancelRCAAnalysis,
  fetchRCAReportsList,
  fetchRCAReportDetail,
  submitRCAFeedback,
  type Incident,
  type RCASOPNode,
  type RCAResult,
  type RCAReportSummary,
  type Severity,
} from '../../api/alert';

const { Text } = Typography;



function EvidenceValueRenderer({ value }: { value: any }) {
  if (value === null || value === undefined) {
    return <span style={{ color: 'var(--text-secondary)', fontStyle: 'italic' }}>-</span>;
  }
  if (typeof value === 'boolean') {
    return <Tag color={value ? 'success' : 'error'}>{value ? 'TRUE' : 'FALSE'}</Tag>;
  }
  if (typeof value === 'number') {
    return <strong style={{ color: '#fa8c16', fontFamily: 'SFMono-Regular, Consolas, Menlo, monospace' }}>{value}</strong>;
  }
  if (typeof value === 'string') {
    const s = value.trim();
    const lower = s.toLowerCase();
    if (['down', 'failed', 'error', 'critical', 'loss', 'unreachable', 'dead'].includes(lower)) {
      return <Tag color="error" style={{ fontWeight: 600, margin: 0 }}>{s.toUpperCase()}</Tag>;
    }
    if (['up', 'ok', 'active', 'success', 'normal', 'established', 'reachable', 'full'].includes(lower)) {
      return <Tag color="success" style={{ fontWeight: 600, margin: 0 }}>{s.toUpperCase()}</Tag>;
    }
    if (['warning', 'minor', 'major', 'degraded', 'flapping'].includes(lower)) {
      return <Tag color="warning" style={{ fontWeight: 600, margin: 0 }}>{s.toUpperCase()}</Tag>;
    }
    if (s.includes(':') || s.startsWith('/') || (s.includes('.') && /\d+\.\d+\.\d+\.\d+/.test(s))) {
      return <Text code style={{ fontSize: 12 }}>{s}</Text>;
    }
    return <span style={{ color: 'var(--text-primary)', wordBreak: 'break-all' }}>{s}</span>;
  }
  if (Array.isArray(value)) {
    if (value.length === 0) return <span style={{ color: 'var(--text-secondary)' }}>[]</span>;
    if (value.every((item) => typeof item === 'string' || typeof item === 'number')) {
      return (
        <Space wrap size={4}>
          {value.map((item, idx) => (
            <Tag key={idx} color="blue" style={{ fontSize: 11, margin: 0 }}>
              {String(item)}
            </Tag>
          ))}
        </Space>
      );
    }
    if (value.length > 0 && typeof value[0] === 'object' && value[0] !== null) {
      const keys = Object.keys(value[0]);
      const columns = keys.map((k) => ({
        title: k,
        dataIndex: k,
        key: k,
        render: (val: any) => <EvidenceValueRenderer value={val} />,
      }));
      return (
        <Table
          dataSource={value.map((v, i) => ({ ...v, __key: i }))}
          columns={columns}
          rowKey="__key"
          size="small"
          pagination={value.length > 5 ? { pageSize: 5, size: 'small' } : false}
          style={{ width: '100%', marginTop: 4 }}
        />
      );
    }
  }
  if (typeof value === 'object') {
    return (
      <div
        style={{
          background: 'rgba(255, 255, 255, 0.02)',
          border: '1px dashed var(--border-color)',
          borderRadius: 4,
          padding: '6px 10px',
        }}
      >
        <Row gutter={[12, 6]}>
          {Object.entries(value).map(([k, v]) => (
            <Col key={k} span={12}>
              <div style={{ fontSize: 11, color: 'var(--text-secondary)' }}>{k}:</div>
              <EvidenceValueRenderer value={v} />
            </Col>
          ))}
        </Row>
      </div>
    );
  }
  return <span>{String(value)}</span>;
}

function DiagnosticEvidenceViewer({ details }: { details: Record<string, any> }) {
  const copyJson = () => {
    navigator.clipboard.writeText(JSON.stringify(details, null, 2));
    message.success('已复制诊断证据数据到剪贴板');
  };

  const entries = Object.entries(details || {});

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
        <div style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)' }}>
          📋 诊断依据与数据
        </div>
        <Tooltip title="复制诊断数据 (JSON)">
          <Button size="small" type="text" icon={<CopyOutlined style={{ fontSize: 12, color: 'var(--text-secondary)' }} />} onClick={copyJson}>
            <span style={{ fontSize: 11, color: 'var(--text-secondary)' }}>复制数据</span>
          </Button>
        </Tooltip>
      </div>

      <div
        style={{
          background: 'rgba(0, 0, 0, 0.18)',
          border: '1px solid var(--border-color)',
          borderRadius: 6,
          padding: '10px 12px',
        }}
      >
        <Row gutter={[16, 10]}>
          {entries.map(([key, val]) => (
            <Col
              key={key}
              span={typeof val === 'object' && val !== null ? 24 : 12}
              style={{ display: 'flex', flexDirection: 'column', gap: 2 }}
            >
              <div style={{ fontSize: 11, fontWeight: 600, color: 'var(--text-secondary)', textTransform: 'capitalize' }}>
                {key.replace(/_/g, ' ')}
              </div>
              <div>
                <EvidenceValueRenderer value={val} />
              </div>
            </Col>
          ))}
        </Row>
      </div>
    </div>
  );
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
  const [canceling, setCanceling] = useState(false);
  const [selectedNodeId, setSelectedNodeId] = useState<string | null>(null);
  const [historyReports, setHistoryReports] = useState<RCAReportSummary[]>([]);
  const [selectedReportId, setSelectedReportId] = useState<number | 'live'>('live');
  const [userRating, setUserRating] = useState<number>(0);
  const [userFeedback, setUserFeedback] = useState<string>('');
  const [submittingFeedback, setSubmittingFeedback] = useState(false);
  const [popoverOpen, setPopoverOpen] = useState(false);
  const [customText, setCustomText] = useState('');
  const [tempRating, setTempRating] = useState(5);
  // 秒表：分析期间实时计时，完成后持久显示总耗时
  const [elapsedMs, setElapsedMs] = useState<number>(0);
  const timerRef = useRef<ReturnType<typeof setInterval> | null>(null);
  const startTimeRef = useRef<number>(0);
  const stepListRef = useRef<HTMLDivElement>(null);

  // 同步当前报告已保存的评价数据
  useEffect(() => {
    if (result) {
      setUserRating(result.user_rating || 0);
      setUserFeedback(result.user_feedback || '');
    } else {
      setUserRating(0);
      setUserFeedback('');
    }
  }, [result]);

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

  // 将 ms 转为人可读的耗时字符串，如 "1m 23s" 或 "850ms"
  const formatDuration = (ms: number): string => {
    if (ms <= 0) return '-';
    if (ms < 1000) return `${ms}ms`;
    const s = Math.floor(ms / 1000);
    const m = Math.floor(s / 60);
    if (m === 0) return `${s}s`;
    return `${m}m ${s % 60}s`;
  };

  // 展示耗时：实时分析时用秒表，完成/历史报告用 DB 存储值
  const displayDurationMs = (): number => {
    if (analyzing) return elapsedMs;
    if (selectedReportId !== 'live') {
      const rep = historyReports.find((r) => r.id === selectedReportId);
      return rep?.duration_ms ?? elapsedMs;
    }
    // live 已完成：用最新一条历史记录（就是刚完成的）
    return historyReports[0]?.duration_ms ?? elapsedMs;
  };

  // 展示分析
  const startAnalysis = (force = false) => {
    if (!incident) return;
    setSelectedReportId('live');
    setNodes([]);
    setResult(null);
    setSelectedNodeId(null);
    setElapsedMs(0);
    setAnalyzing(true);
    // 启动秒表
    startTimeRef.current = Date.now();
    if (timerRef.current) clearInterval(timerRef.current);
    timerRef.current = setInterval(() => {
      setElapsedMs(Date.now() - startTimeRef.current);
    }, 500);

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
          // 停止秒表
          if (timerRef.current) { clearInterval(timerRef.current); timerRef.current = null; }
          refreshHistoryList(incident.id);
        }
      },
      force
    ).catch((err) => {
      const errMsg = err instanceof Error ? err.message : String(err);
      const isCancelled = errMsg.includes('中止') || errMsg.includes('取消') || errMsg.includes('cancel');

      let updatedNodes: RCASOPNode[] = [];
      setNodes((prevNodes) => {
        updatedNodes = prevNodes.map((n) => {
          if (n.status === 'running' || n.status === 'waiting') {
            return {
              ...n,
              status: 'failed',
              summary: n.status === 'running' ? (isCancelled ? '排障步骤已被用户手动中止' : '排障执行异常中断') : '已取消执行',
              logs: [...(n.logs || []), `[SOP] 排障中断：${errMsg}`],
            };
          }
          return n;
        });
        return updatedNodes;
      });

      if (isCancelled) {
        setResult((prev) => prev || {
          incident_id: incident.id,
          root_cause_uri: incident.primary_uri,
          root_cause_type: 'ManualCancelled',
          title: `${incident.title} (已人工终止)`,
          description: '排障流程已被用户手动终止',
          confidence: 0,
          impact_scope: [incident.primary_uri],
          mitigation_action: '排障流程已人工中止，建议检查告警源并按需重新发起排查。',
          nodes: updatedNodes,
          completed_at: new Date().toISOString(),
        });
        message.warning('排障分析已中止');
      } else {
        message.error(`RCA 分析发生异常：${errMsg}`);
      }
      setAnalyzing(false);
      if (timerRef.current) { clearInterval(timerRef.current); timerRef.current = null; }
      refreshHistoryList(incident.id);
    });
  };

  // 中途取消正在运行中的排障分析
  const handleCancelAnalysis = async () => {
    if (!incident) return;
    try {
      setCanceling(true);

      // 1. 立即在前端将所有未完成的节点标记为已中止，清除 loading 状态
      let updatedNodes: RCASOPNode[] = [];
      setNodes((prevNodes) => {
        updatedNodes = prevNodes.map((n) => {
          if (n.status === 'running' || n.status === 'waiting') {
            return {
              ...n,
              status: 'failed',
              summary: n.status === 'running' ? '排障步骤已被用户手动中止' : '已取消执行',
              logs: [...(n.logs || []), '[SOP] 当前排障流程已被用户手动取消'],
            };
          }
          return n;
        });
        return updatedNodes;
      });

      // 2. 立即设置中断结论，确保底部预案与建议卡片即刻呈现
      setResult({
        incident_id: incident.id,
        root_cause_uri: incident.primary_uri,
        root_cause_type: 'ManualCancelled',
        title: `${incident.title} (已人工终止)`,
        description: '排障流程已被用户手动终止',
        confidence: 0,
        impact_scope: [incident.primary_uri],
        mitigation_action: '排障流程已人工中止，建议检查告警源并按需重新发起排查。',
        nodes: updatedNodes,
        completed_at: new Date().toISOString(),
      });
      setAnalyzing(false);
      if (timerRef.current) { clearInterval(timerRef.current); timerRef.current = null; }
      await cancelRCAAnalysis(incident.id);
      message.warning('已成功中途中止当前排障分析');

      // 4. 刷新历史列表并加载最新落库的报告
      const list = await refreshHistoryList(incident.id);
      if (list && list.length > 0) {
        handleSelectHistoryReport(list[0].id, true);
      }
    } catch (err) {
      message.error(`中止排障失败：${err instanceof Error ? err.message : '未知错误'}`);
    } finally {
      setCanceling(false);
    }
  };

  // 切换到查看某个历史版本
  const handleSelectHistoryReport = async (reportId: number, keepLive = false) => {
    if (!incident) return;
    try {
      setSelectedReportId(keepLive ? 'live' : reportId);
      const detail = await fetchRCAReportDetail(reportId);
      setResult(detail.result || null);
      setUserRating(detail.result?.user_rating || 0);
      setUserFeedback(detail.result?.user_feedback || '');
      const loadedNodes = Array.isArray(detail.nodes) ? detail.nodes : [];
      setNodes(loadedNodes);
      if (loadedNodes.length > 0) {
        setSelectedNodeId(loadedNodes[0].id);
      } else {
        setSelectedNodeId(null);
      }
    } catch (err) {
      message.error(`加载历史排障报告失败：${err instanceof Error ? err.message : '未知错误'}`);
    }
  };

  // 提交 1~5 星打分
  const handleRatingChange = async (newRating: number) => {
    const reportId = result?.report_id || (typeof selectedReportId === 'number' ? selectedReportId : historyReports[0]?.id);
    if (!reportId) {
      message.warning('当前排障记录尚未落库，暂无法评分');
      return;
    }
    try {
      setSubmittingFeedback(true);
      await submitRCAFeedback(reportId, newRating, userFeedback);
      setUserRating(newRating);
      message.success('已记录诊断评分');
      if (incident) refreshHistoryList(incident.id);
    } catch (err) {
      message.error(`评分失败: ${err instanceof Error ? err.message : '未知错误'}`);
    } finally {
      setSubmittingFeedback(false);
    }
  };

  // 切换快捷反馈标签
  const handleFeedbackTagClick = async (tagText: string) => {
    const reportId = result?.report_id || (typeof selectedReportId === 'number' ? selectedReportId : historyReports[0]?.id);
    if (!reportId) return;
    const nextFeedback = userFeedback === tagText ? '' : tagText;
    const currentRating = userRating > 0 ? userRating : 5; // 若未打星，点击正面标签默认 5 星
    try {
      setSubmittingFeedback(true);
      await submitRCAFeedback(reportId, currentRating, nextFeedback);
      setUserRating(currentRating);
      setUserFeedback(nextFeedback);
      message.success('已更新反馈标签');
      if (incident) refreshHistoryList(incident.id);
    } catch (err) {
      message.error(`保存反馈失败: ${err instanceof Error ? err.message : '未知错误'}`);
    } finally {
      setSubmittingFeedback(false);
    }
  };

  // 提交自定义评价与详细修改 (Popover)
  const handleSaveCustomFeedback = async () => {
    const reportId = result?.report_id || (typeof selectedReportId === 'number' ? selectedReportId : historyReports[0]?.id);
    if (!reportId) {
      message.warning('当前排障记录尚未落库，暂无法保存');
      return;
    }
    const finalRating = tempRating > 0 ? tempRating : (userRating > 0 ? userRating : 5);
    try {
      setSubmittingFeedback(true);
      await submitRCAFeedback(reportId, finalRating, customText.trim());
      setUserRating(finalRating);
      setUserFeedback(customText.trim());
      setPopoverOpen(false);
      message.success('已保存诊断详细评价');
      if (incident) refreshHistoryList(incident.id);
    } catch (err) {
      message.error(`保存评价失败: ${err instanceof Error ? err.message : '未知错误'}`);
    } finally {
      setSubmittingFeedback(false);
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
    const safe = Array.isArray(nodes) ? nodes : [];
    if (safe.length > 0 && (!selectedNodeId || !safe.find((n) => n.id === selectedNodeId))) {
      setSelectedNodeId(safe[safe.length - 1].id);
    }
  }, [nodes, selectedNodeId]);

  if (!incident) return null;

  const getNodeIcon = (status: RCASOPNode['status']) => {
    switch (status) {
      case 'running':
        return <LoadingOutlined style={{ color: '#1677ff', fontSize: 14 }} />;
      case 'success':
      case 'completed':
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
      case 'completed':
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
      case 'completed':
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

  const severityColor = (sev: Severity) => {
    switch (sev) {
      case 'critical':
        return 'error';
      case 'major':
        return 'volcano';
      case 'minor':
        return 'warning';
      case 'warning':
        return 'gold';
      default:
        return 'blue';
    }
  };

  // 当前安全的节点列表与选中的节点数据
  const safeNodes = Array.isArray(nodes) ? nodes : [];
  const activeNode = safeNodes.find((n) => n.id === selectedNodeId) || safeNodes[safeNodes.length - 1] || null;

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
                      const starStr = rep.user_rating && rep.user_rating > 0 ? ` [${'★'.repeat(rep.user_rating)}]` : '';
                      return {
                        label: `第 ${historyReports.length - idx} 次排查 (${timeStr})${starStr}`,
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
            <Tag color="default">已执行 {safeNodes.length} 个 SOP 节点</Tag>
            {(analyzing || result || selectedReportId !== 'live') && (
              <Tag
                icon={<span style={{ marginRight: 4 }}>⏱</span>}
                color={analyzing ? 'processing' : 'default'}
                style={{ fontVariantNumeric: 'tabular-nums' }}
              >
                {analyzing ? `计时中 ${formatDuration(elapsedMs)}` : `总耗时 ${formatDuration(displayDurationMs())}`}
              </Tag>
            )}

            {analyzing ? (
              <Popconfirm
                title="确认中止当前排障分析？"
                description="中止后 SOP 引擎将立即停止诊断并释放连接，是否继续？"
                onConfirm={handleCancelAnalysis}
                okText="确认中止"
                cancelText="继续排查"
                okButtonProps={{ danger: true }}
              >
                <Button
                  size="small"
                  danger
                  type="primary"
                  icon={<StopOutlined />}
                  loading={canceling}
                >
                  中止分析
                </Button>
              </Popconfirm>
            ) : (
              <Popconfirm
                title="确认重新排查"
                description="将重新发起一次完整的 RCA 分析，是否继续？"
                onConfirm={() => startAnalysis(true)}
                okText="确认"
                cancelText="取消"
              >
                <Button
                  size="small"
                  icon={<ReloadOutlined />}
                >
                  重新排查
                </Button>
              </Popconfirm>
            )}
          </Space>
        </div>
      }
      onCancel={onClose}
      width={1200}
      footer={[
        <Button key="close" onClick={onClose}>
          关闭
        </Button>,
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
            <Tag color={severityColor(incident.severity)} style={{ margin: 0 }}>
              {incident.severity.toUpperCase()}
            </Tag>
            <strong style={{ fontSize: 13, color: 'var(--text-primary)', textOverflow: 'ellipsis', overflow: 'hidden', whiteSpace: 'nowrap' }}>
              {incident.title}
            </strong>
          </div>
          <Space size="small">
            <span style={{ fontSize: 12, color: 'var(--text-secondary)' }}>故障源实体:</span>
            <Text code style={{ fontSize: 12 }}>{incident.primary_uri}</Text>
          </Space>
        </div>

        {/* 主工作区：左侧垂直流水线列表 + 右侧节点详情面板 */}
        <div style={{ display: 'flex', gap: 12, height: '56vh', minHeight: 440 }}>
          {/* 左侧：垂直流水线列表 */}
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
              <span>{safeNodes.length} 步骤</span>
            </div>

            {safeNodes.length === 0 && (
              <div style={{ textAlign: 'center', padding: '36px 12px', color: 'var(--text-secondary)', fontSize: 13 }}>
                {analyzing ? (
                  <>
                    <LoadingOutlined style={{ fontSize: 22, color: '#1677ff', marginBottom: 12 }} />
                    <div style={{ color: 'var(--text-primary)', fontWeight: 500 }}>正在连接排障引擎并初始化节点...</div>
                    <div style={{ fontSize: 11, marginTop: 4 }}>正在下发 AIOps 流水线任务并订阅执行链路</div>
                  </>
                ) : (
                  <>
                    <CloseCircleOutlined style={{ fontSize: 24, color: '#ff4d4f', marginBottom: 10 }} />
                    <div style={{ fontWeight: 600, color: 'var(--text-primary)', marginBottom: 4 }}>
                      未生成诊断步骤
                    </div>
                    <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginBottom: 14 }}>
                      本次排障分析因超时或外部引擎异常中断
                    </div>
                    <Button
                      type="primary"
                      size="small"
                      icon={<ReloadOutlined />}
                      onClick={() => startAnalysis(true)}
                      style={{ borderRadius: 4 }}
                    >
                      重新发起排查
                    </Button>
                  </>
                )}
              </div>
            )}

            {safeNodes.map((node, idx) => {
              const isSelected = (selectedNodeId === node.id) || (!selectedNodeId && idx === safeNodes.length - 1);
              return (
                <div
                  key={node.id}
                  onClick={() => setSelectedNodeId(node.id)}
                  style={{
                    padding: '8px 10px',
                    borderRadius: 6,
                    cursor: 'pointer',
                    background: isSelected
                      ? 'linear-gradient(135deg, rgba(22, 119, 255, 0.18) 0%, rgba(22, 119, 255, 0.08) 100%)'
                      : 'rgba(255, 255, 255, 0.02)',
                    border: isSelected
                      ? '1px solid var(--color-primary, #1677ff)'
                      : '1px solid rgba(255, 255, 255, 0.06)',
                    transition: 'all 0.2s cubic-bezier(0.4, 0, 0.2, 1)',
                    display: 'flex',
                    flexDirection: 'column',
                    gap: 4,
                  }}
                >
                  <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                    <Space size={6}>
                      {getNodeIcon(node.status)}
                      <span style={{ fontWeight: 600, fontSize: 13, color: isSelected ? 'var(--color-primary, #1677ff)' : 'var(--text-primary)' }}>
                        {idx + 1}. {node.name}
                      </span>
                    </Space>
                    <Tag color={getCategoryColor(node.category)} style={{ margin: 0, fontSize: 10, padding: '0 4px' }}>
                      {node.category?.toUpperCase() || 'SOP'}
                    </Tag>
                  </div>

                  <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', fontSize: 11, color: 'var(--text-secondary)' }}>
                    <span style={{ textOverflow: 'ellipsis', overflow: 'hidden', whiteSpace: 'nowrap', maxWidth: 260 }}>
                      {getNodeSummaryText(node)}
                    </span>
                    {node.duration_ms ? <span>{node.duration_ms}ms</span> : null}
                  </div>
                </div>
              );
            })}
          </div>

          {/* 右侧：当前节点执行日志与指标详情 */}
          <div
            style={{
              flex: 1,
              background: 'rgba(0, 0, 0, 0.2)',
              border: '1px solid var(--border-color)',
              borderRadius: 8,
              padding: 14,
              overflowY: 'auto',
              display: 'flex',
              flexDirection: 'column',
              gap: 12,
            }}
          >
            {activeNode ? (
              <>
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', borderBottom: '1px solid var(--border-color)', paddingBottom: 10 }}>
                  <Space size="middle">
                    <span style={{ fontSize: 15, fontWeight: 'bold', color: 'var(--text-primary)' }}>
                      {activeNode.name}
                    </span>
                    <Tag color={getCategoryColor(activeNode.category)}>
                      {activeNode.category?.toUpperCase()}
                    </Tag>
                  </Space>
                  <Space size="small">
                    <Badge
                      status={activeNode.status === 'running' ? 'processing' : activeNode.status === 'success' || activeNode.status === 'completed' ? 'success' : 'error'}
                      text={<span style={{ fontSize: 12, color: 'var(--text-secondary)' }}>{getNodeStatusLabel(activeNode.status)}</span>}
                    />
                    {activeNode.duration_ms ? (
                      <Tag icon={<ClockCircleOutlined />} color="default">
                        耗时 {activeNode.duration_ms}ms
                      </Tag>
                    ) : null}
                  </Space>
                </div>

                {/* 诊断结论/步骤摘要 */}
                <div style={{ padding: '8px 12px', background: 'rgba(255, 255, 255, 0.03)', borderRadius: 6, border: '1px solid rgba(255, 255, 255, 0.06)' }}>
                  <div style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)', marginBottom: 4 }}>
                    📌 步骤诊断摘要
                  </div>
                  <div style={{ fontSize: 13, color: 'var(--text-primary)', lineHeight: 1.6 }}>
                    {getNodeSummaryText(activeNode)}
                  </div>
                </div>

                {/* 诊断依据与数据 (智能结构化卡片 + 原始 JSON 双模切换) */}
                {activeNode.details && Object.keys(activeNode.details).length > 0 && (
                  <DiagnosticEvidenceViewer details={activeNode.details} />
                )}

                {/* 执行日志 */}
                {activeNode.logs && activeNode.logs.length > 0 && (
                  <div style={{ display: 'flex', flexDirection: 'column', gap: 6, flex: 1 }}>
                    <div style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)' }}>
                      📜 实时执行日志
                    </div>
                    <div
                      style={{
                        flex: 1,
                        padding: '10px 12px',
                        background: '#0d1117',
                        border: '1px solid #30363d',
                        borderRadius: 6,
                        fontFamily: 'SFMono-Regular, Consolas, Menlo, monospace',
                        fontSize: 12,
                        color: '#58a6ff',
                        overflowY: 'auto',
                        minHeight: 120,
                      }}
                    >
                      {activeNode.logs.map((log, i) => (
                        <div key={i} style={{ lineHeight: 1.6, whiteSpace: 'pre-wrap' }}>
                          <span style={{ color: '#8b949e', marginRight: 8 }}>[{i + 1}]</span>
                          {log}
                        </div>
                      ))}
                    </div>
                  </div>
                )}
              </>
            ) : (
              <div style={{ textAlign: 'center', padding: '60px 0', color: 'var(--text-secondary)' }}>
                {safeNodes.length === 0 ? '暂无可用步骤诊断详情' : '请选择左侧排障步骤以查看实时诊断日志'}
              </div>
            )}
          </div>
        </div>

        {/* 底部：排障推导结论与自愈预案卡片 */}
        {result && (() => {
          const isCancelled = result.root_cause_type === 'ManualCancelled' || (result.description && result.description.includes('中止'));
          return (
            <Card
              size="small"
              style={{
                background: isCancelled
                  ? 'linear-gradient(135deg, rgba(250, 140, 22, 0.08) 0%, rgba(255, 77, 79, 0.05) 100%)'
                  : 'linear-gradient(135deg, rgba(22, 119, 255, 0.08) 0%, rgba(82, 196, 26, 0.06) 100%)',
                border: isCancelled
                  ? '1px solid rgba(250, 140, 22, 0.35)'
                  : '1px solid rgba(22, 119, 255, 0.3)',
                borderRadius: 8,
              }}
              title={
                <Space>
                  {isCancelled ? (
                    <StopOutlined style={{ color: '#fa8c16' }} />
                  ) : (
                    <CheckCircleOutlined style={{ color: '#52c41a' }} />
                  )}
                  <span style={{ fontWeight: 'bold', color: 'var(--text-primary)' }}>
                    {isCancelled ? '排障分析已人工中止' : 'AIOps 智能根因分析结论'}
                  </span>
                  {isCancelled ? (
                    <Tag color="warning">已手动终止</Tag>
                  ) : null}
                </Space>
              }
            >
              <div style={{ display: 'flex', justifyContent: 'space-between', gap: 20, flexWrap: 'wrap' }}>
                <div style={{ flex: 1, minWidth: 320 }}>
                  <div style={{ fontSize: 13, fontWeight: 600, color: 'var(--text-primary)', marginBottom: 6 }}>
                    🎯 {isCancelled ? '关联实体:' : '根因实体:'}{' '}
                    <Text code style={{ fontSize: 13, color: isCancelled ? '#fa8c16' : '#1677ff' }}>
                      {result.root_cause_uri || incident.primary_uri}
                    </Text>
                    <Tag color={isCancelled ? 'default' : 'volcano'} style={{ marginLeft: 8 }}>
                      {result.root_cause_type || 'Unknown'}
                    </Tag>
                  </div>
                  <div style={{ fontSize: 12, color: 'var(--text-secondary)', lineHeight: 1.6 }}>
                    {result.description}
                  </div>
                  <div style={{ marginTop: 8, display: 'flex', gap: 8, flexWrap: 'wrap' }}>
                    <span style={{ fontSize: 12, color: 'var(--text-secondary)' }}>影响实体范围:</span>
                    {result.impact_scope?.map((uri) => (
                      <Tag key={uri} color="default" style={{ fontSize: 11 }}>
                        {uri}
                      </Tag>
                    ))}
                  </div>
                </div>

                <div style={{ textAlign: 'right', minWidth: 260 }}>
                  <AntdAlert
                    type={isCancelled ? 'warning' : 'info'}
                    showIcon
                    icon={isCancelled ? <StopOutlined style={{ color: '#fa8c16' }} /> : <ThunderboltOutlined style={{ color: '#1677ff' }} />}
                    message={<span style={{ fontSize: 12, fontWeight: 600 }}>{isCancelled ? '排障建议' : '推荐自愈预案'}</span>}
                    description={<span style={{ fontSize: 11 }}>{result.mitigation_action || (isCancelled ? '流程已中止，建议检查告警源并按需重新发起排查。' : '暂无预案')}</span>}
                    style={{
                      background: isCancelled ? 'rgba(250, 140, 22, 0.08)' : 'rgba(22, 119, 255, 0.08)',
                      border: isCancelled ? '1px solid rgba(250, 140, 22, 0.3)' : '1px solid rgba(22, 119, 255, 0.3)',
                      padding: '6px 10px',
                    }}
                  />
                </div>
              </div>

              {/* 运维专家评价与打分区 */}
              {!isCancelled && (
                <div
                  style={{
                    marginTop: 12,
                    paddingTop: 10,
                    borderTop: '1px dashed var(--border-color)',
                    display: 'flex',
                    flexDirection: 'column',
                    gap: 8,
                  }}
                >
                  <div
                    style={{
                      display: 'flex',
                      justifyContent: 'space-between',
                      alignItems: 'center',
                      flexWrap: 'wrap',
                      gap: 10,
                    }}
                  >
                    <Space size="middle" align="center">
                      <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)' }}>
                        ⭐ 诊断效果评价:
                      </span>
                      <Rate
                        disabled={submittingFeedback || analyzing}
                        value={userRating}
                        onChange={handleRatingChange}
                        tooltips={['根因误判', '建议不准', '基本可用', '符合预期', '非常准确']}
                        style={{ fontSize: 15 }}
                      />
                      <span style={{ fontSize: 12, color: userRating > 0 ? '#faad14' : 'var(--text-secondary)' }}>
                        {userRating === 5 && '🌟 非常准确'}
                        {userRating === 4 && '👍 符合预期'}
                        {userRating === 3 && '👌 基本可用'}
                        {userRating === 2 && '👎 建议不准'}
                        {userRating === 1 && '❌ 根因误判'}
                        {userRating === 0 && '(点击星级打分)'}
                      </span>
                    </Space>

                    {/* 快捷标签与自定义修改按钮 */}
                    <div style={{ display: 'flex', alignItems: 'center', gap: 12, flexWrap: 'wrap' }}>
                      {/* 快捷标签 */}
                      <Space size={6} wrap align="center">
                        <span style={{ fontSize: 11, color: 'var(--text-secondary)' }}>快捷标签:</span>
                        {(userRating >= 4 || userRating === 0 ? [
                          '🎯 根因准',
                          '⚡ 排查快',
                          '🛠️ 预案有效',
                          '✅ 建议清晰',
                        ] : [
                          '❌ 根因误判',
                          '⚠️ 步骤不全',
                          '🐌 耗时过长',
                          '❓ 建议不可行',
                        ]).map((tag) => {
                          const isSelected = userFeedback === tag || userFeedback.includes(tag);
                          return (
                            <Tag
                              key={tag}
                              color={isSelected ? (userRating >= 4 || userRating === 0 ? 'blue' : 'volcano') : 'default'}
                              onClick={() => handleFeedbackTagClick(tag)}
                              style={{
                                cursor: submittingFeedback ? 'not-allowed' : 'pointer',
                                fontSize: 11,
                                padding: '1px 8px',
                                userSelect: 'none',
                                transition: 'all 0.2s',
                              }}
                            >
                              {tag}
                            </Tag>
                          );
                        })}
                      </Space>

                      {/* 自定义深度评价 Popover 浮层 */}
                      <Popover
                        content={
                          <div style={{ width: 340, display: 'flex', flexDirection: 'column', gap: 12, padding: '4px 0' }}>
                            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                              <span style={{ fontSize: 13, fontWeight: 600, color: 'var(--text-primary)' }}>
                                📝 诊断评价与详细反馈
                              </span>
                              <Rate
                                value={tempRating}
                                onChange={setTempRating}
                                tooltips={['根因误判', '建议不准', '基本可用', '符合预期', '非常准确']}
                                style={{ fontSize: 14 }}
                              />
                            </div>

                            <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
                              <span style={{ fontSize: 11, color: 'var(--text-secondary)' }}>快捷原因标签 (点击快速追加):</span>
                              <Space size={4} wrap>
                                {(tempRating >= 4 ? [
                                  '🎯 根因准',
                                  '⚡ 排查快',
                                  '🛠️ 预案有效',
                                  '✅ 建议清晰',
                                ] : [
                                  '❌ 根因误判',
                                  '⚠️ 步骤不全',
                                  '🐌 耗时过长',
                                  '❓ 建议不可行',
                                ]).map((tag) => (
                                  <Tag
                                    key={tag}
                                    color={customText.includes(tag) ? (tempRating >= 4 ? 'blue' : 'volcano') : 'default'}
                                    onClick={() => {
                                      if (customText.includes(tag)) {
                                        setCustomText(customText.replace(tag, '').replace(/\s+/g, ' ').trim());
                                      } else {
                                        setCustomText(customText ? `${customText} ${tag}` : tag);
                                      }
                                    }}
                                    style={{ cursor: 'pointer', fontSize: 11, padding: '0 6px', margin: 0 }}
                                  >
                                    {tag}
                                  </Tag>
                                ))}
                              </Space>
                            </div>

                            <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
                              <span style={{ fontSize: 11, color: 'var(--text-secondary)' }}>自定义说明 / 实际根因:</span>
                              <Input.TextArea
                                rows={3}
                                maxLength={300}
                                showCount
                                placeholder="可在此输入现场排查出的实际故障根因或排障改进建议..."
                                value={customText}
                                onChange={(e) => setCustomText(e.target.value)}
                                style={{ fontSize: 12 }}
                              />
                            </div>

                            <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8, marginTop: 4 }}>
                              <Button size="small" onClick={() => setPopoverOpen(false)}>
                                取消
                              </Button>
                              <Button
                                size="small"
                                type="primary"
                                loading={submittingFeedback}
                                onClick={handleSaveCustomFeedback}
                              >
                                保存评价
                              </Button>
                            </div>
                          </div>
                        }
                        title={null}
                        trigger="click"
                        open={popoverOpen}
                        onOpenChange={(open) => {
                          if (open) {
                            setTempRating(userRating > 0 ? userRating : 5);
                            setCustomText(userFeedback || '');
                          }
                          setPopoverOpen(open);
                        }}
                        placement="topLeft"
                      >
                        <Button
                          size="small"
                          type={userFeedback && !['🎯 根因准', '⚡ 排查快', '🛠️ 预案有效', '✅ 建议清晰', '❌ 根因误判', '⚠️ 步骤不全', '🐌 耗时过长', '❓ 建议不可行'].includes(userFeedback) ? 'primary' : 'default'}
                          ghost={Boolean(userFeedback && !['🎯 根因准', '⚡ 排查快', '🛠️ 预案有效', '✅ 建议清晰', '❌ 根因误判', '⚠️ 步骤不全', '🐌 耗时过长', '❓ 建议不可行'].includes(userFeedback))}
                          icon={<FormOutlined />}
                          style={{ fontSize: 12, height: 26, padding: '0 8px' }}
                        >
                          {userFeedback ? '修改评价/说明' : '自定义说明'}
                        </Button>
                      </Popover>
                    </div>
                  </div>

                  {/* 详细评价内容回显栏 */}
                  {userFeedback && (
                    <div
                      style={{
                        fontSize: 12,
                        color: 'var(--text-secondary)',
                        background: 'rgba(255, 255, 255, 0.02)',
                        border: '1px dashed var(--border-color)',
                        padding: '4px 10px',
                        borderRadius: 4,
                        display: 'flex',
                        alignItems: 'center',
                        justifyContent: 'space-between',
                      }}
                    >
                      <span style={{ wordBreak: 'break-all' }}>
                        💬 <strong style={{ color: 'var(--text-primary)' }}>评价备注:</strong> {userFeedback}
                      </span>
                    </div>
                  )}
                </div>
              )}
            </Card>
          );
        })()}
      </div>
    </Modal>
  );
}
