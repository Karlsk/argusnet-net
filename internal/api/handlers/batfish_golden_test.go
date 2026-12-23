package handlers

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/api/response"
	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/snapshot"
)

// ─── 样本比较与清单格式的自检 ────────────────────────────────────────────────────

// TestDiffGoldenEntries 证明样本比较能发现每一类回归：条目缺失、多出、换序、改名和内容变化。
// 同名条目按位置逐个比，后一条变化也能指出来。
func TestDiffGoldenEntries(t *testing.T) {
	base := []goldenEntry{
		{Name: "node.json", Content: "sysname R1\n ip address 10.0.0.1 30\n"},
		{Name: "configs/.cfg", Content: ""},
		{Name: "configs/.cfg", Content: "dup\n"},
	}
	renamed := slices.Clone(base)
	renamed[0].Name = "nodes.json"

	cases := []struct {
		name string
		got  []goldenEntry
		want []string
	}{
		{name: "identical keeps duplicate names", got: slices.Clone(base)},
		{
			name: "missing entry",
			got:  base[:2],
			want: []string{`entry list: got ["node.json" "configs/.cfg"], want ["node.json" "configs/.cfg" "configs/.cfg"]`},
		},
		{
			name: "extra entry",
			got:  append(slices.Clone(base), goldenEntry{Name: "configs/extra.cfg"}),
			want: []string{`entry list: got ["node.json" "configs/.cfg" "configs/.cfg" "configs/extra.cfg"], want ["node.json" "configs/.cfg" "configs/.cfg"]`},
		},
		{
			name: "reordered entries",
			got:  []goldenEntry{base[1], base[0], base[2]},
			want: []string{`entry list: got ["configs/.cfg" "node.json" "configs/.cfg"], want ["node.json" "configs/.cfg" "configs/.cfg"]`},
		},
		{
			name: "renamed entry with identical content",
			got:  renamed,
			want: []string{`entry list: got ["nodes.json" "configs/.cfg" "configs/.cfg"], want ["node.json" "configs/.cfg" "configs/.cfg"]`},
		},
		{
			name: "content changed on a line",
			got: []goldenEntry{
				{Name: "node.json", Content: "sysname R1\n ip address 10.0.0.9 30\n"}, base[1], base[2],
			},
			want: []string{`entry 0 (node.json): first difference at line 2: got " ip address 10.0.0.9 30", want " ip address 10.0.0.1 30" (got 35 bytes, want 35 bytes)`},
		},
		{
			name: "only the second of two same-named entries changed",
			got:  []goldenEntry{base[0], base[1], {Name: "configs/.cfg", Content: "dup\n\n"}},
			want: []string{`entry 2 (configs/.cfg): first difference at line 2: got "", want end of content (got 5 bytes, want 4 bytes)`},
		},
		{
			name: "trailing newline lost",
			got:  []goldenEntry{base[0], base[1], {Name: "configs/.cfg", Content: "dup"}},
			want: []string{`entry 2 (configs/.cfg): first difference at line 1: got end of content, want "dup" (got 3 bytes, want 4 bytes)`},
		},
		{
			name: "non-empty against empty",
			got:  []goldenEntry{base[0], {Name: "configs/.cfg", Content: "x"}, base[2]},
			want: []string{`entry 1 (configs/.cfg): first difference at line 1: got "x", want end of content (got 1 bytes, want 0 bytes)`},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, diffGoldenEntries(tc.got, base))
		})
	}

	t.Run("both empty", func(t *testing.T) {
		assert.Empty(t, diffGoldenEntries(nil, nil))
		assert.Empty(t, diffGoldenEntries([]goldenEntry{}, []goldenEntry{}))
	})
}

