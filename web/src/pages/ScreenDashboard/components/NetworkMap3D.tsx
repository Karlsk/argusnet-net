import React, { useEffect, useRef, useState, useMemo, useCallback } from 'react';
import * as THREE from 'three';
import { OrbitControls } from 'three/examples/jsm/controls/OrbitControls.js';
import { PlusOutlined, MinusOutlined, SyncOutlined } from '@ant-design/icons';
import type { TopologyNode } from '../../../api/types';
import type { Incident } from '../../../api/alert';

// ==================== 类型定义 ====================

interface MapDeviceItem {
  id: string;
  name: string;
  rawName?: string;
  cityName?: string;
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
  incidentCount?: number;
  relatedIncidents?: Incident[];
  isDiagnosing?: boolean;
}

interface MapArcItem {
  id: string;
  status: 'normal' | 'warn' | 'error';
  fromDevId: string;
  toDevId: string;
  fromDevName?: string;
  fromRawName?: string;
  toDevName?: string;
  toRawName?: string;
  fromDevUri?: string;
  toDevUri?: string;
  curve: THREE.QuadraticBezierCurve3;
  isTunnel?: boolean;
  tunnelName?: string;
}

interface NetworkMap3DProps {
  nodes?: TopologyNode[];
  incidents?: Incident[];
  /** 当前后端正在进行 RCA 推演（status=running）的事件 ID 集合 */
  runningIncidentIds?: Set<string>;
  /** 当前选中的设备节点（用于路径聚焦） */
  selectedNode?: TopologyNode | null;
  /** 是否处于逻辑拓扑模式 */
  isLogicalMode?: boolean;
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
];

export function isIncidentMatchesDevice(inc: Incident, name: string, uri?: string): boolean {
  if (!name && !uri) return false;
  const nameUpper = (name || '').trim().toUpperCase();
  const uriUpper = (uri || '').trim().toUpperCase();

  // 1. primary_uri / affected_uris 匹配
  const allUris = [inc.primary_uri, ...(inc.affected_uris || [])].filter(Boolean);
  for (const u of allUris) {
    const uUpper = u.toUpperCase();
    if (uriUpper && (uUpper === uriUpper || uUpper.includes(uriUpper) || uriUpper.includes(uUpper))) {
      return true;
    }
    if (nameUpper && (uUpper.endsWith(`/${nameUpper}`) || uUpper.endsWith(`:${nameUpper}`) || uUpper.includes(nameUpper))) {
      return true;
    }
  }

  // 2. alerts[].entity_uri 匹配
  if (inc.alerts) {
    for (const a of inc.alerts) {
      const aUri = (a.entity_uri || '').toUpperCase();
      if (uriUpper && (aUri === uriUpper || aUri.includes(uriUpper))) return true;
      if (nameUpper && (aUri.endsWith(`/${nameUpper}`) || aUri.endsWith(`:${nameUpper}`) || aUri.includes(nameUpper))) return true;
    }
  }

  // 3. title 包含设备名（如 "BJ-CORE-01 链路抖动"）
  if (nameUpper && inc.title && inc.title.toUpperCase().includes(nameUpper)) {
    return true;
  }

  return false;
}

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
  { name: 'CSX-CORE-01', uri: 'device:CSX-CORE-01', devType: 'router' as const, status: 'normal' as const, ip: '10.99.1.1', vendor: 'Juniper', model: 'MX960' },
  { name: 'KMG-EDGE-01', uri: 'device:KMG-EDGE-01', devType: 'router' as const, status: 'error' as const, ip: '10.98.1.1', vendor: 'Cisco', model: 'NCS 5500' },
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
  incidentCount?: number;
  relatedIncidents?: Incident[];
  isDiagnosing?: boolean;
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

/**
 * 根据设备在地图上的实际归属城市坐标，将设备显示名称的前缀映射为城市中文名
 * 示例：
 *   rawName: "NJ-SCT-SW01", cityName: "北京" => "北京-SCT-SW01"
 *   rawName: "NJ-SCT-R01",  cityName: "广州" => "广州-SCT-R01"
 *   rawName: "SH-SPINE-01", cityName: "南京" => "南京-SPINE-01"
 *   rawName: "Switch01",    cityName: "武汉" => "武汉-Switch01"
 */
function formatDeviceDisplayName(rawName: string, cityName: string): string {
  if (!rawName) return cityName || '未知设备';
  const clean = rawName.trim().replace(/^device:/i, '');

  // 匹配开头的第一段（字母/数字/中文），后跟 '-' 或 '_' 分隔符及后续内容
  const match = clean.match(/^([a-zA-Z0-9\u4e00-\u9fa5]+)([-_].+)$/);
  if (match) {
    // 替换第一段为所在城市名，保留后续的角色/业务与编号
    return `${cityName}${match[2]}`;
  }

  // 若无连字符（如 Router01），直接拼接城市前缀
  return `${cityName}-${clean}`;
}

function distributeAndSpreadNodes(rawList: RawDeviceEntry[]): MapDeviceItem[] {
  const cityHitCounter = new Map<string, number>();

  return rawList.map((item, idx) => {
    const hub = matchStrategicHub(item.name);
    let lat: number;
    let lng: number;
    let assignedCity = '北京';

    if (hub) {
      assignedCity = hub.name;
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
      assignedCity = baseHub.name;
      const cycle = Math.floor(idx / STRATEGIC_HUBS.length);
      const angle = ((idx * 2.39996) + cycle * 1.2) % (Math.PI * 2);
      const offsetDist = 2.5 + cycle * 3.5;
      lat = baseHub.lat + Math.sin(angle) * offsetDist * 0.75;
      lng = baseHub.lng + Math.cos(angle) * offsetDist;
    }

    const [worldX, worldZ] = geoTo3D(lng, lat);
    const displayName = formatDeviceDisplayName(item.name, assignedCity);

    return {
      id: item.uri || `device-${idx}`,
      name: displayName,
      rawName: item.name,
      cityName: assignedCity,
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
      incidentCount: item.incidentCount,
      relatedIncidents: item.relatedIncidents,
      isDiagnosing: item.isDiagnosing,
    };
  });
}

