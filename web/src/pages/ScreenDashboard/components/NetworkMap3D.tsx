import React, { useEffect, useRef, useState, useMemo, useCallback } from 'react';
import * as THREE from 'three';
import { OrbitControls } from 'three/examples/jsm/controls/OrbitControls.js';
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
  worldX: number;
  worldZ: number;
}

interface MapArcItem {
  id: string;
  status: 'normal' | 'warn' | 'error';
  fromDevId: string;
  toDevId: string;
  curve: THREE.QuadraticBezierCurve3;
  isTunnel?: boolean;
  tunnelName?: string;
}

interface NetworkMap3DProps {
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

// 3D 空间经纬度映射
const MAP_CENTER_LNG = 104.5;
const MAP_CENTER_LAT = 35.0;
const MAP_3D_SCALE = 1.65;

function geoTo3D(lng: number, lat: number): [number, number] {
  const x = (lng - MAP_CENTER_LNG) * MAP_3D_SCALE;
  const z = -(lat - MAP_CENTER_LAT) * MAP_3D_SCALE * 1.15;
  return [x, z];
}

function distributeAndSpreadNodes(rawList: RawDeviceEntry[]): MapDeviceItem[] {
  const cityHitCounter = new Map<string, number>();

  return rawList.map((item, idx) => {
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
        const radius = 3.8 + Math.floor((count - 1) / 3) * 2.4;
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

    const [worldX, worldZ] = geoTo3D(lng, lat);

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
      worldX,
      worldZ,
    };
  });
}

// 颜色定义
const COLOR_NORMAL = 0x00ff88;
const COLOR_WARN = 0xfa8c16;
const COLOR_ERROR = 0xff4d4f;

// 文字 Sprite 纹理缓存
const textTextureCache = new Map<string, THREE.CanvasTexture>();

function createTextTexture(text: string, color: string): THREE.CanvasTexture {
  const key = `${text}_${color}`;
  if (textTextureCache.has(key)) return textTextureCache.get(key)!;

  const canvas = document.createElement('canvas');
  canvas.width = 256;
  canvas.height = 64;
  const ctx = canvas.getContext('2d');
  if (ctx) {
    ctx.clearRect(0, 0, 256, 64);
    ctx.fillStyle = 'rgba(6, 15, 32, 0.82)';
    ctx.roundRect(10, 8, 236, 48, 8);
    ctx.fill();

    ctx.strokeStyle = color;
    ctx.lineWidth = 2;
    ctx.stroke();

    ctx.font = 'bold 22px "Inter", "PingFang SC", sans-serif';
    ctx.fillStyle = '#ffffff';
    ctx.textAlign = 'center';
    ctx.textBaseline = 'middle';
    ctx.fillText(text, 128, 32);
  }

  const texture = new THREE.CanvasTexture(canvas);
  texture.minFilter = THREE.LinearFilter;
  textTextureCache.set(key, texture);
  return texture;
}

// ==================== 主组件 (3D 科技倾斜立体沙盘) ====================

