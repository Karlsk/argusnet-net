import { useState } from 'react';
import { Alert, Button, Checkbox, Modal, Space, Table, Typography, Upload, message } from 'antd';
import { DownloadOutlined, InboxOutlined } from '@ant-design/icons';
import { downloadTemplate, uploadDevices, type BatchResult, type Preview } from '../api/cmdb';

interface Props {
  onClose: () => void;
  onImported: () => void;
}

export default function DeviceBatchImportModal({ onClose, onImported }: Props) {
  const [file, setFile] = useState<File>();
  const [overwrite, setOverwrite] = useState(false);
  const [preview, setPreview] = useState<Preview>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const ready = !!preview && !preview.row_errors.length && preview.items.length > 0;

  function invalidate() {
    setPreview(undefined);
    setError('');
  }

  async function submit() {
    if (!file || busy) return;
    setBusy(true);
    setError('');
    try {
      if (!ready) {
        setPreview(await uploadDevices<Preview>(file, true, overwrite));
        return;
      }
      const result = await uploadDevices<BatchResult>(file, false, overwrite);
      message.success(`已新增 ${result.inserted} 台，更新 ${result.updated} 台`);
      onImported();
    } catch (e) {
      setPreview(undefined);
      setError(e instanceof Error ? e.message : '导入失败，请检查文件');
    } finally {
      setBusy(false);
    }
  }

  return <Modal title="批量导入设备" width={720} open onCancel={onClose}
    closable={!busy} maskClosable={!busy} keyboard={!busy} cancelButtonProps={{ disabled: busy }}
    okText={ready ? '确认导入' : '预检文件'} onOk={submit} confirmLoading={busy}
    okButtonProps={{ disabled: !file || !!preview?.row_errors.length }}>
    <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
      <Typography.Text>上传 UTF-8 CSV 或 JSON 设备数组，每次最多 2000 条。请勿填入密码或私钥。</Typography.Text>
      <Button type="link" icon={<DownloadOutlined />} onClick={() =>
        downloadTemplate().catch(() => message.error('模板下载失败'))}>下载 CSV 模板</Button>
      <Upload.Dragger accept=".csv,.json" multiple={false} showUploadList={false} disabled={busy}
        beforeUpload={f => { setFile(f); invalidate(); return false; }}>
        <InboxOutlined style={{ fontSize: 32, color: '#1677ff' }} />
        <div>{file ? file.name : '点击选择文件，或拖放到这里'}</div>
        {file && <Typography.Text type="secondary">再次选择可替换文件</Typography.Text>}
      </Upload.Dragger>
      <Checkbox disabled={busy} checked={overwrite} onChange={e => { setOverwrite(e.target.checked); invalidate(); }}>
        已有标识允许覆盖手工记录，控制器原始数据保持不变
      </Checkbox>
      {error && <Alert showIcon type="error" title={error} />}
      {preview && !ready && <>
        <Alert showIcon type="error" title={`发现 ${preview.row_errors.length} 个问题，未写入任何设备`}
          description="请修正后重新选择文件，或调整覆盖选项并重新预检。" />
        <Table size="small" rowKey="key" pagination={{ pageSize: 5 }}
          dataSource={preview.row_errors.map((v, key) => ({ ...v, key }))} columns={[
            { title: '行号', dataIndex: 'row', width: 80 },
            { title: '字段', dataIndex: 'field' },
            { title: '问题', dataIndex: 'message', render: text => <Typography.Text type="danger">{text}</Typography.Text> },
          ]} />
      </>}
      {preview && ready && <>
        <Alert showIcon type="success" title={`${preview.items.length} 条记录通过预检，等待确认`} />
        <Table size="small" pagination={{ pageSize: 5 }} dataSource={preview.items} rowKey="serial_number"
          columns={[
            { title: '标识', dataIndex: 'serial_number' }, { title: '主机名', dataIndex: 'hostname' },
            { title: '管理地址', dataIndex: 'management_ip' }, { title: '类型', dataIndex: 'device_type' },
          ]} />
      </>}
    </Space>
  </Modal>;
}
