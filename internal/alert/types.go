// Package alert 提供轻量级告警接入、指纹去重与事件化聚合引擎（吸纳 Keep AIOps 核心思想）
package alert

import (
	"errors"
	"time"
)

var (
	// ErrAlertNotFound 说明指定指纹的告警不在内存中。
	ErrAlertNotFound = errors.New("alert not found")
)

// Severity 告警级别
type Severity string

const (
	SeverityCritical Severity = "critical"
	SeverityMajor    Severity = "major"
	SeverityMinor    Severity = "minor"
	SeverityWarning  Severity = "warning"
	SeverityInfo     Severity = "info"
)

// IncidentStatus 聚合事件状态
type IncidentStatus string

const (
	IncidentStatusOpen       IncidentStatus = "open"
	IncidentStatusAnalyzing  IncidentStatus = "analyzing"
	IncidentStatusMitigating IncidentStatus = "mitigating"
	IncidentStatusResolved   IncidentStatus = "resolved"
)

// RawAlert 原始告警输入 (来自 Prometheus / Controller / Webhook / Kafka Provider)
type RawAlert struct {
	ProviderID   string            `json:"provider_id,omitempty"`   // 来源 Provider 实例 ID (如 prov-kafka-alert-1)
	ProviderName string            `json:"provider_name,omitempty"` // 来源 Provider 友好名称
	Source       string            `json:"source"`                  // 数据源技术标识: prometheus / controller / zabbix / snmp
	Name         string            `json:"name"`                    // 告警名称: LinkDown / BGPNeighborLoss / HighDropRate
	Severity     Severity          `json:"severity"`                // 告警严重级别
	EntityName   string            `json:"entity_name"`             // 设备/接口名: Router-01 / GigabitEthernet0/0/1
	EntityType   string            `json:"entity_type,omitempty"`   // 对应本体标签: Device / Interface / Link (可选)
	StartedAt    time.Time         `json:"started_at,omitempty"`    // 告警产生时间
	Labels       map[string]string `json:"labels,omitempty"`        // 原始标签集
	Description  string            `json:"description,omitempty"`   // 详细描述
}

// NormalizedAlert 归一化后的告警
type NormalizedAlert struct {
	ID           string            `json:"id"`                     // 告警实例唯一全局标识 (UUID)
	Fingerprint  string            `json:"fingerprint"`            // SHA256 指纹 (由 source+name+entity_uri+key_labels 派生)
	ProviderID   string            `json:"provider_id,omitempty"`   // 关联 Provider 实例 ID
	ProviderName string            `json:"provider_name,omitempty"` // 关联 Provider 友好名称
	EntityURI    string            `json:"entity_uri"`             // 映射生成的统一图节点 URI (如 device:pe-01)
	EntityType   string            `json:"entity_type"`            // Device / Interface / Link / ISIS / BGP
	Source       string            `json:"source"`                 // 来源
	Name         string            `json:"name"`                   // 告警名
	Severity     Severity          `json:"severity"`               // 级别
	StartedAt    time.Time         `json:"started_at"`             // 首次发生时间
	LastSeenAt   time.Time         `json:"last_seen_at"`           // 最近一次收到时间
	Count        int               `json:"count"`                  // 窗口期内重复触发次数
	FlapCount     int               `json:"flap_count"`              // 状态翻转/震荡频次
	Labels        map[string]string `json:"labels"`                  // 归一化标签集
	Description   string            `json:"description"`             // 描述
	IncidentID    string            `json:"incident_id,omitempty"`    // 所属聚合事件 ID (如已聚合收敛)
	IncidentTitle string            `json:"incident_title,omitempty"` // 所属聚合事件摘要 (如已聚合收敛)
	// Dismiss 软屏蔽字段（零值表示未 Dismiss）
	DismissedAt   *time.Time        `json:"dismissed_at,omitempty"`  // 被 Dismiss 的时间
	DismissedBy   string            `json:"dismissed_by,omitempty"` // 操作人
}

