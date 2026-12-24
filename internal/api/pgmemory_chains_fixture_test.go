package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/api/middleware"
	"gitlab.com/pml/network-digital-twin/internal/api/response"
	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/connector"
	"gitlab.com/pml/network-digital-twin/internal/connector/mock"
	"gitlab.com/pml/network-digital-twin/internal/events"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/normalizer"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/schema"
	"gitlab.com/pml/network-digital-twin/internal/service"
	"gitlab.com/pml/network-digital-twin/internal/snapshot"
)

// 07-3 路由级回归用的进程内环境：真实的 Server（完整中间件链 + RegisterRoutes）、真实的 Service
// 和默认的 PGMemoryGraph 驱动，只把外部系统换成替身——图不带连接池，数据用 testdata/mock_netbox 的 mock 连接器。
// 整个环境不创建 Neo4j 客户端，也不占用 7687 端口。

const (
	chainConnector = "chain-mock"
	chainBusBuffer = 20
	chainMaxActive = 5

	// chainClientWait 是单个请求的总时限，超过它说明请求卡死了。
	chainClientWait = 10 * time.Second

	// chainRetryWait 和 chainRetryPoll 是被进程级共享限流器拒绝（429）时的最长重试时间和重试间隔。
	chainRetryWait = 5 * time.Second
	chainRetryPoll = 20 * time.Millisecond

	// chainAddedDevice 按 mock 数据里 SN12346 的接法单挂到 chainSource 上，用来拉开 default 和快照的差距。
	chainSource         = "device:SN12345"
	chainAddedDevice    = "device:SN12348"
	chainAddedInterface = "iface:SN12348_GE1/0/1"
)

var chainEntityTypes = []string{"Device", "Interface", "ISIS", "Link", "Network_Slice"}

// chainEnv 是装配好的链路环境。
type chainEnv struct {
	ts     *httptest.Server
	client *http.Client
	gdb    graph.GraphDB
	lock   *snapshot.GraphLock
}

// newChainEnv 装配环境：mock 连接器同步一次之后图里是 3 台设备、12 个接口、3 个 ISIS、2 条链路和 1 个切片。
func newChainEnv(t *testing.T) *chainEnv {
	t.Helper()
	silenceChainLog(t)

	// 熔断器是进程级共享的：先复位，免得别的用例留下的打开状态让这里的请求直接 503
	middleware.SharedCB.Reset()
	t.Cleanup(middleware.SharedCB.Reset)

	gdb, err := graph.NewPGMemoryGraph(context.Background(), nil, 0)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, gdb.Close()) })

	lock := snapshot.NewGraphLock()
	snapMgr := snapshot.NewSnapshotManager(gdb, lock, t.TempDir(), chainMaxActive,
		snapshot.WithSnapshotRepository(repository.NewMemSnapshotRepository()))

	reg := schema.NewSchemaRegistry()
	require.NoError(t, reg.Load(filepath.Join("..", "..", "ontology")))
	connReg := connector.NewConnectorRegistry()
	connReg.Register(mock.NewMockConnector(chainConnector,
		filepath.Join("..", "..", "testdata", "mock_netbox"), chainEntityTypes))
	asm := assembler.NewGraphAssembler(reg)
	pub, con := events.NewChannelEventBus(chainBusBuffer)

	srv := NewServer()
	srv.RegisterRoutes(&HandlerDeps{
		SyncSvc:     service.NewSyncService(connReg, normalizer.NewNormalizer(reg), asm, gdb, lock, pub, con),
		SnapshotSvc: service.NewSnapshotService(snapMgr),
		AnalysisSvc: service.NewAnalysisService(gdb, lock, service.WithAnalysisSnapshotManager(snapMgr)),
		// Batfish 导出在 handler 里直接取图、快照管理器和图锁
		GraphDB:          gdb,
		SnapMgr:          snapMgr,
		GraphLock:        lock,
		DeviceConfigRepo: repository.NewMemDeviceConfigRepository(),
	})
	ts := httptest.NewServer(srv.Engine())
	t.Cleanup(ts.Close)

	client := *ts.Client()
	client.Timeout = chainClientWait
	return &chainEnv{ts: ts, client: &client, gdb: gdb, lock: lock}
}

