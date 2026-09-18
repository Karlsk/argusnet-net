import React, { useEffect, useRef, useState, useMemo, useCallback } from 'react';
import { PlusOutlined, MinusOutlined, SyncOutlined } from '@ant-design/icons';
import type { TopologyNode } from '../../../api/types';

// ==================== 类型定义 ====================

interface MapDeviceItem {
  id: string;
  name: string;
  uri: string;
  lat: number;
  lng: number;
  deviceType: 'router' | 'switch' | 'firewall' | 'server' | 'default';
  status: 'normal' | 'warn' | 'error';
  ip?: string;
  vendor?: string;
  model?: string;
  rawNode?: TopologyNode;
  px?: number;
  py?: number;
}

interface MapArcItem {
  id: string;
  fromLat: number;
  fromLng: number;
  toLat: number;
  toLng: number;
  status: 'normal' | 'warn' | 'error';
  fromDevId: string;
  toDevId: string;
  x1: number;
  y1: number;
  x2: number;
  y2: number;
  cpx: number;
  cpy: number;
}

interface NetworkMap2DProps {
  nodes?: TopologyNode[];
  onSelectNode?: (node: TopologyNode) => void;
}

interface GeoFeature {
  type: string;
  properties: { name: string; adcode: number };
  geometry: {
    type: 'Polygon' | 'MultiPolygon';
    coordinates: number[][][] | number[][][][];
  };
}

interface GeoCollection {
  type: string;
  features: GeoFeature[];
}

// ==================== 战略网络枢纽地理坐标 ====================

interface StrategicHub {
  key: string;
  name: string;
  aliases: string[];
  lat: number;
  lng: number;
}

const STRATEGIC_HUBS: StrategicHub[] = [
  { key: 'PEK', name: '北京', aliases: ['PEK', 'BJ', 'BEIJING', '北京'], lat: 39.9, lng: 116.4 },
  { key: 'TSN', name: '天津', aliases: ['TSN', 'TIANJIN', '天津'], lat: 39.1, lng: 117.2 },
  { key: 'HET', name: '呼和浩特', aliases: ['HET', 'HOHHOT', '呼市', '呼和浩特'], lat: 40.8, lng: 111.7 },
  { key: 'SHA', name: '上海', aliases: ['SHA', 'SHANGHAI', '上海'], lat: 31.2, lng: 121.5 },
  { key: 'NKG', name: '南京', aliases: ['NKG', 'NANJING', '南京'], lat: 32.0, lng: 118.8 },
  { key: 'HGH', name: '杭州', aliases: ['HGH', 'HANGZHOU', '杭州'], lat: 30.2, lng: 120.2 },
  { key: 'TNA', name: '济南', aliases: ['TNA', 'JINAN', '济南', '青岛', 'TAO'], lat: 36.6, lng: 117.0 },
  { key: 'CAN', name: '广州', aliases: ['CAN', 'GZ', 'GUANGZHOU', '广州'], lat: 23.1, lng: 113.3 },
  { key: 'SZX', name: '深圳', aliases: ['SZX', 'SHENZHEN', '深圳'], lat: 22.5, lng: 114.1 },
  { key: 'HAK', name: '海口', aliases: ['HAK', 'HAIKOU', '海口', '海南'], lat: 20.0, lng: 110.3 },
  { key: 'CTU', name: '成都', aliases: ['CTU', 'CHENGDU', '成都'], lat: 30.7, lng: 104.1 },
  { key: 'CKG', name: '重庆', aliases: ['CKG', 'CHONGQING', '重庆'], lat: 29.6, lng: 106.5 },
  { key: 'KMG', name: '昆明', aliases: ['KMG', 'KUNMING', '昆明'], lat: 25.0, lng: 102.7 },
  { key: 'KWE', name: '贵阳', aliases: ['KWE', 'GUIYANG', '贵阳'], lat: 26.6, lng: 106.7 },
  { key: 'LXA', name: '拉萨', aliases: ['LXA', 'LHASA', '拉萨', '西藏'], lat: 29.6, lng: 91.1 },
  { key: 'XIY', name: '西安', aliases: ['XIY', 'XIAN', '西安'], lat: 34.3, lng: 108.9 },
  { key: 'URC', name: '乌鲁木齐', aliases: ['URC', 'URUMQI', '乌鲁木齐', '新疆'], lat: 43.8, lng: 87.6 },
  { key: 'LHW', name: '兰州', aliases: ['LHW', 'LANZHOU', '兰州'], lat: 36.0, lng: 103.8 },
  { key: 'KHG', name: '喀什', aliases: ['KHG', 'KASHI', '喀什'], lat: 39.5, lng: 76.0 },
  { key: 'SHE', name: '沈阳', aliases: ['SHE', 'SHENYANG', '沈阳'], lat: 41.8, lng: 123.4 },
  { key: 'HRB', name: '哈尔滨', aliases: ['HRB', 'HARBIN', '哈尔滨'], lat: 45.7, lng: 126.6 },
  { key: 'WUH', name: '武汉', aliases: ['WUH', 'WUHAN', '武汉'], lat: 30.5, lng: 114.3 },
  { key: 'CGO', name: '郑州', aliases: ['CGO', 'ZHENGZHOU', '郑州'], lat: 34.7, lng: 113.6 },
  { key: 'CSX', name: '长沙', aliases: ['CSX', 'CHANGSHA', '长沙'], lat: 28.2, lng: 112.9 },
  { key: 'HKG', name: '香港', aliases: ['HKG', 'HONGKONG', '香港', 'HK'], lat: 22.3, lng: 114.2 },
  { key: 'SIN', name: '新加坡', aliases: ['SIN', 'SINGAPORE', '新加坡', 'SG'], lat: 1.35, lng: 103.8 },
  { key: 'TYO', name: '东京', aliases: ['TYO', 'TOKYO', '东京', 'TOK'], lat: 35.7, lng: 139.7 },
  { key: 'FRA', name: '法兰克福', aliases: ['FRA', 'FRANKFURT', '法兰克福'], lat: 50.1, lng: 8.7 },
  { key: 'LON', name: '伦敦', aliases: ['LON', 'LONDON', '伦敦'], lat: 51.5, lng: -0.1 },
  { key: 'DXB', name: '迪拜', aliases: ['DXB', 'DUBAI', '迪拜'], lat: 25.2, lng: 55.3 },
];

