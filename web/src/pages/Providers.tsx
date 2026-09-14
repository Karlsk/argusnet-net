import React, { useState, useEffect } from 'react';
import {
  Card,
  Row,
  Col,
  Button,
  Tag,
  Switch,
  Typography,
  Space,
  Modal,
  Form,
  Input,
  Select,
  Radio,
  message,
  Popconfirm,
  Badge,
  Tooltip,
  Divider,
} from 'antd';
import {
  PlusOutlined,
  ReloadOutlined,
  ApiOutlined,
  ThunderboltOutlined,
  DeleteOutlined,
  EditOutlined,
  CloudServerOutlined,
  AlertOutlined,
  ClusterOutlined,
  ClockCircleOutlined,
} from '@ant-design/icons';
import {
  fetchProviders,
  createProvider,
  updateProvider,
  deleteProvider,
  testProvider,
  type DataProvider,
  type CreateProviderPayload,
} from '../api/provider';

const { Title, Text, Paragraph } = Typography;

export const Providers: React.FC = () => {
  const [providers, setProviders] = useState<DataProvider[]>([]);
  const [loading, setLoading] = useState(false);
  const [modalVisible, setModalVisible] = useState(false);
  const [editingProvider, setEditingProvider] = useState<DataProvider | null>(null);
  const [submitting, setSubmitting] = useState(false);
  const [testingId, setTestingId] = useState<string | null>(null);

  const [form] = Form.useForm();

  const loadData = async () => {
    setLoading(true);
    try {
      const data = await fetchProviders();
      setProviders(data);
    } catch (err: any) {
      message.error(`加载数据源失败: ${err.message || '网络异常'}`);
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    loadData();
  }, []);

  const handleOpenCreate = () => {
    setEditingProvider(null);
    form.resetFields();
    form.setFieldsValue({
      provider_type: 'kafka',
      category: 'alert',
      enabled: true,
      brokers: '172.17.1.224:9092',
      topic: 'network-alerts',
      group_id: 'network-twin-alerts',
      initial_offset: 'oldest',
    });
    setModalVisible(true);
  };

  const handleOpenEdit = (p: DataProvider) => {
    setEditingProvider(p);
    let cfg: any = {};
    if (typeof p.config === 'string') {
      try {
        cfg = JSON.parse(p.config);
      } catch {
        cfg = {};
      }
    } else {
      cfg = p.config || {};
    }

    form.resetFields();
    form.setFieldsValue({
      name: p.name,
      provider_type: p.provider_type,
      category: p.category,
      enabled: p.enabled,
      description: p.description,
      brokers: cfg.brokers || '',
      topic: cfg.topic || '',
      group_id: cfg.group_id || '',
      initial_offset: cfg.initial_offset || 'oldest',
      sasl_user: cfg.sasl_user || '',
      sasl_pass: cfg.sasl_pass || '',
    });
    setModalVisible(true);
  };

  const handleToggleEnable = async (p: DataProvider, checked: boolean) => {
    try {
      let cfg: any = p.config;
      if (typeof cfg === 'string') {
        try {
          cfg = JSON.parse(cfg);
        } catch {
          cfg = {};
        }
      }
      await updateProvider(p.id, {
        name: p.name,
        provider_type: p.provider_type,
        category: p.category,
        enabled: checked,
        config: cfg,
        description: p.description,
      });
      message.success(`数据源已${checked ? '启用并拉起消费协程' : '停用'}`);
      loadData();
    } catch (err: any) {
      message.error(`操作失败: ${err.message}`);
    }
  };

  const handleTestConnection = async (id: string) => {
    setTestingId(id);
    try {
      const res = await testProvider(id);
      if (res.connected) {
        message.success(res.message || '连接正常');
      } else {
        message.error(res.message || '连接失败');
      }
      loadData();
    } catch (err: any) {
      message.error(`测试失败: ${err.message}`);
    } finally {
      setTestingId(null);
    }
  };

  const handleDelete = async (id: string) => {
    try {
      await deleteProvider(id);
      message.success('数据源已删除');
      loadData();
    } catch (err: any) {
      message.error(`删除失败: ${err.message}`);
    }
  };

  const handleSubmit = async () => {
    try {
      const values = await form.validateFields();
      setSubmitting(true);

      const configObj: Record<string, any> = {
        brokers: values.brokers,
        topic: values.topic,
        group_id: values.group_id,
        initial_offset: values.initial_offset || 'oldest',
      };
      if (values.sasl_user) configObj.sasl_user = values.sasl_user;
      if (values.sasl_pass) configObj.sasl_pass = values.sasl_pass;

      const payload: CreateProviderPayload = {
        name: values.name,
        provider_type: values.provider_type,
        category: values.category,
        enabled: values.enabled,
        config: configObj,
        description: values.description,
      };

      if (editingProvider) {
        await updateProvider(editingProvider.id, payload);
        message.success('数据源已更新并热重载');
      } else {
        await createProvider(payload);
        message.success('数据源已创建并拉起');
      }

      setModalVisible(false);
      loadData();
    } catch (err: any) {
      if (err.errorFields) return;
      message.error(`保存失败: ${err.message || '未知异常'}`);
    } finally {
      setSubmitting(false);
    }
  };

  const renderConfigDetails = (p: DataProvider) => {
    let cfg: any = {};
    if (typeof p.config === 'string') {
      try {
        cfg = JSON.parse(p.config);
      } catch {
        cfg = {};
      }
    } else {
      cfg = p.config || {};
    }

    if (p.provider_type === 'kafka') {
      const isLatest = cfg.initial_offset === 'latest';
      return (
        <div style={{ fontSize: 12, color: 'var(--text-secondary)' }}>
          <div><Text strong style={{ color: 'var(--text-primary)' }}>Topic:</Text> <Tag color="blue">{cfg.topic || '-'}</Tag></div>
          <div style={{ marginTop: 4 }}><Text strong style={{ color: 'var(--text-primary)' }}>Brokers:</Text> {cfg.brokers || '-'}</div>
          <div style={{ marginTop: 4 }}><Text strong style={{ color: 'var(--text-primary)' }}>Group:</Text> {cfg.group_id || '-'}</div>
          <div style={{ marginTop: 4, display: 'flex', alignItems: 'center', gap: 6 }}>
            <Text strong style={{ color: 'var(--text-primary)' }}>位移策略:</Text>
            {isLatest ? (
              <Tag color="orange">⚡ 仅收最新 (Latest)</Tag>
            ) : (
              <Tag color="cyan">📦 全量追溯 (Earliest)</Tag>
            )}
          </div>
        </div>
      );
    }
    return <Text type="secondary">通用配置数据源</Text>;
  };

  const activeWorkersCount = providers.filter((p) => p.enabled).length;

  return (
    <div style={{ padding: '24px 32px', maxWidth: 1440, margin: '0 auto' }}>
      {/* 头部标题与统计 */}
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start', marginBottom: 24 }}>
        <div>
          <Title level={3} style={{ margin: 0, display: 'flex', alignItems: 'center', gap: 10 }}>
            <ApiOutlined style={{ color: 'var(--color-primary)' }} />
            数据源集成 (Data Providers)
          </Title>
          <Paragraph type="secondary" style={{ margin: '8px 0 0', fontSize: 13 }}>
            基于 Keep 架构理念的多源数据接入中台。按数据流类型（监控告警流 vs 拓扑变更流）分发并管理外部接入点。
          </Paragraph>
        </div>
        <Space>
          <Button icon={<ReloadOutlined />} onClick={loadData} loading={loading}>
            刷新
          </Button>
          <Button type="primary" icon={<PlusOutlined />} onClick={handleOpenCreate}>
            接入新数据源
          </Button>
        </Space>
      </div>

      {/* 概览指标卡片 */}
      <Row gutter={16} style={{ marginBottom: 24 }}>
        <Col span={6}>
          <Card bordered={false} style={{ background: 'var(--bg-elevated)', borderRadius: 8 }}>
            <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
              <div style={{ padding: 12, borderRadius: 8, background: 'rgba(59, 130, 246, 0.1)', color: '#3b82f6', fontSize: 22 }}>
                <CloudServerOutlined />
              </div>
              <div>
                <Text type="secondary" style={{ fontSize: 12 }}>已配置数据源</Text>
                <div style={{ fontSize: 24, fontWeight: 700 }}>{providers.length}</div>
              </div>
            </div>
          </Card>
        </Col>
        <Col span={6}>
          <Card bordered={false} style={{ background: 'var(--bg-elevated)', borderRadius: 8 }}>
            <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
              <div style={{ padding: 12, borderRadius: 8, background: 'rgba(16, 185, 129, 0.1)', color: '#10b981', fontSize: 22 }}>
                <ThunderboltOutlined />
              </div>
              <div>
                <Text type="secondary" style={{ fontSize: 12 }}>运行中协程 (Workers)</Text>
                <div style={{ fontSize: 24, fontWeight: 700 }}>{activeWorkersCount}</div>
              </div>
            </div>
          </Card>
        </Col>
        <Col span={6}>
          <Card bordered={false} style={{ background: 'var(--bg-elevated)', borderRadius: 8 }}>
            <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
              <div style={{ padding: 12, borderRadius: 8, background: 'rgba(239, 68, 68, 0.1)', color: '#ef4444', fontSize: 22 }}>
                <AlertOutlined />
              </div>
              <div>
                <Text type="secondary" style={{ fontSize: 12 }}>告警数据流 (Alerts)</Text>
                <div style={{ fontSize: 24, fontWeight: 700 }}>
                  {providers.filter((p) => p.category === 'alert').length}
                </div>
              </div>
            </div>
          </Card>
        </Col>
        <Col span={6}>
          <Card bordered={false} style={{ background: 'var(--bg-elevated)', borderRadius: 8 }}>
            <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
              <div style={{ padding: 12, borderRadius: 8, background: 'rgba(139, 92, 246, 0.1)', color: '#8b5cf6', fontSize: 22 }}>
                <ClusterOutlined />
              </div>
              <div>
                <Text type="secondary" style={{ fontSize: 12 }}>拓扑变更流 (Topology)</Text>
                <div style={{ fontSize: 24, fontWeight: 700 }}>
                  {providers.filter((p) => p.category === 'topology').length}
                </div>
              </div>
            </div>
          </Card>
        </Col>
      </Row>

      {/* 数据源卡片列表 */}
      <Row gutter={[16, 16]}>
        {providers.map((p) => {
          const isHealthy = p.status === 'HEALTHY' && p.enabled;
          const isError = p.status === 'ERROR' || p.status === 'DISCONNECTED';

          return (
            <Col xs={24} md={12} lg={12} key={p.id}>
              <Card
                bordered={false}
                style={{
                  background: 'var(--bg-elevated)',
                  borderRadius: 12,
                  border: isHealthy
                    ? '1px solid rgba(16, 185, 129, 0.2)'
                    : isError
                    ? '1px solid rgba(239, 68, 68, 0.3)'
                    : '1px solid var(--border-color)',
                  boxShadow: '0 4px 12px rgba(0,0,0,0.03)',
                }}
              >
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start' }}>
                  <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
                    <div
                      style={{
                        width: 44,
                        height: 44,
                        borderRadius: 10,
                        background: p.provider_type === 'kafka' ? 'rgba(239, 68, 68, 0.1)' : 'rgba(59, 130, 246, 0.1)',
                        display: 'flex',
                        alignItems: 'center',
                        justifyContent: 'center',
                        fontSize: 22,
                        color: p.provider_type === 'kafka' ? '#ef4444' : '#3b82f6',
                        fontWeight: 700,
                      }}
                    >
                      {p.provider_type === 'kafka' ? 'K' : 'P'}
                    </div>
                    <div>
                      <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                        <Text strong style={{ fontSize: 16 }}>{p.name}</Text>
                        {p.category === 'alert' ? (
                          <Tag color="error">🚨 监控告警流</Tag>
                        ) : (
                          <Tag color="purple">🌐 拓扑变更流</Tag>
                        )}
                      </div>
                      <Text type="secondary" style={{ fontSize: 12 }}>
                        {p.description || '无详细描述'}
                      </Text>
                    </div>
                  </div>
                  <Switch
                    checked={p.enabled}
                    onChange={(checked) => handleToggleEnable(p, checked)}
                    checkedChildren="运行中"
                    unCheckedChildren="已停用"
                  />
                </div>

                <Divider style={{ margin: '14px 0' }} />

                {/* 配置详情 */}
                {renderConfigDetails(p)}

                <Divider style={{ margin: '14px 0' }} />

                {/* 底部运行状态与操作 */}
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                  <div style={{ display: 'flex', alignItems: 'center', gap: 8, fontSize: 12 }}>
                    {p.enabled ? (
                      p.status === 'HEALTHY' ? (
                        <Badge status="success" text={<Text style={{ color: '#10b981' }}>正常运行</Text>} />
                      ) : p.status === 'DISCONNECTED' ? (
                        <Badge status="error" text={<Text style={{ color: '#ef4444' }}>连接断开</Text>} />
                      ) : (
                        <Badge status="warning" text={<Text style={{ color: '#f59e0b' }}>异常告警</Text>} />
                      )
                    ) : (
                      <Badge status="default" text={<Text type="secondary">已停用</Text>} />
                    )}

                    {p.last_sync_at && (
                      <Tooltip title={`最近接收: ${p.last_sync_at}`}>
                        <Text type="secondary" style={{ fontSize: 11, marginLeft: 8 }}>
                          <ClockCircleOutlined style={{ marginRight: 4 }} />
                          {p.last_sync_at.split('T')[1]?.substring(0, 8) || '刚刚'}
                        </Text>
                      </Tooltip>
                    )}
                  </div>

                  <Space size="small">
                    <Button
                      size="small"
                      icon={<ThunderboltOutlined />}
                      loading={testingId === p.id}
                      onClick={() => handleTestConnection(p.id)}
                    >
                      拨测
                    </Button>
                    <Button size="small" icon={<EditOutlined />} onClick={() => handleOpenEdit(p)}>
                      编辑
                    </Button>
                    <Popconfirm title="确定删除此数据源？" onConfirm={() => handleDelete(p.id)}>
                      <Button size="small" danger icon={<DeleteOutlined />} />
                    </Popconfirm>
                  </Space>
                </div>
              </Card>
            </Col>
          );
        })}
      </Row>

      {/* 新增 / 编辑 Modal */}
      <Modal
        title={editingProvider ? '编辑数据源配置' : '接入新数据源 (Provider)'}
        open={modalVisible}
        onCancel={() => setModalVisible(false)}
        onOk={handleSubmit}
        confirmLoading={submitting}
        width={600}
        destroyOnClose
      >
        <Form form={form} layout="vertical" style={{ marginTop: 16 }}>
          <Form.Item name="name" label="数据源实例名称" rules={[{ required: true, message: '请输入名称' }]}>
            <Input placeholder="例如: 生产核心网机房A告警Kafka" />
          </Form.Item>

          <Form.Item name="provider_type" label="数据源技术类型" rules={[{ required: true }]}>
            <Select>
              <Select.Option value="kafka">Apache Kafka (已支持)</Select.Option>
              <Select.Option value="prometheus" disabled>Prometheus (即将支持)</Select.Option>
              <Select.Option value="zabbix" disabled>Zabbix (即将支持)</Select.Option>
              <Select.Option value="webhook" disabled>Webhook HTTP (即将支持)</Select.Option>
            </Select>
          </Form.Item>

          <Form.Item
            name="category"
            label="数据业务流向 (路由目标)"
            rules={[{ required: true }]}
            extra="平台将根据业务分类，自动分流至告警事件治理中心或 Neo4j 拓扑构建引擎"
          >
            <Radio.Group buttonStyle="solid">
              <Radio.Button value="alert">🚨 监控告警流 (Alerts)</Radio.Button>
              <Radio.Button value="topology">🌐 网络拓扑变更流 (Topology)</Radio.Button>
            </Radio.Group>
          </Form.Item>

          <Form.Item name="enabled" label="创建后立即启用" valuePropName="checked">
            <Switch />
          </Form.Item>

          <Card size="small" title="Kafka 专属连接参数" style={{ background: 'var(--bg-base)', marginBottom: 16 }}>
            <Form.Item
              name="brokers"
              label="Broker 地址"
              rules={[{ required: true, message: '请输入 Broker 地址' }]}
              extra="支持逗号分隔多个集群节点"
            >
              <Input placeholder="172.17.1.224:9092,172.17.1.225:9092" />
            </Form.Item>

            <Form.Item
              name="topic"
              label="消费 Topic"
              rules={[{ required: true, message: '请输入 Topic' }]}
            >
              <Input placeholder="例如: network-alerts 或 external-sync-events" />
            </Form.Item>

            <Form.Item name="group_id" label="Consumer Group ID">
              <Input placeholder="例如: network-twin-alerts" />
            </Form.Item>

            <Form.Item
              name="initial_offset"
              label="消费位移策略 (Offset Strategy)"
              rules={[{ required: true, message: '请选择消费位移策略' }]}
              extra="控制断连重连或初次接入时，是否接收历史积压消息。生产环境大流量监控告警推荐“仅收最新”以防海量告警风暴。"
            >
              <Radio.Group style={{ width: '100%' }}>
                <Space direction="vertical" style={{ width: '100%' }}>
                  <Radio value="oldest" style={{ display: 'flex', alignItems: 'flex-start' }}>
                    <div>
                      <Text strong>📦 全量追溯 (Earliest - 默认)</Text>
                      <div style={{ fontSize: 12, color: 'var(--text-secondary)' }}>
                        从最早未确认位移开始消费，完整回放所有积压事件（保障数据完整，适合变更回放）
                      </div>
                    </div>
                  </Radio>
                  <Radio value="latest" style={{ display: 'flex', alignItems: 'flex-start' }}>
                    <div>
                      <Text strong>⚡ 仅收最新 (Latest - 防风暴推荐)</Text>
                      <div style={{ fontSize: 12, color: 'var(--text-secondary)' }}>
                        忽略断连期间的历史积压，启动时自动跳至最新位点，仅接收实时事件（适合高频监控告警）
                      </div>
                    </div>
                  </Radio>
                </Space>
              </Radio.Group>
            </Form.Item>

            <Row gutter={12}>
              <Col span={12}>
                <Form.Item name="sasl_user" label="SASL 用户名 (可选)">
                  <Input placeholder="admin" />
                </Form.Item>
              </Col>
              <Col span={12}>
                <Form.Item name="sasl_pass" label="SASL 密码 (可选)">
                  <Input.Password placeholder="******" />
                </Form.Item>
              </Col>
            </Row>
          </Card>

          <Form.Item name="description" label="描述备注">
            <Input.TextArea rows={2} placeholder="记录该数据源的具体来源环境与用途..." />
          </Form.Item>
        </Form>
      </Modal>
    </div>
  );
};

export default Providers;
