package handlers

import (
	"context"
	"slices"
	"time"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

// 本文件是 Batfish 导出样本的用例表，用例由 TestBatfishExportHandler_Golden 执行，样本在 testdata/batfish。

// goldenCollectedAt 是样本里配置历史的固定采集时间。
var goldenCollectedAt = time.Date(2026, 1, 10, 8, 0, 0, 0, time.UTC)

// 样本里预置的设备配置文本。
const (
	goldenCfgShared = "sysname PE-A\n#\ninterface GE0/0/1\n ip address 10.1.0.1 30\n#\nreturn\n"
	goldenCfgCJK    = "sysname 核心-01\n#\nvlan 100\n name 办公网\n#\nreturn\n"
	goldenCfgR2     = "sysname R2\n#\ninterface GE1/0/2\n ip address 10.0.0.2 30\n#\nreturn\n"
	goldenCfgR4     = "sysname R4\n#\ninterface GE1/0/1\n ip address 10.0.0.4 30\n#\nreturn\n"
	goldenCfgA      = "sysname R1\n#\ninterface GE0/0/1\n ip address 192.168.0.1 24\n#\nreturn\n"
	goldenCfgB      = "sysname R1\n#\ninterface GE0/0/1\n ip address 192.168.0.11 24\n#\nreturn\n"
	goldenCfgC      = "sysname R2\n#\ninterface GE0/0/2\n ip address 192.168.0.2 24\n#\nreturn\n"
)

// batfishGoldenConfig 是一条预置的设备配置历史，Blob 的哈希由内容算出。
type batfishGoldenConfig struct {
	deviceURI    string
	deviceName   string
	snapshotName string
	content      string
	collectedAt  time.Time
}

// batfishGoldenCase 是一个导出样本用例：图里写入 nodes 与 rels，再导出 snapshot。
type batfishGoldenCase struct {
	name string
	// snapshot 是被导出的快照名，空串表示在线图 default。
	snapshot string
	nodes    []assembler.Node
	rels     []assembler.Relation
	// configs 为空且没有 extraHistories 时不注入配置仓储。
	configs []batfishGoldenConfig
	// extraHistories 让配置仓储额外返回这些历史，用来构造哈希为空或指向不存在 Blob 的记录。
	extraHistories []repository.DeviceConfigHistory
	// querier 不为空时顶替图驱动，用来构造 PGMemoryGraph 不会返回的数据形态。
	querier batfishGraphQuerier
}

// batfishGoldenConfigRepo 在内存仓储之上追加指定的历史记录。
type batfishGoldenConfigRepo struct {
	*repository.MemDeviceConfigRepository
	extra []repository.DeviceConfigHistory
}

func (r *batfishGoldenConfigRepo) ListSnapshotConfigs(ctx context.Context, snapshotName string) ([]repository.DeviceConfigHistory, error) {
	histories, err := r.MemDeviceConfigRepository.ListSnapshotConfigs(ctx, snapshotName)
	if err != nil {
		return nil, err
	}
	return append(histories, r.extra...), nil
}

// batfishGoldenCases 覆盖 Spec06 要求的样本范围：多链路、双向去重、并行链路、三级回退、
// 特殊主机名、缺配置、空图和非 default 快照，以及驱动返回重复或乱序数据。
func batfishGoldenCases() []batfishGoldenCase {
	return slices.Concat(
		batfishGoldenLinkPropCases(),
		batfishGoldenFallbackCases(),
		batfishGoldenHostnameCases(),
		batfishGoldenConfigCases(),
		batfishGoldenDriverCases(),
	)
}

func batfishGoldenLinkPropCases() []batfishGoldenCase {
	r1, r2, r3 := goldenDevice("SN1", "R1"), goldenDevice("SN2", "R2"), goldenDevice("SN3", "R3")
	return []batfishGoldenCase{
		{
			// 三条链路分别用序列号、主机名和两种写法混用标识端点，同时混用两种字段命名；
			// L4 缺少终点被跳过。R1 和 R3 没有配置，R4 没有链路。
			// 路径节点 P9 带着完整的端点属性，但不是 Link，不参与。
			// 边按 Link URI 排序，方向沿用记录本身。
			name: "multi_link",
			nodes: []assembler.Node{
				goldenDevice("SN001", "r1.example.com"), goldenDevice("SN002", "R2"),
				goldenDevice("SN003", "R3"), goldenDevice("SN004", "R4"),
				goldenLinkNode("link:L1", goldenSourceDestProps("SN001", "GE1/0/1", "SN002", "GE1/0/2")),
				goldenLinkNode("link:L2", goldenSrcDstProps("R2", "GE1/0/3", "R3", "GE1/0/1")),
				goldenLinkNode("link:L3", goldenSourceDestProps("R3", "GE1/0/2", "SN004", "GE1/0/1")),
				goldenLinkNode("link:L4", goldenSourceDestProps("SN004", "GE1/0/2", "", "")),
				{Labels: []string{"Resource", "Path"}, URI: "path:P9",
					Props: goldenSourceDestProps("SN001", "GE9/9", "SN004", "GE9/9")},
			},
			configs: []batfishGoldenConfig{
				goldenConfig("device:SN002", "R2", "snap-1", goldenCfgR2, goldenCollectedAt),
				goldenConfig("device:SN004", "R4", "snap-1", goldenCfgR4, goldenCollectedAt),
			},
		},
		{
			// 两条互为反向的记录（字段命名也不同）只出一条边，方向取 URI 在前的 link:L1。
			name: "bidirectional_dedup",
			nodes: []assembler.Node{r1, r2,
				goldenLinkNode("link:L1", goldenSourceDestProps("SN1", "GE0/1", "SN2", "GE0/2")),
				goldenLinkNode("link:L2", goldenSrcDstProps("R2", "GE0/2", "R1", "GE0/1")),
			},
		},
		{
			// 同一对设备上的不同接口对是不同的链路；重复记录（L2、L5）合并，方向沿用先出现的那条。
			name: "parallel_links",
			nodes: []assembler.Node{r1, r2, r3,
				goldenLinkNode("link:L1", goldenSrcDstProps("R2", "GE0/2", "SN1", "GE0/1")),
				goldenLinkNode("link:L2", goldenSourceDestProps("SN1", "GE0/1", "SN2", "GE0/2")),
				goldenLinkNode("link:L3", goldenSourceDestProps("SN1", "GE0/3", "SN2", "GE0/4")),
				goldenLinkNode("link:L4", goldenSourceDestProps("SN1", "GE0/5", "SN3", "GE0/1")),
				goldenLinkNode("link:L5", goldenSrcDstProps("SN2", "GE0/4", "R1", "GE0/3")),
			},
		},
		{
			// 固定现状（是否修正另议）：解析表登记的是 device URI 的后缀，不带 device: 前缀，
			// Link 属性里写完整 device URI 的端点解析不出主机名，原样进入边，与 node.json 里的
			// hostname 对不上；同一对接口的另一种写法（L2）也因此不被去重。
			// 后缀和序列号是两种独立的登记，各自能解析：device:SN9 的序列号 SN9-OLD 与 URI 后缀不同，
			// L4 按后缀、L5 按序列号都解析成 R9。其余设备的序列号恰好等于 URI 后缀，分不出两者。
			name: "uri_identified_endpoints",
			nodes: []assembler.Node{r1, r2,
				{
					Labels: []string{"Resource", "Device"},
					URI:    "device:SN9",
					Props:  map[string]any{"hostname": "R9", "serial_number": "SN9-OLD"},
				},
				goldenLinkNode("link:L1", goldenSourceDestProps("SN1", "GE0/1", "device:SN2", "GE0/2")),
				goldenLinkNode("link:L2", goldenSourceDestProps("R2", "GE0/2", "R1", "GE0/1")),
				goldenLinkNode("link:L3", goldenSourceDestProps("device:SN1", "GE0/3", "device:SN2", "GE0/4")),
				goldenLinkNode("link:L4", goldenSourceDestProps("SN9", "GE0/1", "R1", "GE0/2")),
				goldenLinkNode("link:L5", goldenSourceDestProps("SN9-OLD", "GE0/2", "R2", "GE0/1")),
			},
		},
		{
			// 图里没有的设备标识原样进入边的 hostname。
			name: "unresolved_endpoint",
			nodes: []assembler.Node{r1,
				goldenLinkNode("link:L1", goldenSourceDestProps("SN1", "GE0/1", "UNKNOWN", "Eth0")),
			},
		},
	}
}

func batfishGoldenFallbackCases() []batfishGoldenCase {
	r1, r2, r3 := goldenDevice("SN1", "R1"), goldenDevice("SN2", "R2"), goldenDevice("SN3", "R3")
	return []batfishGoldenCase{
		{
			// Link 节点自身没有端点属性，退到 Link-[ENDPOINT]->Interface。端点按接口 URI 排序，不沿用
			// 关系的书写方向。L0、L1、L6 各出一条边；L6 另有一个端点指向 Port 节点，多出来的那个不算，
			// 仍然出边。
			// 下面几种情况都推不出边：端点不是 2 个的 Link（L2 有 3 个，L3 只有 1 个，L4 有一个端点没有
			// if_name）；关系类型不是 ENDPOINT 的不算端点（L3 另有一条指向接口的 CONNECTS_TO）；
			// 端点指向的不是接口节点（L5 的 Port 节点带着接口属性也一样）；起点不是 Link（路径节点 P1
			// 也有两个指向接口的关系）。
			name: "tier2_endpoint_relations",
			nodes: []assembler.Node{r1, r2, r3,
				goldenLinkNode("link:L0", nil),
				goldenLinkNode("link:L1", nil),
				goldenLinkNode("link:L2", nil),
				goldenLinkNode("link:L3", nil),
				goldenLinkNode("link:L4", nil),
				goldenLinkNode("link:L5", nil),
				goldenLinkNode("link:L6", nil),
				{
					Labels: []string{"Resource", "Port"},
					URI:    "port:SN1_GE0_7",
					Props:  map[string]any{"device_serial": "SN1", "if_name": "GE0/7"},
				},
				{Labels: []string{"Resource", "Path"}, URI: "path:P1"},
				goldenIface("iface:SN1_GE0_1", "SN1", "GE0/1"),
				goldenIface("iface:SN2_GE0_2", "SN2", "GE0/2"),
				goldenIface("iface:SN2_GE0_3", "SN2", "GE0/3"),
				goldenIface("iface:SN3_GE0_1", "SN3", "GE0/1"),
				goldenIface("iface:SN3_GE0_9", "SN3", "GE0/9"),
				goldenIface("iface:SN3_NONAME", "SN3", ""),
			},
			rels: []assembler.Relation{
				{Type: "ENDPOINT", From: "link:L1", To: "iface:SN2_GE0_2"},
				{Type: "ENDPOINT", From: "link:L1", To: "iface:SN1_GE0_1"},
				{Type: "ENDPOINT", From: "link:L0", To: "iface:SN3_GE0_1"},
				{Type: "ENDPOINT", From: "link:L0", To: "iface:SN2_GE0_3"},
				{Type: "ENDPOINT", From: "link:L2", To: "iface:SN3_GE0_9"},
				{Type: "ENDPOINT", From: "link:L2", To: "iface:SN1_GE0_1"},
				{Type: "ENDPOINT", From: "link:L2", To: "iface:SN3_GE0_1"},
				{Type: "ENDPOINT", From: "link:L3", To: "iface:SN3_GE0_9"},
				// L3 另有一条指向接口的关系，类型不是 ENDPOINT，不算端点。
				{Type: "CONNECTS_TO", From: "link:L3", To: "iface:SN3_GE0_1"},
				// L4 的两个端点里有一个接口没有 if_name，只剩一个可用端点。
				{Type: "ENDPOINT", From: "link:L4", To: "iface:SN3_NONAME"},
				{Type: "ENDPOINT", From: "link:L4", To: "iface:SN2_GE0_2"},
				// L5 的一个端点指向带接口属性的 Port 节点，不是接口。
				{Type: "ENDPOINT", From: "link:L5", To: "port:SN1_GE0_7"},
				{Type: "ENDPOINT", From: "link:L5", To: "iface:SN1_GE0_1"},
				// L6 有两个接口端点，另有一个指向 Port 节点；不是接口的那个不算，仍然出一条边。
				{Type: "ENDPOINT", From: "link:L6", To: "port:SN1_GE0_7"},
				{Type: "ENDPOINT", From: "link:L6", To: "iface:SN3_GE0_9"},
				{Type: "ENDPOINT", From: "link:L6", To: "iface:SN1_GE0_1"},
				// 起点不是 Link 的关系不参与。
				{Type: "ENDPOINT", From: "path:P1", To: "iface:SN2_GE0_2"},
				{Type: "ENDPOINT", From: "path:P1", To: "iface:SN3_GE0_9"},
			},
		},
		{
			// Link 属性和 ENDPOINT 关系都推不出边，退到 Device-[CONNECTS_TO]->Device。
			// 关系缺接口名或端点不是设备时跳过；反向的重复记录合并；关系类型不是 CONNECTS_TO 的不参与。
			name: "tier3_connects_to",
			nodes: []assembler.Node{r1, r2, r3,
				goldenLinkNode("link:L9", nil),
				goldenIface("iface:SN1_GE0_9", "SN1", "GE0/9"),
			},
			rels: []assembler.Relation{
				{Type: "ENDPOINT", From: "link:L9", To: "iface:SN1_GE0_9"},
				// 带着接口名的其他类型关系，不参与。
				{Type: "PEERS_WITH", From: "device:SN1", To: "device:SN3", Props: map[string]any{"local_interface": "GE0/5", "remote_interface": "GE0/5"}},
				{Type: "CONNECTS_TO", From: "device:SN2", To: "device:SN3"},
				{Type: "CONNECTS_TO", From: "device:SN2", To: "device:SN1", Props: map[string]any{"local_interface": "GE0/2", "remote_interface": "GE0/1"}},
				{Type: "CONNECTS_TO", From: "device:SN1", To: "device:SN2", Props: map[string]any{"local_interface": "GE0/1", "remote_interface": "GE0/2"}},
				{Type: "CONNECTS_TO", From: "device:SN3", To: "device:SN9", Props: map[string]any{"local_interface": "GE0/2", "remote_interface": "GE0/1"}},
				{Type: "CONNECTS_TO", From: "device:SN3", To: "device:SN2", Props: map[string]any{"local_interface": "GE0/1", "remote_interface": "GE0/3"}},
			},
		},
		{
			// 只要一级来源推出过一条边，整个导出就只用一级：二级来源里完整的链路（T2）和
			// 三级来源里的关系都不会补进来。Spec06 §5 没有写明应当逐条补齐还是整体取一级，
			// 这里固定现状，是否修正另议。
			name: "tier_fallback_whole_export",
			nodes: []assembler.Node{r1, r2, r3,
				goldenLinkNode("link:T1", goldenSourceDestProps("SN1", "GE0/1", "SN2", "GE0/2")),
				goldenLinkNode("link:T2", nil),
				goldenLinkNode("link:T3", goldenSourceDestProps("SN2", "", "SN3", "GE0/1")),
				goldenIface("iface:SN2_GE0_3", "SN2", "GE0/3"),
				goldenIface("iface:SN3_GE0_1", "SN3", "GE0/1"),
			},
			rels: []assembler.Relation{
				{Type: "ENDPOINT", From: "link:T2", To: "iface:SN2_GE0_3"},
				{Type: "ENDPOINT", From: "link:T2", To: "iface:SN3_GE0_1"},
				{Type: "CONNECTS_TO", From: "device:SN3", To: "device:SN1", Props: map[string]any{"local_interface": "GE0/5", "remote_interface": "GE0/1"}},
			},
		},
		{
			// 有设备、没有任何链路：三级来源都推不出边，edges 是空数组。
			name:  "devices_without_links",
			nodes: []assembler.Node{r1, r2},
		},
		{
			// 图驱动返回 nil 模型时同样导出空 edges。
			name: "nil_graph_model",
			querier: &stubBatfishGraphQuerier{
				listNodesFn: func(_ context.Context, _ string, _ string, _, _ int) ([]assembler.Node, int, error) {
					return []assembler.Node{r1}, 1, nil
				},
				getFullGraphFn: func(_ context.Context, _ string) (*assembler.GraphModel, error) { return nil, nil },
			},
		},
	}
}

func batfishGoldenHostnameCases() []batfishGoldenCase {
	const shared = "PE-A/Core"
	return []batfishGoldenCase{
		{
			// 固定现状（是否修正另议）：主机名原样进入 ZIP 条目路径，包括路径分隔符；
			// 主机名和序列号都没有的设备导出成 configs/.cfg。
			// 同名的两台设备各有一条同名条目；配置按主机名关联，SN005 自己没有配置记录，
			// 设备名也对不上，仍然拿到 SN001 的那一份。
			name: "special_hostnames",
			nodes: []assembler.Node{
				goldenDevice("SN001", shared),
				goldenDevice("SN002", ""),
				goldenDevice("SN004", "核心-01"),
				goldenDevice("SN005", shared),
				{
					Labels: []string{"Resource", "Device"},
					URI:    "device:manual-7",
					Props:  map[string]any{"status": "inventory"},
				},
				goldenLinkNode("link:L1", goldenSourceDestProps("SN001", "GE0/1", "SN002", "GE0/2")),
			},
			configs: []batfishGoldenConfig{
				// SN001 的设备名与主机名不同，SN005 按设备名回退也匹配不上。
				goldenConfig("device:SN001", "PE-A", "snap-1", goldenCfgShared, goldenCollectedAt),
				goldenConfig("device:SN004", "核心-01", "snap-1", goldenCfgCJK, goldenCollectedAt),
			},
		},
	}
}

func batfishGoldenConfigCases() []batfishGoldenCase {
	r1, r2 := goldenDevice("SN1", "R1"), goldenDevice("SN2", "R2")
	link := goldenLinkNode("link:L1", goldenSourceDestProps("SN1", "GE0/0/1", "SN2", "GE0/0/2"))
	older, newer := goldenCollectedAt, goldenCollectedAt.Add(24*time.Hour)
	releases := []batfishGoldenConfig{
		goldenConfig("device:SN1", "R1", "release-a", goldenCfgA, older),
		goldenConfig("device:SN1", "R1", "release-b", goldenCfgB, newer),
		goldenConfig("device:SN2", "R2", "release-b", goldenCfgC, newer),
	}
	return []batfishGoldenCase{
		{
			// 未注入配置仓储：所有设备都是空配置，sha256 是空串的摘要。
			name:  "config_repo_nil",
			nodes: []assembler.Node{r1, r2, link},
		},
		{
			// 没有历史（R1）、历史指向不存在的 Blob（R2）、历史的哈希为空（R3），都导出空配置；
			// 设备 URI 对不上时按设备名匹配，忽略大小写（R4）。
			name:  "missing_configs",
			nodes: []assembler.Node{r1, r2, goldenDevice("SN3", "R3"), goldenDevice("SN4", "R4")},
			configs: []batfishGoldenConfig{
				goldenConfig("device:OLD-4", "r4", "snap-1", goldenCfgR4, goldenCollectedAt),
			},
			extraHistories: []repository.DeviceConfigHistory{
				{DeviceURI: "device:SN2", DeviceName: "R2", SnapshotName: "snap-1", ConfigHash: "deadbeef", CollectedAt: goldenCollectedAt},
				{DeviceURI: "device:SN3", DeviceName: "R3", SnapshotName: "snap-1", CollectedAt: goldenCollectedAt},
			},
		},
		{
			// 命名快照只取该快照名下的配置：R2 只有 release-b 的配置，导出 release-a 时为空。
			// 快照数据只在归档里，导出时要先冷加载。
			name:     "named_snapshot_configs",
			snapshot: "release-a",
			nodes:    []assembler.Node{r1, r2, link},
			configs:  releases,
		},
		{
			// 在线图取每台设备采集时间最新的一条，不区分快照名。
			name:    "live_default_latest_configs",
			nodes:   []assembler.Node{r1, r2, link},
			configs: releases,
		},
	}
}

func goldenConfig(deviceURI, deviceName, snapshotName, content string, collectedAt time.Time) batfishGoldenConfig {
	return batfishGoldenConfig{
		deviceURI: deviceURI, deviceName: deviceName, snapshotName: snapshotName,
		content: content, collectedAt: collectedAt,
	}
}

func goldenDevice(serial, hostname string) assembler.Node {
	return assembler.Node{
		Labels: []string{"Resource", "Device"},
		URI:    "device:" + serial,
		Props:  map[string]any{"hostname": hostname, "serial_number": serial},
	}
}

func goldenLinkNode(uri string, props map[string]any) assembler.Node {
	return assembler.Node{Labels: []string{"Resource", "Link"}, URI: uri, Props: props}
}

func goldenIface(uri, serial, name string) assembler.Node {
	props := map[string]any{"device_serial": serial}
	if name != "" {
		props["if_name"] = name
	}
	return assembler.Node{Labels: []string{"Resource", "Interface"}, URI: uri, Props: props}
}

// goldenSourceDestProps 是 Link 节点的 source_node/source_tp/dest_node/dest_tp 写法。
func goldenSourceDestProps(src, srcTP, dst, dstTP string) map[string]any {
	return map[string]any{"source_node": src, "source_tp": srcTP, "dest_node": dst, "dest_tp": dstTP}
}

// goldenSrcDstProps 是 Link 节点的 src_device/src_port/dst_device/dst_port 写法。
func goldenSrcDstProps(src, srcPort, dst, dstPort string) map[string]any {
	return map[string]any{"src_device": src, "src_port": srcPort, "dst_device": dst, "dst_port": dstPort}
}
