import { useState, useEffect } from 'react';
import { Select, InputNumber, Button, Drawer, Spin, Tag, Switch, message } from 'antd';
import {
  ReloadOutlined,
  FullscreenOutlined,
  ExpandOutlined,
} from '@ant-design/icons';
import TopologyGraph from '../components/TopologyGraph/TopologyGraph';
import { fetchAllTopology } from '../api/topology';
import type { TopologyNode, TopologyData } from '../api/types';

const TOPO_TYPE_OPTIONS = [
  { label: '物理拓扑', value: 'physical' },
  { label: '逻辑拓扑', value: 'logical' },
];

const PHYSICAL_LABELS = ['Device', 'Link'];
const LOGICAL_LABELS = ['VPN', 'Tunnel'];

export default function Topology() {
  const [selectedType, setSelectedType] = useState('physical');
  const [limit, setLimit] = useState(200);
  const [data, setData] = useState<TopologyData>({ nodes: [], count: 0 });
  const [loading, setLoading] = useState(false);
  const [selectedNode, setSelectedNode] = useState<TopologyNode | null>(null);
  const [showEdgeLabels, setShowEdgeLabels] = useState(true);

  const doQuery = async () => {
    setLoading(true);
    try {
      let result: TopologyData;
      if (selectedType === 'physical') {
        result = await fetchAllTopology(PHYSICAL_LABELS, limit);
      } else {
        result = await fetchAllTopology(LOGICAL_LABELS, limit);
      }
      setData(result);
    } catch (err: unknown) {
      message.error(
        `查询失败：${err instanceof Error ? err.message : '未知错误'}`
      );
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    doQuery();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selectedType]);

  /** 过滤内部字段，仅展示业务属性 */
  const displayProps = (node: TopologyNode) =>
    Object.entries(node).filter(
      ([k]) => !k.startsWith('_') && k !== 'elementId'
    );

  return (
    <div className="page-content" style={{ display: 'flex', flexDirection: 'column', height: '100%' }}>
      {/* 工具栏 */}
      <div className="toolbar">
        <Select
          value={selectedType}
          onChange={setSelectedType}
          options={TOPO_TYPE_OPTIONS}
          style={{ width: 160 }}
          size="middle"
        />
        <InputNumber
          value={limit}
          onChange={(v) => setLimit(v || 200)}
          min={1}
          max={1000}
          addonBefore="Limit"
          style={{ width: 140 }}
          size="middle"
        />
        <Button
          type="primary"
          icon={<ReloadOutlined />}
          onClick={doQuery}
          loading={loading}
        >
          查询
        </Button>
        <div style={{ display: 'flex', alignItems: 'center', gap: '8px', marginLeft: '16px' }}>
          <span style={{ color: 'var(--text-secondary)', fontSize: '13px' }}>显示连线文本</span>
          <Switch
            checked={showEdgeLabels}
            onChange={setShowEdgeLabels}
            size="small"
          />
        </div>
        <div style={{ flex: 1 }} />
        <Tag color="blue">{data.count} 节点</Tag>
        <Button
          icon={<ExpandOutlined />}
          size="small"
          title="适应画布"
        />
        <Button
          icon={<FullscreenOutlined />}
          size="small"
          title="全屏"
        />
      </div>

      {/* 图容器 */}
      <div style={{ flex: 1, position: 'relative', minHeight: 0 }}>
        <Spin spinning={loading} size="large" style={{ position: 'absolute', top: '50%', left: '50%', zIndex: 10 }}>
          <div />
        </Spin>
        <TopologyGraph
          nodes={data.nodes}
          onNodeClick={setSelectedNode}
          showEdgeLabels={showEdgeLabels}
        />
      </div>

      {/* 节点属性抽屉 */}
      <Drawer
        title={selectedNode && (selectedNode._labels?.includes('Link') ? '链路属性' : '设备属性')}
        placement="right"
        open={!!selectedNode}
        onClose={() => setSelectedNode(null)}
        width={380}
        styles={{
          header: {
            background: 'var(--bg-elevated)',
            borderBottom: '1px solid var(--border-color)',
            color: 'var(--text-primary)',
          },
          body: {
            background: 'var(--bg-elevated)',
            padding: 0,
          },
        }}
      >
        {selectedNode && (
          <div className="property-panel" style={{ border: 'none', borderRadius: 0 }}>
            {displayProps(selectedNode).map(([key, value]) => (
              <div className="property-row" key={key}>
                <span className="property-key">{key}</span>
                <span className="property-value">
                  {typeof value === 'object'
                    ? JSON.stringify(value)
                    : String(value ?? '')}
                </span>
              </div>
            ))}
          </div>
        )}
      </Drawer>
    </div>
  );
}
