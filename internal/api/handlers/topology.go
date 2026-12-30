package handlers

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"gitlab.com/pml/network-digital-twin/internal/api/response"
	"gitlab.com/pml/network-digital-twin/internal/connector"
	"gitlab.com/pml/network-digital-twin/internal/engine"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/service"
)

// analysisService 分析服务接口（薄接口，解耦 Handler 与具体实现）。
type analysisService interface {
	QueryTopology(ctx context.Context, label string, limit int) (*service.TopologyResult, error)
	QueryTopologyWithSnapshot(ctx context.Context, snapshotName string, label string, limit int) (*service.TopologyResult, error)
	GetTopologyTimeline(ctx context.Context, startTime, endTime string, limit int) (*service.TopologyTimelineResult, error)
	EvaluateBlastRadius(ctx context.Context, snapshotName, nodeURI string, depth int) (*engine.ImpactResult, error)
}

// TopologyHandler 拓扑相关请求处理器。
type TopologyHandler struct {
	analysisSvc analysisService
	deviceSvc   deviceQueryService
	layoutRepo  repository.TopologyLayoutRepository
}

// NewTopologyHandler 创建 TopologyHandler。
func NewTopologyHandler(a analysisService, d deviceQueryService, l ...repository.TopologyLayoutRepository) *TopologyHandler {
	var repo repository.TopologyLayoutRepository
	if len(l) > 0 && l[0] != nil {
		repo = l[0]
	} else {
		repo = repository.NewMemTopologyLayoutRepository()
	}
	return &TopologyHandler{analysisSvc: a, deviceSvc: d, layoutRepo: repo}
}

// pagedAnalysisService 支持带 offset 分页的分析服务接口。
type pagedAnalysisService interface {
	QueryTopologyPaged(ctx context.Context, snapshotName string, label string, limit int, offset int) (*service.TopologyResult, error)
}

// parseTopologyLimit 解析 limit 查询参数：缺省、非数字、溢出或非正数都回到默认值。
// 溢出时 strconv.Atoi 连同错误一起返回最大整数，忽略错误会让这种请求变成“取全量”，所以错误必须显式处理。
// 超过上限的正数原样交给服务层，由服务层统一截断。
func parseTopologyLimit(raw string) int {
	limit, err := strconv.Atoi(raw)
	if err != nil || limit <= 0 {
		return service.DefaultTopologyLimit
	}
	return limit
}

// QueryTopology 查询图数据库拓扑。
//
// @Summary 查询图拓扑
// @Description 从 Neo4j 查询图数据库拓扑数据，支持通过 snapshot 参数查询指定历史快照，支持 limit/offset 节点级精准分页
// @Tags topology
// @Produce json
// @Param label query string false "entity label"
// @Param limit query int false "max items"
// @Param offset query int false "offset items"
// @Param snapshot query string false "snapshot name (optional)"
// @Success 200 {object} response.Response
// @Failure 500 {object} response.Response
// @Router /api/v1/topology [get]
//
// GET /api/v1/topology?label=Device&limit=100&offset=0&snapshot=fullsync-xxx
func (h *TopologyHandler) QueryTopology(c *gin.Context) {
	label := c.DefaultQuery("label", "Device")
	snapshotName := c.Query("snapshot")
	limit := parseTopologyLimit(c.Query("limit"))
	offsetStr := c.DefaultQuery("offset", "0")
	offset, _ := strconv.Atoi(offsetStr)
	if offset < 0 {
		offset = 0
	}

	var result *service.TopologyResult
	var err error
	if paged, ok := h.analysisSvc.(pagedAnalysisService); ok {
		result, err = paged.QueryTopologyPaged(c.Request.Context(), snapshotName, label, limit, offset)
	} else if snapshotName != "" {
		result, err = h.analysisSvc.QueryTopologyWithSnapshot(c.Request.Context(), snapshotName, label, limit)
	} else {
		result, err = h.analysisSvc.QueryTopology(c.Request.Context(), label, limit)
	}
	if err != nil {
		if errors.Is(err, service.ErrInvalidEntityLabel) {
			response.Fail(c, http.StatusBadRequest, response.CodeTopologyBadRequest, err.Error())
			return
		}
		response.Fail(c, http.StatusInternalServerError, response.CodeTopologyQueryFailed, err.Error())
		return
	}

	data := gin.H{
		"nodes": result.Nodes,
		"count": result.Count,
	}
	if snapshotName != "" {
		data["snapshot"] = snapshotName
	}
	if offset > 0 {
		data["offset"] = offset
	}
	response.OK(c, data)
}

// QueryTopologyTimeline 查询拓扑时序回放时间轴数据。
//
// @Summary 查询拓扑时间轴
// @Description 返回有序快照列表与相关告警/故障事件打点
// @Tags topology
// @Produce json
// @Param start_time query string false "start time in RFC3339"
// @Param end_time query string false "end time in RFC3339"
// @Param limit query int false "max timeline snapshots"
// @Success 200 {object} response.Response
// @Failure 500 {object} response.Response
// @Router /api/v1/topology/timeline [get]
//
// GET /api/v1/topology/timeline?limit=50
func (h *TopologyHandler) QueryTopologyTimeline(c *gin.Context) {
	startTime := c.Query("start_time")
	endTime := c.Query("end_time")
	limitStr := c.DefaultQuery("limit", "50")
	limit, _ := strconv.Atoi(limitStr)
	if limit <= 0 {
		limit = 50
	}

	result, err := h.analysisSvc.GetTopologyTimeline(c.Request.Context(), startTime, endTime, limit)
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeTopologyQueryFailed, err.Error())
		return
	}

	response.OK(c, result)
}

