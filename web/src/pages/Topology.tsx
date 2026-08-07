import { useState, useEffect } from 'react';
import { Select, InputNumber, Button, Drawer, Spin, Tag, message } from 'antd';
import {
  ReloadOutlined,
  FullscreenOutlined,
  ExpandOutlined,
} from '@ant-design/icons';
import TopologyGraph from '../components/TopologyGraph/TopologyGraph';
import { fetchTopology, fetchAllTopology } from '../api/topology';
import type { TopologyNode, TopologyData } from '../api/types';

const LABEL_OPTIONS = [
  { label: '全部', value: '__ALL__' },
  { label: 'Device', value: 'Device' },
  { label: 'Interface', value: 'Interface' },
  { label: 'Link', value: 'Link' },
  { label: 'ISIS', value: 'ISIS' },
  { label: 'BGP', value: 'BGP' },
  { label: 'Alarm', value: 'Alarm' },
  { label: 'VPN', value: 'VPN' },
  { label: 'Tunnel', value: 'Tunnel' },
  { label: 'Network_Slice', value: 'Network_Slice' },
];

const ALL_LABELS = LABEL_OPTIONS.filter((o) => o.value !== '__ALL__').map(
  (o) => o.value
);

export default function Topology() {
  const [selectedLabel, setSelectedLabel] = useState('__ALL__');
  const [limit, setLimit] = useState(200);
  const [data, setData] = useState<TopologyData>({ nodes: [], count: 0 });
  const [loading, setLoading] = useState(false);
  const [selectedNode, setSelectedNode] = useState<TopologyNode | null>(null);

  const doQuery = async () => {
    setLoading(true);
    try {
      let result: TopologyData;
      if (selectedLabel === '__ALL__') {
        result = await fetchAllTopology(ALL_LABELS, limit);
      } else {
        result = await fetchTopology(selectedLabel, limit);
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
  }, []);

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
          value={selectedLabel}
          onChange={setSelectedLabel}
          options={LABEL_OPTIONS}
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
        />
      </div>

      {/* 节点属性抽屉 */}
      <Drawer
        title="节点属性"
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
