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
	"gitlab.com/pml/network-digital-twin/internal/config"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/service"
	"gitlab.com/pml/network-digital-twin/internal/sop"
)

func setupRCARouter() (*gin.Engine, *repository.MemAlertRepository, *repository.MemRCARepository) {
	gin.SetMode(gin.TestMode)
	r := gin.New()

	alertRepo := repository.NewMemAlertRepository()
	rcaRepo := repository.NewMemRCARepository()
	cfg := config.SOPConfig{
		Enabled:        false, // 使用本地确定性 fallback
		TimeoutSeconds: 5,
	}
	sopClient := sop.NewHTTPClient(cfg)
	rcaSvc := service.NewRCAService(alertRepo, rcaRepo, sopClient)
	h := handlers.NewRCAHandler(rcaSvc)

	r.GET("/api/v1/rca/analyze/stream", h.StreamAnalyzeIncident)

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
	assert.GreaterOrEqual(t, eventCount, 5) // 至少包含了多个节点的推进事件
}
