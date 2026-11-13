package handlers

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"gitlab.com/pml/network-digital-twin/internal/api/response"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/snapshot"
)

// batfishGraphQuerier 供 BatfishExportHandler 使用的图查询接口。
type batfishGraphQuerier interface {
	Query(ctx context.Context, db string, cypher string, params map[string]any) ([]map[string]any, error)
}

// batfishSnapshotLoader 供 BatfishExportHandler 加载快照用。
type batfishSnapshotLoader interface {
	EnsureLoaded(ctx context.Context, name string) error
}

// BatfishExportHandler 生成 Batfish 仿真 ZIP 包。
type BatfishExportHandler struct {
	gdb      batfishGraphQuerier
	snapMgr  batfishSnapshotLoader
	cfgRepo  repository.DeviceConfigRepository
	graphLck *snapshot.GraphLock
}

// NewBatfishExportHandler 创建 BatfishExportHandler。
func NewBatfishExportHandler(
	gdb graph.GraphDB,
	snapMgr *snapshot.SnapshotManager,
	cfgRepo repository.DeviceConfigRepository,
	lock *snapshot.GraphLock,
) *BatfishExportHandler {
	return &BatfishExportHandler{
		gdb:      gdb,
		snapMgr:  snapMgr,
		cfgRepo:  cfgRepo,
		graphLck: lock,
	}
}

// ─── 仿真包数据结构 ────────────────────────────────────────────────────────────

// nodeJSON 对应 node.json 中每个设备条目。
type nodeJSON struct {
	SchemaVersion int           `json:"schema_version"`
	Scope         string        `json:"scope"`
	Mode          string        `json:"mode"`
	Devices       []nodeDevice  `json:"devices"`
}

type nodeDevice struct {
	Hostname            string `json:"hostname"`
	ConfigPath          string `json:"config_path"`
	SHA256              string `json:"sha256"`
	Encoding            string `json:"encoding"`
	ConfigurationFormat string `json:"configuration_format"`
}

// ─── Handler ──────────────────────────────────────────────────────────────────

// ExportBatfishZip 导出指定快照（或 "default" 实时态）的 Batfish 仿真 ZIP 包。
//
// GET /api/v1/snapshot/:name/batfish-export
func (h *BatfishExportHandler) ExportBatfishZip(c *gin.Context) {
	snapshotName := c.Param("name")
	if snapshotName == "" {
		response.Fail(c, http.StatusBadRequest, response.CodeBadRequest, "missing snapshot name")
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 60*time.Second)
	defer cancel()

	// 确认快照已加载到逻辑 DB
	dbName := snapshotName
	if dbName != "default" && h.snapMgr != nil {
		if err := h.snapMgr.EnsureLoaded(ctx, dbName); err != nil {
			response.Fail(c, http.StatusInternalServerError, response.CodeInternalError,
				fmt.Sprintf("load snapshot %q: %v", dbName, err))
			return
		}
	}

	if h.graphLck != nil {
		h.graphLck.RLock()
		defer h.graphLck.RUnlock()
	}

	// 1. 查询 Device 节点（hostname、serial_number）
	devices, err := h.queryDevices(ctx, dbName)
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError,
			"query devices: "+err.Error())
		return
	}
	if len(devices) == 0 {
		response.Fail(c, http.StatusNotFound, response.CodeNotFound,
			fmt.Sprintf("snapshot %q has no device nodes", snapshotName))
		return
	}

	// 2. 获取各设备配置文本
	configMap, err := h.fetchConfigs(ctx, snapshotName, devices)
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError,
			"fetch device configs: "+err.Error())
		return
	}

	// 3. 查询 Layer1 拓扑（Link 属性优先，ENDPOINT / CONNECTS_TO 关系兜底）
	topo, err := h.queryLayer1Topology(ctx, dbName, devices)
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError,
			"query layer1 topology: "+err.Error())
		return
	}

	// 4. 构建 ZIP
	buf, err := h.buildZip(snapshotName, devices, configMap, topo)
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError,
			"build zip: "+err.Error())
		return
	}

	filename := fmt.Sprintf("batfish_%s_%s.zip", snapshotName, time.Now().Format("20060102150405"))
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	c.Header("Content-Type", "application/zip")
	c.Data(http.StatusOK, "application/zip", buf.Bytes())
}

// ─── 图查询辅助 ────────────────────────────────────────────────────────────────

type deviceInfo struct {
	SerialNumber string
	Hostname     string
	URI          string
}

