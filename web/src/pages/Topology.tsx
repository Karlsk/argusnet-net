import { useState, useEffect, useCallback, useRef } from 'react';
import { useLocalStorage } from '../hooks/useLocalStorage';
import { Select, InputNumber, Button, Drawer, Spin, Tag, Switch, Divider, message, Popover, Tooltip, Tabs } from 'antd';
import { ReloadOutlined, FullscreenOutlined, FullscreenExitOutlined, ExpandOutlined, SearchOutlined, SettingOutlined, FileTextOutlined, InfoCircleOutlined } from '@ant-design/icons';
import TopologyGraph from '../components/TopologyGraph/TopologyGraph';
import type { TopoMode, TopologyGraphHandle } from '../components/TopologyGraph/TopologyGraph';
import { fetchAllTopology } from '../api/topology';
import type { TopologyNode, TopologyData } from '../api/types';
import { DeviceConfigViewer } from '../components/DeviceConfig/DeviceConfigViewer';

const TOPO_TYPE_OPTIONS = [
  { label: '物理拓扑', value: 'physical' },
  { label: '逻辑拓扑', value: 'logical' },
];

const LABEL_MAP: Record<string, string[]> = {
  physical: ['Device', 'Link'],
  logical: ['VPN', 'Tunnel', 'SegmentList'],
};

/** 根据视图类型和元素属性推断抽屉标题 */
function drawerTitle(node: TopologyNode, mode: string): string {
  const labels: string[] = (node._labels as string[]) || [];
  if (labels.includes('Link') || (node.uri as string)?.startsWith('link:')) return '链路属性';
  if (labels.includes('Tunnel') || (node.uri as string)?.startsWith('tunnel:')) return '隧道属性';
  if (labels.includes('VPN') || (node.uri as string)?.startsWith('vpn:')) return 'VPN 属性';
  if (mode === 'logical') return 'VPN / 隧道属性';
  return '设备属性';
}

