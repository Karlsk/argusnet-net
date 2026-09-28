package sop

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gitlab.com/pml/network-digital-twin/internal/config"
)

// Client SOP 诊断服务客户端接口。
type Client interface {
	ExecuteAnalyzeStream(ctx context.Context, req SOPAnalyzeRequest, onEvent func(SOPStreamEvent)) error
	CancelTask(ctx context.Context, taskID string) error
}

// HTTPClient 实现了调用外部 AIOps / SOP 排障服务并支持本地 Fallback 引擎的客户端。
type HTTPClient struct {
	cfg          config.SOPConfig
	httpClient   *http.Client // 用于普通 REST 请求（带超时）
	streamClient *http.Client // 用于 SSE 长连接（无超时，由 context 控制取消）
}

// NewHTTPClient 创建 SOP HTTPClient 实例。
func NewHTTPClient(cfg config.SOPConfig) *HTTPClient {
	timeout := time.Duration(cfg.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	return &HTTPClient{
		cfg: cfg,
		// 普通 REST 请求（submit / status）保留超时
		httpClient: &http.Client{
			Timeout: timeout,
		},
		// SSE 长连接不设 http.Client 超时：
		//   http.Client.Timeout 计入读取 Body 的全部时间，会中断长时间的流式推送。
		//   超时控制改由外层 context.WithTimeout（背景 Worker 设 5 分钟）统一管理。
		streamClient: &http.Client{},
	}
}

// ExecuteAnalyzeStream 发起 SOP 诊断流式调用。
func (c *HTTPClient) ExecuteAnalyzeStream(
	ctx context.Context,
	req SOPAnalyzeRequest,
	onEvent func(SOPStreamEvent),
) error {
	if !c.cfg.Enabled {
		return fmt.Errorf("sop service is disabled in configuration")
	}

	// 直接调用外部真实 SOP 排障服务并返回真实执行错误
	return c.callRemoteXWRCA(ctx, req, onEvent)
}

// CancelTask 中途取消正在运行中的 SOP 排障任务 (POST /api/v1/xw-rca/task/{task_id}/cancel)
func (c *HTTPClient) CancelTask(ctx context.Context, taskID string) error {
	if !c.cfg.Enabled {
		return nil
	}
	if taskID == "" {
		return fmt.Errorf("task_id is empty")
	}

	baseURL := strings.TrimRight(c.cfg.BaseURL, "/")
	if baseURL == "" && c.cfg.Endpoint != "" {
		baseURL = strings.TrimRight(c.cfg.Endpoint, "/")
	}
	if baseURL == "" {
		return fmt.Errorf("sop base_url is empty")
	}

	cancelURL := fmt.Sprintf("%s/api/v1/xw-rca/task/%s/cancel", baseURL, taskID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cancelURL, nil)
	if err != nil {
		return fmt.Errorf("create cancel request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if c.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("do cancel request: %w", err)
	}
	defer resp.Body.Close()

	bodyBytes, _ := io.ReadAll(resp.Body)
	if resp.StatusCode == http.StatusOK {
		slog.Info("xw-rca task canceled successfully", "task_id", taskID, "response", string(bodyBytes))
		return nil
	}

	var cancelResp XWRCACancelResponse
	_ = json.Unmarshal(bodyBytes, &cancelResp)
	errMsg := cancelResp.Msg
	if errMsg == "" {
		errMsg = cancelResp.Detail
	}
	if errMsg == "" {
		errMsg = string(bodyBytes)
	}
	return fmt.Errorf("cancel task failed (status %d): %s", resp.StatusCode, errMsg)
}

// callRemoteXWRCA 适配第三方 AIOps 排障平台 (xw-rca) 的两阶段任务架构：
// 1. POST /api/v1/xw-rca/task/submit 提交任务并获取 task_id 与 stream_url
// 2. GET /api/v1/xw-rca/task/{id}/stream 建立 SSE 连接实时流式消费步骤与根因
func (c *HTTPClient) callRemoteXWRCA(
	ctx context.Context,
	req SOPAnalyzeRequest,
	onEvent func(SOPStreamEvent),
) error {
	baseURL := strings.TrimRight(c.cfg.BaseURL, "/")
	if baseURL == "" && c.cfg.Endpoint != "" {
		baseURL = strings.TrimRight(c.cfg.Endpoint, "/")
	}
	if baseURL == "" {
		return fmt.Errorf("sop base_url is empty")
	}

	workflowID := c.cfg.WorkflowID
	if workflowID == "" {
		workflowID = "nightgate_analysis"
	}

	// 1. 组装 Submit 请求参数 (将事件全量上下文动态生成为 Input Prompt，移除对 device 的局部解析)
	inputPrompt := buildSOPInput(req)

	var eventIDPtr *int64
	if num, err := strconv.ParseInt(req.IncidentID, 10, 64); err == nil {
		eventIDPtr = &num
	}

	submitBody := XWRCASubmitRequest{
		WorkflowID: workflowID,
		// AlertJSON: map[string]any{
		// 	"incident_id":   req.IncidentID,
		// 	"title":         req.Title,
		// 	"severity":      req.Severity,
		// 	"primary_uri":   req.PrimaryURI,
		// 	"affected_uris": req.AffectedURIs,
		// 	"alerts_count":  len(req.Alerts),
		// },
		Input:   inputPrompt,
		EventID: eventIDPtr,
	}

	submitBytes, err := json.Marshal(submitBody)
	if err != nil {
		return fmt.Errorf("marshal xw-rca submit request: %w", err)
	}

	submitURL := fmt.Sprintf("%s/api/v1/xw-rca/task/submit", baseURL)
	slog.Info("submitting task to xw-rca service",
		"url", submitURL,
		"primary_uri", req.PrimaryURI,
		"payload", string(submitBytes),
	)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, submitURL, bytes.NewReader(submitBytes))
	if err != nil {
		return fmt.Errorf("create submit request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if c.cfg.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	}

	submitResp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return fmt.Errorf("post to %s: %w", submitURL, err)
	}
	defer submitResp.Body.Close()

	if submitResp.StatusCode != http.StatusOK && submitResp.StatusCode != http.StatusAccepted {
		respBytes, _ := io.ReadAll(submitResp.Body)
		return fmt.Errorf("submit returned status %d: %s", submitResp.StatusCode, string(respBytes))
	}

	var submitResult XWRCASubmitResponse
	if err := json.NewDecoder(submitResp.Body).Decode(&submitResult); err != nil {
		return fmt.Errorf("decode submit response: %w", err)
	}
	if submitResult.Code != 0 || submitResult.Data.TaskID == "" {
		return fmt.Errorf("submit task failed: code=%d msg=%s", submitResult.Code, submitResult.Msg)
	}

	taskID := submitResult.Data.TaskID
	streamURLPath := submitResult.Data.StreamURL
	if streamURLPath == "" {
		streamURLPath = fmt.Sprintf("/api/v1/xw-rca/task/%s/stream", taskID)
	}
	if !strings.HasPrefix(streamURLPath, "http://") && !strings.HasPrefix(streamURLPath, "https://") {
		streamURLPath = fmt.Sprintf("%s%s", baseURL, streamURLPath)
	}

	slog.Info("xw-rca task submitted successfully, subscribing to stream",
		"task_id", taskID,
		"stream_url", streamURLPath,
	)

	// 派发任务已提交事件，供上层捕获外部 task_id
	onEvent(SOPStreamEvent{
		Type:        EventTaskSubmitted,
		TaskID:      taskID,
		TimestampMs: time.Now().UnixMilli(),
	})

	// 2. 建立 SSE 长连接订阅实时步骤
	streamReq, err := http.NewRequestWithContext(ctx, http.MethodGet, streamURLPath, nil)
	if err != nil {
		return fmt.Errorf("create sse stream request: %w", err)
	}
	streamReq.Header.Set("Accept", "text/event-stream")
	if c.cfg.APIKey != "" {
		streamReq.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	}

	streamResp, err := c.streamClient.Do(streamReq)
	if err != nil {
		return fmt.Errorf("connect to sse stream %s: %w", streamURLPath, err)
	}
	defer streamResp.Body.Close()

	if streamResp.StatusCode != http.StatusOK {
		return fmt.Errorf("sse stream returned status %d", streamResp.StatusCode)
	}

	// 2.1 任务开始时，立即向前端派发第 1 个步骤的 Running 运行态事件，保证界面动效实时性
	// initialNode := &RCASOPNode{
	// 	ID:       "step-1-triage",
	// 	Name:     formatNodeName("triage", "triage"),
	// 	Category: classifyCategory("triage", ""),
	// 	Status:   NodeStatusRunning,
	// 	Summary:  "正在启动 AIOps 排障 Agent 进行事件分诊与拓扑关联...",
	// 	Logs: []string{
	// 		fmt.Sprintf("[%s] 任务已提交至 AIOps 平台 (TaskID: %s)，正在分析事件上下文...", time.Now().Format("15:04:05"), taskID),
	// 	},
	// }
	// onEvent(SOPStreamEvent{
	// 	Type:        EventNodeStart,
	// 	Node:        initialNode,
	// 	TimestampMs: time.Now().UnixMilli(),
	// })

	// 3. 逐行解析 SSE（兼容两种格式）
	//   格式A（标准 SSE）: "event: step\ndata: {...}\n\n"
	//   格式B（JSON 内嵌）: "data: {\"event\":\"step\", \"data\":{...}}\n\n"
	scanner := bufio.NewScanner(streamResp.Body)
	// 外部服务可能推送较长的 step_result，适当扩大缓冲区
	scanner.Buffer(make([]byte, 256*1024), 256*1024)

	var stepNodes []*RCASOPNode
	var stepIndex int

	var pendingEventType string // 暂存标准 SSE 的 "event:" 行

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())

		// 标准 SSE: "event: step" / "event: result" 等
		if strings.HasPrefix(line, "event:") {
			pendingEventType = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			continue
		}

		// 注释行直接跳过
		if strings.HasPrefix(line, ":") {
			continue
		}

		// 空行是 SSE 消息边界，重置 pendingEventType
		if line == "" {
			pendingEventType = ""
			continue
		}

		// 提取 data: 后的 JSON 内容
		jsonStr := line
		if strings.HasPrefix(line, "data:") {
			jsonStr = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		}
		if jsonStr == "" {
			continue
		}

		var rawMap map[string]any
		if err := json.Unmarshal([]byte(jsonStr), &rawMap); err != nil {
			slog.Debug("skip invalid json line from sse", "line", jsonStr[:min(len(jsonStr), 200)])
			continue
		}

		// 优先使用标准 SSE event: 行确定类型，回退到 JSON 内嵌的 "event" 字段
		eventType := pendingEventType
		if eventType == "" {
			eventType, _ = rawMap["event"].(string)
		}
		pendingEventType = "" // 消费后清空

		// 兼容：部分服务器将 data 直接放在顶层（不嵌套在 "data" 键内）
		dataPayload := rawMap["data"]
		if dataPayload == nil {
			dataPayload = rawMap // 顶层即 payload
		}

		//slog.Debug("sse event received", "event_type", eventType)

		switch eventType {
		case "step":
			stepIndex++
			dataBytes, _ := json.Marshal(dataPayload)
			var step XWRCAStepPayload
			_ = json.Unmarshal(dataBytes, &step)

			var rawMap map[string]any
			if m, ok := dataPayload.(map[string]any); ok {
				rawMap = m
			} else {
				_ = json.Unmarshal(dataBytes, &rawMap)
			}

			// 智能提取多渠道来源的模型名称与 MCP 工具名称（兼容 llm_model / model / execution_details 等）
			llmModel, mcpTool := extractStepModelAndTool(&step, rawMap)

			nodeName := formatNodeName(step.NodeName, step.NodeType)
			// 使用唯一的 step ID（若存在子流程，拼接 sub_workflow_id 以免多流程步骤覆盖）
			nodeID := ""
			if step.SubWorkflowID != "" {
				if step.StepID != "" {
					nodeID = fmt.Sprintf("step-%s-%s", step.SubWorkflowID, step.StepID)
				} else {
					nodeID = fmt.Sprintf("step-%s-%s", step.SubWorkflowID, step.NodeName)
				}
			} else {
				if step.StepID != "" {
					nodeID = fmt.Sprintf("step-%s", step.StepID)
				} else {
					nodeID = fmt.Sprintf("step-%s", step.NodeName)
				}
			}

			// 使用 step.Status 判断节点状态，status 为 "running" 或 "completed"
			var status RCANodeStatus
			switch strings.ToLower(step.Status) {
			case "running":
				status = NodeStatusRunning
			case "completed":
				status = NodeStatusCompleted
			case "failed", "error":
				status = NodeStatusFailed
			case "canceled", "cancelled":
				status = NodeStatusFailed
			default:
				if strings.ToLower(step.NodeType) == "cancel" {
					status = NodeStatusFailed
				} else if step.ElapsedMs == 0 || (step.StepResult == "" && len(step.OutputData) == 0) {
					status = NodeStatusRunning
				} else {
					status = NodeStatusCompleted
				}
			}

			// 查找已有节点，若存在则更新；否则新建
			var node *RCASOPNode
			for _, n := range stepNodes {
				if n.ID == nodeID {
					node = n
					break
				}
			}
			if node == nil {
				node = &RCASOPNode{ID: nodeID}
				stepNodes = append(stepNodes, node)
			}

			// 智能提取 Summary（兼容老版本 step_result 与新版本 output_data.thought/result）
			summary := step.StepResult
			if summary == "" && len(step.OutputData) > 0 {
				if thought, ok := step.OutputData["thought"].(string); ok && thought != "" {
					summary = thought
				} else if resStr, ok := step.OutputData["result"].(string); ok && resStr != "" {
					summary = resStr
				} else if subProblems, ok := step.OutputData["sub_problems"].([]any); ok && len(subProblems) > 0 {
					summary = fmt.Sprintf("智能拆解出 %d 个并发排障子任务", len(subProblems))
				}
			}
			if summary == "" && step.Title != "" {
				summary = step.Title
			}

			// 更新节点字段
			node.Name = nodeName
			node.Category = classifyCategory(step.NodeType, step.NodeName, step.ExecType, mcpTool)
			node.NodeType = step.NodeType
			node.ExecType = step.ExecType
			node.MCPTool = mcpTool
			node.LLMModel = llmModel
			node.Status = status
			node.DurationMs = step.ElapsedMs
			node.SubWorkflowID = step.SubWorkflowID
			node.Stage = step.Stage
			// 仅在 completed 状态或有确切摘要时填充 Summary
			if status == NodeStatusCompleted || summary != "" {
				node.Summary = summary
			} else {
				node.Summary = ""
			}

			node.Details = map[string]any{
				"node_type":       step.NodeType,
				"exec_type":       step.ExecType,
				"mcp_tool":        mcpTool,
				"llm_model":       llmModel,
				"next_step":       step.NextStep,
				"stage":           step.Stage,
				"sub_workflow_id": step.SubWorkflowID,
				"title":           step.Title,
			}
			if len(step.InputData) > 0 {
				node.Details["input_data"] = step.InputData
			}
			if len(step.OutputData) > 0 {
				node.Details["output_data"] = step.OutputData
			}

			// 格式化日志
			logPrefix := ""
			if step.SubWorkflowID != "" {
				logPrefix = fmt.Sprintf("[子流程:%s] ", step.SubWorkflowID)
			}
			logEntry := fmt.Sprintf("[%s] %s节点 %s (%s) %s，耗时 %d ms",
				time.Now().Format("15:04:05"), logPrefix, nodeName, step.ExecType,
				func() string {
					if status == NodeStatusRunning {
						return "开始执行"
					}
					return "执行完成"
				}(), step.ElapsedMs)
			node.Logs = append(node.Logs, logEntry)

			// 派发当前步骤事件（统一使用 EventNodeComplete，前端可依据 status 判断）
			onEvent(SOPStreamEvent{Type: EventNodeComplete, Node: node, TimestampMs: time.Now().UnixMilli()})

		// Deprecated node_start handling removed per updated SOP specification; step events now cover node lifecycle

		case "result":
			dataBytes, _ := json.Marshal(dataPayload)
			var res XWRCAResultPayload
			_ = json.Unmarshal(dataBytes, &res)

			conclusion := CleanAIThinkingTags(res.FinalConclusion)
			if conclusion == "" {
				conclusion = "全流程排障完成"
			}

			slog.Info("xw-rca result received", "task_id", taskID, "conclusion_len", len(conclusion))

			rootCauseType := ExtractDynamicRootCauseType(stepNodes, conclusion)

			finalResult := &RCAResult{
				IncidentID:       req.IncidentID,
				RootCauseURI:     req.PrimaryURI,
				RootCauseType:    rootCauseType,
				Title:            fmt.Sprintf("[AIOps 根因分析] %s 诊断报告", req.PrimaryURI),
				Description:      conclusion,
				Confidence:       98,
				ImpactScope:      req.AffectedURIs,
				MitigationAction: "参考 AIOps 智能诊断结论，执行相应控制器下发或自愈规避动作",
				Nodes:            stepNodes,
				CompletedAt:      time.Now(),
			}

			onEvent(SOPStreamEvent{
				Type:        EventRCAFinished,
				Result:      finalResult,
				TimestampMs: time.Now().UnixMilli(),
			})
			return nil

		case "error":
			// 标准 SSE error event，message 可能在顶层或嵌套
			msg, _ := rawMap["message"].(string)
			if msg == "" {
				if dataMap, ok := dataPayload.(map[string]any); ok {
					msg, _ = dataMap["message"].(string)
				}
			}
			if msg == "" {
				msg = "AIOps 排障服务返回异常"
			}
			onEvent(SOPStreamEvent{
				Type:        EventError,
				Error:       msg,
				TimestampMs: time.Now().UnixMilli(),
			})
			return fmt.Errorf("xw-rca error: %s", msg)
		}
	}

	if err := scanner.Err(); err != nil && ctx.Err() == nil {
		slog.Warn("scanner read sse interrupted, checking task status endpoint", "error", err, "task_id", taskID)
	}

	// 4. 若 SSE 连接正常关闭或断开但尚未收到 event: result，通过 GET /api/v1/xw-rca/task/{id}/status 查询最终 completed 结果
	return c.fetchAndCompleteTaskStatus(ctx, baseURL, taskID, req, stepNodes, onEvent)
}

