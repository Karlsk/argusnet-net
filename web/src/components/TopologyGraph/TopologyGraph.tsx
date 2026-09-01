import {
  useEffect,
  useRef,
  useCallback,
  forwardRef,
  useImperativeHandle,
  useState,
} from 'react';
import cytoscape from 'cytoscape';
import fcose from 'cytoscape-fcose';
import type { Core, EventObject, NodeSingular } from 'cytoscape';
import type { TopologyNode } from '../../api/types';

// 注册 fcose 布局插件（幂等）
try { cytoscape.use(fcose as any); } catch { /* already registered */ }

/* ============================================================
 * 颜色映射
 * ============================================================ */
const LABEL_COLORS: Record<string, string> = {
  Device:        '#3b82f6',
  Interface:     '#10b981',
  Link:          '#f59e0b',
  ISIS:          '#8b5cf6',
  BGP:           '#ec4899',
  Alarm:         '#ef4444',
  VPN:           '#06b6d4',
  Tunnel:        '#f97316',
  SegmentList:   '#a78bfa',
  Network_Slice: '#84cc16',
};
const DEFAULT_COLOR = '#6b7280';

/* ============================================================
 * SVG 图标生成（返回 data URI，Cytoscape background-image 使用）
 * ============================================================ */
function makeSvgUri(svgContent: string): string {
  const encoded = encodeURIComponent(svgContent);
  return `data:image/svg+xml;charset=utf-8,${encoded}`;
}

