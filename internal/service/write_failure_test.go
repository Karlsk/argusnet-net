package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/alert"
	"gitlab.com/pml/network-digital-twin/internal/provider"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/sop"
)

// failingProviderRepo 让数据源状态写入一律失败。
type failingProviderRepo struct {
	repository.ProviderRepository
}

func (failingProviderRepo) UpdateStatus(context.Context, string, string, *time.Time, string) error {
	return errors.New("database is unavailable")
}

// TestRCABackgroundTask_WriteFailuresDoNotChangeOutcome 钉住后台排障的落库失败只记日志：
// 数据库不可用时，排障结论或错误照常留在内存任务里并广播给监听方。
func TestRCABackgroundTask_WriteFailuresDoNotChangeOutcome(t *testing.T) {
	cases := []struct {
		name           string
		sopClient      sop.Client
		wantErr        bool
		wantConclusion string
	}{
		{name: "completed", sopClient: scriptedSOP{}, wantConclusion: "link down"},
		{name: "failed", sopClient: scriptedSOP{fail: true}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			inc := &alert.Incident{ID: "inc-write-fail-" + tc.name, Title: "link"}
			s := NewRCAService(repository.NewMemAlertRepository(), failingRCARepo{RCARepository: repository.NewMemRCARepository()}, tc.sopClient)
			ch := make(chan sop.SOPStreamEvent, 8)
			task := &rcaActiveTask{reportID: 1, listeners: map[chan sop.SOPStreamEvent]struct{}{ch: {}}}

			s.runBackgroundTask(t.Context(), inc, task)

			task.mu.RLock()
			isDone, result, taskErr := task.isDone, task.result, task.err
			task.mu.RUnlock()
			require.True(t, isDone)
			require.NotEmpty(t, ch, "listeners must still be notified")
			if tc.wantErr {
				require.Error(t, taskErr)
				require.Nil(t, result)
				return
			}
			require.NoError(t, taskErr)
			require.NotNil(t, result)
			require.Equal(t, tc.wantConclusion, result.Description)
		})
	}
}

// TestCancelIncidentAnalysis_WriteFailuresStillCancel 钉住人工中止时的落库失败不改变中止结果：
// 内存任务已中止，监听方收到通知，调用方不拿到数据库错误。
func TestCancelIncidentAnalysis_WriteFailuresStillCancel(t *testing.T) {
	ctx := t.Context()
	alertRepo := repository.NewMemAlertRepository()
	s := NewRCAService(alertRepo, failingRCARepo{RCARepository: repository.NewMemRCARepository()}, nil)
	inc := &alert.Incident{ID: "inc-cancel-write-fail", Title: "link"}
	require.NoError(t, alertRepo.SaveIncident(ctx, inc))
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	ch := make(chan sop.SOPStreamEvent, 1)
	task := &rcaActiveTask{
		reportID:  1,
		cancel:    cancel,
		listeners: map[chan sop.SOPStreamEvent]struct{}{ch: {}},
		nodes:     []*sop.RCASOPNode{{ID: "step", Status: sop.NodeStatusRunning}},
	}
	s.tasks[inc.ID] = task

	require.NoError(t, s.CancelIncidentAnalysis(ctx, inc.ID))

	require.ErrorIs(t, child.Err(), context.Canceled)
	require.Len(t, ch, 1)
	require.Equal(t, sop.EventError, (<-ch).Type)
	task.mu.RLock()
	result := task.result
	task.mu.RUnlock()
	require.NotNil(t, result)
	require.Equal(t, "ManualCancelled", result.RootCauseType)
}

// TestProviderStatusWriteFailureOnlyLogs 钉住数据源状态写入失败只记日志：
// Worker 照常退出；停用数据源后的重载照常成功。
func TestProviderStatusWriteFailureOnlyLogs(t *testing.T) {
	repo := failingProviderRepo{ProviderRepository: repository.NewMemProviderRepository()}
	p := provider.DataProvider{ID: "failing", ProviderType: provider.ProviderTypeKafka, Config: []byte("{")}
	require.NotPanics(t, func() { NewProviderManager(repo, nil, nil).runKafkaWorker(t.Context(), p) })

	m := NewProviderManager(repo, nil, nil)
	require.NoError(t, m.Start(t.Context()))
	defer m.StopAll()
	// 内存仓储预置的数据源默认停用：重载走“标记为 IDLE”的分支
	providers, err := repo.List(t.Context())
	require.NoError(t, err)
	require.NotEmpty(t, providers)
	for _, seeded := range providers {
		require.False(t, seeded.Enabled)
	}
	require.NoError(t, m.ReloadProvider(t.Context(), providers[0].ID))
}
