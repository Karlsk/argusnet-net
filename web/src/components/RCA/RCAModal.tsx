import { useState, useEffect, useRef, useMemo } from 'react';
import {
  Modal,
  Tag,
  Button,
  Space,
  Typography,
  Badge,
  Alert as AntdAlert,
  Select,
  Popconfirm,
  message,
  Tooltip,
  Rate,
  Popover,
  Input,
  Tabs,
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
  ApartmentOutlined,
  BranchesOutlined,
  FileTextOutlined,
  LineChartOutlined,
} from '@ant-design/icons';
import {
  runRCAAnalysisStream,
  cancelRCAAnalysis,
  fetchRCAReportsList,
  fetchRCAReportDetail,
  submitRCAFeedback,
  parseSubWorkflowInfo,
  type Incident,
  type RCASOPNode,
  type RCAResult,
  type RCAReportSummary,
  type Severity,
} from '../../api/alert';
import { AIReasoningViewer } from './AIReasoningViewer';
import { TelemetryMetricCard } from '../Metrics/TelemetryMetricCard';

const { Text } = Typography;

// 提取诊断摘要简明文本（用于默认小篇幅卡片展示，去除复杂符号并截断）
function cleanSummarySnippet(content?: string, maxLen = 130): string {
  if (!content) return '诊断分析已完成，暂无补充推导说明。';
  const clean = content
    .replace(/```[\s\S]*?```/g, '[日志/证据]')
    .replace(/`([^`]+)`/g, '$1')
    .replace(/#{1,6}\s+/g, '')
    .replace(/\*\*([^*]+)\*\*/g, '$1')
    .replace(/\*([^*]+)\*/g, '$1')
    .replace(/\s+/g, ' ')
    .trim();
  if (clean.length <= maxLen) return clean;
  return clean.slice(0, maxLen) + '...';
}

// 深度反转义与智能预清洗（提取 markdown 代码块中的 JSON 或转义的嵌套 JSON 字符串）
function cleanAndNormalizeData(data: any): any {
  if (data === null || data === undefined) return data;
  if (typeof data === 'string') {
    const trimmed = data.trim();
    // 处理 ```json ... ``` 或 ``` ... ``` 包裹的代码块
    const codeBlockMatch = trimmed.match(/^```(?:json)?\s*([\s\S]*?)\s*```$/i);
    const candidate = codeBlockMatch ? codeBlockMatch[1].trim() : trimmed;
    if (
      (candidate.startsWith('{') && candidate.endsWith('}')) ||
      (candidate.startsWith('[') && candidate.endsWith(']'))
    ) {
      try {
        const parsed = JSON.parse(candidate);
        return cleanAndNormalizeData(parsed);
      } catch {
        // 尝试去除首尾多余引号后再解析
        try {
          if (candidate.startsWith('"') && candidate.endsWith('"')) {
            const unquoted = JSON.parse(candidate);
            if (typeof unquoted === 'string') {
              return cleanAndNormalizeData(unquoted);
            }
          }
        } catch {
          // 降级保留原字符串
        }
      }
    }
    return data;
  }
  if (Array.isArray(data)) {
    return data.map(cleanAndNormalizeData);
  }
  if (typeof data === 'object') {
    const cleaned: Record<string, any> = {};
    for (const [k, v] of Object.entries(data)) {
      cleaned[k] = cleanAndNormalizeData(v);
    }
    return cleaned;
  }
  return data;
}

// 现代化语法高亮渲染器 (VS Code Dark+ 风格)
function renderHighlightedJson(jsonStr: string): React.ReactNode[] {
  const regex = /("(\\u[a-zA-Z0-9]{4}|\\[^u]|[^\\"])*"(\s*:)?|\b(true|false|null)\b|-?\d+(?:\.\d*)?(?:[eE][+\-]?\d+)?)/g;
  const nodes: React.ReactNode[] = [];
  let lastIndex = 0;

  let match: RegExpExecArray | null;
  while ((match = regex.exec(jsonStr)) !== null) {
    const prevText = jsonStr.slice(lastIndex, match.index);
    if (prevText) {
      nodes.push(
        <span key={`txt-${lastIndex}`} style={{ color: '#8b949e' }}>
          {prevText}
        </span>
      );
    }
    lastIndex = regex.lastIndex;
    const token = match[0];

    if (/^"/.test(token)) {
      if (/:$/.test(token)) {
        // 对象键名 (Key: 浅天蓝)
        const keyName = token.slice(0, -1);
        nodes.push(
          <span key={`k-${match.index}`} style={{ color: '#79c0ff', fontWeight: 500 }}>
            {keyName}
          </span>
        );
        nodes.push(
          <span key={`c-${match.index}`} style={{ color: '#8b949e' }}>
            :
          </span>
        );
      } else {
        // 字符串值 (String: 柔和浅绿)
        nodes.push(
          <span key={`s-${match.index}`} style={{ color: '#a5d6ff' }}>
            {token}
          </span>
        );
      }
    } else if (/true|false/.test(token)) {
      // 布尔值 (Boolean: 珊瑚粉橙)
      nodes.push(
        <span key={`b-${match.index}`} style={{ color: '#ff7b72', fontWeight: 600 }}>
          {token}
        </span>
      );
    } else if (/null/.test(token)) {
      // null (灰色斜体)
      nodes.push(
        <span key={`n-${match.index}`} style={{ color: '#ffa657', fontStyle: 'italic' }}>
          {token}
        </span>
      );
    } else {
      // 数字 (Number: 亮黄绿)
      nodes.push(
        <span key={`num-${match.index}`} style={{ color: '#7ee787' }}>
          {token}
        </span>
      );
    }
  }

  const remaining = jsonStr.slice(lastIndex);
  if (remaining) {
    nodes.push(
      <span key="tail" style={{ color: '#8b949e' }}>
        {remaining}
      </span>
    );
  }

  return nodes;
}

// 诊断依据与数据 JSON 终端查看器 (方案 A)
function DiagnosticEvidenceViewer({ details }: { details: Record<string, any> }) {
  const [isCollapsed, setIsCollapsed] = useState(false);

  // 深度解析清洗后的数据并美化格式化为 JSON 字符串
  const { jsonString, keysCount } = useMemo(() => {
    const cleaned = cleanAndNormalizeData(details || {});
    const count = Object.keys(cleaned).length;
    return {
      jsonString: JSON.stringify(cleaned, null, 2),
      keysCount: count,
    };
  }, [details]);

  const copyJson = () => {
    navigator.clipboard.writeText(jsonString);
    message.success('已复制诊断数据 (JSON) 到剪贴板');
  };

  const highlightedContent = useMemo(() => {
    return renderHighlightedJson(jsonString);
  }, [jsonString]);

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
      {/* 头部标题与操作栏 */}
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
        <Space size={6}>
          <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)' }}>
            📋 诊断依据与数据 (JSON)
          </span>
          <Tag
            color="default"
            style={{
              fontSize: 10,
              margin: 0,
              padding: '0 5px',
              background: 'rgba(255, 255, 255, 0.06)',
              borderColor: 'rgba(255, 255, 255, 0.1)',
              color: 'var(--text-secondary)',
            }}
          >
            {keysCount} 个字段
          </Tag>
        </Space>

        <Space size={4}>
          <Button
            size="small"
            type="text"
            onClick={() => setIsCollapsed(!isCollapsed)}
            style={{ fontSize: 11, color: 'var(--text-secondary)', padding: '0 6px', height: 22 }}
          >
            {isCollapsed ? '展开' : '折叠'}
          </Button>
          <Tooltip title="一键复制格式化 JSON">
            <Button
              size="small"
              type="text"
              icon={<CopyOutlined style={{ fontSize: 12, color: 'var(--text-secondary)' }} />}
              onClick={copyJson}
              style={{ padding: '0 6px', height: 22 }}
            >
              <span style={{ fontSize: 11, color: 'var(--text-secondary)' }}>复制 JSON</span>
            </Button>
          </Tooltip>
        </Space>
      </div>

      {/* JSON 控制台视图 */}
      {!isCollapsed && (
        <div
          style={{
            background: '#0d1117',
            border: '1px solid #30363d',
            borderRadius: 6,
            padding: '10px 12px',
            fontFamily: "'JetBrains Mono', 'Fira Code', SFMono-Regular, Consolas, Menlo, monospace",
            fontSize: 12,
            lineHeight: 1.5,
            color: '#c9d1d9',
            overflowX: 'auto',
            overflowY: 'auto',
            maxHeight: 280,
            whiteSpace: 'pre',
            tabSize: 2,
            boxSizing: 'border-box',
          }}
        >
          {highlightedContent}
        </div>
      )}
    </div>
  );
}

interface RCAModalProps {
  open: boolean;
  incident: Incident | null;
  onClose: () => void;
  /** 当该事件正在进行/结束排查时触发状态变更回调 */
  onAnalyzingChange?: (incidentId: string, analyzing: boolean) => void;
}

export default function RCAModal({ open, incident, onClose, onAnalyzingChange }: RCAModalProps) {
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
  // 是否展开完整沉浸式诊断报告视图（默认收起为小篇幅报告，同时展示流水线；支持点击展开）
  const [isReportExpanded, setIsReportExpanded] = useState<boolean>(false);
  // 设备性能遥测弹层状态与目标实体
  const [telemetryModalVisible, setTelemetryModalVisible] = useState<boolean>(false);
  const [telemetryTarget, setTelemetryTarget] = useState<string>('');
  // 流水线并发分支 Tab 当前激活的 key（对应具体 sub_workflow_id）
  const [activeTabKey, setActiveTabKey] = useState<string>('');
  // 秒表：分析期间实时计时，完成后持久显示总耗时
  const [elapsedMs, setElapsedMs] = useState<number>(0);
  const timerRef = useRef<ReturnType<typeof setInterval> | null>(null);
  const startTimeRef = useRef<number>(0);
  const stepListRef = useRef<HTMLDivElement>(null);

  // 遥测观测候选实体列表（根因实体 + 受波及实体）
  const telemetryCandidateTargets = useMemo(() => {
    const list: string[] = [];
    const primary = result?.root_cause_uri || incident?.primary_uri;
    if (primary) list.push(primary);
    if (result?.impact_scope && Array.isArray(result.impact_scope)) {
      result.impact_scope.forEach((uri) => {
        if (uri && !list.includes(uri)) {
          list.push(uri);
        }
      });
    }
    return list;
  }, [result, incident]);

  const activeTelemetryTarget = telemetryTarget || telemetryCandidateTargets[0] || '';

  const handleOpenTelemetry = (target?: string) => {
    if (target) {
      setTelemetryTarget(target);
    } else if (!telemetryTarget && telemetryCandidateTargets.length > 0) {
      setTelemetryTarget(telemetryCandidateTargets[0]);
    }
    setTelemetryModalVisible(true);
  };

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

  // 格式化报告时间为 YYYY-MM-DD HH:mm:ss
  const formatReportTime = (timeStr?: string): string => {
    if (!timeStr) return '';
    const d = new Date(timeStr);
    if (isNaN(d.getTime())) return timeStr;
    const pad = (n: number) => String(n).padStart(2, '0');
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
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
    setIsReportExpanded(false);
    onAnalyzingChange?.(incident.id, true);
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
          onAnalyzingChange?.(incident.id, false);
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
      onAnalyzingChange?.(incident.id, false);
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
      onAnalyzingChange?.(incident.id, false);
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
    switch (category?.toLowerCase()) {
      case 'llm':
      case 'ai_decision':
        return 'purple';
      case 'mcp':
      case 'telemetry':
        return 'blue';
      case 'plan':
      case 'topology':
        return 'cyan';
      case 'python':
        return 'geekblue';
      case 'workflow':
        return 'orange';
      case 'system':
        return 'default';
      case 'cancel':
        return 'error';
      case 'protocol':
        return 'orange';
      case 'change':
        return 'gold';
      default:
        return 'blue';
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

  // 按照阶段和并发子工作流组织节点（主干分诊 -> 并发分支Tab -> 汇总聚合合体）
  const triageNodes: RCASOPNode[] = [];
  const summaryNodes: RCASOPNode[] = [];
  const subWorkflowMap = new Map<string, RCASOPNode[]>();

  let hasSeenSubWorkflow = false;

  safeNodes.forEach((n) => {
    if (n.sub_workflow_id && n.sub_workflow_id.trim() !== '') {
      hasSeenSubWorkflow = true;
      if (!subWorkflowMap.has(n.sub_workflow_id)) {
        subWorkflowMap.set(n.sub_workflow_id, []);
      }
      subWorkflowMap.get(n.sub_workflow_id)!.push(n);
    } else {
      const isExplicitSummary =
        n.stage === 'summary' ||
        n.stage === 'agg' ||
        n.stage === 'aggregate' ||
        n.stage === 'aggregator' ||
        n.stage === 'conclusion';
      const isExplicitTriage = n.stage === 'triage';

      if (isExplicitSummary) {
        summaryNodes.push(n);
      } else if (isExplicitTriage) {
        triageNodes.push(n);
      } else if (hasSeenSubWorkflow) {
        // 在子工作流之后出现的无 sub_workflow_id 节点归入 agg/summary 合体阶段
        summaryNodes.push(n);
      } else {
        // 在子工作流出现之前归入 triage 分诊主干
        triageNodes.push(n);
      }
    }
  });

  const subWorkflowEntries = Array.from(subWorkflowMap.entries());
  const hasSubWorkflows = subWorkflowEntries.length > 0;

  // 保证当前激活的 Tab Key 指向合法的子流程分支（无需在 early-return 后使用 useEffect）
  const effectiveActiveKey =
    activeTabKey && subWorkflowMap.has(activeTabKey)
      ? activeTabKey
      : subWorkflowEntries[0]?.[0] || '';

  // 改用 Tab 布局后，流水线区域宽度固定，Modal 宽度统一
  const modalWidth = 1200;
  const pipelineWidth = 380;

  const activeNode =
    safeNodes.find((n) => n.id === selectedNodeId) ||
    safeNodes[safeNodes.length - 1] ||
    null;

  // 统一渲染单个排障卡片
  const renderNodeCard = (
    node: RCASOPNode,
    displayIndex: number | string,
    customTag?: React.ReactNode
  ) => {
    const isSelected = selectedNodeId === node.id || (!selectedNodeId && node.id === activeNode?.id);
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
          <Space size={6} style={{ overflow: 'hidden' }}>
            {getNodeIcon(node.status)}
            <span
              style={{
                fontWeight: 600,
                fontSize: 12,
                color: isSelected ? 'var(--color-primary, #1677ff)' : 'var(--text-primary)',
                overflow: 'hidden',
                textOverflow: 'ellipsis',
                whiteSpace: 'nowrap',
                maxWidth: 200,
              }}
              title={node.name}
            >
              {typeof displayIndex === 'number' ? `${displayIndex}. ` : displayIndex}
              {node.name}
            </span>
          </Space>
          {customTag || (
            <Tag
              color={getCategoryColor(node.category)}
              style={{ margin: 0, fontSize: 10, padding: '0 4px', flexShrink: 0 }}
            >
              {node.category?.toUpperCase() || 'SOP'}
            </Tag>
          )}
        </div>
        <div
          style={{
            display: 'flex',
            justifyContent: 'space-between',
            alignItems: 'center',
            fontSize: 11,
            color: 'var(--text-secondary)',
          }}
        >
          <span
            style={{
              overflow: 'hidden',
              textOverflow: 'ellipsis',
              whiteSpace: 'nowrap',
              maxWidth: 240,
            }}
          >
            {getNodeSummaryText(node)}
          </span>
          {node.duration_ms ? (
            <span style={{ flexShrink: 0, fontFamily: 'monospace' }}>{node.duration_ms}ms</span>
          ) : null}
        </div>
      </div>
    );
  };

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
            {(() => {
              const currentReportTime =
                selectedReportId !== 'live'
                  ? historyReports.find((r) => r.id === selectedReportId)?.completed_at ||
                    historyReports.find((r) => r.id === selectedReportId)?.created_at
                  : result?.completed_at;
              if (!currentReportTime) return null;
              return (
                <Tag icon={<ClockCircleOutlined />} color="default">
                  报告时间: {formatReportTime(currentReportTime)}
                </Tag>
              );
            })()}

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
      width={modalWidth}
      footer={[
        <Button key="close" onClick={onClose}>
          关闭
        </Button>,
      ]}
      style={{ top: 16 }}
      styles={{
        body: {
          padding: '10px 16px',
          height: 'calc(88vh - 40px)',
          maxHeight: 'calc(100vh - 80px)',
          overflow: 'hidden',
          display: 'flex',
          flexDirection: 'column',
        },
      }}
    >
      <div style={{ display: 'flex', flexDirection: 'column', gap: 10, height: '100%', overflow: 'hidden' }}>
        {/* 顶部：置顶根因看板（默认篇幅精简适中，同时展示流水线；支持点击一键展开沉浸大报告） */}
        {result ? (() => {
          const isCancelled = result.root_cause_type === 'ManualCancelled' || (result.description && result.description.includes('中止'));
          return (
            <div
              style={{
                padding: isReportExpanded ? '6px 12px' : '8px 12px',
                background: isCancelled
                  ? 'linear-gradient(135deg, rgba(250, 140, 22, 0.08) 0%, rgba(255, 77, 79, 0.04) 100%)'
                  : 'linear-gradient(135deg, rgba(22, 119, 255, 0.08) 0%, rgba(82, 196, 26, 0.05) 100%)',
                border: isCancelled
                  ? '1px solid rgba(250, 140, 22, 0.35)'
                  : '1px solid rgba(22, 119, 255, 0.3)',
                borderRadius: 8,
                display: 'flex',
                flexDirection: 'column',
                gap: 6,
                flexShrink: 0,
              }}
            >
              {/* 第一行：事件与根因信息 Header + 展开/收起主控制按钮 */}
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: 6 }}>
                <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
                  <Tag color={severityColor(incident.severity)} style={{ margin: 0, fontSize: 11 }}>
                    {incident.severity.toUpperCase()}
                  </Tag>
                  <strong style={{ fontSize: 13, color: 'var(--text-primary)' }}>
                    {incident.title}
                  </strong>
                  <span style={{ color: 'var(--border-color)', margin: '0 2px' }}>|</span>
                  <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-primary)' }}>
                    {isCancelled ? '关联实体:' : '根因实体:'}{' '}
                    <Text code style={{ fontSize: 12, color: isCancelled ? '#fa8c16' : '#1677ff' }}>
                      {result.root_cause_uri || incident.primary_uri}
                    </Text>
                  </span>
                  <Tag color={isCancelled ? 'default' : 'volcano'} style={{ margin: 0, fontSize: 11 }}>
                    {result.root_cause_type || 'Unknown'}
                  </Tag>
                  {isCancelled && <Tag color="warning" style={{ margin: 0, fontSize: 11 }}>已手动终止</Tag>}
                </div>

                <div style={{ display: 'flex', alignItems: 'center', gap: 10, flexWrap: 'wrap' }}>
                  {result.completed_at && (
                    <span style={{ fontSize: 11, color: 'var(--text-secondary)', whiteSpace: 'nowrap' }}>
                      <ClockCircleOutlined style={{ marginRight: 4, color: '#1677ff' }} />
                      <span style={{ fontFamily: 'monospace' }}>{formatReportTime(result.completed_at)}</span>
                    </span>
                  )}

                  <Button
                    size="small"
                    icon={<LineChartOutlined style={{ color: '#06b6d4' }} />}
                    onClick={() => handleOpenTelemetry()}
                  >
                    时序遥测
                  </Button>

                  <Button
                    type={isReportExpanded ? 'default' : 'primary'}
                    size="small"
                    icon={isReportExpanded ? <ApartmentOutlined /> : <FileTextOutlined />}
                    onClick={() => setIsReportExpanded(!isReportExpanded)}
                    style={{ fontWeight: 500 }}
                  >
                    {isReportExpanded ? '收起报告 / 查看流水线' : '📖 展开完整诊断报告'}
                  </Button>
                </div>
              </div>

              {/* 第二行与第三行：仅在默认小篇幅模式下常驻展示（篇幅紧凑精致，无需内滚抠字） */}
              {!isReportExpanded && (
                <>
                  <div style={{ display: 'flex', justifyContent: 'space-between', gap: 12, alignItems: 'flex-start' }}>
                    {/* 左侧：核心推导摘要 */}
                    <div style={{ flex: 1, minWidth: 280, display: 'flex', flexDirection: 'column', gap: 4 }}>
                      <div style={{ fontSize: 12, color: 'var(--text-primary)', lineHeight: '18px' }}>
                        <span style={{ color: 'var(--text-secondary)', marginRight: 4 }}>💡 诊断结论:</span>
                        <span>{cleanSummarySnippet(result.description, 130)}</span>
                        <Button
                          type="link"
                          size="small"
                          onClick={() => setIsReportExpanded(true)}
                          style={{ padding: '0 4px', fontSize: 11, height: 'auto', fontWeight: 500 }}
                        >
                          展开推理全文 ↗
                        </Button>
                      </div>

                      {result.impact_scope && result.impact_scope.length > 0 && (
                        <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap', alignItems: 'center' }}>
                          <span style={{ fontSize: 11, color: 'var(--text-secondary)' }}>受波及实体:</span>
                          {result.impact_scope.slice(0, 4).map((uri) => (
                            <Tag key={uri} color="default" style={{ fontSize: 10, margin: 0, padding: '0 4px' }}>
                              {uri}
                            </Tag>
                          ))}
                          {result.impact_scope.length > 4 && (
                            <span style={{ fontSize: 10, color: 'var(--text-secondary)' }}>+{result.impact_scope.length - 4}</span>
                          )}
                        </div>
                      )}
                    </div>

                    {/* 右侧：推荐自愈预案（紧凑展示） */}
                    <div style={{ width: 320, minWidth: 240, flexShrink: 0 }}>
                      <AntdAlert
                        type={isCancelled ? 'warning' : 'info'}
                        showIcon
                        icon={isCancelled ? <StopOutlined style={{ color: '#fa8c16' }} /> : <ThunderboltOutlined style={{ color: '#1677ff' }} />}
                        message={<span style={{ fontSize: 11, fontWeight: 600 }}>{isCancelled ? '排障建议' : '推荐自愈预案'}</span>}
                        description={
                          <div style={{ fontSize: 11, maxHeight: 36, overflow: 'hidden', textOverflow: 'ellipsis', lineHeight: '16px', display: '-webkit-box', WebkitLineClamp: 2, WebkitBoxOrient: 'vertical' }}>
                            {result.mitigation_action || (isCancelled ? '流程已中止，建议检查告警源并按需重新发起排查。' : '暂无预案')}
                          </div>
                        }
                        style={{
                          background: isCancelled ? 'rgba(250, 140, 22, 0.08)' : 'rgba(22, 119, 255, 0.08)',
                          border: isCancelled ? '1px solid rgba(250, 140, 22, 0.3)' : '1px solid rgba(22, 119, 255, 0.3)',
                          padding: '3px 8px',
                        }}
                      />
                    </div>
                  </div>

                  {/* 第三行：专家打分与快捷反馈条（若非中止） */}
                  {!isCancelled && (
                    <div
                      style={{
                        paddingTop: 4,
                        borderTop: '1px dashed var(--border-color)',
                        display: 'flex',
                        justifyContent: 'space-between',
                        alignItems: 'center',
                        flexWrap: 'wrap',
                        gap: 6,
                      }}
                    >
                      <Space size="small" align="center">
                        <span style={{ fontSize: 11, fontWeight: 600, color: 'var(--text-secondary)' }}>
                          ⭐ 诊断效果评价:
                        </span>
                        <Rate
                          disabled={submittingFeedback || analyzing}
                          value={userRating}
                          onChange={handleRatingChange}
                          tooltips={['根因误判', '建议不准', '基本可用', '符合预期', '非常准确']}
                          style={{ fontSize: 13 }}
                        />
                        <span style={{ fontSize: 11, color: userRating > 0 ? '#faad14' : 'var(--text-secondary)' }}>
                          {userRating === 5 && '🌟 非常准确'}
                          {userRating === 4 && '👍 符合预期'}
                          {userRating === 3 && '👌 基本可用'}
                          {userRating === 2 && '👎 建议不准'}
                          {userRating === 1 && '❌ 根因误判'}
                          {userRating === 0 && '(点击星级打分)'}
                        </span>
                      </Space>

                      <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                        <Space size={4} wrap align="center">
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
                                  fontSize: 10,
                                  padding: '0 6px',
                                  margin: 0,
                                  userSelect: 'none',
                                  lineHeight: '18px',
                                }}
                              >
                                {tag}
                              </Tag>
                            );
                          })}
                        </Space>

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
                          placement="bottomRight"
                        >
                          <Button
                            size="small"
                            type={userFeedback && !['🎯 根因准', '⚡ 排查快', '🛠️ 预案有效', '✅ 建议清晰', '❌ 根因误判', '⚠️ 步骤不全', '🐌 耗时过长', '❓ 建议不可行'].includes(userFeedback) ? 'primary' : 'default'}
                            ghost={Boolean(userFeedback && !['🎯 根因准', '⚡ 排查快', '🛠️ 预案有效', '✅ 建议清晰', '❌ 根因误判', '⚠️ 步骤不全', '🐌 耗时过长', '❓ 建议不可行'].includes(userFeedback))}
                            icon={<FormOutlined />}
                            style={{ fontSize: 11, height: 20, padding: '0 6px' }}
                          >
                            {userFeedback ? '修改评价' : '详细评价'}
                          </Button>
                        </Popover>

                        {userFeedback && (
                          <span style={{ fontSize: 11, color: 'var(--text-secondary)', maxWidth: 200, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                            💬 {userFeedback}
                          </span>
                        )}
                      </div>
                    </div>
                  )}
                </>
              )}
            </div>
          );
        })() : (
          /* 无结果时：精简事件卡片 */
          <div
            style={{
              padding: '6px 12px',
              background: 'rgba(255, 255, 255, 0.03)',
              border: '1px solid var(--border-color)',
              borderRadius: 8,
              display: 'flex',
              justifyContent: 'space-between',
              alignItems: 'center',
              flexShrink: 0,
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
        )}

        {/* 主工作区：根据 isReportExpanded 切换沉浸式报告工作台 vs SOP 流水线双栏视图 */}
        {isReportExpanded && result ? (() => {
          const isCancelled = result.root_cause_type === 'ManualCancelled' || (result.description && result.description.includes('中止'));
          return (
            <div
              style={{
                flex: 1,
                minHeight: 320,
                overflowY: 'auto',
                display: 'flex',
                flexDirection: 'column',
                gap: 14,
                padding: '16px 20px',
                background: 'rgba(0, 0, 0, 0.15)',
                borderRadius: 8,
                border: '1px solid var(--border-color)',
              }}
            >
              {/* 沉浸工作台头部 */}
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', borderBottom: '1px solid rgba(255, 255, 255, 0.08)', paddingBottom: 10 }}>
                <Space size={8}>
                  <FileTextOutlined style={{ color: '#1677ff', fontSize: 16 }} />
                  <span style={{ fontSize: 15, fontWeight: 600, color: 'var(--text-primary)' }}>
                    智能排障诊断报告与处置方案
                  </span>
                  <Tag color="cyan">SOP 探针节点: {safeNodes.length} 个</Tag>
                  {result.confidence > 0 && !isCancelled && (
                    <Tag color="green">置信度 {result.confidence}%</Tag>
                  )}
                </Space>
                <Button
                  size="small"
                  icon={<ApartmentOutlined />}
                  onClick={() => setIsReportExpanded(false)}
                >
                  切换到 SOP 排障流水线
                </Button>
              </div>

              {/* 1. 推荐自愈预案与处置指引 */}
              <AntdAlert
                type={isCancelled ? 'warning' : 'info'}
                showIcon
                icon={isCancelled ? <StopOutlined style={{ color: '#fa8c16' }} /> : <ThunderboltOutlined style={{ color: '#1677ff' }} />}
                message={<span style={{ fontWeight: 600, fontSize: 13 }}>{isCancelled ? '人工中止处理与排查建议' : '推荐自愈预案与处置指引'}</span>}
                description={
                  <div style={{ fontSize: 12, lineHeight: '20px', whiteSpace: 'pre-wrap', marginTop: 4 }}>
                    {result.mitigation_action || (isCancelled ? '流程已中止，建议检查告警源并按需重新发起排查。' : '暂无预案')}
                  </div>
                }
                style={{
                  background: isCancelled ? 'rgba(250, 140, 22, 0.08)' : 'rgba(22, 119, 255, 0.08)',
                  border: isCancelled ? '1px solid rgba(250, 140, 22, 0.3)' : '1px solid rgba(22, 119, 255, 0.3)',
                  padding: '10px 14px',
                }}
              />

              {/* 2. 受波及实体范围 */}
              {result.impact_scope && result.impact_scope.length > 0 && (
                <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap', padding: '6px 12px', background: 'rgba(255, 255, 255, 0.03)', borderRadius: 6, border: '1px solid rgba(255, 255, 255, 0.06)' }}>
                  <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-secondary)' }}>受波及实体范围:</span>
                  {result.impact_scope.map((uri) => (
                    <Tag key={uri} color="default" style={{ margin: 0, fontSize: 11 }}>
                      {uri}
                    </Tag>
                  ))}
                </div>
              )}



              {/* 3. AI 根因推导与思维链分析 (全文沉浸式展示，空间充裕，自适应纵向滚动，无截断) */}
              <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                  <Space size={6}>
                    <AimOutlined style={{ color: '#52c41a' }} />
                    <span style={{ fontSize: 13, fontWeight: 600, color: 'var(--text-primary)' }}>
                      根因推理过程与决策证据链 (全文报告)
                    </span>
                  </Space>
                </div>
                <div
                  style={{
                    background: 'rgba(255, 255, 255, 0.02)',
                    borderRadius: 8,
                    border: '1px solid var(--border-color)',
                    padding: '14px 16px',
                  }}
                >
                  <AIReasoningViewer
                    content={result.description}
                    theme="light"
                    style={{ fontSize: 13, lineHeight: '22px' }}
                  />
                </div>
              </div>

              {/* 4. 诊断效果评价与专家反馈 */}
              {!isCancelled && (
                <div
                  style={{
                    padding: '12px 16px',
                    background: 'rgba(255, 255, 255, 0.02)',
                    borderRadius: 8,
                    border: '1px solid var(--border-color)',
                    display: 'flex',
                    justifyContent: 'space-between',
                    alignItems: 'center',
                    flexWrap: 'wrap',
                    gap: 12,
                    marginTop: 'auto',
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
                      style={{ fontSize: 14 }}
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

                  <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                    <Space size={4} wrap align="center">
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
                              padding: '2px 8px',
                              margin: 0,
                              userSelect: 'none',
                            }}
                          >
                            {tag}
                          </Tag>
                        );
                      })}
                    </Space>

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
                      placement="bottomRight"
                    >
                      <Button
                        size="small"
                        type={userFeedback && !['🎯 根因准', '⚡ 排查快', '🛠️ 预案有效', '✅ 建议清晰', '❌ 根因误判', '⚠️ 步骤不全', '🐌 耗时过长', '❓ 建议不可行'].includes(userFeedback) ? 'primary' : 'default'}
                        ghost={Boolean(userFeedback && !['🎯 根因准', '⚡ 排查快', '🛠️ 预案有效', '✅ 建议清晰', '❌ 根因误判', '⚠️ 步骤不全', '🐌 耗时过长', '❓ 建议不可行'].includes(userFeedback))}
                        icon={<FormOutlined />}
                        style={{ fontSize: 11, height: 22, padding: '0 8px' }}
                      >
                        {userFeedback ? '修改评价' : '详细评价'}
                      </Button>
                    </Popover>

                    {userFeedback && (
                      <span style={{ fontSize: 11, color: 'var(--text-secondary)', maxWidth: 200, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                        💬 {userFeedback}
                      </span>
                    )}
                  </div>
                </div>
              )}
            </div>
          );
        })() : (
          /* 原有的左侧流水线列表（Tab 切换子流程）+ 右侧节点详情面板 */
          <div style={{ display: 'flex', gap: 12, flex: 1, minHeight: 320, overflow: 'hidden' }}>
          {/* 左侧：步骤流水线 */}
          <div
            ref={stepListRef}
            style={{
              width: pipelineWidth,
              minWidth: pipelineWidth,
              background: 'rgba(0, 0, 0, 0.15)',
              border: '1px solid var(--border-color)',
              borderRadius: 8,
              padding: '10px 8px',
              overflowY: 'auto',
              overflowX: 'hidden',
              display: 'flex',
              flexDirection: 'column',
              gap: 8,
            }}
          >
            {/* 流水线头部 */}
            <div
              style={{
                fontSize: 12,
                fontWeight: 600,
                color: 'var(--text-secondary)',
                padding: '2px 6px 6px 6px',
                display: 'flex',
                justifyContent: 'space-between',
                alignItems: 'center',
                borderBottom: '1px solid rgba(255, 255, 255, 0.06)',
              }}
            >
              <Space size={6}>
                <ApartmentOutlined style={{ color: '#1677ff' }} />
                <span style={{ color: 'var(--text-primary)' }}>SOP 排障步骤流水线</span>
                {hasSubWorkflows && (
                  <Tag color="cyan" style={{ margin: 0, fontSize: 10, padding: '0 5px' }}>
                    {subWorkflowEntries.length} 个子流程
                  </Tag>
                )}
              </Space>
              <span style={{ fontSize: 11, fontFamily: 'monospace' }}>
                共 {safeNodes.length} 步骤
              </span>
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

            {/* ==================================================================
             * 流水线步骤列表区域
             * - 有子工作流：用 Tabs 切换（主干分诊 + 各 subworkflow）
             * - 无子工作流：保持原有单列线性展示
             * ================================================================== */}
            {hasSubWorkflows ? (
              <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
                {/* 1. 主干分诊阶段（无 Tab，直接单列展示） */}
                {triageNodes.length > 0 && (
                  <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                    <div
                      style={{
                        fontSize: 11,
                        fontWeight: 600,
                        color: 'var(--text-secondary)',
                        display: 'flex',
                        alignItems: 'center',
                        gap: 6,
                        paddingLeft: 2,
                      }}
                    >
                      <ApartmentOutlined style={{ color: '#1677ff' }} />
                      <span>主干分诊 (Triage)</span>
                      <Badge
                        count={triageNodes.length}
                        overflowCount={99}
                        style={{
                          backgroundColor: 'rgba(255,255,255,0.12)',
                          color: '#bbb',
                          fontSize: 10,
                          boxShadow: 'none',
                        }}
                      />
                    </div>
                    {triageNodes.map((node, idx) => renderNodeCard(node, idx + 1))}
                  </div>
                )}

                {/* 2. 并发排查分支阶段（在此处分 Tab 切换） */}
                <div style={{ display: 'flex', flexDirection: 'column' }}>
                  <div
                    style={{
                      fontSize: 11,
                      fontWeight: 600,
                      color: 'var(--text-secondary)',
                      display: 'flex',
                      alignItems: 'center',
                      gap: 6,
                      paddingLeft: 2,
                      marginBottom: 4,
                    }}
                  >
                    <BranchesOutlined style={{ color: '#52c41a' }} />
                    <span>并发排查分支 (Sub-Workflows)</span>
                  </div>
                  <Tabs
                    activeKey={effectiveActiveKey}
                    onChange={(key) => {
                      setActiveTabKey(key);
                      const subNodes = subWorkflowMap.get(key) || [];
                      if (subNodes[0]) setSelectedNodeId(subNodes[0].id);
                    }}
                    size="small"
                    tabBarStyle={{ marginBottom: 8, paddingLeft: 4 }}
                    items={subWorkflowEntries.map(([subId, subNodes]) => {
                      const info = parseSubWorkflowInfo(subId, subNodes[0]?.details);
                      const isRunning = subNodes.some((n) => n.status === 'running');
                      const isFailed = subNodes.some((n) => n.status === 'failed');
                      const isSuccess =
                        subNodes.length > 0 &&
                        subNodes.every((n) => n.status === 'completed' || n.status === 'success');
                      const statusIcon = isRunning ? (
                        <LoadingOutlined style={{ color: '#1677ff', fontSize: 11 }} />
                      ) : isFailed ? (
                        <CloseCircleOutlined style={{ color: '#ff4d4f', fontSize: 11 }} />
                      ) : isSuccess ? (
                        <CheckCircleOutlined style={{ color: '#52c41a', fontSize: 11 }} />
                      ) : (
                        <ClockCircleOutlined style={{ color: 'var(--text-secondary)', fontSize: 11 }} />
                      );
                      return {
                        key: subId,
                        label: (
                          <Space size={4}>
                            {statusIcon}
                            <Tag
                              color={info.color}
                              style={{ margin: 0, fontSize: 10, padding: '0 4px', fontWeight: 600 }}
                            >
                              {info.badge}
                            </Tag>
                            <Badge
                              count={subNodes.length}
                              overflowCount={99}
                              style={{
                                backgroundColor: 'rgba(255,255,255,0.15)',
                                color: '#fff',
                                fontSize: 10,
                                boxShadow: 'none',
                              }}
                            />
                          </Space>
                        ),
                        children: (
                          <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                            {subNodes.map((node, nodeIdx) => renderNodeCard(node, nodeIdx + 1))}
                          </div>
                        ),
                      };
                    })}
                  />
                </div>

                {/* 3. 根因聚合与结论阶段（合体统一展示，无 Tab） */}
                {summaryNodes.length > 0 && (
                  <div
                    style={{
                      display: 'flex',
                      flexDirection: 'column',
                      gap: 6,
                      borderTop: '1px dashed rgba(255,255,255,0.08)',
                      paddingTop: 8,
                    }}
                  >
                    <div
                      style={{
                        fontSize: 11,
                        fontWeight: 600,
                        color: 'var(--text-secondary)',
                        display: 'flex',
                        alignItems: 'center',
                        gap: 6,
                        paddingLeft: 2,
                      }}
                    >
                      <ApartmentOutlined style={{ color: '#13c2c2', transform: 'rotate(180deg)' }} />
                      <span>根因聚合与决策 (Aggregation)</span>
                      <Badge
                        count={summaryNodes.length}
                        overflowCount={99}
                        style={{
                          backgroundColor: 'rgba(255,255,255,0.12)',
                          color: '#bbb',
                          fontSize: 10,
                          boxShadow: 'none',
                        }}
                      />
                    </div>
                    {summaryNodes.map((node, idx) =>
                      renderNodeCard(
                        node,
                        `总结-${idx + 1}`,
                        <Tag color="cyan" style={{ margin: 0, fontSize: 10, padding: '0 4px', flexShrink: 0 }}>
                          SUMMARY
                        </Tag>
                      )
                    )}
                  </div>
                )}
              </div>
            ) : (
              /* =====================================================================
               * 无 sub_workflow_id 的单线程线性流程：保持原有单列展示
               * ===================================================================== */
              <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
                {safeNodes.map((node, idx) => renderNodeCard(node, idx + 1))}
              </div>
            )}

            {/* 阶段三收尾节点已整合进主干分诊列中一同展示，此处留空占位 */}
          </div>

          {/* 右侧：当前节点执行日志与指标详情 */}
          <div
            style={{
              flex: 1,
              minWidth: 0,
              maxWidth: '100%',
              background: 'rgba(0, 0, 0, 0.2)',
              border: '1px solid var(--border-color)',
              borderRadius: 8,
              padding: 14,
              overflowY: 'auto',
              overflowX: 'hidden',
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
                    {activeNode.sub_workflow_id && (() => {
                      const activeSubInfo = parseSubWorkflowInfo(activeNode.sub_workflow_id, activeNode.details);
                      return (
                        <Tag color={activeSubInfo.color}>
                          {activeSubInfo.title}
                        </Tag>
                      );
                    })()}
                    <Tag color={getCategoryColor(activeNode.category)}>
                      {activeNode.category?.toUpperCase()}
                    </Tag>
                    {(activeNode.llm_model || activeNode.details?.llm_model) && (
                      <Tag color="purple" style={{ margin: 0 }}>
                        🤖 {activeNode.llm_model || activeNode.details?.llm_model}
                      </Tag>
                    )}
                    {(activeNode.mcp_tool || activeNode.details?.mcp_tool) && (
                      <Tag color="cyan" style={{ margin: 0 }}>
                        🔧 {activeNode.mcp_tool || activeNode.details?.mcp_tool}
                      </Tag>
                    )}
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
        )}

      </div>

      {/* 设备与链路现场遥测弹窗 (Modal) */}
      <Modal
        title={
          <Space size={8}>
            <LineChartOutlined style={{ color: '#06b6d4' }} />
            <span style={{ fontSize: 14, fontWeight: 600 }}>设备与链路现场时序遥测</span>
          </Space>
        }
        open={telemetryModalVisible}
        onCancel={() => setTelemetryModalVisible(false)}
        footer={null}
        width={820}
        destroyOnClose
        centered
        styles={{ body: { maxHeight: '72vh', overflowY: 'auto', padding: '16px 20px' } }}
      >
        {telemetryCandidateTargets.length > 1 && (
          <div style={{ marginBottom: 16, display: 'flex', alignItems: 'center', gap: 10 }}>
            <span style={{ fontSize: 12, fontWeight: 500, color: 'var(--text-secondary)' }}>观测实体:</span>
            <Select
              size="small"
              value={activeTelemetryTarget}
              onChange={(val) => setTelemetryTarget(val)}
              style={{ minWidth: 320 }}
              options={telemetryCandidateTargets.map((uri) => ({
                label: uri === (result?.root_cause_uri || incident?.primary_uri) ? `${uri} (根因实体)` : uri,
                value: uri,
              }))}
            />
          </div>
        )}
        {activeTelemetryTarget ? (
          <div style={{ padding: '4px 0' }}>
            <TelemetryMetricCard
              target={activeTelemetryTarget}
              targetType={
                activeTelemetryTarget.toLowerCase().includes('interface') ||
                activeTelemetryTarget.toLowerCase().includes('link')
                  ? 'interface'
                  : 'device'
              }
            />
          </div>
        ) : (
          <div style={{ padding: 24, textAlign: 'center', color: 'var(--text-secondary)' }}>
            暂无可观测实体
          </div>
        )}
      </Modal>
    </Modal>
  );
}
