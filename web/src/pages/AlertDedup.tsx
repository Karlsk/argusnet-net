import { useState, useEffect } from 'react';
import {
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
} from 'antd';
import {
  SlidersOutlined,
  CheckCircleOutlined,
} from '@ant-design/icons';
import {
  fetchAlertConfig,
  updateAlertConfig,
  type AlertGovernanceConfig,
} from '../api/alert';

export default function AlertDedup() {
  const [form] = Form.useForm();
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [fullConfig, setFullConfig] = useState<AlertGovernanceConfig | null>(null);

  const loadConfig = async () => {
    setLoading(true);
    try {
      const cfg = await fetchAlertConfig();
      setFullConfig(cfg);
      form.setFieldsValue({
        fingerprint_fields: cfg.fingerprint_fields,
        ignored_labels: cfg.ignored_labels,
        dedup_window_minutes: cfg.dedup_window_minutes,
        max_alerts: cfg.max_alerts,
      });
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

  const handleSave = async () => {
    try {
      const values = await form.validateFields();
      setSaving(true);
      const payload: AlertGovernanceConfig = {
        ...(fullConfig || { group_window_minutes: 5, rules: [] }),
        ...values,
      };
      await updateAlertConfig(payload);
      message.success('告警去重与抑制策略已成功更新并热生效！');
      loadConfig();
    } catch (err: unknown) {
      if (err instanceof Error) {
        message.error(`保存失败：${err.message}`);
      }
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="page-content">
      <div className="page-header">
        <h1 className="page-title">
          <Space>
            <SlidersOutlined />
            告警去重与抑制策略 (Alert Deduplication)
          </Space>
        </h1>
      </div>

      <Spin spinning={loading}>
        <Form form={form} layout="vertical">
          <Card
            bordered={false}
            style={{ background: 'var(--bg-elevated)' }}
          >
            <div style={{ marginBottom: 20, color: 'var(--text-secondary)', fontSize: 13, lineHeight: 1.6 }}>
              基于 Keep AIOps 规范，系统将依据选定的核心字段计算 SHA256 指纹。在滑动窗口内重复接收相同指纹的告警将仅累加触发计数（Count++），避免风暴刷屏。
            </div>
            <Form.Item
              name="fingerprint_fields"
              label="参与指纹计算的关键字段 (Fingerprint Fields)"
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
              label="去重时排除的跳变标签 (Ignored Labels)"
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
                  label="去重抑制滑动窗口 (分钟)"
                  rules={[{ required: true }]}
                  extra="在此时间窗口内再次收到相同指纹告警仅累加计数"
                >
                  <InputNumber min={1} max={60} style={{ width: '100%' }} />
                </Form.Item>
              </Col>
              <Col span={12}>
                <Form.Item
                  name="max_alerts"
                  label="内存活跃告警保留上限 (条)"
                  rules={[{ required: true }]}
                  extra="用于内存去重指纹 LRU 缓存上限"
                >
                  <InputNumber min={100} max={100000} style={{ width: '100%' }} />
                </Form.Item>
              </Col>
            </Row>

            <Form.Item style={{ marginTop: 16, marginBottom: 0 }}>
              <Button
                type="primary"
                icon={<CheckCircleOutlined />}
                onClick={handleSave}
                loading={saving}
                style={{ background: 'linear-gradient(135deg, #1677ff 0%, #36cfc9 100%)', borderColor: '#1677ff' }}
              >
                保存去重策略配置
              </Button>
            </Form.Item>
          </Card>
        </Form>
      </Spin>
    </div>
  );
}
