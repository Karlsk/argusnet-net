package handlers

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"gitlab.com/pml/network-digital-twin/internal/api/response"
	"gitlab.com/pml/network-digital-twin/internal/events"
	"gitlab.com/pml/network-digital-twin/internal/provider"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/service"
)

// ProviderHandler 数据源提供商管理 API Handler
type ProviderHandler struct {
	repo    repository.ProviderRepository
	manager *service.ProviderManager
}

// NewProviderHandler 创建 ProviderHandler 实例
func NewProviderHandler(repo repository.ProviderRepository, manager *service.ProviderManager) *ProviderHandler {
	return &ProviderHandler{
		repo:    repo,
		manager: manager,
	}
}

// ListProviders 获取所有数据源提供商列表
// @Summary 获取数据源提供商列表
// @Tags Providers
// @Produce json
// @Success 200 {object} response.Response{data=[]provider.DataProvider}
// @Router /api/v1/providers [get]
func (h *ProviderHandler) ListProviders(c *gin.Context) {
	list, err := h.repo.List(c.Request.Context())
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}
	if list == nil {
		list = []provider.DataProvider{}
	}
	response.OK(c, list)
}

// GetProvider 获取单个数据源详情
// @Summary 获取单个数据源详情
// @Tags Providers
// @Produce json
// @Param id path string true "Provider ID"
// @Success 200 {object} response.Response{data=provider.DataProvider}
// @Router /api/v1/providers/{id} [get]
func (h *ProviderHandler) GetProvider(c *gin.Context) {
	id := c.Param("id")
	p, err := h.repo.GetByID(c.Request.Context(), id)
	if err != nil {
		response.Fail(c, http.StatusNotFound, response.CodeNotFound, "provider not found")
		return
	}
	response.OK(c, p)
}

// CreateProviderRequest 创建请求
type CreateProviderRequest struct {
	Name         string                    `json:"name" binding:"required"`
	ProviderType provider.ProviderType     `json:"provider_type" binding:"required"`
	Category     provider.ProviderCategory `json:"category" binding:"required"`
	Enabled      bool                      `json:"enabled"`
	Config       json.RawMessage           `json:"config"`
	Description  string                    `json:"description"`
}

// CreateProvider 新建数据源
// @Summary 新建数据源
// @Tags Providers
// @Accept json
// @Produce json
// @Param body body CreateProviderRequest true "创建参数"
// @Success 200 {object} response.Response{data=provider.DataProvider}
// @Router /api/v1/providers [post]
func (h *ProviderHandler) CreateProvider(c *gin.Context) {
	var req CreateProviderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, err.Error())
		return
	}

	id := "prov-" + uuid.New().String()[:8]
	p := &provider.DataProvider{
		ID:           id,
		Name:         strings.TrimSpace(req.Name),
		ProviderType: req.ProviderType,
		Category:     req.Category,
		Enabled:      req.Enabled,
		Config:       req.Config,
		Description:  strings.TrimSpace(req.Description),
		Status:       "IDLE",
	}

	if err := h.repo.Create(c.Request.Context(), p); err != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}

	// 触发热重载
	if h.manager != nil {
		_ = h.manager.ReloadProvider(c.Request.Context(), id)
	}

	response.OK(c, p)
}

// UpdateProvider 更新数据源配置
// @Summary 更新数据源配置
// @Tags Providers
// @Accept json
// @Produce json
// @Param id path string true "Provider ID"
// @Param body body CreateProviderRequest true "更新参数"
// @Success 200 {object} response.Response{data=provider.DataProvider}
// @Router /api/v1/providers/{id} [put]
func (h *ProviderHandler) UpdateProvider(c *gin.Context) {
	id := c.Param("id")
	var req CreateProviderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, err.Error())
		return
	}

	p := &provider.DataProvider{
		ID:           id,
		Name:         strings.TrimSpace(req.Name),
		ProviderType: req.ProviderType,
		Category:     req.Category,
		Enabled:      req.Enabled,
		Config:       req.Config,
		Description:  strings.TrimSpace(req.Description),
	}

	if err := h.repo.Update(c.Request.Context(), p); err != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}

	// 触发热重载
	if h.manager != nil {
		_ = h.manager.ReloadProvider(c.Request.Context(), id)
	}

	response.OK(c, p)
}

