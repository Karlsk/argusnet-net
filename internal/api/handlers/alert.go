package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"gitlab.com/pml/network-digital-twin/internal/alert"
	"gitlab.com/pml/network-digital-twin/internal/api/response"
	"gitlab.com/pml/network-digital-twin/internal/service"
)

// AlertHandler 处理告警接入与聚合事件 API 请求。
type AlertHandler struct {
	alertSvc *service.AlertService
}

// NewAlertHandler 创建 AlertHandler 实例。
func NewAlertHandler(alertSvc *service.AlertService) *AlertHandler {
	return &AlertHandler{alertSvc: alertSvc}
}

// IngestAlerts 接收外部监控系统告警 (支持单条或数组)
// @Summary 接收监控告警并执行去重与事件化收敛
// @Description 接收 Prometheus / Controller / Zabbix 等外部告警 Webhook，执行指纹去重并聚合为 Incident
// @Tags Alerts
// @Accept json
// @Produce json
// @Success 200 {object} response.Response{data=[]alert.Incident}
// @Router /api/v1/alerts/ingest [post]
func (h *AlertHandler) IngestAlerts(c *gin.Context) {
	bodyBytes, err := c.GetRawData()
	if err != nil || len(bodyBytes) == 0 {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "missing request body")
		return
	}

	var rawList []alert.RawAlert
	// 尝试解析为数组
	if err := json.Unmarshal(bodyBytes, &rawList); err != nil {
		// 尝试解析为单条对象
		var single alert.RawAlert
		if errSingle := json.Unmarshal(bodyBytes, &single); errSingle != nil {
			response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "invalid alert JSON format")
			return
		}
		rawList = []alert.RawAlert{single}
	}

	if len(rawList) == 0 {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "alert list cannot be empty")
		return
	}
	for i, a := range rawList {
		if strings.TrimSpace(a.Source) == "" || strings.TrimSpace(a.Name) == "" {
			response.Fail(c, http.StatusBadRequest, response.CodeBadRequest,
				fmt.Sprintf("alert[%d] missing required fields: source and name are required", i))
			return
		}
	}

	incidents, err := h.alertSvc.IngestAlerts(c.Request.Context(), rawList)
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}

	response.OK(c, incidents)
}

// ListAlerts 查询所有已归一化告警流 (Alerts Feed)
// @Summary 查询全量归一化告警流 (Feed)
// @Description 实时查询来自所有 Provider 的归一化告警列表，支持分页、级别、Provider、关键词、震荡状态多维过滤
// @Tags Alerts
// @Produce json
// @Param page query int false "当前页码 (默认 1)"
// @Param page_size query int false "每页条数 (默认 50)"
// @Param limit query int false "每页条数兼容参数"
// @Param severity query string false "级别过滤 (critical/major/minor/warning/info)"
// @Param provider_name query string false "来源 Provider 名称过滤"
// @Param provider_id query string false "来源 Provider ID 过滤"
// @Param keyword query string false "搜索关键词 (告警名称/URI/指纹/描述)"
// @Param flapping query bool false "是否仅查看震荡告警 (true/false)"
// @Param start_time query string false "起始时间 RFC3339 格式"
// @Param end_time query string false "结束时间 RFC3339 格式"
// @Success 200 {object} response.Response{data=alert.AlertPageResult}
// @Router /api/v1/alerts/feed [get]
func (h *AlertHandler) ListAlerts(c *gin.Context) {
	var query alert.AlertQueryParams
	query.Page = 1
	if p := c.Query("page"); p != "" {
		if val, err := strconv.Atoi(p); err == nil && val > 0 {
			query.Page = val
		}
	}

	query.PageSize = 50
	if ps := c.Query("page_size"); ps != "" {
		if val, err := strconv.Atoi(ps); err == nil && val > 0 {
			query.PageSize = val
		}
	} else if l := c.Query("limit"); l != "" {
		if val, err := strconv.Atoi(l); err == nil && val > 0 {
			query.PageSize = val
		}
	}

	query.Severity = alert.Severity(c.Query("severity"))
	providerID := c.Query("provider_id")
	providerName := c.Query("provider_name")
	if providerName != "" && providerID == "" {
		providerID = providerName
	}
	query.ProviderID = providerID
	query.Keyword = c.Query("keyword")

	if f := c.Query("flapping"); f == "true" || f == "1" {
		query.FlappingOnly = true
	} else if f := c.Query("flapping_only"); f == "true" || f == "1" {
		query.FlappingOnly = true
	}

	if d := c.Query("dismissed"); d != "" {
		query.Dismissed = d
	}
	if d := c.Query("dismissed_only"); d == "true" || d == "1" {
		query.DismissedOnly = true
	}
	if id := c.Query("include_dismissed"); id == "true" || id == "1" {
		query.IncludeDismissed = true
	}
	if st := c.Query("start_time"); st != "" {
		if t, err := time.Parse(time.RFC3339, st); err == nil {
			query.StartTime = &t
		}
	}
	if et := c.Query("end_time"); et != "" {
		if t, err := time.Parse(time.RFC3339, et); err == nil {
			query.EndTime = &t
		}
	}

	result, err := h.alertSvc.ListAlertsPaged(c.Request.Context(), query)
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}

	response.OK(c, result)
}

