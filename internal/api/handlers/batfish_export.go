package handlers

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"gitlab.com/pml/network-digital-twin/internal/api/response"
	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/snapshot"
)

// batfishGraphQuerier 供 BatfishExportHandler 使用的强类型图查询窄接口。
type batfishGraphQuerier interface {
	ListNodes(ctx context.Context, db string, label string, offset, limit int) ([]assembler.Node, int, error)
	GetFullGraph(ctx context.Context, db string) (*assembler.GraphModel, error)
}

// batfishSnapshotLoader 供 BatfishExportHandler 加载并锁定快照用。
type batfishSnapshotLoader interface {
	AcquireRead(ctx context.Context, name string) (release func(), err error)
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
	SchemaVersion int          `json:"schema_version"`
	Scope         string       `json:"scope"`
	Mode          string       `json:"mode"`
	Devices       []nodeDevice `json:"devices"`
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

	devices, topo, err := h.readExportGraph(ctx, snapshotName)
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError, err.Error())
		return
	}
	if len(devices) == 0 {
		response.Fail(c, http.StatusNotFound, response.CodeNotFound,
			fmt.Sprintf("snapshot %q has no device nodes", snapshotName))
		return
	}

	// 读图完成后释放图锁，再获取配置、压缩和发送响应。
	configMap, err := h.fetchConfigs(ctx, snapshotName, devices)
	if err != nil {
		response.Fail(c, http.StatusInternalServerError, response.CodeInternalError,
			"fetch device configs: "+err.Error())
		return
	}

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

func (h *BatfishExportHandler) readExportGraph(ctx context.Context, name string) ([]deviceInfo, *layer1Topology, error) {
	if name != snapshot.ReservedDBName && h.snapMgr != nil {
		release, err := h.snapMgr.AcquireRead(ctx, name)
		if err != nil {
			return nil, nil, fmt.Errorf("load snapshot %q: %w", name, err)
		}
		defer release()
	} else if h.graphLck != nil {
		h.graphLck.RLock()
		defer h.graphLck.RUnlock()
	}
	devices, err := h.queryDevices(ctx, name)
	if err != nil {
		return nil, nil, fmt.Errorf("query devices: %w", err)
	}
	if len(devices) == 0 {
		return nil, nil, nil
	}
	topo, err := h.queryLayer1Topology(ctx, name, devices)
	if err != nil {
		return nil, nil, fmt.Errorf("query layer1 topology: %w", err)
	}
	return devices, topo, nil
}

type deviceInfo struct {
	SerialNumber string
	Hostname     string
	URI          string
}

func (h *BatfishExportHandler) queryDevices(ctx context.Context, dbName string) ([]deviceInfo, error) {
	nodes, _, err := h.gdb.ListNodes(ctx, dbName, "Device", 0, 0)
	if err != nil {
		return nil, err
	}

	var result []deviceInfo
	seen := make(map[string]bool, len(nodes))
	for _, n := range nodes {
		uri := n.URI
		if uri == "" || seen[uri] {
			continue
		}
		seen[uri] = true
		hostname, _ := n.Props["hostname"].(string)
		serial, _ := n.Props["serial_number"].(string)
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
// 查询失败时同样降级为空配置并记录 Warn 日志，不让导出失败：按快照列配置失败记一条，
// 逐台读取配置内容失败汇总成一条。
func (h *BatfishExportHandler) fetchConfigs(ctx context.Context, snapshotName string, devices []deviceInfo) (map[string]string, error) {
	configMap := make(map[string]string) // hostname -> config text

	if h.cfgRepo == nil {
		return configMap, nil
	}

	// 获取快照关联的配置历史（ListSnapshotConfigs 支持 "default" 语义）
	histories, err := h.cfgRepo.ListSnapshotConfigs(ctx, snapshotName)
	if err != nil {
		// 配置查询失败不阻断导出：ZIP 中各设备的 .cfg 为空。留下快照名和原因，便于排查“配置全空”的导出。
		slog.Warn("batfish export: list snapshot configs failed, exporting without device configs",
			"snapshot", snapshotName, "error", err)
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
	var failed []configReadFailure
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

		content, err := h.readDeviceConfig(ctx, dev.Hostname, hash)
		switch {
		case err == nil:
			configMap[dev.Hostname] = content
		case !errors.Is(err, repository.ErrDeviceConfigNotFound):
			// 快照没有这台设备的配置内容不算读取失败；其余失败留到循环结束汇总
			failed = append(failed, configReadFailure{hostname: dev.Hostname, err: err})
		}
	}
	logConfigReadFailures(snapshotName, failed)

	return configMap, nil
}

// errNilConfigBlob 表示配置库对一次成功的读取返回了空对象。
var errNilConfigBlob = errors.New("config repository returned no blob")

// readDeviceConfig 读取一台设备的配置文本；失败时错误带设备名和配置哈希，ErrDeviceConfigNotFound 原样返回。
func (h *BatfishExportHandler) readDeviceConfig(ctx context.Context, hostname, hash string) (string, error) {
	blob, err := h.cfgRepo.GetConfigByHash(ctx, hash)
	switch {
	case err != nil:
		if errors.Is(err, repository.ErrDeviceConfigNotFound) {
			return "", err
		}
		return "", fmt.Errorf("device %s (config hash %s): %w", hostname, hash, err)
	case blob == nil:
		return "", fmt.Errorf("device %s (config hash %s): %w", hostname, hash, errNilConfigBlob)
	}
	return blob.Content, nil
}

// configReadFailure 是一台在导出时读取配置内容失败的设备。
type configReadFailure struct {
	hostname string
	err      error
}

// logConfigReadFailures 把逐台读取配置内容的失败汇总成一条 Warn 日志：
// 导出仍然成功，但这些设备的 .cfg 是空的，不记日志就分不清“快照没有配置”和“配置库读取失败”。
func logConfigReadFailures(snapshotName string, failed []configReadFailure) {
	if len(failed) == 0 {
		return
	}
	slog.Warn("batfish export: reading some device configs failed, their .cfg files are empty",
		"snapshot", snapshotName, "failed_devices", len(failed),
		"first_device", failed[0].hostname, "error", failed[0].err)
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
