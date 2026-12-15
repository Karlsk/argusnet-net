// Package config 提供全局配置加载功能，基于 Viper 实现 YAML 文件加载与环境变量覆盖
package config

import (
	"fmt"
	"os"
	"strconv"

	"github.com/spf13/viper"
)

// Config 服务全局配置。
// 事件处理架构分为两层：
//   - DataSource 层（Kafka）：从外部系统接收事件，cfg.Kafka.Enabled 控制是否启用
//   - EventBus 层（Channel/Kafka）：内部事件管道，cfg.EventBus.Mode 控制实现模式
type Config struct {
	Neo4J         Neo4JConfig         `mapstructure:"neo4j"`
	Graph         GraphConfig         `mapstructure:"graph"` // 图数据库驱动配置 ("pg_memory" | "neo4j")
	Server        ServerConfig        `mapstructure:"server"`
	Snapshot      SnapshotConfig      `mapstructure:"snapshot"`
	Schema        SchemaConfig        `mapstructure:"schema"`
	Channel       ChannelConfig       `mapstructure:"channel"`
	Kafka         KafkaConfig         `mapstructure:"kafka"`         // 数据源层（DataSource Layer）
	EventBus      EventBusConfig      `mapstructure:"event_bus"`     // 事件总线层（EventBus Layer）
	Postgres      PGConfig            `mapstructure:"postgres"`      // V2: PostgreSQL 元数据存储
	Observability ObservabilityConfig `mapstructure:"observability"` // V2: 可观测性（OTel 追踪）
	SOP           SOPConfig           `mapstructure:"sop"`           // SOP 故障排障与自愈服务
	Alert         AlertConfig         `mapstructure:"alert"`         // 告警接入与治理配置
	Auth          AuthConfig          `mapstructure:"auth"`          // 用户鉴权与 OAuth2/JWT 配置
	Bastion       BastionConfig       `mapstructure:"bastion"`       // v5: 受控 SSH 网关、凭据加密与 WebSSH 配置
}

// BastionConfig 受控 SSH 网关与凭据管理配置（供 spec_01/02/04 复用）。
type BastionConfig struct {
	AESKey              string `mapstructure:"aes_key"`                // 32 字节（支持 BASTION_AES_KEY 覆盖）
	EnforceReadonlyCred bool   `mapstructure:"enforce_readonly_cred"`  // spec_02 默认 true
	PerDeviceQueueSize  int    `mapstructure:"per_device_queue_size"`  // spec_02 默认 8
	QueueWaitTimeoutSec int    `mapstructure:"queue_wait_timeout_sec"` // spec_02 默认 15
	IdleTTLSec          int    `mapstructure:"idle_ttl_sec"`           // spec_02 默认 180
	CastDir             string `mapstructure:"cast_dir"`               // spec_04 默认 "data/casts"
	CastRetentionDays   int    `mapstructure:"cast_retention_days"`    // spec_04 默认 90
	CastCompressGzip    bool   `mapstructure:"cast_compress_gzip"`     // spec_04c 默认 true（Close 后原子压缩为 .cast.gz）
	CastMaxTotalMB      int    `mapstructure:"cast_max_total_mb"`      // spec_04c 默认 5120（5GB，支持 BASTION_CAST_MAX_TOTAL_MB 覆盖；<=0 不限制）
	WebSSHMaxPerDevice  int    `mapstructure:"webssh_max_per_device"`  // spec_04 默认 3
}

// AuthConfig 用户认证与 JWT 配置
type AuthConfig struct {
	Enabled        bool         `mapstructure:"enabled"`
	JWTSecret      string       `mapstructure:"jwt_secret"`
	JWTExpireHours int          `mapstructure:"jwt_expire_hours"`
	DevMode        bool         `mapstructure:"dev_mode"`
	APIKeys        []string     `mapstructure:"api_keys"`
	OAuth2         OAuth2Config `mapstructure:"oauth2"`
}

// OAuth2Config OAuth2 Client 配置
type OAuth2Config struct {
	Provider     string   `mapstructure:"provider"`
	ClientID     string   `mapstructure:"client_id"`
	ClientSecret string   `mapstructure:"client_secret"`
	AuthURL      string   `mapstructure:"auth_url"`
	TokenURL     string   `mapstructure:"token_url"`
	UserInfoURL  string   `mapstructure:"user_info_url"`
	RedirectURL  string   `mapstructure:"redirect_url"`
	Scopes       []string `mapstructure:"scopes"`
}

