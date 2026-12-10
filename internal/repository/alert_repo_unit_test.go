package repository_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/alert"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

func TestMemAlertRepository(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemAlertRepository()

	now := time.Now()
	testIncident := &alert.Incident{
		ID:           "inc-test-001",
		Title:        "[interface:pe-01:ge-0-0-1] LinkDown 异常告警",
		Severity:     alert.SeverityCritical,
		PrimaryURI:   "interface:pe-01:ge-0-0-1",
		AffectedURIs: []string{"interface:pe-01:ge-0-0-1", "device:pe-01"},
		CreatedAt:    now,
		UpdatedAt:    now,
		WindowStart:  now,
		WindowEnd:    now,
		Status:       alert.IncidentStatusOpen,
		Alerts: []*alert.NormalizedAlert{
			{
				Fingerprint: "fp-123456",
				EntityURI:   "interface:pe-01:ge-0-0-1",
				EntityType:  "Interface",
				Source:      "prometheus",
				Name:        "LinkDown",
				Severity:    alert.SeverityCritical,
				StartedAt:   now,
				LastSeenAt:  now,
				Count:       3,
				FlapCount:   1,
				Labels: map[string]string{
					"device":    "pe-01",
					"interface": "ge-0-0-1",
				},
				Description: "port down",
			},
		},
	}

	// 1. 保存单个 Incident
	err := repo.SaveIncident(ctx, testIncident)
	require.NoError(t, err)

	// 2. 查询单个 Incident
	got, err := repo.GetIncident(ctx, "inc-test-001")
	require.NoError(t, err)
	assert.Equal(t, "inc-test-001", got.ID)
	assert.Equal(t, alert.SeverityCritical, got.Severity)
	assert.Len(t, got.Alerts, 1)
	assert.Equal(t, 3, got.Alerts[0].Count)

	// 3. 列表查询
	list, err := repo.ListIncidents(ctx, 10, "open")
	require.NoError(t, err)
	assert.Len(t, list, 1)

	// 4. 解决事件
	err = repo.ResolveIncident(ctx, "inc-test-001")
	require.NoError(t, err)

	resolved, err := repo.GetIncident(ctx, "inc-test-001")
	require.NoError(t, err)
	assert.Equal(t, alert.IncidentStatusResolved, resolved.Status)

	// 5. 保存与获取配置
	cfg := alert.AggregatorConfig{
		ProviderDedupRules: []alert.ProviderDedupRule{
			{
				ID:                 "pdedup-unit-test",
				ProviderID:         "prov-snmp-01",
				Enabled:            true,
				DedupWindowMinutes: 8,
				FingerprintFields:  []string{"source", "name", "entity_uri"},
			},
		},
	}
	err = repo.SaveGovernanceConfig(ctx, cfg)
	require.NoError(t, err)

	savedCfg, err := repo.GetGovernanceConfig(ctx)
	require.NoError(t, err)
	require.NotNil(t, savedCfg)
	assert.Len(t, savedCfg.ProviderDedupRules, 1)
	assert.Equal(t, 8, savedCfg.ProviderDedupRules[0].DedupWindowMinutes)
}

