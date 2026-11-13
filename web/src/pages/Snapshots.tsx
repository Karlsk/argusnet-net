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
  Tabs,
  Collapse,
  Badge,
  Empty,
  Card,
} from 'antd';
import {
  PlusOutlined,
  DeleteOutlined,
  UndoOutlined,
  DiffOutlined,
  ReloadOutlined,
  EditOutlined,
  CheckCircleOutlined,
  SearchOutlined,
  SwapRightOutlined,
  HistoryOutlined,
  ExportOutlined,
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
import {
  fetchSnapshotConfigDiff,
  type SnapshotDeviceConfigDiffResponse,
} from '../api/deviceConfig';
import { downloadBatfishExport } from '../api/batfish';
import type {
  SnapshotItem,
  SnapshotDiffData,
  NodeChange,
  RelChange,
} from '../api/types';
import { DeviceConfigDiffModal } from '../components/DeviceConfig/DeviceConfigDiffModal';

function formatDiffValue(val: unknown): string {
  if (val === undefined || val === null) return '-';
  if (typeof val === 'object') {
    try {
      return JSON.stringify(val);
    } catch {
      return String(val);
    }
  }
  return String(val);
}

interface PropertyDiffRow {
  key: string;
  field: string;
  oldValue?: unknown;
  newValue?: unknown;
  type: 'modified' | 'added' | 'removed';
}

function getNodePropertyDiffRows(node: NodeChange): PropertyDiffRow[] {
  const rows: PropertyDiffRow[] = [];
  if (node.modified_fields) {
    for (const [field, change] of Object.entries(node.modified_fields)) {
      rows.push({
        key: `mod-${field}`,
        field,
        oldValue: change.old_value,
        newValue: change.new_value,
        type: 'modified',
      });
    }
  }
  if (node.added_fields) {
    for (const [field, val] of Object.entries(node.added_fields)) {
      rows.push({
        key: `add-${field}`,
        field,
        oldValue: undefined,
        newValue: val,
        type: 'added',
      });
    }
  }
  if (node.removed_fields) {
    for (const [field, val] of Object.entries(node.removed_fields)) {
      rows.push({
        key: `rem-${field}`,
        field,
        oldValue: val,
        newValue: undefined,
        type: 'removed',
      });
    }
  }
  return rows;
}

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
  const [configDiffResult, setConfigDiffResult] = useState<SnapshotDeviceConfigDiffResponse | null>(null);
  const [diffing, setDiffing] = useState(false);
  const [diffKeyword, setDiffKeyword] = useState('');

  // 编辑描述 Modal
  const [editOpen, setEditOpen] = useState(false);
  const [editName, setEditName] = useState('');
  const [editDescription, setEditDescription] = useState('');
  const [updating, setUpdating] = useState(false);
  const [activeSnapshot, setActiveSnapshot] = useState<string>('');

  // 导出 Batfish 仿真包
  const [exportingSnap, setExportingSnap] = useState<string>('');

  // 设备配置差异比对 Modal
  const [configDiffOpen, setConfigDiffOpen] = useState(false);
  const [configDiffDeviceURI, setConfigDiffDeviceURI] = useState('');
  const [configDiffDeviceName, setConfigDiffDeviceName] = useState('');
  const [configDiffSnapA, setConfigDiffSnapA] = useState('');
  const [configDiffSnapB, setConfigDiffSnapB] = useState('');
  const [configDiffHashA, setConfigDiffHashA] = useState('');
  const [configDiffHashB, setConfigDiffHashB] = useState('');

  const handleOpenConfigDiff = (
    deviceURI: string,
    snapA: string,
    snapB: string,
    devName?: string,
    hashA?: string,
    hashB?: string
  ) => {
    setConfigDiffDeviceURI(deviceURI);
    setConfigDiffDeviceName(devName || deviceURI);
    setConfigDiffSnapA(snapA);
    setConfigDiffSnapB(snapB);
    setConfigDiffHashA(hashA || '');
    setConfigDiffHashB(hashB || '');
    setConfigDiffOpen(true);
  };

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
      const [graphResult, configResult] = await Promise.all([
        diffSnapshots(diffA, diffB),
        fetchSnapshotConfigDiff(diffA, diffB).catch((err) => {
          console.warn('获取快照设备配置比对失败:', err);
          return null;
        }),
      ]);
      setDiffResult(graphResult);
      setConfigDiffResult(configResult);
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

  const latestSnapshotName = snapshots.length > 0 ? snapshots[0].name : '';

  const columns: ColumnsType<SnapshotItem> = [
    {
      title: '名称',
      dataIndex: 'name',
      key: 'name',
      width: 280,
      render: (name: string, record: SnapshotItem) => {
        const isActive = record.is_active || record.name === activeSnapshot;
        const isLatest = !activeSnapshot && record.name === latestSnapshotName;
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
            {isLatest && (
              <Tag color="cyan" style={{ fontSize: 12 }}>
                最新同步基线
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
      width: 300,
      render: (_, record) => {
        const isActive = record.is_active || record.name === activeSnapshot;
        const isExporting = exportingSnap === record.name;
        return (
          <Space wrap>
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
            <Button
              size="small"
              icon={<ExportOutlined />}
              loading={isExporting}
              title="导出 Batfish 仿真包（ZIP）"
              onClick={async () => {
                setExportingSnap(record.name);
                try {
                  await downloadBatfishExport(record.name);
                  message.success(`快照 "${record.name}" 仿真包已导出`);
                } catch (err: unknown) {
                  message.error(`导出失败：${err instanceof Error ? err.message : '未知错误'}`);
                } finally {
                  setExportingSnap('');
                }
              }}
            >
              导出仿真
            </Button>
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

      {activeSnapshot ? (
        <Alert
          message={
            <span>
              当前图数据库（default）正运行在快照 <strong>{activeSnapshot}</strong> 的恢复基线上。
            </span>
          }
          type="warning"
          showIcon
          icon={<HistoryOutlined style={{ color: '#fa8c16' }} />}
          style={{ marginBottom: 16 }}
        />
      ) : (
        <Alert
          message={
            <span>
              当前图数据库（default）运行在 <strong>🟢 实时运行态 (Live Mode)</strong>
              {latestSnapshotName && (
                <span style={{ marginLeft: 8, color: 'var(--text-secondary)' }}>
                  （最新全量同步生成的快照基线为 <strong>{latestSnapshotName}</strong>）
                </span>
              )}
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
        title={
          <Space>
            <DiffOutlined style={{ color: '#1677ff' }} />
            <span>拓扑快照多维对比 (Snapshot Diff)</span>
          </Space>
        }
        open={diffOpen}
        onCancel={() => {
          setDiffOpen(false);
          setDiffResult(null);
          setDiffKeyword('');
        }}
        footer={null}
        width={940}
        style={{ top: 20 }}
      >
        <Space
          direction="vertical"
          size="middle"
          style={{ width: '100%', marginTop: 12 }}
        >
          {/* 版本选择器 */}
          <div
            style={{
              padding: '12px 16px',
              background: 'rgba(255, 255, 255, 0.02)',
              border: '1px solid var(--border-color)',
              borderRadius: 8,
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'space-between',
              flexWrap: 'wrap',
              gap: 12,
            }}
          >
            <Space align="center" wrap>
              <span style={{ fontSize: 13, color: 'var(--text-secondary)' }}>基准快照 (A):</span>
              <Select
                placeholder="基准（A）"
                options={diffOptions}
                value={diffA || undefined}
                onChange={(val) => {
                  setDiffA(val);
                  setDiffResult(null);
                }}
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
              <span style={{ color: 'var(--text-secondary)', fontWeight: 600, margin: '0 4px' }}>
                <SwapRightOutlined style={{ fontSize: 16 }} />
              </span>
              <span style={{ fontSize: 13, color: 'var(--text-secondary)' }}>对比快照 (B):</span>
              <Select
                placeholder="对比（B）"
                options={diffOptions}
                value={diffB || undefined}
                onChange={(val) => {
                  setDiffB(val);
                  setDiffResult(null);
                }}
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
                icon={<DiffOutlined />}
                onClick={handleDiff}
                loading={diffing}
                disabled={!diffA || !diffB || diffA === diffB}
              >
                开始对比
              </Button>
            </Space>

            {diffA === diffB && diffA && (
              <span style={{ color: '#ff4d4f', fontSize: 12 }}>请选择不同的两个版本进行对比</span>
            )}
          </div>

          {/* 对比结果展示 */}
          {diffResult && (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
              {/* 统计指标卡片 */}
              <Row gutter={[8, 8]}>
                <Col flex="1">
                  <Card
                    size="small"
                    bordered={false}
                    style={{
                      background: 'rgba(255, 255, 255, 0.02)',
                      border: '1px solid var(--border-color)',
                      borderRadius: 6,
                    }}
                  >
                    <Statistic
                      title={<span style={{ fontSize: 12 }}>🔄 变更节点</span>}
                      value={diffResult.changed_nodes}
                      valueStyle={{ color: '#f59e0b', fontSize: 18, fontWeight: 'bold' }}
                    />
                  </Card>
                </Col>
                <Col flex="1">
                  <Card
                    size="small"
                    bordered={false}
                    style={{
                      background: 'rgba(255, 255, 255, 0.02)',
                      border: '1px solid var(--border-color)',
                      borderRadius: 6,
                    }}
                  >
                    <Statistic
                      title={<span style={{ fontSize: 12 }}>➕ 新增节点</span>}
                      value={diffResult.added_nodes}
                      valueStyle={{ color: '#10b981', fontSize: 18, fontWeight: 'bold' }}
                    />
                  </Card>
                </Col>
                <Col flex="1">
                  <Card
                    size="small"
                    bordered={false}
                    style={{
                      background: 'rgba(255, 255, 255, 0.02)',
                      border: '1px solid var(--border-color)',
                      borderRadius: 6,
                    }}
                  >
                    <Statistic
                      title={<span style={{ fontSize: 12 }}>➖ 删除节点</span>}
                      value={diffResult.removed_nodes}
                      valueStyle={{ color: '#ef4444', fontSize: 18, fontWeight: 'bold' }}
                    />
                  </Card>
                </Col>
                <Col flex="1">
                  <Card
                    size="small"
                    bordered={false}
                    style={{
                      background: 'rgba(255, 255, 255, 0.02)',
                      border: '1px solid var(--border-color)',
                      borderRadius: 6,
                    }}
                  >
                    <Statistic
                      title={<span style={{ fontSize: 12 }}>🔄 变更关系</span>}
                      value={diffResult.changed_rels}
                      valueStyle={{ color: '#f59e0b', fontSize: 18, fontWeight: 'bold' }}
                    />
                  </Card>
                </Col>
                <Col flex="1">
                  <Card
                    size="small"
                    bordered={false}
                    style={{
                      background: 'rgba(255, 255, 255, 0.02)',
                      border: '1px solid var(--border-color)',
                      borderRadius: 6,
                    }}
                  >
                    <Statistic
                      title={<span style={{ fontSize: 12 }}>➕ 新增关系</span>}
                      value={diffResult.added_rels}
                      valueStyle={{ color: '#10b981', fontSize: 18, fontWeight: 'bold' }}
                    />
                  </Card>
                </Col>
                <Col flex="1">
                  <Card
                    size="small"
                    bordered={false}
                    style={{
                      background: 'rgba(255, 255, 255, 0.02)',
                      border: '1px solid var(--border-color)',
                      borderRadius: 6,
                    }}
                  >
                    <Statistic
                      title={<span style={{ fontSize: 12 }}>➖ 删除关系</span>}
                      value={diffResult.removed_rels}
                      valueStyle={{ color: '#ef4444', fontSize: 18, fontWeight: 'bold' }}
                    />
                  </Card>
                </Col>
                <Col flex="1">
                  <Card
                    size="small"
                    bordered={false}
                    style={{
                      background: 'rgba(255, 255, 255, 0.02)',
                      border: '1px solid var(--border-color)',
                      borderRadius: 6,
                    }}
                  >
                    <Statistic
                      title={<span style={{ fontSize: 12 }}>📜 配置变动</span>}
                      value={configDiffResult ? configDiffResult.changed_count : '-'}
                      valueStyle={{
                        color:
                          (configDiffResult?.changed_count || 0) > 0
                            ? '#10b981'
                            : 'var(--text-secondary)',
                        fontSize: 18,
                        fontWeight: 'bold',
                      }}
                    />
                  </Card>
                </Col>
              </Row>

              {/* 搜索过滤框 */}
              <Input
                placeholder="搜索对比明细（输入 URI、Label 类型或字段名过滤）..."
                prefix={<SearchOutlined style={{ color: 'var(--text-secondary)' }} />}
                value={diffKeyword}
                onChange={(e) => setDiffKeyword(e.target.value)}
                allowClear
                size="small"
                style={{ width: 360 }}
              />

              {/* 明细分类 Tabs */}
              <Tabs
                defaultActiveKey="changed_nodes"
                items={[
                  {
                    key: 'changed_nodes',
                    label: (
                      <span>
                        🔄 属性变更节点{' '}
                        <Badge
                          count={diffResult.changed_nodes}
                          style={{
                            backgroundColor: diffResult.changed_nodes > 0 ? '#f59e0b' : '#d9d9d9',
                            marginLeft: 4,
                          }}
                        />
                      </span>
                    ),
                    children: (
                      <div style={{ maxHeight: '52vh', overflowY: 'auto', paddingRight: 4 }}>
                        {(() => {
                          const kw = diffKeyword.trim().toLowerCase();
                          const list = (diffResult.changed_nodes_detail || []).filter((n) => {
                            if (!kw) return true;
                            const matchURI = n.uri?.toLowerCase().includes(kw);
                            const matchLabel = n.label?.toLowerCase().includes(kw);
                            const matchMod = n.modified_fields && Object.keys(n.modified_fields).some((k) => k.toLowerCase().includes(kw));
                            const matchAdd = n.added_fields && Object.keys(n.added_fields).some((k) => k.toLowerCase().includes(kw));
                            const matchRem = n.removed_fields && Object.keys(n.removed_fields).some((k) => k.toLowerCase().includes(kw));
                            return matchURI || matchLabel || matchMod || matchAdd || matchRem;
                          });

                          if (list.length === 0) {
                            return <Empty description="暂无变更节点数据" style={{ margin: '32px 0' }} />;
                          }

                          return (
                            <Collapse
                              defaultActiveKey={list.slice(0, 5).map((_, idx) => String(idx))}
                              items={list.map((node, idx) => {
                                const rows = getNodePropertyDiffRows(node);
                                const modCount = node.modified_fields ? Object.keys(node.modified_fields).length : 0;
                                const addCount = node.added_fields ? Object.keys(node.added_fields).length : 0;
                                const remCount = node.removed_fields ? Object.keys(node.removed_fields).length : 0;

                                return {
                                  key: String(idx),
                                  label: (
                                    <div
                                      style={{
                                        display: 'flex',
                                        alignItems: 'center',
                                        justifyContent: 'space-between',
                                        width: '100%',
                                        paddingRight: 8,
                                      }}
                                    >
                                      <Space size="small">
                                        <Tag color="cyan" style={{ fontWeight: 600 }}>
                                          {node.label || 'Node'}
                                        </Tag>
                                        <span
                                          style={{
                                            fontFamily: 'monospace',
                                            fontWeight: 600,
                                            color: 'var(--text-primary)',
                                            fontSize: 13,
                                          }}
                                        >
                                          {node.uri}
                                        </span>
                                      </Space>
                                      <Space size={6}>
                                        {(node.label === 'Device' || node.uri?.startsWith('device:')) && (
                                          <Button
                                            size="small"
                                            type="link"
                                            icon={<DiffOutlined />}
                                            onClick={(e) => {
                                              e.stopPropagation();
                                              handleOpenConfigDiff(node.uri, diffA, diffB);
                                            }}
                                            style={{ color: '#10b981', fontWeight: 600, padding: '0 4px', height: 'auto', fontSize: 12 }}
                                          >
                                            配置差异
                                          </Button>
                                        )}
                                        {modCount > 0 && <Tag color="gold">{modCount} 项修改</Tag>}
                                        {addCount > 0 && <Tag color="green">+{addCount} 项新增</Tag>}
                                        {remCount > 0 && <Tag color="red">-{remCount} 项删除</Tag>}
                                      </Space>
                                    </div>
                                  ),
                                  children: (
                                    <Table
                                      dataSource={rows}
                                      pagination={false}
                                      size="small"
                                      bordered
                                      rowKey="key"
                                      columns={[
                                        {
                                          title: '属性名 (Property)',
                                          dataIndex: 'field',
                                          key: 'field',
                                          width: 180,
                                          render: (field: string) => (
                                            <span
                                              style={{
                                                fontWeight: 600,
                                                fontFamily: 'monospace',
                                                color: 'var(--text-primary)',
                                              }}
                                            >
                                              {field}
                                            </span>
                                          ),
                                        },
                                        {
                                          title: `快照 A 原值 (${diffA === 'default' ? '实时' : diffA})`,
                                          dataIndex: 'oldValue',
                                          key: 'oldValue',
                                          render: (val: unknown, r: PropertyDiffRow) => {
                                            if (r.type === 'added') {
                                              return (
                                                <span style={{ color: 'var(--text-secondary)', fontSize: 12 }}>
                                                  - (未配置)
                                                </span>
                                              );
                                            }
                                            return (
                                              <span
                                                style={{
                                                  color: '#ff4d4f',
                                                  textDecoration: r.type === 'removed' ? 'line-through' : 'none',
                                                  background: 'rgba(255, 77, 79, 0.08)',
                                                  padding: '2px 8px',
                                                  borderRadius: 4,
                                                  fontFamily: 'monospace',
                                                  display: 'inline-block',
                                                  maxWidth: '100%',
                                                  wordBreak: 'break-all',
                                                }}
                                              >
                                                {formatDiffValue(val)}
                                              </span>
                                            );
                                          },
                                        },
                                        {
                                          title: `快照 B 新值 (${diffB === 'default' ? '实时' : diffB})`,
                                          dataIndex: 'newValue',
                                          key: 'newValue',
                                          render: (val: unknown, r: PropertyDiffRow) => {
                                            if (r.type === 'removed') {
                                              return (
                                                <span style={{ color: 'var(--text-secondary)', fontSize: 12 }}>
                                                  - (已移除)
                                                </span>
                                              );
                                            }
                                            return (
                                              <span
                                                style={{
                                                  color: '#52c41a',
                                                  background: 'rgba(82, 196, 26, 0.08)',
                                                  padding: '2px 8px',
                                                  borderRadius: 4,
                                                  fontFamily: 'monospace',
                                                  fontWeight: 600,
                                                  display: 'inline-block',
                                                  maxWidth: '100%',
                                                  wordBreak: 'break-all',
                                                }}
                                              >
                                                {r.type === 'added' ? `+ ${formatDiffValue(val)}` : formatDiffValue(val)}
                                              </span>
                                            );
                                          },
                                        },
                                        {
                                          title: '变更类型',
                                          dataIndex: 'type',
                                          key: 'type',
                                          width: 110,
                                          render: (t: 'modified' | 'added' | 'removed') => {
                                            if (t === 'modified') return <Tag color="gold">属性修改</Tag>;
                                            if (t === 'added') return <Tag color="green">+ 属性新增</Tag>;
                                            return <Tag color="red">- 属性删除</Tag>;
                                          },
                                        },
                                      ]}
                                    />
                                  ),
                                };
                              })}
                            />
                          );
                        })()}
                      </div>
                    ),
                  },
                  {
                    key: 'added_nodes',
                    label: (
                      <span>
                        ➕ 新增节点{' '}
                        <Badge
                          count={diffResult.added_nodes}
                          style={{
                            backgroundColor: diffResult.added_nodes > 0 ? '#10b981' : '#d9d9d9',
                            marginLeft: 4,
                          }}
                        />
                      </span>
                    ),
                    children: (
                      <div style={{ maxHeight: '52vh', overflowY: 'auto' }}>
                        {(() => {
                          const kw = diffKeyword.trim().toLowerCase();
                          const list = (diffResult.added_nodes_detail || []).filter((n) => {
                            if (!kw) return true;
                            return (
                              n.uri?.toLowerCase().includes(kw) ||
                              (n.labels && n.labels.some((l) => l.toLowerCase().includes(kw)))
                            );
                          });

                          if (list.length === 0) {
                            return <Empty description="无新增节点" style={{ margin: '32px 0' }} />;
                          }

                          return (
                            <Table
                              dataSource={list}
                              rowKey="uri"
                              size="small"
                              pagination={{ pageSize: 10, size: 'small' }}
                              columns={[
                                {
                                  title: '类型 (Label)',
                                  dataIndex: 'labels',
                                  key: 'labels',
                                  width: 140,
                                  render: (labels: string[]) => (
                                    <Tag color="green">
                                      {labels && labels.length > 0 ? labels[labels.length - 1] : 'Node'}
                                    </Tag>
                                  ),
                                },
                                {
                                  title: '实体 URI',
                                  dataIndex: 'uri',
                                  key: 'uri',
                                  width: 260,
                                  render: (uri: string) => (
                                    <span style={{ fontFamily: 'monospace', fontWeight: 600, color: '#10b981' }}>
                                      {uri}
                                    </span>
                                  ),
                                },
                                {
                                  title: '初始属性 (Props)',
                                  dataIndex: 'props',
                                  key: 'props',
                                  render: (props: Record<string, unknown>) => {
                                    if (!props || Object.keys(props).length === 0) {
                                      return <span style={{ color: 'var(--text-secondary)' }}>-</span>;
                                    }
                                    return (
                                      <Space wrap size={[4, 4]}>
                                        {Object.entries(props)
                                          .filter(([k]) => k !== '_db' && k !== 'uri')
                                          .map(([k, v]) => (
                                            <Tag key={k} style={{ fontFamily: 'monospace', fontSize: 11 }}>
                                              <strong style={{ color: 'var(--text-secondary)' }}>{k}:</strong>{' '}
                                              {formatDiffValue(v)}
                                            </Tag>
                                          ))}
                                      </Space>
                                    );
                                  },
                                },
                              ]}
                            />
                          );
                        })()}
                      </div>
                    ),
                  },
                  {
                    key: 'removed_nodes',
                    label: (
                      <span>
                        ➖ 删除节点{' '}
                        <Badge
                          count={diffResult.removed_nodes}
                          style={{
                            backgroundColor: diffResult.removed_nodes > 0 ? '#ef4444' : '#d9d9d9',
                            marginLeft: 4,
                          }}
                        />
                      </span>
                    ),
                    children: (
                      <div style={{ maxHeight: '52vh', overflowY: 'auto' }}>
                        {(() => {
                          const kw = diffKeyword.trim().toLowerCase();
                          const list = (diffResult.removed_nodes_detail || []).filter((n) => {
                            if (!kw) return true;
                            return (
                              n.uri?.toLowerCase().includes(kw) ||
                              (n.labels && n.labels.some((l) => l.toLowerCase().includes(kw)))
                            );
                          });

                          if (list.length === 0) {
                            return <Empty description="无删除节点" style={{ margin: '32px 0' }} />;
                          }

                          return (
                            <Table
                              dataSource={list}
                              rowKey="uri"
                              size="small"
                              pagination={{ pageSize: 10, size: 'small' }}
                              columns={[
                                {
                                  title: '类型 (Label)',
                                  dataIndex: 'labels',
                                  key: 'labels',
                                  width: 140,
                                  render: (labels: string[]) => (
                                    <Tag color="red">
                                      {labels && labels.length > 0 ? labels[labels.length - 1] : 'Node'}
                                    </Tag>
                                  ),
                                },
                                {
                                  title: '实体 URI',
                                  dataIndex: 'uri',
                                  key: 'uri',
                                  width: 260,
                                  render: (uri: string) => (
                                    <span style={{ fontFamily: 'monospace', fontWeight: 600, color: '#ef4444' }}>
                                      {uri}
                                    </span>
                                  ),
                                },
                                {
                                  title: '原属性 (Props)',
                                  dataIndex: 'props',
                                  key: 'props',
                                  render: (props: Record<string, unknown>) => {
                                    if (!props || Object.keys(props).length === 0) {
                                      return <span style={{ color: 'var(--text-secondary)' }}>-</span>;
                                    }
                                    return (
                                      <Space wrap size={[4, 4]}>
                                        {Object.entries(props)
                                          .filter(([k]) => k !== '_db' && k !== 'uri')
                                          .map(([k, v]) => (
                                            <Tag key={k} style={{ fontFamily: 'monospace', fontSize: 11 }}>
                                              <strong style={{ color: 'var(--text-secondary)' }}>{k}:</strong>{' '}
                                              {formatDiffValue(v)}
                                            </Tag>
                                          ))}
                                      </Space>
                                    );
                                  },
                                },
                              ]}
                            />
                          );
                        })()}
                      </div>
                    ),
                  },
                  {
                    key: 'relationships',
                    label: (
                      <span>
                        🔗 关系变更{' '}
                        <Badge
                          count={
                            (diffResult.added_rels || 0) +
                            (diffResult.removed_rels || 0) +
                            (diffResult.changed_rels || 0)
                          }
                          style={{
                            backgroundColor:
                              (diffResult.added_rels || 0) +
                                (diffResult.removed_rels || 0) +
                                (diffResult.changed_rels || 0) >
                              0
                                ? '#1677ff'
                                : '#d9d9d9',
                            marginLeft: 4,
                          }}
                        />
                      </span>
                    ),
                    children: (
                      <div style={{ maxHeight: '52vh', overflowY: 'auto' }}>
                        {(() => {
                          const combinedRels: Array<{
                            key: string;
                            action: 'added' | 'removed' | 'changed';
                            type: string;
                            from: string;
                            to: string;
                            relChange?: RelChange;
                            props?: Record<string, unknown>;
                          }> = [];

                          (diffResult.changed_rels_detail || []).forEach((r, i) => {
                            combinedRels.push({
                              key: `chg-${i}-${r.type}-${r.from}-${r.to}`,
                              action: 'changed',
                              type: r.type,
                              from: r.from,
                              to: r.to,
                              relChange: r,
                            });
                          });

                          (diffResult.added_rels_detail || []).forEach((r, i) => {
                            combinedRels.push({
                              key: `add-${i}-${r.type}-${r.from}-${r.to}`,
                              action: 'added',
                              type: r.type,
                              from: r.from,
                              to: r.to,
                              props: r.props,
                            });
                          });

                          (diffResult.removed_rels_detail || []).forEach((r, i) => {
                            combinedRels.push({
                              key: `rem-${i}-${r.type}-${r.from}-${r.to}`,
                              action: 'removed',
                              type: r.type,
                              from: r.from,
                              to: r.to,
                              props: r.props,
                            });
                          });

                          const kw = diffKeyword.trim().toLowerCase();
                          const list = combinedRels.filter((r) => {
                            if (!kw) return true;
                            return (
                              r.type?.toLowerCase().includes(kw) ||
                              r.from?.toLowerCase().includes(kw) ||
                              r.to?.toLowerCase().includes(kw)
                            );
                          });

                          if (list.length === 0) {
                            return <Empty description="无关系变更数据" style={{ margin: '32px 0' }} />;
                          }

                          return (
                            <Table
                              dataSource={list}
                              rowKey="key"
                              size="small"
                              pagination={{ pageSize: 10, size: 'small' }}
                              columns={[
                                {
                                  title: '变更操作',
                                  dataIndex: 'action',
                                  key: 'action',
                                  width: 110,
                                  render: (action: 'added' | 'removed' | 'changed') => {
                                    if (action === 'added') return <Tag color="green">+ 新增关系</Tag>;
                                    if (action === 'removed') return <Tag color="red">- 关系断开</Tag>;
                                    return <Tag color="gold">属性修改</Tag>;
                                  },
                                },
                                {
                                  title: '关系类型 (Type)',
                                  dataIndex: 'type',
                                  key: 'type',
                                  width: 160,
                                  render: (type: string) => (
                                    <Tag color="purple" style={{ fontFamily: 'monospace' }}>
                                      {type}
                                    </Tag>
                                  ),
                                },
                                {
                                  title: '源节点 (From)',
                                  dataIndex: 'from',
                                  key: 'from',
                                  render: (from: string) => (
                                    <span style={{ fontFamily: 'monospace', fontSize: 12 }}>{from}</span>
                                  ),
                                },
                                {
                                  title: '目标节点 (To)',
                                  dataIndex: 'to',
                                  key: 'to',
                                  render: (to: string) => (
                                    <span style={{ fontFamily: 'monospace', fontSize: 12 }}>{to}</span>
                                  ),
                                },
                                {
                                  title: '属性变更明细',
                                  key: 'props_diff',
                                  render: (_, item) => {
                                    if (item.action === 'changed' && item.relChange) {
                                      const modFields = item.relChange.modified_fields;
                                      if (!modFields) return <span style={{ color: 'var(--text-secondary)' }}>-</span>;
                                      return (
                                        <Space wrap size={[2, 2]}>
                                          {Object.entries(modFields).map(([k, c]) => (
                                            <Tag key={k} color="gold" style={{ fontSize: 11 }}>
                                              {k}: {formatDiffValue(c.old_value)} ➔ {formatDiffValue(c.new_value)}
                                            </Tag>
                                          ))}
                                        </Space>
                                      );
                                    }
                                    return <span style={{ color: 'var(--text-secondary)' }}>-</span>;
                                  },
                                },
                              ]}
                            />
                          );
                        })()}
                      </div>
                    ),
                  },
                  {
                    key: 'device_configs',
                    label: (
                      <span>
                        📜 设备配置变动{' '}
                        <Badge
                          count={configDiffResult?.changed_count || 0}
                          style={{
                            backgroundColor:
                              (configDiffResult?.changed_count || 0) > 0 ? '#10b981' : '#d9d9d9',
                            marginLeft: 4,
                          }}
                        />
                      </span>
                    ),
                    children: (
                      <div style={{ maxHeight: '52vh', overflowY: 'auto' }}>
                        {(() => {
                          if (!configDiffResult) {
                            return <Empty description="未查询到快照关联的设备配置历史" style={{ margin: '32px 0' }} />;
                          }
                          const kw = diffKeyword.trim().toLowerCase();
                          const list = (configDiffResult.devices || []).filter((dev) => {
                            if (!kw) return true;
                            return (
                              dev.device_uri.toLowerCase().includes(kw) ||
                              dev.device_name.toLowerCase().includes(kw) ||
                              dev.status.toLowerCase().includes(kw)
                            );
                          });

                          if (list.length === 0) {
                            return <Empty description="无匹配的设备配置记录" style={{ margin: '32px 0' }} />;
                          }

                          return (
                            <Space direction="vertical" size="middle" style={{ width: '100%' }}>
                              <Alert
                                type={configDiffResult.changed_count > 0 ? 'warning' : 'info'}
                                showIcon
                                message={
                                  <span>
                                    共比对 <strong>{configDiffResult.total_devices}</strong> 台设备配置备份，其中{' '}
                                    <strong
                                      style={{
                                        color: configDiffResult.changed_count > 0 ? '#ef4444' : '#10b981',
                                      }}
                                    >
                                      {configDiffResult.changed_count}
                                    </strong>{' '}
                                    台检测到配置内容差异（基于 PostgreSQL SHA-256 哈希比对）。
                                  </span>
                                }
                              />
                              <Table
                                dataSource={list}
                                rowKey="device_uri"
                                size="small"
                                pagination={{ pageSize: 10, size: 'small' }}
                                columns={[
                                  {
                                    title: '设备信息',
                                    key: 'device',
                                    render: (_, item) => (
                                      <Space direction="vertical" size={2}>
                                        <span style={{ fontWeight: 600, color: 'var(--text-primary)' }}>
                                          {item.device_name || item.device_uri}
                                        </span>
                                        <span
                                          style={{
                                            fontFamily: 'monospace',
                                            fontSize: 11,
                                            color: 'var(--text-secondary)',
                                          }}
                                        >
                                          {item.device_uri}
                                        </span>
                                      </Space>
                                    ),
                                  },
                                  {
                                    title: '配置变动状态',
                                    dataIndex: 'status',
                                    key: 'status',
                                    width: 130,
                                    render: (status: string) => {
                                      if (status === 'modified') return <Tag color="gold">📝 配置已变更</Tag>;
                                      if (status === 'added') return <Tag color="green">+ 新增配置</Tag>;
                                      if (status === 'removed') return <Tag color="red">- 缺失配置</Tag>;
                                      return <Tag color="default">✅ 内容一致</Tag>;
                                    },
                                  },
                                  {
                                    title: `快照 A (${diffA === 'default' ? '实时' : diffA}) Hash`,
                                    dataIndex: 'hash_a',
                                    key: 'hash_a',
                                    render: (h?: string) =>
                                      h ? (
                                        <Tag style={{ fontFamily: 'monospace', fontSize: 11 }}>{h.slice(0, 8)}</Tag>
                                      ) : (
                                        <span style={{ color: 'var(--text-secondary)' }}>-</span>
                                      ),
                                  },
                                  {
                                    title: `快照 B (${diffB === 'default' ? '实时' : diffB}) Hash`,
                                    dataIndex: 'hash_b',
                                    key: 'hash_b',
                                    render: (h?: string) =>
                                      h ? (
                                        <Tag style={{ fontFamily: 'monospace', fontSize: 11 }}>{h.slice(0, 8)}</Tag>
                                      ) : (
                                        <span style={{ color: 'var(--text-secondary)' }}>-</span>
                                      ),
                                  },
                                  {
                                    title: '操作',
                                    key: 'action',
                                    width: 140,
                                    render: (_, item) => (
                                      <Button
                                        type="link"
                                        size="small"
                                        icon={<DiffOutlined />}
                                        style={{ color: '#10b981', fontWeight: 600, padding: 0 }}
                                        onClick={() =>
                                          handleOpenConfigDiff(
                                            item.device_uri,
                                            diffA,
                                            diffB,
                                            item.device_name,
                                            item.hash_a,
                                            item.hash_b
                                          )
                                        }
                                      >
                                        {item.status === 'unchanged' ? '查看配置' : '对比配置差异'}
                                      </Button>
                                    ),
                                  },
                                ]}
                              />
                            </Space>
                          );
                        })()}
                      </div>
                    ),
                  },
                ]}
              />
            </div>
          )}
        </Space>
      </Modal>

      {/* 设备配置比对 Modal */}
      <DeviceConfigDiffModal
        open={configDiffOpen}
        onClose={() => setConfigDiffOpen(false)}
        deviceURI={configDiffDeviceURI}
        deviceName={configDiffDeviceName}
        snapshotA={configDiffSnapA}
        snapshotB={configDiffSnapB}
        hashA={configDiffHashA}
        hashB={configDiffHashB}
      />
    </div>
  );
}