function matchStrategicHub(name: string): StrategicHub | null {
  const upper = name.toUpperCase();
  for (const hub of STRATEGIC_HUBS) {
    for (const alias of hub.aliases) {
      const aliasUpper = alias.toUpperCase();
      if (/[\u4e00-\u9fa5]/.test(alias)) {
        if (name.includes(alias)) return hub;
      } else if (aliasUpper.length >= 3) {
        if (upper.includes(aliasUpper)) return hub;
      } else {
        const regex = new RegExp(`(^|[-_\\s/.:])${aliasUpper}([-_\\s/.:]|$)`, 'i');
        if (regex.test(upper) || upper.startsWith(aliasUpper + '-') || upper.startsWith(aliasUpper + '_')) {
          return hub;
        }
      }
    }
  }
  return null;
}

function resolveDeviceType(node: TopologyNode): 'router' | 'switch' | 'firewall' | 'server' | 'default' {
  const combined = `${node.name || ''} ${node.hostname || ''} ${node.model || ''} ${node.device_type || ''}`.toLowerCase();
  if (/firewall|fw|sec/.test(combined)) return 'firewall';
  if (/switch|sw|nexus|leaf|spine|agg|access|catalyst/.test(combined)) return 'switch';
  if (/server|srv|host|compute/.test(combined)) return 'server';
  if (/router|core|edge|rt|pe|cr|asr|ncs/.test(combined)) return 'router';
  return 'router';
}

const DEFAULT_RAW_DEVICES = [
  { name: 'BJ-CORE-01', uri: 'device:BJ-CORE-01', devType: 'router' as const, status: 'normal' as const, ip: '10.10.1.1', vendor: 'Huawei', model: 'NE40E' },
  { name: 'SH-SPINE-01', uri: 'device:SH-SPINE-01', devType: 'switch' as const, status: 'warn' as const, ip: '10.20.1.1', vendor: 'Cisco', model: 'Nexus 9300' },
  { name: 'CAN-CORE-01', uri: 'device:CAN-CORE-01', devType: 'router' as const, status: 'normal' as const, ip: '10.30.1.1', vendor: 'H3C', model: 'CR16000' },
  { name: 'CTU-AGG-01', uri: 'device:CTU-AGG-01', devType: 'router' as const, status: 'normal' as const, ip: '10.60.1.1', vendor: 'Cisco', model: 'ASR 9000' },
  { name: 'XIY-CORE-02', uri: 'device:XIY-CORE-02', devType: 'router' as const, status: 'normal' as const, ip: '10.70.1.1', vendor: 'Huawei', model: 'NetEngine 8000' },
  { name: 'URC-BORDER-01', uri: 'device:URC-BORDER-01', devType: 'router' as const, status: 'normal' as const, ip: '10.80.1.1', vendor: 'ZTE', model: 'ZXR10' },
  { name: 'SHE-NORTH-01', uri: 'device:SHE-NORTH-01', devType: 'router' as const, status: 'normal' as const, ip: '10.90.1.1', vendor: 'Huawei', model: 'NE40E' },
  { name: 'WUH-HUB-01', uri: 'device:WUH-HUB-01', devType: 'router' as const, status: 'normal' as const, ip: '10.50.1.1', vendor: 'ZTE', model: 'M6000' },
  { name: 'HKG-GATE-01', uri: 'device:HKG-GATE-01', devType: 'switch' as const, status: 'normal' as const, ip: '10.32.1.1', vendor: 'Huawei', model: 'CE12800' },
  { name: 'SIN-POP-01', uri: 'device:SIN-POP-01', devType: 'router' as const, status: 'normal' as const, ip: '10.99.1.1', vendor: 'Juniper', model: 'MX960' },
  { name: 'FRA-POP-01', uri: 'device:FRA-POP-01', devType: 'router' as const, status: 'error' as const, ip: '10.98.1.1', vendor: 'Cisco', model: 'NCS 5500' },
];

