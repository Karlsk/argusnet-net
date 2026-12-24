package engine

import "gitlab.com/pml/network-digital-twin/internal/assembler"

// ---------------------------------------------------------------------------
// 两个典型全层图：跨层穿透图与 Link 属性桥接图。
// 引擎用例、场景用例与旧版 golden 对比共用同一份定义，避免多处内联后各自漂移。
// ---------------------------------------------------------------------------

// crossLayerGraph 返回跨层穿透图，覆盖物理、协议、隧道、SegmentList、VPN、Network_Slice 与 SPOF。
// 约定以 device:Core-R01 为故障源、深度 2 分析。
func crossLayerGraph() ([]assembler.Node, []assembler.Relation) {
	nodes := []assembler.Node{
		{Labels: []string{"Resource", "Device"}, URI: "device:Core-R01", Props: map[string]any{"name": "Core-R01", "serial_number": "Core-R01"}},
		{Labels: []string{"Resource", "Device"}, URI: "device:Peer-R02", Props: map[string]any{"name": "Peer-R02", "serial_number": "Peer-R02"}},
		{Labels: []string{"Device"}, URI: "device:Core-R03", Props: map[string]any{"name": "Core-R03", "serial_number": "Core-R03"}},
		{Labels: []string{"Device"}, URI: "device:Ingress-01", Props: map[string]any{"name": "Ingress-01"}},
		{Labels: []string{"Device"}, URI: "device:Egress-01", Props: map[string]any{"name": "Egress-01"}},
		{Labels: []string{"Interface"}, URI: "iface:Core-R01_GE1/0/1", Props: map[string]any{"name": "GE1/0/1", "device_serial": "Core-R01"}},
		{Labels: []string{"Link"}, URI: "link:Core-R01_GE1/0/1--Peer-R02_GE1/0/1", Props: map[string]any{"bandwidth": "100G", "source_node": "Core-R01", "dest_node": "Peer-R02"}},
		{Labels: []string{"ISIS"}, URI: "isis:100_GE1/0/1", Props: map[string]any{"process": "100"}},
		{Labels: []string{"BGP"}, URI: "bgp:192.168.1.2", Props: map[string]any{"peer_ip": "192.168.1.2"}},
		// Tunnel 1: 端点直接命中 Core-R01
		{Labels: []string{"Tunnel"}, URI: "tunnel:T1", Props: map[string]any{"name": "SRv6-Policy-01", "src_device": "device:Core-R01"}},
		{Labels: []string{"VPN"}, URI: "vpn:V1", Props: map[string]any{"name": "Finance-L3VPN", "vpn_id": "V1"}},
		// Tunnel 2: 通过 SegmentList.hops ([]any 模拟 PG17 JSONB 反序列化) 穿透命中 Core-R01
		{Labels: []string{"SegmentList"}, URI: "segment_list:SL1", Props: map[string]any{"hops": []any{"device:Ingress-01", "Core-R01", "device:Egress-01"}}},
		{Labels: []string{"Tunnel"}, URI: "tunnel:T2", Props: map[string]any{"name": "SRv6-Policy-02", "src_device": "device:Ingress-01", "dst_device": "device:Egress-01"}},
		{Labels: []string{"VPN"}, URI: "vpn:V2", Props: map[string]any{"name": "Cloud-L3VPN", "vpn_id": "V2"}},
		// Network_Slice: S1 硬中断、S2 has_protection=true 降级、S3 path_count=float64(2) JSONB 回归降级
		{Labels: []string{"Network_Slice"}, URI: "slice:S1", Props: map[string]any{"name": "Critical-Fin-Slice", "vpn_id": "V1", "has_protection": false}},
		{Labels: []string{"Network_Slice"}, URI: "slice:S2", Props: map[string]any{"name": "Video-Slice", "vpn_id": "V1", "has_protection": true}},
		{Labels: []string{"Network_Slice"}, URI: "slice:S3", Props: map[string]any{"name": "Cloud-Slice", "vpn_id": "V2", "path_count": float64(2)}},
	}
	rels := []assembler.Relation{
		// 物理与协议图边（含反向边测试无向 BFS）
		{Type: "HAS_INTERFACE", From: "device:Core-R01", To: "iface:Core-R01_GE1/0/1"},
		{Type: "ENDPOINT", From: "link:Core-R01_GE1/0/1--Peer-R02_GE1/0/1", To: "iface:Core-R01_GE1/0/1"},
		{Type: "RUNS_ISIS", From: "iface:Core-R01_GE1/0/1", To: "isis:100_GE1/0/1"},
		{Type: "BGP_PEER", From: "bgp:192.168.1.2", To: "device:Core-R01"}, // 入向边验证无向遍历
		// Peer-R02 仅连接 Core-R01 与 Core-R03，Core-R01 故障后剩余 1 条 CONNECTS_TO -> SPOF
		{Type: "CONNECTS_TO", From: "device:Core-R01", To: "device:Peer-R02"},
		{Type: "CONNECTS_TO", From: "device:Peer-R02", To: "device:Core-R03"},
		// 传输与业务关联
		{Type: "TUNNEL_FOR", From: "tunnel:T1", To: "vpn:V1"},
		{Type: "SEGMENT_LIST_OF", From: "segment_list:SL1", To: "tunnel:T2"},
		{Type: "TUNNEL_FOR", From: "tunnel:T2", To: "vpn:V2"},
	}
	return nodes, rels
}

