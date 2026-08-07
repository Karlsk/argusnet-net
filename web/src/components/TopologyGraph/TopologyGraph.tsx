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
  Network_Slice: '#84cc16',
};

const DEFAULT_COLOR = 'var(--text-tertiary)';

interface TopologyGraphProps {
  nodes: TopologyNode[];
  onNodeClick?: (node: TopologyNode | null) => void;
}

/**
 * 从 Neo4j 返回的节点数据中提取 Label
 * Neo4j 返回的 map 通常不包含显式 label 字段，
 * 这里尝试从 uri 或 _labels 属性中推断
 */
function extractLabel(node: TopologyNode): string {
  // 优先使用 _labels（如果后端返回了）
  if (Array.isArray(node._labels) && node._labels.length > 0) {
    return String(node._labels[0]);
  }
  // 从 uri 推断：如 "device:xxx" → "Device"
  const uri = node.uri as string;
  if (uri) {
    const prefix = uri.split(':')[0];
    return prefix.charAt(0).toUpperCase() + prefix.slice(1);
  }
  return 'Unknown';
}

/** 获取节点显示名称 */
function getNodeName(node: TopologyNode): string {
  return (
    (node.name as string) ||
    (node.hostname as string) ||
    (node.uri as string) ||
    'Unknown'
  );
}

/** 获取节点颜色 */
function getNodeColor(label: string): string {
  return LABEL_COLORS[label] || DEFAULT_COLOR;
}

/** 将后端数据转为 Cytoscape 元素 */
function buildElements(nodes: TopologyNode[]) {
  const cyNodes = nodes.map((node) => {
    const label = extractLabel(node);
    const id = (node.uri as string) || `node-${Math.random()}`;
    return {
      data: {
        id,
        label: getNodeName(node),
        nodeLabel: label,
        color: getNodeColor(label),
        raw: node,
      },
    };
  });

  // 从节点的关系字段推导边
  const cyEdges: { data: { id: string; source: string; target: string; label: string } }[] = [];
  const nodeIds = new Set(cyNodes.map((n) => n.data.id));

  nodes.forEach((node) => {
    const sourceId = node.uri as string;
    if (!sourceId) return;

    // 遍历所有属性，找到 uri 引用
    Object.entries(node).forEach(([key, value]) => {
      if (key.startsWith('_') || key === 'uri' || key === 'name') return;
      const targetUri = String(value);
      if (
        typeof value === 'string' &&
        targetUri.includes(':') &&
        nodeIds.has(targetUri) &&
        targetUri !== sourceId
      ) {
        cyEdges.push({
          data: {
            id: `${sourceId}->${targetUri}`,
            source: sourceId,
            target: targetUri,
            label: key,
          },
        });
      }
    });
  });

  return [...cyNodes, ...cyEdges];
}

export default function TopologyGraph({
  nodes,
  onNodeClick,
}: TopologyGraphProps) {
  const containerRef = useRef<HTMLDivElement>(null);
  const cyRef = useRef<Core | null>(null);

  const handleTap = useCallback(
    (e: EventObject) => {
      if (e.target === cyRef.current) {
        onNodeClick?.(null);
        return;
      }
      if (e.target.isNode()) {
        const raw = e.target.data('raw') as TopologyNode;
        onNodeClick?.(raw);
      }
    },
    [onNodeClick]
  );

  // 初始化 Cytoscape
  useEffect(() => {
    if (!containerRef.current) return;

    const cy = cytoscape({
      container: containerRef.current,
      elements: [],
      style: [
        {
          selector: 'node',
          style: {
            label: 'data(label)',
            'background-color': 'data(color)',
            color: 'var(--text-primary)',
            'text-valign': 'bottom',
            'text-halign': 'center',
            'font-size': '11px',
            'text-margin-y': 6,
            width: 36,
            height: 36,
            'border-width': 2,
            'border-color': 'data(color)',
            'border-opacity': 0.4,
            'text-outline-color': 'var(--bg-base)',
            'text-outline-width': 2,
            'overlay-padding': 4,
          },
        },
        {
          selector: 'node:selected',
          style: {
            'border-width': 3,
            'border-color': '#1677ff',
            'border-opacity': 1,
            width: 44,
            height: 44,
          },
        },
        {
          selector: 'edge',
          style: {
            width: 1.5,
            'line-color': 'rgba(255,255,255,0.15)',
            'target-arrow-color': 'rgba(255,255,255,0.25)',
            'target-arrow-shape': 'triangle',
            'arrow-scale': 0.7,
            'curve-style': 'bezier',
            label: 'data(label)',
            'font-size': '9px',
            color: 'rgba(255,255,255,0.35)',
            'text-rotation': 'autorotate',
            'text-outline-color': 'var(--bg-base)',
            'text-outline-width': 1.5,
          },
        },
        {
          selector: 'edge:selected',
          style: {
            'line-color': '#1677ff',
            'target-arrow-color': '#1677ff',
            width: 2.5,
          },
        },
      ],
      layout: { name: 'cose', animate: true, animationDuration: 800 },
      minZoom: 0.2,
      maxZoom: 5,
      wheelSensitivity: 0.3,
    });

    cyRef.current = cy;
    cy.on('tap', handleTap);

    return () => {
      cy.destroy();
      cyRef.current = null;
    };
  }, [handleTap]);

  // 数据更新时重新渲染
  useEffect(() => {
    const cy = cyRef.current;
    if (!cy) return;

    const elements = buildElements(nodes);
    cy.elements().remove();

    if (elements.length > 0) {
      cy.add(elements as cytoscape.ElementDefinition[]);
      cy.layout({
        name: 'cose',
        animate: true,
        animationDuration: 800,
        nodeRepulsion: () => 8000,
        idealEdgeLength: () => 120,
        gravity: 0.25,
        padding: 40,
      } as cytoscape.CoseLayoutOptions).run();
    }
  }, [nodes]);

  return (
    <div
      ref={containerRef}
      className="cytoscape-container"
      style={{ width: '100%', height: '100%', minHeight: 500 }}
    />
  );
}