// ListIncidents 查询聚合事件列表
// @Summary 查询聚合事件 (Incidents) 列表
// @Description 查询系统收敛产生的事件列表，支持分页、状态、严重级别、关键字及时间范围过滤
// @Tags Alerts
// @Produce json
// @Param page query int false "当前页码 (默认 1)"
// @Param page_size query int false "每页条数 (默认 50)"
// @Param limit query int false "每页条数兼容参数"
// @Param status query string false "状态过滤 (open/analyzing/resolved)"
// @Param severity query string false "严重级别过滤 (critical/major/minor/warning/info)"
// @Param primary_uri query string false "首要故障源 URI"
// @Param keyword query string false "关键字搜索"
// @Param start_time query string false "起始时间 RFC3339 格式"
// @Param end_time query string false "结束时间 RFC3339 格式"
// @Success 200 {object} response.Response{data=alert.IncidentPageResult}
// @Router /api/v1/incidents [get]
func (h *AlertHandler) ListIncidents(c *gin.Context) {
	var query alert.IncidentQueryParams
	query.Page = 1
	if p := c.Query("page"); p != "" {
		if val, err := strconv.Atoi(p); err == nil && val > 0 {
			query.Page = val
		}
	}

	query.PageSize = 50
	if ps := c.Query("page_size"); ps != "" {
		if val, err := strconv.Atoi(ps); err == nil && val > 0 {
			query.PageSize = val
		}
	} else if l := c.Query("limit"); l != "" {
		if val, err := strconv.Atoi(l); err == nil && val > 0 {
			query.PageSize = val
		}
	}

	query.Status = alert.IncidentStatus(c.Query("status"))
	query.Severity = alert.Severity(c.Query("severity"))
	query.PrimaryURI = c.Query("primary_uri")
	query.Keyword = c.Query("keyword")

	if st := c.Query("start_time"); st != "" {
		if t, err := time.Parse(time.RFC3339, st); err == nil {
			query.StartTime = &t
		}
	}
	if et := c.Query("end_time"); et != "" {
		if t, err := time.Parse(time.RFC3339, et); err == nil {
			query.EndTime = &t
		}
	}

	if rcaStr := c.Query("has_rca"); rcaStr != "" {
		if b, err := strconv.ParseBool(rcaStr); err == nil {
			query.HasRCA = &b
		}
	}

	result, err := h.alertSvc.ListIncidentsPaged(c.Request.Context(), query)
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}

	response.OK(c, result)
}

// GetIncidentStats 获取事件宏观统计与收敛降噪指标
// @Summary 获取事件宏观统计与降噪比
// @Description 统计当前未关闭活跃事件总数、严重级别分布、关联原始告警总量与降噪比
// @Tags Alerts
// @Produce json
// @Success 200 {object} response.Response{data=alert.IncidentStats}
// @Router /api/v1/incidents/stats [get]
func (h *AlertHandler) GetIncidentStats(c *gin.Context) {
	stats, err := h.alertSvc.GetIncidentStats(c.Request.Context())
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}
	response.OK(c, stats)
}

