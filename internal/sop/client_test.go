package sop_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/alert"
	"gitlab.com/pml/network-digital-twin/internal/config"
	"gitlab.com/pml/network-digital-twin/internal/sop"
)

func TestHTTPClient_LocalFallback(t *testing.T) {
	// 配置不可达的 BaseURL，验证自动 fallback 到本地确定性 SOP 引擎
	cfg := config.SOPConfig{
		Enabled:        true,
		BaseURL:        "http://127.0.0.1:54321",
		TimeoutSeconds: 1,
	}
	client := sop.NewHTTPClient(cfg)

	req := sop.SOPAnalyzeRequest{
		IncidentID:   "inc-test-1",
		Title:        "Test LinkDown Storm",
		Severity:     "critical",
		PrimaryURI:   "interface:pe-01:ge-0-0-1",
		AffectedURIs: []string{"interface:pe-01:ge-0-0-1", "device:pe-01"},
		Alerts: []*alert.NormalizedAlert{
			{
				Name:      "LinkDown",
				EntityURI: "interface:pe-01:ge-0-0-1",
			},
		},
	}

	var events []sop.SOPStreamEvent
	err := client.ExecuteAnalyzeStream(context.Background(), req, func(e sop.SOPStreamEvent) {
		events = append(events, e)
	})

	require.NoError(t, err)
	assert.NotEmpty(t, events)

	var hasFinish bool
	for _, e := range events {
		if e.Type == sop.EventRCAFinished {
			hasFinish = true
			assert.NotNil(t, e.Result)
			assert.Equal(t, "interface:pe-01:ge-0-0-1", e.Result.RootCauseURI)
			assert.Equal(t, 96, e.Result.Confidence)
		}
	}
	assert.True(t, hasFinish)
}

func TestHTTPClient_RemoteXWRCA(t *testing.T) {
	// 模拟符合第三方 xw-rca 规范的 HTTP 服务：
	// 1. POST /api/v1/xw-rca/task/submit
	// 2. GET /api/v1/xw-rca/task/{id}/stream
	mux := http.NewServeMux()

	mux.HandleFunc("/api/v1/xw-rca/task/submit", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		var submitReq sop.XWRCASubmitRequest
		_ = json.NewDecoder(r.Body).Decode(&submitReq)
		assert.Equal(t, "nightgate_analysis", submitReq.WorkflowID)

		resp := sop.XWRCASubmitResponse{
			Code: 0,
			Msg:  "success",
		}
		resp.Data.TaskID = "rca_test_task_123"
		resp.Data.WorkflowID = submitReq.WorkflowID
		resp.Data.Status = "running"
		resp.Data.StreamURL = "/api/v1/xw-rca/task/rca_test_task_123/stream"
		resp.Data.StatusURL = "/api/v1/xw-rca/task/rca_test_task_123/status"

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	})

	mux.HandleFunc("/api/v1/xw-rca/task/rca_test_task_123/stream", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, ok := w.(http.Flusher)
		require.True(t, ok)

		// 1. step 1: controller_work
		step1 := map[string]any{
			"event": "step",
			"data": map[string]any{
				"node_name":   "controller_work",
				"node_type":   "controller_work",
				"exec_type":   "mcp",
				"mcp_tool":    "sdn_bgp_nbr",
				"elapsed_ms":  1200,
				"step_result": "获取 BGP NBR 状态: Established",
			},
		}
		d1, _ := json.Marshal(step1)
		_, _ = w.Write([]byte("data: " + string(d1) + "\n\n"))
		flusher.Flush()

		// 2. result: final_conclusion
		res := map[string]any{
			"event": "result",
			"data": map[string]any{
				"task_id":          "rca_test_task_123",
				"final_conclusion": "两端 BGP 会话处于 Established 状态，网络链路已恢复正常。",
				"total_circles":    1,
			},
		}
		d2, _ := json.Marshal(res)
		_, _ = w.Write([]byte("data: " + string(d2) + "\n\n"))
		flusher.Flush()
	})

	server := httptest.NewServer(mux)
	defer server.Close()

	cfg := config.SOPConfig{
		Enabled:        true,
		BaseURL:        server.URL,
		WorkflowID:     "nightgate_analysis",
		TimeoutSeconds: 5,
	}
	client := sop.NewHTTPClient(cfg)

	var events []sop.SOPStreamEvent
	err := client.ExecuteAnalyzeStream(context.Background(), sop.SOPAnalyzeRequest{
		IncidentID: "inc-remote-test",
		PrimaryURI: "device:NJ-SCT-R01",
	}, func(e sop.SOPStreamEvent) {
		events = append(events, e)
	})

	require.NoError(t, err)
	assert.Len(t, events, 2)

	assert.Equal(t, sop.EventNodeComplete, events[0].Type)
	assert.Contains(t, events[0].Node.Name, "SDN 控制器状态与拓扑探测")
	assert.Equal(t, "获取 BGP NBR 状态: Established", events[0].Node.Summary)

	assert.Equal(t, sop.EventRCAFinished, events[1].Type)
	assert.Equal(t, 98, events[1].Result.Confidence)
	assert.Contains(t, events[1].Result.Description, "两端 BGP 会话处于 Established 状态")
}
