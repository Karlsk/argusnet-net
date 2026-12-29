package handlers

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/snapshot"
)

// failingConfigRepo 只让“按快照列配置历史”失败，其余配置操作照常。
type failingConfigRepo struct {
	repository.DeviceConfigRepository
	err error
}

func (r failingConfigRepo) ListSnapshotConfigs(context.Context, string) ([]repository.DeviceConfigHistory, error) {
	return nil, r.err
}

// readFailingConfigRepo 只让“按哈希读配置内容”对指定哈希失败，其余配置操作照常。
type readFailingConfigRepo struct {
	repository.DeviceConfigRepository
	failByHash map[string]error
}

func (r readFailingConfigRepo) GetConfigByHash(ctx context.Context, hash string) (*repository.DeviceConfigBlob, error) {
	if err, ok := r.failByHash[hash]; ok {
		return nil, err
	}
	return r.DeviceConfigRepository.GetConfigByHash(ctx, hash)
}

// nilBlobConfigRepo 对读取配置内容一律返回空对象且不报错，其余配置操作照常。
type nilBlobConfigRepo struct {
	repository.DeviceConfigRepository
}

func (r nilBlobConfigRepo) GetConfigByHash(context.Context, string) (*repository.DeviceConfigBlob, error) {
	return nil, nil
}

// captureLogs 把默认日志切换到缓冲区，测试结束后恢复。
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &buf
}

// TestBatfishExportHandler_ConfigLookupFailureDegradesAndLogs 覆盖审计项 06-12：
// 按快照取配置失败时导出不中断（ZIP 里设备的 .cfg 为空），但必须留下带快照名和原因的
// Warn 日志，否则导出里配置全空却查不到原因。
func TestBatfishExportHandler_ConfigLookupFailureDegradesAndLogs(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := t.Context()

	gdb, err := graph.NewPGMemoryGraph(ctx, nil, 5)
	require.NoError(t, err)
	require.NoError(t, gdb.BulkCreate(ctx, "default", []assembler.Node{{
		Labels: []string{"Resource", "Device"},
		URI:    "device:SN001",
		Props:  map[string]any{"hostname": "PE-A", "serial_number": "SN001"},
	}}, nil))

	lookupErr := errors.New("list snapshot configs: connection reset")
	h := NewBatfishExportHandler(gdb, nil, failingConfigRepo{
		DeviceConfigRepository: repository.NewMemDeviceConfigRepository(),
		err:                    lookupErr,
	}, snapshot.NewGraphLock())
	r := gin.New()
	r.GET("/api/v1/snapshot/:name/batfish-export", h.ExportBatfishZip)

	logs := captureLogs(t)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/snapshot/default/batfish-export", nil))

	// 降级：导出仍然成功，取不到配置的设备 .cfg 为空
	require.Equal(t, http.StatusOK, w.Code)
	entries := readZipEntries(t, w.Body.Bytes())
	require.Contains(t, entries, "configs/PE-A.cfg")
	assert.Empty(t, entries["configs/PE-A.cfg"])

	// 可观测：Warn 级别，带快照名和失败原因
	logText := logs.String()
	assert.Contains(t, logText, "level=WARN")
	assert.Contains(t, logText, "snapshot=default")
	assert.Contains(t, logText, lookupErr.Error())
}

