// Package alert 提供轻量级告警接入、指纹去重与事件化聚合引擎（吸纳 Keep AIOps 核心思想）
package alert

import (
	"time"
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

// RawAlert 原始告警输入 (来自 Prometheus / Controller / Webhook)
type RawAlert struct {
	Source      string            `json:"source"`                 // 数据源标识: prometheus / controller / zabbix
	Name        string            `json:"name"`                   // 告警名称: LinkDown / BGPNeighborLoss / HighDropRate
	Severity    Severity          `json:"severity"`               // 告警严重级别
	EntityName  string            `json:"entity_name"`            // 设备/接口名: Router-01 / GigabitEthernet0/0/1
	EntityType  string            `json:"entity_type,omitempty"`  // 对应本体标签: Device / Interface / Link (可选)
	StartedAt   time.Time         `json:"started_at,omitempty"`   // 告警产生时间
	Labels      map[string]string `json:"labels,omitempty"`       // 原始标签集
	Description string            `json:"description,omitempty"`  // 详细描述
}

// NormalizedAlert 归一化后的告警
type NormalizedAlert struct {
	Fingerprint string            `json:"fingerprint"`  // SHA256 指纹 (由 source+name+entity_uri+key_labels 派生)
	EntityURI   string            `json:"entity_uri"`   // 映射生成的统一图节点 URI (如 device:pe-01)
	EntityType  string            `json:"entity_type"`  // Device / Interface / Link / ISIS / BGP
	Source      string            `json:"source"`       // 来源
	Name        string            `json:"name"`         // 告警名
	Severity    Severity          `json:"severity"`     // 级别
	StartedAt   time.Time         `json:"started_at"`   // 首次发生时间
	LastSeenAt  time.Time         `json:"last_seen_at"` // 最近一次收到时间
	Count       int               `json:"count"`        // 窗口期内重复触发次数
	FlapCount   int               `json:"flap_count"`   // 状态翻转/震荡频次
	Labels      map[string]string `json:"labels"`       // 归一化标签集
	Description string            `json:"description"`  // 描述
}

// AggregatorConfig 告警治理与聚合引擎配置 (支持动态热更新)
type AggregatorConfig struct {
	DedupWindowMinutes int      `json:"dedup_window_minutes"` // 相同告警去重抑制窗口 (分钟)，默认 3
	GroupWindowMinutes int      `json:"group_window_minutes"` // 关联告警聚合成 Incident 的时间窗口 (分钟)，默认 5
	FingerprintFields  []string `json:"fingerprint_fields"`   // 参与计算指纹的核心字段 (如 source, name, entity_uri, severity)
	IgnoredLabels      []string `json:"ignored_labels"`       // 计算指纹时忽略的跳变标签 (如 timestamp, value, pid)
	MaxAlerts          int      `json:"max_alerts"`           // 内存中最多保留的历史告警条数，默认 2000
}

// DefaultAggregatorConfig 默认配置
func DefaultAggregatorConfig() AggregatorConfig {
	return AggregatorConfig{
		DedupWindowMinutes: 3,
		GroupWindowMinutes: 5,
		FingerprintFields:  []string{"source", "name", "entity_uri"},
		IgnoredLabels:      []string{"timestamp", "time", "count", "description", "value", "temp", "pid"},
		MaxAlerts:          2000,
	}
}

// Incident 聚合后的运维事件 (Alert Event)
type Incident struct {
	ID           string             `json:"id"`            // 事件 UUID
	Title        string             `json:"title"`         // 事件摘要
	Severity     Severity           `json:"severity"`      // 聚合后的最高告警级别
	PrimaryURI   string             `json:"primary_uri"`   // 首要疑似故障源 URI
	AffectedURIs []string           `json:"affected_uris"` // 受影响的所有实体 URI 集合
	Alerts       []*NormalizedAlert `json:"alerts"`        // 聚合收敛的归一化告警列表
	CreatedAt    time.Time          `json:"created_at"`    // 事件生成时间
	UpdatedAt    time.Time          `json:"updated_at"`    // 最近更新时间
	WindowStart  time.Time          `json:"window_start"`  // 聚合窗口起始时间
	WindowEnd    time.Time          `json:"window_end"`    // 聚合窗口结束时间
	Status       IncidentStatus     `json:"status"`        // open / analyzing / resolved
}
