package handlers_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/alert"
	"gitlab.com/pml/network-digital-twin/internal/api/handlers"
	"gitlab.com/pml/network-digital-twin/internal/api/response"
	"gitlab.com/pml/network-digital-twin/internal/service"
)

func setupAlertRouter() (*gin.Engine, *service.AlertService) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	alertSvc := service.NewAlertService(nil, nil)
	h := handlers.NewAlertHandler(alertSvc)

	r.POST("/api/v1/alerts/ingest", h.IngestAlerts)
	r.GET("/api/v1/alerts/config", h.GetConfig)
	r.PUT("/api/v1/alerts/config", h.UpdateConfig)
	r.GET("/api/v1/incidents", h.ListIncidents)
	r.GET("/api/v1/incidents/:id", h.GetIncident)
	r.POST("/api/v1/incidents/:id/resolve", h.ResolveIncident)

	return r, alertSvc
}

func TestAlertHandler_IngestAndQuery(t *testing.T) {
	r, _ := setupAlertRouter()

	// 1. Ingest 单条告警
	singleAlert := alert.RawAlert{
		Source:     "prometheus",
		Name:       "HighTemperature",
		Severity:   alert.SeverityCritical,
		EntityName: "core-switch-01",
		Labels: map[string]string{
			"device": "core-switch-01",
		},
	}
	body, _ := json.Marshal(singleAlert)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/alerts/ingest", bytes.NewReader(body))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Code int              `json:"code"`
		Data []alert.Incident `json:"data"`
	}
	err := json.Unmarshal(w.Body.Bytes(), &resp)
	require.NoError(t, err)
	assert.Equal(t, int(response.CodeSuccess), resp.Code)
	assert.Len(t, resp.Data, 1)

	incidentID := resp.Data[0].ID

	// 2. GET /api/v1/incidents 列表
	reqList := httptest.NewRequest(http.MethodGet, "/api/v1/incidents", nil)
	wList := httptest.NewRecorder()
	r.ServeHTTP(wList, reqList)

	assert.Equal(t, http.StatusOK, wList.Code)

	// 3. GET /api/v1/incidents/:id
	reqGet := httptest.NewRequest(http.MethodGet, "/api/v1/incidents/"+incidentID, nil)
	wGet := httptest.NewRecorder()
	r.ServeHTTP(wGet, reqGet)

	assert.Equal(t, http.StatusOK, wGet.Code)

	// 4. POST /api/v1/incidents/:id/resolve
	reqResolve := httptest.NewRequest(http.MethodPost, "/api/v1/incidents/"+incidentID+"/resolve", nil)
	wResolve := httptest.NewRecorder()
	r.ServeHTTP(wResolve, reqResolve)

	assert.Equal(t, http.StatusOK, wResolve.Code)

	// 5. GET /api/v1/alerts/config
	reqCfg := httptest.NewRequest(http.MethodGet, "/api/v1/alerts/config", nil)
	wCfg := httptest.NewRecorder()
	r.ServeHTTP(wCfg, reqCfg)
	assert.Equal(t, http.StatusOK, wCfg.Code)

	// 6. PUT /api/v1/alerts/config
	newCfg := alert.AggregatorConfig{
		ProviderDedupRules: []alert.ProviderDedupRule{
			{
				ID:                 "pdedup-put-test",
				ProviderID:         "prov-kafka-alert",
				Enabled:            true,
				DedupWindowMinutes: 10,
				FingerprintFields:  []string{"source", "name", "entity_uri", "severity"},
			},
		},
	}
	cfgBytes, _ := json.Marshal(newCfg)
	reqPutCfg := httptest.NewRequest(http.MethodPut, "/api/v1/alerts/config", bytes.NewReader(cfgBytes))
	wPutCfg := httptest.NewRecorder()
	r.ServeHTTP(wPutCfg, reqPutCfg)
	assert.Equal(t, http.StatusOK, wPutCfg.Code)
}
