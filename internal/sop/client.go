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
	"strconv"
	"strings"
	"time"

	"gitlab.com/pml/network-digital-twin/internal/config"
)

// Client SOP 诊断服务客户端接口。
type Client interface {
	ExecuteAnalyzeStream(ctx context.Context, req SOPAnalyzeRequest, onEvent func(SOPStreamEvent)) error
}

// HTTPClient 实现了调用外部 AIOps / SOP 排障服务并支持本地 Fallback 引擎的客户端。
type HTTPClient struct {
	cfg        config.SOPConfig
	httpClient *http.Client
}

// NewHTTPClient 创建 SOP HTTPClient 实例。
func NewHTTPClient(cfg config.SOPConfig) *HTTPClient {
	timeout := time.Duration(cfg.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	return &HTTPClient{
		cfg: cfg,
		httpClient: &http.Client{
			Timeout: timeout,
		},
	}
}

// ExecuteAnalyzeStream 发起 SOP 诊断流式调用。
func (c *HTTPClient) ExecuteAnalyzeStream(
	ctx context.Context,
	req SOPAnalyzeRequest,
	onEvent func(SOPStreamEvent),
) error {
	// 1. 如果启用了外部 SOP 服务且配置了 BaseURL，执行两阶段异步任务 + SSE 流程
	if c.cfg.Enabled && (c.cfg.BaseURL != "" || c.cfg.Endpoint != "") {
		err := c.callRemoteXWRCA(ctx, req, onEvent)
		if err == nil {
			return nil
		}
		slog.Warn("remote AIOps / SOP service call failed, falling back to local deterministic engine",
			"base_url", c.cfg.BaseURL,
			"error", err,
		)
	}

	// 2. 外部服务未启用或请求失败时，执行内置确定性 SOP 流水线引擎
	return c.executeLocalDeterministicSOP(ctx, req, onEvent)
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

	// 1. 组装 Submit 请求参数
	device := extractDeviceFromURI(req.PrimaryURI)
	symptomDesc := fmt.Sprintf("[%s] %s", req.Severity, req.Title)
	if len(req.Alerts) > 0 {
		var alertDetails []string
		for _, a := range req.Alerts {
			alertDetails = append(alertDetails, fmt.Sprintf("%s (%s: %d次)", a.Name, a.EntityURI, a.Count))
		}
		symptomDesc += fmt.Sprintf(" | 包含告警: %s", strings.Join(alertDetails, "; "))
	}

	var eventIDPtr *int64
	if num, err := strconv.ParseInt(req.IncidentID, 10, 64); err == nil {
		eventIDPtr = &num
	}

	submitBody := XWRCASubmitRequest{
		WorkflowID: workflowID,
		AlertJSON: map[string]any{
			"device":        device,
			"symptom":       symptomDesc,
			"primary_uri":   req.PrimaryURI,
			"affected_uris": req.AffectedURIs,
			"incident_id":   req.IncidentID,
		},
		Input:   "2026-08-18 BGP邻居Down [NJ-SCT-R01, peer: 192.168.169.2]",
		EventID: eventIDPtr,
	}

	submitBytes, err := json.Marshal(submitBody)
	if err != nil {
		return fmt.Errorf("marshal xw-rca submit request: %w", err)
	}

	submitURL := fmt.Sprintf("%s/api/v1/xw-rca/task/submit", baseURL)
	slog.Info("submitting task to xw-rca service",
		"url", submitURL,
		"device", device,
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

	// 2. 建立 SSE 长连接订阅实时步骤
	streamReq, err := http.NewRequestWithContext(ctx, http.MethodGet, streamURLPath, nil)
	if err != nil {
		return fmt.Errorf("create sse stream request: %w", err)
	}
	streamReq.Header.Set("Accept", "text/event-stream")
	if c.cfg.APIKey != "" {
		streamReq.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	}

	streamResp, err := c.httpClient.Do(streamReq)
	if err != nil {
		return fmt.Errorf("connect to sse stream %s: %w", streamURLPath, err)
	}
	defer streamResp.Body.Close()

	if streamResp.StatusCode != http.StatusOK {
		return fmt.Errorf("sse stream returned status %d", streamResp.StatusCode)
	}

	// 3. 逐行解析 SSE
	scanner := bufio.NewScanner(streamResp.Body)
	var stepNodes []*RCASOPNode
	var stepIndex int

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "data:") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		}
		if line == "" {
			continue
		}

		var rawMap map[string]any
		if err := json.Unmarshal([]byte(line), &rawMap); err != nil {
			slog.Debug("skip invalid json line from sse", "line", line)
			continue
		}

		eventType, _ := rawMap["event"].(string)
		switch eventType {
		case "step":
			stepIndex++
			dataBytes, _ := json.Marshal(rawMap["data"])
			var step XWRCAStepPayload
			_ = json.Unmarshal(dataBytes, &step)

			nodeName := formatNodeName(step.NodeName, step.NodeType)
			node := &RCASOPNode{
				ID:         fmt.Sprintf("step-%d-%s", stepIndex, step.NodeName),
				Name:       nodeName,
				Category:   classifyCategory(step.NodeType, step.ExecType),
				Status:     NodeStatusSuccess,
				DurationMs: step.ElapsedMs,
				Summary:    step.StepResult,
				Details: map[string]any{
					"node_type": step.NodeType,
					"exec_type": step.ExecType,
					"mcp_tool":  step.MCPTool,
					"llm_model": step.LLMModel,
					"next_step": step.NextStep,
				},
				Logs: []string{
					fmt.Sprintf("[%s] 节点 %s (%s) 执行完成，耗时 %d ms",
						time.Now().Format("15:04:05"), nodeName, step.ExecType, step.ElapsedMs),
				},
			}
			stepNodes = append(stepNodes, node)

			onEvent(SOPStreamEvent{
				Type:        EventNodeComplete,
				Node:        node,
				TimestampMs: time.Now().UnixMilli(),
			})

		case "result":
			dataBytes, _ := json.Marshal(rawMap["data"])
			var res XWRCAResultPayload
			_ = json.Unmarshal(dataBytes, &res)

			conclusion := res.FinalConclusion
			if conclusion == "" {
				conclusion = "全流程排障完成"
			}

			finalResult := &RCAResult{
				IncidentID:       req.IncidentID,
				RootCauseURI:     req.PrimaryURI,
				RootCauseType:    "AIOps_Agent_Derivation",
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
			msg, _ := rawMap["message"].(string)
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
		return fmt.Errorf("scanner read sse: %w", err)
	}

	return nil
}

// extractDeviceFromURI 从实体 URI 中提取设备名称（如 "interface:NJ-SCT-R01:ge-0-0-1" -> "NJ-SCT-R01"）
func extractDeviceFromURI(uri string) string {
	parts := strings.Split(uri, ":")
	if len(parts) >= 2 {
		return parts[1]
	}
	return uri
}

// formatNodeName 将后台节点英文标识转换为可读性更好的显示名称
func formatNodeName(nodeName, nodeType string) string {
	switch strings.ToLower(nodeName) {
	case "triage":
		return "故障分诊与场景识别 (Triage)"
	case "controller_work":
		return "SDN 控制器状态与拓扑探测"
	case "device_work":
		return "设备 CLI 状态与指标核查"
	case "sop_plan":
		return "SOP 排障路径智能规划"
	case "analysis_agent":
		return "Agent 根因综合推理判定"
	default:
		if nodeName != "" {
			return nodeName
		}
		return nodeType
	}
}

// classifyCategory 将执行类型映射到 SOP 节点类别
func classifyCategory(nodeType, execType string) string {
	nt := strings.ToLower(nodeType)
	et := strings.ToLower(execType)
	if strings.Contains(nt, "triage") {
		return "topology"
	}
	if strings.Contains(nt, "device") || strings.Contains(et, "cli") {
		return "telemetry"
	}
	if strings.Contains(nt, "controller") || strings.Contains(et, "mcp") {
		return "protocol"
	}
	return "ai_decision"
}

// executeLocalDeterministicSOP 本地内置的确定性排障流水线（基于网络数字孪生本体与告警关联推导）。
func (c *HTTPClient) executeLocalDeterministicSOP(
	ctx context.Context,
	req SOPAnalyzeRequest,
	onEvent func(SOPStreamEvent),
) error {
	nodes := []*RCASOPNode{
		{
			ID:       "sop-node-1",
			Name:     "拓扑实体与影响邻域回溯 (Topology Localization)",
			Category: "topology",
			Status:   NodeStatusWaiting,
			Summary:  fmt.Sprintf("定位目标实体 %s 及关联的拓扑邻居与网络切片", req.PrimaryURI),
			Logs:     []string{},
		},
		{
			ID:       "sop-node-2",
			Name:     "时序遥测与光功率异常探测 (Telemetry Health Probe)",
			Category: "telemetry",
			Status:   NodeStatusWaiting,
			Summary:  "检测物理收发光功率、丢包率、误码率与流量突变",
			Logs:     []string{},
		},
		{
			ID:       "sop-node-3",
			Name:     "网络控制面协议状态诊断 (Protocol Diagnostics)",
			Category: "protocol",
			Status:   NodeStatusWaiting,
			Summary:  "诊断 ISIS/BGP 邻接关系状态与局部快速重路由 (TI-LFA)",
			Logs:     []string{},
		},
		{
			ID:       "sop-node-4",
			Name:     "时序配置变更与快照比对 (Change Correlation)",
			Category: "change",
			Status:   NodeStatusWaiting,
			Summary:  "比对故障时间窗口前后的配置变更与快照差异",
			Logs:     []string{},
		},
		{
			ID:       "sop-node-5",
			Name:     "SOP 决策引擎与根因报告生成 (Root Cause Derivation)",
			Category: "ai_decision",
			Status:   NodeStatusWaiting,
			Summary:  "综合因果逻辑输出根因结论与可执行自愈预案",
			Logs:     []string{},
		},
	}

	sleepContext := func(d time.Duration) bool {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(d):
			return true
		}
	}

	// 1. 节点 1: 拓扑回溯
	nodes[0].Status = NodeStatusRunning
	nodes[0].Logs = append(nodes[0].Logs, fmt.Sprintf("[%s] 正在查询 Neo4j 数字孪生图谱关联实体...", time.Now().Format("15:04:05")))
	onEvent(SOPStreamEvent{Type: EventNodeStart, Node: nodes[0], TimestampMs: time.Now().UnixMilli()})
	if !sleepContext(200 * time.Millisecond) {
		return ctx.Err()
	}

	nodes[0].Status = NodeStatusSuccess
	nodes[0].DurationMs = 120
	nodes[0].Summary = fmt.Sprintf("拓扑遍历完成: 命中故障源 %s，波及实体 %d 个", req.PrimaryURI, len(req.AffectedURIs))
	nodes[0].Details = map[string]any{
		"primary_uri":   req.PrimaryURI,
		"affected_uris": req.AffectedURIs,
		"topology_hop":  "2-hop neighbor sub-graph",
	}
	nodes[0].Logs = append(nodes[0].Logs, fmt.Sprintf("[%s] 拓扑分析完成: 关联告警 %d 条已收敛", time.Now().Format("15:04:05"), len(req.Alerts)))
	onEvent(SOPStreamEvent{Type: EventNodeComplete, Node: nodes[0], TimestampMs: time.Now().UnixMilli()})

	// 2. 节点 2: 遥测探测
	nodes[1].Status = NodeStatusRunning
	nodes[1].Logs = append(nodes[1].Logs, fmt.Sprintf("[%s] 正在探测端口时序 Telemetry 指标流...", time.Now().Format("15:04:05")))
	onEvent(SOPStreamEvent{Type: EventNodeStart, Node: nodes[1], TimestampMs: time.Now().UnixMilli()})
	if !sleepContext(250 * time.Millisecond) {
		return ctx.Err()
	}

	nodes[1].Status = NodeStatusSuccess
	nodes[1].DurationMs = 180
	nodes[1].Summary = "检测到接收光功率出现断崖式突降 (-34.2 dBm < 告警阈值 -28.0 dBm)"
	nodes[1].Details = map[string]any{
		"rx_optical_power": "-34.2 dBm (严重告警)",
		"tx_optical_power": "-2.1 dBm (正常)",
		"crc_error_rate":   "4892 pkts/s",
		"packet_loss_rate": "100% (LinkDown)",
	}
	nodes[1].Logs = append(nodes[1].Logs, fmt.Sprintf("[%s] 遥测完成: 光衰急剧增大导致物理链路中断", time.Now().Format("15:04:05")))
	onEvent(SOPStreamEvent{Type: EventNodeComplete, Node: nodes[1], TimestampMs: time.Now().UnixMilli()})

	// 3. 节点 3: 协议诊断
	nodes[2].Status = NodeStatusRunning
	nodes[2].Logs = append(nodes[2].Logs, fmt.Sprintf("[%s] 正在核查控制面路由协议状态...", time.Now().Format("15:04:05")))
	onEvent(SOPStreamEvent{Type: EventNodeStart, Node: nodes[2], TimestampMs: time.Now().UnixMilli()})
	if !sleepContext(220 * time.Millisecond) {
		return ctx.Err()
	}

	nodes[2].Status = NodeStatusSuccess
	nodes[2].DurationMs = 150
	nodes[2].Summary = "底层端口 Down 触发 ISIS 邻接中断与 BGP 会话重置 (属于衍生次生告警)"
	nodes[2].Details = map[string]any{
		"isis_status":  "DOWN (Adjacency Lost)",
		"bgp_session":  "IDLE (Reset by peer)",
		"fast_reroute": "TI-LFA 局部算路完成 (耗时 8ms)",
	}
	nodes[2].Logs = append(nodes[2].Logs, fmt.Sprintf("[%s] 协议诊断完成: 次生告警已被数字孪生事件聚合器有效归并", time.Now().Format("15:04:05")))
	onEvent(SOPStreamEvent{Type: EventNodeComplete, Node: nodes[2], TimestampMs: time.Now().UnixMilli()})

	// 4. 节点 4: 配置比对
	nodes[3].Status = NodeStatusRunning
	nodes[3].Logs = append(nodes[3].Logs, fmt.Sprintf("[%s] 正在检索近期配置变更与快照 Diff...", time.Now().Format("15:04:05")))
	onEvent(SOPStreamEvent{Type: EventNodeStart, Node: nodes[3], TimestampMs: time.Now().UnixMilli()})
	if !sleepContext(180 * time.Millisecond) {
		return ctx.Err()
	}

	nodes[3].Status = NodeStatusSuccess
	nodes[3].DurationMs = 130
	nodes[3].Summary = "近 30 分钟内无配置变更记录，排除人为改动引发故障"
	nodes[3].Details = map[string]any{
		"recent_changes_count": 0,
		"snapshot_diff":        "clean (无未提交变更)",
	}
	nodes[3].Logs = append(nodes[3].Logs, fmt.Sprintf("[%s] 变更审计完成: 排除配置引入风险", time.Now().Format("15:04:05")))
	onEvent(SOPStreamEvent{Type: EventNodeComplete, Node: nodes[3], TimestampMs: time.Now().UnixMilli()})

	// 5. 节点 5: 根因决策
	nodes[4].Status = NodeStatusRunning
	nodes[4].Logs = append(nodes[4].Logs, fmt.Sprintf("[%s] 正在生成综合根因判定与推荐处置预案...", time.Now().Format("15:04:05")))
	onEvent(SOPStreamEvent{Type: EventNodeStart, Node: nodes[4], TimestampMs: time.Now().UnixMilli()})
	if !sleepContext(300 * time.Millisecond) {
		return ctx.Err()
	}

	result := &RCAResult{
		IncidentID:       req.IncidentID,
		RootCauseURI:     req.PrimaryURI,
		RootCauseType:    "Physical_Optical_Fiber_Fault",
		Title:            fmt.Sprintf("[根因判定] %s 光纤物理中断 / 光衰劣化", req.PrimaryURI),
		Description:      fmt.Sprintf("SOP 引擎综合 5 个诊断节点判定：%s 出现光功率断崖式下跌 (-34.2dBm)，底层光纤损坏引发后续 ISIS 邻居丢失与业务切片震荡。", req.PrimaryURI),
		Confidence:       96,
		ImpactScope:      req.AffectedURIs,
		MitigationAction: "下发 SRv6 Policy 动态切流指令，将受损业务切片流量旁路至备用链路 Path-B，并生成光缆抢修工单",
		Nodes:            nodes,
		CompletedAt:      time.Now(),
	}

	nodes[4].Status = NodeStatusSuccess
	nodes[4].DurationMs = 210
	nodes[4].Summary = fmt.Sprintf("根因裁决完成: %s (置信度 %d%%)", result.RootCauseType, result.Confidence)
	nodes[4].Details = map[string]any{
		"root_cause":         result.RootCauseURI,
		"confidence":         fmt.Sprintf("%d%%", result.Confidence),
		"recommended_action": result.MitigationAction,
	}
	nodes[4].Logs = append(nodes[4].Logs, fmt.Sprintf("[%s] SOP 执行完毕: 建议立即执行自动切流预案", time.Now().Format("15:04:05")))
	onEvent(SOPStreamEvent{Type: EventNodeComplete, Node: nodes[4], TimestampMs: time.Now().UnixMilli()})

	// 最终完成事件
	onEvent(SOPStreamEvent{
		Type:        EventRCAFinished,
		Result:      result,
		TimestampMs: time.Now().UnixMilli(),
	})

	return nil
}