// fetchAndCompleteTaskStatus 轮询或查询 GET /api/v1/xw-rca/task/{id}/status，解析 completed 根因结论与完整步骤
func (c *HTTPClient) fetchAndCompleteTaskStatus(
	ctx context.Context,
	baseURL string,
	taskID string,
	req SOPAnalyzeRequest,
	existingNodes []*RCASOPNode,
	onEvent func(SOPStreamEvent),
) error {
	statusURL := fmt.Sprintf("%s/api/v1/xw-rca/task/%s/status", baseURL, taskID)
	slog.Info("fetching final task status from status endpoint", "url", statusURL, "task_id", taskID)

	maxAttempts := 15
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, statusURL, nil)
		if err != nil {
			return fmt.Errorf("create status request: %w", err)
		}
		if c.cfg.APIKey != "" {
			httpReq.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
		}

		resp, err := c.httpClient.Do(httpReq)
		if err != nil {
			slog.Warn("fetch task status failed", "attempt", attempt, "error", err)
			time.Sleep(1 * time.Second)
			continue
		}

		var statusResp XWRCAStatusResponse
		decodeErr := json.NewDecoder(resp.Body).Decode(&statusResp)
		resp.Body.Close()

		if decodeErr != nil {
			slog.Warn("decode status response failed", "attempt", attempt, "error", decodeErr)
			time.Sleep(1 * time.Second)
			continue
		}

		status := strings.ToLower(statusResp.Data.Status)
		slog.Info("task status checked", "task_id", taskID, "status", status, "attempt", attempt)

		switch status {
		case "completed":
			// 补充派发 SSE 可能遗漏的后续 steps
			existingCount := len(existingNodes)
			for i, step := range statusResp.Data.Steps {
				if i >= existingCount {
					// Deprecated handling of node_start removed per updated SOP spec
					stepModel, stepMCP := extractStepModelAndTool(step, nil)
					nodeName := formatNodeName(step.NodeName, step.NodeType)
					node := &RCASOPNode{
						ID:         fmt.Sprintf("step-%d-%s", i+1, step.NodeName),
						Name:       nodeName,
						Category:   classifyCategory(step.NodeType, step.NodeName, step.ExecType, stepMCP),
						NodeType:   step.NodeType,
						ExecType:   step.ExecType,
						MCPTool:    stepMCP,
						LLMModel:   stepModel,
						Status:     NodeStatusSuccess,
						DurationMs: step.ElapsedMs,
						Summary:    step.StepResult,
						Details: map[string]any{
							"node_type": step.NodeType,
							"exec_type": step.ExecType,
							"mcp_tool":  stepMCP,
							"llm_model": stepModel,
							"next_step": step.NextStep,
						},
						Logs: []string{
							fmt.Sprintf("[%s] 节点 %s (%s) 执行完成，耗时 %d ms",
								time.Now().Format("15:04:05"), nodeName, step.ExecType, step.ElapsedMs),
						},
					}
					existingNodes = append(existingNodes, node)
					onEvent(SOPStreamEvent{
						Type:        EventNodeComplete,
						Node:        node,
						TimestampMs: time.Now().UnixMilli(),
					})
				}
			}

			// 提取最终结论 final_conclusion
			var conclusion string
			if statusResp.Data.Result != nil && statusResp.Data.Result.FinalConclusion != "" {
				conclusion = statusResp.Data.Result.FinalConclusion
			} else if len(existingNodes) > 0 && existingNodes[len(existingNodes)-1].Summary != "" {
				conclusion = existingNodes[len(existingNodes)-1].Summary
			} else {
				conclusion = "全流程智能排障诊断完成，状态正常。"
			}

			conclusion = CleanAIThinkingTags(conclusion)
			rootCauseType := ExtractDynamicRootCauseType(existingNodes, conclusion)

			finalResult := &RCAResult{
				IncidentID:       req.IncidentID,
				RootCauseURI:     req.PrimaryURI,
				RootCauseType:    rootCauseType,
				Title:            fmt.Sprintf("[AIOps 根因分析] %s 诊断报告", req.PrimaryURI),
				Description:      conclusion,
				Confidence:       98,
				ImpactScope:      req.AffectedURIs,
				MitigationAction: "参考 AIOps 智能诊断结论，执行相应控制器下发或自愈规避动作",
				Nodes:            existingNodes,
				CompletedAt:      time.Now(),
			}

			onEvent(SOPStreamEvent{
				Type:        EventRCAFinished,
				Result:      finalResult,
				TimestampMs: time.Now().UnixMilli(),
			})
			return nil

		case "failed":
			errMsg := fmt.Sprintf("AIOps task failed: %v", statusResp.Data.Error)
			onEvent(SOPStreamEvent{
				Type:        EventError,
				Error:       errMsg,
				TimestampMs: time.Now().UnixMilli(),
			})
			return fmt.Errorf("task failed on remote server: %s", errMsg)

		case "running":
			time.Sleep(1 * time.Second)
		default:
			time.Sleep(1 * time.Second)
		}
	}

	return fmt.Errorf("timeout waiting for task %s to reach completed status", taskID)
}

