package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"gitlab.com/pml/network-digital-twin/internal/api/response"
	"gitlab.com/pml/network-digital-twin/internal/events"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/service"
)

// syncService 同步服务接口（薄接口，解耦 Handler 与具体实现）。
type syncService interface {
	FullSync(ctx context.Context) (*service.SyncResult, error)
	HandleWebhook(ctx context.Context, event events.SyncEvent) error
	GetSyncLogs(ctx context.Context, limit int) ([]repository.SyncLogRecord, error)
}

// SyncHandler 同步相关请求处理器。
type SyncHandler struct {
	svc syncService
}

// NewSyncHandler 创建 SyncHandler。
func NewSyncHandler(svc syncService) *SyncHandler {
	return &SyncHandler{svc: svc}
}

// SyncRequest 触发同步请求体。
type SyncRequest struct {
	Action string `json:"action,omitempty"` // "full"，默认 full
}

// SyncResponse 同步结果响应。
type SyncResponse struct {
	NodesCreated     int    `json:"nodes_created"`
	RelationsCreated int    `json:"relations_created"`
	OrphanEdges      int    `json:"orphan_edges_skipped"`
	Duration         string `json:"duration"`
}

// FullSync 触发全量同步。
//
// @Summary 触发全量同步
// @Description 从所有 Connector 全量拉取数据并写入 Neo4j
// @Tags sync
// @Accept json
// @Produce json
// @Success 200 {object} SyncResponse
// @Failure 400 {object} response.Response
// @Failure 500 {object} response.Response
// @Router /api/v1/sync [post]
//
// POST /api/v1/sync
func (h *SyncHandler) FullSync(c *gin.Context) {
	var req SyncRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		// 允许空 body，默认 full
		req.Action = "full"
	}
	if req.Action == "" {
		req.Action = "full"
	}
	if req.Action != "full" {
		response.Fail(c, http.StatusBadRequest, response.CodeSyncUnsupportedAction,
			"unsupported action, only 'full' is supported")
		return
	}

	result, err := h.svc.FullSync(c.Request.Context())
	if err != nil {
		if externalFailure(c, err) {
			return
		}
		if errors.Is(err, service.ErrSyncBaselineChanged) {
			response.Fail(c, http.StatusConflict, response.CodeSyncConflict, "同步期间拓扑已被并发更新，请重试全量同步")
			return
		}
		if errors.Is(err, service.ErrSyncNoUpstreamData) {
			response.Fail(c, http.StatusConflict, response.CodeSyncConflict, "无可用上游采集数据，已保留当前拓扑以防数据丢失")
			return
		}
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}

	response.OK(c, SyncResponse{
		NodesCreated:     result.NodesCreated,
		RelationsCreated: result.RelationsCreated,
		OrphanEdges:      result.OrphanEdgesSkipped,
		Duration:         result.Duration.String(),
	})
}

// WebhookRequest Webhook 增量事件请求体。
type WebhookRequest struct {
	Relations  []events.Relation `json:"relations,omitempty"`
	Action     string            `json:"action"`      // "update", "delete", "delete_relation"
	EntityType string            `json:"entity_type"` // 实体类型
	Connector  string            `json:"connector"`   // 连接器名称
	Data       []map[string]any  `json:"data,omitempty"`
	URIs       []string          `json:"uris,omitempty"`
}

// Webhook 接收 Webhook 增量事件。
//
// @Summary 接收增量事件
// @Description 接收 Webhook 增量事件，写入事件队列
// @Tags sync
// @Accept json
// @Produce json
// @Success 202 {object} response.Response
// @Failure 400 {object} response.Response
// @Failure 503 {object} response.Response
// @Router /api/v1/sync/webhook [post]
//
// POST /api/v1/sync/webhook
const (
	maxWebhookBodyBytes  = 2 << 20 // 单次 Webhook 请求体上限 2MB
	maxWebhookBatchItems = 2000    // 单次 Webhook 批量条目上限
)

func (h *SyncHandler) Webhook(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxWebhookBodyBytes)

	var req WebhookRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			response.Fail(c, http.StatusRequestEntityTooLarge, response.CodeSyncPayloadTooLarge, "webhook payload exceeds maximum allowed size")
			return
		}
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "invalid request body")
		return
	}

	if len(req.Data) > maxWebhookBatchItems || len(req.URIs) > maxWebhookBatchItems || len(req.Relations) > maxWebhookBatchItems {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "webhook batch size exceeds maximum limit of 2000 items")
		return
	}

	switch req.Action {
	case "update":
		if strings.TrimSpace(req.EntityType) == "" {
			response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "entity_type is required for update")
			return
		}
	case "delete_relation":
		if !validWebhookRelations(req.Relations) {
			response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "delete_relation requires valid type, from and to")
			return
		}
	case "delete":
	// 节点删除只使用 URIs。
	default:
		response.Fail(c, http.StatusBadRequest, response.CodeSyncUnsupportedAction, "unsupported webhook action")
		return
	}

	event := events.SyncEvent{
		Relations:  req.Relations,
		Action:     req.Action,
		EntityType: req.EntityType,
		Connector:  req.Connector,
		Data:       req.Data,
		URIs:       req.URIs,
	}

	if err := h.svc.HandleWebhook(c.Request.Context(), event); err != nil {
		response.Fail(c, http.StatusServiceUnavailable, response.CodeSyncQueueFull, err.Error())
		return
	}

	response.Accepted(c, gin.H{"message": "event queued"})
}

// 关系类型与图驱动的标识符规则一致，整批检查通过后才能入队。
func validWebhookRelations(relations []events.Relation) bool {
	if len(relations) == 0 {
		return false
	}
	identifier := regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	for _, rel := range relations {
		if !identifier.MatchString(rel.Type) || strings.TrimSpace(rel.From) == "" || strings.TrimSpace(rel.To) == "" {
			return false
		}
	}
	return true
}

// GetSyncLogs 获取最近的同步历史日志记录。
//
// @Summary 获取同步日志列表
// @Description 获取系统近期全量和增量同步的历史执行记录
// @Tags sync
// @Produce json
// @Param limit query int false "获取记录最大上限，默认 50 条"
// @Success 200 {object} response.Response
// @Router /api/v1/sync/logs [get]
func (h *SyncHandler) GetSyncLogs(c *gin.Context) {
	limitStr := c.DefaultQuery("limit", "50")
	limit, _ := strconv.Atoi(limitStr)
	if limit <= 0 {
		limit = 50
	}

	logs, err := h.svc.GetSyncLogs(c.Request.Context(), limit)
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}
	if logs == nil {
		logs = []repository.SyncLogRecord{}
	}
	for i := range logs {
		if len(logs[i].Warnings) == 0 {
			logs[i].Warnings = json.RawMessage("[]")
		}
	}

	response.OK(c, gin.H{"logs": logs, "count": len(logs)})
}

func externalFailure(c *gin.Context, err error) bool {
	var upstream interface{ ExternalFailure() bool }
	if !errors.As(err, &upstream) || !upstream.ExternalFailure() {
		return false
	}
	c.Set("skip_global_cb", true)
	response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, "控制器采集失败，已保留当前拓扑")
	return true
}
