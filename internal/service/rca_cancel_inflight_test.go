package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/alert"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/sop"
)

// writeMethods 返回各次写入的方法名，按发生顺序。
func writeMethods(writes []ctxWrite) []string {
	methods := make([]string, len(writes))
	for i, w := range writes {
		methods[i] = w.method
	}
	return methods
}

// TestRCABackgroundTask_ManualCancelStopsRunningAnalysis 钉住排障进行中被人工中止的完整流程：
// 正在运行的排障流随中止结束，SOP 平台收到取消请求，落库的是人工中止的结论与被中止的步骤；
// 排障流因取消而返回的错误不能再把报告改写成“异常中断”。
func TestRCABackgroundTask_ManualCancelStopsRunningAnalysis(t *testing.T) {
	alertRepo := repository.NewMemAlertRepository()
	rcaRepo := ctxAwareRCARepo{RCARepository: repository.NewMemRCARepository(), writeLog: newWriteLog()}
	inc := &alert.Incident{ID: "inc-cancel-running", Title: "link", PrimaryURI: "device:x"}
	require.NoError(t, alertRepo.SaveIncident(t.Context(), inc))
	sopClient := &gateSOP{
		running: make(chan struct{}),
		stream:  make(chan context.Context, 1),
		cancels: make(chan ctxWrite, 1),
	}
	s := NewRCAService(alertRepo, rcaRepo, sopClient)

	report, err := rcaRepo.CreateReport(t.Context(), &repository.RCAReportRecord{IncidentID: inc.ID, Status: "running"})
	require.NoError(t, err)
	drainWrites(rcaRepo.writeLog) // 之后只统计中止流程自己的写入

	reqCtx, cancelReq := context.WithCancel(traceCtx(t.Context(), "trace-cancel-running"))
	defer cancelReq()
	task := &rcaActiveTask{reportID: report.ID, listeners: make(map[chan sop.SOPStreamEvent]struct{})}
	s.tasks[inc.ID] = task
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.runBackgroundTask(reqCtx, inc, task)
	}()

	// 排障流已提交任务并进入第一个节点
	select {
	case <-sopClient.running:
	case <-time.After(5 * time.Second):
		t.Fatal("the analysis stream did not start")
	}
	streamCtx := <-sopClient.stream

	require.NoError(t, s.CancelIncidentAnalysis(reqCtx, inc.ID))
	require.ErrorIs(t, streamCtx.Err(), context.Canceled, "a manual cancel must stop the running analysis stream")
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the background task did not finish after the manual cancel")
	}

	// 落库的是人工中止的结论和被中止的步骤
	saved, steps, err := rcaRepo.GetReportByID(t.Context(), report.ID)
	require.NoError(t, err)
	assert.Equal(t, "failed", saved.Status)
	assert.Equal(t, "ManualCancelled", saved.RootCauseType)
	assert.Equal(t, "排障流程已被用户手动终止", saved.Conclusion)
	require.Len(t, steps, 1)
	assert.Equal(t, string(sop.NodeStatusFailed), steps[0].Status)

	// 只有中止流程的两笔写入：排障流被取消后带回的错误不能覆盖人工中止的结论
	writes := drainWrites(rcaRepo.writeLog)
	assert.Equal(t, []string{"SaveStep", "UpdateReport"}, writeMethods(writes))
	requireLiveWrites(t, writes)
	requireInheritedWrites(t, writes, "trace-cancel-running")

	var cancelWrite ctxWrite
	select {
	case cancelWrite = <-sopClient.cancels:
	case <-time.After(5 * time.Second):
		t.Fatal("the SOP platform was not asked to cancel the task")
	}
	assert.Equal(t, ctxWrite{method: "CancelTask", trace: "trace-cancel-running", timed: true}, cancelWrite)
}