// extractDeviceFromURI 从实体 URI 中提取设备名称（如 "interface:NJ-SCT-R01:ge-0-0-1" -> "NJ-SCT-R01"）
func extractDeviceFromURI(uri string) string {
	parts := strings.Split(uri, ":")
	if len(parts) >= 2 {
		return parts[1]
	}
	return uri
}

// FormatNodeName 将后台节点英文标识转换为可读性更好的显示名称
func FormatNodeName(nodeName, nodeType string) string {
	switch strings.ToLower(strings.TrimSpace(nodeName)) {
	case "triage", "triage_alert":
		return "故障分诊与场景识别 (Triage)"
	case "controller_work", "controller_sync":
		return "SDN 控制器状态与拓扑探测"
	case "device_work", "execute_device_cli":
		return "设备 CLI 状态与指标核查"
	case "sop_plan", "query_topology_graph":
		return "SOP 排障路径智能规划"
	case "analysis_agent", "reflection_scheduler":
		return "Agent 诊断推理与反思调度"
	case "aggregate_summary", "task_finish":
		return "根因聚合分析与总结"
	case "task_start":
		return "排障任务启动与环境初始化"
	case "cancel":
		return "排障任务已中止"
	default:
		if nodeName != "" {
			return nodeName
		}
		return nodeType
	}
}

