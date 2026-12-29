package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/api/response"
	"gitlab.com/pml/network-digital-twin/internal/engine"
)

// 爆炸半径：GET /api/v1/topology/blast-radius 在 default 图或具名快照上的结果，
// 以及四条读链路在图写锁被占用时的行为。

const (
	// chainBlockWindow 是持写锁期间观察读请求的时间，chainPollInterval 是轮询间隔，
	// chainBlastRepeats 是同一个爆炸半径请求重复的次数。
	chainBlockWindow  = 300 * time.Millisecond
	chainPollInterval = 10 * time.Millisecond
	chainBlastRepeats = 20
)

// 引擎的 SPOF 提示文案没有导出，这里按接口契约原样写一遍：接口返回的就是这几句。
const (
	chainSpofDegraded = "设备 %s 失去主上行，当前剩余上行数仅为 1 条，存在单点故障 (SPOF) 风险"
	chainSpofIsolated = "设备 %s 已失去与故障源相连的全部链路，当前剩余可用链路为 0 条，将完全失联 (SPOF)"
)

func spofDegraded(uri string) string { return fmt.Sprintf(chainSpofDegraded, uri) }

func spofIsolated(uri string) string { return fmt.Sprintf(chainSpofIsolated, uri) }

// chainBlastWant 是一份爆炸半径结果里逐字段钉住的部分。affected 和 rels 是两个扁平列表的长度。
type chainBlastWant struct {
	maxDepth int
	level    string
	score    int
	summary  engine.ImpactSummary
	// spof 是 SPOF 告警按输出顺序（告警里的设备 URI 升序）排好的全文。
	spof     []string
	affected int
	rels     int
}

var (
	// chainBlastMock 是 mock 图上从 chainSource 出发、深度 2 的结果：
	// 两跳之内两台设备，各自只剩一条上行，所以是两条“退化”提示。
	chainBlastMock = chainBlastWant{
		maxDepth: 2, level: "MEDIUM", score: 40,
		summary:  engine.ImpactSummary{TotalDevices: 2, TotalInterfaces: 8, TotalLinks: 2, TotalProtocols: 2},
		spof:     []string{spofDegraded("device:SN12346"), spofDegraded("device:SN12347")},
		affected: 14, rels: 14,
	}

	// chainBlastLive 是补上单挂的 SN12348 之后同一查询的结果：
	// 多一台设备和一个接口，多一条“失联”提示（它只剩 0 条上行），级别随之升到 HIGH。
	chainBlastLive = chainBlastWant{
		maxDepth: 2, level: "HIGH", score: 55,
		summary: engine.ImpactSummary{TotalDevices: 3, TotalInterfaces: 9, TotalLinks: 2, TotalProtocols: 2},
		spof: []string{
			spofDegraded("device:SN12346"), spofDegraded("device:SN12347"), spofIsolated("device:SN12348"),
		},
		affected: 16, rels: 16,
	}
)

func pinChainBlast(t *testing.T, res engine.ImpactResult, want chainBlastWant) {
	t.Helper()
	require.Equal(t, chainSource, res.SourceNode)
	require.Equal(t, "Device", res.SourceLabel)
	require.Equal(t, want.maxDepth, res.MaxDepth)
	require.Equal(t, want.level, res.BlastRadiusLevel)
	require.Equal(t, want.score, res.RiskScore)
	require.Equal(t, want.summary, res.Summary)
	// 告警按输出顺序逐字比较，不先排序。
	require.Equal(t, want.spof, res.SPOFRisks)
	require.Len(t, res.AffectedNodes, want.affected)
	require.Len(t, res.AffectedRels, want.rels)
}

func (e *chainEnv) blast(t *testing.T, query string) (json.RawMessage, engine.ImpactResult) {
	t.Helper()
	data := requireOK(t, e.do(t, http.MethodGet, "/api/v1/topology/blast-radius?"+query, nil), http.StatusOK)
	var res engine.ImpactResult
	decodeJSON(t, data, &res)
	return data, res
}

