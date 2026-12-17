package repository

import (
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gitlab.com/pml/network-digital-twin/internal/alert"
	"gitlab.com/pml/network-digital-twin/internal/user"
)

func TestUsersAndSettingsInMemory(t *testing.T) {
	c := t.Context()
	r := NewMemUserRepository()
	u, err := r.UpsertUser(c, &user.User{Username: "op"})
	require.NoError(t, err)
	v, err := r.UpsertUser(c, &user.User{Username: "op", Email: "u@example.invalid", OAuthSub: "sub", Avatar: "a", PasswordHash: "fixture"})
	require.NoError(t, err)
	require.Equal(t, u.ID, v.ID)
	require.NoError(t, r.UpdatePassword(c, u.ID, "other"))
	require.NoError(t, r.UpdateRole(c, u.ID, user.RoleViewer))
	for _, lookup := range []func() (*user.User, error){
		func() (*user.User, error) { return r.GetByID(c, u.ID) }, func() (*user.User, error) { return r.GetByUsername(c, "op") }, func() (*user.User, error) { return r.GetByOAuthSub(c, "sub") },
	} {
		got, err := lookup()
		require.NoError(t, err)
		require.Equal(t, user.RoleViewer, got.Role)
		require.Equal(t, "other", got.PasswordHash)
	}
	list, n, err := r.ListUsers(c, 10, 0)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, 1, n)
	list, _, err = r.ListUsers(c, 10, 1)
	require.NoError(t, err)
	require.Empty(t, list)
	require.NoError(t, r.DeleteUser(c, u.ID))
	_, e1 := r.GetByID(c, u.ID)
	_, e2 := r.GetByUsername(c, "op")
	_, e3 := r.GetByOAuthSub(c, "sub")
	for _, err := range []error{e1, e2, e3, r.UpdatePassword(c, u.ID, "value"), r.UpdateRole(c, u.ID, user.RoleAdmin), r.DeleteUser(c, u.ID)} {
		require.ErrorIs(t, err, ErrUserNotFound)
	}
	cfg := NewMemConfigRepository()
	_, err = cfg.Get(c, "key")
	require.ErrorIs(t, err, ErrConfigNotFound)
	require.NoError(t, cfg.Set(c, "key", []byte("{}")))
	rec, err := cfg.Get(c, "key")
	require.NoError(t, err)
	require.JSONEq(t, "{}", string(rec.Value))
	all, err := cfg.List(c)
	require.NoError(t, err)
	require.Len(t, all, 1)
}
func TestIncidentFilteringAndVisibility(t *testing.T) {
	c := t.Context()
	r := NewMemAlertRepository()
	now := time.Now()
	before, after := now.Add(-time.Hour), now.Add(time.Hour)
	yes, no := true, false
	var incidents []*alert.Incident
	for i, sev := range []alert.Severity{alert.SeverityWarning, alert.SeverityCritical, alert.SeverityMajor, alert.SeverityMinor, alert.SeverityInfo, "other", alert.SeverityMajor} {
		id := strconv.Itoa(i)
		a := &alert.NormalizedAlert{ID: id, Fingerprint: "fp" + id, Count: 3, Severity: sev, LastSeenAt: now.Add(time.Duration(i) * time.Second)}
		incidents = append(incidents, &alert.Incident{ID: id, CreatedAt: now, Status: alert.IncidentStatusOpen, HasRCAReport: i == 0, AffectedURIs: []string{"device:" + id}, Severity: sev, Alerts: []*alert.NormalizedAlert{a}})
	}
	require.NoError(t, r.SaveIncidentsBatch(c, incidents))
	require.NoError(t, r.SaveAlertsBatch(c, []*alert.NormalizedAlert{{ID: "solo", Fingerprint: "solo", LastSeenAt: now}}))
	list, err := r.ListIncidents(c, 20, "")
	require.NoError(t, err)
	require.Len(t, list, 7)
	require.Equal(t, "1", list[0].ID)
	stats, err := r.GetIncidentStats(c)
	require.NoError(t, err)
	require.EqualValues(t, 7, stats.TotalOpen)
	for _, test := range []struct {
		q alert.IncidentQueryParams
		n int
	}{
		{alert.IncidentQueryParams{Keyword: "device:0"}, 1}, {alert.IncidentQueryParams{Status: alert.IncidentStatusResolved}, 0}, {alert.IncidentQueryParams{Severity: alert.SeverityMajor}, 2}, {alert.IncidentQueryParams{PrimaryURI: "missing"}, 0}, {alert.IncidentQueryParams{StartTime: &after}, 0}, {alert.IncidentQueryParams{EndTime: &before}, 0}, {alert.IncidentQueryParams{HasRCA: &yes}, 1}, {alert.IncidentQueryParams{HasRCA: &no}, 6}, {alert.IncidentQueryParams{Page: 99}, 0},
	} {
		page, err := r.ListIncidentsPaged(c, test.q)
		require.NoError(t, err)
		require.Len(t, page.Items, test.n)
	}
	require.NoError(t, r.DismissAlert(c, "fp0", "op", now))
	require.NoError(t, r.BatchDismissAlerts(c, []string{"fp1", "2"}, "op", now))
	for _, test := range []struct {
		q alert.AlertQueryParams
		n int
	}{
		{alert.AlertQueryParams{}, 5}, {alert.AlertQueryParams{DismissedOnly: true}, 3}, {alert.AlertQueryParams{IncludeDismissed: true}, 8}, {alert.AlertQueryParams{FlappingOnly: true}, 0}, {alert.AlertQueryParams{Keyword: "solo"}, 1}, {alert.AlertQueryParams{ProviderID: "missing"}, 0}, {alert.AlertQueryParams{Severity: alert.SeverityMinor}, 1}, {alert.AlertQueryParams{StartTime: &after}, 0}, {alert.AlertQueryParams{EndTime: &before}, 0}, {alert.AlertQueryParams{Page: 99}, 0},
	} {
		page, err := r.ListAlertsPaged(c, test.q)
		require.NoError(t, err)
		require.Len(t, page.Items, test.n)
		require.Equal(t, 3, page.DismissedTotal)
	}
	require.NoError(t, r.RestoreAlert(c, "0"))
	require.NoError(t, r.BatchRestoreAlerts(c, []string{"fp1", "2"}))
	page, err := r.ListAlertsPaged(c, alert.AlertQueryParams{})
	require.NoError(t, err)
	require.Equal(t, 8, page.ActiveTotal)
	require.NoError(t, r.ResolveIncident(c, "1"))
	list, err = r.ListIncidents(c, 20, "")
	require.NoError(t, err)
	require.Equal(t, "1", list[len(list)-1].ID)
	require.NoError(t, r.DeleteIncident(c, "1"))
	require.ErrorIs(t, r.DeleteIncident(c, "1"), alert.ErrIncidentNotFound)
	cfg := alert.AggregatorConfig{FilterRules: []alert.FilterRule{{}}, Rules: []alert.CorrelationRule{{}}, ProviderDedupRules: []alert.ProviderDedupRule{{}}}
	require.NoError(t, r.SaveGovernanceConfig(c, cfg))
	require.NoError(t, r.SaveFilterRulesBatch(c, cfg.FilterRules))
	require.NoError(t, r.SaveCorrelationRulesBatch(c, cfg.Rules))
	require.NoError(t, r.SaveProviderDedupRulesBatch(c, cfg.ProviderDedupRules))
	got, err := r.GetGovernanceConfig(c)
	require.NoError(t, err)
	require.Equal(t, cfg, *got)
	filters, err := r.ListFilterRules(c)
	require.NoError(t, err)
	require.Len(t, filters, 1)
	rules, err := r.ListCorrelationRules(c)
	require.NoError(t, err)
	require.Len(t, rules, 1)
	dedup, err := r.ListProviderDedupRules(c)
	require.NoError(t, err)
	require.Len(t, dedup, 1)
}
func TestReportHistoryInMemory(t *testing.T) {
	c := t.Context()
	r := NewMemRCARepository()
	rep, err := r.CreateReport(c, &RCAReportRecord{IncidentID: "x", Status: "running"})
	require.NoError(t, err)
	pending, _, err := r.GetLatestCompletedReport(c, "x")
	require.NoError(t, err)
	require.Nil(t, pending)
	rep.Status = "completed"
	require.NoError(t, r.UpdateReport(c, rep))
	for _, state := range []string{"running", "completed"} {
		require.NoError(t, r.SaveStep(c, &RCAStepRecord{ReportID: rep.ID, Status: state}))
	}
	require.NoError(t, r.SaveReportFeedback(c, rep.ID, 5, "verified"))
	require.Error(t, r.SaveReportFeedback(c, 999, 5, "absent"))
	require.Error(t, r.UpdateReport(c, &RCAReportRecord{ID: 999}))
	for _, read := range []func() (*RCAReportRecord, []*RCAStepRecord, error){
		func() (*RCAReportRecord, []*RCAStepRecord, error) { return r.GetLatestReport(c, "x") },
		func() (*RCAReportRecord, []*RCAStepRecord, error) { return r.GetLatestCompletedReport(c, "x") },
		func() (*RCAReportRecord, []*RCAStepRecord, error) { return r.GetReportByID(c, rep.ID) },
	} {
		got, steps, err := read()
		require.NoError(t, err)
		require.Equal(t, 5, got.UserRating)
		require.Len(t, steps, 1)
		require.Equal(t, "completed", steps[0].Status)
	}
	_, _, err = r.GetReportByID(c, 999)
	require.ErrorIs(t, err, ErrRCAReportNotFound)
	all, err := r.ListReportsByIncident(c, "x")
	require.NoError(t, err)
	require.Len(t, all, 1)
	stats, err := r.GetStats(c)
	require.NoError(t, err)
	require.Len(t, stats.RootCauseDistribution, 1)
}