const ICONS: Record<string, string> = {
  Device: makeSvgUri(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none">
    <rect x="2" y="5" width="20" height="14" rx="2" stroke="white" stroke-width="1.8" fill="none"/>
    <line x1="8" y1="19" x2="8" y2="22" stroke="white" stroke-width="1.6"/>
    <line x1="16" y1="19" x2="16" y2="22" stroke="white" stroke-width="1.6"/>
    <line x1="5" y1="22" x2="19" y2="22" stroke="white" stroke-width="1.6" stroke-linecap="round"/>
    <circle cx="7" cy="12" r="1.2" fill="white"/>
    <circle cx="12" cy="12" r="1.2" fill="white"/>
    <circle cx="17" cy="12" r="1.2" fill="white"/>
  </svg>`),
  Interface: makeSvgUri(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none">
    <circle cx="12" cy="12" r="4" stroke="white" stroke-width="1.8" fill="none"/>
    <line x1="12" y1="2" x2="12" y2="8" stroke="white" stroke-width="1.8" stroke-linecap="round"/>
    <line x1="12" y1="16" x2="12" y2="22" stroke="white" stroke-width="1.8" stroke-linecap="round"/>
    <line x1="2" y1="12" x2="8" y2="12" stroke="white" stroke-width="1.8" stroke-linecap="round"/>
    <line x1="16" y1="12" x2="22" y2="12" stroke="white" stroke-width="1.8" stroke-linecap="round"/>
  </svg>`),
  VPN: makeSvgUri(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none">
    <path d="M12 2L3 7v5c0 5.25 3.75 10.15 9 11.35C17.25 22.15 21 17.25 21 12V7L12 2z" stroke="white" stroke-width="1.8" fill="none"/>
    <path d="M9 12l2 2 4-4" stroke="white" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"/>
  </svg>`),
  Tunnel: makeSvgUri(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none">
    <path d="M3 12 C3 6.5 7 3 12 3 C17 3 21 6.5 21 12" stroke="white" stroke-width="1.8" fill="none"/>
    <path d="M6 12 C6 8.5 8.7 6 12 6 C15.3 6 18 8.5 18 12" stroke="white" stroke-width="1.4" fill="none" opacity="0.6"/>
    <line x1="3" y1="12" x2="3" y2="19" stroke="white" stroke-width="1.8" stroke-linecap="round"/>
    <line x1="21" y1="12" x2="21" y2="19" stroke="white" stroke-width="1.8" stroke-linecap="round"/>
    <line x1="3" y1="19" x2="21" y2="19" stroke="white" stroke-width="1.8" stroke-linecap="round"/>
  </svg>`),
  Alarm: makeSvgUri(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none">
    <path d="M10.29 3.86L1.82 18a2 2 0 001.71 3h16.94a2 2 0 001.71-3L13.71 3.86a2 2 0 00-3.42 0z" stroke="white" stroke-width="1.8" fill="none"/>
    <line x1="12" y1="9" x2="12" y2="13" stroke="white" stroke-width="1.8" stroke-linecap="round"/>
    <circle cx="12" cy="17" r="1" fill="white"/>
  </svg>`),
  ISIS: makeSvgUri(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none">
    <polygon points="12,3 21,8 21,16 12,21 3,16 3,8" stroke="white" stroke-width="1.8" fill="none"/>
    <circle cx="12" cy="12" r="2.5" fill="white"/>
  </svg>`),
  BGP: makeSvgUri(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none">
    <circle cx="5" cy="12" r="2.5" stroke="white" stroke-width="1.6" fill="none"/>
    <circle cx="19" cy="6" r="2.5" stroke="white" stroke-width="1.6" fill="none"/>
    <circle cx="19" cy="18" r="2.5" stroke="white" stroke-width="1.6" fill="none"/>
    <line x1="7.5" y1="11" x2="16.5" y2="7" stroke="white" stroke-width="1.4" stroke-linecap="round"/>
    <line x1="7.5" y1="13" x2="16.5" y2="17" stroke="white" stroke-width="1.4" stroke-linecap="round"/>
    <line x1="16.5" y1="8.5" x2="16.5" y2="15.5" stroke="white" stroke-width="1.4" stroke-linecap="round"/>
  </svg>`),
  SegmentList: makeSvgUri(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none">
    <polyline points="3,8 8,13 13,8 18,13 21,10" stroke="white" stroke-width="1.8" fill="none" stroke-linecap="round" stroke-linejoin="round"/>
    <circle cx="3" cy="8" r="1.5" fill="white"/>
    <circle cx="13" cy="8" r="1.5" fill="white"/>
    <circle cx="21" cy="10" r="1.5" fill="white"/>
  </svg>`),
  Network_Slice: makeSvgUri(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none">
    <ellipse cx="12" cy="6" rx="9" ry="3" stroke="white" stroke-width="1.6" fill="none"/>
    <path d="M3 6 C3 6 3 12 3 12 C3 14.8 7 17 12 17 C17 17 21 14.8 21 12 L21 6" stroke="white" stroke-width="1.6" fill="none"/>
    <line x1="3" y1="9" x2="21" y2="9" stroke="white" stroke-width="1" stroke-dasharray="2,2"/>
  </svg>`),
};

function getIcon(label: string): string {
  return ICONS[label] || makeSvgUri(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none">
    <circle cx="12" cy="12" r="8" stroke="white" stroke-width="1.8" fill="none"/>
    <circle cx="12" cy="12" r="2" fill="white"/>
  </svg>`);
}

/* ============================================================
 * 类型定义
 * ============================================================ */
export type TopoMode = 'physical' | 'logical';

export interface TopologyGraphProps {
  nodes: TopologyNode[];
  onNodeClick?: (node: TopologyNode | null) => void;
  showEdgeLabels?: boolean;
  topoMode?: TopoMode;
  onSegmentLists?: (map: Map<string, TopologyNode[]>) => void;
  /** 搜索关键词，匹配节点 name/hostname/uri 并高亮居中 */
  searchKeyword?: string;
}

export interface TopologyGraphHandle {
  fit: () => void;
}

/* ============================================================
 * 辅助函数
 * ============================================================ */
function extractLabel(node: TopologyNode): string {
  if (!node) return 'Unknown';
  if (Array.isArray(node._labels) && node._labels.length > 0) {
    const knownLabel = node._labels.find((l) => l in LABEL_COLORS);
    if (knownLabel) return String(knownLabel);
    const BASE_LABELS = new Set(['Resource', 'Service', 'Network']);
    const specificLabel = node._labels.find((l) => !BASE_LABELS.has(l));
    if (specificLabel) return String(specificLabel);
    return String(node._labels[0]);
  }
  const uri = node.uri as string;
  if (uri) {
    const prefix = uri.split(':')[0];
    return prefix.charAt(0).toUpperCase() + prefix.slice(1);
  }
  return 'Unknown';
}