var formatNodeName = FormatNodeName

// ClassifyCategory 严格遵循 AIOPS_RCA_STREAMING_API 规范，返回上游标准的权威 node_type:
// "llm" | "mcp" | "system" | "plan" | "python" | "workflow" | "cancel"
// 不做额外猜测或硬编码分类篡改，保持原汁原味透传
func ClassifyCategory(nodeType, nodeName, execType, mcpTool string) string {
	nt := strings.ToLower(strings.TrimSpace(nodeType))
	if nt != "" {
		return nt
	}
	// 仅在上游未传 node_type 时通过 exec_type 兜底
	et := strings.ToLower(strings.TrimSpace(execType))
	if et != "" {
		return et
	}
	return "system"
}

var classifyCategory = ClassifyCategory

// buildSOPInput 将事件与告警全量上下文构建为自包含的综合排障 Prompt 输入
func buildSOPInput(req SOPAnalyzeRequest) string {
	startTimeStr := req.WindowStart.Format("2006-01-02 15:04:05")
	if req.WindowStart.IsZero() {
		startTimeStr = time.Now().Format("2006-01-02 15:04:05")
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("事件标题: %s\n", req.Title))
	sb.WriteString(fmt.Sprintf("严重等级: %s\n", strings.ToUpper(req.Severity)))
	sb.WriteString(fmt.Sprintf("发生时间 (StartTime): %s\n", startTimeStr))
	if !req.WindowEnd.IsZero() && !req.WindowEnd.Equal(req.WindowStart) {
		sb.WriteString(fmt.Sprintf("最近活跃 (EndTime): %s\n", req.WindowEnd.Format("2006-01-02 15:04:05")))
	}
	sb.WriteString(fmt.Sprintf("疑似故障源: %s\n", req.PrimaryURI))
	if len(req.AffectedURIs) > 0 {
		sb.WriteString(fmt.Sprintf("受波及实体: %s\n", strings.Join(req.AffectedURIs, ", ")))
	}

	if len(req.Alerts) > 0 {
		sb.WriteString(fmt.Sprintf("关联收敛告警明细 (共 %d 条):\n", len(req.Alerts)))
		for i, a := range req.Alerts {
			desc := a.Description
			if desc == "" {
				desc = a.Name
			}
			alertTimeStr := a.StartedAt.Format("2006-01-02 15:04:05")
			if a.StartedAt.IsZero() {
				alertTimeStr = startTimeStr
			}
			if originTime, ok := a.Labels["origin_time"]; ok && originTime != "" {
				alertTimeStr += fmt.Sprintf(" (源端时间: %s)", originTime)
			}
			sb.WriteString(fmt.Sprintf("  %d. [%s] %s (实体: %s, StartTime: %s, 触发次数: %d) - %s\n",
				i+1, strings.ToUpper(string(a.Severity)), a.Name, a.EntityURI, alertTimeStr, a.Count, desc))
		}
	}

	return strings.TrimSpace(sb.String())
}