// linkBridgeGraph 返回纯属性桥接图（无 CONNECTS_TO / HAS_INTERFACE 图边），
// 覆盖 Link 桥接 BFS、Link 级 SPOF 与无 Network_Slice 时的 Tunnel_Service 回退。
// 约定以 device:SRC 为故障源、深度 1 分析。
func linkBridgeGraph() ([]assembler.Node, []assembler.Relation) {
	nodes := []assembler.Node{
		{Labels: []string{"Device"}, URI: "device:SRC", Props: map[string]any{"serial_number": "SRC"}},
		{Labels: []string{"Device"}, URI: "device:PEER_SPOF", Props: map[string]any{"hostname": "PEER_SPOF"}},
		{Labels: []string{"Device"}, URI: "device:PEER_SAFE", Props: map[string]any{"name": "PEER_SAFE"}},
		{Labels: []string{"Device"}, URI: "device:UP1", Props: map[string]any{"name": "UP1"}},
		{Labels: []string{"Device"}, URI: "device:UP2", Props: map[string]any{"name": "UP2"}},
		// 接口前缀匹配（无 device_serial）
		{Labels: []string{"Interface"}, URI: "iface:SRC_GE0/0/1", Props: map[string]any{"name": "GE0/0/1"}},
		// PEER_SPOF 有 2 条链路（1 条连 SRC，1 条连 UP1 -> 剩余 1 条 -> 触发 SPOF）
		{Labels: []string{"Link"}, URI: "link:SRC--PEER_SPOF", Props: map[string]any{"source_node": "SRC", "dest_node": "PEER_SPOF"}},
		{Labels: []string{"Link"}, URI: "link:PEER_SPOF--UP1", Props: map[string]any{"source_node": "PEER_SPOF", "dest_node": "UP1"}},
		// PEER_SAFE 有 3 条链路（1 条连 SRC，2 条分别连 UP1/UP2 -> 剩余 2 条 -> 不触发 SPOF）
		{Labels: []string{"Link"}, URI: "link:SRC--PEER_SAFE", Props: map[string]any{"source_node": "SRC", "dest_node": "PEER_SAFE"}},
		{Labels: []string{"Link"}, URI: "link:PEER_SAFE--UP1", Props: map[string]any{"source_node": "PEER_SAFE", "dest_node": "UP1"}},
		{Labels: []string{"Link"}, URI: "link:PEER_SAFE--UP2", Props: map[string]any{"source_node": "PEER_SAFE", "dest_node": "UP2"}},
		// 无 Network_Slice，回退将 Tunnel 评估为 Tunnel_Service（测试 float64 path_count、backup 名称与单路径中断）
		{Labels: []string{"Tunnel"}, URI: "tunnel:T_FLOAT", Props: map[string]any{"src_device": "SRC", "path_count": float64(2)}},
		{Labels: []string{"Tunnel"}, URI: "tunnel:T_BACKUP", Props: map[string]any{"dst_device": "SRC", "name": "srv6-backup-policy"}},
		{Labels: []string{"Tunnel"}, URI: "tunnel:T_SINGLE", Props: map[string]any{"tunnel_id": "tun-SRC-01", "path_count": float64(1)}},
		// SegmentList 使用 []string hops
		{Labels: []string{"SegmentList"}, URI: "segment_list:SL_STR", Props: map[string]any{"hops": []string{"device:SRC", "device:UP1"}}},
		{Labels: []string{"Tunnel"}, URI: "tunnel:T_SEG", Props: map[string]any{"name": "seg-tun", "path_count": int(1)}},
	}
	rels := []assembler.Relation{
		{Type: "SEGMENT_LIST_OF", From: "segment_list:SL_STR", To: "tunnel:T_SEG"},
	}
	return nodes, rels
}