// 颜色定义
const COLOR_NORMAL = 0x00ff88;
const COLOR_WARN = 0xfa8c16;
const COLOR_ERROR = 0xff4d4f;
const COLOR_DIAGNOSING = 0xb37feb; // 赛博 AI 智算高维紫
const COLOR_DIAGNOSING_CYAN = 0x00f0ff; // 电光青蓝配合

// 文字 Sprite 纹理缓存
const textTextureCache = new Map<string, THREE.CanvasTexture>();

function createTextTexture(
  text: string,
  color: string,
  incidentCount: number = 0,
  badgeBgColor: string = '#fa8c16',
  isDiagnosing: boolean = false
): THREE.CanvasTexture {
  const key = `${text}_${color}_${incidentCount}_${badgeBgColor}_${isDiagnosing}`;
  if (textTextureCache.has(key)) return textTextureCache.get(key)!;

  const canvas = document.createElement('canvas');
  canvas.width = 256;
  canvas.height = 72;
  const ctx = canvas.getContext('2d');
  if (ctx) {
    ctx.clearRect(0, 0, 256, 72);

    // 1. 主名称底框
    ctx.fillStyle = isDiagnosing ? 'rgba(28, 12, 54, 0.94)' : 'rgba(6, 15, 32, 0.86)';
    ctx.roundRect(10, 14, 236, 48, 8);
    ctx.fill();

    ctx.strokeStyle = isDiagnosing ? '#b37feb' : color;
    ctx.lineWidth = isDiagnosing ? 2.5 : 2;
    ctx.stroke();

    // 2. 设备名称文本
    ctx.font = 'bold 20px "Inter", "PingFang SC", sans-serif';
    ctx.fillStyle = '#ffffff';
    ctx.textAlign = 'center';
    ctx.textBaseline = 'middle';
    ctx.fillText(text, 128, 38);

    // 3. 右上角徽标：诊断中显示专属 ⚡ AI 诊断中，否则显示普通告警 Badge
    if (isDiagnosing) {
      const bx = 188;
      const by = 15;
      const bw = 96;
      const bh = 22;

      ctx.save();
      ctx.shadowColor = '#b37feb';
      ctx.shadowBlur = 12;
      ctx.fillStyle = '#722ed1';
      ctx.beginPath();
      ctx.roundRect(bx - bw / 2, by - bh / 2, bw, bh, 11);
      ctx.fill();

      ctx.strokeStyle = '#00f0ff';
      ctx.lineWidth = 1.5;
      ctx.stroke();

      ctx.shadowBlur = 0;
      ctx.font = 'bold 11px "Inter", "PingFang SC", sans-serif';
      ctx.fillStyle = '#ffffff';
      ctx.textAlign = 'center';
      ctx.textBaseline = 'middle';
      ctx.fillText('⚡ AI 诊断中', bx, by + 0.5);
      ctx.restore();
    } else if (incidentCount > 0) {
      const badgeText = incidentCount > 9 ? '9+' : String(incidentCount);
      const bx = 226;
      const by = 16;
      const radius = 13;

      // 阴影发光光晕
      ctx.shadowColor = badgeBgColor;
      ctx.shadowBlur = 10;
      ctx.fillStyle = badgeBgColor;
      ctx.beginPath();
      ctx.arc(bx, by, radius, 0, Math.PI * 2);
      ctx.fill();
      ctx.shadowBlur = 0; // 重置阴影

      // 白色微外边框
      ctx.strokeStyle = '#ffffff';
      ctx.lineWidth = 2;
      ctx.stroke();

      // Badge 数字
      ctx.font = 'bold 13px "Inter", sans-serif';
      ctx.fillStyle = '#ffffff';
      ctx.textAlign = 'center';
      ctx.textBaseline = 'middle';
      ctx.fillText(badgeText, bx, by + 0.5);
    }
  }

  const texture = new THREE.CanvasTexture(canvas);
  texture.minFilter = THREE.LinearFilter;
  textTextureCache.set(key, texture);
  return texture;
}

// ==================== 主组件 (3D 科技倾斜立体沙盘) ====================

