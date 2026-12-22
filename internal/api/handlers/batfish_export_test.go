package handlers

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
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

func readZipEntries(t *testing.T, data []byte) map[string][]byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	require.NoError(t, err)

	entries := make(map[string][]byte, len(zr.File))
	for _, f := range zr.File {
		rc, err := f.Open()
		require.NoError(t, err)
		b, err := io.ReadAll(rc)
		require.NoError(t, err)
		require.NoError(t, rc.Close())
		entries[f.Name] = b
	}
	return entries
}

// TestBatfishExportHandler_ExportZip_PGMemoryGraph 验证 P2_spec_06 §8 #2 与 T4 Golden 等价性:
// 在纯 PGMemoryGraph（零 Neo4j）环境下导出合法 Batfish ZIP，校验 configs/*.cfg、node.json 与 layer1_topology.json。
func TestBatfishExportHandler_ExportZip_PGMemoryGraph(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()

	gdb, err := graph.NewPGMemoryGraph(ctx, nil, 5)
	require.NoError(t, err)

	require.NoError(t, gdb.BulkCreate(ctx, "default",
		[]assembler.Node{
			{
				Labels: []string{"Resource", "Device"},
				URI:    "device:SN001",
				Props:  map[string]any{"hostname": "PE-A", "serial_number": "SN001"},
			},
			{
				Labels: []string{"Resource", "Device"},
				URI:    "device:SN002",
				Props:  map[string]any{"hostname": "", "serial_number": "SN002"}, // 验证 hostname 为空时回退 serial_number
			},
			{
				Labels: []string{"Resource", "Link"},
				URI:    "link:L1",
				Props:  map[string]any{"source_node": "SN001", "source_tp": "GE1/0/0", "dest_node": "SN002", "dest_tp": "GE2/0/0"},
			},
			{
				Labels: []string{"Resource", "Link"},
				URI:    "link:L1_REV",
				Props:  map[string]any{"source_node": "SN002", "source_tp": "GE2/0/0", "dest_node": "SN001", "dest_tp": "GE1/0/0"},
			},
		},
		nil,
	))

	cfgRepo := repository.NewMemDeviceConfigRepository()
	peACfg := "sysname PE-A\ninterface GE1/0/0\n ip address 10.0.0.1 30\n"
	peACfgHash := sha256Hex(peACfg)
	require.NoError(t, cfgRepo.SaveConfig(ctx,
		&repository.DeviceConfigBlob{
			ConfigHash:  peACfgHash,
			Content:     peACfg,
			ContentSize: len(peACfg),
			LineCount:   3,
			CreatedAt:   time.Now(),
		},
		&repository.DeviceConfigHistory{
			DeviceURI:    "device:SN001",
			DeviceName:   "PE-A",
			SnapshotName: "snap-bf",
			ConfigHash:   peACfgHash,
			CollectedAt:  time.Now(),
		},
	))

	snapRepo := repository.NewMemSnapshotRepository()
	lock := snapshot.NewGraphLock()
	snapMgr := snapshot.NewSnapshotManager(gdb, lock, t.TempDir(), 5, snapshot.WithSnapshotRepository(snapRepo))
	_, err = snapMgr.Create(ctx, "snap-bf", "batfish golden snapshot")
	require.NoError(t, err)

	// 快照只写入归档、尚未加载到活跃逻辑 DB，验证 ExportBatfishZip 通过 AcquireRead 自动加载后导出
	require.NoError(t, gdb.ClearDB(ctx, "snap-bf"))

	h := NewBatfishExportHandler(gdb, snapMgr, cfgRepo, lock)
	r := gin.New()
	r.GET("/api/v1/snapshot/:name/batfish-export", h.ExportBatfishZip)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/snapshot/snap-bf/batfish-export", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "application/zip", w.Header().Get("Content-Type"))
	assert.Contains(t, w.Header().Get("Content-Disposition"), "batfish_snap-bf_")

	entries := readZipEntries(t, w.Body.Bytes())
	require.Contains(t, entries, "node.json")
	require.Contains(t, entries, "batfish/layer1_topology.json")
	require.Contains(t, entries, "configs/PE-A.cfg")
	require.Contains(t, entries, "configs/SN002.cfg")

	// Golden 验证 configs/*.cfg
	assert.Equal(t, peACfg, string(entries["configs/PE-A.cfg"]))
	assert.Equal(t, "", string(entries["configs/SN002.cfg"]))

	// Golden 验证 node.json 结构与旧版 Neo4j 导出 100% 等价
	var nj nodeJSON
	require.NoError(t, json.Unmarshal(entries["node.json"], &nj))
	assert.Equal(t, nodeJSON{
		SchemaVersion: 2,
		Scope:         "network",
		Mode:          "replace",
		Devices: []nodeDevice{
			{
				Hostname:            "PE-A",
				ConfigPath:          "configs/PE-A.cfg",
				SHA256:              peACfgHash,
				Encoding:            "utf-8",
				ConfigurationFormat: "huawei_vrp",
			},
			{
				Hostname:            "SN002",
				ConfigPath:          "configs/SN002.cfg",
				SHA256:              sha256Hex(""),
				Encoding:            "utf-8",
				ConfigurationFormat: "huawei_vrp",
			},
		},
	}, nj)

	// Golden 验证 batfish/layer1_topology.json 精确配对且双向去重
	var topo layer1Topology
	require.NoError(t, json.Unmarshal(entries["batfish/layer1_topology.json"], &topo))
	assert.Equal(t, layer1Topology{
		Edges: []layer1Edge{
			{
				Node1: layer1Endpoint{Hostname: "PE-A", InterfaceName: "GE1/0/0"},
				Node2: layer1Endpoint{Hostname: "SN002", InterfaceName: "GE2/0/0"},
			},
		},
	}, topo)
}

