package sop_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/config"
	"gitlab.com/pml/network-digital-twin/internal/sop"
)

func TestHTTPClient_ErrorHandling(t *testing.T) {
	// 1. 测试服务禁用时返回明确错误
	cfgDisabled := config.SOPConfig{
		Enabled: false,
	}
	clientDisabled := sop.NewHTTPClient(cfgDisabled)
	req := sop.SOPAnalyzeRequest{
		IncidentID: "inc-test-1",
		Title:      "Test LinkDown Storm",
		PrimaryURI: "interface:pe-01:ge-0-0-1",
	}
	err := clientDisabled.ExecuteAnalyzeStream(context.Background(), req, func(e sop.SOPStreamEvent) {})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "disabled")

	// 2. 测试配置不可达的 BaseURL 时，原样返回网络错误而不是静默掩盖
	cfgUnreachable := config.SOPConfig{
		Enabled:        true,
		BaseURL:        "http://127.0.0.1:54321",
		TimeoutSeconds: 1,
	}
	clientUnreachable := sop.NewHTTPClient(cfgUnreachable)
	err = clientUnreachable.ExecuteAnalyzeStream(context.Background(), req, func(e sop.SOPStreamEvent) {})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "54321")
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
	assert.Len(t, events, 3)

	// 1. 验证提交后派发的 EventTaskSubmitted 事件
	assert.Equal(t, sop.EventTaskSubmitted, events[0].Type)
	assert.Equal(t, "rca_test_task_123", events[0].TaskID)

	// 2. 验证完成的 step 事件
	assert.Equal(t, sop.EventNodeComplete, events[1].Type)
	assert.Contains(t, events[1].Node.Name, "SDN 控制器状态与拓扑探测")
	assert.Equal(t, "获取 BGP NBR 状态: Established", events[1].Node.Summary)

	// 3. 验证最终完成报告
	assert.Equal(t, sop.EventRCAFinished, events[2].Type)
	assert.Equal(t, 98, events[2].Result.Confidence)
	assert.Contains(t, events[2].Result.Description, "两端 BGP 会话处于 Established 状态")
}

func TestHTTPClient_CancelTask(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/xw-rca/task/rca_test_cancel_1/cancel", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"code": 0, "data": {"task_id": "rca_test_cancel_1", "status": "canceled"}, "msg": "任务已成功中途取消"}`))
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

	err := client.CancelTask(context.Background(), "rca_test_cancel_1")
	require.NoError(t, err)
}

func TestHTTPClient_ConcurrentSubWorkflows(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/xw-rca/task/submit", func(w http.ResponseWriter, r *http.Request) {
		resp := sop.XWRCASubmitResponse{
			Code: 0,
			Msg:  "success",
		}
		resp.Data.TaskID = "rca_concurrent_test_1"
		resp.Data.Status = "running"
		resp.Data.StreamURL = "/api/v1/xw-rca/task/rca_concurrent_test_1/stream"
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	})

	mux.HandleFunc("/api/v1/xw-rca/task/rca_concurrent_test_1/stream", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, ok := w.(http.Flusher)
		require.True(t, ok)

		// 阶段一: triage_alert 分诊
		triageStep := map[string]any{
			"event": "step",
			"data": map[string]any{
				"step_id":   "step_1_triage",
				"node_name": "triage_alert",
				"node_type": "llm",
				"status":    "completed",
				"stage":     "triage",
				"output_data": map[string]any{
					"sub_problems": []any{
						map[string]any{"runbook_id": "bgp_peer_down"},
						map[string]any{"runbook_id": "isis_neighbor_down"},
					},
				},
			},
		}
		b1, _ := json.Marshal(triageStep)
		_, _ = w.Write([]byte("data: " + string(b1) + "\n\n"))
		flusher.Flush()

		// 阶段二: 子任务 1 (BGP)
		bgpStep := map[string]any{
			"event": "step",
			"data": map[string]any{
				"step_id":         "step_2_bgp_reflection",
				"node_name":       "reflection_scheduler",
				"node_type":       "llm",
				"status":          "completed",
				"stage":           "diagnosis",
				"sub_workflow_id": "bgp_peer_down_5b43ac35",
				"output_data": map[string]any{
					"thought": "检查对端 BGP 邻居配置与连通性",
				},
			},
		}
		b2, _ := json.Marshal(bgpStep)
		_, _ = w.Write([]byte("data: " + string(b2) + "\n\n"))
		flusher.Flush()

		// 阶段二: 子任务 2 (ISIS) 并发推送
		isisStep := map[string]any{
			"event": "step",
			"data": map[string]any{
				"step_id":         "step_3_isis_reflection",
				"node_name":       "reflection_scheduler",
				"node_type":       "llm",
				"status":          "completed",
				"stage":           "diagnosis",
				"sub_workflow_id": "isis_neighbor_down_2f2cfa17",
				"output_data": map[string]any{
					"thought": "检查 IS-IS 链路开销与 Hello 报文",
				},
			},
		}
		b3, _ := json.Marshal(isisStep)
		_, _ = w.Write([]byte("data: " + string(b3) + "\n\n"))
		flusher.Flush()

		// 阶段三: 全局完成
		res := map[string]any{
			"event": "result",
			"data": map[string]any{
				"task_id":          "rca_concurrent_test_1",
				"final_conclusion": "双子任务诊断完成，已隔离故障端口。",
			},
		}
		b4, _ := json.Marshal(res)
		_, _ = w.Write([]byte("data: " + string(b4) + "\n\n"))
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

	var receivedNodes []*sop.RCASOPNode
	err := client.ExecuteAnalyzeStream(context.Background(), sop.SOPAnalyzeRequest{
		IncidentID: "inc-concurrent",
		PrimaryURI: "device:NJ-SCT-R01",
	}, func(e sop.SOPStreamEvent) {
		if e.Type == sop.EventNodeComplete && e.Node != nil {
			receivedNodes = append(receivedNodes, e.Node)
		}
	})

	require.NoError(t, err)
	require.Len(t, receivedNodes, 3)

	// 验证阶段一 triage
	assert.Equal(t, "", receivedNodes[0].SubWorkflowID)
	assert.Equal(t, "triage", receivedNodes[0].Stage)
	assert.Equal(t, "llm", receivedNodes[0].Category)
	assert.Contains(t, receivedNodes[0].Summary, "2 个并发排障子任务")

	// 验证阶段二 BGP 节点
	assert.Equal(t, "bgp_peer_down_5b43ac35", receivedNodes[1].SubWorkflowID)
	assert.Equal(t, "step-bgp_peer_down_5b43ac35-step_2_bgp_reflection", receivedNodes[1].ID)
	assert.Equal(t, "llm", receivedNodes[1].Category)
	assert.Equal(t, "检查对端 BGP 邻居配置与连通性", receivedNodes[1].Summary)

	// 验证阶段二 ISIS 节点
	assert.Equal(t, "isis_neighbor_down_2f2cfa17", receivedNodes[2].SubWorkflowID)
	assert.Equal(t, "step-isis_neighbor_down_2f2cfa17-step_3_isis_reflection", receivedNodes[2].ID)
	assert.Equal(t, "llm", receivedNodes[2].Category)
	assert.Equal(t, "检查 IS-IS 链路开销与 Hello 报文", receivedNodes[2].Summary)
}