// engineJSON 在进程内持读锁做同样的分析并序列化。引擎的各个列表按固定顺序输出，
// 所以它的 JSON 应当和接口返回的 data 逐字节相同，用它核对路由层原样返回了引擎的结果。
func (e *chainEnv) engineJSON(t *testing.T, db string, depth int) string {
	t.Helper()
	e.lock.RLock()
	defer e.lock.RUnlock()
	res, err := engine.NewImpactEngine(e.gdb).AnalyzeWithDB(context.Background(), db, chainSource, depth)
	require.NoError(t, err)
	raw, err := json.Marshal(res)
	require.NoError(t, err)
	return string(raw)
}

func TestPGMemoryChains_BlastRadius(t *testing.T) {
	t.Run("default 图的响应与直接调用引擎的结果逐字节相同", func(t *testing.T) {
		env := newSyncedChainEnv(t)

		raw, res := env.blast(t, "uri="+chainSource+"&depth=2")

		pinChainBlast(t, res, chainBlastMock)
		require.Equal(t, env.engineJSON(t, "default", 2), string(raw))
	})

	t.Run("depth 缺省为 3，超过 5 按 5", func(t *testing.T) {
		env := newSyncedChainEnv(t)

		_, res := env.blast(t, "uri="+chainSource)
		require.Equal(t, 3, res.MaxDepth)
		require.Equal(t, 19, len(res.AffectedNodes))

		_, res = env.blast(t, "uri="+chainSource+"&depth=9")
		require.Equal(t, 5, res.MaxDepth)
	})

	// 同一个请求重复多次，响应必须逐字节相同：结果里的列表是从 map 里收集的，
	// 接口返回之前不排好序的话，每次的元素顺序都可能不同。
	t.Run("同一请求重复 20 次，响应逐字节相同", func(t *testing.T) {
		env := newSyncedChainEnv(t)
		env.attachEdgeDevice(t)

		first, _ := env.blast(t, "uri="+chainSource+"&depth=3")
		for range chainBlastRepeats {
			raw, _ := env.blast(t, "uri="+chainSource+"&depth=3")
			require.Equal(t, string(first), string(raw))
		}
	})

	t.Run("snapshot 参数评估的是快照库", func(t *testing.T) {
		env := newSyncedChainEnv(t)
		env.createSnapshot(t, chainSnap)
		beforeRaw, _ := env.blast(t, "uri="+chainSource+"&depth=2")
		env.attachEdgeDevice(t)

		snapRaw, snapRes := env.blast(t, "uri="+chainSource+"&depth=2&snapshot="+chainSnap)
		liveRaw, liveRes := env.blast(t, "uri="+chainSource+"&depth=2")

		require.Equal(t, string(beforeRaw), string(snapRaw), "快照里还是补设备之前的状态")
		pinChainBlast(t, snapRes, chainBlastMock)
		require.Equal(t, env.engineJSON(t, chainSnap, 2), string(snapRaw))

		pinChainBlast(t, liveRes, chainBlastLive)
		require.Equal(t, env.engineJSON(t, "default", 2), string(liveRaw))
	})

	t.Run("缺 uri 返回 400", func(t *testing.T) {
		env := newSyncedChainEnv(t)

		requireFail(t, env.do(t, http.MethodGet, "/api/v1/topology/blast-radius", nil),
			http.StatusBadRequest, response.CodeBadRequest, "uri query param is required")
	})

	t.Run("未知节点返回 404，提示里带着节点和所在的库", func(t *testing.T) {
		env := newSyncedChainEnv(t)
		env.createSnapshot(t, chainSnap)

		got := requireFail(t, env.do(t, http.MethodGet, "/api/v1/topology/blast-radius?uri=device:NOPE", nil),
			http.StatusNotFound, response.CodeNotFound)
		require.Equal(t, `evaluate blast radius for "device:NOPE": engine: source node not found: "device:NOPE" in db "default"`,
			got.Message)

		got = requireFail(t, env.do(t, http.MethodGet,
			"/api/v1/topology/blast-radius?uri=device:NOPE&snapshot="+chainSnap, nil),
			http.StatusNotFound, response.CodeNotFound)
		require.Contains(t, got.Message, `in db "chain-snap"`)
	})
}