// FilterRule 告警前置过滤与静默丢弃规则 (第 0 阶段)
type FilterRule struct {
	ID            string            `json:"id"`                       // 规则唯一标识
	Name          string            `json:"name"`                     // 规则名称
	Enabled       bool              `json:"enabled"`                  // 是否启用
	ProviderIDs   []string          `json:"provider_ids,omitempty"`   // 适用的 Provider ID 列表 (留空表示全部数据源通用)
	Sources       []string          `json:"sources,omitempty"`        // 匹配的数据源技术标识 (如 ["prometheus", "controller"])
	AlertNames    []string          `json:"alert_names,omitempty"`     // 匹配的告警名集合 (如 ["TestPingFail", "HeartbeatLost"])
	Severities    []Severity        `json:"severities,omitempty"`     // 匹配的严重级别 (如 ["info"])
	EntityPattern string            `json:"entity_pattern,omitempty"` // 实体名称/URI包含匹配 (如 "test-", "lab-")
	LabelMatch    map[string]string `json:"label_match,omitempty"`    // 标签键值完全匹配 (如 {"env": "test", "stage": "dev"})
	Action        string            `json:"action"`                   // 处理动作: "drop" (直接丢弃不产生事件) / "silence" (静默)
	Description   string            `json:"description"`              // 规则描述
}

// CorrelationRule 自定义事件关联与收敛规则 (Keep Rules 风格)
type CorrelationRule struct {
	ID             string   `json:"id"`                        // 规则唯一标识
	Name           string   `json:"name"`                      // 规则名称
	Enabled        bool     `json:"enabled"`                   // 是否启用
	ProviderIDs    []string `json:"provider_ids,omitempty"`    // 适用的 Provider ID 列表 (留空表示跨所有数据源全局聚合)
	AlertNames     []string `json:"alert_names"`               // 匹配的告警名集合 (如 ["LinkDown", "ISISAdjacencyLoss", "BGPSessionFlap"])
	IncidentPrefix string   `json:"incident_prefix,omitempty"` // 事件标题前缀 (如 "[骨干风暴]", "[切片劣化]")
	GroupBy        string   `json:"group_by"`                  // 聚合维度: "device" (同设备合并) / "interface" (同端口合并) / "slice" (同切片合并) / "topology" (同拓扑域)
	WindowMinutes  int      `json:"window_minutes,omitempty"`  // 场景专属聚合时间窗口 (分钟)，留空或0表示继承全局默认窗口
	Description    string   `json:"description"`               // 规则描述
}

// ProviderDedupRule 数据源专属去重与指纹定制规则 (Keep 规范)
type ProviderDedupRule struct {
	ID                 string   `json:"id"`                   // 规则唯一标识
	ProviderID         string   `json:"provider_id"`          // 绑定的数据源 Provider ID
	Enabled            bool     `json:"enabled"`              // 是否启用
	DedupWindowMinutes int      `json:"dedup_window_minutes"` // 该数据源专属去重窗口 (分钟)
	FingerprintFields  []string `json:"fingerprint_fields"`   // 该数据源专属指纹字段
	IgnoredLabels      []string `json:"ignored_labels"`       // 该数据源专属忽略标签
	Description        string   `json:"description"`          // 场景说明
}

// UnmatchedAlertStrategy 未匹配关联收敛规则时的事件生成兜底策略
type UnmatchedAlertStrategy string

const (
	// StrategyFallbackIncident 宽松模式（全面收录，默认）：未匹配规则的告警，按单实体独立生成事件
	StrategyFallbackIncident UnmatchedAlertStrategy = "fallback_incident"
	// StrategyIgnore 严谨模式（场景驱动）：未匹配规则的告警仅在告警动态流留存，不生成事件
	StrategyIgnore           UnmatchedAlertStrategy = "ignore"
)