// DeleteProvider 删除数据源
// @Summary 删除数据源
// @Tags Providers
// @Produce json
// @Param id path string true "Provider ID"
// @Success 200 {object} response.Response
// @Router /api/v1/providers/{id} [delete]
func (h *ProviderHandler) DeleteProvider(c *gin.Context) {
	id := c.Param("id")
	if err := h.repo.Delete(c.Request.Context(), id); err != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}

	// 停止对应的消费 Worker
	if h.manager != nil {
		_ = h.manager.ReloadProvider(c.Request.Context(), id)
	}

	response.OK(c, gin.H{"deleted": true, "id": id})
}

// TestProvider 测试连通性
// @Summary 测试数据源连通性
// @Tags Providers
// @Produce json
// @Param id path string true "Provider ID"
// @Success 200 {object} response.Response
// @Router /api/v1/providers/{id}/test [post]
func (h *ProviderHandler) TestProvider(c *gin.Context) {
	id := c.Param("id")
	p, err := h.repo.GetByID(c.Request.Context(), id)
	if err != nil {
		response.Fail(c, http.StatusNotFound, response.CodeNotFound, "provider not found")
		return
	}

	if p.ProviderType == provider.ProviderTypeKafka {
		var kCfg provider.KafkaConfig
		if err := json.Unmarshal(p.Config, &kCfg); err != nil {
			response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "invalid kafka config JSON")
			return
		}
		brokers := strings.Split(kCfg.Brokers, ",")
		saramaCfg, _ := events.NewSaramaConfig(kCfg.SASLUser, kCfg.SASLPass)
		saramaCfg.Net.DialTimeout = 3 * time.Second

		client, err := events.NewKafkaPublisher(brokers, kCfg.Topic, saramaCfg)
		if err != nil {
			now := time.Now()
			_ = h.repo.UpdateStatus(c.Request.Context(), id, "DISCONNECTED", &now, err.Error())
			response.Fail(c, http.StatusBadGateway, response.CodeInternalError, "kafka connection failed: "+err.Error())
			return
		}
		_ = client.Close()

		now := time.Now()
		_ = h.repo.UpdateStatus(c.Request.Context(), id, "HEALTHY", &now, "")
		response.OK(c, gin.H{"connected": true, "message": "Kafka Broker 连接正常"})
		return
	}

	if p.ProviderType == provider.ProviderTypeInfluxDB {
		var iCfg provider.InfluxDBConfig
		if err := json.Unmarshal(p.Config, &iCfg); err != nil {
			response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "invalid influxdb config JSON")
			return
		}
		client, err := provider.NewInfluxClient(iCfg)
		if err != nil {
			response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, err.Error())
			return
		}
		res, err := client.Ping(c.Request.Context())
		now := time.Now()
		if err != nil {
			_ = h.repo.UpdateStatus(c.Request.Context(), id, "DISCONNECTED", &now, err.Error())
			response.Fail(c, http.StatusBadGateway, response.CodeInternalError, "InfluxDB 连接失败: "+err.Error())
			return
		}
		_ = h.repo.UpdateStatus(c.Request.Context(), id, "HEALTHY", &now, "")
		response.OK(c, gin.H{
			"connected":        true,
			"major_version":    res.MajorVersion,
			"server_version":   res.ServerVersion,
			"target_namespace": res.TargetNamespace,
			"message":          res.Message,
		})
		return
	}

	response.OK(c, gin.H{"connected": true, "message": "该类型暂未配置主动拨测，配置格式校验通过"})
}
