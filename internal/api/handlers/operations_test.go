package handlers

import (
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gitlab.com/pml/network-digital-twin/internal/alert"
	"gitlab.com/pml/network-digital-twin/internal/config"
	"gitlab.com/pml/network-digital-twin/internal/connector"
	"gitlab.com/pml/network-digital-twin/internal/provider"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/service"
)

func checkOperation(t *testing.T, fn gin.HandlerFunc, id, query, body string, status int) string {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	method := "GET"
	if body != "" {
		method = "POST"
	}
	c.Request = httptest.NewRequest(method, "/test?"+query, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "id", Value: id}, {Key: "name", Value: id}}
	fn(c)
	require.Equal(t, status, w.Code, w.Body.String())
	return w.Body.String()
}
func TestMetricUnitsAndEmptySeries(t *testing.T) {
	h := NewMetricsHandler(repository.NewMemProviderRepository())
	require.Contains(t, checkOperation(t, h.QueryMetrics, "", "", "", 200), "Core-Router-01")
	for i, metric := range []string{"cpu", "memory", "temp", "disk", "traffic", "traffic_out", "loss", "jitter", "optical", "te_tunnel", "vpn_slice", "twamp"} {
		measurement, field, tag := resolveMeasurementField(metric)
		require.NotEmpty(t, measurement)
		require.NotEmpty(t, field)
		require.NotEmpty(t, tag)
		q := "target=device:PE&metric=" + metric + "&range=" + []string{"15m", "6h", "24h"}[i%3]
		res := checkOperation(t, h.QueryMetrics, "", q, "", 200)
		require.Contains(t, res, `"target":"PE"`)
		require.Contains(t, res, `"series":[]`)
		fixture := generateMockSeries("PE", metric, []string{"15m", "6h", "24h", "1h"}[i%4])
		require.NotEmpty(t, fixture)
		for _, point := range fixture {
			require.GreaterOrEqual(t, point.Value, 0.)
		}
	}
	r := buildMetricResponse("PE", "twamp", "fixture", []provider.MetricDataPoint{{Value: -1}, {Value: 1e8}, {Value: 1500}, {Value: 2}})
	require.Len(t, r.Series, 2)
	require.Equal(t, 1.8, r.Average)
	require.Equal(t, 8., buildMetricResponse("PE", "traffic", "fixture", []provider.MetricDataPoint{{Value: 1e6}}).Latest)
	require.NotNil(t, buildMetricResponse("PE", "cpu", "fixture", nil).Series)
}
func TestProviderAndSettingsHandlers(t *testing.T) {
	repo := repository.NewMemProviderRepository()
	mgr := service.NewProviderManager(repo, nil, nil)
	require.NoError(t, mgr.Start(t.Context()))
	defer mgr.StopAll()
	h := NewProviderHandler(repo, mgr)
	for _, fn := range []gin.HandlerFunc{h.GetProvider, h.TestProvider} {
		checkOperation(t, fn, "missing", "", "", 404)
	}
	for _, fn := range []gin.HandlerFunc{h.CreateProvider, h.UpdateProvider} {
		checkOperation(t, fn, "", "", "{}", 400)
	}
	data := `{"name":"sensor","provider_type":"custom","category":"metrics","config":{}}`
	checkOperation(t, h.CreateProvider, "", "", data, 200)
	items, err := repo.List(t.Context())
	require.NoError(t, err)
	var id string
	for _, item := range items {
		if item.Name == "sensor" {
			id = item.ID
		}
	}
	require.NotEmpty(t, id)
	require.Contains(t, checkOperation(t, h.ListProviders, "", "", "", 200), "sensor")
	checkOperation(t, h.GetProvider, id, "", "", 200)
	checkOperation(t, h.UpdateProvider, id, "", strings.Replace(data, "sensor", "updated", 1), 200)
	require.Contains(t, checkOperation(t, h.GetProvider, id, "", "", 200), "updated")
	checkOperation(t, h.TestProvider, id, "", "", 200)
	checkOperation(t, h.DeleteProvider, id, "", "", 200)
	checkOperation(t, h.GetProvider, id, "", "", 404)
	m := service.NewConfigManager(repository.NewMemConfigRepository(), nil, nil, "", config.Config{})
	settings := NewConfigHandler(m)
	checkOperation(t, settings.SaveConfig, "", "", `{"sync_interval":"bad"}`, 400)
	checkOperation(t, settings.SaveConfig, "", "", `{"sync_interval":"2h","rate_limit_rps":100,"rate_limit_burst":200,"cb_failure_threshold":5,"cb_cooldown_seconds":30}`, 200)
	require.Contains(t, checkOperation(t, settings.GetConfig, "", "", "", 200), "2h0m0s")
}
func TestConnectorAdminHandlers(t *testing.T) {
	repo := repository.NewMemConnectorRepository()
	require.NoError(t, repo.Upsert(t.Context(), repository.ConnectorConfigRecord{Name: "source", Type: "unknown"}))
	h := NewConnectorHandler(service.NewConnectorService(repo, connector.NewConnectorRegistry(), connector.NewConnectorFactory()))
	for _, fn := range []gin.HandlerFunc{h.TestConnector, h.UpdateConnector, h.ToggleStatus} {
		checkOperation(t, fn, "source", "", "{}", 400)
	}
	checkOperation(t, h.TestConnector, "source", "", `{"type":"unknown","config":{}}`, 500)
	checkOperation(t, h.UpdateConnector, "source", "", `{"config":{},"entity_types":[]}`, 500)
	checkOperation(t, h.ToggleStatus, "source", "", `{"enabled":false}`, 200)
	require.Contains(t, checkOperation(t, h.ListConnectors, "", "", "", 200), "disabled")
}
func TestAlertAndReportHandlers(t *testing.T) {
	a := repository.NewMemAlertRepository()
	require.NoError(t, a.SaveIncident(t.Context(), &alert.Incident{ID: "inc"}))
	h := NewAlertHandler(service.NewAlertService(nil, a))
	for _, fn := range []gin.HandlerFunc{h.ListAlerts, h.ListIncidents} {
		checkOperation(t, fn, "", "page=1&page_size=20&start_time=2026-01-01T00:00:00Z&end_time=2026-02-01T00:00:00Z&has_rca=false&flapping=true&dismissed=true&provider_name=site", "", 200)
		checkOperation(t, fn, "", "limit=3&flapping_only=1&dismissed_only=1&include_dismissed=1", "", 200)
	}
	for _, fn := range []gin.HandlerFunc{h.GetIncident, h.ResolveIncident, h.DeleteIncident, h.DismissAlert, h.RestoreAlert} {
		checkOperation(t, fn, "", "", "", 400)
		checkOperation(t, fn, "missing", "", "", 404)
	}
	for _, fn := range []gin.HandlerFunc{h.BatchDismissAlerts, h.BatchRestoreAlerts} {
		checkOperation(t, fn, "", "", "{}", 400)
		checkOperation(t, fn, "", "", `{"identifiers":[]}`, 400)
		checkOperation(t, fn, "", "", `{"identifiers":["absent"]}`, 200)
	}
	checkOperation(t, h.GetIncidentStats, "", "", "", 200)
	checkOperation(t, h.GetConfig, "", "", "", 200)
	checkOperation(t, h.UpdateConfig, "", "", "{", 400)
	checkOperation(t, h.UpdateConfig, "", "", "{}", 200)
	checkOperation(t, h.IngestAlerts, "", "", "{", 400)
	checkOperation(t, h.IngestAlerts, "", "", "", 400)
	checkOperation(t, h.GetIncident, "inc", "", "", 200)
	checkOperation(t, h.ResolveIncident, "inc", "", "", 200)
	checkOperation(t, h.DeleteIncident, "inc", "", "", 200)
	repo := repository.NewMemRCARepository()
	rep, err := repo.CreateReport(t.Context(), &repository.RCAReportRecord{IncidentID: "inc", Status: "completed"})
	require.NoError(t, err)
	id := strconv.FormatInt(rep.ID, 10)
	r := NewRCAHandler(service.NewRCAService(a, repo, nil))
	for _, fn := range []gin.HandlerFunc{r.ListReports, r.StreamAnalyzeIncident, r.CancelIncidentAnalysis, r.GetReportDetail, r.SubmitReportFeedback} {
		checkOperation(t, fn, "bad", "", "", 400)
	}
	checkOperation(t, r.ListReports, "", "incident_id=inc", "", 200)
	checkOperation(t, r.GetReportDetail, id, "", "", 200)
	checkOperation(t, r.GetReportDetail, "999", "", "", 404)
	checkOperation(t, r.CancelIncidentAnalysis, "", "incident_id=inc", "", 400)
	checkOperation(t, r.SubmitReportFeedback, id, "", "{}", 400)
	checkOperation(t, r.SubmitReportFeedback, id, "", `{"rating":7}`, 400)
	checkOperation(t, r.SubmitReportFeedback, id, "", `{"rating":4}`, 200)
	checkOperation(t, r.GetRCAStats, "", "", "", 200)
}