func TestBatfishExportHandler_GoldenEquivalence_AllThreeLayer1Tiers(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()

	expectedTopo := layer1Topology{
		Edges: []layer1Edge{
			{
				Node1: layer1Endpoint{Hostname: "R1", InterfaceName: "GE0/1"},
				Node2: layer1Endpoint{Hostname: "R2", InterfaceName: "GE0/2"},
			},
		},
	}

	cases := []struct {
		name  string
		nodes []assembler.Node
		rels  []assembler.Relation
	}{
		{
			name: "tier1_link_props",
			nodes: []assembler.Node{
				{Labels: []string{"Resource", "Device"}, URI: "device:SN1", Props: map[string]any{"hostname": "R1", "serial_number": "SN1"}},
				{Labels: []string{"Resource", "Device"}, URI: "device:SN2", Props: map[string]any{"hostname": "R2", "serial_number": "SN2"}},
				{Labels: []string{"Resource", "Link"}, URI: "link:1", Props: map[string]any{"source_node": "SN1", "source_tp": "GE0/1", "dest_node": "SN2", "dest_tp": "GE0/2"}},
			},
		},
		{
			name: "tier2_endpoint_rels",
			nodes: []assembler.Node{
				{Labels: []string{"Resource", "Device"}, URI: "device:SN1", Props: map[string]any{"hostname": "R1", "serial_number": "SN1"}},
				{Labels: []string{"Resource", "Device"}, URI: "device:SN2", Props: map[string]any{"hostname": "R2", "serial_number": "SN2"}},
				{Labels: []string{"Resource", "Link"}, URI: "link:1"},
				{Labels: []string{"Resource", "Interface"}, URI: "iface:1", Props: map[string]any{"device_serial": "SN1", "if_name": "GE0/1"}},
				{Labels: []string{"Resource", "Interface"}, URI: "iface:2", Props: map[string]any{"device_serial": "SN2", "if_name": "GE0/2"}},
			},
			rels: []assembler.Relation{
				{Type: "ENDPOINT", From: "link:1", To: "iface:1"},
				{Type: "ENDPOINT", From: "link:1", To: "iface:2"},
			},
		},
		{
			name: "tier3_connects_to_rels",
			nodes: []assembler.Node{
				{Labels: []string{"Resource", "Device"}, URI: "device:SN1", Props: map[string]any{"hostname": "R1", "serial_number": "SN1"}},
				{Labels: []string{"Resource", "Device"}, URI: "device:SN2", Props: map[string]any{"hostname": "R2", "serial_number": "SN2"}},
			},
			rels: []assembler.Relation{
				{Type: "CONNECTS_TO", From: "device:SN1", To: "device:SN2", Props: map[string]any{"local_interface": "GE0/1", "remote_interface": "GE0/2"}},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gdb, err := graph.NewPGMemoryGraph(ctx, nil, 5)
			require.NoError(t, err)
			require.NoError(t, gdb.BulkCreate(ctx, "default", tc.nodes, tc.rels))

			h := NewBatfishExportHandler(gdb, nil, nil, snapshot.NewGraphLock())
			r := gin.New()
			r.GET("/api/v1/snapshot/:name/batfish-export", h.ExportBatfishZip)

			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/snapshot/default/batfish-export", nil))
			require.Equal(t, http.StatusOK, w.Code)

			entries := readZipEntries(t, w.Body.Bytes())
			var topo layer1Topology
			require.NoError(t, json.Unmarshal(entries["batfish/layer1_topology.json"], &topo))
			assert.Equal(t, expectedTopo, topo)
		})
	}
}