// AggregatorConfig 告警治理与聚合引擎配置 (纯三组专表规则驱动)
type AggregatorConfig struct {
	ProviderDedupRules     []ProviderDedupRule    `json:"provider_dedup_rules"`               // 数据源专属去重与指纹策略集 (alert_dedup_rules)
	FilterRules            []FilterRule           `json:"filter_rules"`                       // 前置过滤与静默黑名单规则集 (alert_filter_rules)
	Rules                  []CorrelationRule      `json:"rules"`                              // 自定义场景关联收敛规则集 (alert_correlation_rules)
	UnmatchedAlertStrategy UnmatchedAlertStrategy `json:"unmatched_alert_strategy,omitempty"` // 未匹配关联规则时的兜底策略: "fallback_incident" (默认) | "ignore"
}

// DefaultAggregatorConfig 默认配置
func DefaultAggregatorConfig() AggregatorConfig {
	return AggregatorConfig{
		UnmatchedAlertStrategy: StrategyFallbackIncident,
		ProviderDedupRules:     []ProviderDedupRule{},
		FilterRules: []FilterRule{
			{
				ID:          "filter-test-env",
				Name:        "自动过滤测试与沙箱环境告警 (env=test/dev)",
				Enabled:     true,
				LabelMatch:  map[string]string{"env": "test"},
				Action:      "drop",
				Description: "当告警标签中包含 env=test 或 stage=dev 时，判定为沙箱噪音直接丢弃",
			},
			{
				ID:          "filter-info-level",
				Name:        "静默普通信息级别探测告警 (Severity=INFO)",
				Enabled:     true,
				Severities:  []Severity{SeverityInfo},
				Action:      "drop",
				Description: "日常探针心跳与正常信息通知不触发 Incident 生成",
			},
		},
		Rules: []CorrelationRule{
			{
				ID:             "rule-backbone-storm",
				Name:           "核心骨干链路与协议连锁风暴收敛",
				Enabled:        true,
				AlertNames:     []string{"LinkDown", "ISISAdjacencyLoss", "BGPSessionFlap", "HighDropRate"},
				IncidentPrefix: "[骨干风暴]",
				GroupBy:        "device",
				WindowMinutes:  3,
				Description:    "当同一设备发生物理链路中断且伴随 ISIS/BGP 协议会话丢失时，自动收敛为单一核心事件 (3分钟短窗口)",
			},
			{
				ID:             "rule-srv6-slice-degrade",
				Name:           "SRv6 业务切片 SLA 性能劣化级联收敛",
				Enabled:        true,
				AlertNames:     []string{"SliceBandwidthViolation", "SliceLatencyViolation", "SliceDropRateHigh"},
				IncidentPrefix: "[切片劣化]",
				GroupBy:        "slice",
				WindowMinutes:  15,
				Description:    "针对同一网络切片的多项 SLA 指标越限告警，自动聚合至对应业务切片事件 (15分钟长窗口)",
			},
		},
	}
}

// Incident 聚合后的运维事件 (Alert Event)
type Incident struct {
	ID           string             `json:"id"`                     // 事件 UUID
	Title        string             `json:"title"`                  // 事件摘要
	Severity     Severity           `json:"severity"`               // 聚合后的最高告警级别
	PrimaryURI   string             `json:"primary_uri"`            // 首要疑似故障源 URI
	AffectedURIs []string           `json:"affected_uris"`          // 受影响的所有实体 URI 集合
	Alerts       []*NormalizedAlert `json:"alerts"`                 // 聚合收敛的归一化告警列表
	RuleID       string             `json:"rule_id,omitempty"`      // 命中的关联收敛规则 ID
	GroupKey     string             `json:"group_key,omitempty"`    // 动态计算的收敛聚合唯一键 (用于 O(1) 分桶收敛)
	CreatedAt    time.Time          `json:"created_at"`             // 事件生成时间
	UpdatedAt    time.Time          `json:"updated_at"`             // 最近更新时间
	WindowStart  time.Time          `json:"window_start"`           // 聚合窗口起始时间
	WindowEnd    time.Time          `json:"window_end"`             // 聚合窗口结束时间
	Status       IncidentStatus     `json:"status"`                 // open / analyzing / resolved
	HasRCAReport bool               `json:"has_rca_report"`         // 是否已有 RCA 排障诊断报告
	RCAReportCount int              `json:"rca_report_count"`       // 关联的 RCA 排障报告总数
}

