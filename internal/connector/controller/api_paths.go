// Package controller 实现 Controller Connector，对接网络控制器 REST API。
// api_paths.go 定义 Controller API 路径配置，支持 YAML 覆盖默认值。
package controller

// ControllerAPIPaths 定义所有 Controller REST API 的路径。
// 默认路径内嵌在 defaultAPIPaths() 中，可通过 YAML config.api_paths 覆盖任意路径。
type ControllerAPIPaths struct {
	// ── 拓扑采集（Collect 管线使用）──
	Devices           string // GET 设备全量列表
	Links             string // GET 链路全量列表
	Alarms            string // GET 告警列表
	L3VPNs            string // GET L3VPN 分页列表
	L2VPNs            string // GET L2VPN 分页列表
	Tunnels           string // GET SR-TE 隧道全量列表
	SegmentLists      string // GET SR-TE 隧道策略分页列表（提取 Segment List）
	DeviceCredentials string // GET 可选独立设备 SSH 凭据端点（留空时复用 Devices 列表内联字段）

	// ── Restconf RPC（ISIS/BGP 采集 + 运维查询）──
	ISISNeighbors string // POST ISIS 邻居查询
	BGPPeers      string // POST BGP 邻居查询
	VPNConfig     string // POST 设备 VPN 配置查询
	CurrentConfig string // POST 设备当前运行配置查询
	GlobalRoute   string // POST 全局路由表查询

	// ── 监控/日志查询 ──
	DeviceMetrics string // GET 设备级监控指标
	PortMetrics   string // GET 端口级监控指标
	VPNTraffic    string // GET VPN 流量指标
	TunnelTraffic string // GET SR-TE 隧道流量指标
	SystemLogs    string // GET 系统操作日志
	LoginLogs     string // GET 用户登录日志

	// ── 拓扑综合查询 ──
	Topology       string // GET 完整拓扑（节点+链路）
	TopologyNodes  string // GET 拓扑节点列表
	TopologyLinks  string // GET 拓扑链路列表
	LinkMetrics    string // GET 链路指标
	L2Links        string // GET 二层链路拓扑（路径前缀，追加 /{name}/l2link）
	SRTEPathDetail string // GET SR-TE 隧道策略详情（路径前缀，追加 /{id}）
}

// defaultAPIPaths 返回所有 API 路径的默认值。
func defaultAPIPaths() ControllerAPIPaths {
	return ControllerAPIPaths{
		Devices:      "/api/no/config/terra-pe:peInfos/peInfos",
		Links:        "/api/sr/config/network-topology:network-topology/topology/linksInfo",
		Alarms:       "/monitor/alert/list",
		L3VPNs:       "/api/no/config/ietf-l3vpn-ntw:l3vpn-ntw/page",
		L2VPNs:       "/api/no/config/ietf-l2vpn-svc:l2vpn-svc/page",
		Tunnels:      "/api/sr/config/terra-te-svc:te-policy-instance/all",
		SegmentLists: "/api/sr/config/terra-te-svc:te-policy-instance/ByPage",

		ISISNeighbors: "/restconf/operations/oper-rpc:isis-neighbor",
		BGPPeers:      "/restconf/operations/oper-rpc:bgp-peer-config",
		VPNConfig:     "/restconf/operations/oper-rpc:vpn-config",
		CurrentConfig: "/restconf/operations/oper-rpc:current-config",
		GlobalRoute:   "/restconf/operations/oper-rpc:global-route",

		DeviceMetrics: "/monitor/controller/history",
		PortMetrics:   "/monitor/switch/history",
		VPNTraffic:    "/monitor/vpn/history",
		TunnelTraffic: "/monitor/te/history",
		SystemLogs:    "/monitor/logs",
		LoginLogs:     "/monitor/logs/login",

		Topology:       "/api/sr/config/network-topology:network-topology",
		TopologyNodes:  "/api/sr/config/network-topology:network-topology/nodes",
		TopologyLinks:  "/api/sr/config/network-topology:network-topology/links",
		LinkMetrics:    "/api/sr/config/network-topology:network-topology/links-metrics",
		L2Links:        "/api/sr/config/network-topology:network-topology/topology",
		SRTEPathDetail: "/api/sr/config/terra-te-svc:te-policy-instance",
	}
}

