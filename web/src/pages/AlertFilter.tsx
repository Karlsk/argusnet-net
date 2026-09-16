import { useState, useEffect } from 'react';
import {
  Card,
  Button,
  Space,
  Form,
  Select,
  Table,
  Tag,
  Switch,
  Input,
  Popconfirm,
  Modal,
  Spin,
  message,
  Divider,
} from 'antd';
import {
  FilterOutlined,
  PlusOutlined,
  EditOutlined,
  DeleteOutlined,
} from '@ant-design/icons';
import {
  fetchAlertConfig,
  updateAlertConfig,
  type AlertGovernanceConfig,
  type FilterRule,
} from '../api/alert';
import { fetchProviders, type DataProvider } from '../api/provider';

export default function AlertFilter() {
  const [ruleForm] = Form.useForm();
  const [loading, setLoading] = useState(false);
  const [fullConfig, setFullConfig] = useState<AlertGovernanceConfig | null>(null);
  const [providers, setProviders] = useState<DataProvider[]>([]);

  // 规则列表与弹窗
  const [filterRules, setFilterRules] = useState<FilterRule[]>([]);
  const [editingModalOpen, setEditingModalOpen] = useState(false);
  const [editingRuleId, setEditingRuleId] = useState<string | null>(null);

  const loadConfig = async () => {
    setLoading(true);
    try {
      const [cfg, provs] = await Promise.all([
        fetchAlertConfig(),
        fetchProviders().catch(() => []),
      ]);
      setFullConfig(cfg);
      setFilterRules(cfg.filter_rules || []);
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

  const handleOpenAddRule = () => {
    setEditingRuleId(null);
    ruleForm.resetFields();
    ruleForm.setFieldsValue({
      enabled: true,
      action: 'drop',
      provider_ids: [],
      sources: [],
      alert_names: [],
      severities: [],
    });
    setEditingModalOpen(true);
  };

  const handleOpenEditRule = (record: FilterRule) => {
    setEditingRuleId(record.id);
    ruleForm.resetFields(); // 先彻底清空表单中上一次的残留脏数据

    let labelMatchText = '';
    if (record.label_match) {
      labelMatchText = Object.entries(record.label_match)
        .map(([k, v]) => `${k}=${v}`)
        .join(', ');
    }
    ruleForm.setFieldsValue({
      name: record.name,
      description: record.description || '',
      enabled: record.enabled,
      action: record.action || 'drop',
      provider_ids: record.provider_ids || [],
      sources: record.sources || [],
      alert_names: record.alert_names || [],
      severities: record.severities || [],
      entity_pattern: record.entity_pattern || '',
      label_match_input: labelMatchText,
    });
    setEditingModalOpen(true);
  };

  const handleSaveRuleModal = async () => {
    try {
      const values = await ruleForm.validateFields();
      // 解析 label_match
      let labelMap: Record<string, string> | undefined;
      if (values.label_match_input && typeof values.label_match_input === 'string') {
        const parts = values.label_match_input.split(/[,，\s]+/);
        labelMap = {};
        for (const p of parts) {
          if (p.includes('=')) {
            const [k, v] = p.split('=');
            if (k.trim() && v.trim()) {
              labelMap[k.trim()] = v.trim();
            }
          }
        }
      }

      const ruleData: FilterRule = {
        id: editingRuleId || `filter-${Date.now()}`,
        name: values.name,
        enabled: values.enabled,
        provider_ids: values.provider_ids || [],
        sources: values.sources || [],
        alert_names: values.alert_names || [],
        severities: values.severities || [],
        entity_pattern: values.entity_pattern || '',
        label_match: labelMap,
        action: values.action || 'drop',
        description: values.description || '',
      };

      let updatedList: FilterRule[];
      if (editingRuleId) {
        updatedList = filterRules.map((r) => (r.id === editingRuleId ? ruleData : r));
      } else {
        updatedList = [...filterRules, ruleData];
      }

      setFilterRules(updatedList);
      setEditingModalOpen(false);

      // 自动保存配置
      await updateAlertConfig({
        ...(fullConfig || {}),
        filter_rules: updatedList,
      });
      message.success('过滤规则已保存并实时生效！');
    } catch {
      // 校验失败
    }
  };

  const handleDeleteRule = async (ruleId: string) => {
    const updatedList = filterRules.filter((r) => r.id !== ruleId);
    setFilterRules(updatedList);
    await updateAlertConfig({
      ...(fullConfig || {}),
      filter_rules: updatedList,
    });
    message.success('过滤规则已删除');
  };

  const handleToggleRule = async (ruleId: string, enabled: boolean) => {
    const updatedList = filterRules.map((r) => (r.id === ruleId ? { ...r, enabled } : r));
    setFilterRules(updatedList);
    await updateAlertConfig({
      ...(fullConfig || {}),
      filter_rules: updatedList,
    });
    message.success(`过滤规则已${enabled ? '启用' : '禁用'}`);
  };

  const columns = [
    {
      title: '规则名称 / 描述',
      key: 'name',
      width: 260,
      render: (_: any, r: FilterRule) => (
        <div>
          <strong style={{ color: 'var(--text-primary)', fontSize: 13 }}>{r.name}</strong>
          <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginTop: 2 }}>{r.description}</div>
        </div>
      ),
    },
    {
      title: '适用数据源 (Providers)',
      key: 'providers',
      width: 220,
      render: (_: any, r: FilterRule) => {
        if (!r.provider_ids || r.provider_ids.length === 0) {
          return <Tag color="default">🌐 全部数据源 (全局通用)</Tag>;
        }
        return (
          <Space wrap size={[2, 4]}>
            {r.provider_ids.map((pid) => {
              const p = providers.find((item) => item.id === pid);
              return (
                <Tag key={pid} color="geekblue" style={{ fontSize: 11 }}>
                  {p ? p.name : pid}
                </Tag>
              );
            })}
          </Space>
        );
      },
    },
    {
      title: '前置拦截条件 (Filter Condition)',
      key: 'conditions',
      render: (_: any, r: FilterRule) => (
        <Space direction="vertical" size={2} style={{ fontSize: 12 }}>
          {r.severities && r.severities.length > 0 && (
            <div>
              <span style={{ color: 'var(--text-secondary)' }}>级别: </span>
              {r.severities.map((s) => (
                <Tag key={s} color={s === 'info' ? 'default' : s === 'warning' ? 'gold' : 'volcano'}>
                  {s.toUpperCase()}
                </Tag>
              ))}
            </div>
          )}
          {r.alert_names && r.alert_names.length > 0 && (
            <div>
              <span style={{ color: 'var(--text-secondary)' }}>告警名: </span>
              {r.alert_names.map((n) => (
                <Tag key={n} color="blue">
                  {n}
                </Tag>
              ))}
            </div>
          )}
          {r.entity_pattern && (
            <div>
              <span style={{ color: 'var(--text-secondary)' }}>实体包含: </span>
              <Tag color="cyan">{r.entity_pattern}</Tag>
            </div>
          )}
          {r.label_match && Object.keys(r.label_match).length > 0 && (
            <div>
              <span style={{ color: 'var(--text-secondary)' }}>标签匹配: </span>
              {Object.entries(r.label_match).map(([k, v]) => (
                <Tag key={k} color="purple">
                  {k}={v}
                </Tag>
              ))}
            </div>
          )}
          {r.sources && r.sources.length > 0 && (
            <div>
              <span style={{ color: 'var(--text-secondary)' }}>数据源类型: </span>
              {r.sources.map((s) => (
                <Tag key={s}>{s}</Tag>
              ))}
            </div>
          )}
        </Space>
      ),
    },
    {
      title: '拦截动作',
      dataIndex: 'action',
      key: 'action',
      width: 130,
      render: (act: string) => (
        <Tag color={act === 'drop' ? 'error' : 'warning'} style={{ fontWeight: 500 }}>
          {act === 'drop' ? '🚫 直接丢弃 (Drop)' : '🔇 静默忽略 (Silence)'}
        </Tag>
      ),
    },
    {
      title: '状态',
      dataIndex: 'enabled',
      key: 'enabled',
      width: 90,
      render: (enabled: boolean, r: FilterRule) => (
        <Switch
          size="small"
          checked={enabled}
          onChange={(checked) => handleToggleRule(r.id, checked)}
        />
      ),
    },
    {
      title: '操作',
      key: 'action_btn',
      width: 120,
      render: (_: any, r: FilterRule) => (
        <Space size="small">
          <Button
            type="text"
            size="small"
            icon={<EditOutlined />}
            onClick={() => handleOpenEditRule(r)}
          />
          <Popconfirm
            title="确定删除此过滤规则？"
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
            <FilterOutlined />
            告警前置过滤与静默规则 (Alert Filter & Silence)
          </Space>
        </h1>
      </div>

      <Spin spinning={loading}>
        <Card
          bordered={false}
          style={{ background: 'var(--bg-elevated)' }}
        >
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 16 }}>
            <div style={{ color: 'var(--text-secondary)', fontSize: 13, lineHeight: 1.6, maxWidth: 900 }}>
              在告警接入的最前置阶段（第 0 步）定义过滤黑名单与静默规则。命中规则的沙箱测试、低级探测与维护期噪音告警将直接被丢弃拦截，避免污染事件中心并节省 RCA 算力。
            </div>
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={handleOpenAddRule}
              style={{ background: 'linear-gradient(135deg, #1677ff 0%, #36cfc9 100%)', borderColor: '#1677ff' }}
            >
              新增过滤规则
            </Button>
          </div>

          <Table
            dataSource={filterRules}
            columns={columns}
            rowKey="id"
            pagination={false}
            size="middle"
            bordered
          />
        </Card>
      </Spin>

      {/* 新增/编辑规则弹窗 */}
      <Modal
        open={editingModalOpen}
        title={editingRuleId ? '编辑告警前置过滤规则' : '新增告警前置过滤规则'}
        onCancel={() => setEditingModalOpen(false)}
        onOk={handleSaveRuleModal}
        okText="保存规则"
        cancelText="取消"
        width={580}
        destroyOnClose
      >
        <Form form={ruleForm} layout="vertical" style={{ marginTop: 12 }}>
          <Form.Item
            name="name"
            label="规则名称"
            rules={[{ required: true, message: '请输入规则名称' }]}
          >
            <Input placeholder="如: 自动过滤测试环境与沙箱告警 (env=test)" />
          </Form.Item>

          <Form.Item name="description" label="场景描述说明">
            <Input.TextArea rows={2} placeholder="说明此过滤规则的触发场景与预期效果" />
          </Form.Item>

          <Divider plain style={{ fontSize: 12, margin: '12px 0', color: 'var(--text-secondary)' }}>
            前置匹配条件 (任一条件留空表示不限制)
          </Divider>

          <Form.Item
            name="provider_ids"
            label="适用数据源 (Providers)"
            extra="指定此规则适用的数据源实例；留空或全不选表示对所有接入的数据源全局通用生效"
          >
            <Select
              mode="multiple"
              placeholder="留空表示全局通用 (适用于全部数据源)"
              allowClear
              options={providers.map((p) => ({
                label: `${p.name} (${p.provider_type}${p.category ? ` - ${p.category}` : ''})`,
                value: p.id,
              }))}
            />
          </Form.Item>

          <Form.Item
            name="severities"
            label="匹配严重级别 (Severity)"
            extra="可多选，如仅拦截 INFO 信息级别或普通 WARNING 级别告警"
          >
            <Select
              mode="multiple"
              placeholder="选择拦截的严重级别"
              options={[
                { label: 'INFO (普通信息)', value: 'info' },
                { label: 'WARNING (轻微警告)', value: 'warning' },
                { label: 'MINOR (次要告警)', value: 'minor' },
                { label: 'MAJOR (重要告警)', value: 'major' },
                { label: 'CRITICAL (致命告警)', value: 'critical' },
              ]}
            />
          </Form.Item>

          <Form.Item
            name="alert_names"
            label="匹配告警名称 (Alert Names)"
            extra="输入特定告警名按回车添加，如: HeartbeatNotification, PingProbeLost"
          >
            <Select mode="tags" placeholder="输入告警名并回车" />
          </Form.Item>

          <Form.Item
            name="label_match_input"
            label="匹配标签键值 (Label Match)"
            extra="支持格式: env=test, stage=dev (当告警包含指定标签时命中)"
          >
            <Input placeholder="如: env=test, stage=dev" />
          </Form.Item>

          <Form.Item
            name="entity_pattern"
            label="实体名称/URI 包含匹配 (Entity Pattern)"
            extra="当实体 URI、设备名或 Hostname 包含此关键字时命中，如: test-, lab-, sandbox"
          >
            <Input placeholder="如: test- 或 lab-" />
          </Form.Item>

          <Form.Item
            name="action"
            label="拦截处置动作"
            rules={[{ required: true }]}
          >
            <Select
              options={[
                { label: '🚫 直接丢弃 (Drop) — 彻底丢弃，不进入去重与事件流', value: 'drop' },
                { label: '🔇 静默记录 (Silence) — 仅记录但不触发 Incident 生成', value: 'silence' },
              ]}
            />
          </Form.Item>

          <Form.Item name="enabled" label="是否立即启用" valuePropName="checked">
            <Switch />
          </Form.Item>
        </Form>
      </Modal>
    </div>
  );
}
