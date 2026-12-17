package repository

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPGReportReadModels(t *testing.T) {
	c := t.Context()
	now := time.Now()
	rep := resultRow("from rca_reports", 1, "inc", "job", "workflow", "device:pe", "link", "title", "conclusion", 95, []byte(`["device:pe"]`), "repair", "completed", 25, 4, "review", now, now, now)
	step := resultRow("from rca_steps", 2, 1, "inc", 1, "step", "check", "topology", "tool", "lookup", "model", "completed", "summary", []byte(`{"stage":"test"}`), []byte(`["ok"]`), 10, now)
	latest := resultRow(step.fragment, step.rows[0]...)
	latest.rows[0] = append([]any{}, latest.rows[0]...)
	latest.rows[0][13] = []string{"ok"}
	empty := command("from rca_reports")
	pool := scriptedPool(t, resultRow("insert into rca_reports", 1, now), resultRow("insert into rca_steps", 2, now), command("update rca_reports"), command("user_rating"),
		rep, latest, rep, step, rep, step, rep, empty, empty, empty,
		resultRow("count(distinct incident_id)", 3, 2, 4, 25, 4.), resultRow("group by", "link", 2))
	r := NewPGRCARepository(pool)
	saved, err := r.CreateReport(c, &RCAReportRecord{IncidentID: "inc"})
	require.NoError(t, err)
	require.EqualValues(t, 1, saved.ID)
	s := &RCAStepRecord{ReportID: saved.ID}
	require.NoError(t, r.SaveStep(c, s))
	require.EqualValues(t, 2, s.ID)
	saved.Status = "completed"
	require.NoError(t, r.UpdateReport(c, saved))
	require.NoError(t, r.SaveReportFeedback(c, 1, 4, "review"))
	for _, read := range []func() (*RCAReportRecord, []*RCAStepRecord, error){
		func() (*RCAReportRecord, []*RCAStepRecord, error) { return r.GetLatestReport(c, "inc") },
		func() (*RCAReportRecord, []*RCAStepRecord, error) { return r.GetLatestCompletedReport(c, "inc") },
		func() (*RCAReportRecord, []*RCAStepRecord, error) { return r.GetReportByID(c, 1) },
	} {
		got, steps, err := read()
		require.NoError(t, err)
		require.Equal(t, []string{"device:pe"}, got.ImpactScope)
		require.Len(t, steps, 1)
		require.Equal(t, "test", steps[0].Details["stage"])
		require.Equal(t, []string{"ok"}, steps[0].Logs)
	}
	all, err := r.ListReportsByIncident(c, "inc")
	require.NoError(t, err)
	require.Len(t, all, 1)
	require.Equal(t, 4, all[0].UserRating)
	miss, _, err := r.GetLatestReport(c, "absent")
	require.NoError(t, err)
	require.Nil(t, miss)
	miss, _, err = r.GetLatestCompletedReport(c, "absent")
	require.NoError(t, err)
	require.Nil(t, miss)
	_, _, err = r.GetReportByID(c, 999)
	require.ErrorIs(t, err, ErrRCAReportNotFound)
	stats, err := r.GetStats(c)
	require.NoError(t, err)
	require.EqualValues(t, 50, stats.CoverageRate)
	require.Len(t, stats.RootCauseDistribution, 1)
}
