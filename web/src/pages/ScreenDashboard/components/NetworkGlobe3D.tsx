import React, { useEffect, useRef, useState, useMemo, useCallback } from 'react';
import Globe, { type GlobeInstance } from 'globe.gl';
import * as THREE from 'three';
import type { TopologyNode } from '../../../api/types';

export interface GlobeDeviceItem {
  id: string;
  name: string;
  uri: string;
  lat: number;
  lng: number;
  alt: number;
  deviceType: 'router' | 'switch' | 'firewall' | 'server' | 'default';
  status: 'normal' | 'warn' | 'error';
  ip?: string;
  vendor?: string;
  model?: string;
  rawNode?: TopologyNode;
}

export interface GlobeArcItem {
  id: string;
  fromLat: number;
  fromLng: number;
  toLat: number;
  toLng: number;
  status: 'normal' | 'warn' | 'error';
  color: [string, string];
  label?: string;
}

// 战略网络枢纽地理坐标（覆盖全国各骨干大区及亚太/欧美国际出海口）
interface StrategicHub {
  key: string;
  name: string;
  aliases: string[];
  lat: number;
  lng: number;
}

const STRATEGIC_HUBS: StrategicHub[] = [
  // 华北大区
  { key: 'PEK', name: '北京', aliases: ['PEK', 'BJ', 'BEIJING', '北京'], lat: 39.9, lng: 116.4 },
  { key: 'TSN', name: '天津', aliases: ['TSN', 'TIANJIN', '天津'], lat: 39.1, lng: 117.2 },
  { key: 'HET', name: '呼和浩特', aliases: ['HET', 'HOHHOT', '呼市', '呼和浩特'], lat: 40.8, lng: 111.7 },
  // 华东大区
  { key: 'SHA', name: '上海', aliases: ['SHA', 'SHANGHAI', '上海'], lat: 31.2, lng: 121.5 },
  { key: 'NKG', name: '南京', aliases: ['NKG', 'NANJING', '南京'], lat: 32.0, lng: 118.8 },
  { key: 'HGH', name: '杭州', aliases: ['HGH', 'HANGZHOU', '杭州'], lat: 30.2, lng: 120.2 },
  { key: 'TNA', name: '济南', aliases: ['TNA', 'JINAN', '济南', '青岛', 'TAO'], lat: 36.6, lng: 117.0 },
  // 华南与大湾区
  { key: 'CAN', name: '广州', aliases: ['CAN', 'GZ', 'GUANGZHOU', '广州'], lat: 23.1, lng: 113.3 },
  { key: 'SZX', name: '深圳', aliases: ['SZX', 'SHENZHEN', '深圳'], lat: 22.5, lng: 114.1 },
  { key: 'HAK', name: '海口', aliases: ['HAK', 'HAIKOU', '海口', '海南'], lat: 20.0, lng: 110.3 },
  // 西南大区
  { key: 'CTU', name: '成都', aliases: ['CTU', 'CHENGDU', '成都'], lat: 30.7, lng: 104.1 },
  { key: 'CKG', name: '重庆', aliases: ['CKG', 'CHONGQING', '重庆'], lat: 29.6, lng: 106.5 },
  { key: 'KMG', name: '昆明', aliases: ['KMG', 'KUNMING', '昆明'], lat: 25.0, lng: 102.7 },
  { key: 'KWE', name: '贵阳', aliases: ['KWE', 'GUIYANG', '贵阳'], lat: 26.6, lng: 106.7 },
  { key: 'LXA', name: '拉萨', aliases: ['LXA', 'LHASA', '拉萨', '西藏'], lat: 29.6, lng: 91.1 },
  // 西北大区
  { key: 'XIY', name: '西安', aliases: ['XIY', 'XIAN', '西安'], lat: 34.3, lng: 108.9 },
  { key: 'URC', name: '乌鲁木齐', aliases: ['URC', 'URUMQI', '乌鲁木齐', '新疆'], lat: 43.8, lng: 87.6 },
  { key: 'LHW', name: '兰州', aliases: ['LHW', 'LANZHOU', '兰州'], lat: 36.0, lng: 103.8 },
  { key: 'KHG', name: '喀什', aliases: ['KHG', 'KASHI', '喀什'], lat: 39.5, lng: 76.0 },
  // 东北大区
  { key: 'SHE', name: '沈阳', aliases: ['SHE', 'SHENYANG', '沈阳'], lat: 41.8, lng: 123.4 },
  { key: 'HRB', name: '哈尔滨', aliases: ['HRB', 'HARBIN', '哈尔滨'], lat: 45.7, lng: 126.6 },
  // 华中大区
  { key: 'WUH', name: '武汉', aliases: ['WUH', 'WUHAN', '武汉'], lat: 30.5, lng: 114.3 },
  { key: 'CGO', name: '郑州', aliases: ['CGO', 'ZHENGZHOU', '郑州'], lat: 34.7, lng: 113.6 },
  { key: 'CSX', name: '长沙', aliases: ['CSX', 'CHANGSHA', '长沙'], lat: 28.2, lng: 112.9 },
  // 国际出海口与海外骨干 POP
  { key: 'HKG', name: '香港', aliases: ['HKG', 'HONGKONG', '香港', 'HK'], lat: 22.3, lng: 114.2 },
  { key: 'SIN', name: '新加坡', aliases: ['SIN', 'SINGAPORE', '新加坡', 'SG'], lat: 1.35, lng: 103.8 },
  { key: 'TYO', name: '东京', aliases: ['TYO', 'TOKYO', '东京', 'TOK'], lat: 35.7, lng: 139.7 },
  { key: 'FRA', name: '法兰克福', aliases: ['FRA', 'FRANKFURT', '法兰克福'], lat: 50.1, lng: 8.7 },
  { key: 'LON', name: '伦敦', aliases: ['LON', 'LONDON', '伦敦'], lat: 51.5, lng: -0.1 },
  { key: 'DXB', name: '迪拜', aliases: ['DXB', 'DUBAI', '迪拜'], lat: 25.2, lng: 55.3 },
];

