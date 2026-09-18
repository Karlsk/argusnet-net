import React, { useState, useEffect, useRef } from 'react';
import { Modal, Tag, Space, Spin } from 'antd';
import {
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
  fetchRCAReportsList,
  fetchRCAReportDetail,
  type Incident,
  type RCASOPNode,
  type RCAResult,
} from '../../../api/alert';

interface RCADiagnosisModalProps {
  visible: boolean;
  incident: Incident | null;
  mode?: 'diagnose' | 'view';
  onClose: () => void;
}

export const RCADiagnosisModal: React.FC<RCADiagnosisModalProps> = ({
  visible,
  incident,
  mode = 'diagnose',
  onClose,
}) => {
  const [currentMode, setCurrentMode] = useState<'diagnose' | 'view'>('diagnose');
  const [running, setRunning] = useState(false);
  const [loadingReport, setLoadingReport] = useState(false);
  const [nodes, setNodes] = useState<RCASOPNode[]>([]);
  const [result, setResult] = useState<RCAResult | null>(null);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);
  const activeIncidentIdRef = useRef<string | null>(null);

  // 加载已归档的历史排障诊断报告
  const loadReport = async (incidentId: string) => {
    setLoadingReport(true);
    setErrorMsg(null);
    setResult(null);
    setNodes([]);
    try {
      const list = await fetchRCAReportsList(incidentId);
      if (!list || list.length === 0) {
        setErrorMsg('未查询到该事件的历史排障报告');
        return;
      }
      const latestReportId = list[0].id;
      const detail = await fetchRCAReportDetail(latestReportId);
      if (detail) {
        setResult(detail.result || null);
        setNodes(Array.isArray(detail.nodes) ? detail.nodes : []);
      }
    } catch (err: any) {
      setErrorMsg(err.message || '加载排障报告失败');
    } finally {
      setLoadingReport(false);
    }
  };

  const startAnalysis = async (force = false) => {
    if (!incident) return;
    setCurrentMode('diagnose');
    setRunning(true);
    setErrorMsg(null);
    setResult(null);
    setNodes([]);
    activeIncidentIdRef.current = incident.id;

    try {
      const res = await runRCAAnalysisStream(
        incident,
        (_currNode, allNodes, finalRes) => {
          if (activeIncidentIdRef.current !== incident.id) return;
          setNodes([...allNodes]);
          if (finalRes) {
            setResult(finalRes);
          }
        },
        force
      );
      if (activeIncidentIdRef.current === incident.id) {
        setResult(res);
      }
    } catch (err: any) {
      if (activeIncidentIdRef.current === incident.id) {
        setErrorMsg(err.message || 'RCA 流式诊断发生错误');
      }
    } finally {
      if (activeIncidentIdRef.current === incident.id) {
        setRunning(false);
      }
    }
  };

  useEffect(() => {
    if (visible && incident) {
      const initialMode = mode || 'diagnose';
      setCurrentMode(initialMode);
      if (initialMode === 'view') {
        loadReport(incident.id);
      } else {
        startAnalysis(false);
      }
    } else {
      activeIncidentIdRef.current = null;
      setRunning(false);
      setLoadingReport(false);
      setNodes([]);
      setResult(null);
      setErrorMsg(null);
    }
  }, [visible, incident?.id, mode]);

  if (!incident) return null;

  return (
    <Modal
      open={visible}
      onCancel={onClose}
      footer={null}
      width={780}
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
          {currentMode === 'view' ? (
            <FileTextOutlined style={{ color: '#52c41a', fontSize: 20 }} />
          ) : (
            <ThunderboltOutlined style={{ color: '#00f0ff', fontSize: 20 }} />
          )}
          <span
            style={{
              fontSize: 16,
              fontWeight: 700,
              color: currentMode === 'view' ? '#52c41a' : '#00f0ff',
              letterSpacing: 1,
              textShadow: currentMode === 'view' ? '0 0 8px rgba(82, 196, 26, 0.6)' : '0 0 8px rgba(0, 240, 255, 0.6)',
            }}
          >
            {currentMode === 'view' ? 'AI 根因排障诊断报告' : 'AI 根因分析与 SOP 诊断流水线'}
          </span>
          {currentMode === 'view' ? (
            <Tag color="success" icon={<SafetyCertificateOutlined />} style={{ margin: 0 }}>
              已归档报告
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
            disabled={running || loadingReport}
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
          <div style={{ fontSize: 12, color: 'rgba(255, 255, 255, 0.6)', display: 'flex', gap: 16 }}>
            <span>受累实体: <code style={{ color: '#00f0ff' }}>{incident.primary_uri}</code></span>
            <span>关联告警: {incident.alerts ? incident.alerts.length : 0} 条</span>
          </div>
        </div>

        {loadingReport ? (
          <div style={{ padding: '40px 0', textAlign: 'center' }}>
            <Spin indicator={<LoadingOutlined style={{ fontSize: 28, color: '#00f0ff' }} spin />} />
            <div style={{ marginTop: 12, color: 'rgba(255, 255, 255, 0.7)', fontSize: 13 }}>
              正在加载该事件已归档的根因诊断报告...
            </div>
          </div>
        ) : (
          <>
        {/* SOP 节点列表 */}
        <div style={{ marginBottom: 20 }}>
          <div style={{ fontSize: 13, fontWeight: 600, color: '#00f0ff', marginBottom: 10 }}>
            诊断流程与证据链
          </div>

          <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
            {nodes.map((node, index) => {
              const isRunning = node.status === 'running';
              const isSuccess = node.status === 'success' || node.status === 'completed';
              const isFailed = node.status === 'failed';

              return (
                <div
                  key={node.id || index}
                  style={{
                    background: isRunning
                      ? 'rgba(0, 240, 255, 0.08)'
                      : 'rgba(255, 255, 255, 0.02)',
                    border: isRunning
                      ? '1px solid rgba(0, 240, 255, 0.4)'
                      : '1px solid rgba(255, 255, 255, 0.06)',
                    borderRadius: 6,
                    padding: '10px 14px',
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
                      <span style={{ color: '#fff', fontSize: 13, fontWeight: 500 }}>
                        {node.name}
                      </span>
                    </div>

                    {node.duration_ms !== undefined && (
                      <span style={{ fontSize: 11, color: 'rgba(255, 255, 255, 0.4)' }}>
                        {node.duration_ms} ms
                      </span>
                    )}
                  </div>

                  {node.summary && (
                    <div
                      style={{
                        marginTop: 6,
                        paddingLeft: 22,
                        fontSize: 12,
                        color: 'rgba(255, 255, 255, 0.7)',
                      }}
                    >
                      {node.summary}
                    </div>
                  )}
                </div>
              );
            })}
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
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 12 }}>
              <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                <SafetyCertificateOutlined style={{ color: '#52c41a', fontSize: 20 }} />
                <span style={{ color: '#00f0ff', fontSize: 15, fontWeight: 700 }}>
                  智能诊断决策结论
                </span>
              </div>

              {/* <Tag
                color="cyan"
                style={{
                  fontSize: 13,
                  padding: '2px 10px',
                  borderRadius: 12,
                  fontWeight: 600,
                  boxShadow: '0 0 8px rgba(0, 240, 255, 0.4)',
                }}
              >
                置信度: {result.confidence}%
              </Tag> */}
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

              <div>
                <span style={{ color: 'rgba(255, 255, 255, 0.5)' }}>结论描述: </span>
                <span style={{ color: '#fff' }}>{result.description || result.title}</span>
              </div>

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
          </>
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
