import { useState } from 'react';
import {
  Card,
  Button,
  Space,
  Form,
  Select,
  message,
  Typography,
  Modal,
} from 'antd';
import {
  PlayCircleOutlined,
  AimOutlined,
  ArrowRightOutlined,
  ClockCircleOutlined,
} from '@ant-design/icons';
import { useNavigate } from 'react-router-dom';
import {
  ingestAlerts,
  type RawAlert,
  type Incident,
} from '../api/alert';
import RCAModal from '../components/RCA/RCAModal';

const { Text } = Typography;

export default function AlertSimulator() {
  const navigate = useNavigate();
  const [simulating, setSimulating] = useState(false);
  const [simScenario, setSimScenario] = useState('pe_link_storm');
  const [simulatedIncident, setSimulatedIncident] = useState<Incident | null>(null);
  const [rcaOpen, setRcaOpen] = useState(false);

  const handleRunSimulation = async () => {
    setSimulating(true);
    setSimulatedIncident(null);
    try {
      const nowStr = new Date().toISOString();
      let rawBatch: RawAlert[] = [];

      if (simScenario === 'pe_link_storm') {
        rawBatch = [
          {
            source: 'prometheus',
            name: 'LinkDown',
            severity: 'critical',
            entity_name: 'pe-router-01',
            started_at: nowStr,
            labels: { device: 'pe-router-01', interface: 'GigabitEthernet0/0/1' },
            description: 'Core uplink port link down detected',
          },
          {
            source: 'prometheus',
            name: 'LinkDown',
            severity: 'critical',
            entity_name: 'pe-router-01',
            started_at: nowStr,
            labels: { device: 'pe-router-01', interface: 'GigabitEthernet0/0/1' },
            description: 'Link down retry 1',
          },
          {
            source: 'controller',
            name: 'ISISAdjacencyLoss',
            severity: 'major',
            entity_name: 'pe-router-01',
            started_at: nowStr,
            labels: { device: 'pe-router-01', peer: '10.0.0.2' },
            description: 'ISIS neighbor state changed to DOWN',
          },
          {
            source: 'controller',
            name: 'BGPSessionFlap',
            severity: 'major',
            entity_name: 'pe-router-01',
            started_at: nowStr,
            labels: { device: 'pe-router-01' },
            description: 'BGP session reset',
          },
        ];
      } else if (simScenario === 'slice_degrade') {
        rawBatch = [
          {
            source: 'telemetry',
            name: 'SliceBandwidthViolation',
            severity: 'warning',
            entity_name: 'slice-1001',
            started_at: nowStr,
            labels: { slice_id: 'slice-1001', vpn: 'vpn-corp' },
            description: 'Slice SLA latency threshold exceeded',
          },
          {
            source: 'telemetry',
            name: 'SliceLatencyViolation',
            severity: 'critical',
            entity_name: 'slice-1001',
            started_at: nowStr,
            labels: { slice_id: 'slice-1001', vpn: 'vpn-corp' },
            description: 'Slice SLA latency 120ms > 20ms',
          },
        ];
      }

      const incidents = await ingestAlerts(rawBatch);
      message.success(
        `成功投递 ${rawBatch.length} 条原始告警！已收敛生成/更新了 ${incidents.length} 个 Incident。`
      );
      if (incidents && incidents.length > 0) {
        setSimulatedIncident(incidents[0]);
      }
    } catch (err: unknown) {
      message.error(`模拟投递失败：${err instanceof Error ? err.message : '未知错误'}`);
    } finally {
      setSimulating(false);
    }
  };

  const handleOpenSimulatedRCA = () => {
    if (!simulatedIncident) return;
    Modal.confirm({
      title: '该事件尚未进行过 RCA 根因排查',
      icon: <ClockCircleOutlined style={{ color: '#fa8c16' }} />,
      content: (
        <div style={{ marginTop: 8, lineHeight: 1.6, fontSize: 13, color: 'var(--text-secondary)' }}>
          <div>
            排障 Agent 将根据网络数字孪生本体拓扑、遥测时序指标与控制面协议状态开展全链路分析推导。
          </div>
          <div style={{ marginTop: 6, color: '#fa8c16' }}>
            ⏳ 整个排障与因果推理过程可能需要耗费一些时间，是否立即启动？
          </div>
        </div>
      ),
      okText: '立即启动排查',
      cancelText: '稍后再说',
      okButtonProps: {
        style: { background: 'linear-gradient(135deg, #1677ff 0%, #36cfc9 100%)', borderColor: '#1677ff' },
      },
      onOk: () => {
        setRcaOpen(true);
      },
    });
  };

  return (
    <div className="page-content">
      <div className="page-header">
        <h1 className="page-title">
          <Space>
            <PlayCircleOutlined />
            告警风暴模拟器 (Alert Storm Simulator)
          </Space>
        </h1>
      </div>

      <Card
        bordered={false}
        style={{ background: 'var(--bg-elevated)' }}
      >
        <div style={{ marginBottom: 16, color: 'var(--text-secondary)', fontSize: 13 }}>
          选择一个预置网络故障场景，系统将以毫秒级向 <Text code>/api/v1/alerts/ingest</Text>{' '}
          投递包含重复告警和衍生协议告警的原始批次，检验在当前自定义收敛规则下的聚合效果：
        </div>

        <Form.Item label="预置故障场景">
          <Select
            value={simScenario}
            onChange={setSimScenario}
            style={{ width: '100%' }}
            options={[
              {
                label: '场景 1: PE-01 骨干链路中断风暴 (包含 LinkDown 连续重试 + ISIS 邻居丢失 + BGP Flap)',
                value: 'pe_link_storm',
              },
              {
                label: '场景 2: SRv6 业务切片 SLA 劣化告警 (带宽违规 + 延时超标 + 丢包)',
                value: 'slice_degrade',
              },
            ]}
          />
        </Form.Item>

        <Button
          type="primary"
          icon={<PlayCircleOutlined />}
          onClick={handleRunSimulation}
          loading={simulating}
          style={{ marginTop: 8, background: 'linear-gradient(135deg, #1677ff 0%, #36cfc9 100%)', borderColor: '#1677ff' }}
        >
          一键发射模拟告警批次
        </Button>

        {simulatedIncident && (
          <div
            style={{
              marginTop: 20,
              padding: '16px 20px',
              background: 'rgba(22, 119, 255, 0.06)',
              border: '1px dashed rgba(22, 119, 255, 0.35)',
              borderRadius: 8,
            }}
          >
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
              <div>
                <strong style={{ color: 'var(--text-primary)', fontSize: 14 }}>
                  已收敛生成聚合事件: {simulatedIncident.title}
                </strong>
                <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginTop: 4 }}>
                  故障源: <Text code>{simulatedIncident.primary_uri}</Text> | 包含{' '}
                  {simulatedIncident.alerts?.length || 0} 条归一化告警
                </div>
              </div>
              <Space>
                <Button
                  type="primary"
                  icon={<AimOutlined />}
                  onClick={handleOpenSimulatedRCA}
                  style={{ background: 'linear-gradient(135deg, #1677ff 0%, #36cfc9 100%)', borderColor: '#1677ff' }}
                >
                  立即发起 RCA 分析
                </Button>
                <Button
                  icon={<ArrowRightOutlined />}
                  onClick={() => navigate('/incidents')}
                >
                  前往事件中心
                </Button>
              </Space>
            </div>
          </div>
        )}
      </Card>

      {/* RCA 模态窗 */}
      <RCAModal
        open={rcaOpen}
        incident={simulatedIncident}
        onClose={() => setRcaOpen(false)}
      />
    </div>
  );
}