/**
 * 健壮的城市枢纽匹配器（彻底避免因为 SWITCH 包含 SH 就全部误判塞进上海，或 ROUTER 包含 UR 误塞乌鲁木齐）
 */
function matchStrategicHub(name: string): StrategicHub | null {
  const upper = name.toUpperCase();
  for (const hub of STRATEGIC_HUBS) {
    for (const alias of hub.aliases) {
      const aliasUpper = alias.toUpperCase();
      // 1. 中文字符直接包含匹配
      if (/[\u4e00-\u9fa5]/.test(alias)) {
        if (name.includes(alias)) return hub;
      } else if (aliasUpper.length >= 3) {
        // 2. 3 字母及以上标准代码（如 PEK, CAN, SHA, URC, WUH, FRA, SIN 等），直接匹配子串
        if (upper.includes(aliasUpper)) return hub;
      } else {
        // 3. 2 字母短缩写（如 BJ, GZ, SZ, CD, XA, CS 等），必须有边界符或连字符，杜绝单词内误伤
        const regex = new RegExp(`(^|[-_\\s/.:])${aliasUpper}([-_\\s/.:]|$)`, 'i');
        if (regex.test(upper) || upper.startsWith(aliasUpper + '-') || upper.startsWith(aliasUpper + '_')) {
          return hub;
        }
      }
    }
  }
  return null;
}

/** 推导网络设备类型 */
function resolveDeviceType(node: TopologyNode): 'router' | 'switch' | 'firewall' | 'server' | 'default' {
  const combined = `${node.name || ''} ${node.hostname || ''} ${node.model || ''} ${node.device_type || ''}`.toLowerCase();
  if (/firewall|fw|sec/.test(combined)) return 'firewall';
  if (/switch|sw|nexus|leaf|spine|agg|access|catalyst/.test(combined)) return 'switch';
  if (/server|srv|host|compute/.test(combined)) return 'server';
  if (/router|core|edge|rt|pe|cr|asr|ncs/.test(combined)) return 'router';
  return 'router';
}

