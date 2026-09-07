package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"gitlab.com/pml/network-digital-twin/internal/connector"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

// ConnectorService 提供连接器的动态配置管理与热重载服务。
type ConnectorService struct {
	repo     repository.ConnectorConfigRepository
	registry *connector.ConnectorRegistry
	factory  *connector.ConnectorFactory
}

// NewConnectorService 创建 ConnectorService 实例。
func NewConnectorService(
	repo repository.ConnectorConfigRepository,
	registry *connector.ConnectorRegistry,
	factory *connector.ConnectorFactory,
) *ConnectorService {
	return &ConnectorService{
		repo:     repo,
		registry: registry,
		factory:  factory,
	}
}

// List 列出所有已注册的连接器的配置及当前状态。
func (s *ConnectorService) List(ctx context.Context) ([]repository.ConnectorConfigRecord, error) {
	return s.repo.List(ctx)
}

// UpdateConfig 更新连接器配置，重新实例化该连接器，并注册到 Registry 中生效（零停机热重载）。
func (s *ConnectorService) UpdateConfig(
	ctx context.Context,
	name string,
	configJSON []byte,
	entityTypesJSON []byte,
	priority int,
) error {
	// 1. 查询数据库中现有的连接器记录
	rec, err := s.repo.GetByName(ctx, name)
	if err != nil {
		return fmt.Errorf("connector %q not found in repository: %w", name, err)
	}

	// 2. 更新对应字段
	rec.Config = configJSON
	rec.EntityTypes = entityTypesJSON
	rec.Priority = priority
	rec.Status = "active" // 重载时恢复正常状态

	// 3. 回写持久化
	if err := s.repo.Upsert(ctx, *rec); err != nil {
		return fmt.Errorf("persist connector config: %w", err)
	}

	// 4. 解析配置并重构连接器实例
	var configMap map[string]any
	if err := json.Unmarshal(configJSON, &configMap); err != nil {
		return fmt.Errorf("unmarshal config json: %w", err)
	}

	var ets []string
	if err := json.Unmarshal(entityTypesJSON, &ets); err != nil {
		return fmt.Errorf("unmarshal entity types json: %w", err)
	}

	c, err := s.factory.Create(connector.ConnectorConfigEntry{
		Name:        rec.Name,
		Type:        rec.Type,
		Config:      configMap,
		EntityTypes: ets,
	})
	if err != nil {
		// 如果重构失败，更新数据库状态为 "error"
		_ = s.repo.UpdateStatus(ctx, name, "error")
		return fmt.Errorf("instantiate connector %q failed: %w", name, err)
	}

	// 5. 重新注册到内存注册中心以热更新生效
	s.registry.Register(c)
	slog.Info("connector config hot-reloaded successfully", "name", name, "type", rec.Type)

	return nil
}

// TestConnection 测试给定的连接器配置参数是否可以连通数据源（Ping）。
// 使用临时传入的参数就地通过 Factory 实例化一个临时 Connector 执行健康检查。
func (s *ConnectorService) TestConnection(
	ctx context.Context,
	name string,
	connType string,
	configJSON []byte,
	entityTypesJSON []byte,
) error {
	var configMap map[string]any
	if err := json.Unmarshal(configJSON, &configMap); err != nil {
		return fmt.Errorf("invalid config json: %w", err)
	}

	var ets []string
	if len(entityTypesJSON) > 0 {
		if err := json.Unmarshal(entityTypesJSON, &ets); err != nil {
			return fmt.Errorf("invalid entity types json: %w", err)
		}
	}

	// 1. 临时创建连接器
	c, err := s.factory.Create(connector.ConnectorConfigEntry{
		Name:        name,
		Type:        connType,
		Config:      configMap,
		EntityTypes: ets,
	})
	if err != nil {
		return fmt.Errorf("failed to initialize test connector: %w", err)
	}

	// 2. 调用 Ping 执行物理连通性测试
	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second) // 10s 连通超时限制
	defer cancel()

	if err := c.Ping(pingCtx); err != nil {
		// 健康检查失败，上报错误
		_ = s.repo.UpdateStatus(ctx, name, "error")
		return fmt.Errorf("datasource connection test failed: %w", err)
	}

	// 连接成功，自动将数据库状态标为 "active"，并更新 LastPing 时间
	_ = s.repo.UpdateStatus(ctx, name, "active")
	_ = s.repo.UpdateLastPing(ctx, name, time.Now())
	slog.Info("connector datasource connection ping test successful", "name", name)

	return nil
}

// ToggleStatus 启用或禁用指定的连接器。
func (s *ConnectorService) ToggleStatus(ctx context.Context, name string, enabled bool) error {
	rec, err := s.repo.GetByName(ctx, name)
	if err != nil {
		return fmt.Errorf("connector %q not found: %w", name, err)
	}

	if !enabled {
		// 禁用：从内存注册表中注销并更新状态
		s.registry.Unregister(name)
		if err := s.repo.UpdateStatus(ctx, name, "disabled"); err != nil {
			return fmt.Errorf("update status to disabled: %w", err)
		}
		slog.Info("connector disabled and unregistered", "name", name)
		return nil
	}

	// 启用：重新实例化并注册到内存
	var configMap map[string]any
	if err := json.Unmarshal(rec.Config, &configMap); err != nil {
		return fmt.Errorf("unmarshal config json: %w", err)
	}
	var ets []string
	if err := json.Unmarshal(rec.EntityTypes, &ets); err != nil {
		return fmt.Errorf("unmarshal entity types json: %w", err)
	}

	c, err := s.factory.Create(connector.ConnectorConfigEntry{
		Name:        rec.Name,
		Type:        rec.Type,
		Config:      configMap,
		EntityTypes: ets,
	})
	if err != nil {
		_ = s.repo.UpdateStatus(ctx, name, "error")
		return fmt.Errorf("instantiate connector %q failed: %w", name, err)
	}

	s.registry.Register(c)
	if err := s.repo.UpdateStatus(ctx, name, "active"); err != nil {
		return fmt.Errorf("update status to active: %w", err)
	}
	slog.Info("connector enabled and registered", "name", name)
	return nil
}

