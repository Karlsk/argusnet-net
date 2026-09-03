package handlers

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/pmezard/go-difflib/difflib"

	"gitlab.com/pml/network-digital-twin/internal/api/response"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

// DeviceConfigHandler 设备配置版本库 API 处理器
type DeviceConfigHandler struct {
	repo repository.DeviceConfigRepository
}

// NewDeviceConfigHandler 创建 DeviceConfigHandler
func NewDeviceConfigHandler(repo repository.DeviceConfigRepository) *DeviceConfigHandler {
	return &DeviceConfigHandler{repo: repo}
}

// GetLatestConfig 获取指定设备的最新有效配置
// GET /api/v1/devices/config/latest?uri=xxx 或 GET /api/v1/devices/:uri/config/latest
func (h *DeviceConfigHandler) GetLatestConfig(c *gin.Context) {
	if h.repo == nil {
		response.Fail(c, http.StatusServiceUnavailable, response.CodeInternalError, "device config repository is not enabled")
		return
	}

	uri := c.Param("uri")
	if uri == "" {
		uri = c.Query("uri")
	}
	if uri == "" {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "missing device uri")
		return
	}

	rec, err := h.repo.GetLatestConfig(c.Request.Context(), uri)
	if err != nil {
		if errors.Is(err, repository.ErrDeviceConfigNotFound) {
			response.Fail(c, http.StatusNotFound, response.CodeNotFound, "device config not found")
			return
		}
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}

	response.OK(c, rec)
}

// GetConfigHistory 获取指定设备的历史版本列表
// GET /api/v1/devices/config/history?uri=xxx&limit=50
func (h *DeviceConfigHandler) GetConfigHistory(c *gin.Context) {
	if h.repo == nil {
		response.Fail(c, http.StatusServiceUnavailable, response.CodeInternalError, "device config repository is not enabled")
		return
	}

	uri := c.Param("uri")
	if uri == "" {
		uri = c.Query("uri")
	}
	if uri == "" {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "missing device uri")
		return
	}

	limit := 50
	if lStr := c.Query("limit"); lStr != "" {
		if l, err := strconv.Atoi(lStr); err == nil && l > 0 {
			limit = l
		}
	}

	list, err := h.repo.ListConfigHistory(c.Request.Context(), uri, limit)
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}

	response.OK(c, gin.H{
		"device_uri": uri,
		"history":    list,
		"total":      len(list),
	})
}

// GetConfigByHash 根据 Hash 获取配置原始内容
// GET /api/v1/devices/config/blob/:hash
func (h *DeviceConfigHandler) GetConfigByHash(c *gin.Context) {
	if h.repo == nil {
		response.Fail(c, http.StatusServiceUnavailable, response.CodeInternalError, "device config repository is not enabled")
		return
	}

	hash := c.Param("hash")
	if hash == "" {
		hash = c.Query("hash")
	}
	if hash == "" {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "missing config hash")
		return
	}

	blob, err := h.repo.GetConfigByHash(c.Request.Context(), hash)
	if err != nil {
		if errors.Is(err, repository.ErrDeviceConfigNotFound) {
			response.Fail(c, http.StatusNotFound, response.CodeNotFound, "config blob not found")
			return
		}
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}

	response.OK(c, blob)
}

// DiffConfigs 计算两份配置 (Hash A vs Hash B) 的文本差异
// GET /api/v1/devices/config/diff?a=:hashA&b=:hashB
func (h *DeviceConfigHandler) DiffConfigs(c *gin.Context) {
	if h.repo == nil {
		response.Fail(c, http.StatusServiceUnavailable, response.CodeInternalError, "device config repository is not enabled")
		return
	}

	hashA := c.Query("a")
	hashB := c.Query("b")
	if hashA == "" || hashB == "" {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "query params 'a' and 'b' (config hashes) are required")
		return
	}

	if hashA == hashB {
		response.OK(c, gin.H{
			"hash_a":     hashA,
			"hash_b":     hashB,
			"is_equal":   true,
			"diff_text":  "",
			"line_diffs": []string{},
		})
		return
	}

	blobA, errA := h.repo.GetConfigByHash(c.Request.Context(), hashA)
	if errA != nil {
		response.Fail(c, http.StatusNotFound, response.CodeNotFound, "config a not found: "+errA.Error())
		return
	}
	blobB, errB := h.repo.GetConfigByHash(c.Request.Context(), hashB)
	if errB != nil {
		response.Fail(c, http.StatusNotFound, response.CodeNotFound, "config b not found: "+errB.Error())
		return
	}

	diff := difflib.UnifiedDiff{
		A:        difflib.SplitLines(blobA.Content),
		B:        difflib.SplitLines(blobB.Content),
		FromFile: "Config A (" + hashA[:8] + ")",
		ToFile:   "Config B (" + hashB[:8] + ")",
		Context:  3,
	}
	diffText, _ := difflib.GetUnifiedDiffString(diff)

	response.OK(c, gin.H{
		"hash_a":    hashA,
		"hash_b":    hashB,
		"is_equal":  false,
		"diff_text": diffText,
	})
}
