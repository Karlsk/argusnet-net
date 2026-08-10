package handlers

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"gitlab.com/pml/network-digital-twin/internal/api/response"
	"gitlab.com/pml/network-digital-twin/internal/service"
)

// ConfigHandler 配置相关的 HTTP 请求处理器。
type ConfigHandler struct {
	mgr *service.ConfigManager
}

// NewConfigHandler 创建 ConfigHandler。
func NewConfigHandler(mgr *service.ConfigManager) *ConfigHandler {
	return &ConfigHandler{mgr: mgr}
}

// GetConfig 获取当前配置。
//
// @Summary 获取系统动态配置
// @Description 返回系统当前的限流、熔断、同步周期及快照 TTL 配置
// @Tags config
// @Produce json
// @Success 200 {object} response.Response
// @Router /api/v1/config [get]
func (h *ConfigHandler) GetConfig(c *gin.Context) {
	cfg := h.mgr.Get()
	response.OK(c, cfg)
}

// SaveConfig 保存并应用系统配置。
//
// @Summary 更新并应用系统配置
// @Description 提交新的配置，写入数据库并实时热更新系统所有组件参数
// @Tags config
// @Accept json
// @Produce json
// @Param body body service.DynamicConfig true "配置请求"
// @Success 200 {object} response.Response
// @Failure 400 {object} response.Response
// @Failure 500 {object} response.Response
// @Router /api/v1/config [post]
func (h *ConfigHandler) SaveConfig(c *gin.Context) {
	var req service.DynamicConfig
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, err.Error())
		return
	}

	// 限制同步周期不得少于 10s 以防 CPU 空转
	if req.SyncEnabled && req.SyncInterval < 10*time.Second {
		req.SyncInterval = 10 * time.Second
	}

	// 防御性校验：若限流、熔断或快照上限等核心参数被设为 <= 0 导致服务挂起，重置为安全默认值
	if req.RateLimitRPS <= 0 {
		req.RateLimitRPS = 100.0
	}
	if req.RateLimitBurst <= 0 {
		req.RateLimitBurst = 200
	}
	if req.CBFailureThreshold <= 0 {
		req.CBFailureThreshold = 5
	}
	if req.CBCooldownSeconds <= 0 {
		req.CBCooldownSeconds = 30
	}
	if req.SnapshotMaxActive <= 0 {
		req.SnapshotMaxActive = 5
	}

	if err := h.mgr.SaveAndApply(c.Request.Context(), req); err != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}

	response.OK(c, gin.H{"message": "settings updated and applied successfully"})
}
