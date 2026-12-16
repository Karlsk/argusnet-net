// Package connector 定义数据源适配器接口。
// 每个数据源（Netbox/Controller/CMDB）实现一个 Connector，
// 由 SyncService 通过 ConnectorRegistry 发现和调用。
package connector

import (
	"context"
	"errors"
	"sync"
)

// Sentinel errors for connector operations.
var (
	// ErrNotImplemented indicates a capability is not yet available.
	// Connector.Stream returns this error during MVP phase.
	ErrNotImplemented = errors.New("not implemented")

	// ErrConnectorNotFound indicates the requested connector
	// does not exist in the registry.
	ErrConnectorNotFound = errors.New("connector not found")
)

// Connector 数据源适配器接口。
// 每个数据源（Netbox/Controller/CMDB/Mock）实现一个 Connector。
// Connector 只输出 Resource，不做字段映射或校验。
type Connector interface {
	// Metadata 返回连接器元信息。
	Metadata() ConnectorMetadata

	// Collect 全量拉取指定实体类型的数据。
	// 返回空切片表示该类型无数据（非错误）。
	// 超时或不可达时返回带上下文的错误。
	Collect(ctx context.Context, entityType string) ([]Resource, error)

	// Stream 流式推送增量变更。
	// MVP 阶段返回 (nil, ErrNotImplemented)，V1 接入 Kafka。
	Stream(ctx context.Context, entityType string) (<-chan Resource, error)

	// Ping 健康检查，验证数据源连通性。
	// 返回 nil表示数据源可达，返回 error 表示不可达或超时。
	Ping(ctx context.Context) error
}

// DeviceConfigFetcher 可选扩展接口：支持获取设备当前全量运行配置 (Running-Config) 的连接器。
type DeviceConfigFetcher interface {
	FetchCurrentConfig(ctx context.Context, peName string) (string, error)
}

// DeviceCredentialRecord 表示连接器采集到的单台设备 SSH 登录凭据。
// PlainSecret 为明文密码或私钥，严禁写入日志、Resource.Properties 或 GraphDB。
type DeviceCredentialRecord struct {
	DeviceUID      string // 设备标识（serial_number / hostname / device:<uid>，落库前统一 NormalizeDeviceUID）
	ConnectorName  string // 来源连接器名（如 "controller_prod"）
	SSHPort        int    // 默认 22（<=0 或 >65535 时回退 22）
	Username       string // 登录用户名（为空时跳过该条）
	AuthType       string // "PASSWORD" | "PRIVATE_KEY"，留空默认 "PASSWORD"
	PlainSecret    string // 明文密钥（为空时跳过该条）
	PrivilegeLevel string // "READ_ONLY" | "READ_WRITE"，留空默认 "READ_ONLY"
}

// DeviceCredentialFetcher 可选扩展接口：支持在全量同步期间提取设备 SSH 凭据的连接器。
// 与 DeviceConfigFetcher 一致，未实现的连接器在 FullSync 中自然跳过。
type DeviceCredentialFetcher interface {
	FetchDeviceCredentials(ctx context.Context) ([]DeviceCredentialRecord, error)
}

// ConnectorRegistry 连接器注册中心。
// 以 Connector 的 Metadata().Name 为 key 存储连接器。
type ConnectorRegistry struct {
	mu         sync.RWMutex
	connectors map[string]Connector
}

// NewConnectorRegistry 创建空的连接器注册中心。
func NewConnectorRegistry() *ConnectorRegistry {
	return &ConnectorRegistry{
		connectors: make(map[string]Connector),
	}
}

// Register 注册连接器，以 Metadata().Name 为 key。
func (r *ConnectorRegistry) Register(c Connector) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.connectors[c.Metadata().Name] = c
}

// Get 按名称获取连接器。
// 未找到时返回 ErrConnectorNotFound。
func (r *ConnectorRegistry) Get(name string) (Connector, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	c, ok := r.connectors[name]
	if !ok {
		return nil, ErrConnectorNotFound
	}
	return c, nil
}

// List 列出所有已注册连接器的元信息。
func (r *ConnectorRegistry) List() []ConnectorMetadata {
	r.mu.RLock()
	defer r.mu.RUnlock()
	result := make([]ConnectorMetadata, 0, len(r.connectors))
	for _, c := range r.connectors {
		result = append(result, c.Metadata())
	}
	return result
}

// Unregister 从注册中心注销连接器。
func (r *ConnectorRegistry) Unregister(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.connectors, name)
}
