import { useCallback, useEffect, useRef, useState } from 'react';
import {
  Alert, Button, Card, Checkbox, Col, Form, Input, Modal, Popconfirm,
  Row, Segmented, Select, Space, Table, Tag, Typography, message,
} from 'antd';
import DeviceBatchImportModal from '../components/DeviceBatchImportModal';
import WebSSHTerminalDrawer from '../components/Bastion/WebSSHTerminalDrawer';
import { CodeOutlined, UploadOutlined, PlusOutlined, ReloadOutlined, SearchOutlined } from '@ant-design/icons';
import { deleteDevice, listDevices, saveDevice, type DeviceAsset, type ManualDevice } from '../api/cmdb';
import {
  getDeviceExt, listCredentials, normalizeDeviceUid, upsertDeviceExt,
  type DeviceExtAttr, type SSHCredential,
} from '../api/bastion';

const fields = [
  ['hostname', '主机名'], ['management_ip', '管理地址'], ['vendor', '厂商'],
  ['model', '型号'], ['device_type', '设备类型'], ['os_version', '系统版本'],
] as const;
const sources: Record<string, string> = {
  CONTROLLER: '控制器', MANUAL: '手工录入', CSV_IMPORT: 'CSV 导入', JSON_IMPORT: 'JSON 导入',
};
const types = ['Core', 'Edge', 'Access', 'Firewall', 'Switch'];
const errorText = (e: unknown) => e instanceof Error ? e.message : '操作失败，请重试';