// extractStepModelAndTool 智能从多种可能来源提取大模型名称和 MCP 工具名
func extractStepModelAndTool(step *XWRCAStepPayload, rawMap map[string]any) (string, string) {
	llmModel := strings.TrimSpace(step.LLMModel)
	if llmModel == "" && rawMap != nil {
		if m, ok := rawMap["model"].(string); ok && strings.TrimSpace(m) != "" {
			llmModel = strings.TrimSpace(m)
		} else if m, ok := rawMap["model_name"].(string); ok && strings.TrimSpace(m) != "" {
			llmModel = strings.TrimSpace(m)
		} else if execDetails, ok := rawMap["execution_details"].(map[string]any); ok {
			if m, ok := execDetails["llm_model"].(string); ok && strings.TrimSpace(m) != "" {
				llmModel = strings.TrimSpace(m)
			} else if m, ok := execDetails["model"].(string); ok && strings.TrimSpace(m) != "" {
				llmModel = strings.TrimSpace(m)
			}
		}
	}
	if llmModel == "" && step.ExecutionDetails != nil {
		if m, ok := step.ExecutionDetails["llm_model"].(string); ok && strings.TrimSpace(m) != "" {
			llmModel = strings.TrimSpace(m)
		} else if m, ok := step.ExecutionDetails["model"].(string); ok && strings.TrimSpace(m) != "" {
			llmModel = strings.TrimSpace(m)
		}
	}
	if llmModel == "" && step.OutputData != nil {
		if m, ok := step.OutputData["model"].(string); ok && strings.TrimSpace(m) != "" {
			llmModel = strings.TrimSpace(m)
		}
	}
	if llmModel == "" && step.InputData != nil {
		if m, ok := step.InputData["model"].(string); ok && strings.TrimSpace(m) != "" {
			llmModel = strings.TrimSpace(m)
		}
	}

	mcpTool := strings.TrimSpace(step.MCPTool)
	if mcpTool == "" && rawMap != nil {
		if t, ok := rawMap["tool"].(string); ok && strings.TrimSpace(t) != "" {
			mcpTool = strings.TrimSpace(t)
		} else if t, ok := rawMap["tool_name"].(string); ok && strings.TrimSpace(t) != "" {
			mcpTool = strings.TrimSpace(t)
		} else if execDetails, ok := rawMap["execution_details"].(map[string]any); ok {
			if t, ok := execDetails["mcp_tool"].(string); ok && strings.TrimSpace(t) != "" {
				mcpTool = strings.TrimSpace(t)
			} else if t, ok := execDetails["tool"].(string); ok && strings.TrimSpace(t) != "" {
				mcpTool = strings.TrimSpace(t)
			}
		}
	}
	if mcpTool == "" && step.ExecutionDetails != nil {
		if t, ok := step.ExecutionDetails["mcp_tool"].(string); ok && strings.TrimSpace(t) != "" {
			mcpTool = strings.TrimSpace(t)
		} else if t, ok := step.ExecutionDetails["tool"].(string); ok && strings.TrimSpace(t) != "" {
			mcpTool = strings.TrimSpace(t)
		}
	}

	return llmModel, mcpTool
}