func (h *BatfishExportHandler) queryDevices(ctx context.Context, dbName string) ([]deviceInfo, error) {
	cypher := `MATCH (d:Device) WHERE d._db = $_db RETURN d.uri AS uri, d.hostname AS hostname, d.serial_number AS serial_number`
	rows, err := h.gdb.Query(ctx, dbName, cypher, map[string]any{"_db": dbName})
	if err != nil {
		return nil, err
	}

	var result []deviceInfo
	seen := make(map[string]bool)
	for _, row := range rows {
		uri, _ := row["uri"].(string)
		hostname, _ := row["hostname"].(string)
		serial, _ := row["serial_number"].(string)
		if uri == "" || seen[uri] {
			continue
		}
		seen[uri] = true
		if hostname == "" {
			hostname = serial
		}
		result = append(result, deviceInfo{
			URI:          uri,
			Hostname:     hostname,
			SerialNumber: serial,
		})
	}
	return result, nil
}

// queryLayer1Topology / layer1From* 的实现见 batfish_topology.go。

// ─── 配置获取 ──────────────────────────────────────────────────────────────────

// fetchConfigs 通过 DeviceConfigRepository 拉取快照对应的配置文本。
// 若 cfgRepo 为 nil 或该快照无配置记录，返回空 map（ZIP 中该设备的 .cfg 将为空）。
func (h *BatfishExportHandler) fetchConfigs(ctx context.Context, snapshotName string, devices []deviceInfo) (map[string]string, error) {
	configMap := make(map[string]string) // hostname -> config text

	if h.cfgRepo == nil {
		return configMap, nil
	}

	// 获取快照关联的配置历史（ListSnapshotConfigs 支持 "default" 语义）
	histories, err := h.cfgRepo.ListSnapshotConfigs(ctx, snapshotName)
	if err != nil {
		// 配置查询失败不阻断导出，返回空配置
		return configMap, nil
	}

	// 建立 deviceURI → configHash 映射
	hashMap := make(map[string]string)
	for _, hist := range histories {
		if hist.ConfigHash != "" {
			hashMap[hist.DeviceURI] = hist.ConfigHash
		}
	}

	// 匹配设备并拉取配置内容
	for _, dev := range devices {
		hash, ok := hashMap[dev.URI]
		if !ok {
			// 未找到该快照的配置，尝试按设备名匹配（DeviceName 字段可能存了 hostname）
			for _, hist := range histories {
				if strings.EqualFold(hist.DeviceName, dev.Hostname) {
					hash = hist.ConfigHash
					break
				}
			}
		}
		if hash == "" {
			continue
		}

		blob, err := h.cfgRepo.GetConfigByHash(ctx, hash)
		if err != nil || blob == nil {
			continue
		}
		configMap[dev.Hostname] = blob.Content
	}

	return configMap, nil
}

// ─── ZIP 组装 ──────────────────────────────────────────────────────────────────

func (h *BatfishExportHandler) buildZip(
	snapshotName string,
	devices []deviceInfo,
	configMap map[string]string,
	topo *layer1Topology,
) (*bytes.Buffer, error) {
	buf := &bytes.Buffer{}
	zw := zip.NewWriter(buf)

	// 1. node.json
	var nodeDevices []nodeDevice
	for _, dev := range devices {
		configText := configMap[dev.Hostname]
		hash := sha256Hex(configText)
		nodeDevices = append(nodeDevices, nodeDevice{
			Hostname:            dev.Hostname,
			ConfigPath:          "configs/" + dev.Hostname + ".cfg",
			SHA256:              hash,
			Encoding:            "utf-8",
			ConfigurationFormat: "huawei_vrp",
		})
	}
	nj := nodeJSON{
		SchemaVersion: 2,
		Scope:         "network",
		Mode:          "replace",
		Devices:       nodeDevices,
	}
	if err := writeJSONToZip(zw, "node.json", nj); err != nil {
		return nil, err
	}

	// 2. batfish/layer1_topology.json
	if topo == nil {
		topo = &layer1Topology{}
	}
	if topo.Edges == nil {
		topo.Edges = []layer1Edge{}
	}
	if err := writeJSONToZip(zw, "batfish/layer1_topology.json", topo); err != nil {
		return nil, err
	}

	// 3. configs/<hostname>.cfg
	for _, dev := range devices {
		content := configMap[dev.Hostname]
		path := "configs/" + dev.Hostname + ".cfg"
		f, err := zw.Create(path)
		if err != nil {
			return nil, fmt.Errorf("create zip entry %s: %w", path, err)
		}
		if content != "" {
			if _, err := f.Write([]byte(content)); err != nil {
				return nil, fmt.Errorf("write zip entry %s: %w", path, err)
			}
		}
	}

	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("close zip writer: %w", err)
	}
	return buf, nil
}

// ─── 工具函数 ──────────────────────────────────────────────────────────────────

func writeJSONToZip(zw *zip.Writer, path string, v any) error {
	f, err := zw.Create(path)
	if err != nil {
		return fmt.Errorf("create zip entry %s: %w", path, err)
	}
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return fmt.Errorf("encode json for %s: %w", path, err)
	}
	return nil
}

func sha256Hex(content string) string {
	h := sha256.Sum256([]byte(content))
	return fmt.Sprintf("%x", h)
}