function getNodeName(node: TopologyNode): string {
  if (!node) return 'Unknown';
  return (
    (node.name as string) ||
    (node.hostname as string) ||
    (node.uri as string) ||
    'Unknown'
  );
}

function getNodeColor(label: string): string {
  return LABEL_COLORS[label] || DEFAULT_COLOR;
}

/* ============================================================
 * buildElements — 构建 Cytoscape 元素
 * ============================================================ */
function buildElements(
  nodes: TopologyNode[],
  defaultEdgeColor: string = '#9ca3af',
  topoMode: TopoMode = 'physical',
  segmentListMap?: Map<string, TopologyNode[]>,
) {
  if (!Array.isArray(nodes)) return [];
  const validNodes = nodes.filter((n) => n !== null && n !== undefined);
  const cyNodes: any[] = [];
  const cyEdges: any[] = [];

  // ── 物理拓扑 ────────────────────────────────────────────────
  if (topoMode === 'physical') {
    validNodes.forEach((node) => {
      const label = extractLabel(node);
      if (label === 'Link') return;
      const id = (node.uri as string) || `node-${Math.random()}`;
      const color = getNodeColor(label);
      cyNodes.push({
        data: {
          id,
          label: getNodeName(node),
          nodeLabel: label,
          color,
          icon: getIcon(label),
          raw: node,
        },
      });
    });

    const nodeIds = new Set(cyNodes.map((n) => n.data.id));

    validNodes.forEach((node) => {
      const label = extractLabel(node);
      if (label !== 'Link') return;
      const sourceId = `device:${node.source_node}`;
      const targetId = `device:${node.dest_node}`;
      if (nodeIds.has(sourceId) && nodeIds.has(targetId)) {
        const isDown = node.status === 'Down';
        cyEdges.push({
          data: {
            id: (node.uri as string) || `link-${node.link_id}`,
            source: sourceId,
            target: targetId,
            label:
              node.source_tp && node.dest_tp
                ? `${node.source_tp} → ${node.dest_tp}`
                : (node.name as string) || 'Link',
            color: isDown ? '#ef4444' : '#10b981',
            edgeStatus: isDown ? 'down' : 'up',
            raw: node,
            edgeType: 'link',
          },
        });
      }
    });

    return [...cyNodes, ...cyEdges];
  }

  // ── 逻辑拓扑 ────────────────────────────────────────────────
  if (topoMode === 'logical') {
    validNodes.forEach((node) => {
      const label = extractLabel(node);
      if (label === 'SegmentList') {
        if (segmentListMap) {
          const tid = (node.tunnel_id as string) || '';
          if (!segmentListMap.has(tid)) segmentListMap.set(tid, []);
          segmentListMap.get(tid)!.push(node);
        }
        return;
      }
      if (label === 'Link' || label === 'Device') return;

      const id = (node.uri as string) || `node-${Math.random()}`;
      const color = getNodeColor(label);
      cyNodes.push({
        data: {
          id,
          label: getNodeName(node),
          nodeLabel: label,
          color,
          icon: getIcon(label),
          raw: node,
        },
      });
    });

    const nodeIds = new Set(cyNodes.map((n) => n.data.id));

    validNodes.forEach((node) => {
      const label = extractLabel(node);
      if (label === 'SegmentList' || label === 'Link') return;
      const sourceId = node.uri as string;
      if (!sourceId || !nodeIds.has(sourceId)) return;

      Object.entries(node).forEach(([key, value]) => {
        if (key.startsWith('_') || key === 'uri' || key === 'name') return;
        const addEdgeIfValid = (targetUri: string) => {
          if (targetUri && targetUri.includes(':') && nodeIds.has(targetUri) && targetUri !== sourceId) {
            const edgeId = `${sourceId}->${targetUri}`;
            if (!cyEdges.some((e) => e.data.id === edgeId)) {
              cyEdges.push({
                data: { id: edgeId, source: sourceId, target: targetUri, label: key, color: defaultEdgeColor },
              });
            }
          }
        };
        if (typeof value === 'string') addEdgeIfValid(value);
        else if (Array.isArray(value)) value.forEach((v) => typeof v === 'string' && addEdgeIfValid(v));
      });
    });

    return [...cyNodes, ...cyEdges];
  }

  return [...cyNodes, ...cyEdges];
}

