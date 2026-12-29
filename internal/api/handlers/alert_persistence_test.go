package handlers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/alert"
	"gitlab.com/pml/network-digital-twin/internal/api/handlers"
	"gitlab.com/pml/network-digital-twin/internal/api/response"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/service"
)

// errAlertStorage 是落库故障的哨兵错误。
var errAlertStorage = errors.New("storage is unavailable")

// failingAlertRepo 让指定的批量落库失败，其余沿用内存仓储。
// 方法用指针接收器：测试中途翻转失败开关时，服务里持有的仍是同一个仓储。
type failingAlertRepo struct {
	repository.AlertRepository
	failAlerts    atomic.Bool
	failIncidents atomic.Bool
}

func (r *failingAlertRepo) SaveAlertsBatch(_ context.Context, _ []*alert.NormalizedAlert) error {
	if r.failAlerts.Load() {
		return errAlertStorage
	}
	return nil
}

func (r *failingAlertRepo) SaveIncidentsBatch(_ context.Context, _ []*alert.Incident) error {
	if r.failIncidents.Load() {
		return errAlertStorage
	}
	return nil
}

// TestAlertHandler_IngestPersistenceFailureReturns500 验证告警落库失败时接入接口回 500：
// 对端（Prometheus、Controller 等 Webhook）据此重试。此前落库失败只记日志、照样回 200，
// 告警丢了，而对端以为已经收下。
func TestAlertHandler_IngestPersistenceFailureReturns500(t *testing.T) {
	cases := []struct {
		name          string
		failAlerts    bool
		failIncidents bool
	}{
		{name: "alerts_fail", failAlerts: true},
		{name: "incidents_fail", failIncidents: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			repo := &failingAlertRepo{AlertRepository: repository.NewMemAlertRepository()}
			repo.failAlerts.Store(tc.failAlerts)
			repo.failIncidents.Store(tc.failIncidents)
			r := gin.New()
			r.POST("/api/v1/alerts/ingest", handlers.NewAlertHandler(service.NewAlertService(nil, repo)).IngestAlerts)

			body, err := json.Marshal(alert.RawAlert{
				Source: "prometheus", Name: "LinkDown", Severity: alert.SeverityCritical,
				EntityName: "pe1", Labels: map[string]string{"device": "pe1"},
			})
			require.NoError(t, err)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/alerts/ingest", bytes.NewReader(body)))

			require.Equal(t, http.StatusInternalServerError, w.Code)
			var resp struct {
				Code response.ErrorCode `json:"code"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
			require.Equal(t, response.CodeInternalError, resp.Code)
		})
	}
}

// TestAlertHandler_IngestPersistenceRecoversAfterFailure 验证存储恢复后对端重试同一批告警能拿到 200。
func TestAlertHandler_IngestPersistenceRecoversAfterFailure(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &failingAlertRepo{AlertRepository: repository.NewMemAlertRepository()}
	repo.failAlerts.Store(true)
	r := gin.New()
	r.POST("/api/v1/alerts/ingest", handlers.NewAlertHandler(service.NewAlertService(nil, repo)).IngestAlerts)

	body, err := json.Marshal(alert.RawAlert{
		Source: "prometheus", Name: "LinkDown", Severity: alert.SeverityCritical,
		EntityName: "pe1", Labels: map[string]string{"device": "pe1"},
	})
	require.NoError(t, err)
	post := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/alerts/ingest", bytes.NewReader(body)))
		return w
	}
	require.Equal(t, http.StatusInternalServerError, post().Code)

	repo.failAlerts.Store(false) // 存储恢复，对端重试
	require.Equal(t, http.StatusOK, post().Code)
}
