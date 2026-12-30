package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/api/middleware"
	"gitlab.com/pml/network-digital-twin/internal/api/response"
	"gitlab.com/pml/network-digital-twin/internal/bastion"
	"gitlab.com/pml/network-digital-twin/internal/config"
	"gitlab.com/pml/network-digital-twin/internal/events"
	"gitlab.com/pml/network-digital-twin/internal/provider"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/service"
	"gitlab.com/pml/network-digital-twin/internal/snapshot"
)

type stubSyncErrService struct{ err error }

func (s stubSyncErrService) FullSync(context.Context) (*service.SyncResult, error) {
	return nil, s.err
}
func (s stubSyncErrService) HandleWebhook(context.Context, events.SyncEvent) error { return nil }
func (s stubSyncErrService) GetSyncLogs(context.Context, int) ([]repository.SyncLogRecord, error) {
	return nil, nil
}

func TestSyncHandler_ConflictErrorsReturn409(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for name, err := range map[string]error{
		"baseline_changed": service.ErrSyncBaselineChanged,
		"no_upstream":      service.ErrSyncNoUpstreamData,
	} {
		t.Run(name, func(t *testing.T) {
			r := gin.New()
			h := NewSyncHandler(stubSyncErrService{err: err})
			r.POST("/api/v1/sync", h.FullSync)

			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/sync", nil))
			require.Equal(t, http.StatusConflict, w.Code)

			var body response.Response
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			require.Equal(t, response.CodeSyncConflict, body.Code)
		})
	}
}

func TestSyncHandler_WebhookLimits(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h := NewSyncHandler(stubSyncErrService{})
	r.POST("/api/v1/sync/webhook", h.Webhook)

	t.Run("payload_too_large", func(t *testing.T) {
		huge := `{"action":"update","entity_type":"Device","data":[{"hostname":"` + strings.Repeat("a", maxWebhookBodyBytes+1024) + `"}]}`
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/sync/webhook", strings.NewReader(huge)))
		require.Equal(t, http.StatusRequestEntityTooLarge, w.Code)

		var body response.Response
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		require.Equal(t, response.CodeSyncPayloadTooLarge, body.Code)
	})

	t.Run("batch_items_too_many", func(t *testing.T) {
		uris := make([]string, maxWebhookBatchItems+1)
		for i := range uris {
			uris[i] = "device:d"
		}
		payload, _ := json.Marshal(map[string]any{"action": "delete", "uris": uris})
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/sync/webhook", bytes.NewReader(payload)))
		require.Equal(t, http.StatusBadRequest, w.Code)
	})
}

func TestCircuitBreaker_501DoesNotTripBreaker(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.CircuitBreaker(3, 30*time.Second))
	r.GET("/unsupported", func(c *gin.Context) {
		response.Fail(c, http.StatusNotImplemented, response.CodeDeviceUnsupported, "not implemented")
	})
	r.GET("/ok", func(c *gin.Context) {
		response.OK(c, gin.H{"ok": true})
	})

	for range 6 {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/unsupported", nil))
		require.Equal(t, http.StatusNotImplemented, w.Code)
	}

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ok", nil))
	require.Equal(t, http.StatusOK, w.Code, "501 must not trip the circuit breaker")
}

func TestAlertHandler_IngestRejectsMissingRequiredFields(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h := NewAlertHandler(service.NewAlertService(nil, repository.NewMemAlertRepository()))
	r.POST("/api/v1/alerts/ingest", h.IngestAlerts)

	for _, payload := range []string{`{}`, `[]`, `[{"source":"prometheus"}]`, `[{"name":"LinkDown"}]`} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/alerts/ingest", strings.NewReader(payload)))
		require.Equal(t, http.StatusBadRequest, w.Code, "payload=%s", payload)
	}
}

type stubLocator struct {
	found map[string]string
}

func (s stubLocator) ResolveDevice(_ context.Context, uid string) (string, string, error) {
	if ip, ok := s.found[uid]; ok {
		return uid, ip, nil
	}
	return "", "", errors.New("not found")
}