export const NetworkMap3D: React.FC<NetworkMap3DProps> = ({ nodes = [], onSelectNode }) => {
  const containerRef = useRef<HTMLDivElement | null>(null);
  const onSelectNodeRef = useRef(onSelectNode);
  onSelectNodeRef.current = onSelectNode;

  const sceneRef = useRef<THREE.Scene | null>(null);
  const cameraRef = useRef<THREE.PerspectiveCamera | null>(null);
  const rendererRef = useRef<THREE.WebGLRenderer | null>(null);
  const controlsRef = useRef<OrbitControls | null>(null);

  const deviceGroupRef = useRef<THREE.Group | null>(null);
  const arcGroupRef = useRef<THREE.Group | null>(null);
  const cometGroupRef = useRef<THREE.Group | null>(null);

  const [hoveredDevice, setHoveredDevice] = useState<MapDeviceItem | null>(null);
  const isVisibleRef = useRef<boolean>(true);
  const animFrameRef = useRef<number>(0);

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

  // 2. 提取 3D 高拱抛物线飞线 (支持物理链路与逻辑隧道双模)
  const mapArcs: MapArcItem[] = useMemo(() => {
    const devMap = new Map<string, MapDeviceItem>();
    mapDevices.forEach((d) => {
      devMap.set(d.uri, d);
      devMap.set(d.name, d);
      devMap.set(d.id, d);
    });

    const isLogicalMode = nodes.some((n) => {
      const labels = (n._labels as string[]) || [];
      const uri = (n.uri as string) || '';
      return labels.includes('Tunnel') || labels.includes('VPN') || uri.startsWith('tunnel:') || uri.startsWith('vpn:');
    });

    // 筛选出所有物理链路 Link 与逻辑隧道 Tunnel
    const lineNodes = nodes.filter((n) => {
      const labels = (n._labels as string[]) || [];
      const uri = (n.uri as string) || '';
      return (
        labels.includes('Link') ||
        uri.startsWith('link:') ||
        labels.includes('Tunnel') ||
        uri.startsWith('tunnel:') ||
        Boolean(n.tunnel_id)
      );
    });

    const arcs: MapArcItem[] = [];

    lineNodes.forEach((l, idx) => {
      const isTunnel =
        ((l._labels as string[]) || []).includes('Tunnel') ||
        ((l.uri as string) || '').startsWith('tunnel:') ||
        Boolean(l.tunnel_id || l.tunnel_name);

      const srcName = String(
        l.src_device || l.source_node || l.from || l.source || l.ingress_node || ''
      ).trim();
      const dstName = String(
        l.dst_device || l.dest_node || l.to || l.target || l.egress_node || ''
      ).trim();

      const cleanSrc = srcName.toUpperCase().replace(/^DEVICE:/, '');
      const cleanDst = dstName.toUpperCase().replace(/^DEVICE:/, '');

      const srcDev =
        devMap.get(`device:${cleanSrc}`) ||
        devMap.get(cleanSrc) ||
        Array.from(devMap.values()).find(
          (d) => d.name.toUpperCase() === cleanSrc || d.name.toUpperCase().includes(cleanSrc)
        );
      const dstDev =
        devMap.get(`device:${cleanDst}`) ||
        devMap.get(cleanDst) ||
        Array.from(devMap.values()).find(
          (d) => d.name.toUpperCase() === cleanDst || d.name.toUpperCase().includes(cleanDst)
        );

      if (srcDev && dstDev && srcDev.uri !== dstDev.uri) {
        const isDown = String(l.status).toLowerCase() === 'down';
        const p1 = new THREE.Vector3(srcDev.worldX, 1.2, srcDev.worldZ);
        const p2 = new THREE.Vector3(dstDev.worldX, 1.2, dstDev.worldZ);

        const dist = Math.hypot(p2.x - p1.x, p2.z - p1.z);
        // 逻辑隧道 (Tunnel) 拱起更高，代表高维 Overlay 跨域业务通道
        const archHeight = isTunnel ? Math.min(dist * 0.58, 28) : Math.min(dist * 0.42, 22);
        const midPoint = new THREE.Vector3(
          (p1.x + p2.x) / 2,
          1.2 + archHeight,
          (p1.z + p2.z) / 2
        );

        const curve = new THREE.QuadraticBezierCurve3(p1, midPoint, p2);

        arcs.push({
          id: (l.uri as string) || `arc-${idx}`,
          status: isDown ? 'error' : 'normal',
          fromDevId: srcDev.id,
          toDevId: dstDev.id,
          curve,
          isTunnel,
          tunnelName: String(l.tunnel_name || l.name || l.tunnel_id || ''),
        });
      }
    });

    // 优雅保底飞线：当拓扑未提供成对连接时生成符合维度的保底飞线
    if (arcs.length === 0 && mapDevices.length > 1) {
      const maxCount = isLogicalMode ? Math.min(mapDevices.length, 8) : Math.min(mapDevices.length, 12);
      for (let i = 0; i < maxCount; i++) {
        const d1 = mapDevices[i];
        // 逻辑隧道跨跃大跨度节点连接，物理链路以邻居环网连接
        const step = isLogicalMode ? Math.floor(maxCount / 2) || 1 : 1;
        const d2 = mapDevices[(i + step) % maxCount];
        if (d1.id === d2.id) continue;

        const hasErr = d1.status === 'error' || d2.status === 'error';
        const p1 = new THREE.Vector3(d1.worldX, 1.2, d1.worldZ);
        const p2 = new THREE.Vector3(d2.worldX, 1.2, d2.worldZ);
        const dist = Math.hypot(p2.x - p1.x, p2.z - p1.z);
        const archHeight = isLogicalMode ? Math.min(dist * 0.55, 26) : Math.min(dist * 0.42, 20);
        const midPoint = new THREE.Vector3((p1.x + p2.x) / 2, 1.2 + archHeight, (p1.z + p2.z) / 2);
        const curve = new THREE.QuadraticBezierCurve3(p1, midPoint, p2);

        arcs.push({
          id: `arc-auto-${isLogicalMode ? 'tunnel' : 'link'}-${i}`,
          status: hasErr ? 'error' : 'normal',
          fromDevId: d1.id,
          toDevId: d2.id,
          curve,
          isTunnel: isLogicalMode,
          tunnelName: isLogicalMode ? `SRv6-Policy-Tunnel-${i + 1}` : undefined,
        });
      }
    }

    return arcs.slice(0, 24);
  }, [nodes, mapDevices]);

  // 3. 初始化 Three.js 场景与渲染器
  useEffect(() => {
    const container = containerRef.current;
    if (!container) return;

    // 获取实际容器像素，兜底 800x600
    const rect = container.getBoundingClientRect();
    const width = rect.width > 0 ? rect.width : 800;
    const height = rect.height > 0 ? rect.height : 600;

    // 1. Scene
    const scene = new THREE.Scene();
    sceneRef.current = scene;
    scene.background = new THREE.Color(0x040a18);

    // 2. Camera (透视视角，45° 俯角俯瞰全景)
    const camera = new THREE.PerspectiveCamera(45, width / height, 1, 1000);
    camera.position.set(0, 75, 82);
    camera.lookAt(0, 0, 0);
    cameraRef.current = camera;

    // 3. Renderer (强制 DPR=1.0，关闭 Retina 超采样，坚决杜绝卡顿)
    const renderer = new THREE.WebGLRenderer({ antialias: true, alpha: false, powerPreference: 'high-performance' });
    renderer.setPixelRatio(1.0);
    renderer.setSize(width, height);
    rendererRef.current = renderer;
    container.appendChild(renderer.domElement);

    // 4. OrbitControls
    const controls = new OrbitControls(camera, renderer.domElement);
    controls.enableDamping = true;
    controls.dampingFactor = 0.08;
    controls.maxPolarAngle = Math.PI / 2 - 0.05;
    controls.minDistance = 25;
    controls.maxDistance = 260;
    controls.target.set(0, 0, 0);
    controls.update();
    controlsRef.current = controls;

    // 5. 灯光系统 (充足的环境光与双向斜射光，确保任何角度清晰明亮)
    const ambientLight = new THREE.AmbientLight(0xd8e8ff, 1.6);
    scene.add(ambientLight);

    const dirLight = new THREE.DirectionalLight(0x00f0ff, 1.8);
    dirLight.position.set(50, 90, 60);
    scene.add(dirLight);

    const backLight = new THREE.DirectionalLight(0x2080f0, 1.2);
    backLight.position.set(-50, 60, -60);
    scene.add(backLight);

    // 6. 全息科幻底座与网格
    const grid = new THREE.GridHelper(180, 36, 0x00f0ff, 0x102848);
    grid.position.y = -0.05;
    (grid.material as THREE.Material).transparent = true;
    (grid.material as THREE.Material).opacity = 0.35;
    scene.add(grid);

    // 7. 分组管理
    const mapProvinceGroup = new THREE.Group();
    scene.add(mapProvinceGroup);

    const devGroup = new THREE.Group();
    scene.add(devGroup);
    deviceGroupRef.current = devGroup;

    const aGroup = new THREE.Group();
    scene.add(aGroup);
    arcGroupRef.current = aGroup;

    const cGroup = new THREE.Group();
    scene.add(cGroup);
    cometGroupRef.current = cGroup;

    // 8. 异步加载 GeoJSON 并构建 3D 挤压立体省份板块
    fetch('/china-provinces.json')
      .then((r) => r.json())
      .then((geoData: GeoCollection) => {
        // 双面材质，绝对防止法线反转导致的隐形
        const provinceMat = new THREE.MeshLambertMaterial({
          color: 0x0d2040,
          emissive: 0x051020,
          side: THREE.DoubleSide,
          transparent: true,
          opacity: 0.94,
        });

        const edgeMat = new THREE.LineBasicMaterial({
          color: 0x20a0ff,
          transparent: true,
          opacity: 0.75,
          linewidth: 1.5,
        });

        geoData.features.forEach((feature) => {
          const { type, coordinates } = feature.geometry;
          const polygons: number[][][][] =
            type === 'Polygon' ? [coordinates as number[][][]] : (coordinates as number[][][][]);

          polygons.forEach((polygon) => {
            const mainRing = polygon[0];
            if (!mainRing || mainRing.length < 3) return;

            const shape = new THREE.Shape();
            const ring3DPoints: THREE.Vector3[] = [];

            const [startX, startZ] = geoTo3D(mainRing[0][0], mainRing[0][1]);
            shape.moveTo(startX, -startZ);
            ring3DPoints.push(new THREE.Vector3(startX, 1.05, startZ));

            for (let i = 1; i < mainRing.length; i++) {
              const [px, pz] = geoTo3D(mainRing[i][0], mainRing[i][1]);
              shape.lineTo(px, -pz);
              ring3DPoints.push(new THREE.Vector3(px, 1.05, pz));
            }

            // 挤压为 3D 立体板块 (depth: 1.0)
            const geom = new THREE.ExtrudeGeometry(shape, {
              depth: 1.0,
              bevelEnabled: false,
            });
            geom.rotateX(-Math.PI / 2);

            const mesh = new THREE.Mesh(geom, provinceMat);
            mapProvinceGroup.add(mesh);

            // 用原始环路点创建 LineLoop，0 毫秒完成，绝对不卡主线程
            const lineGeom = new THREE.BufferGeometry().setFromPoints(ring3DPoints);
            const line = new THREE.LineLoop(lineGeom, edgeMat);
            mapProvinceGroup.add(line);
          });
        });
      })
      .catch((e) => console.warn('Failed to load GeoJSON for 3D map:', e));

    // 9. ResizeObserver
    const ro = new ResizeObserver((entries) => {
      for (const entry of entries) {
        const { width: w, height: h } = entry.contentRect;
        if (w > 0 && h > 0 && rendererRef.current && cameraRef.current) {
          cameraRef.current.aspect = w / h;
          cameraRef.current.updateProjectionMatrix();
          rendererRef.current.setSize(w, h);
        }
      }
    });
    ro.observe(container);

    // 10. 30 FPS 节流渲染主循环
    let lastRenderTime = 0;
    const FRAME_INTERVAL = 1000 / 30;
    let tick = 0;

    function renderLoop(time: number) {
      animFrameRef.current = requestAnimationFrame(renderLoop);

      if (!isVisibleRef.current) return;
      if (time - lastRenderTime < FRAME_INTERVAL) return;
      lastRenderTime = time;
      tick++;

      if (controlsRef.current) {
        controlsRef.current.update();
      }

      // 飞线流光彗星粒子
      if (cometGroupRef.current && cometGroupRef.current.children.length > 0) {
        cometGroupRef.current.children.forEach((child, idx) => {
          const arc = (child as any)._arcData as MapArcItem;
          if (arc && arc.curve) {
            const t = (tick * 0.012 + idx * 0.16) % 1;
            const pt = arc.curve.getPoint(t);
            child.position.copy(pt);
          }
        });
      }

      // 故障设备脉冲
      if (deviceGroupRef.current) {
        const scale = 1 + Math.sin(tick * 0.08) * 0.18;
        deviceGroupRef.current.children.forEach((obj) => {
          if ((obj as any)._isErrorHalo) {
            obj.scale.set(scale, 1, scale);
          }
        });
      }

      if (rendererRef.current && sceneRef.current && cameraRef.current) {
        rendererRef.current.render(sceneRef.current, cameraRef.current);
      }
    }

    animFrameRef.current = requestAnimationFrame(renderLoop);

    // 11. 页面切走休眠
    const handleVis = () => {
      isVisibleRef.current = !document.hidden;
    };
    document.addEventListener('visibilitychange', handleVis);

    return () => {
      cancelAnimationFrame(animFrameRef.current);
      document.removeEventListener('visibilitychange', handleVis);
      ro.disconnect();
      if (rendererRef.current && rendererRef.current.domElement) {
        rendererRef.current.dispose();
        rendererRef.current.domElement.remove();
      }
    };
  }, []);

  // 4. 当设备数据变更时构建 3D 光柱与节点
  useEffect(() => {
    const devGroup = deviceGroupRef.current;
    if (!devGroup) return;

    while (devGroup.children.length > 0) {
      devGroup.remove(devGroup.children[0]);
    }

    const ringGeom = new THREE.RingGeometry(0.7, 1.15, 16);
    ringGeom.rotateX(-Math.PI / 2);

    const pillarGeom = new THREE.CylinderGeometry(0.3, 0.55, 5.5, 12);
    pillarGeom.translate(0, 2.75, 0);

    const sphereGeom = new THREE.SphereGeometry(0.65, 12, 12);

    mapDevices.forEach((dev) => {
      const colorHex = dev.status === 'error' ? COLOR_ERROR : dev.status === 'warn' ? COLOR_WARN : COLOR_NORMAL;
      const colorStr = dev.status === 'error' ? '#ff4d4f' : dev.status === 'warn' ? '#fa8c16' : '#00ff88';

      const devObj = new THREE.Group();
      devObj.position.set(dev.worldX, 1.05, dev.worldZ);
      (devObj as any)._deviceData = dev;

      // 1. 底座发光环
      const ringMat = new THREE.MeshBasicMaterial({ color: colorHex, side: THREE.DoubleSide });
      const ringMesh = new THREE.Mesh(ringGeom, ringMat);
      devObj.add(ringMesh);

      // 2. 垂直全息光柱
      const pillarMat = new THREE.MeshLambertMaterial({
        color: colorHex,
        emissive: colorHex,
        emissiveIntensity: 0.35,
        transparent: true,
        opacity: 0.6,
      });
      const pillarMesh = new THREE.Mesh(pillarGeom, pillarMat);
      devObj.add(pillarMesh);

      // 3. 顶部发光微球
      const sphereMat = new THREE.MeshBasicMaterial({ color: colorHex });
      const sphereMesh = new THREE.Mesh(sphereGeom, sphereMat);
      sphereMesh.position.y = 5.5;
      devObj.add(sphereMesh);

      // 4. 故障呼吸环
      if (dev.status === 'error') {
        const errorHaloGeom = new THREE.RingGeometry(1.3, 1.7, 16);
        errorHaloGeom.rotateX(-Math.PI / 2);
        const errorHaloMat = new THREE.MeshBasicMaterial({
          color: COLOR_ERROR,
          side: THREE.DoubleSide,
          transparent: true,
          opacity: 0.75,
        });
        const errorHaloMesh = new THREE.Mesh(errorHaloGeom, errorHaloMat);
        (errorHaloMesh as any)._isErrorHalo = true;
        devObj.add(errorHaloMesh);
      }

      // 5. 悬浮文字标签 Sprite
      const texture = createTextTexture(dev.name, colorStr);
      const spriteMat = new THREE.SpriteMaterial({ map: texture, transparent: true });
      const sprite = new THREE.Sprite(spriteMat);
      sprite.scale.set(10.5, 2.6, 1);
      sprite.position.set(0, 7.2, 0);
      devObj.add(sprite);

      devGroup.add(devObj);
    });
  }, [mapDevices]);

  // 5. 当链路数据变更时构建 3D 空间抛物线
  useEffect(() => {
    const aGroup = arcGroupRef.current;
    const cGroup = cometGroupRef.current;
    if (!aGroup || !cGroup) return;

    while (aGroup.children.length > 0) aGroup.remove(aGroup.children[0]);
    while (cGroup.children.length > 0) cGroup.remove(cGroup.children[0]);

    const cometGeom = new THREE.SphereGeometry(0.55, 8, 8);

    mapArcs.forEach((arc) => {
      const isError = arc.status === 'error';
      const isTunnel = Boolean(arc.isTunnel);
      // 物理链路为科技青蓝，逻辑隧道为梦幻高维流光紫 (0xb37feb)
      const colorHex = isError ? COLOR_ERROR : isTunnel ? 0xb37feb : COLOR_NORMAL;

      // 1. 三维空间高拱底线
      const points = arc.curve.getPoints(40);
      const lineGeom = new THREE.BufferGeometry().setFromPoints(points);
      const lineMat = new THREE.LineBasicMaterial({
        color: colorHex,
        transparent: true,
        opacity: isError ? 0.75 : isTunnel ? 0.65 : 0.4,
        linewidth: isTunnel ? 2 : 1,
      });
      const line = new THREE.Line(lineGeom, lineMat);
      aGroup.add(line);

      // 2. 沿抛物线飞驰的流光彗星粒子
      const cometMat = new THREE.MeshBasicMaterial({
        color: isError ? 0xff4d4f : isTunnel ? 0xd3adf7 : 0x00f0ff,
      });
      const comet = new THREE.Mesh(cometGeom, cometMat);
      (comet as any)._arcData = arc;
      cGroup.add(comet);
    });
  }, [mapArcs]);

  // 6. 射线拾取交互
  const raycaster = useMemo(() => new THREE.Raycaster(), []);
  const mouse = useMemo(() => new THREE.Vector2(), []);

  const handlePointerMove = useCallback(
    (e: React.MouseEvent<HTMLDivElement>) => {
      const container = containerRef.current;
      const camera = cameraRef.current;
      const devGroup = deviceGroupRef.current;
      if (!container || !camera || !devGroup) return;

      const rect = container.getBoundingClientRect();
      mouse.x = ((e.clientX - rect.left) / rect.width) * 2 - 1;
      mouse.y = -((e.clientY - rect.top) / rect.height) * 2 + 1;

      raycaster.setFromCamera(mouse, camera);
      const intersects = raycaster.intersectObjects(devGroup.children, true);

      if (intersects.length > 0) {
        let topGroup: THREE.Object3D | null = intersects[0].object;
        while (topGroup && !(topGroup as any)._deviceData && topGroup.parent) {
          topGroup = topGroup.parent;
        }
        if (topGroup && (topGroup as any)._deviceData) {
          const dev = (topGroup as any)._deviceData as MapDeviceItem;
          setHoveredDevice(dev);
          container.style.cursor = 'pointer';
          return;
        }
      }

      setHoveredDevice(null);
      container.style.cursor = 'default';
    },
    [mouse, raycaster]
  );

  const handleClick = useCallback(
    (e: React.MouseEvent<HTMLDivElement>) => {
      const container = containerRef.current;
      const camera = cameraRef.current;
      const devGroup = deviceGroupRef.current;
      if (!container || !camera || !devGroup) return;

      const rect = container.getBoundingClientRect();
      mouse.x = ((e.clientX - rect.left) / rect.width) * 2 - 1;
      mouse.y = -((e.clientY - rect.top) / rect.height) * 2 + 1;

      raycaster.setFromCamera(mouse, camera);
      const intersects = raycaster.intersectObjects(devGroup.children, true);

      if (intersects.length > 0) {
        let topGroup: THREE.Object3D | null = intersects[0].object;
        while (topGroup && !(topGroup as any)._deviceData && topGroup.parent) {
          topGroup = topGroup.parent;
        }
        if (topGroup && (topGroup as any)._deviceData && onSelectNodeRef.current) {
          const dev = (topGroup as any)._deviceData as MapDeviceItem;
          if (dev.rawNode) {
            onSelectNodeRef.current(dev.rawNode);
          }
        }
      }
    },
    [mouse, raycaster]
  );

  // 控制按钮
  const handleZoomIn = () => {
    if (cameraRef.current) {
      cameraRef.current.position.multiplyScalar(0.85);
    }
  };

  const handleZoomOut = () => {
    if (cameraRef.current) {
      cameraRef.current.position.multiplyScalar(1.15);
    }
  };

  const handleResetView = () => {
    if (cameraRef.current && controlsRef.current) {
      cameraRef.current.position.set(0, 75, 82);
      cameraRef.current.lookAt(0, 0, 0);
      controlsRef.current.target.set(0, 0, 0);
      controlsRef.current.update();
    }
  };

  return (
    <div
      ref={containerRef}
      style={{
        width: '100%',
        height: '100%',
        position: 'relative',
        overflow: 'hidden',
      }}
      onMouseMove={handlePointerMove}
      onClick={handleClick}
    >
      {/* 右上角 3D 视角控制栏 */}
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
          title="推进视角 (Zoom In)"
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

        <button
          onClick={handleZoomOut}
          title="拉远视角 (Zoom Out)"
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
          title="复位 3D 全景视角"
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
        ✦ 3D 科技倾斜立体沙盘 | 左键旋转倾角 · 滚轮缩放 · 右键平移 · 点击设备联动排障
      </div>
    </div>
  );
};
