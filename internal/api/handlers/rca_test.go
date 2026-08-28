package handlers_test

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"

	"gitlab.com/pml/network-digital-twin/internal/alert"
	"gitlab.com/pml/network-digital-twin/internal/api/handlers"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/service"
	"gitlab.com/pml/network-digital-twin/internal/sop"
)

type mockSOPClient struct{}

func (m *mockSOPClient) ExecuteAnalyzeStream(ctx context.Context, req sop.SOPAnalyzeRequest, onEvent func(sop.SOPStreamEvent)) error {
	nodes := []*sop.RCASOPNode{
		{ID: "node-1", Name: "拓扑分析", Category: "topology", Status: sop.NodeStatusSuccess, Summary: "拓扑正常"},
		{ID: "node-2", Name: "遥测分析", Category: "telemetry", Status: sop.NodeStatusSuccess, Summary: "遥测完成"},
		{ID: "node-3", Name: "协议分析", Category: "protocol", Status: sop.NodeStatusSuccess, Summary: "协议完成"},
	}
	for _, n := range nodes {
		onEvent(sop.SOPStreamEvent{Type: sop.EventNodeComplete, Node: n, TimestampMs: time.Now().UnixMilli()})
	}
	onEvent(sop.SOPStreamEvent{
		Type: sop.EventRCAFinished,
		Result: &sop.RCAResult{
			IncidentID:    req.IncidentID,
			RootCauseURI:  req.PrimaryURI,
			RootCauseType: "LinkFault",
			Title:         "链路中断",
			Confidence:    95,
			Nodes:         nodes,
			CompletedAt:   time.Now(),
		},
	})
	return nil
}

func (m *mockSOPClient) CancelTask(ctx context.Context, taskID string) error {
	return nil
}

func setupRCARouter() (*gin.Engine, *repository.MemAlertRepository, *repository.MemRCARepository) {
	gin.SetMode(gin.TestMode)
	r := gin.New()

	alertRepo := repository.NewMemAlertRepository()
	rcaRepo := repository.NewMemRCARepository()
	sopClient := &mockSOPClient{}
	rcaSvc := service.NewRCAService(alertRepo, rcaRepo, sopClient)
	h := handlers.NewRCAHandler(rcaSvc)

	r.GET("/api/v1/rca/analyze/stream", h.StreamAnalyzeIncident)
	r.POST("/api/v1/rca/analyze/cancel", h.CancelIncidentAnalysis)
	r.POST("/api/v1/rca/reports/:id/feedback", h.SubmitReportFeedback)

	return r, alertRepo, rcaRepo
}

func TestRCAHandler_StreamAnalyze(t *testing.T) {
	r, repo, _ := setupRCARouter()

	// 1. 准备测试 Incident
	now := time.Now()
	testInc := &alert.Incident{
		ID:           "inc-test-stream-1",
		Title:        "[interface:pe-01:ge-0-0-1] LinkDown 故障事件",
		Severity:     alert.SeverityCritical,
		PrimaryURI:   "interface:pe-01:ge-0-0-1",
		AffectedURIs: []string{"interface:pe-01:ge-0-0-1", "device:pe-01"},
		CreatedAt:    now,
		UpdatedAt:    now,
		WindowStart:  now,
		WindowEnd:    now,
		Status:       alert.IncidentStatusOpen,
	}
	_ = repo.SaveIncident(context.Background(), testInc)

	// 2. 发起 SSE 请求
	req := httptest.NewRequest(http.MethodGet, "/api/v1/rca/analyze/stream?incident_id=inc-test-stream-1", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Header().Get("Content-Type"), "text/event-stream")

	// 3. 读取 SSE 响应行
	bodyStr := w.Body.String()
	assert.NotEmpty(t, bodyStr)

	scanner := bufio.NewScanner(strings.NewReader(bodyStr))
	var eventCount int
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "data:") {
			eventCount++
		}
	}
	assert.GreaterOrEqual(t, eventCount, 4) // 包含多个节点的推进事件与完成事件
}

func TestRCAHandler_CancelAnalyze(t *testing.T) {
	r, _, _ := setupRCARouter()

	// 1. 未提供 incident_id
	req := httptest.NewRequest(http.MethodPost, "/api/v1/rca/analyze/cancel", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusBadRequest, w.Code)

	// 2. 针对不存在的 incident 取消
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/rca/analyze/cancel?incident_id=non-existent", nil)
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, req2)
	assert.Equal(t, http.StatusBadRequest, w2.Code)
}

func TestRCAHandler_SubmitFeedback(t *testing.T) {
	r, _, rcaRepo := setupRCARouter()

	// 1. 创建测试 Report
	rep, err := rcaRepo.CreateReport(context.Background(), &repository.RCAReportRecord{
		IncidentID: "inc-feedback-1",
		Title:      "测试报告",
		Status:     "completed",
	})
	assert.NoError(t, err)

	// 2. 提交有效评分 (5星 + 标签)
	body := `{"rating": 5, "feedback": "准确定位，预案有效"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/rca/reports/1/feedback", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"rating":5`)

	// 3. 验证数据已写入仓储
	savedRep, _, err := rcaRepo.GetReportByID(context.Background(), rep.ID)
	assert.NoError(t, err)
	assert.Equal(t, 5, savedRep.UserRating)
	assert.Equal(t, "准确定位，预案有效", savedRep.UserFeedback)
	assert.NotNil(t, savedRep.RatedAt)

	// 4. 无效评分测试 (6星)
	invalidBody := `{"rating": 6, "feedback": "超出范围"}`
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/rca/reports/1/feedback", strings.NewReader(invalidBody))
	req2.Header.Set("Content-Type", "application/json")
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, req2)
	assert.Equal(t, http.StatusBadRequest, w2.Code)
}