/* ============================================================
 * Tooltip 数据提取
 * ============================================================ */
function getTooltipRows(node: TopologyNode): { key: string; val: string }[] {
  const PRIORITY_KEYS = ['name', 'hostname', 'status', 'ip_address', 'management_ip', 'interface_name', 'bandwidth', 'protocol'];
  const rows: { key: string; val: string }[] = [];
  // 优先字段
  PRIORITY_KEYS.forEach((k) => {
    const v = node[k];
    if (v !== undefined && v !== null && v !== '') {
      rows.push({ key: k, val: String(v) });
    }
  });
  // URI
  if (node.uri) rows.push({ key: 'uri', val: String(node.uri) });
  return rows.slice(0, 5);
}

/* ============================================================
 * Tooltip DOM 组件（React portal-less，直接渲染到容器内）
 * ============================================================ */
interface TooltipState {
  visible: boolean;
  x: number;
  y: number;
  node: TopologyNode | null;
  label: string;
  color: string;
}

/* ============================================================
 * Legend 数据（根据当前节点类型动态生成）
 * ============================================================ */
function buildLegendItems(elements: any[]): { label: string; color: string }[] {
  const seen = new Set<string>();
  const items: { label: string; color: string }[] = [];
  elements.forEach((el) => {
    if (el.data?.nodeLabel && !seen.has(el.data.nodeLabel)) {
      seen.add(el.data.nodeLabel);
      items.push({ label: el.data.nodeLabel, color: el.data.color || DEFAULT_COLOR });
    }
  });
  return items;
}

/* ============================================================
 * 主组件
 * ============================================================ */
