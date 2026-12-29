package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/alert"
)

// 本文件钉住告警落库失败时的返回值：
// 任何一次落库失败都要返回给调用方，由调用方决定是否重试——HTTP 接入据此回 500，Kafka 据此不提交位移。
// 此前落库失败只记日志、照样返回成功，监控系统的告警就这样丢了，而调用方以为已经收下。

// TestAlertService_IngestAlerts_ReportsPersistenceFailure 验证两种落库各自失败都会返回错误、
// 互不遮挡，并且落库失败时不触发事件回调。
func TestAlertService_IngestAlerts_ReportsPersistenceFailure(t *testing.T) {
	cases := []struct {
		name          string
		failAlerts    bool
		failIncidents bool
		wantAlerts    int32 // 另一次落库不受影响，仍然成功
		wantIncidents int32
	}{
		{name: "alerts_fail", failAlerts: true, wantIncidents: 1},
		{name: "incidents_fail", failIncidents: true, wantAlerts: 1},
		{name: "both_fail", failAlerts: true, failIncidents: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newStubAlertRepo()
			repo.failAlerts.Store(tc.failAlerts)
			repo.failIncidents.Store(tc.failIncidents)
			s := NewAlertService(nil, repo)
			hooks := &hookCounter{}
			hooks.install(s)

			_, err := s.IngestAlerts(t.Context(), []alert.RawAlert{criticalAlert()})

			require.ErrorIs(t, err, errStorage)
			require.Equal(t, tc.wantAlerts, repo.savedAlerts.Load(), "the other save must still be attempted")
			require.Equal(t, tc.wantIncidents, repo.savedIncidents.Load(), "the other save must still be attempted")
			time.Sleep(50 * time.Millisecond) // 回调是异步触发的：稍等再确认没有触发
			require.Zero(t, hooks.calls.Load(), "the incident hook must not run while the batch is not persisted")
		})
	}
}

// TestAlertService_IngestAlerts_RetryPersistsWhatFailed 验证落库失败后重新投递同一批告警，
// 告警和事件都能写进仓储：去重窗口内的重复告警仍会进入待落库列表，重试不是空转。
func TestAlertService_IngestAlerts_RetryPersistsWhatFailed(t *testing.T) {
	repo := newStubAlertRepo()
	repo.failAlerts.Store(true)
	repo.failIncidents.Store(true)
	s := NewAlertService(nil, repo)
	raw := []alert.RawAlert{criticalAlert()}

	_, err := s.IngestAlerts(t.Context(), raw)
	require.ErrorIs(t, err, errStorage)

	repo.failAlerts.Store(false)
	repo.failIncidents.Store(false)
	incidents, err := s.IngestAlerts(t.Context(), raw)
	require.NoError(t, err)
	require.Equal(t, int32(1), repo.savedAlerts.Load())
	require.Equal(t, int32(1), repo.savedIncidents.Load())

	stored, err := repo.ListAlertsPaged(t.Context(), alert.AlertQueryParams{Page: 1, PageSize: 10})
	require.NoError(t, err)
	require.Len(t, stored.Items, 1)
	require.Len(t, incidents, 1)
	incident, err := repo.GetIncident(t.Context(), incidents[0].ID)
	require.NoError(t, err)
	require.Equal(t, incidents[0].ID, incident.ID)
}
