import { useState, useEffect } from 'react';
import { useNavigate } from 'react-router-dom';
import {
  Tabs,
  Form,
  InputNumber,
  Switch,
  Button,
  Card,
  message,
  Spin,
  Space,
  Select,
  Table,
  Tag,
  Modal,
  Input,
  Row,
  Col,
  Typography,
  Radio,
  Alert,
} from 'antd';
import {
  SettingOutlined,
  SyncOutlined,
  CameraOutlined,
  SafetyCertificateOutlined,
  CheckCircleOutlined,
  CloudServerOutlined,
  EditOutlined,
  LinkOutlined,
  RobotOutlined,
  CopyOutlined,
  SafetyOutlined,
  ThunderboltOutlined,
  CodeOutlined,
  ReloadOutlined,
  ExclamationCircleOutlined,
  ApiOutlined,
  AimOutlined,
} from '@ant-design/icons';
import { fetchSystemConfig, saveSystemConfig, type SystemConfig } from '../api/config';
import { fetchConnectors, updateConnector, testConnector, toggleConnectorStatus, type ConnectorItem } from '../api/connector';
import { fetchMCPTools, type MCPToolsResponse, type MCPToolItem } from '../api/mcp';
import { fetchAudit } from '../api/audit';
import type { AuditEntry } from '../api/types';

const { Text } = Typography;