type RawDeviceEntry = {
  name: string;
  uri: string;
  devType: 'router' | 'switch' | 'firewall' | 'server' | 'default';
  status: 'normal' | 'warn' | 'error';
  ip?: string;
  vendor?: string;
  model?: string;
  rawNode?: TopologyNode;
};

function distributeAndSpreadNodes(rawList: RawDeviceEntry[]): MapDeviceItem[] {
  const cityHitCounter = new Map<string, number>();

  const items: MapDeviceItem[] = rawList.map((item, idx) => {
    const hub = matchStrategicHub(item.name);
    let lat: number;
    let lng: number;

    if (hub) {
      const count = (cityHitCounter.get(hub.key) || 0) + 1;
      cityHitCounter.set(hub.key, count);
      if (count === 1) {
        lat = hub.lat;
        lng = hub.lng;
      } else {
        const angle = (count - 1) * 2.39996;
        const radius = 4.0 + Math.floor((count - 1) / 3) * 2.5;
        lat = hub.lat + Math.sin(angle) * radius * 0.75;
        lng = hub.lng + Math.cos(angle) * radius;
      }
    } else {
      const hubIdx = (idx * 11 + 3) % STRATEGIC_HUBS.length;
      const baseHub = STRATEGIC_HUBS[hubIdx];
      const cycle = Math.floor(idx / STRATEGIC_HUBS.length);
      const angle = ((idx * 2.39996) + cycle * 1.2) % (Math.PI * 2);
      const offsetDist = 2.5 + cycle * 3.5;
      lat = baseHub.lat + Math.sin(angle) * offsetDist * 0.75;
      lng = baseHub.lng + Math.cos(angle) * offsetDist;
    }

    return {
      id: item.uri || `device-${idx}`,
      name: item.name,
      uri: item.uri,
      lat,
      lng,
      deviceType: item.devType,
      status: item.status,
      ip: item.ip,
      vendor: item.vendor,
      model: item.model,
      rawNode: item.rawNode,
    };
  });

  const MIN_DIST = 5.0;
  const ITERATIONS = 6;
  for (let iter = 0; iter < ITERATIONS; iter++) {
    for (let i = 0; i < items.length; i++) {
      for (let j = i + 1; j < items.length; j++) {
        const dLat = items[j].lat - items[i].lat;
        const dLng = items[j].lng - items[i].lng;
        const dist = Math.hypot(dLat, dLng);
        if (dist < MIN_DIST) {
          const overlap = (MIN_DIST - dist) * 0.5;
          let nx = 0, ny = 1;
          if (dist > 0.001) {
            nx = dLng / dist;
            ny = dLat / dist;
          } else {
            const randAngle = ((i + j + 1) * 2.39996) % (Math.PI * 2);
            nx = Math.cos(randAngle);
            ny = Math.sin(randAngle);
          }
          items[i].lng -= nx * overlap;
          items[i].lat -= ny * overlap * 0.8;
          items[j].lng += nx * overlap;
          items[j].lat += ny * overlap * 0.8;
        }
      }
    }
  }

  return items;
}

// 投影函数：支持缩放 (zoom) 与平移 (pan)
function createProjection(
  canvasW: number,
  canvasH: number,
  zoom: number = 1.0,
  pan: { x: number; y: number } = { x: 0, y: 0 }
) {
  const lngMin = 72;
  const lngMax = 138;
  const latMin = 15;
  const latMax = 54;

  const padding = 28;
  const mapW = canvasW - padding * 2;
  const mapH = canvasH - padding * 2;

  const lngScale = mapW / (lngMax - lngMin);
  const latScale = mapH / (latMax - latMin);
  const baseScale = Math.min(lngScale, latScale) * zoom;

  const cx = canvasW / 2;
  const cy = canvasH / 2;
  const centerLng = (lngMin + lngMax) / 2;
  const centerLat = (latMin + latMax) / 2;

  return {
    project: (lng: number, lat: number): [number, number] => {
      const x = cx + (lng - centerLng) * baseScale + pan.x;
      const y = cy - (lat - centerLat) * baseScale * 1.08 + pan.y;
      return [x, y];
    },
  };
}

const STATUS_COLORS = {
  normal: { main: '#00ff88', glow: 'rgba(0, 255, 136, 0.4)', border: 'rgba(0, 255, 136, 0.8)' },
  warn:   { main: '#fa8c16', glow: 'rgba(250, 140, 22, 0.4)', border: 'rgba(250, 140, 22, 0.8)' },
  error:  { main: '#ff4d4f', glow: 'rgba(255, 77, 79, 0.5)', border: 'rgba(255, 77, 79, 0.9)' },
};

