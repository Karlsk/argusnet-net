package api

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Batfish 导出：把 default 图或者一份具名快照导出成 ZIP。ZIP 里的两个 JSON 在 handlers 包里没有导出类型，
// 下面按 node.json 和 batfish/layer1_topology.json 的文件契约各镜像一份。

// mock 数据与补上去的单挂设备各自的 hostname；新增设备只有一个接口、没有链路，所以不进 layer1 拓扑。
var (
	chainMockHosts = []string{"Router_Core_01", "Router_Edge_01", "Switch_Access_01"}
	// node.json 里的设备按序列号（即 URI）升序，SN12348 排在最后
	chainLiveHosts = []string{"Router_Core_01", "Router_Edge_01", "Switch_Access_01", "Router_Edge_02"}

	chainLayer1Edges = []string{
		"Router_Core_01 GE1/0/1 <-> Router_Edge_01 GE1/0/1",
		"Router_Core_01 GE1/0/2 <-> Router_Edge_01 GE1/0/2",
	}

	// 仓库里没有设备配置，导出的每个 .cfg 都是空文件，摘要也就是空串的 SHA-256。
	chainEmptySHA256 = fmt.Sprintf("%x", sha256.Sum256(nil))
)

type chainBatfishNode struct {
	SchemaVersion int                `json:"schema_version"`
	Scope         string             `json:"scope"`
	Mode          string             `json:"mode"`
	Devices       []chainBatfishHost `json:"devices"`
}

type chainBatfishHost struct {
	Hostname            string `json:"hostname"`
	ConfigPath          string `json:"config_path"`
	SHA256              string `json:"sha256"`
	Encoding            string `json:"encoding"`
	ConfigurationFormat string `json:"configuration_format"`
}

type chainLayer1End struct {
	Hostname      string `json:"hostname"`
	InterfaceName string `json:"interfaceName"`
}

type chainLayer1 struct {
	Edges []struct {
		Node1 chainLayer1End `json:"node1"`
		Node2 chainLayer1End `json:"node2"`
	} `json:"edges"`
}

// edgeKeys 返回 “主机 接口 <-> 主机 接口” 的列表，升序。
func (l chainLayer1) edgeKeys() []string {
	out := make([]string, len(l.Edges))
	for i, e := range l.Edges {
		out[i] = e.Node1.Hostname + " " + e.Node1.InterfaceName +
			" <-> " + e.Node2.Hostname + " " + e.Node2.InterfaceName
	}
	slices.Sort(out)
	return out
}

// requireChainBatfish 断言 resp 是名为 name 的图导出的 Batfish ZIP：
// 响应头正确，条目齐全，node.json 和 layer1 拓扑逐字段正确。
func requireChainBatfish(t *testing.T, resp chainResp, name string, hosts []string) {
	t.Helper()
	require.Equal(t, http.StatusOK, resp.status, string(resp.body))
	require.Equal(t, "application/zip", resp.header.Get("Content-Type"))
	require.True(t, strings.HasPrefix(resp.header.Get("Content-Disposition"),
		`attachment; filename="batfish_`+name+`_`), resp.header.Get("Content-Disposition"))

	files := readChainZip(t, resp)
	wantEntries := []string{"node.json", "batfish/layer1_topology.json"}
	wantDevices := make([]chainBatfishHost, len(hosts))
	for i, host := range hosts {
		wantEntries = append(wantEntries, "configs/"+host+".cfg")
		wantDevices[i] = chainBatfishHost{
			Hostname:            host,
			ConfigPath:          "configs/" + host + ".cfg",
			SHA256:              chainEmptySHA256,
			Encoding:            "utf-8",
			ConfigurationFormat: "huawei_vrp",
		}
		require.Empty(t, files["configs/"+host+".cfg"], host)
	}
	slices.Sort(wantEntries)
	require.Equal(t, wantEntries, slices.Sorted(maps.Keys(files)))

	var node chainBatfishNode
	decodeJSON(t, []byte(files["node.json"]), &node)
	require.Equal(t, chainBatfishNode{
		SchemaVersion: 2, Scope: "network", Mode: "replace", Devices: wantDevices,
	}, node)

	var layer1 chainLayer1
	decodeJSON(t, []byte(files["batfish/layer1_topology.json"]), &layer1)
	require.Equal(t, chainLayer1Edges, layer1.edgeKeys())
}

// readChainZip 解析响应里的 ZIP，返回条目名到内容的映射。
func readChainZip(t *testing.T, resp chainResp) map[string]string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(resp.body), int64(len(resp.body)))
	require.NoError(t, err)
	files := make(map[string]string, len(zr.File))
	for _, f := range zr.File {
		rc, err := f.Open()
		require.NoError(t, err)
		content, err := io.ReadAll(rc)
		require.NoError(t, err)
		require.NoError(t, rc.Close())
		files[f.Name] = string(content)
	}
	return files
}

// TestPGMemoryChains_BatfishExport default 图导出的是当前的全图（含后补的设备），
// 具名快照导出的是快照那一刻的图，两者走的是不同的取图路径。
func TestPGMemoryChains_BatfishExport(t *testing.T) {
	env := newSyncedChainEnv(t)
	env.createSnapshot(t, chainSnap)
	env.attachEdgeDevice(t)

	cases := []struct {
		name  string
		hosts []string
	}{
		{name: "default", hosts: chainLiveHosts},
		{name: chainSnap, hosts: chainMockHosts},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := env.do(t, http.MethodGet, "/api/v1/snapshot/"+tc.name+"/batfish-export", nil)

			requireChainBatfish(t, resp, tc.name, tc.hosts)
		})
	}
}
