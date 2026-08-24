import { useState, useEffect } from 'react';
import {
  Card,
  Button,
  Space,
  Form,
  InputNumber,
  Input,
  Select,
  Table,
  Tag,
  Switch,
  Modal,
  Popconfirm,
  message,
  Spin,
  Typography,
} from 'antd';
import {
  SlidersOutlined,
  PlusOutlined,
  EditOutlined,
  DeleteOutlined,
  DatabaseOutlined,
} from '@ant-design/icons';
import {
  fetchAlertConfig,
  updateAlertConfig,
  type AlertGovernanceConfig,
  type ProviderDedupRule,
} from '../api/alert';
import { fetchProviders, type DataProvider } from '../api/provider';

const { Text } = Typography;

export default function AlertDedup() {
  const [providerRuleForm] = Form.useForm();
  const [loading, setLoading] = useState(false);
  const [fullConfig, setFullConfig] = useState<AlertGovernanceConfig | null>(null);
  const [providers, setProviders] = useState<DataProvider[]>([]);

  // 数据源专属去重规则列表
  const [providerRules, setProviderRules] = useState<ProviderDedupRule[]>([]);
  const [modalOpen, setModalOpen] = useState(false);
  const [editingRuleId, setEditingRuleId] = useState<string | null>(null);

  const loadConfig = async () => {
    setLoading(true);
    try {
      const [cfg, provs] = await Promise.all([
        fetchAlertConfig(),
        fetchProviders().catch(() => []),
      ]);
      setFullConfig(cfg);
      setProviderRules(cfg.provider_dedup_rules || []);
      setProviders(provs);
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

  // 打开新增数据源去重策略弹窗
  const handleOpenAddProviderRule = () => {
    setEditingRuleId(null);
    providerRuleForm.resetFields();
    providerRuleForm.setFieldsValue({
      enabled: true,
      dedup_window_minutes: 5,
      fingerprint_fields: ['source', 'name', 'entity_uri'],
      ignored_labels: ['timestamp', 'value', 'pid', 'count'],
    });
    setModalOpen(true);
  };

  // 打开编辑数据源去重策略弹窗
  const handleOpenEditProviderRule = (record: ProviderDedupRule) => {
    setEditingRuleId(record.id);
    providerRuleForm.setFieldsValue({ ...record });
    setModalOpen(true);
  };

  // 保存数据源专属去重策略
  const handleSaveProviderRuleModal = async () => {
    try {
      const values = await providerRuleForm.validateFields();
      let updatedList: ProviderDedupRule[];
      if (editingRuleId) {
        updatedList = providerRules.map((r) =>
          r.id === editingRuleId ? { ...r, ...values } : r
        );
      } else {
        // 防重检查：同一 Provider 只能配置一条专属策略
        if (providerRules.some((r) => r.provider_id === values.provider_id)) {
          message.error('该数据源已配置专属去重策略，请直接编辑已有策略！');
          return;
        }
        const newRule: ProviderDedupRule = {
          ...values,
          id: `pdedup-${Date.now()}`,
        };
        updatedList = [...providerRules, newRule];
      }
      setProviderRules(updatedList);
      setModalOpen(false);

      // 持久化到后端
      await updateAlertConfig({
        ...(fullConfig || { dedup_window_minutes: 3, group_window_minutes: 5, fingerprint_fields: [], ignored_labels: [], max_alerts: 2000 }),
        provider_dedup_rules: updatedList,
      });
      message.success('数据源去重策略已保存生效！');
    } catch {
      // 校验失败
    }
  };

  // 删除数据源专属去重策略
  const handleDeleteProviderRule = async (ruleId: string) => {
    const updatedList = providerRules.filter((r) => r.id !== ruleId);
    setProviderRules(updatedList);
    await updateAlertConfig({
      ...(fullConfig || { dedup_window_minutes: 3, group_window_minutes: 5, fingerprint_fields: [], ignored_labels: [], max_alerts: 2000 }),
      provider_dedup_rules: updatedList,
    });
    message.success('数据源去重策略已删除');
  };

  // 启停状态切换
  const handleToggleStatus = async (ruleId: string, enabled: boolean) => {
    const updatedList = providerRules.map((r) =>
      r.id === ruleId ? { ...r, enabled } : r
    );
    setProviderRules(updatedList);
    await updateAlertConfig({
      ...(fullConfig || { dedup_window_minutes: 3, group_window_minutes: 5, fingerprint_fields: [], ignored_labels: [], max_alerts: 2000 }),
      provider_dedup_rules: updatedList,
    });
    message.success(`数据源策略已${enabled ? '启用' : '禁用'}`);
  };

  const columns = [
    {
      title: '适用数据源 (Provider)',
      key: 'provider',
      width: 240,
      render: (_: any, record: ProviderDedupRule) => {
        const p = providers.find((item) => item.id === record.provider_id);
        return (
          <div>
            <Space>
              <DatabaseOutlined style={{ color: '#1677ff' }} />
              <strong style={{ color: 'var(--text-primary)', fontSize: 13 }}>{p ? p.name : record.provider_id}</strong>
            </Space>
            {p && (
              <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginTop: 2 }}>
                {p.provider_type} {p.category ? `· ${p.category}` : ''}
              </div>
            )}
          </div>
        );
      },
    },
    {
      title: '去重滑动抑制窗口',
      dataIndex: 'dedup_window_minutes',
      key: 'dedup_window_minutes',
      width: 160,
      render: (mins: number) => (
        <Tag color="cyan" style={{ fontSize: 12 }}>
          ⏱️ {mins} 分钟
        </Tag>
      ),
    },
    {
      title: '指纹计算关键字段 (Fingerprint Fields)',
      dataIndex: 'fingerprint_fields',
      key: 'fingerprint_fields',
      render: (fields: string[]) => (
        <Space wrap size={[2, 4]}>
          {fields?.map((f) => (
            <Tag key={f} color="blue" style={{ fontSize: 11 }}>
              {f}
            </Tag>
          ))}
        </Space>
      ),
    },
    {
      title: '排除的跳变标签 (Ignored Labels)',
      dataIndex: 'ignored_labels',
      key: 'ignored_labels',
      render: (labels: string[]) => (
        <Space wrap size={[2, 4]}>
          {labels?.length ? (
            labels.map((l) => (
              <Tag key={l} color="default" style={{ fontSize: 11 }}>
                {l}
              </Tag>
            ))
          ) : (
            <Text type="secondary" style={{ fontSize: 12 }}>
              无
            </Text>
          )}
        </Space>
      ),
    },
    {
      title: '策略说明',
      dataIndex: 'description',
      key: 'description',
      render: (desc: string) => (
        <span style={{ fontSize: 12, color: 'var(--text-secondary)' }}>{desc || '-'}</span>
      ),
    },
    {
      title: '状态',
      key: 'enabled',
      width: 100,
      render: (_: any, r: ProviderDedupRule) => (
        <Switch
          checked={r.enabled}
          onChange={(val) => handleToggleStatus(r.id, val)}
          checkedChildren="启用"
          unCheckedChildren="禁用"
        />
      ),
    },
    {
      title: '操作',
      key: 'action',
      width: 120,
      render: (_: any, record: ProviderDedupRule) => (
        <Space size="small">
          <Button
            type="text"
            icon={<EditOutlined />}
            size="small"
            onClick={() => handleOpenEditProviderRule(record)}
          >
            编辑
          </Button>
          <Popconfirm
            title="确定删除此数据源的去重策略？"
            description="删除后，系统将对此数据源采用默认轻量去重抑制"
            onConfirm={() => handleDeleteProviderRule(record.id)}
            okText="确定"
            cancelText="取消"
          >
            <Button type="text" danger icon={<DeleteOutlined />} size="small">
              删除
            </Button>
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
            <SlidersOutlined />
            数据源告警去重策略 (Alert Deduplication)
          </Space>
        </h1>
      </div>

      <Spin spinning={loading}>
        <Card
          title={
            <Space>
              <DatabaseOutlined style={{ color: '#1677ff' }} />
              <span>数据源专属去重策略列表</span>
            </Space>
          }
          extra={
            <Button type="primary" icon={<PlusOutlined />} onClick={handleOpenAddProviderRule}>
              新增数据源策略
            </Button>
          }
          bordered={false}
          style={{ background: 'var(--bg-elevated)' }}
        >
          <div style={{ marginBottom: 16, color: 'var(--text-secondary)', fontSize: 13, lineHeight: 1.6 }}>
            基于 Keep AIOps 架构规范，针对不同数据源（SNMP 网管、Prometheus 探针、Controller 等）的推送频率与字段结构，独立制定滑动去重窗口与 SHA256 指纹计算维度。
          </div>
          <Table
            dataSource={providerRules}
            columns={columns}
            rowKey="id"
            pagination={false}
            locale={{ emptyText: '暂无数据源去重策略，点击右上角为已接入的数据源添加去重规则' }}
          />
        </Card>
      </Spin>

      {/* 新增/编辑数据源专属策略 Modal */}
      <Modal
        open={modalOpen}
        title={editingRuleId ? '编辑数据源去重策略' : '新增数据源去重策略'}
        onCancel={() => setModalOpen(false)}
        onOk={handleSaveProviderRuleModal}
        okText="保存策略"
        cancelText="取消"
        width={560}
      >
        <Form form={providerRuleForm} layout="vertical" style={{ marginTop: 12 }}>
          <Form.Item
            name="provider_id"
            label="绑定数据源 (Provider)"
            rules={[{ required: true, message: '请选择绑定的数据源' }]}
            extra="指定此去重策略适用的数据源实例"
          >
            <Select
              disabled={!!editingRuleId}
              placeholder="选择适用的数据源"
              options={providers.map((p) => ({
                label: `${p.name} (${p.provider_type}${p.category ? ` - ${p.category}` : ''})`,
                value: p.id,
              }))}
            />
          </Form.Item>

          <Form.Item
            name="dedup_window_minutes"
            label="滑动去重抑制窗口 (分钟)"
            rules={[{ required: true, message: '请输入去重窗口' }]}
            extra="在此时间跨度内重复收到相同指纹告警将仅累加计数 (Count++)，避免风暴刷屏"
          >
            <InputNumber min={1} max={120} style={{ width: '100%' }} />
          </Form.Item>

          <Form.Item
            name="fingerprint_fields"
            label="指纹计算核心关键字段 (Fingerprint Fields)"
            rules={[{ required: true, message: '请至少选择/输入一个指纹字段' }]}
            extra="仅当选中的字段值完全相同时，才判定为重复告警并触发去重压制"
          >
            <Select
              mode="tags"
              style={{ width: '100%' }}
              placeholder="输入或选择指纹字段"
              options={[
                { label: 'source (数据源标识)', value: 'source' },
                { label: 'name (告警名称)', value: 'name' },
                { label: 'entity_uri (图实体 URI)', value: 'entity_uri' },
                { label: 'severity (严重级别)', value: 'severity' },
                { label: 'component (硬件组件)', value: 'component' },
                { label: 'vrf (路由实例)', value: 'vrf' },
              ]}
            />
          </Form.Item>

          <Form.Item
            name="ignored_labels"
            label="排除的跳变标签 (Ignored Labels)"
            extra="计算指纹时自动忽略高频抖动标签（如时间戳、采样值、PID），避免去重失效"
          >
            <Select
              mode="tags"
              style={{ width: '100%' }}
              placeholder="如: timestamp, value, pid, count"
            />
          </Form.Item>

          <Form.Item name="description" label="策略场景说明">
            <Input.TextArea rows={2} placeholder="如: 专为数据中心物理交换机 SNMP Trap 设立的秒级高频去重" />
          </Form.Item>

          <Form.Item name="enabled" label="是否立即启用" valuePropName="checked">
            <Switch />
          </Form.Item>
        </Form>
      </Modal>
    </div>
  );
}
