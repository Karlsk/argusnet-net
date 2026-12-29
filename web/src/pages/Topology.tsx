import { useState, useEffect, useCallback, useRef } from 'react';
import { useLocalStorage } from '../hooks/useLocalStorage';
import {
  Select,
  InputNumber,
  Button,
  Drawer,
  Spin,
  Tag,
  Switch,
  Divider,
  message,
  Popover,
  Tooltip,
  Tabs,
} from 'antd';
import {
  ReloadOutlined,
  FullscreenOutlined,
  FullscreenExitOutlined,
  ExpandOutlined,
  SearchOutlined,
  SettingOutlined,
  FileTextOutlined,
  InfoCircleOutlined,
  HistoryOutlined,
  SaveOutlined,
  LayoutOutlined,
  ThunderboltOutlined,
  FireOutlined,
  CodeOutlined,
} from '@ant-design/icons';
import dayjs from 'dayjs';
import TopologyGraph from '../components/TopologyGraph/TopologyGraph';
import type { TopoMode, TopologyGraphHandle, DiffHighlight, BlastHighlight } from '../components/TopologyGraph/TopologyGraph';
import TopologyTimeline from '../components/TopologyTimeline/TopologyTimeline';
import { TelemetryMetricCard } from '../components/Metrics/TelemetryMetricCard';
import { fetchAllTopology, fetchTopologyTimeline, fetchTopologyLayout, saveTopologyLayout } from '../api/topology';
import type {
  TopologyNode,
  TopologyData,
  TopologyTimelineItem,
  TopologyTimelineEvent,
  BlastRadiusResult,
} from '../api/types';
import { DeviceConfigViewer } from '../components/DeviceConfig/DeviceConfigViewer';
import WebSSHTerminalDrawer from '../components/Bastion/WebSSHTerminalDrawer';
import { BlastRadiusPanel } from '../components/BlastRadius/BlastRadiusPanel';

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
  const [terminalOpen, setTerminalOpen] = useState(false);
  const [showEdgeLabels, setShowEdgeLabels] = useLocalStorage<boolean>('topo:showEdgeLabels', true);
  /** key = tunnel_id, value = SegmentList 节点数组 */
  const [segmentListMap, setSegmentListMap] = useState<Map<string, TopologyNode[]>>(new Map());
  const [isFullscreen, setIsFullscreen] = useState(false);
  const [searchKeyword, setSearchKeyword] = useState('');
  const [advOpen, setAdvOpen] = useState(false);

  // ── 时空回放状态 ─────────────────────────────────────────
  const [isPlayback, setIsPlayback] = useState(false);
  const [timeline, setTimeline] = useState<TopologyTimelineItem[]>([]);
  const [timelineEvents, setTimelineEvents] = useState<TopologyTimelineEvent[]>([]);
  const [currentIdx, setCurrentIdx] = useState(0);
  const [isPlaying, setIsPlaying] = useState(false);
  const [playbackSpeed, setPlaybackSpeed] = useState(1.0);
  const [diffHighlight, setDiffHighlight] = useState<DiffHighlight | undefined>(undefined);
  const [diffSummary, setDiffSummary] = useState<{
    addedNodes: number;
    removedNodes: number;
    modifiedNodes: number;
    addedRels: number;
    removedRels: number;
  } | undefined>(undefined);

  // 全局拓扑坐标持久化状态
  const [layoutPositions, setLayoutPositions] = useState<Record<string, { x: number; y: number }>>({});
  const [hasUnsavedLayout, setHasUnsavedLayout] = useState(false);
  const [savingLayout, setSavingLayout] = useState(false);

  // ── 故障影响面与爆炸半径高亮 ──
  const [blastHighlight, setBlastHighlight] = useState<BlastHighlight | undefined>(undefined);
  const [isBlastHighlighted, setIsBlastHighlighted] = useState(false);

  const handleHighlightBlastRadius = (res: BlastRadiusResult | null) => {
    if (!res) {
      setBlastHighlight(undefined);
      setIsBlastHighlighted(false);
      return;
    }
    const affectedNodeIds = res.affected_nodes.map((n) => n.uri);
    setBlastHighlight({
      sourceNodeId: res.source_node,
      affectedNodeIds,
      // spof_risks 是告警文案而不是节点 ID，高亮要按设备 URI 来
      spofNodeIds: res.spof_devices,
    });
    setIsBlastHighlighted(true);
    message.success(`已在拓扑画布中高亮爆炸半径（源节点 + ${affectedNodeIds.length} 个波及节点）`);
  };

  const prevNodesRef = useRef<TopologyNode[]>([]);

  /** Cytoscape 实例句柄，用于适应画布 */
  const graphRef = useRef<TopologyGraphHandle>(null);
  /** 图容器 div，用于全屏 */
  const graphContainerRef = useRef<HTMLDivElement>(null);

  // 根据当前视图类型（physical / logical）加载 PostgreSQL 保存的对应拓扑坐标基线
  useEffect(() => {
    setLayoutPositions({});
    setHasUnsavedLayout(false);
    fetchTopologyLayout(selectedType)
      .then((pos) => {
        if (pos && Object.keys(pos).length > 0) {
          setLayoutPositions(pos);
        }
      })
      .catch((err) => {
        console.warn(`获取 [${selectedType}] 拓扑持久化坐标失败:`, err);
      });
  }, [selectedType]);

  // 保存拓扑空间坐标到 PostgreSQL（关联当前 selectedType 视图）
  const handleSaveLayout = async () => {
    const currentPositions = graphRef.current?.getPositionsObject();
    if (!currentPositions || Object.keys(currentPositions).length === 0) {
      message.warning('当前无可用拓扑节点坐标');
      return;
    }
    setSavingLayout(true);
    try {
      await saveTopologyLayout(currentPositions, selectedType);
      setLayoutPositions(currentPositions);
      setHasUnsavedLayout(false);
      const viewTitle = selectedType === 'physical' ? '物理' : '逻辑';
      message.success(`[${viewTitle}拓扑] 布局已保存到云端，后续所有快照与用户将自动继承该坐标基线`);
    } catch (err: unknown) {
      message.error(`保存失败：${err instanceof Error ? err.message : '未知错误'}`);
    } finally {
      setSavingLayout(false);
    }
  };

  // 重置力导向排版
  const handleResetLayout = () => {
    graphRef.current?.resetLayout();
    setHasUnsavedLayout(true);
    message.info('已重新计算力导向布局并自适应居中，若满意请点击「保存布局」');
  };

  // ── 拓扑查询方法 ─────────────────────────────────────────
  const doQuery = async (snapshotName?: string) => {
    setLoading(true);
    try {
      const labels = LABEL_MAP[selectedType] || ['Device'];
      const result = await fetchAllTopology(labels, limit, snapshotName);

      // 计算前后两帧差异（差量动效）
      if (isPlayback && prevNodesRef.current.length > 0) {
        const currentUris = new Set<string>(
          result.nodes.map((n) => n.uri).filter((u): u is string => Boolean(u))
        );
        const prevUris = new Set<string>(
          prevNodesRef.current.map((n) => n.uri).filter((u): u is string => Boolean(u))
        );

        const addedNodeIds = Array.from(currentUris).filter((u) => !prevUris.has(u));
        const removedNodeIds = Array.from(prevUris).filter((u) => !currentUris.has(u));

        const prevMap = new Map<string, TopologyNode>(
          prevNodesRef.current
            .filter((n): n is TopologyNode & { uri: string } => Boolean(n.uri))
            .map((n) => [n.uri, n])
        );
        const currentMap = new Map<string, TopologyNode>(
          result.nodes
            .filter((n): n is TopologyNode & { uri: string } => Boolean(n.uri))
            .map((n) => [n.uri, n])
        );

        const modifiedNodeIds = Array.from(currentUris).filter((u) => {
          const prevItem = prevMap.get(u);
          const currItem = currentMap.get(u);
          if (!prevItem || !currItem) return false;
          return (
            JSON.stringify(prevItem.status) !== JSON.stringify(currItem.status) ||
            JSON.stringify(prevItem.config_hash) !== JSON.stringify(currItem.config_hash)
          );
        });

        setDiffHighlight({ addedNodeIds, removedNodeIds, modifiedNodeIds });
        setDiffSummary({
          addedNodes: addedNodeIds.length,
          removedNodes: removedNodeIds.length,
          modifiedNodes: modifiedNodeIds.length,
          addedRels: 0,
          removedRels: 0,
        });
      } else {
        setDiffHighlight(undefined);
        setDiffSummary(undefined);
      }

      prevNodesRef.current = result.nodes;
      setData(result);
    } catch (err: unknown) {
      message.error(`查询失败：${err instanceof Error ? err.message : '未知错误'}`);
    } finally {
      setLoading(false);
    }
  };

  // 视图类型改变时重新查当前拓扑
  useEffect(() => {
    if (!isPlayback) {
      doQuery();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selectedType]);

  // ── 进入 / 退出回放模式 ────────────────────────────────────
  const handleTogglePlayback = async () => {
    if (isPlayback) {
      // 退出回放
      setIsPlayback(false);
      setIsPlaying(false);
      setDiffHighlight(undefined);
      setDiffSummary(undefined);
      doQuery(); // 恢复实时拓扑
      message.info('已退出回放模式，恢复实时网络态');
    } else {
      // 进入回放：拉取时间轴
      setLoading(true);
      try {
        const res = await fetchTopologyTimeline({ limit: 50 });
        if (!res.timeline || res.timeline.length === 0) {
          message.warning('暂无可用历史快照，无法启动回放');
          return;
        }
        setTimeline(res.timeline);
        setTimelineEvents(res.events || []);
        setIsPlayback(true);
        // 默认定位到最开始或倒数第二个快照（便于向前播放）
        const targetIdx = Math.max(0, res.timeline.length - 1);
        setCurrentIdx(targetIdx);
        message.success(`已加载 ${res.timeline.length} 帧快照时序链，进入时空回放模式`);
      } catch (err: unknown) {
        message.error(`加载时间轴失败：${err instanceof Error ? err.message : '未知错误'}`);
      } finally {
        setLoading(false);
      }
    }
  };

  // 切换快照帧索引时加载对应拓扑
  const handleIndexChange = (newIdx: number) => {
    if (!timeline[newIdx]) return;
    setCurrentIdx(newIdx);
    const snap = timeline[newIdx];
    // 如果是最后一帧且是实时快照，查 default，否则按快照名称查
    const snapName = snap.is_current ? undefined : snap.snapshot_name;
    doQuery(snapName);
  };

  // 自动播放定时器
  useEffect(() => {
    if (!isPlaying || !isPlayback || timeline.length <= 1) return;
    const intervalMs = Math.round(1800 / playbackSpeed);
    const timer = setInterval(() => {
      setCurrentIdx((prev) => {
        if (prev >= timeline.length - 1) {
          setIsPlaying(false);
          message.info('已播放至最新时序帧');
          return prev;
        }
        const next = prev + 1;
        const snap = timeline[next];
        const snapName = snap?.is_current ? undefined : snap?.snapshot_name;
        doQuery(snapName);
        return next;
      });
    }, intervalMs);

    return () => clearInterval(timer);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [isPlaying, isPlayback, timeline, playbackSpeed]);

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

  /** 当前选中节点是否为 Tunnel 节点 */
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

  const currentSnapshotItem = timeline[currentIdx];

  return (
    <div className="page-content" style={{ display: 'flex', flexDirection: 'column', height: '100%', position: 'relative' }}>
      {/* 工具栏 */}
      <div className="toolbar">
        <Select
          value={selectedType}
          onChange={(v) => setSelectedType(v as any)}
          options={TOPO_TYPE_OPTIONS}
          style={{ width: 160 }}
          size="middle"
          disabled={isPlayback}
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
                  <div style={{ fontSize: '12px', color: 'var(--text-secondary)', marginBottom: 2 }}>
                    显示连线文本
                  </div>
                  <div style={{ fontSize: '11px', color: 'var(--text-tertiary)' }}>
                    在连线上显示接口/关系名称
                  </div>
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

        <Button
          type="primary"
          icon={<ReloadOutlined />}
          onClick={() => (isPlayback ? handleIndexChange(currentIdx) : doQuery())}
          loading={loading}
        >
          刷新
        </Button>

        <Button
          type={isPlayback ? 'primary' : 'default'}
          danger={isPlayback}
          icon={<HistoryOutlined />}
          onClick={handleTogglePlayback}
          style={{
            fontWeight: 600,
            borderColor: isPlayback ? '#ef4444' : '#3b82f6',
            color: isPlayback ? '#ffffff' : '#3b82f6',
          }}
        >
          {isPlayback ? '退出回放模式' : '时序拓扑回放'}
        </Button>

        {/* 保存布局与重置排版按钮 */}
        <Button
          type={hasUnsavedLayout ? 'primary' : 'default'}
          icon={<SaveOutlined />}
          onClick={handleSaveLayout}
          loading={savingLayout}
          style={hasUnsavedLayout ? { background: '#10b981', borderColor: '#10b981', color: '#fff' } : undefined}
          title="将当前节点坐标保存为全局基线，所有快照自动继承"
        >
          {hasUnsavedLayout ? '保存布局 *' : '保存布局'}
        </Button>
        <Button
          icon={<LayoutOutlined />}
          title="重置当前坐标并重新计算力导向布局"
          onClick={handleResetLayout}
        >
          重置排版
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

        {/* 回放模式顶部浮动指示条 */}
        {isPlayback && currentSnapshotItem && (
          <div
            style={{
              position: 'absolute',
              top: 16,
              left: '50%',
              transform: 'translateX(-50%)',
              zIndex: 30,
              background: 'rgba(15, 23, 42, 0.85)',
              backdropFilter: 'blur(12px)',
              border: '1px solid rgba(59, 130, 246, 0.4)',
              borderRadius: 24,
              padding: '6px 18px',
              display: 'flex',
              alignItems: 'center',
              gap: 12,
              boxShadow: '0 8px 24px rgba(0, 0, 0, 0.4)',
              fontSize: 13,
              color: '#f1f5f9',
            }}
          >
            <span
              style={{
                display: 'inline-block',
                width: 8,
                height: 8,
                borderRadius: '50%',
                background: '#38bdf8',
                boxShadow: '0 0 8px #38bdf8',
              }}
            />
            <span>
              回放时点:{' '}
              <strong style={{ color: '#60a5fa', fontFamily: 'monospace' }}>
                {dayjs(currentSnapshotItem.timestamp).format('YYYY-MM-DD HH:mm:ss')}
              </strong>
            </span>
            <Tag color="purple" style={{ margin: 0, fontSize: 11 }}>
              {currentSnapshotItem.snapshot_name}
            </Tag>
            <Button
              type="link"
              size="small"
              onClick={handleTogglePlayback}
              style={{ color: '#94a3b8', padding: 0 }}
            >
              返回实时
            </Button>
          </div>
        )}

        {/* 拓扑渲染画布 */}
        <TopologyGraph
          ref={graphRef}
          nodes={data.nodes}
          onNodeClick={setSelectedNode}
          showEdgeLabels={showEdgeLabels}
          topoMode={selectedType as TopoMode}
          onSegmentLists={handleSegmentLists}
          searchKeyword={searchKeyword}
          isPlayback={isPlayback}
          diffHighlight={diffHighlight}
          blastHighlight={blastHighlight}
          initialPositions={layoutPositions}
          onPositionsChange={() => setHasUnsavedLayout(true)}
        />

        {/* 底部时序播放控制器 */}
        {isPlayback && (
          <TopologyTimeline
            timeline={timeline}
            currentIndex={currentIdx}
            onIndexChange={handleIndexChange}
            isPlaying={isPlaying}
            onTogglePlay={() => setIsPlaying(!isPlaying)}
            speed={playbackSpeed}
            onSpeedChange={setPlaybackSpeed}
            events={timelineEvents}
            diffSummary={diffSummary}
            onExit={handleTogglePlayback}
          />
        )}
      </div>

      {/* 属性与配置抽屉 */}
      <Drawer
        title={
          selectedNode ? (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 4, minWidth: 0, paddingRight: 20 }}>
              <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                <span
                  style={{
                    fontSize: 15,
                    fontWeight: 600,
                    color: 'var(--text-primary)',
                    whiteSpace: 'nowrap',
                    flexShrink: 0,
                  }}
                >
                  {drawerTitle(selectedNode, selectedType)}
                </span>
                {Boolean(selectedNode.status) && (
                  <Tag
                    color={selectedNode.status === 'Up' ? 'success' : 'error'}
                    style={{ fontSize: 11, lineHeight: '18px', padding: '0 6px', margin: 0, flexShrink: 0 }}
                  >
                    {String(selectedNode.status)}
                  </Tag>
                )}
              </div>
              <Tooltip title={String(selectedNode.uri)} placement="bottomLeft">
                <Tag
                  color="cyan"
                  style={{
                    fontSize: 11,
                    lineHeight: '18px',
                    margin: 0,
                    fontFamily: 'monospace',
                    cursor: 'pointer',
                    display: 'inline-flex',
                    alignItems: 'center',
                    maxWidth: '100%',
                    overflow: 'hidden',
                  }}
                  onClick={() => {
                    if (selectedNode.uri) {
                      navigator.clipboard.writeText(String(selectedNode.uri));
                      message.success('已复制 URI 到剪贴板');
                    }
                  }}
                >
                  <span style={{
                    overflow: 'hidden',
                    textOverflow: 'ellipsis',
                    whiteSpace: 'nowrap',
                    display: 'block',
                  }}>
                    {(() => {
                      const uri = String(selectedNode.uri ?? '');
                      // 前缀保留（如 "link:", "device:"），中间内容截断
                      const colonIdx = uri.indexOf(':');
                      if (colonIdx === -1 || uri.length <= 48) return uri;
                      const prefix = uri.slice(0, colonIdx + 1);
                      const body = uri.slice(colonIdx + 1);
                      // body 超过 40 字符则两端保留
                      if (body.length <= 40) return uri;
                      const half = 18;
                      return `${prefix}${body.slice(0, half)}…${body.slice(-half)}`;
                    })()}
                  </span>
                  <span style={{ flexShrink: 0, marginLeft: 4, opacity: 0.6, fontSize: 10 }}>📋</span>
                </Tag>
              </Tooltip>
            </div>
          ) : (
            ''
          )
        }
        placement="right"
        open={!!selectedNode}
        onClose={() => {
          setSelectedNode(null);
          setTerminalOpen(false);
        }}
        extra={
          isDeviceNode && selectedNode ? (
            <Button
              type="primary"
              size="small"
              icon={<CodeOutlined />}
              onClick={() => setTerminalOpen(true)}
            >
              打开终端
            </Button>
          ) : null
        }
        width={isDeviceNode ? 620 : 520}
        zIndex={1000}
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
                  key: 'blast',
                  label: (
                    <span>
                      <FireOutlined style={{ color: '#ef4444' }} /> 爆炸半径
                    </span>
                  ),
                  children: (
                    <div style={{ padding: '16px 20px', height: 'calc(100vh - 120px)', overflowY: 'auto' }}>
                      <BlastRadiusPanel
                        nodeURI={selectedNode.uri as string}
                        nodeName={(selectedNode.name as string) || (selectedNode.hostname as string)}
                        snapshotName={
                          isPlayback && currentSnapshotItem
                            ? currentSnapshotItem.is_current
                              ? undefined
                              : currentSnapshotItem.snapshot_name
                            : undefined
                        }
                        onHighlightTopology={handleHighlightBlastRadius}
                        isHighlighted={isBlastHighlighted}
                      />
                    </div>
                  ),
                },
                {
                  key: 'config',
                  label: (
                    <span>
                      <FileTextOutlined /> 运行配置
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
                {
                  key: 'telemetry',
                  label: (
                    <span>
                      <ThunderboltOutlined style={{ color: '#06b6d4' }} /> 时序遥测
                    </span>
                  ),
                  children: (
                    <div style={{ padding: '16px 20px', height: 'calc(100vh - 120px)', overflowY: 'auto' }}>
                      <TelemetryMetricCard
                        target={
                          (selectedNode.name as string) ||
                          (selectedNode.hostname as string) ||
                          (selectedNode.uri as string)
                        }
                        targetType="device"
                      />
                    </div>
                  ),
                },
              ]}
            />
          ) : (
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
                      {/* 基础属性 */}
                      {displayProps(selectedNode).map(([key, value]) => (
                        <div className="property-row" key={key}>
                          <span className="property-key">{key}</span>
                          <span className="property-value">
                            {typeof value === 'object' ? JSON.stringify(value) : String(value ?? '')}
                          </span>
                        </div>
                      ))}

                      {/* SegmentList 详情 */}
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
                  ),
                },
                {
                  key: 'blast',
                  label: (
                    <span>
                      <FireOutlined style={{ color: '#ef4444' }} /> 爆炸半径
                    </span>
                  ),
                  children: (
                    <div style={{ padding: '16px 20px', height: 'calc(100vh - 120px)', overflowY: 'auto' }}>
                      <BlastRadiusPanel
                        nodeURI={selectedNode.uri as string}
                        nodeName={(selectedNode.name as string) || (selectedNode.hostname as string)}
                        snapshotName={
                          isPlayback && currentSnapshotItem
                            ? currentSnapshotItem.is_current
                              ? undefined
                              : currentSnapshotItem.snapshot_name
                            : undefined
                        }
                        onHighlightTopology={handleHighlightBlastRadius}
                        isHighlighted={isBlastHighlighted}
                      />
                    </div>
                  ),
                },
              ]}
            />
          ))}
      </Drawer>

      {isDeviceNode && selectedNode && (
        <WebSSHTerminalDrawer
          deviceUid={String(selectedNode.uri ?? selectedNode.name ?? selectedNode.hostname ?? '')}
          hostname={String(selectedNode.hostname ?? selectedNode.name ?? selectedNode.uri ?? '')}
          open={terminalOpen}
          onClose={() => setTerminalOpen(false)}
        />
      )}
    </div>
  );
}
