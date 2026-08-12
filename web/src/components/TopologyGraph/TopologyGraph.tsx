import { useEffect, useRef, useCallback } from 'react';
import cytoscape from 'cytoscape';
import type { Core, EventObject } from 'cytoscape';
import type { TopologyNode } from '../../api/types';

/** 节点类型 → 颜色映射 */
const LABEL_COLORS: Record<string, string> = {
  Device: '#3b82f6',
  Interface: '#10b981',
  Link: '#f59e0b',
  ISIS: '#8b5cf6',
  BGP: '#ec4899',
  Alarm: '#ef4444',
  VPN: '#06b6d4',
  Tunnel: '#f97316',
  SegmentList: '#a78bfa',
  Network_Slice: '#84cc16',
};

const DEFAULT_COLOR = '#6b7280';

/** 视图模式 */
export type TopoMode = 'physical' | 'tunnel' | 'vpn';

export interface TopologyGraphProps {
  nodes: TopologyNode[];
  onNodeClick?: (node: TopologyNode | null) => void;
  showEdgeLabels?: boolean;
  topoMode?: TopoMode;
  /** 当解析出 SegmentList 数据时回传给父组件，key = tunnel_id */
  onSegmentLists?: (map: Map<string, TopologyNode[]>) => void;
}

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

  // 阶段 1：生成节点
  validNodes.forEach((node) => {
    const label = extractLabel(node);
    if (label === 'Link') return;
    if (label === 'Tunnel' && topoMode === 'tunnel') return;
    if (label === 'SegmentList') {
      if (segmentListMap) {
        const tid = (node.tunnel_id as string) || '';
        if (!segmentListMap.has(tid)) segmentListMap.set(tid, []);
        segmentListMap.get(tid)!.push(node);
      }
      return;
    }
    if (topoMode === 'vpn' && label !== 'VPN') return;
    const id = (node.uri as string) || `node-${Math.random()}`;
    cyNodes.push({
      data: {
        id,
        label: getNodeName(node),
        nodeLabel: label,
        color: getNodeColor(label),
        raw: node,
      },
    });
  });

  const nodeIds = new Set(cyNodes.map((n) => n.data.id));

  // 阶段 2：生成边
  validNodes.forEach((node) => {
    const label = extractLabel(node);

    // Link -> 物理拓扑边
    if (label === 'Link') {
      if (topoMode !== 'physical') return;
      const sourceId = `device:${node.source_node}`;
      const targetId = `device:${node.dest_node}`;
      if (nodeIds.has(sourceId) && nodeIds.has(targetId)) {
        cyEdges.push({
          data: {
            id: (node.uri as string) || `link-${node.link_id}`,
            source: sourceId,
            target: targetId,
            label:
              node.source_tp && node.dest_tp
                ? `${node.source_tp} -> ${node.dest_tp}`
                : (node.name as string) || 'Link',
            color: node.status === 'Down' ? '#ef4444' : '#10b981',
            raw: node,
            edgeType: 'link',
          },
        });
      }
      return;
    }

    // Tunnel -> 隧道拓扑边
    if (label === 'Tunnel' && topoMode === 'tunnel') {
      const sourceId = `device:${node.src_device}`;
      const targetId = `device:${node.dst_device}`;
      if (nodeIds.has(sourceId) && nodeIds.has(targetId)) {
        cyEdges.push({
          data: {
            id: (node.uri as string) || `tunnel-${node.tunnel_id}`,
            source: sourceId,
            target: targetId,
            label: (node.name as string) || (node.tunnel_id as string) || 'Tunnel',
            color: node.status === 'Down' ? '#ef4444' : '#10b981',
            raw: node,
            edgeType: 'tunnel',
          },
        });
      }
      return;
    }

    // VPN 视图：扫描属性 URI 推导关系边
    if (topoMode === 'vpn') {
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
    }
  });

  return [...cyNodes, ...cyEdges];
}