func TestMemAlertRepository_HasRCAFilter(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemAlertRepository()

	inc1 := &alert.Incident{
		ID:             "inc-has-rca",
		Title:          "故障1 (已分析)",
		Severity:       alert.SeverityCritical,
		PrimaryURI:     "device:core-01",
		Status:         alert.IncidentStatusOpen,
		HasRCAReport:   true,
		RCAReportCount: 2,
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	}
	inc2 := &alert.Incident{
		ID:             "inc-no-rca",
		Title:          "故障2 (未分析)",
		Severity:       alert.SeverityWarning,
		PrimaryURI:     "device:agg-01",
		Status:         alert.IncidentStatusOpen,
		HasRCAReport:   false,
		RCAReportCount: 0,
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	}

	require.NoError(t, repo.SaveIncident(ctx, inc1))
	require.NoError(t, repo.SaveIncident(ctx, inc2))

	// 查全部
	allRes, err := repo.ListIncidentsPaged(ctx, alert.IncidentQueryParams{})
	require.NoError(t, err)
	assert.Equal(t, 2, allRes.Total)

	// 过滤已诊断 has_rca=true
	hasRCATrue := true
	analyzedRes, err := repo.ListIncidentsPaged(ctx, alert.IncidentQueryParams{HasRCA: &hasRCATrue})
	require.NoError(t, err)
	assert.Equal(t, 1, analyzedRes.Total)
	assert.Equal(t, "inc-has-rca", analyzedRes.Items[0].ID)
	assert.True(t, analyzedRes.Items[0].HasRCAReport)
	assert.Equal(t, 2, analyzedRes.Items[0].RCAReportCount)

	// 过滤未诊断 has_rca=false
	hasRCAFalse := false
	notAnalyzedRes, err := repo.ListIncidentsPaged(ctx, alert.IncidentQueryParams{HasRCA: &hasRCAFalse})
	require.NoError(t, err)
	assert.Equal(t, 1, notAnalyzedRes.Total)
	assert.Equal(t, "inc-no-rca", notAnalyzedRes.Items[0].ID)
	assert.False(t, notAnalyzedRes.Items[0].HasRCAReport)
	assert.Equal(t, 0, notAnalyzedRes.Items[0].RCAReportCount)
}

func TestMemAlertRepository_SaveAlertsBatchAndListAlertsPaged(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemAlertRepository()
	now := time.Now()

	// 1. 创建两个告警：一个已聚合 (带有 IncidentID)，一个未聚类 (IncidentID 为空)
	alertClustered := &alert.NormalizedAlert{
		ID:          "alt-clustered-01",
		Fingerprint: "fp-clustered",
		Name:        "BGPNeighborLoss",
		Severity:    alert.SeverityCritical,
		EntityURI:   "device:core-01",
		IncidentID:  "inc-001",
		StartedAt:   now.Add(-5 * time.Minute),
		LastSeenAt:  now.Add(-5 * time.Minute),
		Count:       1,
	}

	alertUnclustered := &alert.NormalizedAlert{
		ID:          "alt-unclustered-02",
		Fingerprint: "fp-unclustered",
		Name:        "Telemetry连接失败",
		Severity:    alert.SeverityWarning,
		EntityURI:   "device:NJ-CORE-RT-ZX-M6KS-02-WLC11",
		IncidentID:  "", // 独立未聚类告警
		StartedAt:   now,
		LastSeenAt:  now,
		Count:       2,
	}

	// 2. 落盘
	err := repo.SaveAlertsBatch(ctx, []*alert.NormalizedAlert{alertClustered, alertUnclustered})
	require.NoError(t, err)

	// 3. 动态流全量查询
	pageRes, err := repo.ListAlertsPaged(ctx, alert.AlertQueryParams{
		Page:     1,
		PageSize: 10,
	})
	require.NoError(t, err)
	assert.Equal(t, 2, pageRes.Total)
	assert.Equal(t, 2, pageRes.ActiveTotal)
	assert.Equal(t, 0, pageRes.DismissedTotal)
	require.Len(t, pageRes.Items, 2)

	// 验证未聚类告警正确落库且 IncidentID 保持为空
	var foundUnclustered *alert.NormalizedAlert
	for _, item := range pageRes.Items {
		if item.Name == "Telemetry连接失败" {
			foundUnclustered = item
		}
	}
	require.NotNil(t, foundUnclustered)
	assert.Empty(t, foundUnclustered.IncidentID, "未聚类的告警其 IncidentID 必须为空")
	assert.Equal(t, 2, foundUnclustered.Count)

	// 4. 按关键字过滤
	kwRes, err := repo.ListAlertsPaged(ctx, alert.AlertQueryParams{
		Keyword: "Telemetry",
	})
	require.NoError(t, err)
	assert.Equal(t, 1, kwRes.Total)
	assert.Equal(t, "Telemetry连接失败", kwRes.Items[0].Name)
}
