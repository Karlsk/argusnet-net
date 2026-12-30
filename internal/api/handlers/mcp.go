// Package handlers 提供 API 请求处理函数
package handlers

import (
	"github.com/gin-gonic/gin"
	"gitlab.com/pml/network-digital-twin/internal/api/response"
)

// MCPParameter 定义 MCP 工具参数结构
type MCPParameter struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Required    bool   `json:"required"`
	Description string `json:"description"`
	Example     string `json:"example,omitempty"`
}

// MCPToolItem 定义单个 MCP 工具元数据
type MCPToolItem struct {
	Name         string         `json:"name"`
	DisplayName  string         `json:"display_name"`
	Description  string         `json:"description"`
	Category     string         `json:"category"`
	Type         string         `json:"type"`       // "read_only" | "write"
	RiskLevel    string         `json:"risk_level"` // "low" | "medium" | "high"
	Parameters   []MCPParameter `json:"parameters"`
	ExampleUsage string         `json:"example_usage"`
}

// MCPToolsResponse 定义工具集响应
type MCPToolsResponse struct {
	TotalTools    int            `json:"total_tools"`
	ReadOnlyCount int            `json:"read_only_count"`
	WriteCount    int            `json:"write_count"`
	Protocol      string         `json:"protocol"`
	Tools         []MCPToolItem  `json:"tools"`
	ClientConfigs map[string]any `json:"client_configs"`
}

// MCPHandler 处理 MCP 元数据相关请求
type MCPHandler struct{}

// NewMCPHandler 创建 MCPHandler 实例
func NewMCPHandler() *MCPHandler {
	return &MCPHandler{}
}

