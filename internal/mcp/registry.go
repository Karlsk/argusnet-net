package mcp

import (
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"gitlab.com/pml/network-digital-twin/internal/service"
)

// MCPOption 定义 MCP Server 可选扩展依赖注入选项（条件注册，保持原 4 参数调用与 8 工具零破坏兼容）。
type MCPOption func(*toolHandlers)

// WithBastionGateway 注入受控只读 SSH 执行网关；仅当 gw 非 nil 时条件注册 run_huawei_readonly_cli 工具。
func WithBastionGateway(gw bastionGateway) MCPOption {
	return func(h *toolHandlers) {
		h.bastionGW = gw
	}
}

// NewNetworkTwinServer 创建网络数字孪生 MCP Server 并注册 8 个核心工具及可选扩展工具。
//
// 依赖注入:
//   - analysisSvc: 分析服务（满足 analysisService 接口）
//   - snapshotSvc: 快照服务（满足 snapshotService 接口）
//   - syncSvc: 同步服务（满足 syncService 接口）
//   - deviceSvc: 设备服务（满足 deviceService 接口）
//   - opts: 可选扩展依赖（如 WithBastionGateway）
func NewNetworkTwinServer(
	analysisSvc *service.AnalysisService,
	snapshotSvc *service.SnapshotService,
	syncSvc *service.SyncService,
	deviceSvc *service.DeviceService,
	opts ...MCPOption,
) *mcpsdk.Server {
	h := &toolHandlers{
		analysisSvc: analysisSvc,
		snapshotSvc: snapshotSvc,
		syncSvc:     syncSvc,
		deviceSvc:   deviceSvc,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(h)
		}
	}
	return newServer(h)
}

// newServer 创建 MCP Server 并注册全部工具（内部工厂，便于测试复用）。
func newServer(h *toolHandlers) *mcpsdk.Server {
	s := mcpsdk.NewServer(
		&mcpsdk.Implementation{
			Name:    "network-digital-twin",
			Version: "v0.1.0",
		},
		nil,
	)

	// 注册工具
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name:        "query_topology",
		Description: "查询网络拓扑数据，支持按标签过滤和数量限制",
	}, h.handleQueryTopology)

	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name:        "evaluate_blast_radius",
		Description: "评估网络实体（设备、接口、链路等）故障或变更的影响面与爆炸半径（Blast Radius），包括物理拓扑、路由协议、业务切片中断/降级判定与单点故障（SPOF）分析",
	}, h.handleEvaluateBlastRadius)

	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name:        "query_snapshot",
		Description: "查询快照列表或对比两个快照的差异",
	}, h.handleQuerySnapshot)

	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name:        "sync_data",
		Description: "触发全量数据同步（仅支持 action=full；增量同步请通过 Webhook/Kafka 推送）",
	}, h.handleSyncData)

	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name:        "restore_snapshot",
		Description: "恢复指定快照到 default 逻辑 DB",
	}, h.handleRestoreSnapshot)

	// V1.2 新增 3 个工具
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name:        "query_monitor",
		Description: "查询设备/端口/VPN/隧道的监控指标（CPU、流量、丢包等），或查询告警和日志",
	}, h.handleQueryMonitor)

	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name:        "query_device_info",
		Description: "实时查询设备配置、ISIS/BGP邻居、VPN配置、路由表、拓扑视图、切片信息等",
	}, h.handleQueryDeviceInfo)

	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name:        "query_topology_live",
		Description: "查询实时网络拓扑视图（节点+链路+链路指标），直接从控制器获取，不依赖图数据库",
	}, h.handleQueryTopologyLive)

	// v5 spec_02 条件注册：仅当注入 BastionGateway 时暴露受控只读华为 CLI 执行工具
	if h.bastionGW != nil {
		mcpsdk.AddTool(s, &mcpsdk.Tool{
			Name:        "run_huawei_readonly_cli",
			Description: "通过内嵌受控 Bastion 只读 SSH 连接池在华为 VRPv8 设备上执行白名单只读命令（如 display optical-module/bfd/srv6-te/isis/bgp 及安全 ping/tracert），自动缓存、并发排队与全量审计。无过滤的路由表全表查询（display ip/ipv6/bgp … routing-table）会被拦截（400061），请带前缀等查询参数或 | include 管道过滤",
		}, h.handleRunHuaweiReadonlyCLI)
	}

	return s
}
