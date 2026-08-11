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

const DEFAULT_COLOR = '#6b7280';

interface TopologyGraphProps {
  nodes: TopologyNode[];
  onNodeClick?: (node: TopologyNode | null) => void;
  showEdgeLabels?: boolean;
}

/**
 * 从 Neo4j 返回的节点数据中提取 Label
 * Neo4j 返回的 map 通常不包含显式 label 字段，
 * 这里尝试从 uri 或 _labels 属性中推断
 */
function extractLabel(node: TopologyNode): string {
  if (!node) {
    return 'Unknown';
  }
  // 优先使用 _labels（如果后端返回了）
  if (Array.isArray(node._labels) && node._labels.length > 0) {
    // 第一优先：找在 LABEL_COLORS 中有明确定义的实体类型标签
    // （过滤掉 Resource / Service / Network 等通用基础标签，Neo4j 返回顺序不固定）
    const knownLabel = node._labels.find((l) => l in LABEL_COLORS);
    if (knownLabel) {
      return String(knownLabel);
    }
    // 第二优先：过滤掉已知通用标签，取第一个剩余标签
    const BASE_LABELS = new Set(['Resource', 'Service', 'Network']);
    const specificLabel = node._labels.find((l) => !BASE_LABELS.has(l));
    if (specificLabel) {
      return String(specificLabel);
    }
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
  if (!node) {
    return 'Unknown';
  }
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
function buildElements(nodes: TopologyNode[], defaultEdgeColor: string = '#9ca3af') {
  if (!Array.isArray(nodes)) return [];
  const validNodes = nodes.filter((n) => n !== null && n !== undefined);
  const cyNodes: any[] = [];
  const cyEdges: any[] = [];

  // 1. 生成实际展示的节点 (排除 Link 节点，因其代表连线关系)
  validNodes.forEach((node) => {
    const label = extractLabel(node);
    if (label === 'Link') {
      return;
    }

    const id = (node.uri as string) || `node-${Math.random()}`;
    const parent = label === 'Interface' && node.device_serial ? `device:${node.device_serial}` : undefined;

    cyNodes.push({
      data: {
        id,
        label: getNodeName(node),
        nodeLabel: label,
        color: getNodeColor(label),
        raw: node,
        parent,
      },
    });
  });

  const nodeIds = new Set(cyNodes.map((n) => n.data.id));

  // 2. 从关系字段和 Link 实体推导连线
  validNodes.forEach((node) => {
    const label = extractLabel(node);

    // 如果本身是 Link 链路类型实体，直接转换成连接两台 Device 节点的 Cytoscape Edge 连线
    if (label === 'Link') {
      const sourceId = `device:${node.source_node}`;
      const targetId = `device:${node.dest_node}`;

      // 仅当源和宿设备均存在于当前的节点集合中时才连接，防止出现悬空连线
      if (nodeIds.has(sourceId) && nodeIds.has(targetId)) {
        const edgeId = node.uri || `link-${node.link_id}`;
        cyEdges.push({
          data: {
            id: edgeId,
            source: sourceId,
            target: targetId,
            label: node.source_tp && node.dest_tp ? `${node.source_tp} -> ${node.dest_tp}` : (node.name || 'Link'),
            color: node.status === 'Down' ? '#ef4444' : '#10b981', // 依据链路运行状态（Up/Down）染成绿色/红色
            raw: node,
          },
        });
      }
      return;
    }

    // 针对其他逻辑节点（如 BGP、VPN）的属性 URI 扫描
    const sourceId = node.uri as string;
    if (!sourceId || !nodeIds.has(sourceId)) return;

    Object.entries(node).forEach(([key, value]) => {
      if (key.startsWith('_') || key === 'uri' || key === 'name') return;

      const addEdgeIfValid = (targetUri: string) => {
        if (
          targetUri &&
          targetUri.includes(':') &&
          nodeIds.has(targetUri) &&
          targetUri !== sourceId
        ) {
          const edgeId = `${sourceId}->${targetUri}`;
          const isDup = cyEdges.some((e) => e.data.id === edgeId);
          if (!isDup) {
            cyEdges.push({
              data: {
                id: edgeId,
                source: sourceId,
                target: targetUri,
                label: key,
                color: defaultEdgeColor,
              },
            });
          }
        }
      };

      if (typeof value === 'string') {
        addEdgeIfValid(value);
      } else if (Array.isArray(value)) {
        value.forEach((val) => {
          if (typeof val === 'string') {
            addEdgeIfValid(val);
          }
        });
      }
    });
  });

  return [...cyNodes, ...cyEdges];
}

export default function TopologyGraph({
  nodes,
  onNodeClick,
  showEdgeLabels = true,
}: TopologyGraphProps) {
  const containerRef = useRef<HTMLDivElement>(null);
  const cyRef = useRef<Core | null>(null);

  const handleTap = useCallback(
    (e: EventObject) => {
      if (
        e.target &&
        typeof e.target.isNode === 'function' &&
        (e.target.isNode() || e.target.isEdge())
      ) {
        const raw = e.target.data('raw') as TopologyNode;
        onNodeClick?.(raw);
      } else {
        onNodeClick?.(null);
      }
    },
    [onNodeClick]
  );

  // 初始化 Cytoscape
  useEffect(() => {
    if (!containerRef.current) return;

    // 动态获取 CSS 变量的实际颜色值（HTML5 Canvas 绘图引擎无法直接解析 'var(--xxx)' 字符串）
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
        {
          selector: 'node:childless',
          style: {
            width: 36,
            height: 36,
          },
        },
        {
          selector: 'node:parent',
          style: {
            'background-opacity': 0.08,
            'background-color': 'data(color)',
            'border-color': 'data(color)',
            'border-width': 2,
            'border-style': 'solid',
            label: 'data(label)',
            'text-valign': 'top',
            'text-halign': 'center',
            'text-margin-y': -8,
            'font-size': '12px',
            'font-weight': 'bold',
            'text-outline-color': bgBase,
            'text-outline-width': 2,
          },
        },
        {
          selector: 'node:child',
          style: {
            width: 14,
            height: 14,
            'border-width': 1.5,
            'text-margin-y': 4,
            'font-size': '8px',
          },
        },
        {
          selector: 'node[color]:selected',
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
        {
          selector: 'edge:selected',
          style: {
            'line-color': '#1677ff',
            'target-arrow-color': '#1677ff',
            width: 2.5,
          },
        },
      ],
      layout: { name: 'preset' },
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

    const bodyStyle = getComputedStyle(document.body);
    const textSecondary = bodyStyle.getPropertyValue('--text-secondary').trim() || '#9ca3af';
    const elements = buildElements(nodes, textSecondary);
    cy.elements().remove();

    if (elements.length > 0) {
      cy.add(elements as cytoscape.ElementDefinition[]);
      const nodeCount = cy.nodes().length;
      // 节点少时用 circle，多时用 concentric（按度数分层），都能保证节点均匀分散
      const useCircle = nodeCount <= 10;
      const layout = cy.layout(
        useCircle
          ? ({
              name: 'circle',
              animate: true,
              animationDuration: 800,
              padding: 80,
              radius: Math.max(200, nodeCount * 60),
              startAngle: (3 / 2) * Math.PI,
              clockwise: true,
              fit: true,
            } as any)
          : ({
              name: 'concentric',
              animate: true,
              animationDuration: 1000,
              padding: 80,
              // 按节点的连接度（边数）决定在哪个同心圆层
              concentric: (node: any) => node.degree(),
              levelWidth: () => 2,
              minNodeSpacing: 80,
              fit: true,
              clockwise: true,
              startAngle: (3 / 2) * Math.PI,
            } as any)
      );
      layout.on('layoutstop', () => {
        cy.fit(undefined, 60);
      });
      layout.run();
    }
  }, [nodes]);

  // 监听 showEdgeLabels 的变化，动态更改连线文本和背景的显示状态，避免图层重新排布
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
    <div
      ref={containerRef}
      className="cytoscape-container"
      style={{ width: '100%', height: '100%', minHeight: 500 }}
    />
  );
}