// ─── 读链路受图写锁约束 ────────────────────────────────────────────────────────

// requireAllPending 断言 window 之内没有任何请求返回。
func requireAllPending(t *testing.T, names []string, done []<-chan chainResp) {
	t.Helper()
	deadline := time.Now().Add(chainBlockWindow)
	for time.Now().Before(deadline) {
		for i, ch := range done {
			select {
			case resp := <-ch:
				t.Fatalf("%s finished while a writer held the graph write lock: status %d %s",
					names[i], resp.status, chainBodyPreview(resp))
			default:
			}
		}
		time.Sleep(chainPollInterval)
	}
}

// chainBodyPreview 只保留响应体开头的一小段；ZIP 这类二进制内容只报告长度。
func chainBodyPreview(resp chainResp) string {
	const maxShown = 160
	head := resp.body
	if len(head) > maxShown {
		head = head[:maxShown]
	}
	if !utf8.Valid(head) {
		return fmt.Sprintf("<binary body, %d bytes>", len(resp.body))
	}
	if len(resp.body) > maxShown {
		return fmt.Sprintf("<%d bytes> %s", len(resp.body), head)
	}
	return string(head)
}

// TestPGMemoryChains_ReadPathsWaitForWriter 别的写操作（FullSync 发布、快照加载、淘汰等）持有图写锁期间，
// 四条读链路都只能等；写锁放开后各自返回正确结果。
func TestPGMemoryChains_ReadPathsWaitForWriter(t *testing.T) {
	env := newSyncedChainEnv(t)
	env.createSnapshot(t, chainSnap)
	env.attachEdgeDevice(t)

	reads := []struct {
		name  string
		path  string
		check func(t *testing.T, resp chainResp)
	}{
		{
			name: "topology",
			path: "/api/v1/topology?label=Device",
			check: func(t *testing.T, resp chainResp) {
				var page chainTopology
				decodeJSON(t, requireOK(t, resp, http.StatusOK), &page)
				require.Equal(t, chainLiveDevices, page.uris())
			},
		},
		{
			name: "topology snapshot",
			path: "/api/v1/topology?label=Device&snapshot=" + chainSnap,
			check: func(t *testing.T, resp chainResp) {
				var page chainTopology
				decodeJSON(t, requireOK(t, resp, http.StatusOK), &page)
				require.Equal(t, chainMockDevices, page.uris())
			},
		},
		{
			name: "blast radius",
			path: "/api/v1/topology/blast-radius?uri=" + chainSource + "&depth=2",
			check: func(t *testing.T, resp chainResp) {
				var res engine.ImpactResult
				decodeJSON(t, requireOK(t, resp, http.StatusOK), &res)
				pinChainBlast(t, res, chainBlastLive)
			},
		},
		{
			name: "batfish",
			path: "/api/v1/snapshot/default/batfish-export",
			check: func(t *testing.T, resp chainResp) {
				requireChainBatfish(t, resp, "default", chainLiveHosts)
			},
		},
	}
	names := make([]string, len(reads))
	for i, r := range reads {
		names[i] = r.name
	}

	unlock := env.holdWrite(t)
	done := make([]<-chan chainResp, len(reads))
	for i, r := range reads {
		done[i] = env.start(http.MethodGet, r.path, nil)
	}
	requireAllPending(t, names, done)

	unlock()
	for i, r := range reads {
		select {
		case resp := <-done[i]:
			r.check(t, resp)
		case <-time.After(chainClientWait):
			t.Fatalf("%s did not return after the writer released the graph write lock", r.name)
		}
	}
}