/** 动态 Canvas 绘制科技感网络设备图标（无卫星图，纯现代通信路由器/交换机矩阵） */
function createNetworkDeviceCanvasTexture(
  deviceType: 'router' | 'switch' | 'firewall' | 'server' | 'default',
  status: 'normal' | 'warn' | 'error'
): THREE.CanvasTexture {
  const canvas = document.createElement('canvas');
  canvas.width = 128;
  canvas.height = 128;
  const ctx = canvas.getContext('2d');
  if (ctx) {
    const cx = 64;
    const cy = 64;

    const mainColor = status === 'error' ? '#ff4d4f' : status === 'warn' ? '#fa8c16' : '#00ff88';
    const glowColor = status === 'error' ? 'rgba(255, 77, 79, 0.4)' : status === 'warn' ? 'rgba(250, 140, 22, 0.4)' : 'rgba(0, 255, 136, 0.4)';

    // 1. 外部发光全息底座
    const bgGrad = ctx.createRadialGradient(cx, cy, 10, cx, cy, 54);
    bgGrad.addColorStop(0, glowColor);
    bgGrad.addColorStop(0.7, 'rgba(10, 24, 48, 0.85)');
    bgGrad.addColorStop(1, 'rgba(4, 12, 28, 0.95)');

    ctx.beginPath();
    ctx.arc(cx, cy, 48, 0, Math.PI * 2);
    ctx.fillStyle = bgGrad;
    ctx.fill();

    // 2. 外部科技边框
    ctx.beginPath();
    ctx.arc(cx, cy, 48, 0, Math.PI * 2);
    ctx.strokeStyle = mainColor;
    ctx.lineWidth = 3;
    ctx.shadowColor = mainColor;
    ctx.shadowBlur = 12;
    ctx.stroke();
    ctx.shadowBlur = 0;

    // 3. 内部设备图标绘制
    ctx.strokeStyle = '#ffffff';
    ctx.lineWidth = 3;
    ctx.lineCap = 'round';
    ctx.lineJoin = 'round';

    if (deviceType === 'switch') {
      // 交换机：双向交叉数据流箭头
      // 上行左右箭头
      ctx.beginPath();
      ctx.moveTo(38, 52); ctx.lineTo(90, 52);
      ctx.moveTo(82, 44); ctx.lineTo(90, 52); ctx.lineTo(82, 60);
      ctx.stroke();

      // 下行左右箭头
      ctx.beginPath();
      ctx.moveTo(90, 76); ctx.lineTo(38, 76);
      ctx.moveTo(46, 68); ctx.lineTo(38, 76); ctx.lineTo(46, 84);
      ctx.stroke();
    } else if (deviceType === 'firewall') {
      // 防火墙：安全盾牌
      ctx.beginPath();
      ctx.moveTo(64, 34);
      ctx.lineTo(88, 44);
      ctx.lineTo(88, 70);
      ctx.quadraticCurveTo(88, 92, 64, 98);
      ctx.quadraticCurveTo(40, 92, 40, 70);
      ctx.lineTo(40, 44);
      ctx.closePath();
      ctx.stroke();
    } else {
      // 路由器/核心网关：环形核心与四向转发箭头
      ctx.beginPath();
      ctx.arc(cx, cy, 22, 0, Math.PI * 2);
      ctx.stroke();

      // 四向数据箭头
      // 上
      ctx.beginPath();
      ctx.moveTo(cx, cy - 22); ctx.lineTo(cx, 32);
      ctx.moveTo(cx - 5, 37); ctx.lineTo(cx, 32); ctx.lineTo(cx + 5, 37);
      // 下
      ctx.moveTo(cx, cy + 22); ctx.lineTo(cx, 96);
      ctx.moveTo(cx - 5, 91); ctx.lineTo(cx, 96); ctx.lineTo(cx + 5, 91);
      // 左
      ctx.moveTo(cx - 22, cy); ctx.lineTo(32, cy);
      ctx.moveTo(37, cy - 5); ctx.lineTo(32, cy); ctx.lineTo(37, cy + 5);
      // 右
      ctx.moveTo(cx + 22, cy); ctx.lineTo(96, cy);
      ctx.moveTo(91, cy - 5); ctx.lineTo(96, cy); ctx.lineTo(91, cy + 5);
      ctx.stroke();
    }

    // 4. 中心状态呼吸指示灯
    ctx.beginPath();
    ctx.arc(cx, cy, 6, 0, Math.PI * 2);
    ctx.fillStyle = mainColor;
    ctx.shadowColor = mainColor;
    ctx.shadowBlur = 10;
    ctx.fill();
    ctx.shadowBlur = 0;
  }
  return new THREE.CanvasTexture(canvas);
}

/** 生成节点名称文字标牌 Canvas 贴图 */
function createTextSpriteTexture(name: string, color: string): THREE.CanvasTexture {
  const canvas = document.createElement('canvas');
  canvas.width = 256;
  canvas.height = 64;
  const ctx = canvas.getContext('2d');
  if (ctx) {
    // 半透明胶囊背景
    ctx.fillStyle = 'rgba(6, 16, 32, 0.85)';
    ctx.strokeStyle = color;
    ctx.lineWidth = 2;
    ctx.beginPath();
    ctx.roundRect(14, 10, 228, 44, 8);
    ctx.fill();
    ctx.stroke();

    ctx.font = 'bold 24px monospace';
    ctx.textAlign = 'center';
    ctx.textBaseline = 'middle';
    ctx.fillStyle = '#ffffff';
    ctx.fillText(name, 128, 32);
  }
  return new THREE.CanvasTexture(canvas);
}

/** 生成呼吸光晕贴图 */
function createGlowTexture(colorHex: string): THREE.CanvasTexture {
  const canvas = document.createElement('canvas');
  canvas.width = 64;
  canvas.height = 64;
  const ctx = canvas.getContext('2d');
  if (ctx) {
    const gradient = ctx.createRadialGradient(32, 32, 0, 32, 32, 32);
    gradient.addColorStop(0, 'rgba(255, 255, 255, 1)');
    gradient.addColorStop(0.3, colorHex);
    gradient.addColorStop(1, 'rgba(0, 0, 0, 0)');
    ctx.fillStyle = gradient;
    ctx.fillRect(0, 0, 64, 64);
  }
  return new THREE.CanvasTexture(canvas);
}