// silenceChainLog 丢弃路由链的请求日志和 Service 的完成日志：它们每个请求一行，这里只关心断言。
func silenceChainLog(t *testing.T) {
	t.Helper()
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
}

// holdWrite 持有图写锁直到调用返回的函数，模拟一次还在进行中的写操作；用例提前失败时由 Cleanup 释放。
func (e *chainEnv) holdWrite(t *testing.T) (unlock func()) {
	t.Helper()
	var once sync.Once
	e.lock.Lock()
	t.Cleanup(func() { once.Do(e.lock.Unlock) })
	return func() { once.Do(e.lock.Unlock) }
}

// attachEdgeDevice 往 default 图里补一台单挂设备，写法与手工设备写图相同：持图写锁调用 Upsert。
func (e *chainEnv) attachEdgeDevice(t *testing.T) {
	t.Helper()
	nodes, rels := chainEdgeDevice()
	unlock := e.holdWrite(t)
	defer unlock()
	require.NoError(t, e.gdb.Upsert(context.Background(), "default", nodes, rels))
}

// chainEdgeDevice 是新增的单挂设备：一台设备、一个接口、HAS_INTERFACE 和一条指向上行的 CONNECTS_TO。
// 标签和属性字段沿用 mock 数据经管线归一化之后的形态。
func chainEdgeDevice() ([]assembler.Node, []assembler.Relation) {
	nodes := []assembler.Node{
		{
			Labels: []string{"Resource", "Device"},
			URI:    chainAddedDevice,
			Props: map[string]any{
				"serial_number": "SN12348", "hostname": "Router_Edge_02", "vendor": "Huawei", "model": "NE20E",
				"management_ip": "10.0.0.4", "status": "Up", "device_type": "Edge",
			},
		},
		{
			Labels: []string{"Resource", "Interface"},
			URI:    chainAddedInterface,
			Props:  map[string]any{"device_serial": "SN12348", "if_name": "GE1/0/1", "status": "Up", "bandwidth": 10000},
		},
	}
	rels := []assembler.Relation{
		{Type: "HAS_INTERFACE", From: chainAddedDevice, To: chainAddedInterface, FromLabel: "Device", ToLabel: "Interface"},
		{Type: "CONNECTS_TO", From: chainAddedDevice, To: chainSource, FromLabel: "Device", ToLabel: "Device"},
	}
	return nodes, rels
}

// ─── HTTP ──────────────────────────────────────────────────────────────────────

// chainResp 是一次 HTTP 调用的原始结果。
type chainResp struct {
	status int
	header http.Header
	body   []byte
}

// do 同步发一次请求。
func (e *chainEnv) do(t *testing.T, method, path string, body []byte) chainResp {
	t.Helper()
	resp, err := e.send(method, path, body)
	require.NoError(t, err)
	return resp
}

// start 在新协程里发请求，结果经通道返回，用来观察请求卡在哪里。
func (e *chainEnv) start(method, path string, body []byte) <-chan chainResp {
	done := make(chan chainResp, 1)
	go func() {
		resp, err := e.send(method, path, body)
		if err != nil {
			resp = chainResp{status: -1, body: []byte(err.Error())}
		}
		done <- resp
	}()
	return done
}

// send 发请求并读回响应体，读完即关闭。协程里不能断言，错误一律放进返回值交给调用方。
func (e *chainEnv) send(method, path string, body []byte) (chainResp, error) {
	deadline := time.Now().Add(chainRetryWait)
	for {
		resp, err := e.sendOnce(method, path, body)
		if err != nil {
			return chainResp{}, err
		}
		// 限流器是进程级共享的（默认 100 req/s），令牌可能被别的用例用光。429 时 handler 还没有执行，重发是安全的。
		if resp.status != http.StatusTooManyRequests || time.Now().After(deadline) {
			return resp, nil
		}
		time.Sleep(chainRetryPoll)
	}
}

