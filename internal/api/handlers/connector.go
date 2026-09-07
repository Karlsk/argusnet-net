package handlers

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/gin-gonic/gin"

	"gitlab.com/pml/network-digital-twin/internal/api/response"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

// connectorService 连接器服务薄接口。
type connectorService interface {
	List(ctx context.Context) ([]repository.ConnectorConfigRecord, error)
	UpdateConfig(ctx context.Context, name string, configJSON []byte, entityTypesJSON []byte, priority int) error
	TestConnection(ctx context.Context, name string, connType string, configJSON []byte, entityTypesJSON []byte) error
	ToggleStatus(ctx context.Context, name string, enabled bool) error
}

// ConnectorHandler 连接器 API 控制器。
type ConnectorHandler struct {
	svc connectorService
}

// NewConnectorHandler 创建 ConnectorHandler 实例。
func NewConnectorHandler(svc connectorService) *ConnectorHandler {
	return &ConnectorHandler{svc: svc}
}

// ConnectorResponse 接口返回的数据结构。
type ConnectorResponse struct {
	Name        string          `json:"name"`
	Type        string          `json:"type"`
	Config      json.RawMessage `json:"config"`
	EntityTypes json.RawMessage `json:"entity_types"`
	Priority    int             `json:"priority"`
	Status      string          `json:"status"`
	LastPing    string          `json:"last_ping,omitempty"`
}

// ListConnectors 列出所有连接器配置。
//
// @Summary 获取连接器列表
// @Description 从数据库获取所有已注册的适配器连接配置及状态
// @Tags connector
// @Produce json
// @Success 200 {object} response.Response
// @Router /api/v1/connectors [get]
func (h *ConnectorHandler) ListConnectors(c *gin.Context) {
	records, err := h.svc.List(c.Request.Context())
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}

	var list []ConnectorResponse
	for _, r := range records {
		pingStr := ""
		if r.LastPing != nil {
			pingStr = r.LastPing.Format("2006-01-02 15:04:05")
		}

		list = append(list, ConnectorResponse{
			Name:        r.Name,
			Type:        r.Type,
			Config:      json.RawMessage(r.Config),
			EntityTypes: json.RawMessage(r.EntityTypes),
			Priority:    r.Priority,
			Status:      r.Status,
			LastPing:    pingStr,
		})
	}

	response.OK(c, list)
}

// UpdateConnectorRequest 动态修改连接器配置的请求体。
type UpdateConnectorRequest struct {
	Config      json.RawMessage `json:"config" binding:"required"`
	EntityTypes json.RawMessage `json:"entity_types" binding:"required"`
	Priority    int             `json:"priority"`
}

// UpdateConnector 更新连接器配置并实时热重载。
//
// @Summary 更新连接器配置并重载
// @Description 修改指定连接器的属性与认证 Token，完成保存并动态重新实例化生效
// @Tags connector
// @Accept json
// @Produce json
// @Param name path string true "连接器名称"
// @Param body body UpdateConnectorRequest true "更新字段"
// @Success 200 {object} response.Response
// @Failure 400 {object} response.Response
// @Failure 500 {object} response.Response
// @Router /api/v1/connectors/{name} [put]
func (h *ConnectorHandler) UpdateConnector(c *gin.Context) {
	name := c.Param("name")
	var req UpdateConnectorRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, err.Error())
		return
	}

	err := h.svc.UpdateConfig(c.Request.Context(), name, []byte(req.Config), []byte(req.EntityTypes), req.Priority)
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}

	response.OK(c, gin.H{"message": "connector config updated and hot-reloaded successfully"})
}

// TestConnectorRequest 测试连接的请求体。
type TestConnectorRequest struct {
	Type        string          `json:"type" binding:"required"`
	Config      json.RawMessage `json:"config" binding:"required"`
	EntityTypes json.RawMessage `json:"entity_types"`
}

// TestConnector 测试连接器健康检查连通性。
//
// @Summary 测试数据源连通性
// @Description 临时建立物理网络请求 Ping 测试数据源，返回可达性校验结果
// @Tags connector
// @Accept json
// @Produce json
// @Param name path string true "连接器名称"
// @Param body body TestConnectorRequest true "测试配置"
// @Success 200 {object} response.Response
// @Failure 400 {object} response.Response
// @Failure 500 {object} response.Response
// @Router /api/v1/connectors/{name}/test [post]
func (h *ConnectorHandler) TestConnector(c *gin.Context) {
	name := c.Param("name")
	var req TestConnectorRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, err.Error())
		return
	}

	err := h.svc.TestConnection(c.Request.Context(), name, req.Type, []byte(req.Config), []byte(req.EntityTypes))
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}

	response.OK(c, gin.H{"message": "connection test successful"})
}

// ToggleStatusRequest 启用/禁用连接器的请求体。
type ToggleStatusRequest struct {
	Enabled *bool `json:"enabled" binding:"required"`
}

// ToggleStatus 启用或停用指定的连接器。
//
// @Summary 启用/停用连接器
// @Description 动态启用或停用指定连接器，停用时从运行注册表中注销并停止采集
// @Tags connector
// @Accept json
// @Produce json
// @Param name path string true "连接器名称"
// @Param body body ToggleStatusRequest true "启停参数"
// @Success 200 {object} response.Response
// @Failure 400 {object} response.Response
// @Failure 500 {object} response.Response
// @Router /api/v1/connectors/{name}/status [patch]
func (h *ConnectorHandler) ToggleStatus(c *gin.Context) {
	name := c.Param("name")
	var req ToggleStatusRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, err.Error())
		return
	}

	if err := h.svc.ToggleStatus(c.Request.Context(), name, *req.Enabled); err != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}

	statusStr := "disabled"
	if *req.Enabled {
		statusStr = "active"
	}
	response.OK(c, gin.H{"message": "connector status updated successfully", "status": statusStr})
}