// GetIncident 获取单个事件详情
// @Summary 获取单个 Incident 详情
// @Description 获取包含全部关联告警和受影响实体的 Incident 详情
// @Tags Alerts
// @Produce json
// @Param id path string true "Incident ID"
// @Success 200 {object} response.Response{data=alert.Incident}
// @Router /api/v1/incidents/{id} [get]
func (h *AlertHandler) GetIncident(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "missing incident id")
		return
	}

	inc, err := h.alertSvc.GetIncident(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, alert.ErrIncidentNotFound) {
			response.Fail(c, http.StatusNotFound, response.CodeNotFound, "incident not found")
			return
		}
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}

	response.OK(c, inc)
}

// ResolveIncident 标记事件已解决
// @Summary 标记 Incident 为已解决
// @Description 解决并关闭指定的 Incident 聚合事件
// @Tags Alerts
// @Produce json
// @Param id path string true "Incident ID"
// @Success 200 {object} response.Response
// @Router /api/v1/incidents/{id}/resolve [post]
func (h *AlertHandler) ResolveIncident(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "missing incident id")
		return
	}

	err := h.alertSvc.ResolveIncident(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, alert.ErrIncidentNotFound) {
			response.Fail(c, http.StatusNotFound, response.CodeNotFound, "incident not found")
			return
		}
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}

	response.OK(c, gin.H{"status": "resolved", "id": id})
}

// DeleteIncident 物理删除事件
// @Summary 删除 Incident 聚合事件
// @Description 物理删除指定的 Incident 及其关联的告警绑定和 RCA 报告
// @Tags Alerts
// @Produce json
// @Param id path string true "Incident ID"
// @Success 200 {object} response.Response
// @Router /api/v1/incidents/{id} [delete]
func (h *AlertHandler) DeleteIncident(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "missing incident id")
		return
	}

	err := h.alertSvc.DeleteIncident(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, alert.ErrIncidentNotFound) {
			response.Fail(c, http.StatusNotFound, response.CodeNotFound, "incident not found")
			return
		}
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}

	response.OK(c, gin.H{"status": "deleted", "id": id})
}

// GetConfig 获取当前告警治理与去重配置
// @Summary 获取告警治理与去重规则配置
// @Description 获取指纹关键字段、忽略标签、去重窗口和聚合窗口配置
// @Tags Alerts
// @Produce json
// @Success 200 {object} response.Response{data=alert.AggregatorConfig}
// @Router /api/v1/alerts/config [get]
func (h *AlertHandler) GetConfig(c *gin.Context) {
	cfg := h.alertSvc.GetConfig(c.Request.Context())
	response.OK(c, cfg)
}

// UpdateConfig 动态更新告警治理与去重配置
// @Summary 动态更新告警治理与去重规则配置
// @Description 热重载更新指纹计算字段、去重时间窗口等参数
// @Tags Alerts
// @Accept json
// @Produce json
// @Param body body alert.AggregatorConfig true "告警治理配置"
// @Success 200 {object} response.Response{data=alert.AggregatorConfig}
// @Router /api/v1/alerts/config [put]
func (h *AlertHandler) UpdateConfig(c *gin.Context) {
	var cfg alert.AggregatorConfig
	if err := c.ShouldBindJSON(&cfg); err != nil {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "invalid config payload: "+err.Error())
		return
	}

	if err := h.alertSvc.UpdateConfig(c.Request.Context(), cfg); err != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}

	response.OK(c, h.alertSvc.GetConfig(c.Request.Context()))
}