export default function DeviceAssets() {
  const [rows, setRows] = useState<DeviceAsset[]>([]);
  const [source, setSource] = useState('ALL');
  const [search, setSearch] = useState('');
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [importing, setImporting] = useState(false);
  const [saving, setSaving] = useState(false);
  const [editing, setEditing] = useState<DeviceAsset | null>();
  const [extension, setExtension] = useState<DeviceExtAttr>();
  const [credentials, setCredentials] = useState<SSHCredential[]>([]);
  /** 要打开 WebSSH 终端的设备；为空表示终端抽屉关闭 */
  const [terminal, setTerminal] = useState<{ deviceUid: string; hostname: string }>();
  const [deviceForm] = Form.useForm<ManualDevice & { overwrite?: boolean }>();
  const [extForm] = Form.useForm<DeviceExtAttr>();
  const request = useRef(0);
  const reload = useCallback(async () => {
    const seq = ++request.current;
    setLoading(true);
    setError('');
    try {
      const data = await listDevices(source);
      if (seq === request.current) setRows(data);
    } catch (e) {
      if (seq === request.current) setError(errorText(e));
    } finally {
      if (seq === request.current) setLoading(false);
    }
  }, [source]);
  useEffect(() => { void reload(); }, [reload]);

  const credentialField = (
    <Form.Item label="SSH 凭据" name="ssh_credential_id">
      <Select allowClear placeholder="未绑定" options={credentials.map(c => ({
        label: c.cred_name + ' · ' + c.username, value: c.id,
      }))} />
    </Form.Item>
  );

  async function openDevice(row: DeviceAsset | null) {
    if (!row) {
      try { setCredentials(await listCredentials()); }
      catch (e) { setCredentials([]); message.warning(errorText(e)); }
    }
    deviceForm.resetFields();
    deviceForm.setFieldsValue(row?.manual ?? { device_type: 'Edge', locked_fields: [] });
    setEditing(row);
  }

  async function openExtension(row: DeviceAsset) {
    try {
      const [ext, choices] = await Promise.all([getDeviceExt(row.device_uri), listCredentials()]);
      setCredentials(choices);
      extForm.resetFields();
      extForm.setFieldsValue(ext);
      setExtension(ext);
    } catch (e) { message.error(errorText(e)); }
  }

  async function perform(action: () => Promise<unknown>) {
    setSaving(true);
    try {
      await action();
      setExtension(undefined);
      setEditing(undefined);
      message.success('设备资产已更新');
      await reload();
    } catch (e) { message.error(errorText(e)); }
    finally { setSaving(false); }
  }

  const query = search.trim().toLowerCase();
  const visible = rows.filter(r => [r.device_uri, r.effective.hostname, r.effective.management_ip,
    r.effective.model, r.effective.vendor].some(v => v?.toLowerCase().includes(query)));

  return <Space orientation="vertical" size="large" style={{ width: '100%' }}>
    <div>
      <Typography.Title level={3} style={{ margin: 0 }}>设备资产</Typography.Title>
      <Typography.Text type="secondary">查看控制器与手工设备的生效配置，管理字段保护和 SSH 凭据。</Typography.Text>
    </div>
    <Card>
      <Row justify="space-between" gutter={[12, 12]} style={{ marginBottom: 16 }}>
        <Col><Space wrap>
          <Segmented value={source} onChange={setSource} options={[
            { value: 'ALL', label: '全部' }, { value: 'CONTROLLER', label: '控制器' },
            { value: 'MANUAL', label: '手工及导入' },
          ]} />
          <Input allowClear prefix={<SearchOutlined />} placeholder="标识、主机名、地址或型号"
            value={search} onChange={e => setSearch(e.target.value)} style={{ width: 250 }} />
        </Space></Col>
        <Col><Space wrap>
          <Button icon={<ReloadOutlined />} onClick={reload} loading={loading}>刷新</Button>
          <Button icon={<UploadOutlined />} onClick={() => setImporting(true)}>批量导入</Button>
          <Button type="primary" icon={<PlusOutlined />} onClick={() => openDevice(null)}>新增设备</Button>
        </Space></Col>
      </Row>
      {error ? <Alert type="error" showIcon title={error} /> :
        <Table<DeviceAsset> rowKey="device_uri" dataSource={visible} loading={loading}
          scroll={{ x: 1090 }} pagination={{ showSizeChanger: true, showTotal: n => '共 ' + n + ' 台' }}
          columns={[
            { title: '设备', render: (_, r) => <><strong>{r.effective.hostname}</strong><br />
              <Typography.Text type="secondary">{normalizeDeviceUid(r.device_uri)}</Typography.Text></> },
            { title: '管理地址', render: (_, r) => r.effective.management_ip || '—' },
            { title: '类型', render: (_, r) => r.effective.device_type || '—' },
            { title: '厂商 / 型号', render: (_, r) => [r.effective.vendor, r.effective.model].filter(Boolean).join(' / ') || '—' },
            { title: '来源', render: (_, r) => <>
              {r.controller && <Tag color="blue">控制器</Tag>}
              {r.manual && <Tag color="cyan">{sources[r.source_mode]}</Tag>}</> },
            { title: '字段保护', render: (_, r) => r.manual?.locked_fields?.length ?
              <Tag color="gold">{r.manual.locked_fields.length} 项</Tag> : r.manual?.is_manual_locked ? <Tag color="gold">默认四项</Tag> : '—' },
            { title: '操作', fixed: 'right', width: 290, render: (_, r) => <Space size={4}>
              <Button type="link" size="small" icon={<CodeOutlined />}
                onClick={() => setTerminal({ deviceUid: r.device_uri, hostname: r.effective.hostname })}>终端</Button>
              <Button type="link" size="small" onClick={() => openExtension(r)}>扩展与凭据</Button>
              {r.manual && <>
                <Button type="link" size="small" onClick={() => openDevice(r)}>编辑</Button>
                <Popconfirm title={r.controller ? '撤销人工覆盖并保留控制器设备？' : '删除设备、扩展信息及 SSH 绑定？'}
                  description="凭据实体和审计记录会保留。" onConfirm={() => perform(() => deleteDevice(r.device_uri))}>
                  <Button danger type="link" size="small">{r.controller ? '撤销覆盖' : '删除'}</Button>
                </Popconfirm>
              </>}
            </Space> },
          ]} />}
    </Card>
    {importing && <DeviceBatchImportModal onClose={() => setImporting(false)}
      onImported={() => { setImporting(false); void reload(); }} />}
    <Modal forceRender title={editing ? '编辑手工记录' : '新增设备'} open={editing !== undefined}
      onCancel={() => setEditing(undefined)} onOk={() => deviceForm.submit()} confirmLoading={saving} width={640}>
      <Form form={deviceForm} layout="vertical" onFinish={({ overwrite, ...values }) =>
        perform(() => saveDevice(values, !!editing, !!overwrite))}>
        <Form.Item name="serial_number" label="稳定标识 / 序列号" rules={[{ required: true, whitespace: true }]}
          extra="仅相同标识会合并。控制器设备请使用现有 UID，保存后不可更改。">
          <Input disabled={!!editing} maxLength={121} />
        </Form.Item>
        <Row gutter={16}>{fields.map(([key, label]) => <Col span={12} key={key}>
          <Form.Item name={key} label={label} rules={[{ required: ['hostname', 'management_ip', 'device_type'].includes(key) }]}>
            {key === 'device_type' ? <Select options={types.map(value => ({ value }))} /> :
              <Input maxLength={key === 'hostname' ? 128 : 64} />}
          </Form.Item>
        </Col>)}</Row>
        <Form.Item name="is_manual_locked" valuePropName="checked">
          <Checkbox>默认保护管理地址、主机名、厂商和型号</Checkbox>
        </Form.Item>
        <Form.Item name="locked_fields" label="指定保护字段" extra="指定字段后只保护所选项。未保护字段采用控制器值。">
          <Select mode="multiple" allowClear options={fields.map(([value, label]) => ({ value, label }))} />
        </Form.Item>
        {!editing && <>{credentialField}
          <Form.Item name="overwrite" valuePropName="checked"><Checkbox>遇到相同标识时允许写入手工记录</Checkbox></Form.Item></>}
      </Form>
    </Modal>
    <Modal forceRender title={'扩展与凭据 · ' + (extension?.device_uid ?? '')} open={!!extension}
      onCancel={() => setExtension(undefined)} onOk={() => extForm.submit()} confirmLoading={saving}>
      <Form layout="vertical" form={extForm} onFinish={values => extension && perform(() =>
        upsertDeviceExt(extension.device_uid, { ...extension, ...values, ssh_credential_id: values.ssh_credential_id ?? null }))}>
        <Form.Item label="机房位置" name="site_location"><Input maxLength={128} /></Form.Item>
        <Form.Item label="责任团队" name="owner_team"><Input maxLength={64} /></Form.Item>
        <Form.Item label="SSH 管理地址覆盖" name="mgmt_ip_override"><Input placeholder="留空时使用设备管理地址" /></Form.Item>
        {credentialField}
        <Typography.Text type="secondary">清空凭据并保存即解绑。后续控制器同步可自动补绑。</Typography.Text>
      </Form>
    </Modal>
    {terminal && (
      <WebSSHTerminalDrawer deviceUid={terminal.deviceUid} hostname={terminal.hostname} open
        onClose={() => setTerminal(undefined)} />
    )}
  </Space>;
}