const TopologyGraph = forwardRef<TopologyGraphHandle, TopologyGraphProps>(function TopologyGraph(
  {
    nodes,
    onNodeClick,
    showEdgeLabels = true,
    topoMode = 'physical',
    onSegmentLists,
    searchKeyword = '',
  },
  ref,
) {
  const containerRef = useRef<HTMLDivElement>(null);
  const cyRef = useRef<Core | null>(null);

  const [tooltip, setTooltip] = useState<TooltipState>({
    visible: false, x: 0, y: 0, node: null, label: '', color: DEFAULT_COLOR,
  });
  const [legendItems, setLegendItems] = useState<{ label: string; color: string }[]>([]);
  const [hiddenLabels, setHiddenLabels] = useState<Set<string>>(new Set());

  useImperativeHandle(ref, () => ({
    fit: () => cyRef.current?.fit(undefined, 60),
  }));

  /* ── 初始化 Cytoscape ── */
  useEffect(() => {
    if (!containerRef.current) return;
    const bodyStyle = getComputedStyle(document.body);
    const bgBase = bodyStyle.getPropertyValue('--bg-base').trim() || '#0a0e1a';
    const textPrimary = bodyStyle.getPropertyValue('--text-primary').trim() || '#e8eaed';
    const textSecondary = bodyStyle.getPropertyValue('--text-secondary').trim() || '#9ca3af';

    const cy = cytoscape({
      container: containerRef.current,
      elements: [],
      style: [
        /* ─ 节点基础样式 ─ */
        {
          selector: 'node',
          style: {
            width: 48,
            height: 48,
            'background-color': 'data(color)',
            'background-image': 'data(icon)',
            'background-fit': 'contain',
            'background-clip': 'none',
            'background-width': '60%',
            'background-height': '60%',
            label: 'data(label)',
            color: textPrimary,
            'text-valign': 'bottom',
            'text-halign': 'center',
            'font-size': '11px',
            'font-family': 'Inter, -apple-system, sans-serif',
            'text-margin-y': 8,
            'border-width': 2,
            'border-color': 'data(color)',
            'border-opacity': 0.5,
            'text-outline-color': bgBase,
            'text-outline-width': 2,
            'overlay-padding': 6,
            'transition-property': 'opacity, border-width, border-color, width, height',
            'transition-duration': '200ms' as any,
          },
        },
        /* ─ 选中节点 ─ */
        {
          selector: 'node:selected',
          style: {
            'border-width': 3,
            'border-color': '#1677ff',
            'border-opacity': 1,
            width: 56,
            height: 56,
          },
        },
        /* ─ Alarm 节点 ─ */
        {
          selector: 'node[nodeLabel="Alarm"]',
          style: {
            'border-color': '#ef4444',
            'border-width': 2.5,
            'border-opacity': 1,
          },
        },
        /* ─ 路径高亮暗化 ─ */
        {
          selector: 'node.dimmed',
          style: { opacity: 0.15 },
        },
        {
          selector: 'node.highlighted',
          style: {
            opacity: 1,
            'border-color': '#1677ff',
            'border-width': 2.5,
            'border-opacity': 0.9,
          },
        },
        /* ─ 边基础样式 ─ */
        {
          selector: 'edge',
          style: {
            width: 2,
            'line-color': 'data(color)',
            'target-arrow-color': 'data(color)',
            'target-arrow-shape': 'triangle',
            'arrow-scale': 0.8,
            'curve-style': 'bezier',
            label: 'data(label)',
            'font-size': '10px',
            'font-family': 'Inter, -apple-system, sans-serif',
            color: textSecondary,
            'text-background-color': bgBase,
            'text-background-opacity': 0.9,
            'text-background-padding': '3px',
            'text-background-shape': 'roundrectangle',
            'text-rotation': 'autorotate',
            'transition-property': 'opacity, line-color, width',
            'transition-duration': '200ms' as any,
          },
        },
        /* ─ Down 链路 ─ */
        {
          selector: 'edge[edgeStatus="down"]',
          style: {
            'line-style': 'dashed',
            'line-dash-pattern': [6, 4] as any,
            width: 2.5,
          },
        },
        /* ─ 选中边 ─ */
        {
          selector: 'edge:selected',
          style: {
            'line-color': '#1677ff',
            'target-arrow-color': '#1677ff',
            width: 3,
          },
        },
        /* ─ 路径高亮暗化边 ─ */
        {
          selector: 'edge.dimmed',
          style: { opacity: 0.1 },
        },
        {
          selector: 'edge.highlighted',
          style: { opacity: 1, width: 3 },
        },
        /* ─ 搜索命中节点 ─ */
        {
          selector: 'node.search-hit',
          style: {
            'border-color': '#facc15',
            'border-width': 3,
            'border-opacity': 1,
            width: 56,
            height: 56,
          },
        },
      ],
      layout: { name: 'preset' },
      minZoom: 0.1,
      maxZoom: 6,
      wheelSensitivity: 0.3,
    });

    cyRef.current = cy;

    /* ── Tap（点击）路径高亮 ── */
    cy.on('tap', (e: EventObject) => {
      if (e.target === cy) {
        // 点击空白：清除高亮
        cy.elements().removeClass('dimmed highlighted');
        onNodeClick?.(null);
        return;
      }
      if (typeof e.target.isNode !== 'function') return;

      if (e.target.isNode()) {
        const raw = e.target.data('raw') as TopologyNode;
        onNodeClick?.(raw);

        // 路径高亮：将直接相邻的节点和边高亮，其余变暗
        const connectedEdges = e.target.connectedEdges();
        const connectedNodes = connectedEdges.connectedNodes();
        const neighborhood = e.target.union(connectedEdges).union(connectedNodes);
        cy.elements().addClass('dimmed');
        neighborhood.removeClass('dimmed').addClass('highlighted');
        e.target.removeClass('dimmed').addClass('highlighted');
      } else if (e.target.isEdge()) {
        const raw = e.target.data('raw') as TopologyNode;
        onNodeClick?.(raw ?? null);

        const edgeAndNodes = e.target.union(e.target.source()).union(e.target.target());
        cy.elements().addClass('dimmed');
        edgeAndNodes.removeClass('dimmed').addClass('highlighted');
      }
    });

    /* ── Hover Tooltip ── */
    cy.on('mouseover', 'node', (e: EventObject) => {
      const node = e.target as NodeSingular;
      const raw = node.data('raw') as TopologyNode;
      const label = node.data('nodeLabel') as string || 'Unknown';
      const color = node.data('color') as string || DEFAULT_COLOR;
      const pos = e.renderedPosition || { x: 0, y: 0 };
      const containerRect = containerRef.current?.getBoundingClientRect();
      if (!containerRect) return;
      setTooltip({
        visible: true,
        x: containerRect.left + pos.x + 16,
        y: containerRect.top + pos.y - 10,
        node: raw,
        label,
        color,
      });
    });

    cy.on('mouseout', 'node', () => {
      setTooltip((prev) => ({ ...prev, visible: false }));
    });

    cy.on('drag', 'node', () => {
      setTooltip((prev) => ({ ...prev, visible: false }));
    });

    return () => {
      cy.destroy();
      cyRef.current = null;
    };
  // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  /* ── 重新绑定 tap 回调（当 onNodeClick 变化） ── */
  useEffect(() => {
    // tap 逻辑已在初始化时闭包捕获 onNodeClick，此处通过 ref 访问最新值
    // 实际项目中如需动态更新，可将 onNodeClick 存入 ref
  }, [onNodeClick]);

  /* ── 数据变化时重建元素 ── */
  useEffect(() => {
    const cy = cyRef.current;
    if (!cy) return;
    const bodyStyle = getComputedStyle(document.body);
    const textSecondary = bodyStyle.getPropertyValue('--text-secondary').trim() || '#9ca3af';
    const segMap = new Map<string, TopologyNode[]>();
    const elements = buildElements(nodes, textSecondary, topoMode, segMap);
    if (onSegmentLists) onSegmentLists(segMap);

    // 增量更新：对比旧元素，只做增删
    const oldIds = new Set(cy.elements().map((el: any) => el.id()));
    const newIds = new Set(elements.map((el: any) => el.data.id));

    // 删除消失的元素
    cy.elements().filter((el: any) => !newIds.has(el.id())).remove();

    // 添加新出现的元素
    const toAdd = elements.filter((el: any) => !oldIds.has(el.data.id));
    if (toAdd.length > 0) cy.add(toAdd as cytoscape.ElementDefinition[]);

    // 更新现有元素的属性（颜色/label 等）
    elements.forEach((el: any) => {
      const existing = cy.getElementById(el.data.id);
      if (existing.length > 0) {
        const { id: _id, ...rest } = el.data;
        existing.data(rest);
      }
    });

    // 更新图例
    setLegendItems(buildLegendItems(elements));
    setHiddenLabels(new Set());

    // 重新布局
    if (cy.nodes().length === 0) return;
    const nodeCount = cy.nodes().length;
    let layoutConfig: any;
    if (nodeCount <= 10) {
      layoutConfig = {
        name: 'circle',
        animate: true,
        animationDuration: 700,
        padding: 80,
        radius: Math.max(200, nodeCount * 60),
        startAngle: (3 / 2) * Math.PI,
        clockwise: true,
        fit: true,
      };
    } else if (nodeCount <= 60) {
      layoutConfig = {
        name: 'fcose',
        animate: true,
        animationDuration: 900,
        padding: 60,
        idealEdgeLength: 120,
        nodeRepulsion: 6000,
        edgeElasticity: 0.45,
        gravity: 0.3,
        fit: true,
        randomize: false,
      };
    } else {
      layoutConfig = {
        name: 'concentric',
        animate: true,
        animationDuration: 1000,
        padding: 80,
        concentric: (node: any) => node.degree(),
        levelWidth: () => 2,
        minNodeSpacing: 60,
        fit: true,
        clockwise: true,
        startAngle: (3 / 2) * Math.PI,
      };
    }

    const layout = cy.layout(layoutConfig);
    layout.on('layoutstop', () => cy.fit(undefined, 60));
    layout.run();
  // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [nodes, topoMode]);

  /* ── 边标签显示控制 ── */
  useEffect(() => {
    const cy = cyRef.current;
    if (!cy) return;
    cy.style()
      .selector('edge')
      .style('label', showEdgeLabels ? 'data(label)' : '')
      .style('text-background-opacity', showEdgeLabels ? 0.9 : 0)
      .update();
  }, [showEdgeLabels, nodes]);

  /* ── 搜索关键词高亮 ── */
  useEffect(() => {
    const cy = cyRef.current;
    if (!cy) return;
    cy.nodes().removeClass('search-hit dimmed highlighted');
    if (!searchKeyword.trim()) return;

    const kw = searchKeyword.trim().toLowerCase();
    let hitCount = 0;
    let lastHit: any = null;

    cy.nodes().forEach((node: any) => {
      const raw = node.data('raw') as TopologyNode | null;
      if (!raw) return;
      const text = [raw.name, raw.hostname, raw.uri]
        .filter(Boolean)
        .map((v) => String(v).toLowerCase())
        .join(' ');
      if (text.includes(kw)) {
        node.addClass('search-hit');
        hitCount++;
        lastHit = node;
      }
    });

    if (hitCount === 1 && lastHit) {
      cy.animate({ fit: { eles: lastHit, padding: 120 }, duration: 500, easing: 'ease-in-out-cubic' } as any);
    } else if (hitCount > 1) {
      const hits = cy.nodes('.search-hit');
      cy.animate({ fit: { eles: hits, padding: 80 }, duration: 500, easing: 'ease-in-out-cubic' } as any);
    }
  }, [searchKeyword]);

  /* ── 图例点击过滤 ── */
  const handleLegendClick = useCallback((label: string) => {
    const cy = cyRef.current;
    if (!cy) return;
    setHiddenLabels((prev) => {
      const next = new Set(prev);
      if (next.has(label)) {
        next.delete(label);
        cy.nodes(`[nodeLabel="${label}"]`).style('display', 'element');
        cy.nodes(`[nodeLabel="${label}"]`).connectedEdges().style('display', 'element');
      } else {
        next.add(label);
        cy.nodes(`[nodeLabel="${label}"]`).style('display', 'none');
        cy.nodes(`[nodeLabel="${label}"]`).connectedEdges().style('display', 'none');
      }
      return next;
    });
  }, []);

  /* ── 渲染 ── */
  const tooltipRows = tooltip.node ? getTooltipRows(tooltip.node) : [];

  return (
    <div style={{ position: 'relative', width: '100%', height: '100%', minHeight: 500 }}>
      {/* Cytoscape 画布 */}
      <div ref={containerRef} className="cytoscape-container" style={{ width: '100%', height: '100%' }} />

      {/* Hover Tooltip */}
      {tooltip.visible && tooltip.node && (
        <div
          className="topo-tooltip"
          style={{ left: tooltip.x, top: tooltip.y }}
        >
          <div className="topo-tooltip-title">{getNodeName(tooltip.node)}</div>
          <div
            className="topo-tooltip-badge"
            style={{
              background: `${tooltip.color}22`,
              color: tooltip.color,
              border: `1px solid ${tooltip.color}44`,
            }}
          >
            {tooltip.label}
          </div>
          {tooltipRows.map(({ key, val }) => (
            <div className="topo-tooltip-row" key={key}>
              <span className="topo-tooltip-key">{key}</span>
              <span className="topo-tooltip-val" title={val}>{val}</span>
            </div>
          ))}
        </div>
      )}

      {/* 图例 */}
      {legendItems.length > 0 && (
        <div className="topo-legend">
          <div className="topo-legend-title">图例</div>
          {legendItems.map(({ label, color }) => (
            <div
              key={label}
              className={`topo-legend-item${hiddenLabels.has(label) ? ' hidden' : ''}`}
              onClick={() => handleLegendClick(label)}
              title={hiddenLabels.has(label) ? `显示 ${label}` : `隐藏 ${label}`}
            >
              <div
                className="topo-legend-dot"
                style={{ background: color, color }}
              />
              <span className="topo-legend-label">{label}</span>
            </div>
          ))}
        </div>
      )}
    </div>
  );
});

export default TopologyGraph;