// TestGoldenManifestRoundTrip 样本文件必须逐字节保住条目名与内容：以换行开头或只含换行的文本、
// 制表符、CR、非 UTF-8 字节，以及重复或形似路径穿越的条目名。
func TestGoldenManifestRoundTrip(t *testing.T) {
	manifest := goldenManifest{Name: "tricky", Entries: []goldenEntry{
		{Name: "node.json", Content: "{\n  \"schema_version\": 2\n}\n"},
		{Name: "configs/.cfg", Content: ""},
		{Name: "configs/.cfg", Content: "dup\n"},
		{Name: "configs/../escape.cfg", Content: "no trailing newline"},
		{Name: "configs/new\nline.cfg", Content: "\nline at start"},
		{Name: "configs/blank.cfg", Content: "\n"},
		{Name: "configs/two.cfg", Content: "\n\n"},
		{Name: "configs/tab.cfg", Content: "a\n\tb\n"},
		{Name: "configs/crlf.cfg", Content: "a\r\nb\r\n"},
		{Name: "configs/space.cfg", Content: "a \nb\n"},
		{Name: "configs/中文.cfg", Content: "sysname 核心\n"},
		{Name: "configs/binary.cfg", Content: "a\xffb\n"},
		{Name: "configs/new\nline_binary.cfg", Content: "\na\xffb\n"},
	}}

	data, err := encodeGoldenManifest(manifest)
	require.NoError(t, err)

	parsed, err := parseGoldenManifest(data)
	require.NoError(t, err)
	assert.Equal(t, manifest, parsed)

	// 普通文本保存成字面块，便于在 diff 里审阅；字面块放不下的内容改用转义。
	assert.Contains(t, string(data), "    content: |\n      {\n        \"schema_version\": 2\n      }\n")
	assert.Contains(t, string(data), "    content: \"\\n\"\n")

	path := filepath.Join(t.TempDir(), "nested", "case.yaml")
	require.NoError(t, writeGoldenManifest(path, manifest))
	fromFile, err := readGoldenManifest(path)
	require.NoError(t, err)
	assert.Equal(t, manifest, fromFile)

	_, err = readGoldenManifest(filepath.Join(t.TempDir(), "missing.yaml"))
	assert.ErrorIs(t, err, os.ErrNotExist)
}

// TestParseGoldenManifestRejects 手工编辑留下的未知字段、空条目名等损坏不能被当成样本。
func TestParseGoldenManifestRejects(t *testing.T) {
	cases := []struct{ name, doc string }{
		{"unknown field", "name: x\nentries:\n  - name: a\n    content: \"\"\n    extra: 1\n"},
		{"no case name", "entries: []\n"},
		{"empty entry name", "name: x\nentries:\n  - name: \"\"\n    content: \"\"\n"},
		{"structured content", "name: x\nentries:\n  - name: a\n    content: {a: 1}\n"},
		{"not a mapping", "- a\n"},
		{"empty file", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseGoldenManifest([]byte(tc.doc))
			assert.Error(t, err)
		})
	}
}

// TestUnzipGolden 按归档顺序返回条目，同名条目不合并；CRC 不对的条目报错，不会悄悄读出坏内容。
func TestUnzipGolden(t *testing.T) {
	sample := []goldenEntry{
		{Name: "node.json", Content: "{\n"},
		{Name: "configs/.cfg", Content: ""},
		{Name: "configs/.cfg", Content: "x"},
	}
	build := func(withBad bool) []byte {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for _, e := range sample {
			w, err := zw.Create(string(e.Name))
			require.NoError(t, err)
			_, err = w.Write([]byte(e.Content))
			require.NoError(t, err)
		}
		if withBad {
			// 原始写入不重算 CRC，条目头里的 CRC 与内容不符。
			header := &zip.FileHeader{Name: "configs/bad.cfg", Method: zip.Store}
			header.CRC32 = 1
			w, err := zw.CreateRaw(header)
			require.NoError(t, err)
			_, err = w.Write([]byte("content"))
			require.NoError(t, err)
		}
		require.NoError(t, zw.Close())
		return buf.Bytes()
	}

	entries, err := unzipGolden(build(false))
	require.NoError(t, err)
	assert.Equal(t, sample, entries)

	_, err = unzipGolden(build(true))
	require.ErrorContains(t, err, "configs/bad.cfg")
}

// ─── 导出样本用例 ───────────────────────────────────────────────────────────────

// TestBatfishExportHandler_Golden 把导出的 ZIP 解包后与 testdata/batfish/<用例>.yaml 逐条目比较（Spec06 T4）。
// 样本固定条目清单与顺序、node.json、layer1_topology.json 和每个 configs/*.cfg 的原始字节。
// 导出行为有意变更时，运行
//
//	go test ./internal/api/handlers -run TestBatfishExportHandler_Golden -update-golden
//
// 重新生成，并在提交前逐个核对样本的 diff。
func TestBatfishExportHandler_Golden(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range batfishGoldenCases() {
		t.Run(tc.name, func(t *testing.T) {
			w, name := exportBatfishGolden(t, tc)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			assert.Equal(t, "application/zip", w.Header().Get("Content-Type"))
			assert.Contains(t, w.Header().Get("Content-Disposition"), `attachment; filename="batfish_`+name+`_`)

			path := filepath.Join(goldenDir, tc.name+".yaml")
			got := readGoldenZip(t, w.Body.Bytes())
			if *updateBatfishGolden {
				require.NoError(t, writeGoldenManifest(path, goldenManifest{Name: goldenContent(tc.name), Entries: got}))
			}
			want, err := readGoldenManifest(path)
			require.NoError(t, err, "样本缺失或损坏；核对导出后用 -update-golden 重新生成")
			require.Equal(t, goldenContent(tc.name), want.Name)
			if diffs := diffGoldenEntries(got, want.Entries); len(diffs) > 0 {
				t.Errorf("导出与 %s 不一致：\n%s", path, strings.Join(diffs, "\n"))
			}
		})
	}
}