// AlertConfig 告警接入配置。
type AlertConfig struct {
	Kafka KafkaConfig `mapstructure:"kafka"` // 告警 Kafka 数据源
}

// SOPConfig 外部 AIOps / SOP 诊断服务配置。
type SOPConfig struct {
	Enabled        bool   `mapstructure:"enabled"`         // 是否启用外部 SOP 调用 (false 使用内置规则引擎)
	BaseURL        string `mapstructure:"base_url"`        // 外部 AIOps 服务 Base URL (如 http://127.0.0.1:7801)
	WorkflowID     string `mapstructure:"workflow_id"`     // 工作流 ID，默认 nightgate_analysis
	Endpoint       string `mapstructure:"endpoint"`        // 兼容单接口模式 (可选)
	TimeoutSeconds int    `mapstructure:"timeout_seconds"` // 超时时间 (秒)
	APIKey         string `mapstructure:"api_key"`         // 可选认证 Token
}

// Neo4JConfig 是 Neo4j 连接配置
type Neo4JConfig struct {
	URI       string `mapstructure:"uri"`
	User      string `mapstructure:"user"`
	Password  string `mapstructure:"password"`
	DefaultDB string `mapstructure:"default_db"`
}

// GraphConfig 是图数据库引擎驱动配置（v5 起默认 pg_memory，可选 neo4j 兼容）
type GraphConfig struct {
	Driver string `mapstructure:"driver"` // "pg_memory" | "neo4j"
}

// ServerConfig 是 HTTP 服务配置
type ServerConfig struct {
	Port int `mapstructure:"port"`
}

// SnapshotConfig 是快照管理配置
type SnapshotConfig struct {
	Dir           string `mapstructure:"dir"`
	MaxActive     int    `mapstructure:"max_active"`
	RetentionDays int    `mapstructure:"retention_days"` // V1-20: TTL 保留天数，0 = 不自动清理
}

// SchemaConfig 是本体 Schema 配置
type SchemaConfig struct {
	OntologyDir string `mapstructure:"ontology_dir"`
}

// ChannelConfig 是内存 Channel 缓冲配置（EventBus 层 Channel 模式使用）。
type ChannelConfig struct {
	BufferSize int `mapstructure:"buffer_size"`
}

// KafkaConfig 数据源层 Kafka 配置（DataSource Layer）。
// Enabled=true 时启动 Kafka DataSource Consumer，从外部 Kafka Topic 消费事件，
// 通过 publisher.Publish(event) 写入 EventBus。
// Enabled=false 时仅使用 Webhook 作为唯一数据源。
type KafkaConfig struct {
	Enabled  bool     `mapstructure:"enabled"`   // 是否启用 Kafka 数据源
	Brokers  []string `mapstructure:"brokers"`   // Kafka broker 地址
	Topic    string   `mapstructure:"topic"`     // 外部事件 Topic（数据源 Topic）
	GroupID  string   `mapstructure:"group_id"`  // Consumer Group ID
	SASLUser string   `mapstructure:"sasl_user"` // 可选 SASL 认证
	SASLPass string   `mapstructure:"sasl_pass"` // 可选 SASL 认证
}

// EventBusConfig 事件总线层配置（EventBus Layer）。
// Mode 决定事件总线实现：
//   - "channel"：内存 Channel（默认，V1 兼容，进程重启丢失事件）
//   - "kafka"：Kafka Topic（持久化，进程重启不丢事件）
//
// Fallback 机制仅作用于 EventBus 层：当 Mode="kafka" 且 Kafka 不可用时，
// 自动降级到内存 Channel，确保事件不丢失。
type EventBusConfig struct {
	Mode  string              `mapstructure:"mode"`  // "channel" | "kafka"
	Kafka EventBusKafkaConfig `mapstructure:"kafka"` // EventBus Kafka 配置
}

// EventBusKafkaConfig EventBus 层 Kafka 实现配置。
// 用于 EventBus 的 Publisher/Consumer 共享同一个 Kafka Topic。
type EventBusKafkaConfig struct {
	Brokers  []string `mapstructure:"brokers"`   // Kafka broker 地址
	Topic    string   `mapstructure:"topic"`     // EventBus 内部 Topic
	GroupID  string   `mapstructure:"group_id"`  // Consumer Group ID
	SASLUser string   `mapstructure:"sasl_user"` // 可选 SASL 认证
	SASLPass string   `mapstructure:"sasl_pass"` // 可选 SASL 认证
}

