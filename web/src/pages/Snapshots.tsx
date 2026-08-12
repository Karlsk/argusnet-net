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
} from 'antd';
import {
  PlusOutlined,
  DeleteOutlined,
  UndoOutlined,
  DiffOutlined,
  ReloadOutlined,
} from '@ant-design/icons';
import type { ColumnsType } from 'antd/es/table';
import dayjs from 'dayjs';
import {
  listSnapshots,
  createSnapshot,
  deleteSnapshot,
  restoreSnapshot,
  diffSnapshots,
} from '../api/snapshot';
import type { SnapshotItem, SnapshotDiffData } from '../api/types';

export default function Snapshots() {
  const [snapshots, setSnapshots] = useState<SnapshotItem[]>([]);
  const [loading, setLoading] = useState(false);
  const [createOpen, setCreateOpen] = useState(false);
  const [createName, setCreateName] = useState('');
  const [creating, setCreating] = useState(false);
  const [diffOpen, setDiffOpen] = useState(false);
  const [diffA, setDiffA] = useState('');
  const [diffB, setDiffB] = useState('');
  const [diffResult, setDiffResult] = useState<SnapshotDiffData | null>(null);
  const [diffing, setDiffing] = useState(false);

  const loadData = async () => {
    setLoading(true);
    try {
      const data = await listSnapshots();
      setSnapshots(data);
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
      await createSnapshot(createName.trim());
      message.success(`快照 "${createName}" 创建成功`);
      setCreateOpen(false);
      setCreateName('');
      loadData();
    } catch (err: unknown) {
      message.error(`创建失败：${err instanceof Error ? err.message : '未知错误'}`);
    } finally {
      setCreating(false);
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
      message.success(`已恢复到快照 "${name}"`);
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

  const columns: ColumnsType<SnapshotItem> = [
    {
      title: '名称',
      dataIndex: 'name',
      key: 'name',
      render: (name: string) => (
        <Tag color="blue" style={{ fontSize: 13 }}>
          {name}
        </Tag>
      ),
    },
    {
      title: '创建时间',
      dataIndex: 'created_at',
      key: 'created_at',
      render: (t: string) => dayjs(t).format('YYYY-MM-DD HH:mm:ss'),
      sorter: (a, b) => dayjs(a.created_at).unix() - dayjs(b.created_at).unix(),
      defaultSortOrder: 'descend',
    },
    {
      title: '节点数',
      dataIndex: 'node_count',
      key: 'node_count',
      width: 100,
      align: 'center',
    },
    {
      title: '关系数',
      dataIndex: 'rel_count',
      key: 'rel_count',
      width: 100,
      align: 'center',
    },
    {
      title: '操作',
      key: 'actions',
      width: 200,
      render: (_, record) => (
        <Space>
          <Popconfirm
            title={`确认恢复到快照 "${record.name}"？`}
            description="当前图数据将被快照内容覆盖"
            onConfirm={() => handleRestore(record.name)}
            okText="恢复"
            cancelText="取消"
          >
            <Button size="small" icon={<UndoOutlined />}>
              恢复
            </Button>
          </Popconfirm>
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
      ),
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

  const snapshotOptions = snapshots.map((s) => ({
    label: s.name,
    value: s.name,
  }));

  return (
    <div className="page-content">
      <div className="page-header">
        <h1 className="page-title">快照管理</h1>
        <Space>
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

      <Table
        dataSource={snapshots}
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

      {/* 创建快照 Modal */}
      <Modal
        title="创建快照"
        open={createOpen}
        onOk={handleCreate}
        onCancel={() => {
          setCreateOpen(false);
          setCreateName('');
        }}
        confirmLoading={creating}
        okText="创建"
        cancelText="取消"
      >
        <Input
          placeholder="输入快照名称"
          value={createName}
          onChange={(e) => setCreateName(e.target.value)}
          onPressEnter={handleCreate}
          style={{ marginTop: 16 }}
        />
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