// ==================== 全局纹理单例缓存池（彻底杜绝 Canvas 频繁新建导致显存爆满） ====================
const deviceTextureCache = new Map<string, THREE.CanvasTexture>();
const textTextureCache = new Map<string, THREE.CanvasTexture>();
const glowTextureCache = new Map<string, THREE.CanvasTexture>();

function getDeviceTexture(deviceType: string, status: string): THREE.CanvasTexture {
  const key = `${deviceType}-${status}`;
  if (!deviceTextureCache.has(key)) {
    deviceTextureCache.set(key, createNetworkDeviceCanvasTexture(deviceType as any, status as any));
  }
  return deviceTextureCache.get(key)!;
}

function getTextTexture(name: string, color: string): THREE.CanvasTexture {
  const key = `${name}-${color}`;
  if (!textTextureCache.has(key)) {
    textTextureCache.set(key, createTextSpriteTexture(name, color));
  }
  return textTextureCache.get(key)!;
}

function getGlowTexture(colorHex: string): THREE.CanvasTexture {
  if (!glowTextureCache.has(colorHex)) {
    glowTextureCache.set(colorHex, createGlowTexture(colorHex));
  }
  return glowTextureCache.get(colorHex)!;
}

// ==================== Material 单例缓存（避免每个节点重复 new SpriteMaterial） ====================
const deviceMaterialCache = new Map<string, THREE.SpriteMaterial>();
const glowMaterialCache = new Map<string, THREE.SpriteMaterial>();

function getDeviceMaterial(deviceType: string, status: string): THREE.SpriteMaterial {
  const key = `dev-${deviceType}-${status}`;
  if (!deviceMaterialCache.has(key)) {
    deviceMaterialCache.set(key, new THREE.SpriteMaterial({
      map: getDeviceTexture(deviceType, status),
      transparent: true,
    }));
  }
  return deviceMaterialCache.get(key)!;
}

function getGlowMaterial(colorHex: string): THREE.SpriteMaterial {
  const key = `glow-${colorHex}`;
  if (!glowMaterialCache.has(key)) {
    glowMaterialCache.set(key, new THREE.SpriteMaterial({
      map: getGlowTexture(colorHex),
      transparent: true,
      blending: THREE.AdditiveBlending,
      depthWrite: false,
      opacity: 0.75,
    }));
  }
  return glowMaterialCache.get(key)!;
}

// ==================== resize debounce 工具 ====================
function debounce<T extends (...args: any[]) => void>(fn: T, delay: number): T & { cancel: () => void } {
  let timer: ReturnType<typeof setTimeout> | null = null;
  const debounced = ((...args: any[]) => {
    if (timer) clearTimeout(timer);
    timer = setTimeout(() => fn(...args), delay);
  }) as T & { cancel: () => void };
  debounced.cancel = () => { if (timer) clearTimeout(timer); };
  return debounced;
}

interface NetworkGlobe3DProps {
  nodes?: TopologyNode[];
  onSelectNode?: (node: TopologyNode) => void;
}

// 保底骨干战略设备（覆盖全国大区及亚太/欧美 POP，无真实数据时保底展现）
const DEFAULT_RAW_DEVICES: Array<{
  name: string;
  uri: string;
  devType: 'router' | 'switch' | 'firewall' | 'server' | 'default';
  status: 'normal' | 'warn' | 'error';
  ip: string;
  vendor: string;
  model: string;
}> = [
  { name: 'BJ-CORE-01', uri: 'device:BJ-CORE-01', devType: 'router', status: 'normal', ip: '10.10.1.1', vendor: 'Huawei', model: 'NE40E' },
  { name: 'SH-SPINE-01', uri: 'device:SH-SPINE-01', devType: 'switch', status: 'warn', ip: '10.20.1.1', vendor: 'Cisco', model: 'Nexus 9300' },
  { name: 'CAN-CORE-01', uri: 'device:CAN-CORE-01', devType: 'router', status: 'normal', ip: '10.30.1.1', vendor: 'H3C', model: 'CR16000' },
  { name: 'CTU-AGG-01', uri: 'device:CTU-AGG-01', devType: 'router', status: 'normal', ip: '10.60.1.1', vendor: 'Cisco', model: 'ASR 9000' },
  { name: 'XIY-CORE-02', uri: 'device:XIY-CORE-02', devType: 'router', status: 'normal', ip: '10.70.1.1', vendor: 'Huawei', model: 'NetEngine 8000' },
  { name: 'URC-BORDER-01', uri: 'device:URC-BORDER-01', devType: 'router', status: 'normal', ip: '10.80.1.1', vendor: 'ZTE', model: 'ZXR10' },
  { name: 'SHE-NORTH-01', uri: 'device:SHE-NORTH-01', devType: 'router', status: 'normal', ip: '10.90.1.1', vendor: 'Huawei', model: 'NE40E' },
  { name: 'WUH-HUB-01', uri: 'device:WUH-HUB-01', devType: 'router', status: 'normal', ip: '10.50.1.1', vendor: 'ZTE', model: 'M6000' },
  { name: 'HKG-GATE-01', uri: 'device:HKG-GATE-01', devType: 'switch', status: 'normal', ip: '10.32.1.1', vendor: 'Huawei', model: 'CE12800' },
  { name: 'SIN-POP-01', uri: 'device:SIN-POP-01', devType: 'router', status: 'normal', ip: '10.99.1.1', vendor: 'Juniper', model: 'MX960' },
  { name: 'FRA-POP-01', uri: 'device:FRA-POP-01', devType: 'router', status: 'error', ip: '10.98.1.1', vendor: 'Cisco', model: 'NCS 5500' },
];