export default function Settings() {
  const navigate = useNavigate();
  const [form] = Form.useForm();
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);

  // 连接器配置相关状态
  const [connectors, setConnectors] = useState<ConnectorItem[]>([]);
  const [loadingConnectors, setLoadingConnectors] = useState(false);
  const [editConnModalOpen, setEditConnModalOpen] = useState(false);
  const [editingConnector, setEditingConnector] = useState<ConnectorItem | null>(null);
  const [connForm] = Form.useForm();
  const [testingConn, setTestingConn] = useState(false);
  const [savingConn, setSavingConn] = useState(false);
  const [activeTab, setActiveTab] = useState('sync');

  // MCP 工具集与安全审计状态
  const [mcpData, setMCPData] = useState<MCPToolsResponse | null>(null);
  const [loadingMCP, setLoadingMCP] = useState(false);
  const [mcpAudits, setMCPAudits] = useState<AuditEntry[]>([]);
  const [loadingMCPAudits, setLoadingMCPAudits] = useState(false);
  const [selectedConfigClient, setSelectedConfigClient] = useState<'claude_desktop' | 'cursor_or_opencode'>('claude_desktop');

  const loadConfig = async () => {
    setLoading(true);
    try {
      const cfg = await fetchSystemConfig();
      form.setFieldsValue({
        ...cfg,
        sync_interval_mins: Math.round(parseDurationToMins(cfg.sync_interval)),
        rca_auto_analyze: cfg.rca_auto_analyze ?? false,
        rca_strategy: cfg.rca_strategy || 'sop',
        rca_trigger_severity: cfg.rca_trigger_severity || 'major_critical',
        rca_timeout_seconds: cfg.rca_timeout_seconds || 60,
        rca_max_concurrent_tasks: cfg.rca_max_concurrent_tasks || 3,
      });
    } catch (err: unknown) {
      message.error(`加载配置失败：${err instanceof Error ? err.message : '未知错误'}`);
    } finally {
      setLoading(false);
    }
  };

  const loadConnectors = async () => {
    setLoadingConnectors(true);
    try {
      const data = await fetchConnectors();
      setConnectors(data);
    } catch (err: unknown) {
      message.error(`加载连接器失败：${err instanceof Error ? err.message : '未知错误'}`);
    } finally {
      setLoadingConnectors(false);
    }
  };

  const loadMCPData = async () => {
    setLoadingMCP(true);
    try {
      const res = await fetchMCPTools();
      setMCPData(res);
    } catch (err: unknown) {
      message.error(`加载 MCP 工具清单失败：${err instanceof Error ? err.message : '未知错误'}`);
    } finally {
      setLoadingMCP(false);
    }
  };

  const loadMCPAudits = async () => {
    setLoadingMCPAudits(true);
    try {
      const data = await fetchAudit(50);
      setMCPAudits(data);
    } catch (err: unknown) {
      message.error(`加载审计日志失败：${err instanceof Error ? err.message : '未知错误'}`);
    } finally {
      setLoadingMCPAudits(false);
    }
  };

  useEffect(() => {
    loadConfig();
    loadConnectors();
    loadMCPData();
    loadMCPAudits();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const onFinish = async (values: any) => {
    setSaving(true);
    try {
      const payload: SystemConfig = {
        ...values,
        sync_interval: `${values.sync_interval_mins}m`,
      };
      await saveSystemConfig(payload);
      message.success('系统设置已更新并实时生效');
      loadConfig();
    } catch (err: unknown) {
      message.error(`保存失败：${err instanceof Error ? err.message : '未知错误'}`);
    } finally {
      setSaving(false);
    }
  };

  // 简易 Duration 解析器
  const parseDurationToMins = (dur: string): number => {
    if (!dur) return 60;
    const match = dur.match(/^(\d+)h/);
    if (match) {
      return parseInt(match[1], 10) * 60;
    }
    const matchMin = dur.match(/^(\d+)m/);
    if (matchMin) {
      return parseInt(matchMin[1], 10);
    }
    return 60;
  };

  // ---------------------------------------------------------------------------
  // 连接器配置 Modal 控制交互逻辑
  // ---------------------------------------------------------------------------
  const openEditConnector = (record: ConnectorItem) => {
    setEditingConnector(record);
    
    // 平铺连接器的 config JSON 属性，以填充到 form item
    const formVals: Record<string, any> = {
      priority: record.priority,
      entity_types: record.entity_types,
    };
    
    if (record.config) {
      const configObj = record.config;
      for (const k in configObj) {
        if (k === 'auth') {
          formVals.auth_type = configObj.auth?.type || 'none';
          formVals.token = configObj.auth?.token || '';
          if (formVals.username == null) formVals.username = configObj.auth?.username || '';
          if (formVals.password == null) formVals.password = configObj.auth?.password || '';
        } else {
          formVals[k] = configObj[k];
        }
      }
    }
    
    connForm.setFieldsValue(formVals);
    setEditConnModalOpen(true);
  };

  const handleTestConnection = async () => {
    if (!editingConnector) return;
    setTestingConn(true);
    try {
      const vals = await connForm.validateFields();
      
      // 组装 config JSON
      const configObj: Record<string, any> = {};
      const isController = editingConnector?.type === 'controller';
      for (const k in vals) {
        if (k !== 'priority' && k !== 'entity_types' && !['auth_type', 'token'].includes(k)) {
          if (!isController && (k === 'username' || k === 'password')) {
            continue;
          }
          configObj[k] = vals[k];
        }
      }
      
      // 组装 auth
      if (vals.auth_type && vals.auth_type !== 'none') {
        const authObj: Record<string, any> = { type: vals.auth_type };
        if (vals.token) authObj.token = vals.token;
        if (!isController) {
          if (vals.username) authObj.username = vals.username;
          if (vals.password) authObj.password = vals.password;
        }
        configObj.auth = authObj;
      }

      await testConnector(editingConnector.name, {
        type: editingConnector.type,
        config: configObj,
        entity_types: vals.entity_types,
      });
      message.success(`数据源 "${editingConnector.name}" 测试连接成功！`);
      loadConnectors();
    } catch (err: unknown) {
      message.error(`测试连接失败：${err instanceof Error ? err.message : '请检查输入字段'}`);
    } finally {
      setTestingConn(false);
    }
  };

  const handleSaveConnector = async () => {
    if (!editingConnector) return;
    setSavingConn(true);
    try {
      const vals = await connForm.validateFields();
      
      const configObj: Record<string, any> = {};
      const isController = editingConnector?.type === 'controller';
      for (const k in vals) {
        if (k !== 'priority' && k !== 'entity_types' && !['auth_type', 'token'].includes(k)) {
          if (!isController && (k === 'username' || k === 'password')) {
            continue;
          }
          configObj[k] = vals[k];
        }
      }
      
      if (vals.auth_type && vals.auth_type !== 'none') {
        const authObj: Record<string, any> = { type: vals.auth_type };
        if (vals.token) authObj.token = vals.token;
        if (!isController) {
          if (vals.username) authObj.username = vals.username;
          if (vals.password) authObj.password = vals.password;
        }
        configObj.auth = authObj;
      }

      await updateConnector(editingConnector.name, {
        config: configObj,
        entity_types: vals.entity_types,
        priority: vals.priority || 0,
      });

      message.success(`连接器 "${editingConnector.name}" 配置更新并实时热重载生效`);
      setEditConnModalOpen(false);
      setEditingConnector(null);
      loadConnectors();
    } catch (err: unknown) {
      message.error(`保存失败：${err instanceof Error ? err.message : '请检查输入字段'}`);
    } finally {
      setSavingConn(false);
    }
  };

  const handleToggleConnector = (record: ConnectorItem, checked: boolean) => {
    const doToggle = async () => {
      try {
        await toggleConnectorStatus(record.name, checked);
        message.success(`连接器 "${record.name}" 已${checked ? '启用' : '禁用'}`);
        loadConnectors();
      } catch (err: unknown) {
        message.error(`操作失败：${err instanceof Error ? err.message : '未知错误'}`);
      }
    };

    if (!checked) {
      Modal.confirm({
        title: `确认禁用连接器 "${record.name}"？`,
        content: '禁用将立即生效并持久化，该数据源将不再参与后续拓扑采集与同步。',
        okText: '确认禁用',
        okType: 'danger',
        cancelText: '取消',
        onOk: doToggle,
      });
      return;
    }

    void doToggle();
  };

  // ---------------------------------------------------------------------------
  // 表格与 UI 定义
  // ---------------------------------------------------------------------------
  const connectorColumns = [
    {
      title: '连接器名称',
      dataIndex: 'name',
      key: 'name',
      render: (name: string) => <strong style={{ color: 'var(--text-primary)' }}>{name}</strong>,
    },
    {
      title: '类型',
      dataIndex: 'type',
      key: 'type',
      width: 120,
      render: (type: string) => {
        const color = type === 'controller' ? 'purple' : type === 'mock' ? 'default' : 'blue';
        return <Tag color={color}>{type.toUpperCase()}</Tag>;
      },
    },
    {
      title: '运行状态',
      dataIndex: 'status',
      key: 'status',
      width: 120,
      render: (status: string) => {
        if (status === 'active') {
          return <Tag color="success">ACTIVE</Tag>;
        }
        if (status === 'disabled') {
          return <Tag color="default">DISABLED</Tag>;
        }
        return <Tag color="error">ERROR</Tag>;
      },
    },
    {
      title: '启停开关',
      key: 'enable_switch',
      width: 110,
      render: (_: any, record: ConnectorItem) => (
        <Switch
          checked={record.status === 'active'}
          checkedChildren="启用"
          unCheckedChildren="禁用"
          onChange={(checked) => handleToggleConnector(record, checked)}
        />
      ),
    },
    {
      title: '上次连接测试',
      dataIndex: 'last_ping',
      key: 'last_ping',
      render: (t: string) => t || <span style={{ color: 'var(--text-secondary)' }}>-</span>,
    },
    {
      title: '操作',
      key: 'action',
      width: 100,
      render: (_: any, record: ConnectorItem) => (
        <Button
          type="link"
          icon={<EditOutlined />}
          onClick={() => openEditConnector(record)}
        >
          配置
        </Button>
      ),
    },
  ];

  // MCP 工具清单表格列定义
  const mcpToolColumns = [
    {
      title: '工具标识 (Tool Name)',
      dataIndex: 'name',
      key: 'name',
      width: 190,
      render: (text: string) => (
        <span style={{ fontFamily: 'monospace', fontWeight: 600, color: 'var(--color-primary, #1677ff)' }}>
          {text}
        </span>
      ),
    },
    {
      title: '中文名称',
      dataIndex: 'display_name',
      key: 'display_name',
      width: 180,
      render: (text: string) => <strong style={{ color: 'var(--text-primary)' }}>{text}</strong>,
    },
    {
      title: '分类',
      dataIndex: 'category',
      key: 'category',
      width: 110,
      render: (text: string) => <Tag color="geekblue">{text}</Tag>,
    },
    {
      title: '类型 / 风险等级',
      key: 'type_risk',
      width: 160,
      render: (_: any, r: MCPToolItem) => (
        <Space size="small">
          {r.type === 'write' ? (
            <Tag color="volcano" icon={<ThunderboltOutlined />}>写操作</Tag>
          ) : (
            <Tag color="green" icon={<SafetyOutlined />}>只读查询</Tag>
          )}
          {r.risk_level === 'high' && <Tag color="red">高危</Tag>}
          {r.risk_level === 'medium' && <Tag color="orange">中</Tag>}
          {r.risk_level === 'low' && <Tag color="blue">低</Tag>}
        </Space>
      ),
    },
    {
      title: '功能说明',
      dataIndex: 'description',
      key: 'description',
      render: (desc: string) => <span style={{ color: 'var(--text-secondary)' }}>{desc}</span>,
    },
  ];

  // MCP 审计日志表格列定义
  const auditColumns = [
    {
      title: '时间',
      dataIndex: 'timestamp',
      key: 'timestamp',
      width: 170,
      render: (t: string) => new Date(t).toLocaleString(),
    },
    {
      title: '操作类型 (Action)',
      dataIndex: 'action',
      key: 'action',
      width: 120,
      render: (action: string) => {
        const isDangerous = action === 'restore' || action === 'delete' || action === 'sync';
        return <Tag color={isDangerous ? 'volcano' : 'blue'}>{action.toUpperCase()}</Tag>;
      },
    },
    {
      title: '操作主体 (Actor)',
      dataIndex: 'actor',
      key: 'actor',
      width: 130,
      render: (actor: string) => <Tag color="purple">{actor || 'agent'}</Tag>,
    },
    {
      title: '快照 / 对象',
      dataIndex: 'snapshot',
      key: 'snapshot',
      width: 160,
      render: (snap: string) => snap || <span style={{ color: 'var(--text-secondary)' }}>-</span>,
    },
    {
      title: '详情',
      dataIndex: 'detail',
      key: 'detail',
      render: (detail: string, r: AuditEntry) => (
        <div>
          <span style={{ color: 'var(--text-primary)' }}>{detail}</span>
          {r.error && (
            <div style={{ color: '#ff4d4f', fontSize: '12px', marginTop: 2 }}>
              <ExclamationCircleOutlined /> 错误: {r.error}
            </div>
          )}
        </div>
      ),
    },
  ];

  const tabItems = [
    {
      key: 'sync',
      label: (
        <span>
          <SyncOutlined />
          同步调度
        </span>
      ),
      forceRender: true,
      children: (
        <Card
          bordered={false}
          style={{ background: 'transparent' }}
          title={
            <span style={{ color: 'var(--text-primary)' }}>
              全量/增量同步参数
            </span>
          }
        >
          <Form.Item
            name="sync_enabled"
            label="定时全量同步"
            valuePropName="checked"
            extra="开启后系统将在后台自动定期执行全量数据拉取与覆盖写入"
          >
            <Switch />
          </Form.Item>
          <Form.Item
            name="device_config_sync_enabled"
            label="同步设备全量配置"
            valuePropName="checked"
            extra="开启后，在全量同步时将异步拉取设备运行配置文件，并基于 SHA-256 哈希去重后存入 PostgreSQL 配置版本库，用于快照回溯与配置 Diff"
          >
            <Switch />
          </Form.Item>
          <Form.Item
            name="sync_interval_mins"
            label="同步周期 (分钟)"
            rules={[{ required: true, message: '请输入同步周期' }]}
            extra="设置自动同步执行的间隔，推荐不低于 10 分钟"
          >
            <InputNumber min={10} max={1440} style={{ width: 150 }} />
          </Form.Item>
          <Form.Item
            name="event_bus_mode"
            label="事件总线模式"
            rules={[{ required: true }]}
            extra="Channel 为纯内存模式，Kafka 为高可靠持久化管道。注意：修改此模式需要手动重启后端服务进程才能正式生效。"
          >
            <Select style={{ width: 200 }}>
              <Select.Option value="channel">Channel (内存)</Select.Option>
              <Select.Option value="kafka">Kafka (持久层)</Select.Option>
            </Select>
          </Form.Item>
          <Form.Item
            name="channel_buffer"
            label="Webhook 队列容量"
            rules={[{ required: true }]}
            extra="Webhook 接收缓冲区队列上限，满时会返回 503 限流状态"
          >
            <InputNumber min={10} max={1000} style={{ width: 150 }} />
          </Form.Item>

          {/* EventBus Kafka 参数 — 仅 kafka 模式时显示 */}
          <Form.Item noStyle shouldUpdate={(prev, curr) => prev.event_bus_mode !== curr.event_bus_mode}>
            {({ getFieldValue }) => {
              if (getFieldValue('event_bus_mode') === 'kafka') {
                return (
                  <Card
                    bordered={false}
                    size="small"
                    title="EventBus Kafka 配置"
                    style={{ background: 'var(--bg-elevated)', marginBottom: 16 }}
                    styles={{ header: { borderBottom: '1px solid var(--border-color)' } }}
                    extra={<span style={{ color: 'var(--text-secondary)', fontSize: 12 }}>修改后需重启</span>}
                  >
                    <Form.Item
                      name="event_bus_kafka_brokers"
                      label="Broker 地址"
                      extra="逗号分隔，如 172.17.1.224:9092,172.17.1.225:9092"
                    >
                      <Input placeholder="172.17.1.224:9092" />
                    </Form.Item>
                    <Form.Item
                      name="event_bus_kafka_topic"
                      label="Topic"
                    >
                      <Input placeholder="internal-sync-events" />
                    </Form.Item>
                    <Form.Item
                      name="event_bus_kafka_group_id"
                      label="Consumer Group ID"
                    >
                      <Input placeholder="network-twin" />
                    </Form.Item>
                  </Card>
                );
              }
              return null;
            }}
          </Form.Item>

          {/* 外部多源数据接入中台引导 (Data Providers) */}
          <Card
            bordered={false}
            size="small"
            title="外部多源数据接入 (Data Providers)"
            style={{ background: 'var(--bg-elevated)', marginBottom: 16 }}
            styles={{ header: { borderBottom: '1px solid var(--border-color)' } }}
          >
            <div style={{ padding: '8px 0', display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
              <div>
                <Text strong style={{ fontSize: 14 }}>
                  外部数据源已全面迁移至 Keep 风格的「数据源集成 (Providers)」中台
                </Text>
                <div style={{ color: 'var(--text-secondary)', fontSize: 13, marginTop: 4 }}>
                  支持配置多个独立的 Kafka 实例、业务流分发（监控告警流 vs 拓扑变更流）、热插拔与实时健康状态监控。
                </div>
              </div>
              <Button type="primary" icon={<ApiOutlined />} onClick={() => navigate('/providers')}>
                前往数据源管理
              </Button>
            </div>
          </Card>
        </Card>
      ),
    },
    {
      key: 'snapshot',
      label: (
        <span>
          <CameraOutlined />
          快照生命周期
        </span>
      ),
      forceRender: true,
      children: (
        <Card
          bordered={false}
          style={{ background: 'transparent' }}
          title={
            <span style={{ color: 'var(--text-primary)' }}>
              快照与逻辑 DB 策略
            </span>
          }
        >
          <Form.Item
            name="snapshot_retention_days"
            label="快照保留天数 (TTL)"
            rules={[{ required: true }]}
            extra="超出此天数的快照将被定期自动物理擦除。设置为 0 时表示永久保留"
          >
            <InputNumber min={0} max={365} style={{ width: 150 }} />
          </Form.Item>
          <Form.Item
            name="snapshot_max_active"
            label="最大活跃 DB 缓存"
            rules={[{ required: true }]}
            extra="内存中最多同时挂载的 Neo4j 活跃逻辑库上限，超出后走 LRU 淘汰机制"
          >
            <InputNumber min={1} max={20} style={{ width: 150 }} />
          </Form.Item>
          <Form.Item
            name="auto_checkpoint"
            label="自动 Checkpoint"
            valuePropName="checked"
            extra="全量同步成功后是否立即自动创建一份快照归档备份"
          >
            <Switch />
          </Form.Item>
        </Card>
      ),
    },
    {
      key: 'diagnosis',
      label: (
        <span>
          <AimOutlined />
          智能排障策略
        </span>
      ),
      forceRender: true,
      children: (
        <Card
          bordered={false}
          style={{ background: 'transparent' }}
          title={
            <span style={{ color: 'var(--text-primary)' }}>
              AIOps 根因分析与自动化诊断策略
            </span>
          }
        >
          {/* 策略概览提示 */}
          <Alert
            message="事件级处理器全局收敛策略"
            description="无需对每一个告警事件单独配置繁琐的处理器。平台采用统一的全局收敛策略：当告警流聚合成 Incident 时，系统根据下方配置自动或手动调度对应诊断引擎，确保排查结果确定性与快速收敛。"
            type="info"
            showIcon
            style={{ marginBottom: 20 }}
          />

          <Form.Item
            name="rca_auto_analyze"
            label="事件自动诊断"
            valuePropName="checked"
            extra="开启后，当系统聚合生成新的故障事件 (Incident) 时，将在后台自动发起静默排障分析，无需人工等待"
          >
            <Switch />
          </Form.Item>

          <Form.Item
            noStyle
            shouldUpdate={(prev, curr) => prev.rca_auto_analyze !== curr.rca_auto_analyze}
          >
            {({ getFieldValue }) => {
              const autoEnabled = getFieldValue('rca_auto_analyze');
              return (
                <Form.Item
                  name="rca_trigger_severity"
                  label="自动触发严重度"
                  rules={[{ required: true }]}
                  extra="限制仅对满足严重度阈值的故障事件自动拉起后台排查，避免低危告警突发造成算力与网络压力"
                >
                  <Select style={{ width: 280 }} disabled={!autoEnabled}>
                    <Select.Option value="major_critical">重要与严重故障 (Major & Critical，推荐)</Select.Option>
                    <Select.Option value="critical_only">仅严重故障 (Critical Only)</Select.Option>
                    <Select.Option value="all">所有告警级别 (All)</Select.Option>
                  </Select>
                </Form.Item>
              );
            }}
          </Form.Item>

          <Form.Item
            name="rca_strategy"
            label="诊断研判策略"
            rules={[{ required: true, message: '请选择诊断研判策略' }]}
            extra="决定排查执行时采用的技术路线：推荐采用标准 SOP 自动化排查模式"
          >
            <Radio.Group style={{ width: '100%' }}>
              <Row gutter={[16, 16]}>
                <Col span={24}>
                  <Radio value="sop" style={{ display: 'flex', alignItems: 'flex-start' }}>
                    <div>
                      <div style={{ fontWeight: 600, color: 'var(--text-primary)' }}>
                        标准 SOP 自动化排查 (SOP Only) <Tag color="blue">推荐</Tag>
                      </div>
                      <div style={{ color: 'var(--text-secondary)', fontSize: 13, marginTop: 2 }}>
                        基于成熟网络运维专家经验与 RFC 标准的确定性规则剧本，执行快、结果白盒可审计、零大模型幻觉风险。
                      </div>
                    </div>
                  </Radio>
                </Col>
                <Col span={24}>
                  <Radio value="hybrid" style={{ display: 'flex', alignItems: 'flex-start' }}>
                    <div>
                      <div style={{ fontWeight: 600, color: 'var(--text-primary)' }}>
                        SOP + AI 协同研判模式 (Hybrid)
                      </div>
                      <div style={{ color: 'var(--text-secondary)', fontSize: 13, marginTop: 2 }}>
                        先严格执行确定性 SOP 采集网络探针、协议状态与实时遥测指标，再由大模型融合拓扑与指标推导根因并输出白话处置建议。
                      </div>
                    </div>
                  </Radio>
                </Col>
                <Col span={24}>
                  <Radio value="ai" style={{ display: 'flex', alignItems: 'flex-start' }}>
                    <div>
                      <div style={{ fontWeight: 600, color: 'var(--text-primary)' }}>
                        纯 AI 深度自主推理 (AI Agent Only)
                      </div>
                      <div style={{ color: 'var(--text-secondary)', fontSize: 13, marginTop: 2 }}>
                        直接由 LLM Agent 针对多源告警上下文与图知识库进行多步反思与逻辑推演，适合探索疑难杂症，但耗时稍长。
                      </div>
                    </div>
                  </Radio>
                </Col>
              </Row>
            </Radio.Group>
          </Form.Item>

          <Form.Item
            name="rca_timeout_seconds"
            label="排障单次超时 (秒)"
            rules={[{ required: true }]}
            extra="单次诊断任务最大允许执行时长，超时后自动中止保护设备及通道资源"
          >
            <InputNumber min={10} max={600} style={{ width: 150 }} />
          </Form.Item>

          <Form.Item
            name="rca_max_concurrent_tasks"
            label="最大后台并发排障数"
            rules={[{ required: true }]}
            extra="限制后台同时并发执行排查的 Worker 任务上限，防止告警风暴时造成控制器与网络设备压力"
          >
            <InputNumber min={1} max={20} style={{ width: 150 }} />
          </Form.Item>
        </Card>
      ),
    },
    {
      key: 'security',
      label: (
        <span>
          <SafetyCertificateOutlined />
          安全与限流
        </span>
      ),
      forceRender: true,
      children: (
        <Card
          bordered={false}
          style={{ background: 'transparent' }}
          title={
            <span style={{ color: 'var(--text-primary)' }}>
              网关限流与故障熔断
            </span>
          }
        >
          <Form.Item
            name="rate_limit_rps"
            label="API 最大限制速率 (RPS)"
            rules={[{ required: true }]}
            extra="每秒令牌桶生成的 API 请求令牌速率上限"
          >
            <InputNumber min={1} max={1000} style={{ width: 150 }} />
          </Form.Item>
          <Form.Item
            name="rate_limit_burst"
            label="最大突发请求数"
            rules={[{ required: true }]}
            extra="限流令牌桶的最大令牌囤积容量上限"
          >
            <InputNumber min={1} max={2000} style={{ width: 150 }} />
          </Form.Item>
          <Form.Item
            name="cb_failure_threshold"
            label="熔断触发阈值 (连续错误)"
            rules={[{ required: true }]}
            extra="API 连续出现 5xx 错误达到此限度时自动熔断拉闸"
          >
            <InputNumber min={1} max={50} style={{ width: 150 }} />
          </Form.Item>
          <Form.Item
            name="cb_cooldown_seconds"
            label="熔断冷却期 (秒)"
            rules={[{ required: true }]}
            extra="熔断器拉闸断路后，进入半开状态重新探测前的休眠秒数"
          >
            <InputNumber min={5} max={600} style={{ width: 150 }} />
          </Form.Item>
        </Card>
      ),
    },
    {
      key: 'connectors',
      label: (
        <span>
          <CloudServerOutlined />
          连接器对接
        </span>
      ),
      forceRender: true,
      children: (
        <Card
          bordered={false}
          style={{ background: 'transparent' }}
          title={
            <span style={{ color: 'var(--text-primary)' }}>
              多源适配适配器管理
            </span>
          }
        >
          <Table
            dataSource={connectors}
            columns={connectorColumns}
            rowKey="name"
            loading={loadingConnectors}
            pagination={false}
            size="middle"
            style={{ background: 'transparent', width: '100%' }}
          />
        </Card>
      ),
    },
    {
      key: 'mcp',
      label: (
        <span>
          <RobotOutlined />
          AI / MCP 工具集
        </span>
      ),
      forceRender: true,
      children: (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 20 }}>
          {/* 状态统计卡片 */}
          <Row gutter={16}>
            <Col span={6}>
              <Card
                size="small"
                bordered={false}
                style={{
                  background: 'rgba(255, 255, 255, 0.02)',
                  border: '1px solid var(--border-color)',
                  borderRadius: 8,
                }}
              >
                <div style={{ color: 'var(--text-secondary)', fontSize: 13 }}>对外暴露工具总数</div>
                <div style={{ fontSize: 24, fontWeight: 'bold', color: 'var(--text-primary)', marginTop: 4 }}>
                  {mcpData?.total_tools ?? 7} <span style={{ fontSize: 13, fontWeight: 'normal', color: 'var(--text-secondary)' }}>个</span>
                </div>
              </Card>
            </Col>
            <Col span={6}>
              <Card
                size="small"
                bordered={false}
                style={{
                  background: 'rgba(255, 255, 255, 0.02)',
                  border: '1px solid var(--border-color)',
                  borderRadius: 8,
                }}
              >
                <div style={{ color: 'var(--text-secondary)', fontSize: 13 }}>只读探索工具</div>
                <div style={{ fontSize: 24, fontWeight: 'bold', color: '#52c41a', marginTop: 4 }}>
                  {mcpData?.read_only_count ?? 5} <span style={{ fontSize: 13, fontWeight: 'normal', color: 'var(--text-secondary)' }}>个 (安全)</span>
                </div>
              </Card>
            </Col>
            <Col span={6}>
              <Card
                size="small"
                bordered={false}
                style={{
                  background: 'rgba(255, 255, 255, 0.02)',
                  border: '1px solid var(--border-color)',
                  borderRadius: 8,
                }}
              >
                <div style={{ color: 'var(--text-secondary)', fontSize: 13 }}>写操作 / 运维工具</div>
                <div style={{ fontSize: 24, fontWeight: 'bold', color: '#fa8c16', marginTop: 4 }}>
                  {mcpData?.write_count ?? 2} <span style={{ fontSize: 13, fontWeight: 'normal', color: 'var(--text-secondary)' }}>个 (互斥写锁)</span>
                </div>
              </Card>
            </Col>
            <Col span={6}>
              <Card
                size="small"
                bordered={false}
                style={{
                  background: 'rgba(255, 255, 255, 0.02)',
                  border: '1px solid var(--border-color)',
                  borderRadius: 8,
                }}
              >
                <div style={{ color: 'var(--text-secondary)', fontSize: 13 }}>协议标准</div>
                <div style={{ fontSize: 14, fontWeight: 600, color: 'var(--color-primary, #1677ff)', marginTop: 8 }}>
                  stdio JSON-RPC (MCP)
                </div>
              </Card>
            </Col>
          </Row>

          {/* 外部 Agent 接入配置 */}
          <Card
            bordered={false}
            style={{ background: 'transparent' }}
            title={
              <Space>
                <CodeOutlined style={{ color: 'var(--color-primary, #1677ff)' }} />
                <span style={{ color: 'var(--text-primary)' }}>外部 Agent 接入配置 (MCP Client Config)</span>
              </Space>
            }
            extra={
              <Select
                value={selectedConfigClient}
                onChange={setSelectedConfigClient}
                style={{ width: 230 }}
                options={[
                  { label: 'Claude Desktop / Claude Code', value: 'claude_desktop' },
                  { label: 'Cursor / OpenCode IDE', value: 'cursor_or_opencode' },
                ]}
              />
            }
          >
            <div style={{ marginBottom: 10, color: 'var(--text-secondary)', fontSize: 13 }}>
              将以下 JSON 片段添加至客户端 MCP 配置文件中（如 <Text code>claude_desktop_config.json</Text> 或 <Text code>.cursor/mcp.json</Text>）：
            </div>
            <div style={{ position: 'relative' }}>
              <pre
                style={{
                  background: 'rgba(10, 14, 26, 0.75)',
                  padding: 16,
                  borderRadius: 8,
                  color: '#79c0ff',
                  fontFamily: 'monospace',
                  fontSize: 13,
                  lineHeight: 1.6,
                  overflowX: 'auto',
                  border: '1px solid rgba(22, 119, 255, 0.25)',
                  boxShadow: 'inset 0 1px 8px rgba(0, 0, 0, 0.4)',
                  margin: 0,
                }}
              >
                {JSON.stringify(
                  mcpData?.client_configs?.[selectedConfigClient] || {
                    mcpServers: {
                      'network-digital-twin': {
                        command: 'go',
                        args: ['run', './cmd/server/main.go'],
                      },
                    },
                  },
                  null,
                  2
                )}
              </pre>
              <Button
                size="small"
                icon={<CopyOutlined />}
                style={{ position: 'absolute', top: 12, right: 12 }}
                onClick={() => {
                  const content = JSON.stringify(
                    mcpData?.client_configs?.[selectedConfigClient],
                    null,
                    2
                  );
                  navigator.clipboard.writeText(content);
                  message.success('MCP 配置已复制到剪贴板');
                }}
              >
                复制配置
              </Button>
            </div>
          </Card>

          {/* MCP 工具清单与参数 Schema */}
          <Card
            bordered={false}
            style={{ background: 'transparent' }}
            title={
              <Space>
                <RobotOutlined style={{ color: '#52c41a' }} />
                <span style={{ color: 'var(--text-primary)' }}>已注册 MCP 工具与参数 Schema</span>
              </Space>
            }
            extra={
              <Button icon={<ReloadOutlined />} onClick={loadMCPData} loading={loadingMCP} size="small">
                刷新工具
              </Button>
            }
          >
            <Table
              dataSource={mcpData?.tools || []}
              columns={mcpToolColumns}
              rowKey="name"
              loading={loadingMCP}
              pagination={false}
              size="middle"
              style={{ background: 'transparent' }}
              expandable={{
                expandedRowRender: (record: MCPToolItem) => (
                  <div
                    style={{
                      padding: '12px 18px',
                      background: 'rgba(22, 119, 255, 0.03)',
                      border: '1px dashed rgba(22, 119, 255, 0.25)',
                      borderRadius: 8,
                    }}
                  >
                    <h4 style={{ margin: '0 0 10px 0', color: 'var(--text-primary)', fontSize: 13 }}>
                      参数 Schema 定义 ({record.parameters.length} 个字段):
                    </h4>
                    <Table
                      dataSource={record.parameters}
                      rowKey="name"
                      pagination={false}
                      size="small"
                      columns={[
                        {
                          title: '参数名',
                          dataIndex: 'name',
                          key: 'name',
                          width: 160,
                          render: (n: string) => <Text code>{n}</Text>,
                        },
                        {
                          title: '数据类型',
                          dataIndex: 'type',
                          key: 'type',
                          width: 120,
                          render: (t: string) => <Tag>{t}</Tag>,
                        },
                        {
                          title: '必填',
                          dataIndex: 'required',
                          key: 'required',
                          width: 80,
                          render: (req: boolean) =>
                            req ? <Tag color="error">必填</Tag> : <Tag color="default">可选</Tag>,
                        },
                        {
                          title: '说明',
                          dataIndex: 'description',
                          key: 'description',
                        },
                        {
                          title: '示例值',
                          dataIndex: 'example',
                          key: 'example',
                          render: (ex: string) => (ex ? <Text code>{ex}</Text> : '-'),
                        },
                      ]}
                    />
                    <div style={{ marginTop: 12 }}>
                      <Text style={{ color: 'var(--text-secondary)', fontSize: 12 }}>调用参数示例 JSON:</Text>
                      <pre
                        style={{
                          background: 'rgba(10, 14, 26, 0.75)',
                          padding: '8px 12px',
                          borderRadius: 6,
                          color: '#7ee787',
                          fontFamily: 'monospace',
                          fontSize: 12,
                          border: '1px solid rgba(22, 119, 255, 0.15)',
                          marginTop: 6,
                          marginBottom: 0,
                        }}
                      >
                        {record.example_usage}
                      </pre>
                    </div>
                  </div>
                ),
              }}
            />
          </Card>

          {/* Agent 运维调用审计日志 */}
          <Card
            bordered={false}
            style={{ background: 'transparent' }}
            title={
              <Space>
                <SafetyOutlined style={{ color: '#faad14' }} />
                <span style={{ color: 'var(--text-primary)' }}>Agent 运维操作安全审计日志 (最近 50 条)</span>
              </Space>
            }
            extra={
              <Button icon={<ReloadOutlined />} onClick={loadMCPAudits} loading={loadingMCPAudits} size="small">
                刷新日志
              </Button>
            }
          >
            <Table
              dataSource={mcpAudits}
              columns={auditColumns}
              rowKey={(r, idx) => `${r.timestamp}-${idx}`}
              loading={loadingMCPAudits}
              pagination={{ pageSize: 10 }}
              size="middle"
              style={{ background: 'transparent' }}
            />
          </Card>
        </div>
      ),
    },
  ];

  return (
    <div className="page-content">
      <div className="page-header">
        <h1 className="page-title">
          <Space>
            <SettingOutlined />
            系统设置
          </Space>
        </h1>
      </div>

      <Spin spinning={loading}>
        <Form
          form={form}
          layout="horizontal"
          labelCol={{ span: 6 }}
          wrapperCol={{ span: 14 }}
          onFinish={onFinish}
          preserve={true}
        >
          <Tabs
            activeKey={activeTab}
            onChange={setActiveTab}
            items={tabItems}
          />

          {/* 只在非 connectors 和非 mcp 激活时展示整体系统设置表单的保存栏 */}
          {activeTab !== 'connectors' && activeTab !== 'mcp' && (
            <Form.Item wrapperCol={{ offset: 6, span: 14 }} style={{ marginTop: 24 }}>
              <Space>
                <Button
                  type="primary"
                  htmlType="submit"
                  loading={saving}
                  icon={<CheckCircleOutlined />}
                >
                  保存系统设置
                </Button>
                <Button onClick={loadConfig} disabled={saving}>
                  重置
                </Button>
              </Space>
            </Form.Item>
          )}
        </Form>
      </Spin>

      {/* 编辑连接器配置 Modal */}
      <Modal
        title={
          <Space>
            <CloudServerOutlined />
            <span>配置连接器: {editingConnector?.name}</span>
          </Space>
        }
        open={editConnModalOpen}
        onOk={handleSaveConnector}
        onCancel={() => {
          setEditConnModalOpen(false);
          setEditingConnector(null);
        }}
        confirmLoading={savingConn}
        okText="保存并热更新"
        cancelText="关闭"
        width={650}
      >
        <Form
          form={connForm}
          layout="vertical"
          style={{ marginTop: 20 }}
          preserve={true}
        >
          {/* 通用基础选项 */}
          <Row gutter={16}>
            <Col span={12}>
              <Form.Item
                name="priority"
                label="优先级 (Priority)"
                rules={[{ required: true }]}
                extra="数据归一化冲突时，高优先级覆盖低优先级"
              >
                <InputNumber min={0} max={100} style={{ width: '100%' }} />
              </Form.Item>
            </Col>
            <Col span={12}>
              <Form.Item
                name="entity_types"
                label="支持采集的实体类型"
                rules={[{ required: true }]}
                extra="逗号或多选，本适配器支持拉取的图本体标签"
              >
                <Select mode="tags" style={{ width: '100%' }} tokenSeparators={[',']} />
              </Form.Item>
            </Col>
          </Row>

          {/* 针对 controller 连接器的特定字段 */}
          {editingConnector?.type === 'controller' && (
            <>
              <Form.Item
                name="base_url"
                label="控制器 Base URL"
                rules={[{ required: true, message: '请输入 Base URL' }]}
              >
                <Input placeholder="https://192.168.1.1:8711" />
              </Form.Item>
              <Row gutter={16}>
                <Col span={12}>
                  <Form.Item
                    name="token_url"
                    label="OAuth Token URL"
                  >
                    <Input placeholder="/oauth/token" />
                  </Form.Item>
                </Col>
                <Col span={12}>
                  <Form.Item
                    name="timeout"
                    label="请求超时时间 (timeout)"
                  >
                    <Input placeholder="60s" />
                  </Form.Item>
                </Col>
              </Row>
              <Form.Item
                name="device_id"
                label="目标设备标识 (Device ID)"
              >
                <Input placeholder="a1b2c3d4-e5f6-7890-abcd-ef1234567890" />
              </Form.Item>
              <Form.Item
                name="des_secret_key"
                label="3DES 加密密钥 (des_secret_key)"
                extra="用于在请求 OAuth 令牌时对密码进行 3DES 加密的密钥。必须为 24 字节。若为空，后台将默认降级为系统缺省密钥。"
              >
                <Input.Password placeholder="请输入 24 字节密钥，例如：9mng65v8jf4lxn93nabf981m" />
              </Form.Item>

              {/* 认证选项 */}
              <div style={{ border: '1px solid var(--border-color)', padding: 16, borderRadius: 6, marginBottom: 20 }}>
                <h4 style={{ color: 'var(--text-primary)', marginTop: 0, marginBottom: 12 }}>认证与安全 (AuthConfig)</h4>
                <Form.Item
                  name="auth_type"
                  label="认证方式"
                  rules={[{ required: true }]}
                >
                  <Select>
                    <Select.Option value="none">None (不认证)</Select.Option>
                    <Select.Option value="token">Bearer Token (秘钥校验)</Select.Option>
                    <Select.Option value="basic">Basic Auth (密码校验)</Select.Option>
                  </Select>
                </Form.Item>
                
                {/* 动态显示 Username/Password/Token 的输入框 */}
                <Form.Item noStyle shouldUpdate={(prev, curr) => prev.auth_type !== curr.auth_type}>
                  {({ getFieldValue }) => {
                    const authType = getFieldValue('auth_type');
                    if (authType === 'basic') {
                      return (
                        <Row gutter={16}>
                          <Col span={12}>
                            <Form.Item
                              name="username"
                              label="Username"
                              rules={[{ required: true }]}
                            >
                              <Input />
                            </Form.Item>
                          </Col>
                          <Col span={12}>
                            <Form.Item
                              name="password"
                              label="Password"
                              rules={[{ required: true }]}
                            >
                              <Input.Password />
                            </Form.Item>
                          </Col>
                        </Row>
                      );
                    }
                    if (authType === 'token') {
                      return (
                        <Form.Item
                          name="token"
                          label="Bearer Token / Secret Key"
                          rules={[{ required: true }]}
                        >
                          <Input.Password placeholder="输入 OAuth Token" />
                        </Form.Item>
                      );
                    }
                    return null;
                  }}
                </Form.Item>
              </div>
            </>
          )}

          {/* 针对 mock 连接器的特定字段 */}
          {editingConnector?.type === 'mock' && (
            <Form.Item
              name="data_dir"
              label="Mock 数据文件夹 (data_dir)"
              rules={[{ required: true }]}
              extra="存放 JSON/YAML 静态 Mock 拓扑数据的目录路径"
            >
              <Input placeholder="testdata/mock_netbox" />
            </Form.Item>
          )}

          {/* 测试连接按钮 */}
          <div style={{ textAlign: 'right', marginTop: 10 }}>
            <Button
              type="dashed"
              icon={<LinkOutlined />}
              onClick={handleTestConnection}
              loading={testingConn}
              style={{ marginRight: 8 }}
            >
              测试连通性 (Ping)
            </Button>
          </div>
        </Form>
      </Modal>
    </div>
  );
}