// DismissAlert 软屏蔽指定告警（从 Feed 默认视图隐藏）
// @Summary 软屏蔽指定告警
// @Description 将指定 ID 或指纹的告警标记为 Dismissed，使其不再出现在默认 Feed 视图中。操作可逆，通过 RestoreAlert 恢复
// @Tags Alerts
// @Produce json
// @Param id path string true "告警实例唯一 ID 或指纹 (SHA256)"
// @Param by query string false "操作人标识"
// @Success 200 {object} response.Response
// @Router /api/v1/alerts/{id}/dismiss [post]
func (h *AlertHandler) DismissAlert(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		id = c.Param("fingerprint")
	}
	if id == "" {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "missing alert id")
		return
	}
	by := c.Query("by")

	if err := h.alertSvc.DismissAlert(c.Request.Context(), id, by); err != nil {
		if errors.Is(err, alert.ErrAlertNotFound) {
			response.Fail(c, http.StatusNotFound, response.CodeNotFound, "alert not found")
			return
		}
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}

	response.OK(c, gin.H{"status": "dismissed", "id": id, "fingerprint": id})
}

// RestoreAlert 取消告警的 Dismiss 状态，使其重新出现在 Feed 中
// @Summary 恢复已屏蔽告警
// @Description 取消指定 ID 或指纹告警的 Dismissed 标记，使其重新出现在默认 Feed 视图中
// @Tags Alerts
// @Produce json
// @Param id path string true "告警实例唯一 ID 或指纹 (SHA256)"
// @Success 200 {object} response.Response
// @Router /api/v1/alerts/{id}/restore [post]
func (h *AlertHandler) RestoreAlert(c *gin.Context) {
	id := c.Param("id")
	if id == "" {
		id = c.Param("fingerprint")
	}
	if id == "" {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "missing alert id")
		return
	}

	if err := h.alertSvc.RestoreAlert(c.Request.Context(), id); err != nil {
		if errors.Is(err, alert.ErrAlertNotFound) {
			response.Fail(c, http.StatusNotFound, response.CodeNotFound, "alert not found")
			return
		}
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}

	response.OK(c, gin.H{"status": "restored", "id": id, "fingerprint": id})
}

// BatchAlertActionReq 批量告警操作请求参数
type BatchAlertActionReq struct {
	Identifiers []string `json:"identifiers" binding:"required"`
	By          string   `json:"by,omitempty"`
}

// BatchDismissAlerts 批量软屏蔽告警
// @Summary 批量软屏蔽告警
// @Description 批量将指定告警实例或指纹标记为 Dismissed
// @Tags Alerts
// @Accept json
// @Produce json
// @Param body body BatchAlertActionReq true "待批量忽略的告警标识列表"
// @Success 200 {object} response.Response
// @Router /api/v1/alerts/batch-dismiss [post]
func (h *AlertHandler) BatchDismissAlerts(c *gin.Context) {
	var req BatchAlertActionReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "invalid payload: "+err.Error())
		return
	}
	if len(req.Identifiers) == 0 {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "identifiers cannot be empty")
		return
	}

	count, err := h.alertSvc.BatchDismissAlerts(c.Request.Context(), req.Identifiers, req.By)
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}

	response.OK(c, gin.H{"status": "batch_dismissed", "count": count, "requested": len(req.Identifiers)})
}

// BatchRestoreAlerts 批量恢复已屏蔽告警
// @Summary 批量恢复已屏蔽告警
// @Description 批量取消指定告警实例或指纹的 Dismissed 标记
// @Tags Alerts
// @Accept json
// @Produce json
// @Param body body BatchAlertActionReq true "待批量恢复的告警标识列表"
// @Success 200 {object} response.Response
// @Router /api/v1/alerts/batch-restore [post]
func (h *AlertHandler) BatchRestoreAlerts(c *gin.Context) {
	var req BatchAlertActionReq
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "invalid payload: "+err.Error())
		return
	}
	if len(req.Identifiers) == 0 {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "identifiers cannot be empty")
		return
	}

	count, err := h.alertSvc.BatchRestoreAlerts(c.Request.Context(), req.Identifiers)
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}

	response.OK(c, gin.H{"status": "batch_restored", "count": count, "requested": len(req.Identifiers)})
}