func (e *chainEnv) sendOnce(method, path string, body []byte) (chainResp, error) {
	req, err := http.NewRequest(method, e.ts.URL+path, bytes.NewReader(body))
	if err != nil {
		return chainResp{}, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := e.client.Do(req)
	if err != nil {
		return chainResp{}, err
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return chainResp{}, err
	}
	if err := resp.Body.Close(); err != nil {
		return chainResp{}, err
	}
	return chainResp{status: resp.StatusCode, header: resp.Header, body: raw}, nil
}

// ─── JSON ──────────────────────────────────────────────────────────────────────

// chainEnvelope 是 response.Response 的 JSON 形态，data 留成原始 JSON 以便按需再解析。
type chainEnvelope struct {
	Code    response.ErrorCode `json:"code"`
	Message string             `json:"message"`
	Data    json.RawMessage    `json:"data"`
}

// requireOK 断言响应是成功信封（HTTP 状态、业务码 0、带 data）并返回 data。
func requireOK(t *testing.T, resp chainResp, wantStatus int) json.RawMessage {
	t.Helper()
	require.Equal(t, wantStatus, resp.status, string(resp.body))
	var env chainEnvelope
	require.NoError(t, json.Unmarshal(resp.body, &env), string(resp.body))
	require.Equal(t, response.CodeSuccess, env.Code, string(resp.body))
	require.NotEmpty(t, env.Data, string(resp.body))
	return env.Data
}

// requireFail 断言响应是失败信封：HTTP 状态、6 位业务码、不带 data，并返回信封供调用方继续检查。
// 传了 wantMsg 时同时断言提示信息逐字相等。
func requireFail(t *testing.T, resp chainResp, wantStatus int, wantCode response.ErrorCode, wantMsg ...string) chainEnvelope {
	t.Helper()
	require.Equal(t, wantStatus, resp.status, string(resp.body))
	var env chainEnvelope
	require.NoError(t, json.Unmarshal(resp.body, &env), string(resp.body))
	require.Equal(t, wantCode, env.Code, string(resp.body))
	if len(wantMsg) > 0 {
		require.Equal(t, wantMsg[0], env.Message)
	}
	require.Empty(t, env.Data, string(resp.body))
	return env
}

// decodeJSON 把 JSON 文本解析进 out。
func decodeJSON(t *testing.T, raw []byte, out any) {
	t.Helper()
	require.NoError(t, json.Unmarshal(raw, out), string(raw))
}

// canonicalJSON 返回 JSON 的规范化文本：对象键有序，数组按元素内容排序。
// 爆炸半径里有从 map 展开的列表，元素顺序每次都可能不同，而接口语义上这些列表是无序的。
func canonicalJSON(t *testing.T, raw []byte) string {
	t.Helper()
	var value any
	decodeJSON(t, raw, &value)
	sorted, err := sortJSONArray(value)
	require.NoError(t, err)
	text, err := json.Marshal(sorted)
	require.NoError(t, err)
	return string(text)
}

// sortJSONArray 递归地给 JSON 数组元素排序，返回新值，不改动入参。
func sortJSONArray(value any) (any, error) {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, elem := range v {
			sorted, err := sortJSONArray(elem)
			if err != nil {
				return nil, err
			}
			out[key] = sorted
		}
		return out, nil
	case []any:
		type keyed struct {
			key   string
			value any
		}
		items := make([]keyed, 0, len(v))
		for _, elem := range v {
			sorted, err := sortJSONArray(elem)
			if err != nil {
				return nil, err
			}
			text, err := json.Marshal(sorted)
			if err != nil {
				return nil, err
			}
			items = append(items, keyed{key: string(text), value: sorted})
		}
		slices.SortFunc(items, func(a, b keyed) int { return strings.Compare(a.key, b.key) })
		out := make([]any, len(items))
		for i, item := range items {
			out[i] = item.value
		}
		return out, nil
	default:
		return value, nil
	}
}