export const NetworkMap3D: React.FC<NetworkMap3DProps> = ({
  nodes = [],
  incidents = [],
  runningIncidentIds = new Set(),
  selectedNode = null,
  isLogicalMode = false,
  onSelectNode,
}) => {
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

  // 1. 归一化设备列表 (关联实时 Incidents，计算告警级别与 Badge 数量，以及 AI 诊断态)
  const mapDevices: MapDeviceItem[] = useMemo(() => {
    const deviceNodes = nodes.filter((n) => {
      const labels = (n._labels as string[]) || [];
      const uri = (n.uri as string) || '';
      return labels.includes('Device') || uri.startsWith('device:') || n.hostname || n.device_type;
    });

    if (deviceNodes.length === 0) {
      const defaultWithIncidents: RawDeviceEntry[] = DEFAULT_RAW_DEVICES.map((d, i) => {
        const matched = incidents.filter((inc) => isIncidentMatchesDevice(inc, d.name, d.uri));
        // 如果没有特定匹配，给处于警告/错误的设备关联部分 incident
        const finalIncidents = matched.length > 0 ? matched : (d.status !== 'normal' && incidents[i % incidents.length] ? [incidents[i % incidents.length]] : []);
        const count = finalIncidents.length;
        const hasCritical = finalIncidents.some((x) => x.severity === 'critical' || x.severity === 'major');
        const st: 'normal' | 'warn' | 'error' = hasCritical || d.status === 'error' ? 'error' : (count > 0 || d.status === 'warn' ? 'warn' : 'normal');

        const isDiagnosing = finalIncidents.some((inc) => runningIncidentIds.has(inc.id));

        return {
          ...d,
          status: st,
          incidentCount: count,
          relatedIncidents: finalIncidents,
          isDiagnosing,
        };
      });
      return distributeAndSpreadNodes(defaultWithIncidents);
    }

    const rawList: RawDeviceEntry[] = deviceNodes.map((n, idx) => {
      const name = (n.name as string) || (n.hostname as string) || (n.uri as string) || `Device-${idx + 1}`;
      const uri = (n.uri as string) || `device:${name}`;
      const devType = resolveDeviceType(n);
      const statusRaw = String(n.status || '').toLowerCase();

      // 关联 Incident
      const matchedIncidents = (incidents || []).filter((inc) => isIncidentMatchesDevice(inc, name, uri));
      const count = matchedIncidents.length;
      const hasCriticalOrMajor = matchedIncidents.some(
        (i) => i.severity === 'critical' || i.severity === 'major'
      );
      const hasWarnOrMinor = matchedIncidents.some(
        (i) => i.severity === 'warning' || i.severity === 'minor' || i.severity === 'info'
      );

      let status: 'normal' | 'warn' | 'error' = 'normal';
      if (hasCriticalOrMajor || statusRaw === 'down' || statusRaw === 'error' || statusRaw === 'critical') {
        status = 'error';
      } else if (hasWarnOrMinor || count > 0 || statusRaw === 'warn' || statusRaw === 'warning') {
        status = 'warn'; // 有事件或告警时显示黄色
      }

      const isDiagnosing = matchedIncidents.some((inc) => runningIncidentIds.has(inc.id));

      return {
        name,
        uri,
        devType,
        status,
        ip: (n.ip as string) || (n.management_ip as string) || (n.mgmt_ip as string),
        vendor: (n.vendor as string) || (n.manufacturer as string),
        model: (n.model as string) || (n.hw_model as string),
        rawNode: n,
        incidentCount: count,
        relatedIncidents: matchedIncidents,
        isDiagnosing,
      };
    });

    return distributeAndSpreadNodes(rawList);
  }, [nodes, incidents, runningIncidentIds]);

  // 2. 提取 3D 高拱抛物线飞线 (支持物理链路与逻辑隧道严格双模隔离 + 双向多重边分轨偏移)
  const mapArcs: MapArcItem[] = useMemo(() => {
    const devMap = new Map<string, MapDeviceItem>();
    mapDevices.forEach((d) => {
      devMap.set(d.uri, d);
      devMap.set(d.uri.toUpperCase(), d);
      devMap.set(d.name, d);
      devMap.set(d.name.toUpperCase(), d);
      if (d.rawName) {
        devMap.set(d.rawName, d);
        devMap.set(d.rawName.toUpperCase(), d);
        devMap.set(`device:${d.rawName.toUpperCase()}`, d);
      }
      devMap.set(d.id, d);
      devMap.set(d.id.toUpperCase(), d);
    });

    // 严格按当前拓扑维度 (isLogicalMode) 分离提取链路与逻辑隧道
    const lineNodes = nodes.filter((n) => {
      const labels = (n._labels as string[]) || [];
      const uri = (n.uri as string) || '';
      const isTunnelNode =
        labels.includes('Tunnel') ||
        labels.includes('VPN') ||
        uri.startsWith('tunnel:') ||
        uri.startsWith('vpn:') ||
        Boolean(n.tunnel_id || n.tunnel_name);

      if (isLogicalMode) {
        return isTunnelNode;
      } else {
        // 物理拓扑模式：排除纯逻辑隧道，只保留物理链路
        return !isTunnelNode && (labels.includes('Link') || uri.startsWith('link:') || Boolean(n.src_device || n.source_node || n.from));
      }
    });

    type PendingRawArc = {
      id: string;
      status: 'normal' | 'warn' | 'error';
      srcDev: MapDeviceItem;
      dstDev: MapDeviceItem;
      isTunnel: boolean;
      tunnelName?: string;
      pairKey: string;
    };

    const pendingArcs: PendingRawArc[] = [];

    lineNodes.forEach((l, idx) => {
      const isTunnel = Boolean(
        isLogicalMode ||
        ((l._labels as string[]) || []).includes('Tunnel') ||
        ((l.uri as string) || '').startsWith('tunnel:') ||
        Boolean(l.tunnel_id || l.tunnel_name)
      );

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
          (d) =>
            d.name.toUpperCase() === cleanSrc ||
            d.name.toUpperCase().replace(/^DEVICE:/, '') === cleanSrc ||
            (d.rawName && (
              d.rawName.toUpperCase() === cleanSrc ||
              d.rawName.toUpperCase().replace(/^DEVICE:/, '') === cleanSrc
            ))
        );
      const dstDev =
        devMap.get(`device:${cleanDst}`) ||
        devMap.get(cleanDst) ||
        Array.from(devMap.values()).find(
          (d) =>
            d.name.toUpperCase() === cleanDst ||
            d.name.toUpperCase().replace(/^DEVICE:/, '') === cleanDst ||
            (d.rawName && (
              d.rawName.toUpperCase() === cleanDst ||
              d.rawName.toUpperCase().replace(/^DEVICE:/, '') === cleanDst
            ))
        );

      if (srcDev && dstDev && srcDev.uri !== dstDev.uri) {
        const isDown = String(l.status).toLowerCase() === 'down';
        const pairKey = [srcDev.id, dstDev.id].sort().join('---');

        pendingArcs.push({
          id: (l.uri as string) || `arc-${idx}`,
          status: isDown ? 'error' : 'normal',
          srcDev,
          dstDev,
          isTunnel,
          tunnelName: String(l.tunnel_name || l.name || l.tunnel_id || ''),
          pairKey,
        });
      }
    });

    // 优雅保底飞线：当拓扑未提供成对连接时生成符合维度的保底飞线
    if (pendingArcs.length === 0 && mapDevices.length > 1) {
      const maxCount = isLogicalMode ? Math.min(mapDevices.length, 8) : Math.min(mapDevices.length, 12);
      for (let i = 0; i < maxCount; i++) {
        const d1 = mapDevices[i];
        // 逻辑隧道跨跃大跨度节点连接，物理链路以邻居环网连接
        const step = isLogicalMode ? Math.floor(maxCount / 2) || 1 : 1;
        const d2 = mapDevices[(i + step) % maxCount];
        if (d1.id === d2.id) continue;

        const hasErr = d1.status === 'error' || d2.status === 'error';
        const pairKey = [d1.id, d2.id].sort().join('---');

        pendingArcs.push({
          id: `arc-auto-${isLogicalMode ? 'tunnel' : 'link'}-${i}`,
          status: hasErr ? 'error' : 'normal',
          srcDev: d1,
          dstDev: d2,
          isTunnel: isLogicalMode,
          tunnelName: isLogicalMode ? `SRv6-Policy-Tunnel-${i + 1}` : undefined,
          pairKey,
        });
      }
    }

    // 按无向设备对 pairKey 进行分组，为同一对设备间的双向/多重链路计算空间分轨偏移
    const pairGroups = new Map<string, PendingRawArc[]>();
    pendingArcs.forEach((item) => {
      const list = pairGroups.get(item.pairKey) || [];
      list.push(item);
      pairGroups.set(item.pairKey, list);
    });

    const arcs: MapArcItem[] = [];

    pairGroups.forEach((groupItems) => {
      const totalInPair = groupItems.length;

      groupItems.forEach((item, idxInPair) => {
        const p1 = new THREE.Vector3(item.srcDev.worldX, 1.2, item.srcDev.worldZ);
        const p2 = new THREE.Vector3(item.dstDev.worldX, 1.2, item.dstDev.worldZ);

        const dist = Math.hypot(p2.x - p1.x, p2.z - p1.z);
        // 基础拱高 (逻辑隧道 Overlay 业务通道拱起更高)
        const baseArchHeight = item.isTunnel ? Math.min(dist * 0.58, 28) : Math.min(dist * 0.42, 22);

        // 计算从 p1 到 p2 在 XZ 地平面上的垂直法线方向，用于分轨微侧移
        const dx = p2.x - p1.x;
        const dz = p2.z - p1.z;
        const len = Math.hypot(dx, dz) || 1;
        const nx = -dz / len;
        const nz = dx / len;

        let lateralOffset = 0;
        let heightOffset = 0;

        if (totalInPair === 2) {
          // 双向对称车道分轨（左/右分道 + 错落高度），彻底避免完全几何重合
          const laneSpread = Math.min(dist * 0.08 + 1.2, 3.2);
          lateralOffset = (idxInPair === 0 ? 1 : -1) * laneSpread;
          heightOffset = idxInPair === 0 ? 1.5 : -1.0;
        } else if (totalInPair > 2) {
          // 3 条及以上多重平行链路 (LAG 聚合口 / 多条 Policy 隧道)，像彩虹桥般展开
          const offsetIndex = idxInPair - (totalInPair - 1) / 2;
          const laneSpread = Math.min(dist * 0.06 + 0.9, 2.4);
          lateralOffset = offsetIndex * laneSpread;
          heightOffset = offsetIndex * 1.8;
        }

        const midPoint = new THREE.Vector3(
          (p1.x + p2.x) / 2 + nx * lateralOffset,
          1.2 + baseArchHeight + heightOffset,
          (p1.z + p2.z) / 2 + nz * lateralOffset
        );

        const curve = new THREE.QuadraticBezierCurve3(p1, midPoint, p2);

        arcs.push({
          id: item.id,
          status: item.status,
          fromDevId: item.srcDev.id,
          toDevId: item.dstDev.id,
          fromDevName: item.srcDev.name,
          fromRawName: item.srcDev.rawName,
          toDevName: item.dstDev.name,
          toRawName: item.dstDev.rawName,
          fromDevUri: item.srcDev.uri,
          toDevUri: item.dstDev.uri,
          curve,
          isTunnel: item.isTunnel,
          tunnelName: item.tunnelName,
        });
      });
    });

    // 如果当前有选中的焦点节点，优先保留与焦点节点直连的高亮链路，防止被截断
    const selName = String(selectedNode?.name || selectedNode?.hostname || '').toUpperCase().trim();
    const selRawName = String((selectedNode as any)?.rawName || '').toUpperCase().trim();
    const selUri = String(selectedNode?.uri || '').toUpperCase().trim();

    arcs.sort((a, b) => {
      const aHit =
        (selName && (a.fromDevName?.toUpperCase() === selName || a.toDevName?.toUpperCase() === selName)) ||
        (selRawName && (a.fromRawName?.toUpperCase() === selRawName || a.toRawName?.toUpperCase() === selRawName)) ||
        (selUri && (a.fromDevUri?.toUpperCase() === selUri || a.toDevUri?.toUpperCase() === selUri));
      const bHit =
        (selName && (b.fromDevName?.toUpperCase() === selName || b.toDevName?.toUpperCase() === selName)) ||
        (selRawName && (b.fromRawName?.toUpperCase() === selRawName || b.toRawName?.toUpperCase() === selRawName)) ||
        (selUri && (b.fromDevUri?.toUpperCase() === selUri || b.toDevUri?.toUpperCase() === selUri));
      if (aHit && !bHit) return -1;
      if (!aHit && bHit) return 1;
      return 0;
    });

    // 放宽限制至最多 64 条
    return arcs.slice(0, 64);
  }, [nodes, mapDevices, isLogicalMode, selectedNode]);

  // 2.2 计算当前选中设备直连的飞线（隧道/链路）与对端设备集合 (精确匹配)
  const { relatedArcs, peerDeviceNames, peerDeviceCount } = useMemo(() => {
    if (!selectedNode) {
      return { relatedArcs: [] as MapArcItem[], peerDeviceNames: new Set<string>(), peerDeviceCount: 0 };
    }
    const cleanStr = (s?: unknown) =>
      String(s || '')
        .toUpperCase()
        .trim()
        .replace(/^DEVICE:/, '');

    const targetName = cleanStr(selectedNode.name || selectedNode.hostname);
    const targetRawName = cleanStr((selectedNode as any)?.rawName);
    const targetUri = cleanStr(selectedNode.uri);
    const targetId = cleanStr(selectedNode.id);

    const matches = (id?: unknown, name?: unknown, uri?: unknown, rawName?: unknown) => {
      const uId = cleanStr(id);
      const uName = cleanStr(name);
      const uUri = cleanStr(uri);
      const uRaw = cleanStr(rawName);

      if (targetId && (uId === targetId || uName === targetId || uUri === targetId || uRaw === targetId)) return true;
      if (targetUri && (uUri === targetUri || uName === targetUri || uId === targetUri || uRaw === targetUri)) return true;
      if (targetName && (uName === targetName || uUri === targetName || uId === targetName || uRaw === targetName)) return true;
      if (targetRawName && (uName === targetRawName || uUri === targetRawName || uId === targetRawName || uRaw === targetRawName)) return true;
      return false;
    };

    const related: MapArcItem[] = [];
    const peerNames = new Set<string>();
    const peerIds = new Set<string>();

    mapArcs.forEach((arc) => {
      const srcMatch = matches(arc.fromDevId, arc.fromDevName, arc.fromDevUri, arc.fromRawName);
      const dstMatch = matches(arc.toDevId, arc.toDevName, arc.toDevUri, arc.toRawName);

      if (srcMatch || dstMatch) {
        related.push(arc);
        if (srcMatch) {
          // 使用唯一标识 (URI / ID) 去重统计真实对端设备数量
          const peerKey = arc.toDevUri || arc.toDevId || arc.toRawName || arc.toDevName;
          if (peerKey) peerIds.add(String(peerKey).toUpperCase());

          // 将各种别名存入 peerNames 供 3D 渲染高亮匹配
          if (arc.toDevName) peerNames.add(arc.toDevName.toUpperCase());
          if (arc.toRawName) peerNames.add(arc.toRawName.toUpperCase());
          if (arc.toDevId) peerNames.add(arc.toDevId.toUpperCase());
        }
        if (dstMatch) {
          // 使用唯一标识 (URI / ID) 去重统计真实对端设备数量
          const peerKey = arc.fromDevUri || arc.fromDevId || arc.fromRawName || arc.fromDevName;
          if (peerKey) peerIds.add(String(peerKey).toUpperCase());

          // 将各种别名存入 peerNames 供 3D 渲染高亮匹配
          if (arc.fromDevName) peerNames.add(arc.fromDevName.toUpperCase());
          if (arc.fromRawName) peerNames.add(arc.fromRawName.toUpperCase());
          if (arc.fromDevId) peerNames.add(arc.fromDevId.toUpperCase());
        }
      }
    });

    return {
      relatedArcs: related,
      peerDeviceNames: peerNames,
      peerDeviceCount: peerIds.size,
    };
  }, [selectedNode, mapArcs]);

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

      // 飞线流光彗星粒子 (聚焦关联飞线加速流动)
      if (cometGroupRef.current && cometGroupRef.current.children.length > 0) {
        cometGroupRef.current.children.forEach((child, idx) => {
          const arc = (child as any)._arcData as MapArcItem;
          const speedMul = (child as any)._speedMultiplier || 1.0;
          if (arc && arc.curve) {
            const t = (tick * 0.012 * speedMul + idx * 0.16) % 1;
            const pt = arc.curve.getPoint(t);
            child.position.copy(pt);
          }
        });
      }

      // 全网设备底座全息呼吸脉冲光环 (正常设备平缓优雅，异常设备强烈警示，聚焦设备高频动态光环)
      if (deviceGroupRef.current) {
        const fastWave = Math.sin(tick * 0.08); // 快速脉冲 (异常设备)
        const slowWave = Math.sin(tick * 0.035); // 平缓优雅呼吸 (正常绿色设备)
        const focusWave = Math.sin(tick * 0.1); // 聚焦设备高频动态脉冲

        deviceGroupRef.current.children.forEach((devObj) => {
          devObj.children.forEach((child) => {
            // 1. 常规呼吸光环 (正常设备呼吸，告警设备急促，选中设备更具动感)
            if ((child as any)._isHalo) {
              const isAbnormal = (child as any)._isAbnormal;
              const isSelected = (child as any)._isSelected;
              const isPeer = (child as any)._isPeer;
              const wave = isSelected ? focusWave : isAbnormal ? fastWave : slowWave;
              const scale = 1 + wave * (isSelected ? 0.32 : isPeer ? 0.24 : isAbnormal ? 0.22 : 0.12);
              const pulseRatio = 0.5 + 0.5 * wave;

              child.scale.set(scale, 1, scale);
              const mat = (child as THREE.Mesh).material as THREE.MeshBasicMaterial;
              if (mat) {
                const baseOp = (child as any)._baseOpacity || 0.45;
                mat.opacity = baseOp * (0.4 + pulseRatio * 0.6);
              }
            }

            // 2. 诊断中设备的同心雷达扫描脉冲波 (持续向外扩展并正弦衰减淡出)
            if ((child as any)._isRadarPulse) {
              const phase = (child as any)._radarPhase || 0;
              const t = (tick * 0.032 + phase) % 1; // 周期性 0 ~ 1 扩散
              const scale = 1.0 + t * 2.8; // 半径从 1.0 扩散至 3.8
              const opRatio = Math.sin(t * Math.PI); // 正弦衰减两头淡出，中段最亮
              child.scale.set(scale, 1, scale);
              const mat = (child as THREE.Mesh).material as THREE.MeshBasicMaterial;
              if (mat) {
                mat.opacity = Math.max(0, opRatio * 0.85);
              }
            }

            // 3. 诊断中垂直光柱的高能 AI 数据流吞吐呼吸
            if ((child as any)._isDiagnosingPillar) {
              const mat = (child as THREE.Mesh).material as THREE.MeshLambertMaterial;
              if (mat) {
                mat.emissiveIntensity = 0.55 + 0.35 * Math.sin(tick * 0.12);
              }
            }
          });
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

  // 4. 当设备数据或选中状态变更时构建 3D 光柱与节点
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
    const hasSelection = Boolean(selectedNode);

    mapDevices.forEach((dev) => {
      const isDiagnosing = Boolean(dev.isDiagnosing);
      const devNameUpper = dev.name.toUpperCase().trim();
      const devRawUpper = (dev.rawName || '').toUpperCase().trim();
      const devUriUpper = (dev.uri || '').toUpperCase().trim();

      const selNameUpper = String(selectedNode?.name || selectedNode?.hostname || '').toUpperCase().trim();
      const selRawUpper = String((selectedNode as any)?.rawName || '').toUpperCase().trim();
      const selUriUpper = String(selectedNode?.uri || '').toUpperCase().trim();

      const isSelected = Boolean(
        selectedNode &&
          (dev.id === selectedNode.id ||
            devNameUpper === selNameUpper ||
            (devRawUpper && (devRawUpper === selNameUpper || devRawUpper === selRawUpper)) ||
            (devNameUpper && devNameUpper === selRawUpper) ||
            devUriUpper === selUriUpper)
      );

      const isPeer = Boolean(
        selectedNode &&
          !isSelected &&
          (peerDeviceNames.has(devNameUpper) || (devRawUpper && peerDeviceNames.has(devRawUpper)))
      );
      const isDimmedDev = hasSelection && !isSelected && !isPeer;

      let colorHex = isDiagnosing
        ? COLOR_DIAGNOSING
        : dev.status === 'error'
        ? COLOR_ERROR
        : dev.status === 'warn'
        ? COLOR_WARN
        : COLOR_NORMAL;
      let colorStr = isDiagnosing
        ? '#b37feb'
        : dev.status === 'error'
        ? '#ff4d4f'
        : dev.status === 'warn'
        ? '#fa8c16'
        : '#00ff88';

      // 选中的主设备赋予电光青高亮，直连对端设备赋予亮流光紫
      if (isSelected) {
        colorHex = 0x00f0ff;
        colorStr = '#00f0ff';
      } else if (isPeer) {
        colorHex = 0xd3adf7;
        colorStr = '#d3adf7';
      }

      const devObj = new THREE.Group();
      devObj.position.set(dev.worldX, 1.05, dev.worldZ);
      (devObj as any)._deviceData = dev;

      // 1. 底座发光环
      const ringMat = new THREE.MeshBasicMaterial({
        color: colorHex,
        side: THREE.DoubleSide,
        transparent: true,
        opacity: isDimmedDev ? 0.2 : 0.85,
      });
      const ringMesh = new THREE.Mesh(ringGeom, ringMat);
      devObj.add(ringMesh);

      // 2. 垂直全息光柱
      const pillarMat = new THREE.MeshLambertMaterial({
        color: colorHex,
        emissive: colorHex,
        emissiveIntensity: isSelected ? 0.95 : isPeer ? 0.7 : isDiagnosing ? 0.75 : 0.35,
        transparent: true,
        opacity: isDimmedDev ? 0.18 : isSelected ? 0.95 : isPeer ? 0.8 : isDiagnosing ? 0.85 : 0.6,
      });
      const pillarMesh = new THREE.Mesh(pillarGeom, pillarMat);
      if (isDiagnosing) {
        (pillarMesh as any)._isDiagnosingPillar = true;
      }
      devObj.add(pillarMesh);

      // 3. 顶部发光微球 (诊断中为高能白光，选中为亮白微球)
      const sphereMat = new THREE.MeshBasicMaterial({
        color: isSelected ? 0xffffff : isDiagnosing ? 0xffffff : colorHex,
        transparent: true,
        opacity: isDimmedDev ? 0.3 : 1.0,
      });
      const sphereMesh = new THREE.Mesh(sphereGeom, sphereMat);
      sphereMesh.position.y = 5.5;
      devObj.add(sphereMesh);

      // 4. 底座全息脉冲光环 (正常呼吸 / 故障急促 / 聚焦主选与对端呼应)
      const isAbnormal = dev.status === 'error' || dev.status === 'warn';
      const haloGeom = new THREE.RingGeometry(1.3, 1.75, 16);
      haloGeom.rotateX(-Math.PI / 2);
      const baseOpacity = isSelected
        ? 0.95
        : isPeer
        ? 0.8
        : isDiagnosing
        ? 0.75
        : dev.status === 'error'
        ? 0.85
        : dev.status === 'warn'
        ? 0.7
        : 0.42;
      const haloMat = new THREE.MeshBasicMaterial({
        color: colorHex,
        side: THREE.DoubleSide,
        transparent: true,
        opacity: isDimmedDev ? 0.15 : baseOpacity,
      });
      const haloMesh = new THREE.Mesh(haloGeom, haloMat);
      haloMesh.position.y = 0.02; // 微抬高 0.02，避免 Z-fighting
      (haloMesh as any)._isHalo = true;
      (haloMesh as any)._baseOpacity = isDimmedDev ? 0.15 : baseOpacity;
      (haloMesh as any)._isAbnormal = isAbnormal;
      (haloMesh as any)._isSelected = isSelected;
      (haloMesh as any)._isPeer = isPeer;
      devObj.add(haloMesh);

      // 4.1 选中设备专属高亮外环光圈
      if (isSelected) {
        const selectRingGeom = new THREE.RingGeometry(1.9, 2.4, 24);
        selectRingGeom.rotateX(-Math.PI / 2);
        const selectRingMat = new THREE.MeshBasicMaterial({
          color: 0x00f0ff,
          side: THREE.DoubleSide,
          transparent: true,
          opacity: 0.85,
        });
        const selectRingMesh = new THREE.Mesh(selectRingGeom, selectRingMat);
        selectRingMesh.position.y = 0.03;
        (selectRingMesh as any)._isHalo = true;
        (selectRingMesh as any)._baseOpacity = 0.85;
        (selectRingMesh as any)._isSelected = true;
        devObj.add(selectRingMesh);
      }

      // 4.2 对端设备专属关联紫色呼应光圈
      if (isPeer) {
        const peerRingGeom = new THREE.RingGeometry(1.8, 2.2, 24);
        peerRingGeom.rotateX(-Math.PI / 2);
        const peerRingMat = new THREE.MeshBasicMaterial({
          color: 0xb37feb,
          side: THREE.DoubleSide,
          transparent: true,
          opacity: 0.75,
        });
        const peerRingMesh = new THREE.Mesh(peerRingGeom, peerRingMat);
        peerRingMesh.position.y = 0.03;
        (peerRingMesh as any)._isHalo = true;
        (peerRingMesh as any)._baseOpacity = 0.75;
        (peerRingMesh as any)._isPeer = true;
        devObj.add(peerRingMesh);
      }

      // 4.3 专属雷达声呐波纹脉冲环 (诊断中的设备拥有 2 道由内向外扩散的同心发光波)
      if (isDiagnosing) {
        for (let r = 0; r < 2; r++) {
          const radarGeom = new THREE.RingGeometry(0.85, 1.35, 24);
          radarGeom.rotateX(-Math.PI / 2);
          const radarMat = new THREE.MeshBasicMaterial({
            color: r === 0 ? COLOR_DIAGNOSING : COLOR_DIAGNOSING_CYAN,
            side: THREE.DoubleSide,
            transparent: true,
            opacity: 0.8,
          });
          const radarMesh = new THREE.Mesh(radarGeom, radarMat);
          radarMesh.position.y = 0.03 + r * 0.01;
          (radarMesh as any)._isRadarPulse = true;
          (radarMesh as any)._radarPhase = r * 0.5;
          devObj.add(radarMesh);
        }
      }

      // 5. 悬浮文字标签 Sprite
      const badgeBgColor = dev.status === 'error' ? '#ff4d4f' : '#fa8c16';
      const labelText = isSelected ? `★ ${dev.name}` : isPeer ? `⚡ ${dev.name}` : dev.name;
      const texture = createTextTexture(
        labelText,
        colorStr,
        dev.incidentCount || 0,
        badgeBgColor,
        isDiagnosing
      );
      const spriteMat = new THREE.SpriteMaterial({
        map: texture,
        transparent: true,
        opacity: isDimmedDev ? 0.35 : 1.0,
      });
      const sprite = new THREE.Sprite(spriteMat);
      sprite.scale.set(isSelected ? 11.5 : 10.5, isSelected ? 3.2 : 2.9, 1);
      sprite.position.set(0, isSelected ? 7.6 : 7.3, 0);
      devObj.add(sprite);

      devGroup.add(devObj);
    });
  }, [mapDevices, selectedNode, peerDeviceNames]);

  // 5. 当链路数据或选中设备变更时构建 3D 空间抛物线
  useEffect(() => {
    const aGroup = arcGroupRef.current;
    const cGroup = cometGroupRef.current;
    if (!aGroup || !cGroup) return;

    while (aGroup.children.length > 0) aGroup.remove(aGroup.children[0]);
    while (cGroup.children.length > 0) cGroup.remove(cGroup.children[0]);

    const hasSelection = Boolean(selectedNode);
    const relatedArcIdSet = new Set(relatedArcs.map((a) => a.id));

    mapArcs.forEach((arc) => {
      const isError = arc.status === 'error';
      const isTunnel = Boolean(arc.isTunnel);
      const isRelated = !hasSelection || relatedArcIdSet.has(arc.id);
      const isDimmed = hasSelection && !isRelated;

      // 关联隧道采用更鲜艳的极光白紫 (0xd3adf7)，非关联隧道弱化
      let colorHex = isError ? COLOR_ERROR : isTunnel ? 0xb37feb : COLOR_NORMAL;
      if (hasSelection && isRelated) {
        colorHex = isTunnel ? 0xd3adf7 : 0x00f0ff;
      }

      // 透明度阶梯：非关联弱化至 0.06，聚焦关联提升至 0.95，普通态 0.4~0.65
      let opacity = isError ? 0.75 : isTunnel ? 0.65 : 0.4;
      if (isDimmed) {
        opacity = 0.06;
      } else if (hasSelection && isRelated) {
        opacity = isTunnel ? 0.95 : 0.85;
      }

      // 1. 三维空间高拱底线
      const points = arc.curve.getPoints(40);
      const lineGeom = new THREE.BufferGeometry().setFromPoints(points);
      const lineMat = new THREE.LineBasicMaterial({
        color: colorHex,
        transparent: true,
        opacity,
        linewidth: hasSelection && isRelated ? (isTunnel ? 3 : 2) : isTunnel ? 2 : 1,
      });
      const line = new THREE.Line(lineGeom, lineMat);
      aGroup.add(line);

      // 2. 沿抛物线飞驰的流光彗星粒子（非关联弱化飞线隐藏彗星，消除视觉噪音）
      if (!isDimmed) {
        const cometRadius = hasSelection && isRelated ? (isTunnel ? 0.8 : 0.65) : 0.55;
        const cometGeom = new THREE.SphereGeometry(cometRadius, 8, 8);
        const cometColor = isError
          ? 0xff4d4f
          : isTunnel
          ? hasSelection && isRelated
            ? 0xffffff
            : 0xd3adf7
          : 0x00f0ff;
        const cometMat = new THREE.MeshBasicMaterial({ color: cometColor });
        const comet = new THREE.Mesh(cometGeom, cometMat);
        (comet as any)._arcData = arc;
        (comet as any)._speedMultiplier = hasSelection && isRelated ? 1.6 : 1.0;
        cGroup.add(comet);
      }
    });
  }, [mapArcs, selectedNode, relatedArcs]);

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
            onSelectNodeRef.current({
              ...dev.rawNode,
              name: dev.name,
              rawName: dev.rawName,
              cityName: dev.cityName,
            } as any);
          } else {
            onSelectNodeRef.current({
              id: dev.id,
              name: dev.name,
              rawName: dev.rawName,
              cityName: dev.cityName,
              uri: dev.uri,
              status: dev.status,
              ip: dev.ip,
              vendor: dev.vendor,
              model: dev.model,
              device_type: dev.deviceType,
            } as any);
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
      {/* 顶部中央：路径/隧道聚焦提示胶囊 */}
      {selectedNode && (
        <div
          style={{
            position: 'absolute',
            top: 14,
            left: '50%',
            transform: 'translateX(-50%)',
            zIndex: 35,
            background: 'rgba(8, 16, 36, 0.92)',
            border: isLogicalMode
              ? '1px solid rgba(179, 127, 235, 0.75)'
              : '1px solid rgba(0, 240, 255, 0.6)',
            boxShadow: isLogicalMode
              ? '0 6px 24px rgba(0, 0, 0, 0.75), 0 0 16px rgba(179, 127, 235, 0.35)'
              : '0 6px 24px rgba(0, 0, 0, 0.75), 0 0 16px rgba(0, 240, 255, 0.25)',
            borderRadius: 20,
            padding: '5px 16px',
            display: 'flex',
            alignItems: 'center',
            gap: 10,
            fontSize: 12,
            backdropFilter: 'blur(10px)',
            pointerEvents: 'auto',
          }}
        >
          <span
            style={{
              display: 'inline-block',
              width: 8,
              height: 8,
              borderRadius: '50%',
              background: isLogicalMode ? '#b37feb' : '#00f0ff',
              boxShadow: isLogicalMode ? '0 0 8px #b37feb' : '0 0 8px #00f0ff',
            }}
          />
          <span style={{ color: isLogicalMode ? '#d3adf7' : '#00f0ff', fontWeight: 700 }}>
            {isLogicalMode ? '逻辑隧道聚焦' : '链路路径聚焦'}:
          </span>
          <span style={{ color: '#ffffff', fontFamily: 'monospace', fontWeight: 700 }}>
            {String(selectedNode.name || selectedNode.hostname || selectedNode.id || '')}
          </span>
          <span style={{ color: 'rgba(210, 235, 255, 0.8)' }}>
            {relatedArcs.length > 0 ? (
              <>
                已高亮 <b style={{ color: isLogicalMode ? '#d3adf7' : '#00ff88' }}>{relatedArcs.length}</b> 条{isLogicalMode ? '逻辑隧道' : '链路'}
                {peerDeviceCount > 0 && (
                  <>（直连 <b style={{ color: '#00f0ff' }}>{peerDeviceCount}</b> 台对端设备{relatedArcs.length > peerDeviceCount ? '，含双向/多路由分轨' : ''}）</>
                )}
              </>
            ) : (
              <>暂无直连{isLogicalMode ? '隧道' : '链路'}</>
            )}
          </span>
          <button
            onClick={(e) => {
              e.stopPropagation();
              onSelectNodeRef.current?.(null as any);
            }}
            style={{
              marginLeft: 4,
              background: 'rgba(255, 255, 255, 0.12)',
              border: '1px solid rgba(255, 255, 255, 0.25)',
              borderRadius: 10,
              color: 'rgba(255, 255, 255, 0.85)',
              cursor: 'pointer',
              fontSize: 10.5,
              padding: '2px 8px',
              lineHeight: '16px',
              transition: 'all 0.2s',
            }}
            title="退出聚焦模式"
          >
            ✕ 退出聚焦
          </button>
        </div>
      )}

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
            {hoveredDevice.rawName && hoveredDevice.rawName !== hoveredDevice.name && (
              <div>原始名称: <span style={{ color: '#d3adf7', fontFamily: 'monospace' }}>{hoveredDevice.rawName}</span></div>
            )}
            <div>实体 URI: <span style={{ color: '#00f0ff', fontFamily: 'monospace' }}>{hoveredDevice.uri}</span></div>
            <div>所属城市: <span style={{ color: '#00ff88' }}>{hoveredDevice.cityName || '核心节点'}</span></div>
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