// EvaluateBlastRadius 评估指定节点的故障影响面与爆炸半径。
//
// @Summary 评估故障爆炸半径
// @Description 基于多层网络依赖关系（物理层、控制面、传输/切片业务层）自动化推导故障影响面、单点故障（SPOF）风险及爆炸半径等级
// @Tags topology
// @Produce json
// @Param uri query string true "source node URI (e.g. device:core-01, link:xxx)"
// @Param depth query int false "BFS search depth (default 3, max 5)"
// @Param snapshot query string false "snapshot name (optional, defaults to default)"
// @Success 200 {object} response.Response
// @Failure 400 {object} response.Response
// @Failure 404 {object} response.Response
// @Failure 500 {object} response.Response
// @Router /api/v1/topology/blast-radius [get]
//
// GET /api/v1/topology/blast-radius?uri=device:core-01&depth=3&snapshot=xxx
func (h *TopologyHandler) EvaluateBlastRadius(c *gin.Context) {
	uri := c.Query("uri")
	if uri == "" {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "uri query param is required")
		return
	}
	snapshotName := c.Query("snapshot")
	depthStr := c.DefaultQuery("depth", "3")
	depth, _ := strconv.Atoi(depthStr)
	if depth <= 0 {
		depth = 3
	}
	if depth > 5 {
		depth = 5
	}

	result, err := h.analysisSvc.EvaluateBlastRadius(c.Request.Context(), snapshotName, uri, depth)
	if err != nil {
		if errors.Is(err, engine.ErrNodeNotFound) {
			response.Fail(c, http.StatusNotFound, response.CodeNotFound, err.Error())
			return
		}
		response.Fail(c, http.StatusInternalServerError, response.CodeTopologyQueryFailed, err.Error())
		return
	}

	response.OK(c, result)
}

// QueryTopologyLive 查询实时拓扑（直连控制器，不经过 Neo4j）。
//
// @Summary 查询实时拓扑
// @Description 直连控制器获取实时拓扑数据
// @Tags topology
// @Produce json
// @Param connector query string true "connector name"
// @Success 200 {object} response.Response
// @Failure 400 {object} response.Response
// @Failure 500 {object} response.Response
// @Router /api/v1/topology/live [get]
//
// GET /api/v1/topology/live?connector=controller-1
func (h *TopologyHandler) QueryTopologyLive(c *gin.Context) {
	connectorName := c.Query("connector")
	if connectorName == "" {
		response.Fail(c, http.StatusBadRequest, response.CodeTopologyBadRequest,
			"connector query param is required")
		return
	}

	result, err := h.deviceSvc.QueryDeviceInfo(c.Request.Context(), service.DeviceInfoRequest{
		ConnectorName: connectorName,
		QueryType:     "topology",
	})
	if err != nil {
		switch {
		case errors.Is(err, connector.ErrConnectorNotFound):
			response.Fail(c, http.StatusNotFound, response.CodeDeviceNotFound, err.Error())
		case strings.Contains(err.Error(), "does not support"):
			response.Fail(c, http.StatusNotImplemented, response.CodeDeviceUnsupported, err.Error())
		default:
			c.Set("skip_global_cb", true)
			response.Fail(c, http.StatusInternalServerError, response.CodeTopologyQueryFailed, err.Error())
		}
		return
	}

	response.OK(c, result)
}

// GetTopologyLayout 查询持久化的全局/视图拓扑坐标。
//
// @Summary 查询拓扑坐标
// @Description 返回持久化的全局设备节点空间坐标字典
// @Tags topology
// @Produce json
// @Param view query string false "view name (default: 'default')"
// @Success 200 {object} response.Response
// @Failure 500 {object} response.Response
// @Router /api/v1/topology/layout [get]
//
// GET /api/v1/topology/layout?view=default
func (h *TopologyHandler) GetTopologyLayout(c *gin.Context) {
	viewName := c.DefaultQuery("view", "default")
	positions, err := h.layoutRepo.GetLayout(c.Request.Context(), viewName)
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeTopologyQueryFailed, err.Error())
		return
	}

	response.OK(c, gin.H{
		"view":      viewName,
		"positions": positions,
	})
}

// SaveLayoutRequest 拓扑坐标保存请求体。
type SaveLayoutRequest struct {
	ViewName  string                         `json:"view"`
	Positions map[string]repository.Position `json:"positions" binding:"required"`
}

// SaveTopologyLayout 保存全局/视图拓扑坐标。
//
// @Summary 保存拓扑坐标
// @Description 批量保存设备节点在视图中的空间坐标
// @Tags topology
// @Accept json
// @Produce json
// @Param body body SaveLayoutRequest true "layout positions payload"
// @Success 200 {object} response.Response
// @Failure 400 {object} response.Response
// @Failure 500 {object} response.Response
// @Router /api/v1/topology/layout [post]
//
// POST /api/v1/topology/layout
func (h *TopologyHandler) SaveTopologyLayout(c *gin.Context) {
	var req SaveLayoutRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, err.Error())
		return
	}

	if req.ViewName == "" {
		req.ViewName = "default"
	}

	if err := h.layoutRepo.SaveLayout(c.Request.Context(), req.ViewName, req.Positions); err != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}

	response.OK(c, gin.H{
		"view":  req.ViewName,
		"saved": len(req.Positions),
	})
}