export default function Topology() {
  const [selectedType, setSelectedType] = useState<'physical' | 'logical'>('physical');
  const [limit, setLimit] = useLocalStorage<number>('topo:limit', 200);
  const [data, setData] = useState<TopologyData>({ nodes: [], count: 0 });
  const [loading, setLoading] = useState(false);
  const [selectedNode, setSelectedNode] = useState<TopologyNode | null>(null);
  const [showEdgeLabels, setShowEdgeLabels] = useLocalStorage<boolean>('topo:showEdgeLabels', true);
  /** key = tunnel_id, value = SegmentList 节点数组 */
  const [segmentListMap, setSegmentListMap] = useState<Map<string, TopologyNode[]>>(new Map());
  const [isFullscreen, setIsFullscreen] = useState(false);
  const [searchKeyword, setSearchKeyword] = useState('');
  const [advOpen, setAdvOpen] = useState(false);

  /** Cytoscape 实例句柄，用于适应画布 */
  const graphRef = useRef<TopologyGraphHandle>(null);
  /** 图容器 div，用于全屏 */
  const graphContainerRef = useRef<HTMLDivElement>(null);

  const doQuery = async () => {
    setLoading(true);
    try {
      const labels = LABEL_MAP[selectedType] || ['Device'];
      const result = await fetchAllTopology(labels, limit);
      setData(result);
    } catch (err: unknown) {
      message.error(`查询失败：${err instanceof Error ? err.message : '未知错误'}`);
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    doQuery();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selectedType]);

  const handleSegmentLists = useCallback((map: Map<string, TopologyNode[]>) => {
    setSegmentListMap(map);
  }, []);

  const handleFit = () => graphRef.current?.fit();

  const handleFullscreen = () => {
    const el = graphContainerRef.current;
    if (!el) return;
    if (!document.fullscreenElement) {
      el.requestFullscreen().then(() => setIsFullscreen(true)).catch(() => {});
    } else {
      document.exitFullscreen().then(() => setIsFullscreen(false)).catch(() => {});
    }
  };

  /** 过滤内部字段，仅展示业务属性 */
  const displayProps = (node: TopologyNode) =>
    Object.entries(node).filter(
      ([k, v]) => !k.startsWith('_') && k !== 'elementId' && !Array.isArray(v)
    );

  /** 当前选中隧道对应的 SegmentList 列表 */
  const currentSegLists = selectedNode
    ? segmentListMap.get((selectedNode.tunnel_id as string) || '') || []
    : [];

  /** 当前选中节点是否为 Tunnel 节点（逻辑拓扑中 Tunnel 作为节点展示） */
  const isTunnelNode =
    selectedNode &&
    ((selectedNode._labels as string[])?.includes('Tunnel') ||
      (selectedNode.uri as string)?.startsWith('tunnel:'));

  const isDeviceNode = Boolean(
    selectedNode &&
      (((selectedNode._labels as string[]) || []).includes('Device') ||
        (selectedNode.uri as string)?.startsWith('device:') ||
        (selectedType === 'physical' && !((selectedNode._labels as string[]) || []).includes('Link')))
  );

  return (
    <div className="page-content" style={{ display: 'flex', flexDirection: 'column', height: '100%' }}>
      {/* 工具栏 */}
      <div className="toolbar">
        <Select
          value={selectedType}
          onChange={(v) => setSelectedType(v as any)}
          options={TOPO_TYPE_OPTIONS}
          style={{ width: 180 }}
          size="middle"
        />
        {/* 高级设置 Popover */}
        <Popover
          open={advOpen}
          onOpenChange={setAdvOpen}
          trigger="click"
          placement="bottomLeft"
          title={
            <span style={{ fontSize: '13px', fontWeight: 600, color: 'var(--text-primary)' }}>
              高级设置
            </span>
          }
          content={
            <div style={{ minWidth: 220 }}>
              <div style={{ marginBottom: 4, fontSize: '12px', color: 'var(--text-secondary)' }}>
                最大节点数
              </div>
              <div style={{ fontSize: '11px', color: 'var(--text-tertiary)', marginBottom: 8 }}>
                控制单次查询返回的最大节点数量，数值越大加载越慢。
              </div>
              <InputNumber
                value={limit}
                onChange={(v) => setLimit(v || 200)}
                min={1}
                max={2000}
                step={50}
                style={{ width: '100%' }}
                addonAfter="个节点"
              />
              <Divider style={{ margin: '12px 0', borderColor: 'var(--border-color)' }} />
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                <div>
                  <div style={{ fontSize: '12px', color: 'var(--text-secondary)', marginBottom: 2 }}>显示连线文本</div>
                  <div style={{ fontSize: '11px', color: 'var(--text-tertiary)' }}>在连线上显示接口/关系名称</div>
                </div>
                <Switch checked={showEdgeLabels} onChange={setShowEdgeLabels} size="small" />
              </div>
            </div>
          }
        >
          <Tooltip title="高级设置">
            <Button
              icon={<SettingOutlined />}
              size="middle"
              type={advOpen ? 'primary' : 'default'}
            />
          </Tooltip>
        </Popover>
        <Button type="primary" icon={<ReloadOutlined />} onClick={doQuery} loading={loading}>
          查询
        </Button>
        {/* 搜索框 */}
        <div className="topo-search-wrap" style={{ marginLeft: '8px' }}>
          <SearchOutlined className="topo-search-icon" />
          <input
            className="topo-search-input"
            placeholder="搜索节点…"
            value={searchKeyword}
            onChange={(e) => setSearchKeyword(e.target.value)}
          />
        </div>
        <div style={{ flex: 1 }} />
        <Tag color="blue">{data.count} 节点</Tag>
        <Button icon={<ExpandOutlined />} size="small" title="适应画布" onClick={handleFit} />
        <Button
          icon={isFullscreen ? <FullscreenExitOutlined /> : <FullscreenOutlined />}
          size="small"
          title={isFullscreen ? '退出全屏' : '全屏'}
          onClick={handleFullscreen}
        />
      </div>

      {/* 图容器 */}
      <div ref={graphContainerRef} style={{ flex: 1, position: 'relative', minHeight: 0 }}>
        <Spin spinning={loading} size="large" style={{ position: 'absolute', top: '50%', left: '50%', zIndex: 10 }}>
          <div />
        </Spin>
        <TopologyGraph
          ref={graphRef}
          nodes={data.nodes}
          onNodeClick={setSelectedNode}
          showEdgeLabels={showEdgeLabels}
          topoMode={selectedType as TopoMode}
          onSegmentLists={handleSegmentLists}
          searchKeyword={searchKeyword}
        />
      </div>

      {/* 属性与配置抽屉 */}
      <Drawer
        title={selectedNode ? drawerTitle(selectedNode, selectedType) : ''}
        placement="right"
        open={!!selectedNode}
        onClose={() => setSelectedNode(null)}
        width={isDeviceNode ? 560 : 420}
        styles={{
          header: {
            background: 'var(--bg-elevated)',
            borderBottom: '1px solid var(--border-color)',
            color: 'var(--text-primary)',
          },
          body: { background: 'var(--bg-elevated)', padding: 0 },
        }}
      >
        {selectedNode &&
          (isDeviceNode ? (
            <Tabs
              defaultActiveKey="props"
              tabBarStyle={{
                padding: '0 16px',
                margin: 0,
                borderBottom: '1px solid var(--border-color)',
                background: 'var(--bg-elevated)',
              }}
              items={[
                {
                  key: 'props',
                  label: (
                    <span>
                      <InfoCircleOutlined /> 基本属性
                    </span>
                  ),
                  children: (
                    <div className="property-panel" style={{ border: 'none', borderRadius: 0 }}>
                      {displayProps(selectedNode).map(([key, value]) => (
                        <div className="property-row" key={key}>
                          <span className="property-key">{key}</span>
                          <span className="property-value">
                            {typeof value === 'object' ? JSON.stringify(value) : String(value ?? '')}
                          </span>
                        </div>
                      ))}
                    </div>
                  ),
                },
                {
                  key: 'config',
                  label: (
                    <span>
                      <FileTextOutlined /> 运行配置 (Config)
                    </span>
                  ),
                  children: (
                    <div style={{ height: 'calc(100vh - 120px)' }}>
                      <DeviceConfigViewer
                        deviceURI={selectedNode.uri as string}
                        deviceName={
                          (selectedNode.name as string) || (selectedNode.hostname as string)
                        }
                      />
                    </div>
                  ),
                },
              ]}
            />
          ) : (
            <div className="property-panel" style={{ border: 'none', borderRadius: 0 }}>
              {/* 基础属性 */}
              {displayProps(selectedNode).map(([key, value]) => (
                <div className="property-row" key={key}>
                  <span className="property-key">{key}</span>
                  <span className="property-value">
                    {typeof value === 'object' ? JSON.stringify(value) : String(value ?? '')}
                  </span>
                </div>
              ))}

              {/* SegmentList 详情（逻辑拓扑中点击 Tunnel 节点时显示路径详情） */}
              {isTunnelNode && currentSegLists.length > 0 && (
                <>
                  <Divider
                    style={{
                      margin: '8px 0',
                      borderColor: 'var(--border-color)',
                      color: 'var(--text-secondary)',
                      fontSize: '12px',
                    }}
                  >
                    路径详情（SegmentList × {currentSegLists.length}）
                  </Divider>
                  {currentSegLists.map((sl, idx) => {
                    const hops = (sl.hops as string[]) || [];
                    return (
                      <div
                        key={(sl.uri as string) || idx}
                        style={{ padding: '8px 16px', borderBottom: '1px solid var(--border-color)' }}
                      >
                        <div
                          style={{
                            color: 'var(--text-primary)',
                            fontWeight: 600,
                            marginBottom: 4,
                            fontSize: '13px',
                          }}
                        >
                          #{idx + 1} {(sl.name as string) || (sl.segment_list_id as string)}
                          <span
                            style={{
                              marginLeft: 8,
                              fontSize: '11px',
                              color: 'var(--text-secondary)',
                              fontWeight: 400,
                            }}
                          >
                            {hops.length} hops
                          </span>
                        </div>
                        {hops.length > 0 ? (
                          <div style={{ display: 'flex', flexWrap: 'wrap', gap: 4 }}>
                            {hops.map((hop, hi) => (
                              <span key={hi} style={{ display: 'flex', alignItems: 'center', gap: 4 }}>
                                <span
                                  style={{
                                    background: 'var(--bg-card)',
                                    border: '1px solid var(--border-color)',
                                    borderRadius: 4,
                                    padding: '2px 6px',
                                    fontSize: '11px',
                                    color: 'var(--text-primary)',
                                    fontFamily: 'monospace',
                                  }}
                                >
                                  {hop}
                                </span>
                                {hi < hops.length - 1 && (
                                  <span style={{ color: 'var(--text-secondary)', fontSize: '10px' }}>
                                    →
                                  </span>
                                )}
                              </span>
                            ))}
                          </div>
                        ) : (
                          <span style={{ color: 'var(--text-secondary)', fontSize: '12px' }}>
                            无 Hop 数据
                          </span>
                        )}
                      </div>
                    );
                  })}
                </>
              )}
            </div>
          ))}
      </Drawer>
    </div>
  );
}
