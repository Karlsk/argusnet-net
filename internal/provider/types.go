package provider

import (
	"encoding/json"
	"time"
)

// ProviderType 数据源技术实现类型
type ProviderType string

const (
	ProviderTypeKafka      ProviderType = "kafka"
	ProviderTypePrometheus ProviderType = "prometheus" // 预留
	ProviderTypeWebhook    ProviderType = "webhook"    // 预留
	ProviderTypeZabbix     ProviderType = "zabbix"     // 预留
)

// ProviderCategory 业务流向分类
type ProviderCategory string

const (
	CategoryAlert    ProviderCategory = "alert"    // 监控告警流
	CategoryTopology ProviderCategory = "topology" // 拓扑变更流
	CategoryMetric   ProviderCategory = "metric"   // 性能指标流 (预留)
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
