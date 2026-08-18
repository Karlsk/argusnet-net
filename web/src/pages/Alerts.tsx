import { useState, useEffect } from 'react';
import {
  Tabs,
  Card,
  Button,
  Space,
  Form,
  InputNumber,
  Select,
  Row,
  Col,
  message,
  Spin,
  Typography,
} from 'antd';
import {
  SlidersOutlined,
  PlayCircleOutlined,
  CheckCircleOutlined,
  ThunderboltOutlined,
  SettingOutlined,
  FilterOutlined,
} from '@ant-design/icons';
import { useNavigate } from 'react-router-dom';
import {
  fetchAlertConfig,
  updateAlertConfig,
  ingestAlerts,
  type AlertGovernanceConfig,
  type RawAlert,
} from '../api/alert';

const { Text } = Typography;

export default function Alerts() {
  const navigate = useNavigate();
  const [activeTab, setActiveTab] = useState('governance');
  const [configForm] = Form.useForm();
  const [loadingConfig, setLoadingConfig] = useState(false);
  const [savingConfig, setSavingConfig] = useState(false);

  // 模拟发送状态
  const [simulating, setSimulating] = useState(false);
  const [simScenario, setSimScenario] = useState('pe_link_storm');

  // 1. 加载配置
  const loadConfig = async () => {
    setLoadingConfig(true);
    try {
      const cfg = await fetchAlertConfig();
      configForm.setFieldsValue(cfg);
    } catch (err: unknown) {
      message.error(`加载告警治理配置失败：${err instanceof Error ? err.message : '未知错误'}`);
    } finally {
      setLoadingConfig(false);
    }
  };

  useEffect(() => {
    loadConfig();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // 2. 保存治理配置
  const handleSaveConfig = async (values: AlertGovernanceConfig) => {
    setSavingConfig(true);
    try {
      await updateAlertConfig(values);
      message.success('告警治理与去重规则已热更新生效');
      loadConfig();
    } catch (err: unknown) {
      message.error(`保存失败：${err instanceof Error ? err.message : '未知错误'}`);
    } finally {
      setSavingConfig(false);
    }
  };

  // 3. 模拟告警场景投递
  const handleRunSimulation = async () => {
    setSimulating(true);
    try {
      let rawBatch: RawAlert[] = [];
      const nowStr = new Date().toISOString();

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
            name: 'LinkDown', // 同指纹重复触发 -> 去重累加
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
            name: 'HighPacketDropRate',
            severity: 'major',
            entity_name: 'slice-1001',
            started_at: nowStr,
            labels: { slice_id: 'slice-1001' },
            description: 'Packet drop rate > 2.5%',
          },
        ];
      }

      const res = await ingestAlerts(rawBatch);
      message.success(
        `成功投递 ${rawBatch.length} 条原始告警，收敛生成/更新了 ${res.length} 个 Incident，即将跳转事件中心查看`
      );
      setTimeout(() => {
        navigate('/incidents');
      }, 1000);
    } catch (err: unknown) {
      message.error(`模拟投递失败：${err instanceof Error ? err.message : '未知错误'}`);
    } finally {
      setSimulating(false);
    }
  };

  const tabItems = [
    {
      key: 'governance',
      label: (
        <span>
          <SlidersOutlined />
          去重规则与治理配置
        </span>
      ),
      children: (
        <Spin spinning={loadingConfig}>
          <Form
            form={configForm}
            layout="horizontal"
            labelCol={{ span: 6 }}
            wrapperCol={{ span: 14 }}
            onFinish={handleSaveConfig}
            style={{ maxWidth: 900 }}
          >
            <Card
              bordered={false}
              style={{ background: 'transparent' }}
              title={
                <Space>
                  <FilterOutlined style={{ color: 'var(--color-primary)' }} />
                  <span style={{ color: 'var(--text-primary)' }}>
                    Keep 风格告警指纹与滑动窗口去重规则
                  </span>
                </Space>
              }
            >
              <Form.Item
                name="fingerprint_fields"
                label="参与指纹计算的关键字段"
                rules={[{ required: true, message: '请至少选择一个指纹字段' }]}
                extra="仅当这些字段值完全相同时，才判定为重复告警并触发去重压制"
              >
                <Select
                  mode="tags"
                  style={{ width: '100%' }}
                  placeholder="选择或输入指纹字段"
                  options={[
                    { label: 'source (数据源标识)', value: 'source' },
                    { label: 'name (告警名称)', value: 'name' },
                    { label: 'entity_uri (图实体 URI)', value: 'entity_uri' },
                    { label: 'severity (严重级别)', value: 'severity' },
                  ]}
                />
              </Form.Item>

              <Form.Item
                name="ignored_labels"
                label="去重时排除的跳变标签 (Ignored)"
                extra="计算指纹时自动忽略这些高频抖动标签（如时间戳、动态采样值、PID），避免去重失效"
              >
                <Select
                  mode="tags"
                  style={{ width: '100%' }}
                  placeholder="输入忽略的标签名，如: temp, value, pid"
                />
              </Form.Item>

              <Row gutter={16}>
                <Col span={12}>
                  <Form.Item
                    name="dedup_window_minutes"
                    label="去重抑制窗口 (分钟)"
                    labelCol={{ span: 12 }}
                    wrapperCol={{ span: 12 }}
                    rules={[{ required: true }]}
                    extra="在此时间窗口内再次收到相同指纹告警仅累加计数"
                  >
                    <InputNumber min={1} max={120} style={{ width: '100%' }} />
                  </Form.Item>
                </Col>
                <Col span={12}>
                  <Form.Item
                    name="group_window_minutes"
                    label="Incident 聚合窗口 (分钟)"
                    labelCol={{ span: 12 }}
                    wrapperCol={{ span: 12 }}
                    rules={[{ required: true }]}
                    extra="相同设备或拓扑关联告警自动收敛进同一事件的时间窗口"
                  >
                    <InputNumber min={1} max={240} style={{ width: '100%' }} />
                  </Form.Item>
                </Col>
              </Row>

              <Form.Item
                name="max_alerts"
                label="内存去重告警桶上限"
                rules={[{ required: true }]}
                extra="内存中保留的最大活动告警指纹缓存数量"
              >
                <InputNumber min={100} max={50000} style={{ width: 180 }} />
              </Form.Item>

              <Form.Item wrapperCol={{ offset: 6, span: 14 }} style={{ marginTop: 24 }}>
                <Space>
                  <Button
                    type="primary"
                    htmlType="submit"
                    loading={savingConfig}
                    icon={<CheckCircleOutlined />}
                  >
                    保存并热重载配置
                  </Button>
                  <Button onClick={loadConfig} disabled={savingConfig}>
                    重置
                  </Button>
                </Space>
              </Form.Item>
            </Card>
          </Form>
        </Spin>
      ),
    },
    {
      key: 'simulator',
      label: (
        <span>
          <PlayCircleOutlined />
          告警风暴模拟器
        </span>
      ),
      children: (
        <Card
          bordered={false}
          style={{ background: 'transparent', maxWidth: 800 }}
          title={
            <Space>
              <ThunderboltOutlined style={{ color: '#fa8c16' }} />
              <span style={{ color: 'var(--text-primary)' }}>模拟异构监控告警投递 (测试去重与 Incident 收敛)</span>
            </Space>
          }
        >
          <div style={{ marginBottom: 16, color: 'var(--text-secondary)', fontSize: 13 }}>
            选择一个预置网络故障场景，系统将以毫秒级向 <Text code>/api/v1/alerts/ingest</Text>{' '}
            投递包含重复告警和衍生协议告警的原始批次，并在收敛后自动导航至事件中心：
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
                  label: '场景 2: SRv6 业务切片 SLA 劣化告警 (带宽违规 + 丢包率升高)',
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
            style={{ marginTop: 12 }}
          >
            一键发射模拟告警批次
          </Button>
        </Card>
      ),
    },
  ];

  return (
    <div className="page-content">
      <div className="page-header">
        <h1 className="page-title">
          <Space>
            <SettingOutlined />
            告警治理与去重策略
          </Space>
        </h1>
      </div>

      <Tabs activeKey={activeTab} onChange={setActiveTab} items={tabItems} />
    </div>
  );
}