func TestClassifyCategory_StreamingAPI(t *testing.T) {
	tests := []struct {
		name     string
		nodeType string
		nodeName string
		execType string
		mcpTool  string
		expected string
	}{
		{
			name:     "SOP plan node returns plan",
			nodeType: "plan",
			nodeName: "sop_plan",
			expected: "plan",
		},
		{
			name:     "LLM triage alert returns llm",
			nodeType: "llm",
			nodeName: "triage_alert",
			expected: "llm",
		},
		{
			name:     "MCP execute device cli returns mcp",
			nodeType: "mcp",
			nodeName: "execute_device_cli",
			execType: "cli",
			mcpTool:  "sdn_run_command",
			expected: "mcp",
		},
		{
			name:     "MCP protocol probe returns mcp",
			nodeType: "mcp",
			nodeName: "check_bgp_neighbor",
			mcpTool:  "sdn_bgp_nbr",
			expected: "mcp",
		},
		{
			name:     "MCP config change check returns mcp",
			nodeType: "mcp",
			nodeName: "query_config_diff",
			mcpTool:  "get_config_diff",
			expected: "mcp",
		},
		{
			name:     "Python metric check returns python",
			nodeType: "python",
			nodeName: "calculate_crc_error_rate",
			expected: "python",
		},
		{
			name:     "LLM reflection scheduler returns llm",
			nodeType: "llm",
			nodeName: "reflection_scheduler",
			expected: "llm",
		},
		{
			name:     "LLM aggregate summary returns llm",
			nodeType: "llm",
			nodeName: "aggregate_summary",
			expected: "llm",
		},
		{
			name:     "System task start returns system",
			nodeType: "system",
			nodeName: "task_start",
			expected: "system",
		},
		{
			name:     "Cancel node returns cancel",
			nodeType: "cancel",
			nodeName: "cancel",
			expected: "cancel",
		},
		{
			name:     "Workflow container returns workflow",
			nodeType: "workflow",
			nodeName: "sub_flow_1",
			expected: "workflow",
		},
		{
			name:     "Fallback to execType when nodeType is empty",
			nodeType: "",
			nodeName: "unknown",
			execType: "cli",
			expected: "cli",
		},
		{
			name:     "Fallback to system when all empty",
			nodeType: "",
			nodeName: "",
			expected: "system",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			actual := sop.ClassifyCategory(tt.nodeType, tt.nodeName, tt.execType, tt.mcpTool)
			assert.Equal(t, tt.expected, actual)
		})
	}
}


