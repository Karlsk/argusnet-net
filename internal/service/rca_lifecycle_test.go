package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gitlab.com/pml/network-digital-twin/internal/alert"
	"gitlab.com/pml/network-digital-twin/internal/config"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/sop"
)

type scriptedSOP struct {
	sop.Client
	fail bool
}

func (s scriptedSOP) ExecuteAnalyzeStream(_ context.Context, _ sop.SOPAnalyzeRequest, emit func(sop.SOPStreamEvent)) error {
	if s.fail {
		emit(sop.SOPStreamEvent{Type: sop.EventError, Error: "aborted"})
		return errors.New("aborted")
	}
	emit(sop.SOPStreamEvent{Type: sop.EventTaskSubmitted, TaskID: "task"})
	for _, status := range []sop.RCANodeStatus{sop.NodeStatusRunning, sop.NodeStatusCompleted} {
		emit(sop.SOPStreamEvent{Type: sop.EventNodeComplete, Node: &sop.RCASOPNode{ID: "check", Stage: "topology", SubWorkflowID: "sub", Status: status}})
	}
	emit(sop.SOPStreamEvent{Type: sop.EventRCAFinished, Result: &sop.RCAResult{Description: "link down"}})
	return nil
}
func TestReportReplayAndFeedback(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	a, r := repository.NewMemAlertRepository(), repository.NewMemRCARepository()
	inc := &alert.Incident{ID: "case", PrimaryURI: "device:x"}
	require.NoError(t, a.SaveIncident(ctx, inc))
	s := NewRCAService(a, r, scriptedSOP{})
	require.Error(t, s.StartAutoAnalysis(ctx, nil))
	require.Error(t, s.AnalyzeIncidentStream(ctx, "absent", false, func(sop.SOPStreamEvent) {}))
	for _, force := range []bool{true, false} {
		var last sop.SOPStreamEvent
		require.NoError(t, s.AnalyzeIncidentStream(ctx, inc.ID, force, func(e sop.SOPStreamEvent) { last = e }))
		require.Equal(t, sop.EventRCAFinished, last.Type)
		require.NotNil(t, last.Result)
	}
	require.NoError(t, s.StartAutoAnalysis(ctx, inc))
	reports, err := s.ListIncidentReports(ctx, inc.ID)
	require.NoError(t, err)
	require.Len(t, reports, 1)
	id := reports[0].ID
	require.Error(t, s.SubmitReportFeedback(ctx, id, 6, "bad"))
	require.NoError(t, s.SubmitReportFeedback(ctx, id, 5, "verified"))
	res, nodes, err := s.GetReportDetail(ctx, id)
	require.NoError(t, err)
	require.Equal(t, 5, res.UserRating)
	require.Len(t, nodes, 1)
	require.Equal(t, "sub", nodes[0].SubWorkflowID)
	_, err = s.GetStats(ctx)
	require.NoError(t, err)
	require.Error(t, s.CancelIncidentAnalysis(ctx, inc.ID))
	cm := NewConfigManager(repository.NewMemConfigRepository(), nil, nil, "", config.Config{})
	s.SetConfigManager(cm)
	for _, mode := range []string{"ai", "hybrid", "other"} {
		cm.current.RCAStrategy = mode
		require.Error(t, s.StartAutoAnalysis(ctx, inc))
		require.Error(t, s.AnalyzeIncidentStream(ctx, inc.ID, true, func(e sop.SOPStreamEvent) { require.Equal(t, sop.EventError, e.Type) }))
	}
}
func TestManualCancellationPersistsAndNotifies(t *testing.T) {
	ctx := t.Context()
	a, r := repository.NewMemAlertRepository(), repository.NewMemRCARepository()
	s := NewRCAService(a, r, scriptedSOP{fail: true})
	inc := &alert.Incident{ID: "incident", Title: "link"}
	require.NoError(t, a.SaveIncident(ctx, inc))
	require.Error(t, s.CancelIncidentAnalysis(ctx, inc.ID))
	report, err := r.CreateReport(ctx, &repository.RCAReportRecord{IncidentID: inc.ID, Status: "running"})
	require.NoError(t, err)
	ch := make(chan sop.SOPStreamEvent, 1)
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	task := &rcaActiveTask{reportID: report.ID, cancel: cancel, listeners: map[chan sop.SOPStreamEvent]struct{}{ch: {}}, nodes: []*sop.RCASOPNode{{ID: "step", Status: sop.NodeStatusRunning}}}
	s.tasks[inc.ID] = task
	require.Same(t, task, s.getOrCreateTask(ctx, inc, false))
	require.NoError(t, s.CancelIncidentAnalysis(ctx, inc.ID))
	require.ErrorIs(t, child.Err(), context.Canceled)
	require.Len(t, ch, 1)
	require.Equal(t, sop.EventError, (<-ch).Type)
	saved, _, err := r.GetReportByID(ctx, report.ID)
	require.NoError(t, err)
	require.Equal(t, "failed", saved.Status)
	failed := &rcaActiveTask{reportID: report.ID}
	s.runBackgroundTask(ctx, inc, failed)
	require.Error(t, failed.err)
	empty := NewRCAService(a, nil, nil)
	_, _, err = empty.GetReportDetail(ctx, 0)
	require.ErrorIs(t, err, repository.ErrRCAReportNotFound)
	require.Error(t, empty.SubmitReportFeedback(ctx, 1, 1, ""))
	_, err = empty.ListIncidentReports(ctx, inc.ID)
	require.NoError(t, err)
}