// PGConfig PostgreSQL 配置。
// Enabled=false 时不初始化 PostgreSQL 连接，不影响现有功能。
type PGConfig struct {
	Enabled  bool   `mapstructure:"enabled"`   // false = 不启用 PostgreSQL
	URL      string `mapstructure:"url"`       // postgres://user:pass@host:port/db?sslmode=disable
	MaxConns int32  `mapstructure:"max_conns"` // 最大连接数，默认 10
	MinConns int32  `mapstructure:"min_conns"` // 最小连接数，默认 2
}

// ObservabilityConfig 可观测性配置（V2-16）。
// OTelEndpoint 为空时使用 Noop Tracer，零开销，向后兼容 V1。
type ObservabilityConfig struct {
	OTelEndpoint string `mapstructure:"otel_endpoint"` // OTLP Collector 地址，空 = Noop
	ServiceName  string `mapstructure:"service_name"`  // 服务名称，默认 network-digital-twin
}

// Load 从 YAML 文件加载配置，支持环境变量覆盖
// path: 配置文件路径（如 configs/config.yaml）
func Load(path string) (*Config, error) {
	v := viper.New()
	v.SetConfigFile(path)
	v.AutomaticEnv() // 支持环境变量覆盖

	// 设置默认值
	v.SetDefault("graph.driver", "pg_memory")
	v.SetDefault("neo4j.default_db", "default")
	v.SetDefault("server.port", 8080)
	v.SetDefault("snapshot.dir", "snapshots")
	v.SetDefault("snapshot.max_active", 5)
	v.SetDefault("snapshot.retention_days", 0) // V1-20: 默认不自动清理
	v.SetDefault("schema.ontology_dir", "ontology")
	v.SetDefault("channel.buffer_size", 100)
	v.SetDefault("kafka.enabled", false)
	v.SetDefault("kafka.topic", "external-sync-events")
	v.SetDefault("kafka.group_id", "network-twin")
	v.SetDefault("event_bus.mode", "channel")
	v.SetDefault("event_bus.kafka.topic", "internal-sync-events")
	v.SetDefault("event_bus.kafka.group_id", "network-twin")
	v.SetDefault("postgres.enabled", false)
	v.SetDefault("postgres.max_conns", 10)
	v.SetDefault("postgres.min_conns", 2)
	v.SetDefault("observability.otel_endpoint", "") // 默认 Noop
	v.SetDefault("observability.service_name", "network-digital-twin")
	v.SetDefault("sop.enabled", true)
	v.SetDefault("sop.base_url", "http://127.0.0.1:7801")
	v.SetDefault("sop.workflow_id", "nightgate_analysis")
	v.SetDefault("sop.timeout_seconds", 60)
	v.SetDefault("auth.enabled", true)
	v.SetDefault("auth.jwt_secret", "network-digital-twin-default-secret-key-32b")
	v.SetDefault("auth.jwt_expire_hours", 24)
	v.SetDefault("auth.dev_mode", true) // 默认开启开发模式快速体验
	v.SetDefault("auth.oauth2.scopes", []string{"openid", "profile", "email"})
	v.SetDefault("bastion.aes_key", "")
	v.SetDefault("bastion.enforce_readonly_cred", true)
	v.SetDefault("bastion.per_device_queue_size", 8)
	v.SetDefault("bastion.queue_wait_timeout_sec", 15)
	v.SetDefault("bastion.idle_ttl_sec", 180)
	v.SetDefault("bastion.cast_dir", "data/casts")
	v.SetDefault("bastion.cast_retention_days", 90)
	v.SetDefault("bastion.cast_compress_gzip", true)
	v.SetDefault("bastion.cast_max_total_mb", 5120)
	v.SetDefault("bastion.webssh_max_per_device", 3)

	if err := v.ReadInConfig(); err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}

	var cfg Config
	if err := v.Unmarshal(&cfg); err != nil {
		return nil, fmt.Errorf("unmarshal config: %w", err)
	}

	// 手动应用环境变量覆盖（viper.Unmarshal 对嵌套 key 的 env 支持不完整）
	applyEnvOverrides(&cfg)

	return &cfg, nil
}

