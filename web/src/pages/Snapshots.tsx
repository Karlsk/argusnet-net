import { useState, useEffect } from 'react';
import {
  Table,
  Button,
  Modal,
  Input,
  Popconfirm,
  Space,
  Tag,
  message,
  Select,
  Row,
  Col,
  Statistic,
  Alert,
} from 'antd';
import {
  PlusOutlined,
  DeleteOutlined,
  UndoOutlined,
  DiffOutlined,
  ReloadOutlined,
  EditOutlined,
  CheckCircleOutlined,
} from '@ant-design/icons';
import type { ColumnsType } from 'antd/es/table';
import dayjs from 'dayjs';
import {
  listSnapshots,
  createSnapshot,
  deleteSnapshot,
  restoreSnapshot,
  diffSnapshots,
  updateSnapshotDescription,
} from '../api/snapshot';
import type { SnapshotItem, SnapshotDiffData } from '../api/types';

export default function Snapshots() {
  const [snapshots, setSnapshots] = useState<SnapshotItem[]>([]);
  const [loading, setLoading] = useState(false);
  const [createOpen, setCreateOpen] = useState(false);
  const [createName, setCreateName] = useState('');
  const [createDescription, setCreateDescription] = useState('');
  const [creating, setCreating] = useState(false);
  const [searchText, setSearchText] = useState('');
  const [diffOpen, setDiffOpen] = useState(false);
  const [diffA, setDiffA] = useState('');
  const [diffB, setDiffB] = useState('');
  const [diffResult, setDiffResult] = useState<SnapshotDiffData | null>(null);
  const [diffing, setDiffing] = useState(false);

  // 编辑描述 Modal
  const [editOpen, setEditOpen] = useState(false);
  const [editName, setEditName] = useState('');
  const [editDescription, setEditDescription] = useState('');
  const [updating, setUpdating] = useState(false);

  const [activeSnapshot, setActiveSnapshot] = useState<string>('');

  const loadData = async () => {
    setLoading(true);
    try {
      const res = await listSnapshots();
      setSnapshots(res.snapshots || []);
      if (res.active_snapshot !== undefined) {
        setActiveSnapshot(res.active_snapshot);
      }
    } catch (err: unknown) {
      message.error(`加载失败：${err instanceof Error ? err.message : '未知错误'}`);
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    loadData();
  }, []);

  const handleCreate = async () => {
    if (!createName.trim()) {
      message.warning('请输入快照名称');
      return;
    }
    setCreating(true);
    try {
      await createSnapshot(createName.trim(), createDescription.trim());
      message.success(`快照 "${createName}" 创建成功`);
      setCreateOpen(false);
      setCreateName('');
      setCreateDescription('');
      loadData();
    } catch (err: unknown) {
      message.error(`创建失败：${err instanceof Error ? err.message : '未知错误'}`);
    } finally {
      setCreating(false);
    }
  };

  const handleOpenEdit = (record: SnapshotItem) => {
    setEditName(record.name);
    setEditDescription(record.description || '');
    setEditOpen(true);
  };

  const handleUpdateDescription = async () => {
    setUpdating(true);
    try {
      await updateSnapshotDescription(editName, editDescription.trim());
      message.success(`快照 "${editName}" 描述已更新`);
      setEditOpen(false);
      loadData();
    } catch (err: unknown) {
      message.error(`更新失败：${err instanceof Error ? err.message : '未知错误'}`);
    } finally {
      setUpdating(false);
    }
  };

  const handleDelete = async (name: string) => {
    try {
      await deleteSnapshot(name);
      message.success(`快照 "${name}" 已删除`);
      loadData();
    } catch (err: unknown) {
      message.error(`删除失败：${err instanceof Error ? err.message : '未知错误'}`);
    }
  };

  const handleRestore = async (name: string) => {
    try {
      await restoreSnapshot(name);
      message.success(`已成功恢复到快照 "${name}"`);
      setActiveSnapshot(name);
      loadData();
    } catch (err: unknown) {
      message.error(`恢复失败：${err instanceof Error ? err.message : '未知错误'}`);
    }
  };

  const handleDiff = async () => {
    if (!diffA || !diffB) {
      message.warning('请选择两个快照进行对比');
      return;
    }
    setDiffing(true);
    try {
      const result = await diffSnapshots(diffA, diffB);
      setDiffResult(result);
    } catch (err: unknown) {
      message.error(`对比失败：${err instanceof Error ? err.message : '未知错误'}`);
    } finally {
      setDiffing(false);
    }
  };

  // 搜索过滤
  const filteredSnapshots = snapshots.filter((s) => {
    if (!searchText.trim()) return true;
    const q = searchText.toLowerCase();
    return (
      s.name.toLowerCase().includes(q) ||
      (s.description && s.description.toLowerCase().includes(q))
    );
  });

  const columns: ColumnsType<SnapshotItem> = [
    {
      title: '名称',
      dataIndex: 'name',
      key: 'name',
      width: 280,
      render: (name: string, record: SnapshotItem) => {
        const isActive = record.is_active || record.name === activeSnapshot;
        return (
          <Space size={6} align="center">
            <Tag color="blue" style={{ fontSize: 13 }}>
              {name}
            </Tag>
            {isActive && (
              <Tag color="success" icon={<CheckCircleOutlined />} style={{ fontSize: 12 }}>
                当前应用中
              </Tag>
            )}
          </Space>
        );
      },
    },
    {
      title: '描述',
      dataIndex: 'description',
      key: 'description',
      width: 260,
      ellipsis: {
        showTitle: true,
      },
      render: (desc: string) =>
        desc ? desc : <span style={{ color: 'var(--text-tertiary)', fontSize: 12 }}>—</span>,
    },
    {
      title: '创建时间',
      dataIndex: 'created_at',
      key: 'created_at',
      width: 170,
      render: (t: string) => dayjs(t).format('YYYY-MM-DD HH:mm:ss'),
      sorter: (a, b) => dayjs(a.created_at).unix() - dayjs(b.created_at).unix(),
      defaultSortOrder: 'descend',
    },
    {
      title: '节点数',
      dataIndex: 'node_count',
      key: 'node_count',
      width: 90,
      align: 'center',
    },
    {
      title: '关系数',
      dataIndex: 'rel_count',
      key: 'rel_count',
      width: 90,
      align: 'center',
    },
    {
      title: '操作',
      key: 'actions',
      width: 220,
      render: (_, record) => {
        const isActive = record.is_active || record.name === activeSnapshot;
        return (
          <Space>
            <Button size="small" icon={<EditOutlined />} onClick={() => handleOpenEdit(record)}>
              编辑
            </Button>
            {isActive ? (
              <Button size="small" icon={<CheckCircleOutlined />} disabled style={{ color: '#10b981' }}>
                应用中
              </Button>
            ) : (
              <Popconfirm
                title={`确认恢复到快照 "${record.name}"？`}
                description="当前图数据库（default DB）将被快照内容覆盖"
                onConfirm={() => handleRestore(record.name)}
                okText="恢复"
                cancelText="取消"
              >
                <Button size="small" icon={<UndoOutlined />}>
                  恢复
                </Button>
              </Popconfirm>
            )}
            <Popconfirm
              title={`确认删除快照 "${record.name}"？`}
              onConfirm={() => handleDelete(record.name)}
              okText="删除"
              cancelText="取消"
            >
              <Button size="small" danger icon={<DeleteOutlined />}>
                删除
              </Button>
            </Popconfirm>
          </Space>
        );
      },
    },
  ];

  // 对比选项：固定第一项「当前（实时）」= default DB，其后是历史快照
  const diffOptions = [
    {
      label: '当前（实时）',
      value: 'default',
    },
    ...snapshots.map((s) => ({
      label: s.name,
      value: s.name,
    })),
  ];

  return (
    <div className="page-content">
      <div className="page-header">
        <h1 className="page-title">快照管理</h1>
        <Space>
          <Input.Search
            placeholder="搜索快照名称/描述"
            allowClear
            value={searchText}
            onChange={(e) => setSearchText(e.target.value)}
            style={{ width: 220 }}
          />
          <Button
            icon={<DiffOutlined />}
            onClick={() => {
              setDiffResult(null);
              setDiffOpen(true);
            }}
          >
            快照对比
          </Button>
          <Button
            type="primary"
            icon={<PlusOutlined />}
            onClick={() => setCreateOpen(true)}
          >
            创建快照
          </Button>
          <Button icon={<ReloadOutlined />} onClick={loadData} />
        </Space>
      </div>

      {activeSnapshot && (
        <Alert
          message={
            <span>
              当前图数据库（default）正运行在快照 <strong>{activeSnapshot}</strong> 的恢复基线上。
            </span>
          }
          type="info"
          showIcon
          icon={<CheckCircleOutlined style={{ color: '#10b981' }} />}
          style={{ marginBottom: 16 }}
        />
      )}

      <Table
        dataSource={filteredSnapshots}
        columns={columns}
        rowKey="name"
        loading={loading}
        pagination={{
          pageSize: 10,
          showSizeChanger: true,
          pageSizeOptions: ['5', '10', '20', '50'],
          showTotal: (total) => `共 ${total} 个快照`,
        }}
        size="middle"
        style={{ background: 'transparent' }}
      />

      {/* 编辑快照描述 Modal */}
      <Modal
        title={`修改快照描述 - ${editName}`}
        open={editOpen}
        onOk={handleUpdateDescription}
        onCancel={() => {
          setEditOpen(false);
          setEditName('');
          setEditDescription('');
        }}
        confirmLoading={updating}
        okText="保存"
        cancelText="取消"
      >
        <div style={{ marginTop: 16 }}>
          <div style={{ marginBottom: 6, fontSize: 13, color: 'var(--text-secondary)' }}>
            快照描述 / 备注
          </div>
          <Input.TextArea
            placeholder="请输入快照描述或备注信息"
            value={editDescription}
            onChange={(e) => setEditDescription(e.target.value)}
            rows={4}
          />
        </div>
      </Modal>

      {/* 创建快照 Modal */}
      <Modal
        title="创建快照"
        open={createOpen}
        onOk={handleCreate}
        onCancel={() => {
          setCreateOpen(false);
          setCreateName('');
          setCreateDescription('');
        }}
        confirmLoading={creating}
        okText="创建"
        cancelText="取消"
      >
        <Space direction="vertical" style={{ width: '100%', marginTop: 16 }} size="middle">
          <div>
            <div style={{ marginBottom: 6, fontSize: 13, color: 'var(--text-secondary)' }}>
              快照名称 <span style={{ color: '#ef4444' }}>*</span>
            </div>
            <Input
              placeholder="例如: pre-cutover-20260812"
              value={createName}
              onChange={(e) => setCreateName(e.target.value)}
              onPressEnter={handleCreate}
            />
          </div>
          <div>
            <div style={{ marginBottom: 6, fontSize: 13, color: 'var(--text-secondary)' }}>
              快照描述 / 备注
            </div>
            <Input.TextArea
              placeholder="例如：割接前核心拓扑全量备份"
              value={createDescription}
              onChange={(e) => setCreateDescription(e.target.value)}
              rows={3}
            />
          </div>
        </Space>
      </Modal>

      {/* 快照对比 Modal */}
      <Modal
        title="快照对比"
        open={diffOpen}
        onCancel={() => {
          setDiffOpen(false);
          setDiffResult(null);
        }}
        footer={null}
        width={680}
      >
        <Space
          direction="vertical"
          size="middle"
          style={{ width: '100%', marginTop: 16 }}
        >
          <Space align="center" wrap>
            <Select
              placeholder="基准（A）"
              options={diffOptions}
              value={diffA || undefined}
              onChange={setDiffA}
              style={{ width: 220 }}
              optionRender={(opt) =>
                opt.value === 'default' ? (
                  <span>
                    <Tag color="blue" style={{ marginRight: 6 }}>实时</Tag>
                    {opt.label}
                  </span>
                ) : (
                  <span>{opt.label as string}</span>
                )
              }
            />
            <span style={{ color: 'var(--text-secondary)', fontWeight: 600 }}>vs</span>
            <Select
              placeholder="对比（B）"
              options={diffOptions}
              value={diffB || undefined}
              onChange={setDiffB}
              style={{ width: 220 }}
              optionRender={(opt) =>
                opt.value === 'default' ? (
                  <span>
                    <Tag color="blue" style={{ marginRight: 6 }}>实时</Tag>
                    {opt.label}
                  </span>
                ) : (
                  <span>{opt.label as string}</span>
                )
              }
            />
            <Button
              type="primary"
              onClick={handleDiff}
              loading={diffing}
              disabled={!diffA || !diffB || diffA === diffB}
            >
              对比
            </Button>
          </Space>
          {diffA === diffB && diffA && (
            <span style={{ color: 'var(--text-secondary)', fontSize: 12 }}>请选择不同的两个版本进行对比</span>
          )}

          {diffResult && (
            <Row gutter={[16, 16]}>
              <Col span={8}>
                <Statistic
                  title="新增节点"
                  value={diffResult.added_nodes}
                  valueStyle={{ color: '#10b981' }}
                />
              </Col>
              <Col span={8}>
                <Statistic
                  title="删除节点"
                  value={diffResult.removed_nodes}
                  valueStyle={{ color: '#ef4444' }}
                />
              </Col>
              <Col span={8}>
                <Statistic
                  title="变更节点"
                  value={diffResult.changed_nodes}
                  valueStyle={{ color: '#f59e0b' }}
                />
              </Col>
              <Col span={8}>
                <Statistic
                  title="新增关系"
                  value={diffResult.added_rels}
                  valueStyle={{ color: '#10b981' }}
                />
              </Col>
              <Col span={8}>
                <Statistic
                  title="删除关系"
                  value={diffResult.removed_rels}
                  valueStyle={{ color: '#ef4444' }}
                />
              </Col>
              <Col span={8}>
                <Statistic
                  title="变更关系"
                  value={diffResult.changed_rels}
                  valueStyle={{ color: '#f59e0b' }}
                />
              </Col>
            </Row>
          )}
        </Space>
      </Modal>
    </div>
  );
}
