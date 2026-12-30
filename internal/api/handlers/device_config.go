package handlers

import (
	"errors"
	"fmt"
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
	if list == nil {
		list = []repository.DeviceConfigHistory{}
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

// DiffConfigs 计算两份配置的文本差异
// 支持方式 1: 直接传 Hash 对比 -> GET /api/v1/devices/config/diff?a=:hashA&b=:hashB
// 支持方式 2: 按快照与设备 URI 对比 -> GET /api/v1/devices/config/diff?device_uri=:uri&snapshot_a=:snapA&snapshot_b=:snapB
func (h *DeviceConfigHandler) DiffConfigs(c *gin.Context) {
	if h.repo == nil {
		response.Fail(c, http.StatusServiceUnavailable, response.CodeInternalError, "device config repository is not enabled")
		return
	}

	hashA := c.Query("a")
	hashB := c.Query("b")
	devURI := c.Query("device_uri")
	snapA := c.Query("snapshot_a")
	snapB := c.Query("snapshot_b")

	// 若未直接传 hash，尝试通过 device_uri + snapshot_a + snapshot_b 检索
	if hashA == "" || hashB == "" {
		if devURI != "" && snapA != "" && snapB != "" {
			listA, errA := h.repo.ListSnapshotConfigs(c.Request.Context(), snapA)
			listB, errB := h.repo.ListSnapshotConfigs(c.Request.Context(), snapB)
			if errA == nil && errB == nil {
				for _, ha := range listA {
					if ha.DeviceURI == devURI {
						hashA = ha.ConfigHash
						break
					}
				}
				for _, hb := range listB {
					if hb.DeviceURI == devURI {
						hashB = hb.ConfigHash
						break
					}
				}
			}
		}
	}

	// 1. 参数未传齐判断（既未传 a/b，也未完整提供 device_uri + snapshot_a + snapshot_b）
	if hashA == "" && hashB == "" && (devURI == "" || snapA == "" || snapB == "") {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "请求参数不完整，请提供配置 Hash 或指定设备与快照名称")
		return
	}

	// 2. 两端快照均无配置记录
	if hashA == "" && hashB == "" {
		response.Fail(c, http.StatusNotFound, response.CodeNotFound, fmt.Sprintf("在快照 %s 与 %s 中均未检索到设备 [%s] 的配置备份", snapA, snapB, devURI))
		return
	}

	// 3. 两端配置完全一致
	if hashA != "" && hashA == hashB {
		response.OK(c, gin.H{
			"hash_a":     hashA,
			"hash_b":     hashB,
			"is_equal":   true,
			"diff_text":  "",
			"line_diffs": []string{},
		})
		return
	}

	var contentA, contentB string
	fromLabel := "Config A (无配置)"
	toLabel := "Config B (无配置)"

	if hashA != "" {
		blobA, errA := h.repo.GetConfigByHash(c.Request.Context(), hashA)
		if errA != nil {
			response.Fail(c, http.StatusNotFound, response.CodeNotFound, fmt.Sprintf("快照 %s 的设备配置内容未找到", snapA))
			return
		}
		contentA = blobA.Content
		if len(hashA) >= 8 {
			fromLabel = fmt.Sprintf("快照 %s (%s)", snapA, hashA[:8])
		} else {
			fromLabel = fmt.Sprintf("快照 %s (%s)", snapA, hashA)
		}
	}

	if hashB != "" {
		blobB, errB := h.repo.GetConfigByHash(c.Request.Context(), hashB)
		if errB != nil {
			response.Fail(c, http.StatusNotFound, response.CodeNotFound, fmt.Sprintf("快照 %s 的设备配置内容未找到", snapB))
			return
		}
		contentB = blobB.Content
		if len(hashB) >= 8 {
			toLabel = fmt.Sprintf("快照 %s (%s)", snapB, hashB[:8])
		} else {
			toLabel = fmt.Sprintf("快照 %s (%s)", snapB, hashB)
		}
	}

	diff := difflib.UnifiedDiff{
		A:        difflib.SplitLines(contentA),
		B:        difflib.SplitLines(contentB),
		FromFile: fromLabel,
		ToFile:   toLabel,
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

// SnapshotDeviceConfigDiffItem 快照间单台设备的配置差异项
type SnapshotDeviceConfigDiffItem struct {
	DeviceURI    string `json:"device_uri"`
	DeviceName   string `json:"device_name"`
	Status       string `json:"status"` // "modified", "added", "removed", "unchanged"
	HashA        string `json:"hash_a,omitempty"`
	HashB        string `json:"hash_b,omitempty"`
	CollectedAtA string `json:"collected_at_a,omitempty"`
	CollectedAtB string `json:"collected_at_b,omitempty"`
}

// SnapshotDiffConfigs 汇总比对两个快照间所有设备的配置差异
// GET /api/v1/devices/config/snapshot-diff?snapshot_a=snapA&snapshot_b=snapB
func (h *DeviceConfigHandler) SnapshotDiffConfigs(c *gin.Context) {
	if h.repo == nil {
		response.Fail(c, http.StatusServiceUnavailable, response.CodeInternalError, "device config repository is not enabled")
		return
	}

	snapA := c.Query("snapshot_a")
	snapB := c.Query("snapshot_b")
	if snapA == "" || snapB == "" {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "both 'snapshot_a' and 'snapshot_b' are required")
		return
	}

	listA, errA := h.repo.ListSnapshotConfigs(c.Request.Context(), snapA)
	if errA != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, "list configs for snapshot a: "+errA.Error())
		return
	}
	listB, errB := h.repo.ListSnapshotConfigs(c.Request.Context(), snapB)
	if errB != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, "list configs for snapshot b: "+errB.Error())
		return
	}

	mapA := make(map[string]repository.DeviceConfigHistory, len(listA))
	for _, ha := range listA {
		mapA[ha.DeviceURI] = ha
	}
	mapB := make(map[string]repository.DeviceConfigHistory, len(listB))
	for _, hb := range listB {
		mapB[hb.DeviceURI] = hb
	}

	allURIsMap := make(map[string]bool)
	for uri := range mapA {
		allURIsMap[uri] = true
	}
	for uri := range mapB {
		allURIsMap[uri] = true
	}

	items := make([]SnapshotDeviceConfigDiffItem, 0, len(allURIsMap))
	changedCount := 0

	for uri := range allURIsMap {
		ha, inA := mapA[uri]
		hb, inB := mapB[uri]

		devName := uri
		if inB && hb.DeviceName != "" {
			devName = hb.DeviceName
		} else if inA && ha.DeviceName != "" {
			devName = ha.DeviceName
		}

		item := SnapshotDeviceConfigDiffItem{
			DeviceURI:  uri,
			DeviceName: devName,
		}

		if inA && inB {
			item.HashA = ha.ConfigHash
			item.HashB = hb.ConfigHash
			if !ha.CollectedAt.IsZero() {
				item.CollectedAtA = ha.CollectedAt.Format("2006-01-02 15:04:05")
			}
			if !hb.CollectedAt.IsZero() {
				item.CollectedAtB = hb.CollectedAt.Format("2006-01-02 15:04:05")
			}
			if ha.ConfigHash != hb.ConfigHash {
				item.Status = "modified"
				changedCount++
			} else {
				item.Status = "unchanged"
			}
		} else if inB && !inA {
			item.HashB = hb.ConfigHash
			if !hb.CollectedAt.IsZero() {
				item.CollectedAtB = hb.CollectedAt.Format("2006-01-02 15:04:05")
			}
			item.Status = "added"
			changedCount++
		} else if inA && !inB {
			item.HashA = ha.ConfigHash
			if !ha.CollectedAt.IsZero() {
				item.CollectedAtA = ha.CollectedAt.Format("2006-01-02 15:04:05")
			}
			item.Status = "removed"
			changedCount++
		}

		items = append(items, item)
	}

	response.OK(c, gin.H{
		"snapshot_a":    snapA,
		"snapshot_b":    snapB,
		"total_devices": len(items),
		"changed_count": changedCount,
		"devices":       items,
	})
}