// applyEnvOverrides 从环境变量覆盖配置值
func applyEnvOverrides(cfg *Config) {
	if v := envStr("GRAPH_DRIVER"); v != "" {
		cfg.Graph.Driver = v
	}
	if v := envStr("NEO4J_URI"); v != "" {
		cfg.Neo4J.URI = v
	}
	if v := envStr("NEO4J_USER"); v != "" {
		cfg.Neo4J.User = v
	}
	if v := envStr("NEO4J_PASSWORD"); v != "" {
		cfg.Neo4J.Password = v
	}
	if v := envStr("NEO4J_DEFAULT_DB"); v != "" {
		cfg.Neo4J.DefaultDB = v
	}
	// 数据源层（DataSource Layer）
	if v := envStr("KAFKA_ENABLED"); v == "true" {
		cfg.Kafka.Enabled = true
	}
	// 事件总线层（EventBus Layer）
	if v := envStr("EVENT_BUS_MODE"); v != "" {
		cfg.EventBus.Mode = v
	}
	// PostgreSQL 元数据存储
	if v := envStr("POSTGRES_ENABLED"); v == "true" {
		cfg.Postgres.Enabled = true
	}
	if v := envStr("POSTGRES_URL"); v != "" {
		cfg.Postgres.URL = v
	}
	// 可观测性（OTel 追踪）
	if v := envStr("OTEL_ENDPOINT"); v != "" {
		cfg.Observability.OTelEndpoint = v
	}
	if v := envStr("SERVICE_NAME"); v != "" {
		cfg.Observability.ServiceName = v
	}
	// SOP 诊断服务
	if v := envStr("SOP_ENABLED"); v == "true" {
		cfg.SOP.Enabled = true
	} else if v == "false" {
		cfg.SOP.Enabled = false
	}
	if v := envStr("SOP_BASE_URL"); v != "" {
		cfg.SOP.BaseURL = v
	}
	if v := envStr("SOP_WORKFLOW_ID"); v != "" {
		cfg.SOP.WorkflowID = v
	}
	if v := envStr("SOP_ENDPOINT"); v != "" {
		cfg.SOP.Endpoint = v
	}
	if v := envStr("SOP_API_KEY"); v != "" {
		cfg.SOP.APIKey = v
	}
	// 认证与 OAuth2 环境变量覆盖
	if v := envStr("AUTH_ENABLED"); v == "true" {
		cfg.Auth.Enabled = true
	} else if v == "false" {
		cfg.Auth.Enabled = false
	}
	if v := envStr("AUTH_JWT_SECRET"); v != "" {
		cfg.Auth.JWTSecret = v
	}
	if v := envStr("AUTH_DEV_MODE"); v == "true" {
		cfg.Auth.DevMode = true
	} else if v == "false" {
		cfg.Auth.DevMode = false
	}
	if v := envStr("OAUTH2_CLIENT_ID"); v != "" {
		cfg.Auth.OAuth2.ClientID = v
	}
	if v := envStr("OAUTH2_CLIENT_SECRET"); v != "" {
		cfg.Auth.OAuth2.ClientSecret = v
	}
	if v := envStr("OAUTH2_AUTH_URL"); v != "" {
		cfg.Auth.OAuth2.AuthURL = v
	}
	if v := envStr("OAUTH2_TOKEN_URL"); v != "" {
		cfg.Auth.OAuth2.TokenURL = v
	}
	if v := envStr("OAUTH2_USER_INFO_URL"); v != "" {
		cfg.Auth.OAuth2.UserInfoURL = v
	}
	if v := envStr("OAUTH2_REDIRECT_URL"); v != "" {
		cfg.Auth.OAuth2.RedirectURL = v
	}
	// Bastion 凭据加密密钥与录像磁盘配额覆盖
	if v := envStr("BASTION_AES_KEY"); v != "" {
		cfg.Bastion.AESKey = v
	}
	if v := envStr("BASTION_CAST_MAX_TOTAL_MB"); v != "" {
		if mb, err := strconv.Atoi(v); err == nil {
			cfg.Bastion.CastMaxTotalMB = mb
		}
	}
}

func envStr(key string) string {
	v, _ := os.LookupEnv(key)
	return v
}
