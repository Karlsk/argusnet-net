import { useState, useEffect } from 'react';
import {
  Card,
  Button,
  Space,
  Form,
  InputNumber,
  Row,
  Col,
  Table,
  Tag,
  Switch,
  Input,
  Popconfirm,
  Modal,
  Spin,
  message,
  Select,
} from 'antd';
import {
  BranchesOutlined,
  SaveOutlined,
  PlusOutlined,
  EditOutlined,
  DeleteOutlined,
  NodeIndexOutlined,
} from '@ant-design/icons';
import {
  fetchAlertConfig,
  updateAlertConfig,
  type AlertGovernanceConfig,
  type CorrelationRule,
} from '../api/alert';

export default function AlertCorrelation() {
  const [form] = Form.useForm();
  const [ruleForm] = Form.useForm();
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [fullConfig, setFullConfig] = useState<AlertGovernanceConfig | null>(null);

  // 规则列表状态
  const [rules, setRules] = useState<CorrelationRule[]>([]);
  const [editingRuleModalOpen, setEditingRuleModalOpen] = useState(false);
  const [editingRuleId, setEditingRuleId] = useState<string | null>(null);

  const loadConfig = async () => {
    setLoading(true);
    try {
      const cfg = await fetchAlertConfig();
      setFullConfig(cfg);
      form.setFieldsValue({
        group_window_minutes: cfg.group_window_minutes,
      });
      setRules(cfg.rules || []);
    } catch (err: unknown) {
      message.error(`加载配置失败：${err instanceof Error ? err.message : '未知错误'}`);
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    loadConfig();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const handleSaveGlobal = async () => {
    try {
      const values = await form.validateFields();
      setSaving(true);
      const payload: AlertGovernanceConfig = {
        ...(fullConfig || { dedup_window_minutes: 3, fingerprint_fields: [], ignored_labels: [], max_alerts: 2000 }),
        ...values,
        rules: rules,
      };
      await updateAlertConfig(payload);
      message.success('聚合时间窗口已成功更新！');
      loadConfig();
    } catch (err: unknown) {
      if (err instanceof Error) {
        message.error(`保存失败：${err.message}`);
      }
    } finally {
      setSaving(false);
    }
  };

  const handleOpenAddRule = () => {
    setEditingRuleId(null);
    ruleForm.resetFields();
    ruleForm.setFieldsValue({
      enabled: true,
      group_by: 'device',
      alert_names: [],
    });
    setEditingRuleModalOpen(true);
  };

  const handleOpenEditRule = (record: CorrelationRule) => {
    setEditingRuleId(record.id);
    ruleForm.setFieldsValue({ ...record });
    setEditingRuleModalOpen(true);
  };

  const handleSaveRuleModal = async () => {
    try {
      const values = await ruleForm.validateFields();
      let updatedList: CorrelationRule[];
      if (editingRuleId) {
        updatedList = rules.map((r) => (r.id === editingRuleId ? { ...r, ...values } : r));
      } else {
        const newRule: CorrelationRule = {
          ...values,
          id: `rule-${Date.now()}`,
        };
        updatedList = [...rules, newRule];
      }
      setRules(updatedList);
      setEditingRuleModalOpen(false);

      // 自动保存至后端
      const curFormValues = form.getFieldsValue();
      await updateAlertConfig({
        ...(fullConfig || { dedup_window_minutes: 3, fingerprint_fields: [], ignored_labels: [], max_alerts: 2000 }),
        ...curFormValues,
        rules: updatedList,
      });
      message.success('规则已保存并应用！');
    } catch {
      // 校验失败
    }
  };

  const handleDeleteRule = async (ruleId: string) => {
    const updatedList = rules.filter((r) => r.id !== ruleId);
    setRules(updatedList);
    const curFormValues = form.getFieldsValue();
    await updateAlertConfig({
      ...(fullConfig || { dedup_window_minutes: 3, fingerprint_fields: [], ignored_labels: [], max_alerts: 2000 }),
      ...curFormValues,
      rules: updatedList,
    });
    message.success('规则已删除');
  };

  const handleToggleRuleStatus = async (ruleId: string, enabled: boolean) => {
    const updatedList = rules.map((r) => (r.id === ruleId ? { ...r, enabled } : r));
    setRules(updatedList);
    const curFormValues = form.getFieldsValue();
    await updateAlertConfig({
      ...(fullConfig || { dedup_window_minutes: 3, fingerprint_fields: [], ignored_labels: [], max_alerts: 2000 }),
      ...curFormValues,
      rules: updatedList,
    });
    message.success(`规则已${enabled ? '启用' : '禁用'}`);
  };

  const ruleColumns = [
    {
      title: '规则名称 / 场景描述',
      key: 'name',
      width: 280,
      render: (_: any, r: CorrelationRule) => (
        <div>
          <strong style={{ color: 'var(--text-primary)', fontSize: 13 }}>{r.name}</strong>
          <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginTop: 2 }}>{r.description}</div>
        </div>
      ),
    },
    {
      title: '匹配的告警名集合 (Alert Set)',
      dataIndex: 'alert_names',
      key: 'alert_names',
      render: (names: string[]) => (
        <Space size={[4, 6]} wrap>
          {names?.map((n) => (
            <Tag key={n} color="blue" style={{ fontSize: 11 }}>
              {n}
            </Tag>
          ))}
        </Space>
      ),
    },
    {
      title: '聚合维度 (Group By)',
      dataIndex: 'group_by',
      key: 'group_by',
      width: 140,
      render: (dim: string) => {
        switch (dim) {
          case 'device':
            return <Tag color="geekblue">同物理设备 (Device)</Tag>;
          case 'interface':
            return <Tag color="purple">同物理端口 (Interface)</Tag>;
          case 'slice':
            return <Tag color="cyan">同网络切片 (Slice)</Tag>;
          default:
            return <Tag color="default">{dim}</Tag>;
        }
      },
    },
    {
      title: '时间收敛窗口',
      dataIndex: 'window_minutes',
      key: 'window_minutes',
      width: 130,
      render: (w?: number) => {
        if (w && w > 0) {
          return <Tag color="blue" style={{ fontWeight: 500 }}>{w} 分钟 (专属)</Tag>;
        }
        return <Tag color="default">继承全局 ({fullConfig?.group_window_minutes || 5}m)</Tag>;
      },
    },
    {
      title: '状态',
      dataIndex: 'enabled',
      key: 'enabled',
      width: 80,
      render: (enabled: boolean, r: CorrelationRule) => (
        <Switch
          size="small"
          checked={enabled}
          onChange={(checked) => handleToggleRuleStatus(r.id, checked)}
        />
      ),
    },
    {
      title: '操作',
      key: 'action',
      width: 120,
      render: (_: any, r: CorrelationRule) => (
        <Space size="small">
          <Button
            type="text"
            size="small"
            icon={<EditOutlined />}
            onClick={() => handleOpenEditRule(r)}
          />
          <Popconfirm
            title="确定删除此收敛规则？"
            onConfirm={() => handleDeleteRule(r.id)}
            okText="删除"
            cancelText="取消"
          >
            <Button type="text" danger size="small" icon={<DeleteOutlined />} />
          </Popconfirm>
        </Space>
      ),
    },
  ];

  return (
    <div className="page-content">
      <div className="page-header">
        <h1 className="page-title">
          <Space>
            <BranchesOutlined />
            事件关联与收敛规则 (Keep Correlation Rules)
          </Space>
        </h1>
      </div>

      <Spin spinning={loading}>
        <Form form={form} layout="vertical">
          {/* 时间收敛窗口卡片 */}
          <Card
            bordered={false}
            style={{ background: 'var(--bg-elevated)', marginBottom: 20 }}
          >
            <div style={{ marginBottom: 16, color: 'var(--text-secondary)', fontSize: 13, lineHeight: 1.6 }}>
              系统采用 <strong>场景规则驱动 (Rule-Driven)</strong> 的事件收敛模型。在滑动时间窗口内，命中下方关联收敛规则的告警将按照规则指定的拓扑维度（设备/端口/切片）自动聚合为单一 Incident；未命中任何规则的告警将按精准实体独立生成事件。
            </div>

            <Row gutter={24}>
              <Col span={12}>
                <Form.Item
                  name="group_window_minutes"
                  label="全局事件聚合时间窗口 (Group Window Minutes)"
                  rules={[{ required: true, message: '请输入聚合时间窗口' }]}
                  extra="多源告警被关联归入同一个 Incident 的最大时间间隔跨度（分钟）"
                >
                  <InputNumber min={1} max={60} addonAfter="分钟 (Minutes)" style={{ width: '100%' }} />
                </Form.Item>
              </Col>
              <Col span={12} style={{ display: 'flex', alignItems: 'center' }}>
                <Button
                  type="primary"
                  icon={<SaveOutlined />}
                  onClick={handleSaveGlobal}
                  loading={saving}
                  style={{ marginTop: 12, background: 'linear-gradient(135deg, #1677ff 0%, #36cfc9 100%)', borderColor: '#1677ff' }}
                >
                  保存时间窗口配置
                </Button>
              </Col>
            </Row>
          </Card>

          {/* 自定义多场景收敛规则列表 (Keep Rules) */}
          <Card
            bordered={false}
            style={{ background: 'var(--bg-elevated)' }}
            title={
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                <Space>
                  <NodeIndexOutlined style={{ color: '#1677ff' }} />
                  <span style={{ color: 'var(--text-primary)' }}>自定义场景关联收敛规则列表 (Keep Rules)</span>
                </Space>
                <Button type="primary" size="small" icon={<PlusOutlined />} onClick={handleOpenAddRule}>
                  新增收敛规则
                </Button>
              </div>
            }
          >
            <div style={{ marginBottom: 12, color: 'var(--text-secondary)', fontSize: 13 }}>
              自定义特定网络故障场景下的强关联规则。命中的告警集将优先按照规则指定的 Group By 维度执行精准收敛：
            </div>

            <Table
              dataSource={rules}
              columns={ruleColumns}
              rowKey="id"
              pagination={false}
              size="middle"
              bordered
            />
          </Card>
        </Form>
      </Spin>

      {/* 新增/编辑规则弹窗 */}
      <Modal
        open={editingRuleModalOpen}
        title={editingRuleId ? '编辑事件关联收敛规则' : '新增事件关联收敛规则'}
        onCancel={() => setEditingRuleModalOpen(false)}
        onOk={handleSaveRuleModal}
        okText="保存规则"
        cancelText="取消"
        width={560}
      >
        <Form form={ruleForm} layout="vertical" style={{ marginTop: 12 }}>
          <Form.Item
            name="name"
            label="规则名称"
            rules={[{ required: true, message: '请输入规则名称' }]}
          >
            <Input placeholder="如: 核心骨干链路与协议连锁风暴收敛" />
          </Form.Item>

          <Form.Item
            name="alert_names"
            label="匹配的告警名集合 (Alert Names)"
            rules={[{ required: true, message: '请至少指定一个匹配告警名称' }]}
            extra="输入告警名按回车添加，如: LinkDown, ISISAdjacencyLoss, BGPSessionFlap"
          >
            <Select
              mode="tags"
              placeholder="输入告警名并回车"
              options={[
                { label: 'LinkDown (物理端口中断)', value: 'LinkDown' },
                { label: 'ISISAdjacencyLoss (ISIS 邻居丢失)', value: 'ISISAdjacencyLoss' },
                { label: 'BGPSessionFlap (BGP 会话震荡)', value: 'BGPSessionFlap' },
                { label: 'HighDropRate (丢包率过高)', value: 'HighDropRate' },
                { label: 'SliceBandwidthViolation (切片带宽违规)', value: 'SliceBandwidthViolation' },
                { label: 'SliceLatencyViolation (切片延时超标)', value: 'SliceLatencyViolation' },
              ]}
            />
          </Form.Item>

          <Form.Item
            name="group_by"
            label="聚合收敛维度 (Group By)"
            rules={[{ required: true }]}
          >
            <Select
              options={[
                { label: '按物理设备维度合并 (device)', value: 'device' },
                { label: '按物理端口维度合并 (interface)', value: 'interface' },
                { label: '按网络切片维度合并 (slice)', value: 'slice' },
                { label: '按拓扑邻域维度合并 (topology)', value: 'topology' },
              ]}
            />
          </Form.Item>

          <Form.Item
            name="window_minutes"
            label="场景专属时间收敛窗口 (可选，分钟)"
            extra="针对此特定故障场景设定的独立时间跨度。留空或填 0 表示继承全局默认窗口"
          >
            <InputNumber min={1} max={120} placeholder={`继承全局 (${fullConfig?.group_window_minutes || 5}分钟)`} style={{ width: '100%' }} />
          </Form.Item>

          <Form.Item name="description" label="场景描述说明">
            <Input.TextArea rows={2} placeholder="说明此收敛规则的触发场景与预期效果" />
          </Form.Item>

          <Form.Item name="enabled" label="是否立即启用" valuePropName="checked">
            <Switch />
          </Form.Item>
        </Form>
      </Modal>
    </div>
  );
}