// TestBatfishExportHandler_ConfigReadFailureDegradesAndLogs 覆盖审计项 06-12 的逐设备一侧：
// 按哈希读某台设备的配置内容失败时，导出仍然成功、这台设备的 .cfg 为空，其余设备不受影响，
// 并且必须留下带快照名、失败设备数、首个失败设备和原因的 Warn 日志。
// 快照没有这台设备的配置内容（ErrDeviceConfigNotFound）不算读取失败，不记日志。
func TestBatfishExportHandler_ConfigReadFailureDegradesAndLogs(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := t.Context()

	devices := []struct{ serial, hostname, config string }{
		{"SN001", "PE-A", "sysname PE-A\n"},
		{"SN002", "PE-B", "sysname PE-B\n"},
		{"SN003", "PE-C", "sysname PE-C\n"},
		{"SN004", "PE-D", "sysname PE-D\n"},
	}
	gdb, err := graph.NewPGMemoryGraph(ctx, nil, 5)
	require.NoError(t, err)
	memRepo := repository.NewMemDeviceConfigRepository()
	hashByHostname := make(map[string]string, len(devices))
	nodes := make([]assembler.Node, 0, len(devices))
	now := time.Now()
	for _, dev := range devices {
		nodes = append(nodes, assembler.Node{
			Labels: []string{"Resource", "Device"},
			URI:    "device:" + dev.serial,
			Props:  map[string]any{"hostname": dev.hostname, "serial_number": dev.serial},
		})
		hash := sha256Hex(dev.config)
		hashByHostname[dev.hostname] = hash
		require.NoError(t, memRepo.SaveConfig(ctx,
			&repository.DeviceConfigBlob{ConfigHash: hash, Content: dev.config, ContentSize: len(dev.config), CreatedAt: now},
			&repository.DeviceConfigHistory{
				DeviceURI:    "device:" + dev.serial,
				DeviceName:   dev.hostname,
				SnapshotName: "default",
				ConfigHash:   hash,
				CollectedAt:  now,
			}))
	}
	require.NoError(t, gdb.BulkCreate(ctx, "default", nodes, nil))

	readErr := errors.New("read config blob: statement timeout")
	h := NewBatfishExportHandler(gdb, nil, readFailingConfigRepo{
		DeviceConfigRepository: memRepo,
		failByHash: map[string]error{
			hashByHostname["PE-B"]: readErr,
			hashByHostname["PE-C"]: repository.ErrDeviceConfigNotFound,
			hashByHostname["PE-D"]: errors.New("read config blob: pool closed"),
		},
	}, snapshot.NewGraphLock())
	r := gin.New()
	r.GET("/api/v1/snapshot/:name/batfish-export", h.ExportBatfishZip)

	logs := captureLogs(t)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/snapshot/default/batfish-export", nil))

	// 降级：导出仍然成功，读不到配置的设备 .cfg 为空，其余设备不受影响
	require.Equal(t, http.StatusOK, w.Code)
	entries := readZipEntries(t, w.Body.Bytes())
	assert.Equal(t, devices[0].config, string(entries["configs/PE-A.cfg"]))
	assert.Empty(t, entries["configs/PE-B.cfg"])
	assert.Empty(t, entries["configs/PE-C.cfg"])
	assert.Empty(t, entries["configs/PE-D.cfg"])

	// 可观测：读取失败汇总成一条 Warn，带快照名、失败设备数、首个失败设备和它的原因
	logText := logs.String()
	assert.Equal(t, 1, strings.Count(logText, "level=WARN"), "logs:\n%s", logText)
	assert.Contains(t, logText, "snapshot=default")
	assert.Contains(t, logText, "failed_devices=2")
	assert.Contains(t, logText, "first_device=PE-B")
	// 原因里带设备名和配置哈希，运维能据此定位到读不出来的那一行；只记首个失败设备的原因
	assert.Contains(t, logText, "device PE-B (config hash "+hashByHostname["PE-B"]+"): "+readErr.Error())
	assert.NotContains(t, logText, "pool closed")

	// “快照没有这台设备的配置”不是读取失败：不记日志
	assert.NotContains(t, logText, "PE-C")
	assert.NotContains(t, logText, repository.ErrDeviceConfigNotFound.Error())
}

// TestBatfishExportHandler_NilConfigBlobCountsAsReadFailure 钉住配置库对一次成功读取返回空对象时的处理：
// 按读取失败降级并记日志，导出既不能因空指针失败，也不能悄悄跳过。
func TestBatfishExportHandler_NilConfigBlobCountsAsReadFailure(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := t.Context()

	gdb, err := graph.NewPGMemoryGraph(ctx, nil, 5)
	require.NoError(t, err)
	require.NoError(t, gdb.BulkCreate(ctx, "default", []assembler.Node{{
		Labels: []string{"Resource", "Device"},
		URI:    "device:SN001",
		Props:  map[string]any{"hostname": "PE-A", "serial_number": "SN001"},
	}}, nil))
	memRepo := repository.NewMemDeviceConfigRepository()
	const config = "sysname PE-A\n"
	hash := sha256Hex(config)
	now := time.Now()
	require.NoError(t, memRepo.SaveConfig(ctx,
		&repository.DeviceConfigBlob{ConfigHash: hash, Content: config, ContentSize: len(config), CreatedAt: now},
		&repository.DeviceConfigHistory{
			DeviceURI:    "device:SN001",
			DeviceName:   "PE-A",
			SnapshotName: "default",
			ConfigHash:   hash,
			CollectedAt:  now,
		}))

	h := NewBatfishExportHandler(gdb, nil, nilBlobConfigRepo{DeviceConfigRepository: memRepo}, snapshot.NewGraphLock())
	r := gin.New()
	r.GET("/api/v1/snapshot/:name/batfish-export", h.ExportBatfishZip)

	logs := captureLogs(t)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/snapshot/default/batfish-export", nil))

	// 降级：导出仍然成功，读不到配置的设备 .cfg 为空
	require.Equal(t, http.StatusOK, w.Code)
	entries := readZipEntries(t, w.Body.Bytes())
	assert.Empty(t, entries["configs/PE-A.cfg"])

	// 可观测：空对象等同于读取失败，记一条带原因的 Warn
	logText := logs.String()
	assert.Equal(t, 1, strings.Count(logText, "level=WARN"), "logs:\n%s", logText)
	assert.Contains(t, logText, "snapshot=default")
	assert.Contains(t, logText, "first_device=PE-A")
	assert.Contains(t, logText, errNilConfigBlob.Error())
}
