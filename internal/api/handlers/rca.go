package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"

	"gitlab.com/pml/network-digital-twin/internal/service"
	"gitlab.com/pml/network-digital-twin/internal/sop"
)

// RCAHandler 处理根因分析与 SOP 流式调用。
type RCAHandler struct {
	rcaSvc *service.RCAService
}

// NewRCAHandler 创建 RCAHandler 实例。
func NewRCAHandler(rcaSvc *service.RCAService) *RCAHandler {
	return &RCAHandler{rcaSvc: rcaSvc}
}

// StreamAnalyzeIncident 流式执行事件根因排查与 SOP 节点逐步推送
// @Summary 流式执行 Incident 根因分析
// @Description 通过 SSE (Server-Sent Events) 逐步实时推送每个 SOP 节点的执行进度、诊断指标与最终报告
// @Tags RCA
// @Produce text/event-stream
// @Param incident_id query string true "待排查的 Incident ID"
// @Router /api/v1/rca/analyze/stream [get]
func (h *RCAHandler) StreamAnalyzeIncident(c *gin.Context) {
	incidentID := c.Query("incident_id")
	if incidentID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400001, "message": "missing incident_id parameter"})
		return
	}
	force := c.Query("force") == "true"

	w := c.Writer
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	flusher, ok := w.(http.Flusher)
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500001, "message": "streaming unsupported"})
		return
	}

	flusher.Flush()

	err := h.rcaSvc.AnalyzeIncidentStream(c.Request.Context(), incidentID, force, func(event sop.SOPStreamEvent) {
		dataBytes, err := json.Marshal(event)
		if err == nil {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", string(dataBytes))
			flusher.Flush()
		}
	})

	if err != nil && c.Request.Context().Err() == nil {
		errEvent := sop.SOPStreamEvent{
			Type:  sop.EventError,
			Error: err.Error(),
		}
		dataBytes, _ := json.Marshal(errEvent)
		_, _ = fmt.Fprintf(w, "data: %s\n\n", string(dataBytes))
		flusher.Flush()
	}
}

// ListReports 查询指定 Incident 的历史排障诊断版本列表
// @Summary 查询 Incident 历史排障版本列表
// @Tags RCA
// @Produce json
// @Param incident_id query string true "事件 ID"
// @Router /api/v1/rca/reports [get]
func (h *RCAHandler) ListReports(c *gin.Context) {
	incidentID := c.Query("incident_id")
	if incidentID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400001, "message": "missing incident_id parameter"})
		return
	}

	reports, err := h.rcaSvc.ListIncidentReports(c.Request.Context(), incidentID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500001, "message": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"message": "success",
		"data":    reports,
	})
}

// GetReportDetail 查询指定历史排障版本的完整详情与步骤节点
// @Summary 查询历史排障版本详情
// @Tags RCA
// @Produce json
// @Param id path int true "排障报告 ID"
// @Router /api/v1/rca/reports/{id} [get]
func (h *RCAHandler) GetReportDetail(c *gin.Context) {
	var uri struct {
		ID int64 `uri:"id" binding:"required"`
	}
	if err := c.ShouldBindUri(&uri); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400001, "message": "invalid report id"})
		return
	}

	result, nodes, err := h.rcaSvc.GetReportDetail(c.Request.Context(), uri.ID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"code": 404001, "message": "report not found"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"message": "success",
		"data": gin.H{
			"result": result,
			"nodes":  nodes,
		},
	})
}

// CancelIncidentAnalysis 中途取消正在运行中的排障分析
// @Summary 取消正在运行中的 Incident 排障任务
// @Tags RCA
// @Produce json
// @Param incident_id query string true "待取消的 Incident ID"
// @Router /api/v1/rca/analyze/cancel [post]
func (h *RCAHandler) CancelIncidentAnalysis(c *gin.Context) {
	incidentID := c.Query("incident_id")
	if incidentID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400001, "message": "missing incident_id parameter"})
		return
	}

	if err := h.rcaSvc.CancelIncidentAnalysis(c.Request.Context(), incidentID); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400001, "message": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"message": "排障任务已成功中止",
	})
}

// SubmitReportFeedback 提交针对指定 RCA 诊断报告的运维专家评分与评价
// @Summary 提交 RCA 报告运维评价与评分 (1~5星)
// @Tags RCA
// @Accept json
// @Produce json
// @Param id path int true "排障报告 ID"
// @Param body body object true "评分与反馈内容"
// @Router /api/v1/rca/reports/{id}/feedback [post]
func (h *RCAHandler) SubmitReportFeedback(c *gin.Context) {
	var uri struct {
		ID int64 `uri:"id" binding:"required"`
	}
	if err := c.ShouldBindUri(&uri); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400001, "message": "invalid report id"})
		return
	}

	var req struct {
		Rating   int    `json:"rating" binding:"required"`
		Feedback string `json:"feedback"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400001, "message": "invalid request body: rating is required"})
		return
	}

	if req.Rating < 1 || req.Rating > 5 {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400001, "message": "rating must be between 1 and 5"})
		return
	}

	if err := h.rcaSvc.SubmitReportFeedback(c.Request.Context(), uri.ID, req.Rating, req.Feedback); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500001, "message": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"message": "success",
		"data": gin.H{
			"report_id": uri.ID,
			"rating":    req.Rating,
			"feedback":  req.Feedback,
		},
	})
}

// GetRCAStats 获取全网 RCA 排障宏观成效指标与高频根因分类统计
// @Summary 获取全网 RCA 排障成效统计
// @Tags RCA
// @Produce json
// @Router /api/v1/rca/stats [get]
func (h *RCAHandler) GetRCAStats(c *gin.Context) {
	stats, err := h.rcaSvc.GetStats(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500001, "message": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"message": "success",
		"data":    stats,
	})
}