func TestWebSSH_IssueTicketChecksDeviceExistence(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := repository.NewMemBastionRepository()
	require.NoError(t, repo.UpsertDeviceExtAttr(context.Background(), &repository.DeviceExtAttr{
		DeviceUID:      "OVERRIDE-01",
		MgmtIPOverride: "192.0.2.99",
	}))
	tickets := bastion.NewTicketStore(30 * time.Second)
	defer tickets.Close()

	h := NewWebSSHHandler(repo, stubLocator{found: map[string]string{"PE-01": "10.0.0.1"}}, tickets, config.BastionConfig{}, nil)
	r := gin.New()
	r.POST("/api/v1/webssh/tickets", h.IssueTicket)

	// 不存在的设备返回 404
	w1 := httptest.NewRecorder()
	r.ServeHTTP(w1, httptest.NewRequest(http.MethodPost, "/api/v1/webssh/tickets", strings.NewReader(`{"device_uid":"SN-NOT-EXIST"}`)))
	require.Equal(t, http.StatusNotFound, w1.Code)

	// 存在的设备返回 200
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, httptest.NewRequest(http.MethodPost, "/api/v1/webssh/tickets", strings.NewReader(`{"device_uid":"PE-01"}`)))
	require.Equal(t, http.StatusOK, w2.Code)

	// 仅配置 mgmt_ip_override 的设备也返回 200
	w3 := httptest.NewRecorder()
	r.ServeHTTP(w3, httptest.NewRequest(http.MethodPost, "/api/v1/webssh/tickets", strings.NewReader(`{"device_uid":"OVERRIDE-01"}`)))
	require.Equal(t, http.StatusOK, w3.Code)
}

func TestTopologyHandler_InvalidLabelReturns400(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := service.NewAnalysisService(nil, nil)
	h := NewTopologyHandler(svc, nil)
	r := gin.New()
	r.GET("/api/v1/topology", h.QueryTopology)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/topology?label=%E4%B8%AD%E6%96%87", nil))
	require.Equal(t, http.StatusBadRequest, w.Code)

	var body response.Response
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Equal(t, response.CodeTopologyBadRequest, body.Code)
}

type nilProviderRepo struct{ repository.ProviderRepository }

func (nilProviderRepo) List(context.Context) ([]provider.DataProvider, error) { return nil, nil }

type nilSnapshotSvc struct{ snapshotService }

func (nilSnapshotSvc) List(context.Context) ([]snapshot.SnapshotMeta, error) { return nil, nil }
func (nilSnapshotSvc) ActiveSnapshot() string                                { return "" }

type nilDeviceConfigRepo struct {
	repository.DeviceConfigRepository
}

func (nilDeviceConfigRepo) ListConfigHistory(context.Context, string, int) ([]repository.DeviceConfigHistory, error) {
	return nil, nil
}

type syncLogsStubService struct {
	stubSyncErrService
	logs []repository.SyncLogRecord
}

func (s syncLogsStubService) GetSyncLogs(context.Context, int) ([]repository.SyncLogRecord, error) {
	return s.logs, nil
}

func TestHandlers_EmptyListsNeverSerializeAsNull(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("providers_empty", func(t *testing.T) {
		r := gin.New()
		h := NewProviderHandler(nilProviderRepo{}, nil)
		r.GET("/api/v1/providers", h.ListProviders)

		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/providers", nil))
		require.Equal(t, http.StatusOK, w.Code)
		require.Contains(t, w.Body.String(), `"data":[]`)
	})

	t.Run("snapshots_empty", func(t *testing.T) {
		r := gin.New()
		h := NewSnapshotHandler(nilSnapshotSvc{})
		r.GET("/api/v1/snapshot", h.ListSnapshots)

		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/snapshot", nil))
		require.Equal(t, http.StatusOK, w.Code)
		require.Contains(t, w.Body.String(), `"snapshots":[]`)
	})

	t.Run("device_config_history_empty", func(t *testing.T) {
		r := gin.New()
		h := NewDeviceConfigHandler(nilDeviceConfigRepo{})
		r.GET("/api/v1/devices/config/history", h.GetConfigHistory)

		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/devices/config/history?uri=device:PE-01", nil))
		require.Equal(t, http.StatusOK, w.Code)
		require.Contains(t, w.Body.String(), `"history":[]`)
	})

	t.Run("sync_logs_empty_and_warnings", func(t *testing.T) {
		r := gin.New()
		hEmpty := NewSyncHandler(syncLogsStubService{logs: nil})
		r.GET("/api/v1/sync/logs/empty", hEmpty.GetSyncLogs)

		w1 := httptest.NewRecorder()
		r.ServeHTTP(w1, httptest.NewRequest(http.MethodGet, "/api/v1/sync/logs/empty", nil))
		require.Equal(t, http.StatusOK, w1.Code)
		require.Contains(t, w1.Body.String(), `"logs":[]`)

		hOne := NewSyncHandler(syncLogsStubService{
			logs: []repository.SyncLogRecord{{ID: 1, SyncType: "full", Status: "success", Warnings: nil}},
		})
		r.GET("/api/v1/sync/logs/one", hOne.GetSyncLogs)

		w2 := httptest.NewRecorder()
		r.ServeHTTP(w2, httptest.NewRequest(http.MethodGet, "/api/v1/sync/logs/one", nil))
		require.Equal(t, http.StatusOK, w2.Code)
		require.Contains(t, w2.Body.String(), `"Warnings":[]`)
	})
}
