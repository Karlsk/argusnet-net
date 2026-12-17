package repository

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gitlab.com/pml/network-digital-twin/internal/alert"
)

func TestPGIncidentJoinsAndFilters(t *testing.T) {
	c := t.Context()
	now := time.Now()
	yes, no := true, false
	incident := resultRow("from incidents", "i", "incident", "critical", "device:pe", []string{"device:pe"}, "rule", "key", "open", now, now, now, now, 1)
	fields := []any{"a", "fp", "p", "source", "device:pe", "Device", "controller", "LinkDown", "critical", 2, 0, []byte(`{"site":"a"}`), "link", now, now, now, "op"}
	detail := resultRow("from incident_alerts", fields...)
	batch := resultRow("from incident_alerts", append([]any{"i"}, fields...)...)
	feed := resultRow("from incident_alerts", append(fields, "i", "incident")...)
	p := scriptedPool(t, incident, detail, command("from incidents"),
		resultRow("exists", 1), incident, batch, resultRow("not exists", 0), command("from incidents"),
		resultRow("count(*)", 0), command("from incidents"),
		resultRow("dismissed_at", 0, 1), resultRow("lower(ia.name) like", 1), feed,
		resultRow("dismissed_at", 0, 1), resultRow("count(*)", 0), command("from incident_alerts"),
		pgReply{"group by severity", [][]any{{"critical", 1}, {"major", 1}, {"warning", 1}, {"info", 1}}}, resultRow("sum(count)", 8),
		command("update incidents"), command("delete from incidents"))
	r := NewPGAlertRepository(p)
	got, err := r.GetIncident(c, "i")
	require.NoError(t, err)
	require.Len(t, got.Alerts, 1)
	require.Equal(t, "a", got.Alerts[0].Labels["site"])
	_, err = r.GetIncident(c, "absent")
	require.ErrorIs(t, err, alert.ErrIncidentNotFound)
	page, err := r.ListIncidentsPaged(c, alert.IncidentQueryParams{Status: alert.IncidentStatusOpen, PrimaryURI: "device:pe", Severity: alert.SeverityCritical, Keyword: "incident", StartTime: &now, EndTime: &now, HasRCA: &yes})
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	require.Len(t, page.Items[0].Alerts, 1)
	require.True(t, page.Items[0].HasRCAReport)
	page, err = r.ListIncidentsPaged(c, alert.IncidentQueryParams{HasRCA: &no})
	require.NoError(t, err)
	require.Empty(t, page.Items)
	all, err := r.ListIncidents(c, 20, "")
	require.NoError(t, err)
	require.Empty(t, all)
	alerts, err := r.ListAlertsPaged(c, alert.AlertQueryParams{DismissedOnly: true, FlappingOnly: true, Keyword: "link", Severity: alert.SeverityCritical, ProviderID: "p", StartTime: &now, EndTime: &now})
	require.NoError(t, err)
	require.Len(t, alerts.Items, 1)
	require.Equal(t, "i", alerts.Items[0].IncidentID)
	empty, err := r.ListAlertsPaged(c, alert.AlertQueryParams{IncludeDismissed: true})
	require.NoError(t, err)
	require.NotNil(t, empty.Items)
	stats, err := r.GetIncidentStats(c)
	require.NoError(t, err)
	require.EqualValues(t, 4, stats.TotalOpen)
	require.EqualValues(t, 50, stats.NoiseReductionRate)
	require.NoError(t, r.ResolveIncident(c, "i"))
	require.NoError(t, r.DeleteIncident(c, "i"))
}
func TestPGIncidentBatchBoundaries(t *testing.T) {
	c := t.Context()
	p := scriptedPool(t, command("begin"), command("insert into incidents"), command("insert into incident_alerts"), command("commit"),
		command("begin"), command("insert into incident_alerts"), command("delete from incident_alerts"), command("insert into incident_alerts"), command("commit"),
		command("update incident_alerts"), command("update incident_alerts"), command("update incident_alerts"), command("update incident_alerts"))
	r := NewPGAlertRepository(p)
	require.NoError(t, r.SaveIncident(c, nil))
	require.NoError(t, r.SaveIncidentsBatch(c, nil))
	require.NoError(t, r.SaveAlertsBatch(c, nil))
	a := &alert.NormalizedAlert{IncidentID: "i", Fingerprint: "fp"}
	require.NoError(t, r.SaveIncident(c, &alert.Incident{ID: "i", Alerts: []*alert.NormalizedAlert{nil, a}}))
	require.NoError(t, r.SaveAlertsBatch(c, []*alert.NormalizedAlert{nil, a, {Fingerprint: "unassigned"}}))
	require.NoError(t, r.DismissAlert(c, "fp", "op", time.Now()))
	require.NoError(t, r.RestoreAlert(c, "fp"))
	for _, ids := range [][]string{nil, {"fp"}} {
		require.NoError(t, r.BatchDismissAlerts(c, ids, "op", time.Now()))
		require.NoError(t, r.BatchRestoreAlerts(c, ids))
	}
}
func TestPGGovernanceRules(t *testing.T) {
	c := t.Context()
	names := []string{"link"}
	script := []pgReply{
		resultRow("from alert_filter_rules", "f", "filter", true, names, names, names, []string{"critical"}, "pe", []byte(`{"site":"a"}`), "drop", "desc"),
		resultRow("from alert_correlation_rules", "r", "rule", true, names, names, "test", "device", 5, "desc"),
		resultRow("from alert_dedup_rules", "d", "provider", true, 10, names, names, "desc"),
		resultRow("from system_configs", []byte(`"ignore"`)),
	}
	for _, table := range []string{"alert_filter_rules", "alert_correlation_rules", "alert_dedup_rules"} {
		script = append(script, command("begin"), command("truncate table "+table), command("insert into "+table), command("commit"))
	}
	script = append(script, command("insert into system_configs"))
	r := NewPGAlertRepository(scriptedPool(t, script...))
	cfg, err := r.GetGovernanceConfig(c)
	require.NoError(t, err)
	require.Len(t, cfg.FilterRules, 1)
	require.Len(t, cfg.ProviderDedupRules, 1)
	require.Len(t, cfg.Rules, 1)
	require.Equal(t, "f", cfg.FilterRules[0].ID)
	require.NoError(t, r.SaveGovernanceConfig(c, *cfg))
}
