package repository_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/repository"
)

func TestMemRCARepository(t *testing.T) {
	repo := repository.NewMemRCARepository()
	ctx := context.Background()

	// 1. 创建 Report (running 状态)
	rep := &repository.RCAReportRecord{
		IncidentID:  "inc-101",
		WorkflowID:  "nightgate_analysis",
		Status:      "running",
		ImpactScope: []string{"interface:pe-01:ge-0-0-1"},
	}
	created, err := repo.CreateReport(ctx, rep)
	require.NoError(t, err)
	assert.Equal(t, int64(1), created.ID)

	// 2. 写入 Step 1 和 Step 2
	s1 := &repository.RCAStepRecord{
		ReportID:   created.ID,
		IncidentID: "inc-101",
		StepIndex:  1,
		NodeID:     "step-1-triage",
		NodeName:   "故障分诊",
		NodeType:   "triage",
		ExecType:   "mcp",
		Status:     "success",
		Summary:    "分诊完成: 单设备异常",
		Details:    map[string]any{"device": "pe-01"},
		Logs:       []string{"[15:00] 开始分诊"},
		ElapsedMs:  120,
	}
	err = repo.SaveStep(ctx, s1)
	require.NoError(t, err)

	s2 := &repository.RCAStepRecord{
		ReportID:   created.ID,
		IncidentID: "inc-101",
		StepIndex:  2,
		NodeID:     "step-2-cli",
		NodeName:   "设备 CLI 核查",
		NodeType:   "device_work",
		ExecType:   "cli",
		Status:     "success",
		Summary:    "BGP 邻居建立异常",
		Logs:       []string{"[15:01] 采集 bgp peer"},
		ElapsedMs:  300,
	}
	err = repo.SaveStep(ctx, s2)
	require.NoError(t, err)

	// 3. 在未 completed 前查询 latest，应为 nil
	latest, steps, err := repo.GetLatestCompletedReport(ctx, "inc-101")
	require.NoError(t, err)
	assert.Nil(t, latest)
	assert.Nil(t, steps)

	// 4. 更新 Report 为 completed
	now := time.Now()
	created.Status = "completed"
	created.RootCauseURI = "interface:pe-01:ge-0-0-1"
	created.RootCauseType = "Physical_Fiber_Fault"
	created.Title = "[根因] 端口光衰异常"
	created.Conclusion = "端口光功率异常导致 BGP 邻居丢失"
	created.Confidence = 96
	created.MitigationAction = "下发动态切流"
	created.DurationMs = 420
	created.CompletedAt = &now

	err = repo.UpdateReport(ctx, created)
	require.NoError(t, err)

	// 5. 再次查询 latest，应能查到 Report 及 2 个 Steps
	latest, steps, err = repo.GetLatestCompletedReport(ctx, "inc-101")
	require.NoError(t, err)
	require.NotNil(t, latest)
	assert.Equal(t, "completed", latest.Status)
	assert.Equal(t, "interface:pe-01:ge-0-0-1", latest.RootCauseURI)
	assert.Equal(t, 96, latest.Confidence)
	assert.Len(t, steps, 2)
	assert.Equal(t, "故障分诊", steps[0].NodeName)
	assert.Equal(t, "设备 CLI 核查", steps[1].NodeName)

	// 6. ListReportsByIncident
	list, err := repo.ListReportsByIncident(ctx, "inc-101")
	require.NoError(t, err)
	assert.Len(t, list, 1)
}