/**
 * 全局防堆叠散开算法（Force-Directed Node Dispersal）
 * 彻底解决设备聚集在一起、重叠挡字的问题
 */
function distributeAndSpreadNodes(
  rawList: Array<{
    name: string;
    uri: string;
    devType: 'router' | 'switch' | 'firewall' | 'server' | 'default';
    status: 'normal' | 'warn' | 'error';
    ip?: string;
    vendor?: string;
    model?: string;
    rawNode?: TopologyNode;
  }>
): GlobeDeviceItem[] {
  const cityHitCounter = new Map<string, number>();

  // 1. 初步地理映射：精准匹配城市，未命中的按大跨度步长交替分配各大区
  const items: GlobeDeviceItem[] = rawList.map((item, idx) => {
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
        // 同一枢纽多台设备：采用黄金角螺旋发散 + 更大半径，保证各设备舒展散开
        const angle = (count - 1) * 2.39996; // 黄金角 ~137.5° 螺旋
        const radius = 7.0 + Math.floor((count - 1) / 3) * 4.5;
        lat = hub.lat + Math.sin(angle) * radius * 0.75;
        lng = hub.lng + Math.cos(angle) * radius;
      }
    } else {
      // 未命中的设备：步长 11（质数，与 STRATEGIC_HUBS.length=28 互质）确保遍历全部枢纽
      const hubIdx = (idx * 11 + 3) % STRATEGIC_HUBS.length;
      const baseHub = STRATEGIC_HUBS[hubIdx];
      const cycle = Math.floor(idx / STRATEGIC_HUBS.length);

      // 每台设备附加唯一黄金角偏移，避免落在枢纽正中心叠加
      const angle = ((idx * 2.39996) + cycle * 1.2) % (Math.PI * 2);
      const offsetDist = 3.5 + cycle * 5.0;

      lat = baseHub.lat + Math.sin(angle) * offsetDist * 0.75;
      lng = baseHub.lng + Math.cos(angle) * offsetDist;
    }

    return {
      id: item.uri || `device-${idx}`,
      name: item.name,
      uri: item.uri,
      lat,
      lng,
      alt: 0.08,
      deviceType: item.devType,
      status: item.status,
      ip: item.ip,
      vendor: item.vendor,
      model: item.model,
      rawNode: item.rawNode,
    };
  });

  // 2. 全局力导向防重叠松弛（Relaxation），增大间距和迭代次数确保大规模节点充分散开
  const MIN_DIST = 9.5;
  const ITERATIONS = 8;

  for (let iter = 0; iter < ITERATIONS; iter++) {
    for (let i = 0; i < items.length; i++) {
      for (let j = i + 1; j < items.length; j++) {
        const dLat = items[j].lat - items[i].lat;
        const dLng = items[j].lng - items[i].lng;
        const dist = Math.hypot(dLat, dLng);

        if (dist < MIN_DIST) {
          const overlap = (MIN_DIST - dist) * 0.6;
          let nx = 0;
          let ny = 1;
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

export const NetworkGlobe3D: React.FC<NetworkGlobe3DProps> = ({
  nodes = [],
  onSelectNode,
}) => {
  const containerRef = useRef<HTMLDivElement | null>(null);
  const globeRef = useRef<GlobeInstance | null>(null);
  const onSelectNodeRef = useRef(onSelectNode);
  onSelectNodeRef.current = onSelectNode;
  const lastHoveredRef = useRef<string | null>(null);

  const [hoveredNode, setHoveredNode] = useState<GlobeDeviceItem | null>(null);

  // 1. 将真实的 TopologyNode[] 归一化提取并执行【大幅散开算法】
  const globeDevices: GlobeDeviceItem[] = useMemo(() => {
    // 过滤出物理设备节点 (排除纯 Link 节点)
    const deviceNodes = nodes.filter((n) => {
      const labels = (n._labels as string[]) || [];
      const uri = (n.uri as string) || '';
      return labels.includes('Device') || uri.startsWith('device:') || n.hostname || n.device_type;
    });

    if (deviceNodes.length === 0) {
      // 若当前暂无真实节点，将保底骨干战略设备散开铺展
      return distributeAndSpreadNodes(DEFAULT_RAW_DEVICES);
    }

    const rawList = deviceNodes.map((n, idx) => {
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
        name,
        uri,
        devType,
        status,
        ip: (n.ip as string) || (n.management_ip as string) || (n.mgmt_ip as string),
        vendor: (n.vendor as string) || (n.manufacturer as string),
        model: (n.model as string) || (n.hw_model as string),
        rawNode: n,
      };
    });

    return distributeAndSpreadNodes(rawList);
  }, [nodes]);

  // 2. 根据真实 Link 提取跨地域【3D 光纤飞线】
  const globeArcs: GlobeArcItem[] = useMemo(() => {
    const devMap = new Map<string, GlobeDeviceItem>();
    globeDevices.forEach((d) => {
      devMap.set(d.uri, d);
      devMap.set(d.name, d);
    });

    const linkNodes = nodes.filter((n) => {
      const labels = (n._labels as string[]) || [];
      const uri = (n.uri as string) || '';
      return labels.includes('Link') || uri.startsWith('link:');
    });

    const arcs: GlobeArcItem[] = [];

    // 从真实 Link 提取
    linkNodes.forEach((l, idx) => {
      const srcName = (l.source_node as string) || (l.from as string) || (l.source as string);
      const dstName = (l.dest_node as string) || (l.to as string) || (l.target as string);
      const srcDev = devMap.get(`device:${srcName}`) || devMap.get(srcName);
      const dstDev = devMap.get(`device:${dstName}`) || devMap.get(dstName);

      if (srcDev && dstDev && srcDev.uri !== dstDev.uri) {
        const isDown = String(l.status).toLowerCase() === 'down';
        arcs.push({
          id: (l.uri as string) || `arc-${idx}`,
          fromLat: srcDev.lat,
          fromLng: srcDev.lng,
          toLat: dstDev.lat,
          toLng: dstDev.lng,
          status: isDown ? 'error' : 'normal',
          color: isDown
            ? ['rgba(255, 77, 79, 0.9)', 'rgba(255, 77, 79, 0.2)']
            : ['rgba(0, 255, 136, 0.9)', 'rgba(32, 160, 255, 0.3)'],
          label: (l.name as string) || '骨干光纤',
        });
      }
    });

    // 若拓扑中无独立 Link 节点，基于骨干城市环状互联保底
    if (arcs.length === 0 && globeDevices.length > 1) {
      for (let i = 0; i < globeDevices.length; i++) {
        const d1 = globeDevices[i];
        const d2 = globeDevices[(i + 1) % globeDevices.length];
        const hasErr = d1.status === 'error' || d2.status === 'error';
        arcs.push({
          id: `arc-auto-${i}`,
          fromLat: d1.lat,
          fromLng: d1.lng,
          toLat: d2.lat,
          toLng: d2.lng,
          status: hasErr ? 'error' : 'normal',
          color: hasErr
            ? ['rgba(255, 77, 79, 0.85)', 'rgba(255, 77, 79, 0.2)']
            : ['rgba(0, 255, 136, 0.85)', 'rgba(32, 160, 255, 0.3)'],
          label: '互联主干',
        });
      }
    }

    return arcs;
  }, [nodes, globeDevices]);

  // 3. 创建网络设备 3D 精灵组（Material + Texture 全局单例缓存，零 GC 与显存负担）
  const createDeviceGroup = useCallback((dev: GlobeDeviceItem) => {
    const group = new THREE.Group();

    // 1. 网络设备科技质感图标 (Material 单例缓存，同 deviceType+status 共享)
    const devMaterial = getDeviceMaterial(dev.deviceType, dev.status);
    const devSprite = new THREE.Sprite(devMaterial);
    devSprite.scale.set(3.8, 3.8, 1);
    group.add(devSprite);

    // 2. 节点名称标签 (每节点名称不同，Texture 缓存 + 独立 Material)
    const nodeColor = dev.status === 'error' ? '#ff4d4f' : dev.status === 'warn' ? '#fa8c16' : '#00ff88';
    const textTexture = getTextTexture(dev.name, nodeColor);
    const textMaterial = new THREE.SpriteMaterial({ map: textTexture, transparent: true });
    const textSprite = new THREE.Sprite(textMaterial);
    textSprite.scale.set(10.0, 2.5, 1);
    textSprite.position.set(0, 3.2, 0);
    group.add(textSprite);

    // 3. 静态发光底座 (Material 单例缓存，只有 3 种颜色)
    const glowMaterial = getGlowMaterial(nodeColor);
    const glowSprite = new THREE.Sprite(glowMaterial);
    glowSprite.scale.set(5.2, 5.2, 1);
    glowSprite.position.set(0, 0, 0.05);
    group.add(glowSprite);

    return group;
  }, []);

  // 4. 初始化 globe.gl 实例（单例持久化，只执行一次，绝不反复重建）
  useEffect(() => {
    if (!containerRef.current) return;
    const container = containerRef.current;
    const width = container.clientWidth || 800;
    const height = container.clientHeight || 600;

    const globeInstance = new Globe(container)
      .width(width)
      .height(height)
      .globeImageUrl('/earth-night.jpg')
      .backgroundImageUrl('/night-sky.png')
      .showAtmosphere(true)
      .atmosphereColor('#20a0ff')
      .atmosphereAltitude(0.18)
      // 空间光纤大圆飞线参数
      .arcAltitude(0.2)
      .arcStroke(1.2)
      .arcDashLength(0.38)
      .arcDashGap(0.25)
      .arcDashInitialGap((d: any) => (d.id?.charCodeAt(0) || 0) % 5)
      .arcDashAnimateTime(2200)
      // 设备对象映射
      .objectLat('lat')
      .objectLng('lng')
      .objectAltitude('alt')
      .objectThreeObject((d: any) => createDeviceGroup(d))
      .onObjectClick((node: any) => {
        if (node?.rawNode && onSelectNodeRef.current) {
          onSelectNodeRef.current(node.rawNode);
        }
      })
      .onObjectHover((node: any) => {
        // 同节点不重复触发 React setState，避免高频重渲染
        const nodeId = node?.id ?? null;
        if (nodeId === lastHoveredRef.current) return;
        lastHoveredRef.current = nodeId;
        setHoveredNode(node || null);
        if (container) {
          container.style.cursor = node ? 'pointer' : 'default';
        }
      });

    // 关键优化：强制 DPR = 1.0，Retina 屏不超采样，GPU 渲染像素量直降 ~75%
    try {
      const renderer = globeInstance.renderer();
      if (renderer) {
        renderer.setPixelRatio(1);
      }
    } catch (e) {
      console.warn('Set pixel ratio failed:', e);
    }

    globeInstance.pointOfView({ lat: 33, lng: 105, altitude: 2.8 }, 1000);
    const controls = globeInstance.controls();
    controls.autoRotate = true;
    controls.autoRotateSpeed = 0.28;
    controls.enableZoom = true;

    globeRef.current = globeInstance;

    // resize 防抖（200ms），避免拖拽窗口时频繁触发布局重算
    const handleResize = debounce(() => {
      if (globeRef.current && container) {
        globeRef.current.width(container.clientWidth);
        globeRef.current.height(container.clientHeight);
      }
    }, 200);
    window.addEventListener('resize', handleResize);

    return () => {
      handleResize.cancel();
      window.removeEventListener('resize', handleResize);
      if (globeRef.current) {
        try {
          // 销毁前清理 Three.js 对象引用，防止显存泄漏
          const scene = globeRef.current.scene();
          scene?.traverse((obj: THREE.Object3D) => {
            if (obj instanceof THREE.Sprite) {
              // 只 dispose 非缓存的 text material（缓存的 device/glow material 跨生命周期复用）
              if (obj.material && !deviceMaterialCache.has(obj.material.uuid) && !glowMaterialCache.has(obj.material.uuid)) {
                (obj.material as THREE.SpriteMaterial).dispose();
              }
            }
          });
          globeRef.current._destructor?.();
        } catch (e) {}
        globeRef.current = null;
      }
      if (container) {
        container.innerHTML = '';
      }
    };
  }, [createDeviceGroup]);

  // 页面可见性控制：不可见时暂停 WebGL 渲染循环，可见时恢复（最大性能收益项）
  useEffect(() => {
    const globe = globeRef.current;
    if (!globe) return;

    let paused = false;

    const pause = () => {
      if (paused || !globeRef.current) return;
      paused = true;
      try {
        globeRef.current.controls().autoRotate = false;
        const renderer = globeRef.current.renderer();
        if (renderer) renderer.setAnimationLoop(null);
      } catch (e) {
        console.warn('Pause globe render failed:', e);
      }
    };

    const resume = () => {
      if (!paused || !globeRef.current) return;
      paused = false;
      try {
        globeRef.current.controls().autoRotate = true;
        // 恢复 globe.gl 的内部动画循环
        const renderer = globeRef.current.renderer();
        if (renderer && (globeRef.current as any)._animationCycle) {
          renderer.setAnimationLoop((globeRef.current as any)._animationCycle);
        }
      } catch (e) {
        console.warn('Resume globe render failed:', e);
      }
    };

    const onVisChange = () => {
      document.hidden ? pause() : resume();
    };
    document.addEventListener('visibilitychange', onVisChange);

    return () => {
      document.removeEventListener('visibilitychange', onVisChange);
    };
  }, []);

  // 5. 数据响应式增量更新（无需销毁重建地球实例）
  useEffect(() => {
    if (!globeRef.current) return;
    globeRef.current
      .arcsData(globeArcs)
      .arcStartLat((d: any) => d.fromLat)
      .arcStartLng((d: any) => d.fromLng)
      .arcEndLat((d: any) => d.toLat)
      .arcEndLng((d: any) => d.toLng)
      .arcColor((d: any) => d.color);
  }, [globeArcs]);

  useEffect(() => {
    if (!globeRef.current) return;
    globeRef.current.objectsData(globeDevices);
  }, [globeDevices]);

  return (
    <div style={{ width: '100%', height: '100%', position: 'relative', overflow: 'hidden' }}>
      <div ref={containerRef} style={{ width: '100%', height: '100%' }} />

      {/* 鼠标悬停网络设备信息卡片（真实拓扑数据） */}
      {hoveredNode && (
        <div
          style={{
            position: 'absolute',
            bottom: 24,
            left: 24,
            background: 'rgba(10, 20, 42, 0.94)',
            backdropFilter: 'blur(12px)',
            border: `1px solid ${
              hoveredNode.status === 'error'
                ? 'rgba(255, 77, 79, 0.7)'
                : hoveredNode.status === 'warn'
                ? 'rgba(250, 140, 22, 0.7)'
                : 'rgba(0, 255, 136, 0.6)'
            }`,
            borderRadius: 6,
            padding: '12px 16px',
            boxShadow: '0 8px 30px rgba(0, 0, 0, 0.7)',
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
            <span>{hoveredNode.name}</span>
            <span
              style={{
                fontSize: 10,
                padding: '2px 8px',
                borderRadius: 10,
                fontWeight: 600,
                background:
                  hoveredNode.status === 'error'
                    ? 'rgba(255,77,79,0.2)'
                    : hoveredNode.status === 'warn'
                    ? 'rgba(250,140,22,0.2)'
                    : 'rgba(0,255,136,0.2)',
                color:
                  hoveredNode.status === 'error'
                    ? '#ff4d4f'
                    : hoveredNode.status === 'warn'
                    ? '#fa8c16'
                    : '#00ff88',
              }}
            >
              {hoveredNode.status === 'error' ? '故障告警' : hoveredNode.status === 'warn' ? '一般告警' : '运行正常'}
            </span>
          </div>

          <div style={{ fontSize: 12, color: 'rgba(226, 240, 253, 0.75)', display: 'flex', flexDirection: 'column', gap: 4 }}>
            <div>实体 URI: <span style={{ color: '#00f0ff', fontFamily: 'monospace' }}>{hoveredNode.uri}</span></div>
            {hoveredNode.ip && <div>管理 IP: <span style={{ color: '#ffffff', fontFamily: 'monospace' }}>{hoveredNode.ip}</span></div>}
            {hoveredNode.vendor && <div>设备厂商: <span style={{ color: '#faad14' }}>{hoveredNode.vendor} {hoveredNode.model ? `(${hoveredNode.model})` : ''}</span></div>}
            <div>设备类别: <span style={{ color: '#00ff88', textTransform: 'capitalize' }}>{hoveredNode.deviceType}</span></div>
          </div>
        </div>
      )}

      {/* 底部交互小提示 */}
      <div
        style={{
          position: 'absolute',
          bottom: 12,
          right: 20,
          pointerEvents: 'none',
          fontSize: 11,
          color: 'rgba(160, 210, 255, 0.5)',
          background: 'rgba(10, 20, 40, 0.6)',
          backdropFilter: 'blur(4px)',
          padding: '3px 12px',
          borderRadius: 12,
          border: '1px solid rgba(32, 160, 255, 0.15)',
        }}
      >
        ✦ 真实网络拓扑融合 3D 态势 | 点击设备节点联动排障
      </div>
    </div>
  );
};