// TestBatfishExportHandler_EmptyGraph 没有设备节点时不产出 ZIP：状态码与响应体直接断言，没有样本文件。
// 命名快照为空时同样如此。
func TestBatfishExportHandler_EmptyGraph(t *testing.T) {
	gin.SetMode(gin.TestMode)
	notFound := func(name string) response.Response {
		return response.Response{Code: response.CodeNotFound, Message: `snapshot "` + name + `" has no device nodes`}
	}
	cases := []struct {
		name     string
		tc       batfishGoldenCase
		response response.Response
	}{
		{
			name:     "live graph without nodes",
			tc:       batfishGoldenCase{name: "no-nodes"},
			response: notFound("default"),
		},
		{
			name: "live graph without device nodes",
			tc: batfishGoldenCase{
				name:  "links-only",
				nodes: []assembler.Node{goldenLinkNode("link:L1", goldenSourceDestProps("a", "GE0/1", "b", "GE0/2"))},
			},
			response: notFound("default"),
		},
		{
			name:     "snapshot without nodes",
			tc:       batfishGoldenCase{name: "empty-snap", snapshot: "empty-snap"},
			response: notFound("empty-snap"),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, _ := exportBatfishGolden(t, tc.tc)
			assert.Equal(t, http.StatusNotFound, w.Code)
			var got response.Response
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
			assert.Equal(t, tc.response, got)
		})
	}
}

// TestBatfishExportHandler_MissingSnapshotName 路由没有带出快照名时返回 400，不读图。
func TestBatfishExportHandler_MissingSnapshotName(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewBatfishExportHandler(nil, nil, nil, nil)
	r := gin.New()
	r.GET("/batfish-export", h.ExportBatfishZip)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/batfish-export", nil))

	assert.Equal(t, http.StatusBadRequest, w.Code)
	var got response.Response
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	assert.Equal(t, response.Response{Code: response.CodeBadRequest, Message: "missing snapshot name"}, got)
}

// exportBatfishGolden 按用例搭好图、配置和快照后执行一次导出，返回响应与被导出的快照名。
// 命名快照只留在归档里，导出必须自己冷加载。
func exportBatfishGolden(t *testing.T, tc batfishGoldenCase) (*httptest.ResponseRecorder, string) {
	t.Helper()
	ctx := t.Context()
	lock := snapshot.NewGraphLock()
	gdb, err := graph.NewPGMemoryGraph(ctx, nil, 5)
	require.NoError(t, err)

	name := tc.snapshot
	var snapMgr *snapshot.SnapshotManager
	if name == "" {
		name = snapshot.ReservedDBName
		require.NoError(t, gdb.BulkCreate(ctx, name, tc.nodes, tc.rels))
	} else {
		snapMgr = snapshot.NewSnapshotManager(gdb, lock, t.TempDir(), 5,
			snapshot.WithSnapshotRepository(repository.NewMemSnapshotRepository()))
		_, err = snapMgr.CreateFromData(ctx, name, tc.nodes, tc.rels)
		require.NoError(t, err)
		require.NoError(t, gdb.ClearDB(ctx, name))
	}

	h := NewBatfishExportHandler(gdb, snapMgr, goldenConfigRepo(ctx, t, tc), lock)
	if tc.querier != nil {
		h.gdb = tc.querier
	}
	r := gin.New()
	r.GET("/api/v1/snapshot/:name/batfish-export", h.ExportBatfishZip)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/snapshot/"+name+"/batfish-export", nil))
	return w, name
}

// goldenConfigRepo 按用例建配置仓储；没有任何配置记录时返回 nil，对应未配置仓储的部署。
func goldenConfigRepo(ctx context.Context, t *testing.T, tc batfishGoldenCase) repository.DeviceConfigRepository {
	t.Helper()
	if len(tc.configs) == 0 && len(tc.extraHistories) == 0 {
		return nil
	}
	mem := repository.NewMemDeviceConfigRepository()
	for _, c := range tc.configs {
		hash := sha256Hex(c.content)
		require.NoError(t, mem.SaveConfig(ctx,
			&repository.DeviceConfigBlob{
				ConfigHash: hash, Content: c.content, ContentSize: len(c.content),
				LineCount: strings.Count(c.content, "\n"), CreatedAt: c.collectedAt,
			},
			&repository.DeviceConfigHistory{
				DeviceURI: c.deviceURI, DeviceName: c.deviceName, SnapshotName: c.snapshotName,
				ConfigHash: hash, CollectedAt: c.collectedAt,
			},
		))
	}
	if len(tc.extraHistories) == 0 {
		return mem
	}
	return &batfishGoldenConfigRepo{MemDeviceConfigRepository: mem, extra: tc.extraHistories}
}
