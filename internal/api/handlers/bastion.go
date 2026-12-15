package handlers

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"gitlab.com/pml/network-digital-twin/internal/api/response"
	"gitlab.com/pml/network-digital-twin/internal/bastion"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

// bastionExecutor 薄接口，解耦 BastionHandler 与具体 Gateway 实现。
type bastionExecutor interface {
	ExecReadonlyCLI(ctx context.Context, req bastion.ExecRequest) (*bastion.ExecResponse, error)
}

// BastionHandler 提供受控只读 CLI 执行与 SSH 审计分页查询 REST API。
type BastionHandler struct {
	gw   bastionExecutor
	repo repository.BastionRepository
}

// NewBastionHandler 创建 BastionHandler 实例。
func NewBastionHandler(gw bastionExecutor, repo repository.BastionRepository) *BastionHandler {
	return &BastionHandler{gw: gw, repo: repo}
}

type execReadonlyCLIRequest struct {
	DeviceUID string `json:"device_uid"`
	Command   string `json:"command"`
	TraceID   string `json:"trace_id"`
	CallerID  string `json:"caller_id"`
}

// ExecReadonlyCLI 在目标华为设备上执行单条白名单受控只读 CLI 命令。
//
// @Summary 执行受控只读华为 CLI 命令
// @Description 通过 AI 专属 SSH 长连接池、单设备 1+8 有界串行队列、15s 缓存与白名单硬拦截安全执行只读命令，返回二元清晰降级输出
// @Tags bastion
// @Accept json
// @Produce json
// @Param body body execReadonlyCLIRequest true "只读命令执行请求"
// @Success 200 {object} response.Response{data=bastion.ExecResponse}
// @Failure 400 {object} response.Response
// @Failure 403 {object} response.Response
// @Failure 404 {object} response.Response
// @Failure 429 {object} response.Response
// @Failure 500 {object} response.Response
// @Router /api/v1/exec/readonly-cli [post]
func (h *BastionHandler) ExecReadonlyCLI(c *gin.Context) {
	if h.gw == nil {
		response.Fail(c, http.StatusServiceUnavailable, response.CodeInternalError, "bastion gateway is not enabled")
		return
	}

	var req execReadonlyCLIRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "invalid request body: "+err.Error())
		return
	}
	if strings.TrimSpace(req.DeviceUID) == "" || strings.TrimSpace(req.Command) == "" {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "device_uid and command are required")
		return
	}

	callerID := strings.TrimSpace(req.CallerID)
	if callerID == "" {
		callerID = currentUsername(c)
	}
	traceID := strings.TrimSpace(req.TraceID)
	if traceID == "" {
		traceID = c.GetHeader("X-Request-ID")
	}

	res, err := h.gw.ExecReadonlyCLI(c.Request.Context(), bastion.ExecRequest{
		DeviceUID: req.DeviceUID,
		Command:   req.Command,
		TraceID:   traceID,
		CallerID:  callerID,
		ActorType: "AI_AGENT",
	})
	if err != nil {
		switch {
		case errors.Is(err, bastion.ErrCommandBlocked):
			response.Fail(c, http.StatusBadRequest, response.CodeBastionCommandBlocked, err.Error())
		case errors.Is(err, bastion.ErrPrivilegeDenied):
			response.Fail(c, http.StatusForbidden, response.CodeBastionPrivilegeDenied, err.Error())
		case errors.Is(err, bastion.ErrCredentialNotFound):
			response.Fail(c, http.StatusNotFound, response.CodeBastionCredentialNotFound, err.Error())
		case errors.Is(err, bastion.ErrDeviceOrIPNotFound):
			response.Fail(c, http.StatusNotFound, response.CodeBastionDeviceOrIPNotFound, err.Error())
		case errors.Is(err, bastion.ErrDeviceBusy), errors.Is(err, bastion.ErrQueueTimeout):
			response.Fail(c, http.StatusTooManyRequests, response.CodeBastionDeviceBusy, err.Error())
		default:
			// 防全站误熔断铁律：单台外部路由器 SSH 故障绝不计入全局熔断器
			c.Set("skip_global_cb", true)
			response.Fail(c, http.StatusInternalServerError, response.CodeBastionSSHFailed, err.Error())
		}
		return
	}

	response.OK(c, res)
}

// ListAudits 分页查询受控 SSH 执行与 WebSSH 审计记录。
//
// @Summary 分页查询 SSH 执行审计日志
// @Description 按 trace_id、device_uid、actor_type、exec_status 过滤并分页查询 ssh_exec_audits
// @Tags bastion
// @Produce json
// @Param trace_id query string false "链路追踪 ID"
// @Param device_uid query string false "设备 UID（自动剥离 device: 前缀）"
// @Param actor_type query string false "执行主体类型 (AI_AGENT | HUMAN_WEBSSH)"
// @Param exec_status query string false "执行状态"
// @Param limit query int false "每页数量（默认 50，最大 500）"
// @Param offset query int false "偏移量（默认 0）"
// @Success 200 {object} response.PageResponse
// @Failure 500 {object} response.Response
// @Router /api/v1/bastion/audits [get]
func (h *BastionHandler) ListAudits(c *gin.Context) {
	if h.repo == nil {
		response.Fail(c, http.StatusServiceUnavailable, response.CodeInternalError, "bastion repository is not enabled")
		return
	}

	limit := 50
	if raw := c.Query("limit"); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			limit = v
		}
	}
	offset := 0
	if raw := c.Query("offset"); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v >= 0 {
			offset = v
		}
	}

	items, total, err := h.repo.ListAudits(c.Request.Context(), repository.BastionAuditFilter{
		TraceID:    strings.TrimSpace(c.Query("trace_id")),
		DeviceUID:  strings.TrimSpace(c.Query("device_uid")),
		ActorType:  strings.TrimSpace(c.Query("actor_type")),
		ExecStatus: strings.TrimSpace(c.Query("exec_status")),
		Limit:      limit,
		Offset:     offset,
	})
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}

	response.PageOK(c, items, total)
}
