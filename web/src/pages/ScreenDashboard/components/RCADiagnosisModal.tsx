import React, { useState, useEffect, useRef } from 'react';
import { Modal, Tag, Space, Spin, Tabs, Badge } from 'antd';
import {
  ApartmentOutlined,
  BranchesOutlined,
  ThunderboltOutlined,
  CheckCircleOutlined,
  LoadingOutlined,
  ClockCircleOutlined,
  CloseCircleOutlined,
  ReloadOutlined,
  SafetyCertificateOutlined,
  ToolOutlined,
  FileTextOutlined,
  CloseOutlined,
} from '@ant-design/icons';
import {
  runRCAAnalysisStream,
  parseSubWorkflowInfo,
  type Incident,
  type RCASOPNode,
  type RCAResult,
} from '../../../api/alert';
import { AIReasoningViewer } from '../../../components/RCA/AIReasoningViewer';

interface RCADiagnosisModalProps {
  visible: boolean;
  incident: Incident | null;
  mode?: 'diagnose' | 'view';
  onClose: () => void;
  onDiagnosingChange?: (diagnosing: boolean, incident: Incident | null) => void;
}

export const RCADiagnosisModal: React.FC<RCADiagnosisModalProps> = ({
  visible,
  incident,
  mode = 'diagnose',
  onClose,
  onDiagnosingChange,
}) => {
  const [running, setRunning] = useState(false);
  const [nodes, setNodes] = useState<RCASOPNode[]>([]);
  const [result, setResult] = useState<RCAResult | null>(null);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);
  const [activeTabKey, setActiveTabKey] = useState<string>('');
  const activeIncidentIdRef = useRef<string | null>(null);
  const abortControllerRef = useRef<AbortController | null>(null);

  // 统一采用流式 SSE 连接：
  // 1. 若后台有正在执行的 Worker，自动附着并回放已完成节点，实时推演后续步骤；
  // 2. 若任务已在历史完成，秒级秒开已完成的节点与最终结论。
  const startAnalysis = async (force = false) => {
    if (!incident) return;

    // 中止上一次可能的未决读流连接
    if (abortControllerRef.current) {
      abortControllerRef.current.abort();
    }
    const abortCtrl = new AbortController();
    abortControllerRef.current = abortCtrl;

    const isDiagnoseAction = force || mode === 'diagnose';
    let endNotified = false;

    setRunning(true);
    // 仅在真实发起排障推演时才通知外部修改诊断状态，避免查看历史报告时误触发父组件状态变更与刷新
    if (isDiagnoseAction) {
      onDiagnosingChange?.(true, incident);
    }
    setErrorMsg(null);
    setResult(null);
    setNodes([]);
    activeIncidentIdRef.current = incident.id;

    const notifyEndOnce = () => {
      if (!endNotified && isDiagnoseAction) {
        endNotified = true;
        onDiagnosingChange?.(false, incident);
      }
    };

    try {
      const res = await runRCAAnalysisStream(
        incident,
        (_currNode, allNodes, finalRes) => {
          if (activeIncidentIdRef.current !== incident.id) return;
          setNodes([...allNodes]);
          if (finalRes) {
            setResult(finalRes);
            setRunning(false);
            notifyEndOnce();
          }
        },
        force,
        abortCtrl.signal
      );
      if (activeIncidentIdRef.current === incident.id) {
        setResult(res);
      }
    } catch (err: any) {
      if (err?.name === 'AbortError' || abortCtrl.signal.aborted) {
        return;
      }
      if (activeIncidentIdRef.current === incident.id) {
        setErrorMsg(err?.message || 'RCA 流式诊断发生错误');
        notifyEndOnce();
      }
    } finally {
      if (activeIncidentIdRef.current === incident.id && !abortCtrl.signal.aborted) {
        setRunning(false);
        notifyEndOnce();
      }
    }
  };

  useEffect(() => {
    if (visible && incident) {
      const force = mode === 'diagnose';
      startAnalysis(force);
    } else {
      if (abortControllerRef.current) {
        abortControllerRef.current.abort();
        abortControllerRef.current = null;
      }
      activeIncidentIdRef.current = null;
      setActiveTabKey('');
      setRunning(false);
      setNodes([]);
      setResult(null);
      setErrorMsg(null);
    }
  }, [visible, incident?.id, mode]);

  if (!incident) return null;

  const isCompleted = Boolean(result) && !running;

  // 格式化报告时间为 YYYY-MM-DD HH:mm:ss
  const formatReportTime = (timeStr?: string): string => {
    if (!timeStr) return '';
    const d = new Date(timeStr);
    if (isNaN(d.getTime())) return timeStr;
    const pad = (n: number) => String(n).padStart(2, '0');
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
  };

  // 按照阶段和并发子工作流组织节点（主干分诊 -> 并发分支Tab -> 汇总聚合合体）
  const triageNodes: RCASOPNode[] = [];
  const summaryNodes: RCASOPNode[] = [];
  const subWorkflowMap = new Map<string, RCASOPNode[]>();

  let hasSeenSubWorkflow = false;

  nodes.forEach((n) => {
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

  // 保证当前激活的 Tab Key 指向合法的子流程分支
  const effectiveActiveKey =
    activeTabKey && subWorkflowMap.has(activeTabKey)
      ? activeTabKey
      : subWorkflowEntries[0]?.[0] || '';

  // 渲染单个步骤卡片
  const renderSingleStepCard = (
    node: RCASOPNode,
    index: number,
    scene: 'triage' | 'branch' | 'summary' | 'legacy'
  ) => {
    const isRunning = node.status === 'running';
    const isSuccess = node.status === 'success' || node.status === 'completed';
    const isFailed = node.status === 'failed';

    // 检查是否有 CLI 最终命令或输入
    const cliCommand =
      node.command ||
      (node.details?.input_data && typeof node.details.input_data === 'object'
        ? (node.details.input_data as any).final_command
        : undefined);

    // 检查是否有思考链 thought
    const thought =
      node.details?.output_data && typeof node.details.output_data === 'object'
        ? (node.details.output_data as any).thought
        : undefined;

    return (
      <div
        key={node.id || index}
        style={{
          background: isRunning
            ? 'rgba(0, 240, 255, 0.08)'
            : scene === 'branch'
            ? 'rgba(255, 255, 255, 0.03)'
            : 'rgba(255, 255, 255, 0.02)',
          border: isRunning
            ? '1px solid rgba(0, 240, 255, 0.45)'
            : '1px solid rgba(255, 255, 255, 0.06)',
          borderRadius: 6,
          padding: scene === 'branch' ? '8px 10px' : '10px 14px',
          transition: 'all 0.3s',
        }}
      >
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
            {isRunning && <LoadingOutlined style={{ color: '#00f0ff' }} />}
            {isSuccess && <CheckCircleOutlined style={{ color: '#52c41a' }} />}
            {isFailed && <CloseCircleOutlined style={{ color: '#ff4d4f' }} />}
            {!isRunning && !isSuccess && !isFailed && (
              <ClockCircleOutlined style={{ color: 'rgba(255, 255, 255, 0.35)' }} />
            )}
            <span
              style={{
                color: '#fff',
                fontSize: scene === 'branch' ? 12 : 13,
                fontWeight: 500,
              }}
            >
              {typeof index === 'number' ? `${index}. ` : ''}{node.name}
            </span>
          </div>

          <Space size={6}>
            {(node.node_type || node.details?.node_type) && (
              <Tag color="geekblue" style={{ margin: 0, fontSize: 10, padding: '0 4px' }}>
                {(node.node_type || node.details?.node_type)?.toUpperCase()}
              </Tag>
            )}
            {(node.llm_model || node.details?.llm_model) && (
              <Tag color="purple" style={{ margin: 0, fontSize: 10, padding: '0 4px' }}>
                🤖 {node.llm_model || node.details?.llm_model}
              </Tag>
            )}
            {(node.mcp_tool || node.details?.mcp_tool) && (
              <Tag color="cyan" style={{ margin: 0, fontSize: 10, padding: '0 4px' }}>
                🔧 {node.mcp_tool || node.details?.mcp_tool}
              </Tag>
            )}
            {node.duration_ms !== undefined && (
              <span style={{ fontSize: 11, color: 'rgba(255, 255, 255, 0.4)', fontFamily: 'monospace' }}>
                {node.duration_ms} ms
              </span>
            )}
          </Space>
        </div>

        {/* 思考过程或摘要内容 */}
        {node.summary && (
          <div
            style={{
              marginTop: 5,
              paddingLeft: 22,
              fontSize: 12,
              color: 'rgba(255, 255, 255, 0.75)',
              lineHeight: 1.5,
            }}
          >
            {node.summary}
          </div>
        )}

        {/* 真实下发 CLI 命令高亮 */}
        {cliCommand && (
          <div
            style={{
              marginTop: 6,
              marginLeft: 22,
              background: 'rgba(0, 0, 0, 0.4)',
              border: '1px solid rgba(0, 240, 255, 0.2)',
              borderRadius: 4,
              padding: '4px 8px',
              fontFamily: 'Consolas, Monaco, monospace',
              fontSize: 11,
              color: '#00f0ff',
            }}
          >
            $ {cliCommand}
          </div>
        )}

        {/* 附加大模型推理思考链展开 */}
        {thought && thought !== node.summary && (
          <div
            style={{
              marginTop: 4,
              marginLeft: 22,
              fontSize: 11,
              color: 'rgba(255, 255, 255, 0.5)',
              fontStyle: 'italic',
            }}
          >
            推理分析: {thought}
          </div>
        )}
      </div>
    );
  };

  return (
    <Modal
      open={visible}
      onCancel={onClose}
      footer={null}
      width={880}
      centered
      destroyOnClose
      closable={false}
      className="screen-rca-modal"
      styles={{
        wrapper: { zIndex: 1200 },
        container: {
          background: 'rgba(8, 14, 28, 0.96)',
          backdropFilter: 'blur(20px)',
          WebkitBackdropFilter: 'blur(20px)',
          border: '1px solid rgba(0, 240, 255, 0.35)',
          borderRadius: 8,
          boxShadow: '0 0 30px rgba(0, 240, 255, 0.25), 0 20px 50px rgba(0, 0, 0, 0.85)',
          padding: 0,
          overflow: 'hidden',
          position: 'relative',
        },
        body: {
          padding: 0,
          color: '#e6f7ff',
          background: 'transparent',
        },
      }}
    >
      {/* 赛博朋克发光四角 */}
      <div className="corner corner--tl" />
      <div className="corner corner--tr" />
      <div className="corner corner--bl" />
      <div className="corner corner--br" />

      {/* 模态框顶部 */}
      <div
        style={{
          padding: '16px 24px',
          borderBottom: '1px solid rgba(0, 240, 255, 0.2)',
          background: 'linear-gradient(90deg, rgba(0, 240, 255, 0.1) 0%, transparent 100%)',
          display: 'flex',
          justifyContent: 'space-between',
          alignItems: 'center',
        }}
      >
        <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
          {isCompleted ? (
            <FileTextOutlined style={{ color: '#52c41a', fontSize: 20 }} />
          ) : (
            <ThunderboltOutlined style={{ color: '#00f0ff', fontSize: 20 }} />
          )}
          <span
            style={{
              fontSize: 16,
              fontWeight: 700,
              color: isCompleted ? '#52c41a' : '#00f0ff',
              letterSpacing: 1,
              textShadow: isCompleted ? '0 0 8px rgba(82, 196, 26, 0.6)' : '0 0 8px rgba(0, 240, 255, 0.6)',
            }}
          >
            {isCompleted ? 'AI 根因排障诊断报告' : 'AI 根因分析与 SOP 诊断流水线'}
          </span>
          {isCompleted ? (
            <Tag color="success" icon={<SafetyCertificateOutlined />} style={{ margin: 0 }}>
              已归档报告 {result?.completed_at ? `(${formatReportTime(result.completed_at)})` : ''}
            </Tag>
          ) : (
            running && (
              <Tag color="processing" icon={<LoadingOutlined />} style={{ margin: 0 }}>
                实时推演中
              </Tag>
            )
          )}
        </div>

        <Space size={12}>
          <button
            className="screen-btn"
            style={{ padding: '4px 10px', fontSize: 12 }}
            disabled={running}
            onClick={() => startAnalysis(true)}
            title="强制重新执行排障诊断"
          >
            <ReloadOutlined spin={running} style={{ marginRight: 4 }} />
            重新诊断
          </button>
          <div
            onClick={onClose}
            style={{
              cursor: 'pointer',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
              width: 26,
              height: 26,
              borderRadius: 4,
              border: '1px solid rgba(255, 255, 255, 0.15)',
              background: 'rgba(255, 255, 255, 0.04)',
              color: 'rgba(255, 255, 255, 0.65)',
              transition: 'all 0.2s',
            }}
            onMouseEnter={(e) => {
              e.currentTarget.style.color = '#00f0ff';
              e.currentTarget.style.borderColor = '#00f0ff';
              e.currentTarget.style.background = 'rgba(0, 240, 255, 0.1)';
            }}
            onMouseLeave={(e) => {
              e.currentTarget.style.color = 'rgba(255, 255, 255, 0.65)';
              e.currentTarget.style.borderColor = 'rgba(255, 255, 255, 0.15)';
              e.currentTarget.style.background = 'rgba(255, 255, 255, 0.04)';
            }}
            title="关闭窗口"
          >
            <CloseOutlined style={{ fontSize: 13 }} />
          </div>
        </Space>
      </div>

      <div style={{ padding: '20px 24px', maxHeight: '78vh', overflowY: 'auto' }}>
        {/* 事件概述条 */}
        <div
          style={{
            background: 'rgba(255, 255, 255, 0.03)',
            border: '1px solid rgba(255, 255, 255, 0.08)',
            borderRadius: 6,
            padding: '12px 16px',
            marginBottom: 16,
          }}
        >
          <div style={{ display: 'flex', justifyContent: 'space-between', marginBottom: 6 }}>
            <span style={{ fontSize: 14, fontWeight: 600, color: '#fff' }}>
              {incident.title}
            </span>
            <Tag color={incident.severity === 'critical' ? '#f5222d' : '#fa8c16'} style={{ margin: 0 }}>
              {incident.severity.toUpperCase()}
            </Tag>
          </div>
          <div style={{ fontSize: 12, color: 'rgba(255, 255, 255, 0.6)', display: 'flex', gap: 16, flexWrap: 'wrap' }}>
            <span>受累实体: <code style={{ color: '#00f0ff' }}>{incident.primary_uri}</code></span>
            <span>关联告警: {incident.alerts ? incident.alerts.length : 0} 条</span>
            {result?.completed_at && (
              <span style={{ display: 'inline-flex', alignItems: 'center', gap: 4 }}>
                <ClockCircleOutlined style={{ color: '#52c41a' }} />
                报告生成时间:{' '}
                <span style={{ color: '#52c41a', fontFamily: 'monospace' }}>
                  {formatReportTime(result.completed_at)}
                </span>
              </span>
            )}
          </div>
        </div>

        {nodes.length === 0 && running && !errorMsg && (
          <div style={{ padding: '60px 0', textAlign: 'center' }}>
            <Spin indicator={<LoadingOutlined style={{ fontSize: 32, color: '#00f0ff' }} spin />} />
            <div style={{ marginTop: 16, color: '#00f0ff', fontSize: 14, fontWeight: 500, letterSpacing: 0.5 }}>
              正在连接 AI 根因排障流水线，实时同步推演状态...
            </div>
            <div style={{ marginTop: 6, color: 'rgba(255, 255, 255, 0.45)', fontSize: 12 }}>
              若任务已在后台执行，系统将自动回放已完成节点并持续流式追踪
            </div>
          </div>
        )}

        {/* SOP 节点列表：支持三阶段（分诊 -> 并发多轨排障 -> 全局汇总） */}
        <div style={{ marginBottom: 20 }}>
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 12 }}>
            <div style={{ fontSize: 13, fontWeight: 600, color: '#00f0ff', display: 'flex', alignItems: 'center', gap: 6 }}>
              <BranchesOutlined style={{ fontSize: 14 }} />
              诊断流程与并发推理拓扑
            </div>
            {subWorkflowEntries.length > 0 && (
              <Tag color="cyan" style={{ margin: 0, fontSize: 11, background: 'rgba(0, 240, 255, 0.1)', borderColor: 'rgba(0, 240, 255, 0.3)' }}>
                {subWorkflowEntries.length} 个子排障流并发执行中
              </Tag>
            )}
          </div>

          <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
            {/* 1. 阶段一：全局分诊与主干节点（单列展示，无 Tab） */}
            {triageNodes.length > 0 && (
              <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
                <div
                  style={{
                    fontSize: 12,
                    fontWeight: 600,
                    color: '#00f0ff',
                    display: 'flex',
                    alignItems: 'center',
                    gap: 6,
                    paddingLeft: 2,
                  }}
                >
                  <ApartmentOutlined style={{ color: '#00f0ff' }} />
                  <span>主干分诊 (Triage)</span>
                  <Badge
                    count={triageNodes.length}
                    overflowCount={99}
                    style={{
                      backgroundColor: 'rgba(0, 240, 255, 0.2)',
                      color: '#00f0ff',
                      fontSize: 10,
                      boxShadow: 'none',
                    }}
                  />
                </div>
                {triageNodes.map((node, index) => renderSingleStepCard(node, index + 1, 'triage'))}
              </div>
            )}

            {/* 2. 阶段二：并发排查分支（在此处按 Tab 切换不同子流程） */}
            {hasSubWorkflows && (
              <div style={{ display: 'flex', flexDirection: 'column', gap: 8, marginTop: 2 }}>
                <div
                  style={{
                    fontSize: 12,
                    fontWeight: 600,
                    color: '#52c41a',
                    display: 'flex',
                    alignItems: 'center',
                    gap: 6,
                    paddingLeft: 2,
                  }}
                >
                  <BranchesOutlined style={{ color: '#52c41a' }} />
                  <span>并发排查分支 (Sub-Workflows)</span>
                  <Badge
                    count={subWorkflowEntries.length}
                    overflowCount={99}
                    style={{
                      backgroundColor: 'rgba(82, 196, 26, 0.2)',
                      color: '#52c41a',
                      fontSize: 10,
                      boxShadow: 'none',
                    }}
                  />
                </div>

                <Tabs
                  activeKey={effectiveActiveKey}
                  onChange={(key) => setActiveTabKey(key)}
                  size="small"
                  tabBarStyle={{
                    marginBottom: 10,
                    borderBottom: '1px solid rgba(0, 240, 255, 0.2)',
                  }}
                  items={subWorkflowEntries.map(([subId, subNodes]) => {
                    const info = parseSubWorkflowInfo(subId, subNodes[0]?.details);
                    const isRunning = subNodes.some((n) => n.status === 'running');
                    const isFailed = subNodes.some((n) => n.status === 'failed');
                    const isSuccess =
                      subNodes.length > 0 &&
                      subNodes.every((n) => n.status === 'completed' || n.status === 'success');
                    const statusIcon = isRunning ? (
                      <LoadingOutlined style={{ color: '#00f0ff', fontSize: 11 }} />
                    ) : isFailed ? (
                      <CloseCircleOutlined style={{ color: '#ff4d4f', fontSize: 11 }} />
                    ) : isSuccess ? (
                      <CheckCircleOutlined style={{ color: '#52c41a', fontSize: 11 }} />
                    ) : (
                      <ClockCircleOutlined style={{ color: 'rgba(255, 255, 255, 0.35)', fontSize: 11 }} />
                    );

                    return {
                      key: subId,
                      label: (
                        <Space size={6}>
                          {statusIcon}
                          <Tag
                            color={info.color}
                            style={{ margin: 0, fontSize: 11, padding: '0 6px', fontWeight: 600 }}
                          >
                            {info.badge}
                          </Tag>
                          <span style={{ fontSize: 12, color: '#e6f7ff' }}>{info.title}</span>
                          <Badge
                            count={subNodes.length}
                            overflowCount={99}
                            style={{
                              backgroundColor: 'rgba(255, 255, 255, 0.15)',
                              color: '#fff',
                              fontSize: 10,
                              boxShadow: 'none',
                            }}
                          />
                        </Space>
                      ),
                      children: (
                        <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
                          {subNodes.map((node, nodeIdx) => renderSingleStepCard(node, nodeIdx + 1, 'branch'))}
                        </div>
                      ),
                    };
                  })}
                />
              </div>
            )}

            {/* 3. 阶段三：根因聚合与结论阶段（在此合体，单列统一展示） */}
            {summaryNodes.length > 0 && (
              <div
                style={{
                  display: 'flex',
                  flexDirection: 'column',
                  gap: 8,
                  borderTop: '1px dashed rgba(0, 240, 255, 0.25)',
                  paddingTop: 12,
                  marginTop: 4,
                }}
              >
                <div
                  style={{
                    fontSize: 12,
                    fontWeight: 600,
                    color: '#ffd591',
                    display: 'flex',
                    alignItems: 'center',
                    gap: 6,
                    paddingLeft: 2,
                  }}
                >
                  <SafetyCertificateOutlined style={{ color: '#fa8c16' }} />
                  <span>全局根因聚合与收敛 (Aggregator)</span>
                  <Badge
                    count={summaryNodes.length}
                    overflowCount={99}
                    style={{
                      backgroundColor: 'rgba(250, 140, 22, 0.2)',
                      color: '#ffd591',
                      fontSize: 10,
                      boxShadow: 'none',
                    }}
                  />
                </div>
                {summaryNodes.map((node, index) => renderSingleStepCard(node, index + 1, 'summary'))}
              </div>
            )}

            {/* 降级兼容：若既无分诊也无子工作流，降级线性展示 */}
            {triageNodes.length === 0 && !hasSubWorkflows && summaryNodes.length === 0 && (
              <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
                {nodes.map((node, index) => renderSingleStepCard(node, index + 1, 'legacy'))}
              </div>
            )}
          </div>
        </div>

        {/* 错误提示 */}
        {errorMsg && (
          <div
            style={{
              padding: '10px 14px',
              borderRadius: 6,
              background: 'rgba(255, 77, 79, 0.15)',
              border: '1px solid rgba(255, 77, 79, 0.4)',
              color: '#ff7875',
              fontSize: 12,
              marginBottom: 16,
            }}
          >
            {errorMsg}
          </div>
        )}

        {/* 最终根因判定结果卡片 */}
        {result && (
          <div
            style={{
              background: 'linear-gradient(135deg, rgba(0, 240, 255, 0.08) 0%, rgba(10, 25, 47, 0.7) 100%)',
              border: '1px solid #00f0ff',
              borderRadius: 8,
              padding: '16px 20px',
              boxShadow: '0 0 20px rgba(0, 240, 255, 0.2)',
              position: 'relative',
            }}
          >
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 12, flexWrap: 'wrap', gap: 8 }}>
              <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                <SafetyCertificateOutlined style={{ color: '#52c41a', fontSize: 20 }} />
                <span style={{ color: '#00f0ff', fontSize: 15, fontWeight: 700 }}>
                  智能诊断决策结论
                </span>
              </div>

              {result.completed_at && (
                <div style={{ display: 'flex', alignItems: 'center', gap: 6, fontSize: 12, color: 'rgba(255, 255, 255, 0.65)' }}>
                  <ClockCircleOutlined style={{ color: '#52c41a' }} />
                  <span>报告生成时间: </span>
                  <span style={{ color: '#52c41a', fontFamily: 'monospace' }}>
                    {formatReportTime(result.completed_at)}
                  </span>
                </div>
              )}
            </div>

            <div style={{ display: 'flex', flexDirection: 'column', gap: 8, fontSize: 13 }}>
              <div>
                <span style={{ color: 'rgba(255, 255, 255, 0.5)' }}>根因分析对象: </span>
                <span
                  style={{
                    color: '#ff4d4f',
                    fontWeight: 700,
                    fontFamily: 'monospace',
                    textShadow: '0 0 8px rgba(255, 77, 79, 0.5)',
                  }}
                >
                  {result.root_cause_uri}
                </span>
                <Tag style={{ marginLeft: 8, fontSize: 11 }}>{result.root_cause_type}</Tag>
              </div>

              <AIReasoningViewer
                content={result.description || result.title}
                theme="dark"
                prefixLabel={<span style={{ color: 'rgba(255, 255, 255, 0.5)' }}>结论描述: </span>}
              />

              {result.mitigation_action && (
                <div
                  style={{
                    marginTop: 4,
                    background: 'rgba(82, 196, 26, 0.1)',
                    border: '1px solid rgba(82, 196, 26, 0.3)',
                    borderRadius: 4,
                    padding: '8px 12px',
                    display: 'flex',
                    alignItems: 'flex-start',
                    gap: 8,
                  }}
                >
                  <ToolOutlined style={{ color: '#52c41a', marginTop: 3 }} />
                  <div>
                    <div style={{ color: '#52c41a', fontWeight: 600, fontSize: 12, marginBottom: 2 }}>
                      推荐处置预案 (Mitigation Action)
                    </div>
                    <div style={{ color: '#e6f7ff', fontSize: 12 }}>
                      {result.mitigation_action}
                    </div>
                  </div>
                </div>
              )}
            </div>
          </div>
        )}
      </div>

      {/* 底部关闭栏 */}
      <div
        style={{
          padding: '12px 24px',
          borderTop: '1px solid rgba(255, 255, 255, 0.08)',
          background: 'rgba(0, 0, 0, 0.2)',
          display: 'flex',
          justifyContent: 'flex-end',
        }}
      >
        <button
          className="screen-btn"
          style={{ padding: '6px 18px', fontSize: 13 }}
          onClick={onClose}
        >
          关闭
        </button>
      </div>
    </Modal>
  );
};