const MAP_COLORS = {
  fill: 'rgba(13, 27, 54, 0.88)',
  stroke: 'rgba(32, 160, 255, 0.32)',
  grid: 'rgba(32, 160, 255, 0.04)',
  arcNormal: 'rgba(0, 255, 136, 0.3)',
  arcError: 'rgba(255, 77, 79, 0.4)',
};

// ==================== 主组件 (支持滚轮缩放 + 鼠标拖拽平移) ====================

export const NetworkMap2D: React.FC<NetworkMap2DProps> = ({ nodes = [], onSelectNode }) => {
  const containerRef = useRef<HTMLDivElement | null>(null);
  const baseCanvasRef = useRef<HTMLCanvasElement | null>(null);
  const animCanvasRef = useRef<HTMLCanvasElement | null>(null);

  const onSelectNodeRef = useRef(onSelectNode);
  onSelectNodeRef.current = onSelectNode;

  const geoDataRef = useRef<GeoCollection | null>(null);
  const animFrameRef = useRef<number>(0);
  const isVisibleRef = useRef<boolean>(true);
  const hoveredIdRef = useRef<string | null>(null);

  // 缩放和平移状态
  const [zoom, setZoom] = useState<number>(1.0);
  const [pan, setPan] = useState<{ x: number; y: number }>({ x: 0, y: 0 });
  const [canvasSize, setCanvasSize] = useState({ w: 800, h: 600 });
  const [hoveredDevice, setHoveredDevice] = useState<MapDeviceItem | null>(null);

  // 拖拽平移跟踪
  const isDraggingRef = useRef<boolean>(false);
  const dragStartRef = useRef<{ x: number; y: number }>({ x: 0, y: 0 });
  const panStartRef = useRef<{ x: number; y: number }>({ x: 0, y: 0 });
  const hasMovedRef = useRef<boolean>(false);

  // 1. 归一化设备列表
  const mapDevices: MapDeviceItem[] = useMemo(() => {
    const deviceNodes = nodes.filter((n) => {
      const labels = (n._labels as string[]) || [];
      const uri = (n.uri as string) || '';
      return labels.includes('Device') || uri.startsWith('device:') || n.hostname || n.device_type;
    });

    if (deviceNodes.length === 0) {
      return distributeAndSpreadNodes(DEFAULT_RAW_DEVICES);
    }

    const rawList: RawDeviceEntry[] = deviceNodes.map((n, idx) => {
      const name = (n.name as string) || (n.hostname as string) || (n.uri as string) || `Device-${idx + 1}`;
      const uri = (n.uri as string) || `device:${name}`;
      const devType = resolveDeviceType(n);
      const statusRaw = String(n.status || '').toLowerCase();
      const status: 'normal' | 'warn' | 'error' =
        statusRaw === 'down' || statusRaw === 'error' || statusRaw === 'critical'
          ? 'error'
          : statusRaw === 'warn' || statusRaw === 'warning'
          ? 'warn'
          : 'normal';

      return {
        name, uri, devType, status,
        ip: (n.ip as string) || (n.management_ip as string) || (n.mgmt_ip as string),
        vendor: (n.vendor as string) || (n.manufacturer as string),
        model: (n.model as string) || (n.hw_model as string),
        rawNode: n,
      };
    });

    return distributeAndSpreadNodes(rawList);
  }, [nodes]);

  // 2. 提取链路连线 (动态结合 zoom 和 pan 计算像素坐标)
  const mapArcs: MapArcItem[] = useMemo(() => {
    const devMap = new Map<string, MapDeviceItem>();
    mapDevices.forEach((d) => {
      devMap.set(d.uri, d);
      devMap.set(d.name, d);
    });

    const linkNodes = nodes.filter((n) => {
      const labels = (n._labels as string[]) || [];
      const uri = (n.uri as string) || '';
      return labels.includes('Link') || uri.startsWith('link:');
    });

    const proj = createProjection(canvasSize.w, canvasSize.h, zoom, pan);
    const arcs: MapArcItem[] = [];

    linkNodes.forEach((l, idx) => {
      const srcName = (l.source_node as string) || (l.from as string) || (l.source as string);
      const dstName = (l.dest_node as string) || (l.to as string) || (l.target as string);
      const srcDev = devMap.get(`device:${srcName}`) || devMap.get(srcName);
      const dstDev = devMap.get(`device:${dstName}`) || devMap.get(dstName);

      if (srcDev && dstDev && srcDev.uri !== dstDev.uri) {
        const isDown = String(l.status).toLowerCase() === 'down';
        const [x1, y1] = proj.project(srcDev.lng, srcDev.lat);
        const [x2, y2] = proj.project(dstDev.lng, dstDev.lat);
        const dx = x2 - x1;
        const dy = y2 - y1;
        arcs.push({
          id: (l.uri as string) || `arc-${idx}`,
          fromLat: srcDev.lat, fromLng: srcDev.lng,
          toLat: dstDev.lat, toLng: dstDev.lng,
          status: isDown ? 'error' : 'normal',
          fromDevId: srcDev.id,
          toDevId: dstDev.id,
          x1, y1, x2, y2,
          cpx: (x1 + x2) / 2 - dy * 0.2,
          cpy: (y1 + y2) / 2 + dx * 0.2,
        });
      }
    });

    if (arcs.length === 0 && mapDevices.length > 1) {
      const maxCount = Math.min(mapDevices.length, 12);
      for (let i = 0; i < maxCount; i++) {
        const d1 = mapDevices[i];
        const d2 = mapDevices[(i + 1) % maxCount];
        const hasErr = d1.status === 'error' || d2.status === 'error';
        const [x1, y1] = proj.project(d1.lng, d1.lat);
        const [x2, y2] = proj.project(d2.lng, d2.lat);
        const dx = x2 - x1;
        const dy = y2 - y1;
        arcs.push({
          id: `arc-auto-${i}`,
          fromLat: d1.lat, fromLng: d1.lng,
          toLat: d2.lat, toLng: d2.lng,
          status: hasErr ? 'error' : 'normal',
          fromDevId: d1.id,
          toDevId: d2.id,
          x1, y1, x2, y2,
          cpx: (x1 + x2) / 2 - dy * 0.2,
          cpy: (y1 + y2) / 2 + dx * 0.2,
        });
      }
    }

    return arcs.slice(0, 24);
  }, [nodes, mapDevices, canvasSize, zoom, pan]);

  // 3. 底层 Canvas 静态绘制
  const renderBaseLayer = useCallback(() => {
    const canvas = baseCanvasRef.current;
    if (!canvas) return;
    const ctx = canvas.getContext('2d');
    if (!ctx) return;

    const w = canvasSize.w;
    const h = canvasSize.h;
    canvas.width = w;
    canvas.height = h;

    ctx.clearRect(0, 0, w, h);
    const proj = createProjection(w, h, zoom, pan);

    // (1) 网格
    ctx.strokeStyle = MAP_COLORS.grid;
    ctx.lineWidth = 0.5;
    for (let gx = 0; gx < w; gx += 45) {
      ctx.beginPath();
      ctx.moveTo(gx, 0);
      ctx.lineTo(gx, h);
      ctx.stroke();
    }
    for (let gy = 0; gy < h; gy += 45) {
      ctx.beginPath();
      ctx.moveTo(0, gy);
      ctx.lineTo(w, gy);
      ctx.stroke();
    }

    // (2) 省份底图
    const geo = geoDataRef.current;
    if (geo) {
      ctx.fillStyle = MAP_COLORS.fill;
      ctx.strokeStyle = MAP_COLORS.stroke;
      ctx.lineWidth = 0.8;

      for (const feature of geo.features) {
        const { type, coordinates } = feature.geometry;
        const polygons: number[][][][] =
          type === 'Polygon' ? [coordinates as number[][][]] : (coordinates as number[][][][]);

        for (const polygon of polygons) {
          for (const ring of polygon) {
            ctx.beginPath();
            for (let i = 0; i < ring.length; i++) {
              const [px, py] = proj.project(ring[i][0], ring[i][1]);
              if (i === 0) ctx.moveTo(px, py);
              else ctx.lineTo(px, py);
            }
            ctx.closePath();
            ctx.fill();
            ctx.stroke();
          }
        }
      }
    }

    // (3) 拓扑底线
    mapArcs.forEach((arc) => {
      const arcColor = arc.status === 'error' ? MAP_COLORS.arcError : MAP_COLORS.arcNormal;
      ctx.beginPath();
      ctx.moveTo(arc.x1, arc.y1);
      ctx.quadraticCurveTo(arc.cpx, arc.cpy, arc.x2, arc.y2);
      ctx.strokeStyle = arcColor;
      ctx.lineWidth = 1.0;
      ctx.stroke();
    });

    // (4) 设备节点与文字
    mapDevices.forEach((dev) => {
      const [px, py] = proj.project(dev.lng, dev.lat);
      dev.px = px;
      dev.py = py;

      const colors = STATUS_COLORS[dev.status];

      ctx.beginPath();
      ctx.arc(px, py, 6.5, 0, Math.PI * 2);
      ctx.strokeStyle = colors.border;
      ctx.lineWidth = 1.2;
      ctx.stroke();

      ctx.beginPath();
      ctx.arc(px, py, 3.8, 0, Math.PI * 2);
      ctx.fillStyle = colors.main;
      ctx.fill();

      ctx.font = '10px "Inter", "PingFang SC", sans-serif';
      ctx.fillStyle = 'rgba(215, 235, 255, 0.85)';
      ctx.textAlign = 'center';
      ctx.fillText(dev.name, px, py - 11);
    });
  }, [canvasSize, mapDevices, mapArcs, zoom, pan]);

  // 4. 加载 GeoJSON
  useEffect(() => {
    fetch('/china-provinces.json')
      .then((r) => r.json())
      .then((data: GeoCollection) => {
        geoDataRef.current = data;
        renderBaseLayer();
      })
      .catch((err) => console.warn('Failed to load GeoJSON:', err));
  }, [renderBaseLayer]);

  // 5. 尺寸监听
  useEffect(() => {
    const container = containerRef.current;
    if (!container) return;

    const ro = new ResizeObserver((entries) => {
      for (const entry of entries) {
        const { width, height } = entry.contentRect;
        if (width > 0 && height > 0) {
          setCanvasSize({ w: Math.round(width), h: Math.round(height) });
        }
      }
    });
    ro.observe(container);
    return () => ro.disconnect();
  }, []);

  // 尺寸、设备、缩放平移更新时重绘底图
  useEffect(() => {
    renderBaseLayer();
  }, [canvasSize, mapDevices, renderBaseLayer]);

  // 6. 顶层飞线动画
  useEffect(() => {
    const canvas = animCanvasRef.current;
    if (!canvas) return;
    const ctx = canvas.getContext('2d');
    if (!ctx) return;

    const w = canvasSize.w;
    const h = canvasSize.h;
    canvas.width = w;
    canvas.height = h;

    let tick = 0;
    let lastTime = 0;
    const FPS_INTERVAL = 1000 / 30;

    function animLoop(now: number) {
      animFrameRef.current = requestAnimationFrame(animLoop);

      if (!isVisibleRef.current) return;
      if (now - lastTime < FPS_INTERVAL) return;
      lastTime = now;
      tick++;

      ctx!.clearRect(0, 0, w, h);

      // (1) 绘制流光飞线
      for (let i = 0; i < mapArcs.length; i++) {
        const arc = mapArcs[i];
        const isError = arc.status === 'error';
        const isHovered =
          hoveredIdRef.current &&
          (arc.fromDevId === hoveredIdRef.current || arc.toDevId === hoveredIdRef.current);

        const t = (tick * 0.012 + i * 0.18) % 1;
        const pt = 1 - t;
        const px = pt * pt * arc.x1 + 2 * pt * t * arc.cpx + t * t * arc.x2;
        const py = pt * pt * arc.y1 + 2 * pt * t * arc.cpy + t * t * arc.y2;

        ctx!.beginPath();
        ctx!.arc(px, py, isHovered ? 3.5 : 2.5, 0, Math.PI * 2);
        ctx!.fillStyle = isError ? '#ff4d4f' : isHovered ? '#00f0ff' : '#00ff88';
        ctx!.fill();

        const tailT = Math.max(0, t - 0.12);
        const tailPt = 1 - tailT;
        const tailPx = tailPt * tailPt * arc.x1 + 2 * tailPt * tailT * arc.cpx + tailT * tailT * arc.x2;
        const tailPy = tailPt * tailPt * arc.y1 + 2 * tailPt * tailT * arc.cpy + tailT * tailT * arc.y2;

        ctx!.beginPath();
        ctx!.moveTo(tailPx, tailPy);
        ctx!.lineTo(px, py);
        ctx!.strokeStyle = isError
          ? 'rgba(255, 77, 79, 0.7)'
          : isHovered
          ? 'rgba(0, 240, 255, 0.85)'
          : 'rgba(0, 255, 136, 0.65)';
        ctx!.lineWidth = isHovered ? 2.2 : 1.5;
        ctx!.stroke();
      }

      // (2) 悬停节点光晕
      if (hoveredIdRef.current) {
        const dev = mapDevices.find((d) => d.id === hoveredIdRef.current);
        if (dev && dev.px !== undefined && dev.py !== undefined) {
          const colors = STATUS_COLORS[dev.status];
          ctx!.beginPath();
          ctx!.arc(dev.px, dev.py, 12, 0, Math.PI * 2);
          ctx!.strokeStyle = colors.main;
          ctx!.lineWidth = 2;
          ctx!.stroke();

          ctx!.beginPath();
          ctx!.arc(dev.px, dev.py, 5.5, 0, Math.PI * 2);
          ctx!.fillStyle = '#ffffff';
          ctx!.fill();
        }
      }

      // (3) 故障设备脉冲
      const pulsePhase = (tick % 45) / 45;
      for (const dev of mapDevices) {
        if (dev.status === 'error' && dev.px !== undefined && dev.py !== undefined) {
          ctx!.beginPath();
          ctx!.arc(dev.px, dev.py, 7 + pulsePhase * 10, 0, Math.PI * 2);
          ctx!.strokeStyle = `rgba(255, 77, 79, ${1 - pulsePhase})`;
          ctx!.lineWidth = 1.2;
          ctx!.stroke();
        }
      }
    }

    animFrameRef.current = requestAnimationFrame(animLoop);

    return () => {
      cancelAnimationFrame(animFrameRef.current);
    };
  }, [canvasSize, mapArcs, mapDevices]);

  // 7. 页面可见性管理
  useEffect(() => {
    const handleVis = () => {
      isVisibleRef.current = !document.hidden;
    };
    document.addEventListener('visibilitychange', handleVis);
    return () => document.removeEventListener('visibilitychange', handleVis);
  }, []);

  // 8. 滚轮平滑缩放
  const handleWheel = useCallback((e: React.WheelEvent<HTMLCanvasElement>) => {
    e.preventDefault();
    const zoomFactor = e.deltaY < 0 ? 1.15 : 1 / 1.15;
    setZoom((prev) => {
      const nextZoom = Math.min(Math.max(prev * zoomFactor, 0.6), 5.0);
      return Math.round(nextZoom * 100) / 100;
    });
  }, []);

  // 9. 鼠标按住拖拽平移
  const handleMouseDown = useCallback((e: React.MouseEvent<HTMLCanvasElement>) => {
    if (e.button !== 0) return; // 仅限左键
    isDraggingRef.current = true;
    hasMovedRef.current = false;
    dragStartRef.current = { x: e.clientX, y: e.clientY };
    panStartRef.current = { ...pan };
  }, [pan]);

  const handleMouseMove = useCallback(
    (e: React.MouseEvent<HTMLCanvasElement>) => {
      const canvas = animCanvasRef.current;
      if (!canvas) return;

      // 如果正在拖拽画布
      if (isDraggingRef.current) {
        const dx = e.clientX - dragStartRef.current.x;
        const dy = e.clientY - dragStartRef.current.y;
        if (Math.abs(dx) > 3 || Math.abs(dy) > 3) {
          hasMovedRef.current = true;
        }
        setPan({
          x: panStartRef.current.x + dx,
          y: panStartRef.current.y + dy,
        });
        canvas.style.cursor = 'grabbing';
        return;
      }

      // 否则检测设备 Hover
      const rect = canvas.getBoundingClientRect();
      const mx = e.clientX - rect.left;
      const my = e.clientY - rect.top;

      let closest: MapDeviceItem | null = null;
      let minDist = 20;

      for (const dev of mapDevices) {
        if (dev.px === undefined || dev.py === undefined) continue;
        const d = Math.hypot(mx - dev.px, my - dev.py);
        if (d < minDist) {
          minDist = d;
          closest = dev;
        }
      }

      const newId = closest ? closest.id : null;
      hoveredIdRef.current = newId;
      setHoveredDevice(closest);
      canvas.style.cursor = closest ? 'pointer' : 'grab';
    },
    [mapDevices]
  );

  const handleMouseUp = useCallback(() => {
    isDraggingRef.current = false;
    const canvas = animCanvasRef.current;
    if (canvas) {
      canvas.style.cursor = hoveredIdRef.current ? 'pointer' : 'grab';
    }
  }, []);

  const handleClick = useCallback(
    (e: React.MouseEvent<HTMLCanvasElement>) => {
      // 如果发生过拖拽位移，则不视为点击
      if (hasMovedRef.current) return;

      const canvas = animCanvasRef.current;
      if (!canvas) return;
      const rect = canvas.getBoundingClientRect();
      const mx = e.clientX - rect.left;
      const my = e.clientY - rect.top;

      for (const dev of mapDevices) {
        if (dev.px === undefined || dev.py === undefined) continue;
        const d = Math.hypot(mx - dev.px, my - dev.py);
        if (d < 20 && dev.rawNode && onSelectNodeRef.current) {
          onSelectNodeRef.current(dev.rawNode);
          return;
        }
      }
    },
    [mapDevices]
  );

  const handleMouseLeave = useCallback(() => {
    isDraggingRef.current = false;
    hoveredIdRef.current = null;
    setHoveredDevice(null);
  }, []);

  // 缩放快捷按钮
  const handleZoomIn = () => setZoom((z) => Math.min(Math.round(z * 1.25 * 100) / 100, 5.0));
  const handleZoomOut = () => setZoom((z) => Math.max(Math.round((z / 1.25) * 100) / 100, 0.6));
  const handleResetView = () => {
    setZoom(1.0);
    setPan({ x: 0, y: 0 });
  };

  return (
    <div
      ref={containerRef}
      style={{
        width: '100%',
        height: '100%',
        position: 'relative',
        overflow: 'hidden',
        contain: 'strict',
      }}
    >
      {/* 底层：静态底图、省份多边形、拓扑底线、设备点 */}
      <canvas
        ref={baseCanvasRef}
        style={{ width: '100%', height: '100%', position: 'absolute', top: 0, left: 0, pointerEvents: 'none' }}
      />

      {/* 顶层：流光飞线与交互发光层 */}
      <canvas
        ref={animCanvasRef}
        style={{ width: '100%', height: '100%', position: 'absolute', top: 0, left: 0, display: 'block', cursor: 'grab' }}
        onWheel={handleWheel}
        onMouseDown={handleMouseDown}
        onMouseMove={handleMouseMove}
        onMouseUp={handleMouseUp}
        onClick={handleClick}
        onMouseLeave={handleMouseLeave}
      />

      {/* 右上角浮动地图缩放控制栏 */}
      <div
        style={{
          position: 'absolute',
          top: 14,
          right: 16,
          zIndex: 30,
          display: 'flex',
          flexDirection: 'column',
          gap: 6,
          background: 'rgba(11, 20, 38, 0.88)',
          border: '1px solid rgba(32, 160, 255, 0.3)',
          borderRadius: 6,
          padding: 4,
          boxShadow: '0 4px 16px rgba(0, 0, 0, 0.6)',
        }}
      >
        <button
          onClick={handleZoomIn}
          title="放大地图 (或滚轮向上)"
          style={{
            width: 26,
            height: 26,
            background: 'rgba(32, 160, 255, 0.12)',
            border: '1px solid rgba(32, 160, 255, 0.3)',
            borderRadius: 4,
            color: '#00f0ff',
            cursor: 'pointer',
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'center',
            fontSize: 12,
            transition: 'all 0.2s',
          }}
        >
          <PlusOutlined />
        </button>

        <div
          style={{
            fontSize: 9,
            textAlign: 'center',
            color: 'rgba(160, 210, 255, 0.75)',
            fontFamily: 'monospace',
            padding: '2px 0',
          }}
        >
          {Math.round(zoom * 100)}%
        </div>

        <button
          onClick={handleZoomOut}
          title="缩小地图 (或滚轮向下)"
          style={{
            width: 26,
            height: 26,
            background: 'rgba(32, 160, 255, 0.12)',
            border: '1px solid rgba(32, 160, 255, 0.3)',
            borderRadius: 4,
            color: '#00f0ff',
            cursor: 'pointer',
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'center',
            fontSize: 12,
            transition: 'all 0.2s',
          }}
        >
          <MinusOutlined />
        </button>

        <button
          onClick={handleResetView}
          title="重置视角 (100% 居中)"
          style={{
            width: 26,
            height: 26,
            background: 'rgba(32, 160, 255, 0.12)',
            border: '1px solid rgba(32, 160, 255, 0.3)',
            borderRadius: 4,
            color: '#00ff88',
            cursor: 'pointer',
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'center',
            fontSize: 12,
            transition: 'all 0.2s',
          }}
        >
          <SyncOutlined />
        </button>
      </div>

      {/* 鼠标悬停设备信息卡片 */}
      {hoveredDevice && (
        <div
          style={{
            position: 'absolute',
            bottom: 24,
            left: 24,
            background: 'rgba(10, 20, 42, 0.96)',
            border: `1px solid ${
              hoveredDevice.status === 'error'
                ? 'rgba(255, 77, 79, 0.8)'
                : hoveredDevice.status === 'warn'
                ? 'rgba(250, 140, 22, 0.8)'
                : 'rgba(0, 255, 136, 0.7)'
            }`,
            borderRadius: 6,
            padding: '12px 16px',
            boxShadow: '0 8px 30px rgba(0, 0, 0, 0.75)',
            pointerEvents: 'none',
            zIndex: 50,
            minWidth: 220,
          }}
        >
          <div
            style={{
              fontWeight: 700,
              fontSize: 14,
              color: '#ffffff',
              marginBottom: 8,
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'space-between',
            }}
          >
            <span>{hoveredDevice.name}</span>
            <span
              style={{
                fontSize: 10,
                padding: '2px 8px',
                borderRadius: 10,
                fontWeight: 600,
                background:
                  hoveredDevice.status === 'error'
                    ? 'rgba(255,77,79,0.2)'
                    : hoveredDevice.status === 'warn'
                    ? 'rgba(250,140,22,0.2)'
                    : 'rgba(0,255,136,0.2)',
                color:
                  hoveredDevice.status === 'error'
                    ? '#ff4d4f'
                    : hoveredDevice.status === 'warn'
                    ? '#fa8c16'
                    : '#00ff88',
              }}
            >
              {hoveredDevice.status === 'error' ? '故障告警' : hoveredDevice.status === 'warn' ? '一般告警' : '运行正常'}
            </span>
          </div>

          <div style={{ fontSize: 12, color: 'rgba(226, 240, 253, 0.75)', display: 'flex', flexDirection: 'column', gap: 4 }}>
            <div>实体 URI: <span style={{ color: '#00f0ff', fontFamily: 'monospace' }}>{hoveredDevice.uri}</span></div>
            {hoveredDevice.ip && <div>管理 IP: <span style={{ color: '#ffffff', fontFamily: 'monospace' }}>{hoveredDevice.ip}</span></div>}
            {hoveredDevice.vendor && <div>设备厂商: <span style={{ color: '#faad14' }}>{hoveredDevice.vendor} {hoveredDevice.model ? `(${hoveredDevice.model})` : ''}</span></div>}
            <div>设备类别: <span style={{ color: '#00ff88', textTransform: 'capitalize' }}>{hoveredDevice.deviceType}</span></div>
          </div>
        </div>
      )}

      {/* 底部提示 */}
      <div
        style={{
          position: 'absolute',
          bottom: 12,
          right: 20,
          pointerEvents: 'none',
          fontSize: 11,
          color: 'rgba(160, 210, 255, 0.65)',
          background: 'rgba(10, 20, 40, 0.85)',
          padding: '3px 12px',
          borderRadius: 12,
          border: '1px solid rgba(32, 160, 255, 0.2)',
        }}
      >
        ✦ 滚轮缩放 · 按住左键拖拽平移 · 点击设备联动排障
      </div>
    </div>
  );
};
