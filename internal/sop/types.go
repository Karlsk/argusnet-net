// Package sop 提供与外部 SOP 排障诊断服务的交互客户端与本地回退引擎
package sop

import (
	"time"

	"gitlab.com/pml/network-digital-twin/internal/alert"
)

// SOPStreamEventType 流式推送事件类型（平台内部及对外 SSE）
type SOPStreamEventType string

const (
	EventTaskSubmitted SOPStreamEventType = "task_submitted"
	EventNodeStart     SOPStreamEventType = "node_start"
	EventNodeComplete  SOPStreamEventType = "node_complete"
	EventRCAFinished   SOPStreamEventType = "rca_finished"
	EventError         SOPStreamEventType = "error"
)

// RCANodeStatus SOP 节点状态
type RCANodeStatus string

const (
	NodeStatusWaiting   RCANodeStatus = "waiting"
	NodeStatusRunning   RCANodeStatus = "running"
	NodeStatusSuccess   RCANodeStatus = "success" // deprecated, use NodeStatusCompleted
	NodeStatusCompleted RCANodeStatus = "completed"
	NodeStatusFailed    RCANodeStatus = "failed"
)

// RCASOPNode 单个 SOP 节点的执行结果定义
type RCASOPNode struct {
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	Category      string         `json:"category"`            // topology | telemetry | protocol | change | ai_decision
	NodeType      string         `json:"node_type,omitempty"` // llm | mcp | system | plan | python | workflow | cancel
	ExecType      string         `json:"exec_type,omitempty"` // cli | llm | system ...
	MCPTool       string         `json:"mcp_tool,omitempty"`  // sdn_run_command 等
	LLMModel      string         `json:"llm_model,omitempty"` // MiniMax-M2.5 等
	Status        RCANodeStatus  `json:"status"`
	DurationMs    int64          `json:"duration_ms,omitempty"`
	Summary       string         `json:"summary"`
	SubWorkflowID string         `json:"sub_workflow_id,omitempty"` // 子任务标识（主流程为 ""，并发子任务为具体ID）
	Stage         string         `json:"stage,omitempty"`           // triage | diagnosis | summary
	Details       map[string]any `json:"details,omitempty"`
	Logs          []string       `json:"logs"`
}

// RCAResult 最终根因判定报告
type RCAResult struct {
	ReportID         int64         `json:"report_id,omitempty"`
	IncidentID       string        `json:"incident_id"`
	RootCauseURI     string        `json:"root_cause_uri"`
	RootCauseType    string        `json:"root_cause_type"`
	Title            string        `json:"title"`
	Description      string        `json:"description"`
	Confidence       int           `json:"confidence"` // 0 ~ 100
	ImpactScope      []string      `json:"impact_scope"`
	MitigationAction string        `json:"mitigation_action"`
	UserRating       int           `json:"user_rating,omitempty"`
	UserFeedback     string        `json:"user_feedback,omitempty"`
	RatedAt          *time.Time    `json:"rated_at,omitempty"`
	Nodes            []*RCASOPNode `json:"nodes"`
	CompletedAt      time.Time     `json:"completed_at"`
}

// SOPAnalyzeRequest 平台内部组装的分析请求体
type SOPAnalyzeRequest struct {
	IncidentID   string                   `json:"incident_id"`
	Title        string                   `json:"title"`
	Severity     string                   `json:"severity"`
	PrimaryURI   string                   `json:"primary_uri"`
	AffectedURIs []string                 `json:"affected_uris"`
	Alerts       []*alert.NormalizedAlert `json:"alerts"`
	WindowStart  time.Time                `json:"window_start"`
	WindowEnd    time.Time                `json:"window_end"`
}

// SOPStreamEvent 向前端 SSE 推送的增量事件消息
type SOPStreamEvent struct {
	Type        SOPStreamEventType `json:"event"`
	TaskID      string             `json:"task_id,omitempty"`
	Node        *RCASOPNode        `json:"node,omitempty"`
	Result      *RCAResult         `json:"result,omitempty"`
	Error       string             `json:"error,omitempty"`
	TimestampMs int64              `json:"timestamp_ms"`
}

// ==================== 外部 AIOps / xw-rca 协议模型 ====================

// XWRCASubmitRequest 提交给 POST /api/v1/xw-rca/task/submit 的请求
type XWRCASubmitRequest struct {
	WorkflowID string         `json:"workflow_id"`
	AlertJSON  map[string]any `json:"alert_json,omitempty"`
	Input      string         `json:"input,omitempty"`
	EventID    *int64         `json:"event_id,omitempty"`
}

// XWRCASubmitResponse POST /api/v1/xw-rca/task/submit 的响应
type XWRCASubmitResponse struct {
	Code int `json:"code"`
	Data struct {
		TaskID     string `json:"task_id"`
		WorkflowID string `json:"workflow_id"`
		Status     string `json:"status"`
		CreateTime string `json:"create_time"`
		StreamURL  string `json:"stream_url"`
		StatusURL  string `json:"status_url"`
	} `json:"data"`
	Msg string `json:"msg"`
}

// XWRCAStepPayload SSE event: step 载荷
type XWRCAStepPayload struct {
	StepID           string         `json:"step_id"`
	NodeName         string         `json:"node_name"`
	NodeType         string         `json:"node_type"`
	ExecType         string         `json:"exec_type"`
	MCPTool          string         `json:"mcp_tool"`
	LLMModel         string         `json:"llm_model"`
	ElapsedMs        int64          `json:"elapsed_ms"`
	StepResult       string         `json:"step_result"`
	NextStep         string         `json:"next_step"`
	Error            any            `json:"error"`
	Status           string         `json:"status"` // running | completed | failed | canceled
	Stage            string         `json:"stage"`  // triage | diagnosis | summary
	SubWorkflowID    string         `json:"sub_workflow_id"`
	Title            string         `json:"title"`
	IsInternal       bool           `json:"is_internal"`
	InputData        map[string]any `json:"input_data"`
	OutputData       map[string]any `json:"output_data"`
	ExecutionDetails map[string]any `json:"execution_details,omitempty"`
}

// XWRCAResultPayload SSE event: result 载荷
type XWRCAResultPayload struct {
	TaskID          string              `json:"task_id"`
	WorkflowID      string              `json:"workflow_id"`
	FinalConclusion string              `json:"final_conclusion"`
	StatusBoards    []string            `json:"status_boards"`
	TotalCircles    int                 `json:"total_circles"`
	Steps           []*XWRCAStepPayload `json:"steps"`
	Output          map[string]any      `json:"output"`
}

// XWRCAStatusResponse 查询 GET /api/v1/xw-rca/task/{id}/status 的响应
type XWRCAStatusResponse struct {
	Code int `json:"code"`
	Data struct {
		TaskID     string              `json:"task_id"`
		WorkflowID string              `json:"workflow_id"`
		Status     string              `json:"status"` // "running" | "completed" | "failed"
		CreateTime string              `json:"create_time"`
		StepCount  int                 `json:"step_count"`
		Steps      []*XWRCAStepPayload `json:"steps"`
		Result     *XWRCAResultPayload `json:"result"`
		Error      any                 `json:"error"`
	} `json:"data"`
	Msg any `json:"msg"`
}

// XWRCACancelResponse 取消 POST /api/v1/xw-rca/task/{task_id}/cancel 的响应
type XWRCACancelResponse struct {
	Code int `json:"code"`
	Data struct {
		TaskID string `json:"task_id"`
		Status string `json:"status"` // "canceled"
	} `json:"data"`
	Msg    string `json:"msg"`
	Detail string `json:"detail,omitempty"`
}