// IncidentStats 聚合事件宏观统计指标
type IncidentStats struct {
	TotalOpen          int     `json:"total_open"`            // 当前未关闭活跃事件总数
	CriticalCount      int     `json:"critical_count"`        // Critical 等级活跃事件数
	MajorCount         int     `json:"major_count"`           // Major 等级活跃事件数
	WarningCount       int     `json:"warning_count"`         // Warning 等级活跃事件数
	InfoCount          int     `json:"info_count"`            // Info 等级活跃事件数
	TotalRawAlerts     int     `json:"total_raw_alerts"`      // 关联收敛的原始/归一化告警总数
	NoiseReductionRate float64 `json:"noise_reduction_rate"`  // 告警收敛降噪百分比 (0.0 ~ 100.0)
}

// IncidentQueryParams 事件列表分页与多维检索查询参数
type IncidentQueryParams struct {
	Page       int            `json:"page"`                 // 当前页码 (从 1 开始)
	PageSize   int            `json:"page_size"`            // 每页大小
	Status     IncidentStatus `json:"status,omitempty"`     // 状态过滤 (open/analyzing/resolved)
	Severity   Severity       `json:"severity,omitempty"`   // 严重级别过滤 (critical/warning/info)
	PrimaryURI string         `json:"primary_uri,omitempty"` // 首要故障源 URI 过滤
	Keyword    string         `json:"keyword,omitempty"`    // 关键字全局搜索 (标题、URI、ID)
	StartTime  *time.Time     `json:"start_time,omitempty"` // 开始时间范围
	EndTime    *time.Time     `json:"end_time,omitempty"`   // 结束时间范围
	HasRCA     *bool          `json:"has_rca,omitempty"`    // 是否已有 RCA 排障诊断报告过滤 (true: 已诊断, false: 待诊断)
}

// IncidentPageResult 事件分页结果集合
type IncidentPageResult struct {
	Items    []*Incident `json:"items"`     // 当前页事件列表
	Total    int         `json:"total"`     // 符合条件的总记录数
	Page     int         `json:"page"`      // 当前页码
	PageSize int         `json:"page_size"` // 每页大小
}

// AlertQueryParams 告警流分页与多维检索查询参数
type AlertQueryParams struct {
	Page             int        `json:"page"`                        // 当前页码 (从 1 开始)
	PageSize         int        `json:"page_size"`                   // 每页大小
	Severity         Severity   `json:"severity,omitempty"`          // 级别过滤 (critical/major/minor/warning/info)
	ProviderID       string     `json:"provider_id,omitempty"`       // 来源 Provider ID 或名称过滤
	Keyword          string     `json:"keyword,omitempty"`           // 搜索关键词 (名称/URI/指纹/描述/标签)
	FlappingOnly     bool       `json:"flapping_only,omitempty"`     // 是否只看震荡告警 (flap_count > 0)
	IncludeDismissed bool       `json:"include_dismissed,omitempty"` // true 时返回已 Dismiss 告警（保留兼容）
	DismissedOnly    bool       `json:"dismissed_only,omitempty"`    // true 时仅看已 Dismiss 的告警
	Dismissed        string     `json:"dismissed,omitempty"`         // 三态过滤: "false"(默认仅活跃), "true"/"only"(仅已忽略), "all"(全部)
	StartTime        *time.Time `json:"start_time,omitempty"`        // 开始时间范围
	EndTime          *time.Time `json:"end_time,omitempty"`          // 结束时间范围
}

// AlertPageResult 告警流分页结果集合
type AlertPageResult struct {
	Items          []*NormalizedAlert `json:"items"`           // 当前页告警列表
	Total          int                `json:"total"`           // 当前过滤条件下的总记录数
	ActiveTotal    int                `json:"active_total"`    // 当前活跃（未忽略）总数
	DismissedTotal int                `json:"dismissed_total"` // 当前已忽略总数
	Page           int                `json:"page"`            // 当前页码
	PageSize       int                `json:"page_size"`       // 每页大小
}



