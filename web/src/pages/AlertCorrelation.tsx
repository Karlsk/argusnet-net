import { useState, useEffect, useRef } from 'react';
import {
  Card,
  Button,
  Space,
  Form,
  InputNumber,
  Input,
  Select,
  AutoComplete,
  Table,
  Tag,
  Switch,
  Modal,
  Popconfirm,
  message,
  Spin,
  Radio,
  Row,
  Col,
  Tooltip,
} from 'antd';
import {
  BranchesOutlined,
  PlusOutlined,
  EditOutlined,
  DeleteOutlined,
  ControlOutlined,
  SafetyCertificateOutlined,
  QuestionCircleOutlined,
} from '@ant-design/icons';
import {
  fetchAlertConfig,
  updateAlertConfig,
  type AlertGovernanceConfig,
  type CorrelationRule,
} from '../api/alert';
import { fetchProviders, type DataProvider } from '../api/provider';

export default function AlertCorrelation() {
  const [ruleForm] = Form.useForm();
  const [loading, setLoading] = useState(false);
  const [fullConfig, setFullConfig] = useState<AlertGovernanceConfig | null>(null);
  const [providers, setProviders] = useState<DataProvider[]>([]);

  // 兜底事件生成策略状态
  const [unmatchedStrategy, setUnmatchedStrategy] = useState<'fallback_incident' | 'ignore'>('fallback_incident');
  // 使用 ref 同步记录最新值，防止同一点击的多次事件冒泡触发重复网络请求
  const latestStrategyRef = useRef<'fallback_incident' | 'ignore'>('fallback_incident');

  // 规则列表状态
  const [rules, setRules] = useState<CorrelationRule[]>([]);
  const [editingRuleModalOpen, setEditingRuleModalOpen] = useState(false);
  const [editingRuleId, setEditingRuleId] = useState<string | null>(null);

  const loadConfig = async () => {
    setLoading(true);
    try {
      const [cfg, provs] = await Promise.all([
        fetchAlertConfig(),
        fetchProviders().catch(() => []),
      ]);
      setFullConfig(cfg);
      setRules(cfg.rules || []);
      const strat = cfg.unmatched_alert_strategy || 'fallback_incident';
      setUnmatchedStrategy(strat);
      latestStrategyRef.current = strat;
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

  const handleChangeStrategy = async (val: 'fallback_incident' | 'ignore') => {
    if (val === latestStrategyRef.current) {
      return; // 同步拦截：当前已处于该策略，不发起重复请求
    }
    latestStrategyRef.current = val;
    setUnmatchedStrategy(val);
    try {
      await updateAlertConfig({
        ...(fullConfig || {}),
        rules,
        unmatched_alert_strategy: val,
      });
      message.success(
        val === 'ignore'
          ? '已切换为「场景驱动模式」：未命中规则的告警将仅在告警流留存，不生成事件。'
          : '已切换为「全面收录模式」：未命中规则的告警将按实体独立生成兜底事件。'
      );
    } catch (err: unknown) {
      message.error(`更新策略失败：${err instanceof Error ? err.message : '未知错误'}`);
    }
  };

  const handleOpenAddRule = () => {
    setEditingRuleId(null);
    ruleForm.resetFields();
    ruleForm.setFieldsValue({
      enabled: true,
      provider_ids: [],
      group_by: 'device',
      window_minutes: 5,
      alert_names: [],
    });
    setEditingRuleModalOpen(true);
  };

  const handleOpenEditRule = (record: CorrelationRule) => {
    setEditingRuleId(record.id);
    ruleForm.resetFields();
    ruleForm.setFieldsValue({
      name: record.name,
      description: record.description || '',
      enabled: record.enabled,
      incident_prefix: record.incident_prefix || '',
      group_by: record.group_by || 'device',
      window_minutes: record.window_minutes || 5,
      alert_names: record.alert_names || [],
      provider_ids: record.provider_ids || [],
    });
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
      await updateAlertConfig({
        ...(fullConfig || {}),
        rules: updatedList,
        unmatched_alert_strategy: unmatchedStrategy,
      });
      message.success('规则已保存并应用！');
    } catch {
      // 校验失败
    }
  };

  const handleDeleteRule = async (ruleId: string) => {
    const updatedList = rules.filter((r) => r.id !== ruleId);
    setRules(updatedList);
    await updateAlertConfig({
      ...(fullConfig || {}),
      rules: updatedList,
      unmatched_alert_strategy: unmatchedStrategy,
    });
    message.success('规则已删除');
  };

  const handleToggleRuleStatus = async (ruleId: string, enabled: boolean) => {
    const updatedList = rules.map((r) => (r.id === ruleId ? { ...r, enabled } : r));
    setRules(updatedList);
    await updateAlertConfig({
      ...(fullConfig || {}),
      rules: updatedList,
      unmatched_alert_strategy: unmatchedStrategy,
    });
    message.success(`规则已${enabled ? '启用' : '禁用'}`);
  };

  const ruleColumns = [
    {
      title: '规则名称 / 场景描述',
      key: 'name',
      width: 260,
      render: (_: any, r: CorrelationRule) => (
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
      render: (_: any, r: CorrelationRule) => {
        if (!r.provider_ids || r.provider_ids.length === 0) {
          return <Tag color="default">🌐 跨数据源全局收敛</Tag>;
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
      title: '事件前缀 (Prefix)',
      dataIndex: 'incident_prefix',
      key: 'incident_prefix',
      width: 130,
      render: (prefix?: string) => {
        if (!prefix) return <span style={{ color: '#8c8c8c' }}>-</span>;
        return (
          <Tag color="orange" style={{ fontWeight: 500 }}>
            {prefix}
          </Tag>
        );
      },
    },
    {
      title: '聚合维度 (Group By)',
      dataIndex: 'group_by',
      key: 'group_by',
      width: 170,
      render: (dim: string) => {
        if (!dim) return <Tag color="default">默认实体自身</Tag>;
        switch (dim.toLowerCase()) {
          case 'device':
            return <Tag color="geekblue">同物理设备 (Device)</Tag>;
          case 'interface':
            return <Tag color="purple">同物理端口 (Interface)</Tag>;
          case 'slice':
            return <Tag color="cyan">同网络切片 (Slice)</Tag>;
          case 'topology':
            return <Tag color="blue">同拓扑邻域 (Topology)</Tag>;
          default:
            if (dim.toLowerCase().startsWith('label:') || dim.toLowerCase().startsWith('tag:') || dim.includes(',')) {
              return <Tag color="magenta">🏷️ 动态标签: {dim.replace(/label:|tag:/gi, '')}</Tag>;
            }
            return <Tag color="default">{dim}</Tag>;
        }
      },
    },
    {
      title: '时间收敛窗口',
      dataIndex: 'window_minutes',
      key: 'window_minutes',
      width: 130,
      render: (w?: number) => (
        <Tag color="cyan" style={{ fontSize: 12 }}>
          ⏱️ {w ? `${w} 分钟` : '5 分钟'}
        </Tag>
      ),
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
          >
            编辑
          </Button>
          <Popconfirm
            title="确定删除此收敛规则？"
            onConfirm={() => handleDeleteRule(r.id)}
            okText="删除"
            cancelText="取消"
          >
            <Button type="text" danger size="small" icon={<DeleteOutlined />}>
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
            <BranchesOutlined />
            事件关联与收敛规则 (Keep Correlation Rules)
          </Space>
        </h1>
      </div>

      <Spin spinning={loading}>
        {/* 全局兜底收敛策略设置卡片 */}
        <Card
          bordered={false}
          style={{ background: 'var(--bg-elevated)', marginBottom: 16 }}
          title={
            <Space>
              <ControlOutlined style={{ color: '#1677ff' }} />
              <span>未匹配规则兜底策略 (Fallback Policy)</span>
              {unmatchedStrategy === 'ignore' ? (
                <Tag color="orange" icon={<SafetyCertificateOutlined />}>严谨模式 (场景驱动)</Tag>
              ) : (
                <Tag color="blue">宽松模式 (全面收录)</Tag>
              )}
            </Space>
          }
        >
          <div style={{ marginBottom: 14, color: 'var(--text-secondary)', fontSize: 13, lineHeight: 1.6 }}>
            当外部监控数据源接入离散告警且<strong>未命中任何下方场景收敛规则</strong>时，系统采取的事件升级与过滤策略：
          </div>
          <Radio.Group
            value={unmatchedStrategy}
            onChange={(e) => handleChangeStrategy(e.target.value)}
            style={{ width: '100%' }}
          >
            <Row gutter={[16, 16]}>
              <Col xs={24} md={12}>
                <div
                  onClick={() => handleChangeStrategy('fallback_incident')}
                  style={{
                    padding: '14px 16px',
                    borderRadius: 8,
                    border: `1.5px solid ${unmatchedStrategy === 'fallback_incident' ? '#1677ff' : 'var(--border-color)'}`,
                    background: unmatchedStrategy === 'fallback_incident' ? 'rgba(22, 119, 255, 0.05)' : 'transparent',
                    cursor: 'pointer',
                    transition: 'all 0.2s',
                  }}
                >
                  <Radio value="fallback_incident">
                    <span style={{ fontWeight: 600, fontSize: 14, color: 'var(--text-primary)' }}>
                      📦 全面收录模式（宽松 - 默认）
                    </span>
                  </Radio>
                  <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginTop: 8, paddingLeft: 24, lineHeight: 1.6 }}>
                    未命中任何关联规则的告警，仍按单实体独立生成 Incident 事件。保障监控零遗漏，适合规则建设初期与全量演练阶段。
                  </div>
                </div>
              </Col>
              <Col xs={24} md={12}>
                <div
                  onClick={() => handleChangeStrategy('ignore')}
                  style={{
                    padding: '14px 16px',
                    borderRadius: 8,
                    border: `1.5px solid ${unmatchedStrategy === 'ignore' ? '#fa8c16' : 'var(--border-color)'}`,
                    background: unmatchedStrategy === 'ignore' ? 'rgba(250, 140, 22, 0.05)' : 'transparent',
                    cursor: 'pointer',
                    transition: 'all 0.2s',
                  }}
                >
                  <Radio value="ignore">
                    <span style={{ fontWeight: 600, fontSize: 14, color: 'var(--text-primary)' }}>
                      🎯 场景驱动模式（严谨 - 推荐生产）
                    </span>
                  </Radio>
                  <div style={{ fontSize: 12, color: 'var(--text-secondary)', marginTop: 8, paddingLeft: 24, lineHeight: 1.6 }}>
                    仅命中下方规则的告警才会升级为 Incident 事件；未命中的散落告警仅在「告警动态流」中记录观察，不生成事件，杜绝噪音轰炸。
                  </div>
                </div>
              </Col>
            </Row>
          </Radio.Group>
        </Card>

        {/* 自定义关联规则列表卡片 */}
        <Card
          title={
            <Space>
              <BranchesOutlined style={{ color: '#1677ff' }} />
              <span>事件关联规则集</span>
            </Space>
          }
          extra={
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={handleOpenAddRule}
            >
              新增收敛规则
            </Button>
          }
          bordered={false}
          style={{ background: 'var(--bg-elevated)' }}
        >
          <div style={{ marginBottom: 16, color: 'var(--text-secondary)', fontSize: 13, lineHeight: 1.6 }}>
            系统采用 <strong>场景规则驱动 (Rule-Driven)</strong> 的事件收敛模型。在滑动时间窗口内，命中关联收敛规则的告警将按照规则指定的拓扑维度（设备/端口/切片）自动聚合为单一 Incident；
            {unmatchedStrategy === 'ignore' ? (
              <span style={{ color: '#fa8c16', marginLeft: 4 }}>
                当前为「严谨模式」：未命中任何规则的告警将仅在告警动态流中留存观察，不生成事件。
              </span>
            ) : (
              <span style={{ color: '#1677ff', marginLeft: 4 }}>
                当前为「宽松模式」：未命中任何规则的告警将按精准实体独立生成兜底事件。
              </span>
            )}
          </div>
          <Table
            dataSource={rules}
            columns={ruleColumns}
            rowKey="id"
            pagination={false}
            locale={{ emptyText: '暂无关联收敛规则' }}
          />
        </Card>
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
        destroyOnClose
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
            name="provider_ids"
            label="适用数据源 (Providers)"
            extra="指定此规则适用的数据源实例；留空表示跨所有接入的数据源全局通用收敛"
          >
            <Select
              mode="multiple"
              placeholder="留空表示跨数据源全局收敛 (适用于全部数据源)"
              allowClear
              options={providers.map((p) => ({
                label: `${p.name} (${p.provider_type}${p.category ? ` - ${p.category}` : ''})`,
                value: p.id,
              }))}
            />
          </Form.Item>

          <Form.Item
            name="alert_names"
            label={
              <Space size={4}>
                <span>匹配的告警名集合 (Alert Names)</span>
                <Tooltip title="命中逻辑：OR 包含关系（告警命中列表中的任意一项即可触发该规则聚合）。匹配方式：默认精确匹配（忽略大小写），支持 * 通配符模糊匹配（如 Link*、*Down*）。">
                  <QuestionCircleOutlined style={{ color: 'var(--text-secondary)', cursor: 'help' }} />
                </Tooltip>
              </Space>
            }
            rules={[{ required: true, message: '请至少指定一个匹配告警名称' }]}
            extra={
              <div style={{ fontSize: 12, color: 'var(--text-secondary)', lineHeight: 1.6, marginTop: 4 }}>
                <div>• <b>命中逻辑</b>：<b>OR 关系</b>（告警命中集合中<b>任意一项</b>即可关联聚合，无需全部出现）。</div>
                <div>• <b>匹配模式</b>：默认忽略大小写完全相等；支持使用 <code>*</code> 通配符（如 <code>Link*</code> 匹配所有链路告警，<code>*Down*</code> 匹配所有中断）。</div>
              </div>
            }
          >
            <Select
              mode="tags"
              placeholder="输入告警名或通配符（如 Link*）并按回车添加"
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
            name="incident_prefix"
            label="事件标题前缀 (Incident Prefix)"
            extra="聚合生成 Incident 时自动附加的语义化前缀，如: [骨干风暴] 或 [切片劣化] (留空则使用默认实体前缀)"
          >
            <Input placeholder="如: [骨干风暴] 或 [切片劣化]" />
          </Form.Item>

          <Form.Item
            name="group_by"
            label="聚合收敛维度 (Group By)"
            rules={[{ required: true, message: '请选择或输入聚合收敛维度' }]}
            extra="可选择内置拓扑/切片维度，或直接输入自定义标签（如: label:datacenter 或 label:dc,label:rack）"
          >
            <AutoComplete
              placeholder="选择预设维度或输入自定义动态标签 (如 label:datacenter)"
              options={[
                { label: '按物理设备维度合并 (device)', value: 'device' },
                { label: '按物理端口维度合并 (interface)', value: 'interface' },
                { label: '按网络切片维度合并 (slice)', value: 'slice' },
                { label: '按拓扑邻域维度合并 (topology)', value: 'topology' },
                { label: '🏷️ 按数据中心标签合并 (label:datacenter)', value: 'label:datacenter' },
                { label: '🏷️ 按机架标签合并 (label:rack)', value: 'label:rack' },
                { label: '🏷️ 数据中心+机架组合标签 (label:datacenter, label:rack)', value: 'label:datacenter, label:rack' },
              ]}
              filterOption={(inputValue, option) =>
                ((option?.label as string) || '').toLowerCase().includes(inputValue.toLowerCase()) ||
                ((option?.value as string) || '').toLowerCase().includes(inputValue.toLowerCase())
              }
            />
          </Form.Item>

          <Form.Item
            name="window_minutes"
            label="时间收敛窗口 (分钟)"
            extra="针对此特定故障场景设定的独立时间跨度（默认 5 分钟）"
          >
            <InputNumber min={1} max={120} placeholder="默认 5 分钟" style={{ width: '100%' }} />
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