// GetMCPTools 获取所有已注册的 MCP 工具元数据及接入配置
// @Summary 获取 MCP 工具清单与客户端接入配置
// @Description 返回系统对外暴露的 9 个 MCP 工具元数据与 Streamable HTTP 客户端配置示例
// @Tags MCP
// @Produce json
// @Success 200 {object} response.Response{data=MCPToolsResponse}
// @Router /api/v1/mcp/tools [get]
func (h *MCPHandler) GetMCPTools(c *gin.Context) {
	tools := []MCPToolItem{
		{
			Name:        "query_topology",
			DisplayName: "查询网络拓扑 (图数据库)",
			Description: "从网络数字孪生图数据库（默认 PGMemoryGraph，兼容 Neo4j）查询网络拓扑数据，支持按实体标签过滤和数量限制",
			Category:    "拓扑分析",
			Type:        "read_only",
			RiskLevel:   "low",
			Parameters: []MCPParameter{
				{Name: "label", Type: "string", Required: true, Description: "节点标签 (Device/Interface/ISIS/Link/Network_Slice)", Example: "Device"},
				{Name: "limit", Type: "integer", Required: false, Description: "返回节点数上限，默认 100，最大 2000", Example: "50"},
			},
			ExampleUsage: `{"label": "Device", "limit": 20}`,
		},
		{
			Name:        "evaluate_blast_radius",
			DisplayName: "故障爆炸半径与影响面评估",
			Description: "评估网络实体（设备、接口、链路等）故障或变更的多层影响面，包括物理拓扑、路由协议、业务切片中断/降级判定与单点故障（SPOF）风险",
			Category:    "拓扑分析",
			Type:        "read_only",
			RiskLevel:   "low",
			Parameters: []MCPParameter{
				{Name: "node_uri", Type: "string", Required: true, Description: "故障或变更根源节点的 URI（如 device:NJ-SCT-R01）", Example: "device:NJ-SCT-R01"},
				{Name: "depth", Type: "integer", Required: false, Description: "拓扑扩散深度（1~5，默认 3）", Example: "3"},
				{Name: "snapshot", Type: "string", Required: false, Description: "快照名称，留空表示实时 default 库", Example: "default"},
			},
			ExampleUsage: `{"node_uri": "device:NJ-SCT-R01", "depth": 3}`,
		},
		{
			Name:        "query_snapshot",
			DisplayName: "快照管理与对比",
			Description: "查询快照列表、对比两个快照间的属性级与拓扑差异，或查询快照审计日志",
			Category:    "快照管理",
			Type:        "read_only",
			RiskLevel:   "low",
			Parameters: []MCPParameter{
				{Name: "action", Type: "string", Required: true, Description: "操作类型: list (列出快照) 或 diff (对比快照) 或 audit (审计日志)", Example: "diff"},
				{Name: "snap_a", Type: "string", Required: false, Description: "diff 模式下的源快照名称", Example: "snapshot-20260813-090000"},
				{Name: "snap_b", Type: "string", Required: false, Description: "diff 模式下的对比目标快照名称", Example: "snapshot-20260814-090000"},
				{Name: "limit", Type: "integer", Required: false, Description: "audit 模式下返回的最近日志条目数，默认 50", Example: "20"},
			},
			ExampleUsage: `{"action": "diff", "snap_a": "snap-prev", "snap_b": "snap-curr"}`,
		},
		{
			Name:        "query_monitor",
			DisplayName: "监控指标与告警日志",
			Description: "查询设备/端口/VPN/隧道的动态指标（CPU/内存/流量/丢包率）以及系统日志与告警事件",
			Category:    "监控可观测",
			Type:        "read_only",
			RiskLevel:   "low",
			Parameters: []MCPParameter{
				{Name: "connector_name", Type: "string", Required: true, Description: "目标 Connector 适配器名称", Example: "controller_prod"},
				{Name: "query_type", Type: "string", Required: true, Description: "查询类型: device/port/vpn/tunnel/alerts/logs", Example: "device"},
				{Name: "device", Type: "string", Required: false, Description: "目标设备名称", Example: "core-router-01"},
				{Name: "metrics", Type: "array[string]", Required: false, Description: "需要查询的特定指标名列表", Example: "[\"cpu_utilization\", \"memory_utilization\"]"},
				{Name: "interval", Type: "string", Required: false, Description: "时间区间（如 1h, 24h）", Example: "1h"},
				{Name: "log_type", Type: "string", Required: false, Description: "日志类型 (system/login)", Example: "system"},
			},
			ExampleUsage: `{"connector_name": "controller_prod", "query_type": "device", "device": "core-01", "interval": "1h"}`,
		},
		{
			Name:        "query_device_info",
			DisplayName: "设备实时配置与协议状态",
			Description: "实时向控制器查询网络设备的基础配置、ISIS/BGP 邻居状态、VPN 配置、路由表等详细信息",
			Category:    "设备状态",
			Type:        "read_only",
			RiskLevel:   "low",
			Parameters: []MCPParameter{
				{Name: "connector_name", Type: "string", Required: true, Description: "目标 Connector 适配器名称", Example: "controller_prod"},
				{Name: "query_type", Type: "string", Required: true, Description: "查询类型: config/isis/bgp/vpn_config/route/topology", Example: "isis"},
				{Name: "device", Type: "string", Required: false, Description: "目标设备名称", Example: "pe-router-02"},
			},
			ExampleUsage: `{"connector_name": "controller_prod", "query_type": "bgp", "device": "pe-router-02"}`,
		},
		{
			Name:        "query_topology_live",
			DisplayName: "控制器实时拓扑直查",
			Description: "直接从网络控制器获取实时拓扑视图（节点、链路及实时性能指标），绕过图数据库",
			Category:    "拓扑分析",
			Type:        "read_only",
			RiskLevel:   "low",
			Parameters: []MCPParameter{
				{Name: "connector_name", Type: "string", Required: true, Description: "目标 Connector 适配器名称", Example: "controller_prod"},
			},
			ExampleUsage: `{"connector_name": "controller_prod"}`,
		},
		{
			Name:        "run_huawei_readonly_cli",
			DisplayName: "华为设备受控只读 CLI 诊断",
			Description: "经 AI 专属只读 SSH 连接池、单设备 1+8 有界串行队列、15s 缓存与白名单硬拦截执行华为 VRPv8 只读诊断命令，并记录全量 PG17 审计。无过滤的路由表全表查询（display ip/ipv6/bgp … routing-table）会被拦截（400061），请带前缀等查询参数或 | include 管道过滤",
			Category:    "受控终端诊断",
			Type:        "read_only",
			RiskLevel:   "low",
			Parameters: []MCPParameter{
				{Name: "device_uid", Type: "string", Required: true, Description: "目标设备 UID 或 serial_number（自动剥离 device: 前缀）", Example: "NJ-SCT-R01"},
				{Name: "command", Type: "string", Required: true, Description: "白名单允许的华为 VRPv8 只读命令（display/安全 ping/tracert）；无过滤的路由表全表（display ip/ipv6/bgp … routing-table）会被拦截，请带前缀等查询参数或 | include 管道过滤", Example: "display optical-module brief"},
				{Name: "trace_id", Type: "string", Required: false, Description: "链路追踪 ID，用于关联审计日志", Example: "inc-20261215-001"},
				{Name: "caller_id", Type: "string", Required: false, Description: "调用方 Agent 标识", Example: "p4_rca_agent"},
			},
			ExampleUsage: `{"device_uid": "NJ-SCT-R01", "command": "display bfd session all", "trace_id": "trace-001"}`,
		},
		{
			Name:        "sync_data",
			DisplayName: "全量数据同步",
			Description: "触发从所有已启用的外部 Connector 采集数据并全量归一化写入图数据库（仅支持 action=full）",
			Category:    "数据同步",
			Type:        "write",
			RiskLevel:   "medium",
			Parameters: []MCPParameter{
				{Name: "action", Type: "string", Required: false, Description: "同步模式: full (默认)", Example: "full"},
			},
			ExampleUsage: `{"action": "full"}`,
		},
		{
			Name:        "restore_snapshot",
			DisplayName: "快照回滚与恢复",
			Description: "将指定快照数据库内容整体还原并覆盖至生产 default 数据库（操作互斥且不可逆，高危）",
			Category:    "快照管理",
			Type:        "write",
			RiskLevel:   "high",
			Parameters: []MCPParameter{
				{Name: "snapshot_name", Type: "string", Required: true, Description: "要恢复的目标快照名称", Example: "snapshot-20260814-000000"},
			},
			ExampleUsage: `{"snapshot_name": "snapshot-stable-v1"}`,
		},
	}

	clientConfigs := map[string]any{
		"claude_desktop": map[string]any{
			"mcpServers": map[string]any{
				"network-digital-twin": map[string]any{
					"command": "go",
					"args":    []string{"run", "./cmd/server/main.go"},
					"env": map[string]string{
						"NEO4J_URI":      "bolt://localhost:7687",
						"NEO4J_USER":     "neo4j",
						"NEO4J_PASSWORD": "password",
					},
				},
			},
		},
		"cursor_or_opencode": map[string]any{
			"network-digital-twin": map[string]any{
				"type":    "stdio",
				"command": "/usr/local/bin/network-digital-twin-server",
				"args":    []string{},
			},
		},
	}

	readOnlyCount := 0
	writeCount := 0
	for _, t := range tools {
		if t.Type == "write" {
			writeCount++
		} else {
			readOnlyCount++
		}
	}

	data := MCPToolsResponse{
		TotalTools:    len(tools),
		ReadOnlyCount: readOnlyCount,
		WriteCount:    writeCount,
		Protocol:      "Streamable HTTP / JSON-RPC 2.0",
		Tools:         tools,
		ClientConfigs: clientConfigs,
	}

	response.OK(c, data)
}
