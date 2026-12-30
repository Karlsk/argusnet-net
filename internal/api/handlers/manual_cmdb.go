package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"strconv"

	"github.com/gin-gonic/gin"
	"gitlab.com/pml/network-digital-twin/internal/api/response"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/service"
	"gitlab.com/pml/network-digital-twin/pkg/utils"
)

type manualCMDBHandler struct{ svc *service.CMDBImportService }

// NewManualCMDBHandler provides authenticated asset routes.
func NewManualCMDBHandler(s *service.CMDBImportService) *manualCMDBHandler {
	return &manualCMDBHandler{svc: s}
}
func (h *manualCMDBHandler) Register(v1 *gin.RouterGroup) {
	g := v1.Group("/cmdb/devices")
	g.GET("", h.list)
	g.GET("/import-template", h.template)
	g.POST("/import", h.batch)
	g.POST("", h.create)
	g.PUT("/:device_uid", h.update)
	g.DELETE("/:device_uid", h.remove)
}

func cmdbError(c *gin.Context, err error) {
	if externalFailure(c, err) {
		return
	}
	switch {
	case errors.Is(err, fs.ErrInvalid):
		response.Fail(c, 400, response.CodeManualCMDBBadRequest, "设备信息或导入格式无效，请检查必填字段、IP 地址和导入条数")
	case errors.Is(err, fs.ErrNotExist):
		response.Fail(c, 404, response.CodeManualCMDBNotFound, "手工设备不存在")
	case errors.Is(err, fs.ErrExist):
		response.Fail(c, 409, response.CodeManualCMDBConflict, "设备序列号已存在，请确认是否覆盖手工记录")
	default:
		slog.Error("cmdb operation failed", "route", c.FullPath(), "error", err)
		response.Fail(c, 500, response.CodeInternalError, "设备操作失败，请刷新后重试")
	}
}

// @Summary 分页查询设备资产
// @Tags CMDB
// @Param source_mode query string false "ALL, CONTROLLER, MANUAL"
// @Success 200 {object} response.PageResponse
// @Router /cmdb/devices [get]
func (h *manualCMDBHandler) list(c *gin.Context) {
	offset, e := strconv.Atoi(c.DefaultQuery("offset", "0"))
	limit, e2 := strconv.Atoi(c.DefaultQuery("limit", "0"))
	if e != nil || e2 != nil {
		cmdbError(c, fs.ErrInvalid)
		return
	}
	rows, total, err := h.svc.List(c.Request.Context(), repository.ManualCMDBFilter{SourceMode: c.Query("source_mode"), Offset: offset, Limit: limit})
	if err != nil {
		cmdbError(c, err)
		return
	}
	response.PageOK(c, rows, total)
}

type manualRequest struct {
	repository.ManualCMDBDevice
	Extension  *repository.DeviceExtAttr `json:"device_ext_attrs"`
	Credential *int64                    `json:"ssh_credential_id"`
}

func (h *manualCMDBHandler) save(c *gin.Context, uid string) {
	var in manualRequest
	dec := json.NewDecoder(c.Request.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil || !errors.Is(dec.Decode(new(any)), io.EOF) {
		cmdbError(c, fs.ErrInvalid)
		return
	}
	d := in.ManualCMDBDevice
	d.Ext = in.Extension
	if in.Credential != nil {
		if d.Ext == nil {
			d.Ext = &repository.DeviceExtAttr{}
		}
		d.Ext.SSHCredentialID = in.Credential
	}
	out, err := h.svc.Save(c.Request.Context(), d, uid, currentUsername(c), c.Query("overwrite") == "true")
	if err != nil {
		cmdbError(c, err)
		return
	}
	if uid == "" {
		response.Created(c, out)
		return
	}
	response.OK(c, out)
}

// @Summary 新增手工设备
// @Tags CMDB
// @Accept json
// @Param body body manualRequest true "设备及可选扩展"
// @Success 201 {object} response.Response
// @Router /cmdb/devices [post]
func (h *manualCMDBHandler) create(c *gin.Context) { h.save(c, "") }

// @Summary 更新手工设备及字段保护
// @Tags CMDB
// @Param device_uid path string true "设备标识"
// @Param body body manualRequest true "设备"
// @Success 200 {object} response.Response
// @Router /cmdb/devices/{device_uid} [put]
func (h *manualCMDBHandler) update(c *gin.Context) {
	uid := utils.NormalizeDeviceUID(c.Param("device_uid"))
	if uid == "" {
		cmdbError(c, fs.ErrInvalid)
		return
	}
	h.save(c, uid)
}

// @Summary 删除手工设备记录
// @Tags CMDB
// @Param device_uid path string true "设备标识"
// @Success 200 {object} response.Response
// @Router /cmdb/devices/{device_uid} [delete]
func (h *manualCMDBHandler) remove(c *gin.Context) {
	if err := h.svc.Delete(c.Request.Context(), utils.NormalizeDeviceUID(c.Param("device_uid"))); err != nil {
		cmdbError(c, err)
		return
	}
	response.OK(c, gin.H{"deleted": true})
}

// @Summary 下载设备导入模板
// @Tags CMDB
// @Produce text/csv
// @Success 200 {file} file
// @Router /cmdb/devices/import-template [get]
func (h *manualCMDBHandler) template(c *gin.Context) {
	c.Header("Content-Disposition", "attachment; filename=devices.csv")
	c.Data(200, "text/csv; charset=utf-8", []byte("\ufeffserial_number,hostname,management_ip,vendor,model,device_type,os_version\r\n"))
}

// @Summary 预览或提交设备批次
// @Tags CMDB
// @Accept multipart/form-data,json
// @Param dry_run query bool false "仅预览"
// @Param overwrite query bool false "覆盖手工记录"
// @Param file formData file false "CSV 文件"
// @Success 200 {object} response.Response
// @Router /cmdb/devices/import [post]
func (h *manualCMDBHandler) batch(c *gin.Context) {
	isJSON := c.ContentType() == "application/json"
	var input io.Reader = c.Request.Body
	if !isJSON {
		if c.ContentType() != "multipart/form-data" {
			cmdbError(c, fs.ErrInvalid)
			return
		}
		file, _, err := c.Request.FormFile("file")
		if err != nil {
			cmdbError(c, fs.ErrInvalid)
			return
		}
		defer file.Close()
		input = file
	}
	dry, overwrite := c.DefaultQuery("dry_run", "false"), c.DefaultQuery("overwrite", "false")
	if (dry != "false" && dry != "true") || (overwrite != "false" && overwrite != "true") {
		cmdbError(c, fs.ErrInvalid)
		return
	}
	var out any
	var err error
	if dry == "true" {
		out, err = h.svc.Preview(c.Request.Context(), input, isJSON, overwrite == "true")
	} else {
		out, err = h.svc.Import(c.Request.Context(), input, isJSON, overwrite == "true", currentUsername(c))
	}
	if err != nil {
		cmdbError(c, err)
		return
	}
	response.OK(c, out)
}