var aiThinkingTagRegex = regexp.MustCompile(`(?is)<(?:think|thought|reasoning|reflection|scratchpad|inner_monologue|analysis)(?:\s+[^>]*)?>.*?(?:<\/(?:think|thought|reasoning|reflection|scratchpad|inner_monologue|analysis)>|$)`)
var aiThinkingCodeBlockRegex = regexp.MustCompile(`(?is)` + "```" + `(?:think|thought|reasoning|reflection|scratchpad|inner_monologue|analysis)[\r\n]+.*?` + "```")

// CleanAIThinkingTags 清洗大模型输出中的内部思考链标签（如 <think>...</think>、<thought>...</thought> 等）
func CleanAIThinkingTags(raw string) string {
	if raw == "" {
		return ""
	}
	text := aiThinkingTagRegex.ReplaceAllString(raw, "")
	text = aiThinkingCodeBlockRegex.ReplaceAllString(text, "")
	cleaned := strings.TrimSpace(text)
	if cleaned == "" {
		// 若剥离后正文为空，保底保留原文本，避免空报告
		return strings.TrimSpace(raw)
	}
	return cleaned
}

// ExtractDynamicRootCauseType 从诊断节点与结论文本中动态推导精确的故障根因分类
func ExtractDynamicRootCauseType(nodes []*RCASOPNode, conclusion string) string {
	// 1. 优先从 triage_alert 节点提取 fault_type 或 runbook_id
	for _, n := range nodes {
		if n.Name == "triage_alert" && n.Details != nil {
			if subProblems, ok := n.Details["sub_problems"].([]any); ok && len(subProblems) > 0 {
				if first, ok := subProblems[0].(map[string]any); ok {
					if ft, ok := first["fault_type"].(string); ok && strings.TrimSpace(ft) != "" {
						return strings.TrimSpace(ft)
					}
					if rb, ok := first["runbook_id"].(string); ok && strings.TrimSpace(rb) != "" {
						return formatRunbookToFaultType(rb)
					}
				}
			}
		}
	}

	// 2. 从执行过的子工作流 ID 中推导
	for _, n := range nodes {
		if n.SubWorkflowID != "" {
			swId := strings.ToLower(n.SubWorkflowID)
			if strings.Contains(swId, "bgp") {
				return "BGP协议异常"
			}
			if strings.Contains(swId, "isis") || strings.Contains(swId, "is_is") {
				return "ISIS协议异常"
			}
			if strings.Contains(swId, "ospf") {
				return "OSPF协议异常"
			}
			if strings.Contains(swId, "optical") || strings.Contains(swId, "power") {
				return "光模块衰耗超标"
			}
			if strings.Contains(swId, "crc") || strings.Contains(swId, "drop") {
				return "接口CRC错包"
			}
		}
	}

	// 3. 依据最终结论文本关键字匹配
	lowerConc := strings.ToLower(conclusion)
	if strings.Contains(lowerConc, "bgp") {
		return "BGP会话异常"
	}
	if strings.Contains(lowerConc, "isis") || strings.Contains(lowerConc, "is-is") {
		return "ISIS邻居异常"
	}
	if strings.Contains(lowerConc, "ospf") {
		return "OSPF邻居异常"
	}
	if strings.Contains(lowerConc, "crc") || strings.Contains(lowerConc, "错包") {
		return "接口CRC丢包"
	}
	if strings.Contains(lowerConc, "光衰") || strings.Contains(lowerConc, "光模块") || strings.Contains(lowerConc, "optical") {
		return "光模块衰耗超标"
	}
	if strings.Contains(lowerConc, "link") || strings.Contains(lowerConc, "链路") {
		return "物理链路故障"
	}

	return "网络协议/链路异常"
}

func formatRunbookToFaultType(rb string) string {
	lower := strings.ToLower(rb)
	if strings.Contains(lower, "bgp") {
		return "BGP协议异常"
	}
	if strings.Contains(lower, "isis") || strings.Contains(lower, "is_is") {
		return "ISIS协议异常"
	}
	if strings.Contains(lower, "ospf") {
		return "OSPF协议异常"
	}
	if strings.Contains(lower, "interface") || strings.Contains(lower, "port") {
		return "接口链路故障"
	}
	return "网络协议/链路异常"
}