func TestBatfishExportHandler_ErrorCases(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("no_devices_returns_404", func(t *testing.T) {
		gdb, err := graph.NewPGMemoryGraph(context.Background(), nil, 5)
		require.NoError(t, err)

		h := NewBatfishExportHandler(gdb, nil, nil, snapshot.NewGraphLock())
		r := gin.New()
		r.GET("/api/v1/snapshot/:name/batfish-export", h.ExportBatfishZip)

		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/snapshot/default/batfish-export", nil))
		assert.Equal(t, http.StatusNotFound, w.Code)
	})

	t.Run("list_nodes_error_returns_500", func(t *testing.T) {
		q := &stubBatfishGraphQuerier{
			listNodesFn: func(_ context.Context, _ string, _ string, _, _ int) ([]assembler.Node, int, error) {
				return nil, 0, errors.New("list failed")
			},
		}
		h := &BatfishExportHandler{gdb: q}
		r := gin.New()
		r.GET("/api/v1/snapshot/:name/batfish-export", h.ExportBatfishZip)

		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/snapshot/default/batfish-export", nil))
		assert.Equal(t, http.StatusInternalServerError, w.Code)
	})
}

// batfishLockWait 只用于发现死锁或锁未释放之类的挂起，不参与正常时序。
const batfishLockWait = 3 * time.Second

// pausedConfigRepo 在 ListSnapshotConfigs 处暂停，用来检查导出流程取配置时是否还持着图锁。
type pausedConfigRepo struct {
	repository.DeviceConfigRepository
	entered chan struct{}
	proceed chan struct{}
}

func (r pausedConfigRepo) ListSnapshotConfigs(ctx context.Context, snapshotName string) ([]repository.DeviceConfigHistory, error) {
	close(r.entered)
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-r.proceed:
		return r.DeviceConfigRepository.ListSnapshotConfigs(ctx, snapshotName)
	}
}

// TestBatfishExportHandler_ReleasesGraphLockBeforeFetch 验证导出读完图就释放图锁：
// 获取设备配置期间写者无需等待导出完成即可取到图写锁，导出结果仍然完整。
func TestBatfishExportHandler_ReleasesGraphLockBeforeFetch(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := t.Context()

	gdb, err := graph.NewPGMemoryGraph(ctx, nil, 5)
	require.NoError(t, err)
	nodes := []assembler.Node{{
		Labels: []string{"Resource", "Device"},
		URI:    "device:SN001",
		Props:  map[string]any{"hostname": "PE-A", "serial_number": "SN001"},
	}}
	cfg := "sysname PE-A\n"
	configs := repository.NewMemDeviceConfigRepository()
	require.NoError(t, configs.SaveConfig(ctx,
		&repository.DeviceConfigBlob{
			ConfigHash: sha256Hex(cfg), Content: cfg, ContentSize: len(cfg), LineCount: 1, CreatedAt: time.Now(),
		},
		&repository.DeviceConfigHistory{
			DeviceURI: "device:SN001", DeviceName: "PE-A", SnapshotName: "snap-lock",
			ConfigHash: sha256Hex(cfg), CollectedAt: time.Now(),
		},
	))
	paused := pausedConfigRepo{configs, make(chan struct{}), make(chan struct{})}

	// 快照只写入归档：导出须经 AcquireRead 冷加载，读完图再取配置。
	lock := snapshot.NewGraphLock()
	snapMgr := snapshot.NewSnapshotManager(gdb, lock, "", 2,
		snapshot.WithSnapshotRepository(repository.NewMemSnapshotRepository()))
	_, err = snapMgr.CreateFromData(ctx, "snap-lock", nodes, nil)
	require.NoError(t, err)

	h := NewBatfishExportHandler(gdb, snapMgr, paused, lock)
	r := gin.New()
	r.GET("/api/v1/snapshot/:name/batfish-export", h.ExportBatfishZip)

	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/snapshot/snap-lock/batfish-export", nil))
	}()
	select {
	case <-paused.entered:
	case <-time.After(batfishLockWait):
		t.Fatal("export did not reach the config fetch")
	}

	// 取配置期间图锁必须空闲：写者不必等导出完成。
	wrote := make(chan struct{})
	go func() {
		lock.Lock()
		close(wrote)
		lock.Unlock()
	}()
	select {
	case <-wrote:
	case <-time.After(batfishLockWait):
		t.Fatal("export still holds the graph lock while fetching configs")
	}

	close(paused.proceed)
	select {
	case <-done:
	case <-time.After(batfishLockWait):
		t.Fatal("export did not finish")
	}
	require.Equal(t, http.StatusOK, w.Code)
	entries := readZipEntries(t, w.Body.Bytes())
	assert.Equal(t, cfg, string(entries["configs/PE-A.cfg"]))
}