// applyAPIPathOverride 用 override 中的非空值覆盖 target 中对应字段。
func applyAPIPathOverride(target *ControllerAPIPaths, override map[string]string) {
	if v, ok := override["devices"]; ok && v != "" {
		target.Devices = v
	}
	if v, ok := override["links"]; ok && v != "" {
		target.Links = v
	}
	if v, ok := override["alarms"]; ok && v != "" {
		target.Alarms = v
	}
	if v, ok := override["l3vpns"]; ok && v != "" {
		target.L3VPNs = v
	}
	if v, ok := override["l2vpns"]; ok && v != "" {
		target.L2VPNs = v
	}
	if v, ok := override["tunnels"]; ok && v != "" {
		target.Tunnels = v
	}
	if v, ok := override["segment_lists"]; ok && v != "" {
		target.SegmentLists = v
	}
	if v, ok := override["device_credentials"]; ok && v != "" {
		target.DeviceCredentials = v
	}

	if v, ok := override["isis_neighbors"]; ok && v != "" {
		target.ISISNeighbors = v
	}
	if v, ok := override["bgp_peers"]; ok && v != "" {
		target.BGPPeers = v
	}
	if v, ok := override["vpn_config"]; ok && v != "" {
		target.VPNConfig = v
	}
	if v, ok := override["current_config"]; ok && v != "" {
		target.CurrentConfig = v
	}
	if v, ok := override["global_route"]; ok && v != "" {
		target.GlobalRoute = v
	}

	if v, ok := override["device_metrics"]; ok && v != "" {
		target.DeviceMetrics = v
	}
	if v, ok := override["port_metrics"]; ok && v != "" {
		target.PortMetrics = v
	}
	if v, ok := override["vpn_traffic"]; ok && v != "" {
		target.VPNTraffic = v
	}
	if v, ok := override["tunnel_traffic"]; ok && v != "" {
		target.TunnelTraffic = v
	}
	if v, ok := override["system_logs"]; ok && v != "" {
		target.SystemLogs = v
	}
	if v, ok := override["login_logs"]; ok && v != "" {
		target.LoginLogs = v
	}

	if v, ok := override["topology"]; ok && v != "" {
		target.Topology = v
	}
	if v, ok := override["topology_nodes"]; ok && v != "" {
		target.TopologyNodes = v
	}
	if v, ok := override["topology_links"]; ok && v != "" {
		target.TopologyLinks = v
	}
	if v, ok := override["link_metrics"]; ok && v != "" {
		target.LinkMetrics = v
	}
	if v, ok := override["l2_links"]; ok && v != "" {
		target.L2Links = v
	}
	if v, ok := override["srte_path_detail"]; ok && v != "" {
		target.SRTEPathDetail = v
	}
}

// parseAPIPaths 从 YAML config map 中解析 api_paths，合并默认值。
// cfg["api_paths"] 应为 map[string]string，键名为 snake_case。
// 未配置的路径自动使用 defaultAPIPaths() 中的默认值。
func parseAPIPaths(cfg map[string]any) ControllerAPIPaths {
	paths := defaultAPIPaths()

	raw, ok := cfg["api_paths"]
	if !ok {
		return paths
	}

	apiPaths, ok := raw.(map[string]any)
	if !ok {
		return paths
	}

	// 转换为 map[string]string
	overrides := make(map[string]string, len(apiPaths))
	for k, v := range apiPaths {
		if s, ok := v.(string); ok {
			overrides[k] = s
		}
	}

	applyAPIPathOverride(&paths, overrides)
	return paths
}