export default function TopologyGraph({
  nodes,
  onNodeClick,
  showEdgeLabels = true,
  topoMode = 'physical',
  onSegmentLists,
}: TopologyGraphProps) {
  const containerRef = useRef<HTMLDivElement>(null);
  const cyRef = useRef<Core | null>(null);

  const handleTap = useCallback(
    (e: EventObject) => {
      if (e.target && typeof e.target.isNode === 'function' && (e.target.isNode() || e.target.isEdge())) {
        const raw = e.target.data('raw') as TopologyNode;
        onNodeClick?.(raw);
      } else {
        onNodeClick?.(null);
      }
    },
    [onNodeClick],
  );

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
        {
          selector: 'node[color]',
          style: {
            label: 'data(label)',
            'background-color': 'data(color)',
            color: textPrimary,
            'text-valign': 'bottom',
            'text-halign': 'center',
            'font-size': '11px',
            'text-margin-y': 6,
            'border-width': 2,
            'border-color': 'data(color)',
            'border-opacity': 0.4,
            'text-outline-color': bgBase,
            'text-outline-width': 2,
            'overlay-padding': 4,
          },
        },
        { selector: 'node:childless', style: { width: 36, height: 36 } },
        {
          selector: 'node[color]:selected',
          style: { 'border-width': 3, 'border-color': '#1677ff', 'border-opacity': 1, width: 44, height: 44 },
        },
        {
          selector: 'edge[color]',
          style: {
            width: 2,
            'line-color': 'data(color)',
            'target-arrow-color': 'data(color)',
            'target-arrow-shape': 'triangle',
            'arrow-scale': 0.8,
            'curve-style': 'bezier',
            label: 'data(label)',
            'font-size': '10px',
            color: textPrimary,
            'text-background-color': bgBase,
            'text-background-opacity': 0.9,
            'text-background-padding': '3px',
            'text-background-shape': 'roundrectangle',
            'text-rotation': 'autorotate',
          },
        },
        {
          selector: 'edge:not([color])',
          style: {
            width: 1.5,
            'line-color': textSecondary,
            'target-arrow-color': textSecondary,
            'target-arrow-shape': 'triangle',
            'arrow-scale': 0.8,
            'curve-style': 'bezier',
            label: 'data(label)',
            'font-size': '10px',
            color: textPrimary,
            'text-background-color': bgBase,
            'text-background-opacity': 0.9,
            'text-background-padding': '3px',
            'text-background-shape': 'roundrectangle',
            'text-rotation': 'autorotate',
          },
        },
        { selector: 'edge:selected', style: { 'line-color': '#1677ff', 'target-arrow-color': '#1677ff', width: 3 } },
      ],
      layout: { name: 'preset' },
      minZoom: 0.2,
      maxZoom: 5,
      wheelSensitivity: 0.3,
    });

    cyRef.current = cy;
    cy.on('tap', handleTap);
    return () => { cy.destroy(); cyRef.current = null; };
  }, [handleTap]);

  useEffect(() => {
    const cy = cyRef.current;
    if (!cy) return;
    const bodyStyle = getComputedStyle(document.body);
    const textSecondary = bodyStyle.getPropertyValue('--text-secondary').trim() || '#9ca3af';
    const segMap = new Map<string, TopologyNode[]>();
    const elements = buildElements(nodes, textSecondary, topoMode, segMap);
    if (onSegmentLists) onSegmentLists(segMap);
    cy.elements().remove();
    if (elements.length > 0) {
      cy.add(elements as cytoscape.ElementDefinition[]);
      const nodeCount = cy.nodes().length;
      const useCircle = nodeCount <= 10;
      const layout = cy.layout(
        useCircle
          ? ({ name: 'circle', animate: true, animationDuration: 800, padding: 80, radius: Math.max(200, nodeCount * 60), startAngle: (3 / 2) * Math.PI, clockwise: true, fit: true } as any)
          : ({ name: 'concentric', animate: true, animationDuration: 1000, padding: 80, concentric: (node: any) => node.degree(), levelWidth: () => 2, minNodeSpacing: 80, fit: true, clockwise: true, startAngle: (3 / 2) * Math.PI } as any),
      );
      layout.on('layoutstop', () => cy.fit(undefined, 60));
      layout.run();
    }
  }, [nodes, topoMode, onSegmentLists]);

  useEffect(() => {
    const cy = cyRef.current;
    if (!cy) return;
    cy.style()
      .selector('edge')
      .style('label', showEdgeLabels ? 'data(label)' : '')
      .style('text-background-opacity', showEdgeLabels ? 0.9 : 0)
      .update();
  }, [showEdgeLabels, nodes]);

  return (
    <div ref={containerRef} className="cytoscape-container" style={{ width: '100%', height: '100%', minHeight: 500 }} />
  );
}
