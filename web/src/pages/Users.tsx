import { useState, useEffect, useCallback } from 'react';
import {
  Card,
  Table,
  Button,
  Tag,
  Space,
  Modal,
  Form,
  Input,
  Select,
  Popconfirm,
  message,
  Typography,
  Avatar,
  Tooltip,
} from 'antd';
import {
  UserOutlined,
  PlusOutlined,
  ReloadOutlined,
  KeyOutlined,
  DeleteOutlined,
  SafetyCertificateOutlined,
} from '@ant-design/icons';
import type { ColumnsType } from 'antd/es/table';
import {
  listUsers,
  createUser,
  resetUserPassword,
  updateUserRole,
  deleteUser,
  getCachedUser,
  type User,
} from '../api/auth';

const { Title, Text } = Typography;

export default function Users() {
  const [users, setUsers] = useState<User[]>([]);
  const [total, setTotal] = useState(0);
  const [loading, setLoading] = useState(false);
  const [page, setPage] = useState(1);
  const pageSize = 15;

  const currentUser = getCachedUser();

  // 新建用户 Modal 状态
  const [createModalOpen, setCreateModalOpen] = useState(false);
  const [createLoading, setCreateLoading] = useState(false);
  const [createForm] = Form.useForm();

  // 重置密码 Modal 状态
  const [resetModalOpen, setResetModalOpen] = useState(false);
  const [resetTargetUser, setResetTargetUser] = useState<User | null>(null);
  const [resetLoading, setResetLoading] = useState(false);
  const [resetForm] = Form.useForm();

  // 加载用户列表
  const loadUsers = useCallback(async (targetPage = page) => {
    setLoading(true);
    try {
      const res = await listUsers({
        limit: pageSize,
        offset: (targetPage - 1) * pageSize,
      });
      setUsers(res.items || []);
      setTotal(res.total || 0);
    } catch (err: unknown) {
      message.error(`加载用户列表失败：${err instanceof Error ? err.message : '权限不足或网络异常'}`);
    } finally {
      setLoading(false);
    }
  }, [page]);

  useEffect(() => {
    loadUsers(page);
  }, [loadUsers, page]);

  // 提交新建用户
  const handleCreateUser = async () => {
    try {
      const values = await createForm.validateFields();
      setCreateLoading(true);
      await createUser(values);
      message.success(`用户 [${values.username}] 创建成功`);
      setCreateModalOpen(false);
      createForm.resetFields();
      loadUsers(1);
    } catch (err: unknown) {
      if (err && typeof err === 'object' && 'errorFields' in err) return;
      message.error(`创建用户失败：${err instanceof Error ? err.message : '未知错误'}`);
    } finally {
      setCreateLoading(false);
    }
  };

  // 提交重置密码
  const handleResetPassword = async () => {
    if (!resetTargetUser) return;
    try {
      const values = await resetForm.validateFields();
      setResetLoading(true);
      await resetUserPassword(resetTargetUser.id, values.password);
      message.success(`用户 [${resetTargetUser.username}] 的密码已重置`);
      setResetModalOpen(false);
      resetForm.resetFields();
      setResetTargetUser(null);
    } catch (err: unknown) {
      if (err && typeof err === 'object' && 'errorFields' in err) return;
      message.error(`重置密码失败：${err instanceof Error ? err.message : '未知错误'}`);
    } finally {
      setResetLoading(false);
    }
  };

  // 修改角色
  const handleRoleChange = async (userId: number, newRole: 'admin' | 'operator' | 'viewer') => {
    try {
      await updateUserRole(userId, newRole);
      message.success('用户角色已更新');
      loadUsers();
    } catch (err: unknown) {
      message.error(`修改角色失败：${err instanceof Error ? err.message : '权限不足'}`);
    }
  };

  // 删除用户
  const handleDeleteUser = async (userId: number) => {
    try {
      await deleteUser(userId);
      message.success('用户已成功移除');
      loadUsers();
    } catch (err: unknown) {
      message.error(`删除用户失败：${err instanceof Error ? err.message : '不可删除自身'}`);
    }
  };

  const columns: ColumnsType<User> = [
    {
      title: '用户信息',
      key: 'user',
      render: (_, record) => (
        <Space size={10}>
          <Avatar
            icon={<UserOutlined />}
            src={record.avatar || undefined}
            style={{ backgroundColor: record.role === 'admin' ? '#faad14' : '#1677ff' }}
          />
          <div>
            <div style={{ fontWeight: 600, color: 'var(--text-primary)' }}>
              {record.name}
              {currentUser?.id === record.id && (
                <Tag color="blue" style={{ marginLeft: 6, fontSize: 11 }}>当前登录</Tag>
              )}
            </div>
            <div style={{ fontSize: 12, color: 'var(--text-secondary)' }}>@{record.username}</div>
          </div>
        </Space>
      ),
    },
    {
      title: '邮箱',
      dataIndex: 'email',
      key: 'email',
      render: (email) => email || <span style={{ color: 'var(--text-tertiary)' }}>未绑定</span>,
    },
    {
      title: '系统角色',
      dataIndex: 'role',
      key: 'role',
      render: (role, record) => (
        <Select
          value={role}
          size="small"
          style={{ width: 126 }}
          disabled={currentUser?.id === record.id}
          onChange={(newVal) => handleRoleChange(record.id, newVal)}
          options={[
            { label: '系统管理员', value: 'admin' },
            { label: '运维工程师', value: 'operator' },
            { label: '值班观察员', value: 'viewer' },
          ]}
        />
      ),
    },
    {
      title: '认证源',
      dataIndex: 'auth_source',
      key: 'auth_source',
      render: (source) => {
        if (source === 'oauth2') return <Tag color="geekblue">企业 SSO</Tag>;
        if (source === 'mock') return <Tag color="purple">开发模拟</Tag>;
        return <Tag color="green">本地账号</Tag>;
      },
    },
    {
      title: '创建时间',
      dataIndex: 'created_at',
      key: 'created_at',
      render: (t) => (t ? new Date(t).toLocaleString('zh-CN', { hour12: false }) : '-'),
    },
    {
      title: '操作',
      key: 'action',
      render: (_, record) => (
        <Space size={8}>
          <Tooltip title="重置登录密码">
            <Button
              type="text"
              size="small"
              icon={<KeyOutlined />}
              onClick={() => {
                setResetTargetUser(record);
                setResetModalOpen(true);
              }}
            >
              重置密码
            </Button>
          </Tooltip>

          <Popconfirm
            title="确认删除该用户？"
            description={`确定从平台移除用户 [${record.username}] 吗？此操作不可撤销。`}
            onConfirm={() => handleDeleteUser(record.id)}
            okText="确认删除"
            cancelText="取消"
            disabled={currentUser?.id === record.id}
          >
            <Button
              type="text"
              size="small"
              danger
              icon={<DeleteOutlined />}
              disabled={currentUser?.id === record.id}
            >
              删除
            </Button>
          </Popconfirm>
        </Space>
      ),
    },
  ];

  return (
    <div style={{ padding: '24px' }}>
      <Card
        title={
          <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
            <SafetyCertificateOutlined style={{ color: '#1677ff', fontSize: 20 }} />
            <div>
              <Title level={4} style={{ margin: 0 }}>用户与权限管理</Title>
              <Text type="secondary" style={{ fontSize: 13, fontWeight: 'normal' }}>
                管理平台成员账号、登录凭据与 RBAC 访问权限
              </Text>
            </div>
          </div>
        }
        extra={
          <Space>
            <Button icon={<ReloadOutlined />} onClick={() => loadUsers()}>
              刷新
            </Button>
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => setCreateModalOpen(true)}
            >
              新建用户
            </Button>
          </Space>
        }
        style={{
          background: 'var(--bg-elevated)',
          border: '1px solid var(--border-color)',
          borderRadius: 12,
        }}
      >
        <Table
          rowKey="id"
          loading={loading}
          columns={columns}
          dataSource={users}
          pagination={{
            current: page,
            pageSize,
            total,
            onChange: (p) => setPage(p),
            showTotal: (t) => `共 ${t} 位用户`,
          }}
        />
      </Card>

      {/* 新建用户 Modal */}
      <Modal
        title="新建团队用户"
        open={createModalOpen}
        onCancel={() => {
          createForm.resetFields();
          setCreateModalOpen(false);
        }}
        onOk={handleCreateUser}
        confirmLoading={createLoading}
        okText="立即创建"
        cancelText="取消"
        destroyOnClose
      >
        <Form
          form={createForm}
          layout="vertical"
          initialValues={{ role: 'operator' }}
          style={{ marginTop: 16 }}
        >
          <Form.Item
            name="username"
            label="登录账号 (Username)"
            rules={[
              { required: true, message: '请输入登录账号' },
              { pattern: /^[a-zA-Z0-9_-]{3,32}$/, message: '用户名需为 3-32 位字母、数字或下划线' },
            ]}
          >
            <Input placeholder="如：zhangsan, op_network" />
          </Form.Item>

          <Form.Item
            name="name"
            label="真实姓名 / 昵称"
            rules={[{ required: true, message: '请输入姓名或昵称' }]}
          >
            <Input placeholder="如：张三（骨干网运维）" />
          </Form.Item>

          <Form.Item
            name="email"
            label="电子邮箱"
            rules={[{ type: 'email', message: '请输入有效的邮箱地址' }]}
          >
            <Input placeholder="zhangsan@company.com" />
          </Form.Item>

          <Form.Item
            name="role"
            label="分配角色"
            rules={[{ required: true }]}
          >
            <Select
              options={[
                { label: '系统管理员 (Admin) - 拥有全量管理与配置权限', value: 'admin' },
                { label: '运维工程师 (Operator) - 允许拓扑同步、排障诊断与预案执行', value: 'operator' },
                { label: '值班观察员 (Viewer) - 仅只读浏览拓扑、事件与报告', value: 'viewer' },
              ]}
            />
          </Form.Item>

          <Form.Item
            name="password"
            label="初始登录密码"
            rules={[
              { required: true, message: '请设置初始密码' },
              { min: 6, message: '密码长度不能少于 6 位' },
            ]}
          >
            <Input.Password placeholder="不少于 6 位的初始密码" />
          </Form.Item>
        </Form>
      </Modal>

      {/* 重置用户密码 Modal */}
      <Modal
        title={`重置密码 - [${resetTargetUser?.username || ''}]`}
        open={resetModalOpen}
        onCancel={() => {
          resetForm.resetFields();
          setResetModalOpen(false);
          setResetTargetUser(null);
        }}
        onOk={handleResetPassword}
        confirmLoading={resetLoading}
        okText="确认重置"
        cancelText="取消"
        destroyOnClose
      >
        <Form form={resetForm} layout="vertical" style={{ marginTop: 16 }}>
          <Form.Item
            name="password"
            label="新密码"
            rules={[
              { required: true, message: '请输入新密码' },
              { min: 6, message: '密码长度不能少于 6 位' },
            ]}
          >
            <Input.Password placeholder="请输入为该用户设定的新密码（不少于 6 位）" />
          </Form.Item>
        </Form>
      </Modal>
    </div>
  );
}
