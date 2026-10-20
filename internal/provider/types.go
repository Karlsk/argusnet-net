package provider

import (
	"encoding/json"
	"time"
)

// ProviderType 数据源技术实现类型
type ProviderType string

const (
	ProviderTypeKafka      ProviderType = "kafka"
	ProviderTypeInfluxDB   ProviderType = "influxdb"   // InfluxDB 遥测时序数据库 (兼容 1.x 与 2.x)
	ProviderTypePrometheus ProviderType = "prometheus" // 预留
	ProviderTypeWebhook    ProviderType = "webhook"    // 预留
	ProviderTypeZabbix     ProviderType = "zabbix"     // 预留
)

// ProviderCategory 业务流向分类
type ProviderCategory string

const (
	CategoryAlert    ProviderCategory = "alert"    // 监控告警流
	CategoryTopology ProviderCategory = "topology" // 拓扑变更流
	CategoryMetric   ProviderCategory = "metric"   // 性能指标流
)

// KafkaConfig Kafka 专属配置
type KafkaConfig struct {
	Brokers       string `json:"brokers"`
	Topic         string `json:"topic"`
	GroupID       string `json:"group_id"`
	InitialOffset string `json:"initial_offset,omitempty"` // "latest" (仅收最新) 或 "oldest" (全量追溯，默认)
	SASLUser      string `json:"sasl_user,omitempty"`
	SASLPass      string `json:"sasl_pass,omitempty"`
}

// InfluxDBConfig InfluxDB 专属连接配置（全面兼容 1.x 与 2.x）
type InfluxDBConfig struct {
	// Version 版本标识: "v1" (1.x), "v2" (2.x), 或 "auto" (自动探测，默认)
	Version string `json:"version"` // "v1" | "v2" | "auto"

	// URL 服务端地址，如 "http://172.17.1.200:8086"
	URL string `json:"url"`

	// ── 2.x 专属配置 ──
	Token  string `json:"token,omitempty"`  // 2.x API 访问令牌 (Token)
	Org    string `json:"org,omitempty"`    // 2.x 组织 (Organization)
	Bucket string `json:"bucket,omitempty"` // 2.x 存储桶 (Bucket)

	// ── 1.x 专属配置 ──
	Database        string `json:"database,omitempty"`         // 1.x 数据库名
	RetentionPolicy string `json:"retention_policy,omitempty"` // 1.x 保留策略 (可选，默认 default/autogen)
	Username        string `json:"username,omitempty"`         // 1.x 用户名 (可选)
	Password        string `json:"password,omitempty"`         // 1.x 密码 (可选)

	// ── 高级选项 ──
	TimeoutSeconds int `json:"timeout_seconds,omitempty"` // HTTP 超时时间（秒，默认 5）
}

// DataProvider 数据源提供商实体
type DataProvider struct {
	ID           string           `json:"id"`
	Name         string           `json:"name"`
	ProviderType ProviderType     `json:"provider_type"`
	Category     ProviderCategory `json:"category"`
	Enabled      bool             `json:"enabled"`
	Config       json.RawMessage  `json:"config"`
	Status       string           `json:"status"` // "HEALTHY", "ERROR", "DISCONNECTED", "IDLE"
	LastSyncAt   *time.Time       `json:"last_sync_at,omitempty"`
	LastError    string           `json:"last_error,omitempty"`
	Description  string           `json:"description,omitempty"`
	CreatedAt    time.Time        `json:"created_at"`
	UpdatedAt    time.Time        `json:"updated_at"`
}
