import { useEffect, useState, useRef, useCallback } from 'react';
import {
  Card,
  Tabs,
  Table,
  Button,
  Space,
  Tag,
  Modal,
  Form,
  Input,
  InputNumber,
  Select,
  Popconfirm,
  Typography,
  Tooltip,
  Spin,
  Alert,
  Descriptions,
  message,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import {
  PlusOutlined,
  EditOutlined,
  DeleteOutlined,
  PlayCircleOutlined,
  ReloadOutlined,
  SearchOutlined,
  EyeOutlined,
  SafetyCertificateOutlined,
  HistoryOutlined,
  CodeOutlined,
} from '@ant-design/icons';
import * as AsciinemaPlayer from 'asciinema-player';
import 'asciinema-player/dist/bundle/asciinema-player.css';
import dayjs from 'dayjs';
import WebSSHTerminalDrawer from '../components/Bastion/WebSSHTerminalDrawer';
import {
  listCredentials,
  createCredential,
  updateCredential,
  deleteCredential,
  listBastionAudits,
  fetchAuditCast,
  type SSHCredential,
  type SSHCredentialPayload,
  type SSHExecAudit,
} from '../api/bastion';

const { Title, Text } = Typography;

const EXEC_STATUS_COLOR: Record<string, string> = {
  SUCCESS: 'success',
  CACHE_HIT: 'cyan',
  RUNNING: 'processing',
  BLOCKED_WHITELIST: 'orange',
  DEVICE_BUSY: 'gold',
  QUEUE_TIMEOUT: 'warning',
  TIMEOUT: 'error',
  ERROR: 'error',
};

export default function BastionAudit() {
  // ---------------- Tab 1: SSH 凭据管理 ----------------
  const [credentials, setCredentials] = useState<SSHCredential[]>([]);
  const [credLoading, setCredLoading] = useState(false);
  const [credModalOpen, setCredModalOpen] = useState(false);
  const [editingCred, setEditingCred] = useState<SSHCredential | null>(null);
  const [credSubmitting, setCredSubmitting] = useState(false);
  const [credForm] = Form.useForm<SSHCredentialPayload>();
  const watchedAuthType = Form.useWatch('auth_type', credForm) ?? 'PASSWORD';

  // ---------------- 快速打开 WebSSH 终端 ----------------
  const [quickModalOpen, setQuickModalOpen] = useState(false);
  const [quickForm] = Form.useForm<{ device_uid: string; preset_cli?: string }>();
  const [terminalTarget, setTerminalTarget] = useState<{
    deviceUid: string;
    hostname: string;
    presetCli?: string;
  } | null>(null);

  // ---------------- Tab 2: 命令审计与录像回放 ----------------
  const [audits, setAudits] = useState<SSHExecAudit[]>([]);
  const [auditTotal, setAuditTotal] = useState(0);
  const [auditLoading, setAuditLoading] = useState(false);
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(20);
  const [filterDeviceUid, setFilterDeviceUid] = useState('');
  const [filterTraceId, setFilterTraceId] = useState('');
  const [filterActorType, setFilterActorType] = useState<string>('');
  const [filterStatus, setFilterStatus] = useState<string>('');
  const [appliedFilters, setAppliedFilters] = useState({
    deviceUid: '',
    traceId: '',
    actorType: '',
    status: '',
  });
  const [auditRefreshSeq, setAuditRefreshSeq] = useState(0);
  const [detailAudit, setDetailAudit] = useState<SSHExecAudit | null>(null);

  // ---------------- .cast 录像回放弹窗 ----------------
  const [castModalAudit, setCastModalAudit] = useState<SSHExecAudit | null>(null);
  const [castLoading, setCastLoading] = useState(false);
  const [castError, setCastError] = useState<string | null>(null);
  const playerContainerRef = useRef<HTMLDivElement | null>(null);
  const playerInstanceRef = useRef<{ dispose?: () => void } | null>(null);
  const castBlobUrlRef = useRef<string | null>(null);

  const loadCredentials = useCallback(async () => {
    setCredLoading(true);
    try {
      const list = await listCredentials();
      setCredentials(list);
    } catch (err) {
      message.error(err instanceof Error ? err.message : '加载 SSH 凭据失败');
    } finally {
      setCredLoading(false);
    }
  }, []);

  const loadAudits = useCallback(async () => {
    setAuditLoading(true);
    try {
      const res = await listBastionAudits({
        device_uid: appliedFilters.deviceUid.trim() || undefined,
        trace_id: appliedFilters.traceId.trim() || undefined,
        actor_type: appliedFilters.actorType || undefined,
        exec_status: appliedFilters.status || undefined,
        limit: pageSize,
        offset: (page - 1) * pageSize,
      });
      setAudits(res.items);
      setAuditTotal(res.total);
    } catch (err) {
      message.error(err instanceof Error ? err.message : '加载审计日志失败');
    } finally {
      setAuditLoading(false);
    }
  }, [page, pageSize, appliedFilters]);

  useEffect(() => {
    loadCredentials();
  }, [loadCredentials]);

  useEffect(() => {
    loadAudits();
  }, [loadAudits, auditRefreshSeq]);

  const applyAuditSearch = () => {
    setPage(1);
    setAppliedFilters({
      deviceUid: filterDeviceUid,
      traceId: filterTraceId,
      actorType: filterActorType,
      status: filterStatus,
    });
    setAuditRefreshSeq((seq) => seq + 1);
  };

  const handleOpenQuickTerminal = async () => {
    try {
      const values = await quickForm.validateFields();
      const uid = values.device_uid.trim();
      setQuickModalOpen(false);
      setTerminalTarget({
        deviceUid: uid,
        hostname: uid,
        presetCli: values.preset_cli?.trim() || undefined,
      });
    } catch {
      // form validation handles feedback
    }
  };

  const cleanupCastPlayer = useCallback(() => {
    try {
      playerInstanceRef.current?.dispose?.();
    } catch {
      // ignore dispose errors
    }
    playerInstanceRef.current = null;
    if (playerContainerRef.current) {
      playerContainerRef.current.innerHTML = '';
    }
    if (castBlobUrlRef.current) {
      URL.revokeObjectURL(castBlobUrlRef.current);
      castBlobUrlRef.current = null;
    }
  }, []);

  useEffect(() => {
    if (!castModalAudit) {
      cleanupCastPlayer();
      setCastError(null);
      return;
    }

    let cancelled = false;
    const mountPlayer = async () => {
      setCastLoading(true);
      setCastError(null);
      cleanupCastPlayer();
      try {
        const castText = await fetchAuditCast(castModalAudit.id);
        if (cancelled) return;

        // 等待 Modal DOM 容器挂载
        await new Promise((resolve) => window.requestAnimationFrame(() => resolve(undefined)));
        if (cancelled || !playerContainerRef.current) return;

        const blob = new Blob([castText], { type: 'text/plain;charset=utf-8' });
        const blobUrl = URL.createObjectURL(blob);
        castBlobUrlRef.current = blobUrl;

        const player = AsciinemaPlayer.create(blobUrl, playerContainerRef.current, {
          fit: 'width',
          autoPlay: true,
          speed: 1,
          idleTimeLimit: 2,
          theme: 'asciinema',
        });
        playerInstanceRef.current = player;
      } catch (err) {
        if (cancelled) return;
        setCastError(err instanceof Error ? err.message : '加载操作录像失败');
      } finally {
        if (!cancelled) {
          setCastLoading(false);
        }
      }
    };

    mountPlayer();
    return () => {
      cancelled = true;
      cleanupCastPlayer();
    };
  }, [castModalAudit, cleanupCastPlayer]);

  const handleOpenCreateCred = () => {
    setEditingCred(null);
    credForm.resetFields();
    credForm.setFieldsValue({
      ssh_port: 22,
      auth_type: 'PASSWORD',
      privilege_level: 'READ_ONLY',
    });
    setCredModalOpen(true);
  };

  const handleOpenEditCred = (record: SSHCredential) => {
    setEditingCred(record);
    credForm.resetFields();
    credForm.setFieldsValue({
      cred_name: record.cred_name,
      ssh_port: record.ssh_port,
      username: record.username,
      auth_type: record.auth_type,
      privilege_level: record.privilege_level,
      secret: '',
    });
    setCredModalOpen(true);
  };

  const handleSubmitCred = async () => {
    try {
      const values = await credForm.validateFields();
      setCredSubmitting(true);
      if (editingCred) {
        await updateCredential(editingCred.id, {
          ...values,
          secret: values.secret?.trim() ? values.secret : undefined,
        });
        message.success('SSH 凭据已更新');
      } else {
        await createCredential(values);
        message.success('SSH 凭据已创建（AES-256-GCM 加密存储）');
      }
      setCredModalOpen(false);
      await loadCredentials();
    } catch (err) {
      if (err && typeof err === 'object' && 'errorFields' in err) return;
      message.error(err instanceof Error ? err.message : '保存凭据失败');
    } finally {
      setCredSubmitting(false);
    }
  };

  const handleDeleteCred = async (record: SSHCredential) => {
    try {
      await deleteCredential(record.id, false);
      message.success(`凭据 ${record.cred_name} 已删除`);
      await loadCredentials();
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      if (msg.includes('force=true') || msg.includes('referenced') || msg.includes('绑定')) {
        Modal.confirm({
          title: '凭据已被设备绑定',
          content: `凭据「${record.cred_name}」正被设备引用，强制删除将自动解绑对应设备。确定继续？`,
          okText: '强制删除',
          okButtonProps: { danger: true },
          cancelText: '取消',
          onOk: async () => {
            await deleteCredential(record.id, true);
            message.success(`已强制删除并解绑凭据 ${record.cred_name}`);
            await loadCredentials();
          },
        });
      } else {
        message.error(msg);
      }
    }
  };

  const credColumns: ColumnsType<SSHCredential> = [
    {
      title: '凭据名称',
      dataIndex: 'cred_name',
      key: 'cred_name',
      render: (val: string) => <Text strong>{val}</Text>,
    },
    {
      title: '用户名',
      dataIndex: 'username',
      key: 'username',
      render: (val: string) => <Text code>{val}</Text>,
    },
    {
      title: 'SSH 端口',
      dataIndex: 'ssh_port',
      key: 'ssh_port',
      width: 100,
    },
    {
      title: '认证方式',
      dataIndex: 'auth_type',
      key: 'auth_type',
      width: 120,
      render: (val: string) => (
        <Tag color={val === 'PRIVATE_KEY' ? 'purple' : 'blue'}>{val}</Tag>
      ),
    },
    {
      title: '权限级别',
      dataIndex: 'privilege_level',
      key: 'privilege_level',
      width: 120,
      render: (val: string) => (
        <Tag color={val === 'READ_ONLY' ? 'green' : 'volcano'}>{val}</Tag>
      ),
    },
    {
      title: '密钥状态',
      dataIndex: 'has_secret',
      key: 'has_secret',
      width: 120,
      render: (val: boolean) =>
        val ? <Tag color="success">已加密存储</Tag> : <Tag color="error">未配置</Tag>,
    },
    {
      title: '更新时间',
      dataIndex: 'updated_at',
      key: 'updated_at',
      width: 170,
      render: (val: string) => (val ? dayjs(val).format('YYYY-MM-DD HH:mm:ss') : '-'),
    },
    {
      title: '操作',
      key: 'actions',
      width: 140,
      render: (_, record) => (
        <Space size={4}>
          <Button
            type="link"
            size="small"
            icon={<EditOutlined />}
            onClick={() => handleOpenEditCred(record)}
          >
            编辑
          </Button>
          <Popconfirm
            title={`确认删除凭据「${record.cred_name}」？`}
            onConfirm={() => handleDeleteCred(record)}
            okText="删除"
            cancelText="取消"
          >
            <Button type="link" size="small" danger icon={<DeleteOutlined />}>
              删除
            </Button>
          </Popconfirm>
        </Space>
      ),
    },
  ];

  const auditColumns: ColumnsType<SSHExecAudit> = [
    {
      title: '时间',
      dataIndex: 'created_at',
      key: 'created_at',
      width: 165,
      render: (val: string) => (val ? dayjs(val).format('YYYY-MM-DD HH:mm:ss') : '-'),
    },
    {
      title: '主体',
      dataIndex: 'actor_type',
      key: 'actor_type',
      width: 135,
      render: (val: string, record) => (
        <Space direction="vertical" size={2}>
          <Tag color={val === 'HUMAN_WEBSSH' ? 'geekblue' : 'cyan'} style={{ margin: 0 }}>
            {val}
          </Tag>
          <Text type="secondary" style={{ fontSize: 11 }}>
            {record.actor_id || '-'}
          </Text>
        </Space>
      ),
    },
    {
      title: '目标设备',
      dataIndex: 'device_uid',
      key: 'device_uid',
      width: 180,
      render: (uid: string, record) => (
        <Space direction="vertical" size={0}>
          <Text strong>{record.hostname || uid}</Text>
          <Text type="secondary" style={{ fontSize: 11, fontFamily: 'monospace' }}>
            {uid} {record.mgmt_ip ? `(${record.mgmt_ip})` : ''}
          </Text>
        </Space>
      ),
    },
    {
      title: '命令摘要',
      dataIndex: 'command_text',
      key: 'command_text',
      ellipsis: true,
      render: (val: string) => (
        <Tooltip
          title={
            <pre style={{ margin: 0, maxWidth: 480, maxHeight: 320, whiteSpace: 'pre-wrap', overflow: 'auto' }}>
              {val || '(无命令)'}
            </pre>
          }
        >
          <Text code style={{ fontSize: 12 }}>
            {val ? val.split('\n')[0] : '-'}
          </Text>
        </Tooltip>
      ),
    },
    {
      title: '状态',
      dataIndex: 'exec_status',
      key: 'exec_status',
      width: 140,
      render: (val: string) => (
        <Tag color={EXEC_STATUS_COLOR[val] || 'default'}>{val}</Tag>
      ),
    },
    {
      title: '耗时',
      dataIndex: 'cost_ms',
      key: 'cost_ms',
      width: 90,
      render: (ms: number) => `${ms ?? 0} ms`,
    },
    {
      title: '操作',
      key: 'actions',
      width: 220,
      render: (_, record) => (
        <Space size={4}>
          <Button
            type="link"
            size="small"
            icon={<EyeOutlined />}
            onClick={() => setDetailAudit(record)}
          >
            详情
          </Button>
          {record.cast_file_path && (
            <Button
              type="link"
              size="small"
              icon={<PlayCircleOutlined />}
              onClick={() => setCastModalAudit(record)}
            >
              回放录像
            </Button>
          )}
          {record.device_uid && (
            <Button
              type="link"
              size="small"
              icon={<CodeOutlined />}
              onClick={() =>
                setTerminalTarget({
                  deviceUid: record.device_uid,
                  hostname: record.hostname || record.device_uid,
                })
              }
            >
              终端
            </Button>
          )}
        </Space>
      ),
    },
  ];

  return (
    <div style={{ padding: 20 }}>
      <div style={{ marginBottom: 16, display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
        <div>
          <Title level={4} style={{ margin: 0 }}>
            堡垒机凭据与 SSH 操作审计
          </Title>
          <Text type="secondary" style={{ fontSize: 13 }}>
            管理 AES-256-GCM 加密 SSH 凭据，检索 AI 只读命令与人类 WebSSH 全量操作录像（Asciinema v2）
          </Text>
        </div>
        <Button
          type="primary"
          icon={<CodeOutlined />}
          onClick={() => {
            quickForm.resetFields();
            setQuickModalOpen(true);
          }}
        >
          快速打开终端
        </Button>
      </div>

      <Card styles={{ body: { padding: '8px 20px 20px' } }}>
        <Tabs
          defaultActiveKey="audits"
          items={[
            {
              key: 'audits',
              label: (
                <span>
                  <HistoryOutlined /> 命令审计与录像回放
                </span>
              ),
              children: (
                <div>
                  <Space wrap style={{ marginBottom: 14 }}>
                    <Input
                      placeholder="设备 UID（如 NJ-PE-01）"
                      value={filterDeviceUid}
                      onChange={(e) => setFilterDeviceUid(e.target.value)}
                      onPressEnter={applyAuditSearch}
                      style={{ width: 190 }}
                      allowClear
                    />
                    <Input
                      placeholder="Trace ID"
                      value={filterTraceId}
                      onChange={(e) => setFilterTraceId(e.target.value)}
                      onPressEnter={applyAuditSearch}
                      style={{ width: 180 }}
                      allowClear
                    />
                    <Select
                      placeholder="执行主体"
                      value={filterActorType || undefined}
                      onChange={(v) => {
                        const next = v || '';
                        setFilterActorType(next);
                        setPage(1);
                        setAppliedFilters((prev) => ({ ...prev, actorType: next }));
                      }}
                      allowClear
                      style={{ width: 150 }}
                      options={[
                        { label: 'AI_AGENT', value: 'AI_AGENT' },
                        { label: 'HUMAN_WEBSSH', value: 'HUMAN_WEBSSH' },
                      ]}
                    />
                    <Select
                      placeholder="执行状态"
                      value={filterStatus || undefined}
                      onChange={(v) => {
                        const next = v || '';
                        setFilterStatus(next);
                        setPage(1);
                        setAppliedFilters((prev) => ({ ...prev, status: next }));
                      }}
                      allowClear
                      style={{ width: 170 }}
                      options={[
                        { label: 'SUCCESS', value: 'SUCCESS' },
                        { label: 'RUNNING', value: 'RUNNING' },
                        { label: 'CACHE_HIT', value: 'CACHE_HIT' },
                        { label: 'BLOCKED_WHITELIST', value: 'BLOCKED_WHITELIST' },
                        { label: 'DEVICE_BUSY', value: 'DEVICE_BUSY' },
                        { label: 'QUEUE_TIMEOUT', value: 'QUEUE_TIMEOUT' },
                        { label: 'TIMEOUT', value: 'TIMEOUT' },
                        { label: 'ERROR', value: 'ERROR' },
                      ]}
                    />
                    <Button type="primary" icon={<SearchOutlined />} onClick={applyAuditSearch}>
                      查询
                    </Button>
                    <Button
                      icon={<ReloadOutlined />}
                      onClick={() => {
                        setFilterDeviceUid('');
                        setFilterTraceId('');
                        setFilterActorType('');
                        setFilterStatus('');
                        setPage(1);
                        setAppliedFilters({
                          deviceUid: '',
                          traceId: '',
                          actorType: '',
                          status: '',
                        });
                        setAuditRefreshSeq((seq) => seq + 1);
                      }}
                    >
                      重置
                    </Button>
                  </Space>

                  <Table<SSHExecAudit>
                    rowKey="id"
                    loading={auditLoading}
                    columns={auditColumns}
                    dataSource={audits}
                    size="middle"
                    pagination={{
                      current: page,
                      pageSize,
                      total: auditTotal,
                      showSizeChanger: true,
                      showTotal: (t) => `共 ${t} 条审计记录`,
                      onChange: (nextPage, nextSize) => {
                        setPage(nextPage);
                        setPageSize(nextSize);
                      },
                    }}
                  />
                </div>
              ),
            },
            {
              key: 'credentials',
              label: (
                <span>
                  <SafetyCertificateOutlined /> SSH 凭据管理
                </span>
              ),
              children: (
                <div>
                  <div style={{ marginBottom: 14, display: 'flex', justifyContent: 'space-between' }}>
                    <Button icon={<ReloadOutlined />} onClick={loadCredentials} loading={credLoading}>
                      刷新
                    </Button>
                    <Button type="primary" icon={<PlusOutlined />} onClick={handleOpenCreateCred}>
                      新建 SSH 凭据
                    </Button>
                  </div>

                  <Table<SSHCredential>
                    rowKey="id"
                    loading={credLoading}
                    columns={credColumns}
                    dataSource={credentials}
                    size="middle"
                    pagination={false}
                  />
                </div>
              ),
            },
          ]}
        />
      </Card>

      {/* 新建/编辑 SSH 凭据弹窗 */}
      <Modal
        title={editingCred ? `编辑 SSH 凭据：${editingCred.cred_name}` : '新建 SSH 凭据'}
        open={credModalOpen}
        onCancel={() => setCredModalOpen(false)}
        onOk={handleSubmitCred}
        confirmLoading={credSubmitting}
        destroyOnClose
      >
        <Form form={credForm} layout="vertical">
          <Form.Item
            name="cred_name"
            label="凭据名称"
            rules={[{ required: true, message: '请输入唯一凭据名称' }]}
          >
            <Input placeholder="例如：huawei-backbone-ro" />
          </Form.Item>
          <Space style={{ width: '100%' }} size={12}>
            <Form.Item
              name="username"
              label="SSH 用户名"
              rules={[{ required: true, message: '请输入用户名' }]}
              style={{ flex: 1 }}
            >
              <Input placeholder="netops" />
            </Form.Item>
            <Form.Item
              name="ssh_port"
              label="SSH 端口"
              rules={[{ required: true, message: '请输入端口' }]}
            >
              <InputNumber min={1} max={65535} style={{ width: 120 }} />
            </Form.Item>
          </Space>
          <Space style={{ width: '100%' }} size={12}>
            <Form.Item
              name="auth_type"
              label="认证方式"
              rules={[{ required: true }]}
              style={{ width: 180 }}
            >
              <Select
                options={[
                  { label: 'PASSWORD（密码）', value: 'PASSWORD' },
                  { label: 'PRIVATE_KEY（私钥）', value: 'PRIVATE_KEY' },
                ]}
              />
            </Form.Item>
            <Form.Item
              name="privilege_level"
              label="权限级别"
              rules={[{ required: true }]}
              style={{ width: 220 }}
            >
              <Select
                options={[
                  { label: 'READ_ONLY（AI / 人工只读）', value: 'READ_ONLY' },
                  { label: 'READ_WRITE（仅人类 WebSSH）', value: 'READ_WRITE' },
                ]}
              />
            </Form.Item>
          </Space>
          <Form.Item
            name="secret"
            label={
              editingCred
                ? watchedAuthType === 'PRIVATE_KEY'
                  ? '新 PEM 私钥（留空保持不变）'
                  : '新 SSH 密码（留空保持不变）'
                : watchedAuthType === 'PRIVATE_KEY'
                  ? 'PEM 私钥内容'
                  : 'SSH 密码'
            }
            rules={editingCred ? [] : [{ required: true, message: '请输入密码或 PEM 私钥' }]}
          >
            {watchedAuthType === 'PRIVATE_KEY' ? (
              <Input.TextArea
                rows={4}
                placeholder={
                  editingCred
                    ? '留空则保留当前加密私钥'
                    : '粘贴 -----BEGIN ... PRIVATE KEY----- 内容（服务端 AES-256-GCM 密文存储）'
                }
              />
            ) : (
              <Input.Password
                autoComplete="new-password"
                placeholder={
                  editingCred
                    ? '留空则保留当前加密密码'
                    : '输入 SSH 登录密码（服务端 AES-256-GCM 密文存储）'
                }
              />
            )}
          </Form.Item>
        </Form>
      </Modal>

      {/* 审计详情弹窗 */}
      <Modal
        title={`审计记录详情 #${detailAudit?.id ?? ''}`}
        open={!!detailAudit}
        onCancel={() => setDetailAudit(null)}
        footer={null}
        width={760}
      >
        {detailAudit && (
          <Space direction="vertical" size={14} style={{ width: '100%' }}>
            <Descriptions size="small" bordered column={2}>
              <Descriptions.Item label="执行主体">
                {detailAudit.actor_type} / {detailAudit.actor_id}
              </Descriptions.Item>
              <Descriptions.Item label="执行状态">
                <Tag color={EXEC_STATUS_COLOR[detailAudit.exec_status] || 'default'}>
                  {detailAudit.exec_status}
                </Tag>
              </Descriptions.Item>
              <Descriptions.Item label="目标设备">
                {detailAudit.hostname || detailAudit.device_uid} ({detailAudit.mgmt_ip || '-'})
              </Descriptions.Item>
              <Descriptions.Item label="耗时">{detailAudit.cost_ms} ms</Descriptions.Item>
              <Descriptions.Item label="Trace ID" span={2}>
                <Text code>{detailAudit.trace_id || '-'}</Text>
              </Descriptions.Item>
              <Descriptions.Item label="录像路径" span={2}>
                <Text code>{detailAudit.cast_file_path || '-'}</Text>
              </Descriptions.Item>
            </Descriptions>

            <div>
              <Text strong>命令摘要</Text>
              <pre
                style={{
                  marginTop: 6,
                  padding: 10,
                  background: '#0d1117',
                  color: '#e6edf3',
                  borderRadius: 6,
                  maxHeight: 160,
                  overflow: 'auto',
                  fontSize: 12,
                }}
              >
                {detailAudit.command_text || '(空)'}
              </pre>
            </div>

            {detailAudit.raw_output && (
              <div>
                <Text strong>原始回显</Text>
                <pre
                  style={{
                    marginTop: 6,
                    padding: 10,
                    background: '#0d1117',
                    color: '#e6edf3',
                    borderRadius: 6,
                    maxHeight: 260,
                    overflow: 'auto',
                    fontSize: 12,
                  }}
                >
                  {detailAudit.raw_output}
                </pre>
              </div>
            )}
          </Space>
        )}
      </Modal>

      {/* Asciinema v2 .cast 录像回放弹窗 */}
      <Modal
        title={
          castModalAudit ? (
            <Space size={8}>
              <PlayCircleOutlined />
              <span>WebSSH 操作录像回放</span>
              <Tag color="geekblue">{castModalAudit.hostname || castModalAudit.device_uid}</Tag>
              <Text type="secondary" style={{ fontSize: 12 }}>
                操作人：{castModalAudit.actor_id}
              </Text>
            </Space>
          ) : (
            '操作录像回放'
          )
        }
        open={!!castModalAudit}
        onCancel={() => setCastModalAudit(null)}
        footer={null}
        width={960}
        destroyOnClose
      >
        {castError && <Alert type="error" showIcon message={castError} style={{ marginBottom: 12 }} />}
        <Spin spinning={castLoading} tip="正在加载 Asciinema v2 操作录像...">
          <div
            ref={playerContainerRef}
            style={{
              minHeight: 360,
              background: '#121314',
              borderRadius: 6,
              overflow: 'hidden',
            }}
          />
        </Spin>
      </Modal>

      {/* 快速打开 WebSSH 终端弹窗 */}
      <Modal
        title="快速打开 WebSSH 终端"
        open={quickModalOpen}
        onCancel={() => setQuickModalOpen(false)}
        onOk={handleOpenQuickTerminal}
        okText="连接终端"
        cancelText="取消"
        destroyOnClose
      >
        <Form form={quickForm} layout="vertical">
          <Form.Item
            name="device_uid"
            label="目标设备 UID"
            rules={[{ required: true, message: '请输入已绑定 SSH 凭据的设备 UID（如 HUAWEI-64）' }]}
          >
            <Input placeholder="例如：HUAWEI-64（自动剥离 device: 前缀）" />
          </Form.Item>
          <Form.Item name="preset_cli" label="预设诊断 CLI（可选，用于测试一键粘贴按钮）">
            <Input.TextArea rows={2} placeholder="例如：display version" />
          </Form.Item>
        </Form>
      </Modal>

      {/* 可复用 WebSSH 交互终端抽屉 */}
      {terminalTarget && (
        <WebSSHTerminalDrawer
          deviceUid={terminalTarget.deviceUid}
          hostname={terminalTarget.hostname}
          presetCli={terminalTarget.presetCli}
          open={!!terminalTarget}
          onClose={() => {
            setTerminalTarget(null);
            setAuditRefreshSeq((seq) => seq + 1);
          }}
        />
      )}
    </div>
  );
}
