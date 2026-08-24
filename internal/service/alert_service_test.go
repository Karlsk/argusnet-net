package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/alert"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/service"
)

func TestAlertService(t *testing.T) {
	repo := repository.NewMemAlertRepository()
	svc := service.NewAlertService(nil, repo)
	ctx := context.Background()

	// 1. Ingest 空列表
	incidents, err := svc.IngestAlerts(ctx, nil)
	require.NoError(t, err)
	assert.Empty(t, incidents)

	// 2. Ingest 正常告警
	rawAlerts := []alert.RawAlert{
		{
			Source:     "prometheus",
			Name:       "LinkDown",
			Severity:   alert.SeverityCritical,
			StartedAt:  time.Now(),
			EntityName: "pe-router-01",
			Labels: map[string]string{
				"device":    "pe-router-01",
				"interface": "GigabitEthernet0/0/1",
			},
			Description: "Port link status down detected",
		},
		{
			Source:     "controller",
			Name:       "ISISAdjacencyDown",
			Severity:   alert.SeverityMajor,
			StartedAt:  time.Now(),
			EntityName: "pe-router-01",
			Labels: map[string]string{
				"device": "pe-router-01",
			},
		},
	}

	incidents, err = svc.IngestAlerts(ctx, rawAlerts)
	require.NoError(t, err)
	assert.Len(t, incidents, 1) // 自动聚合成 1 个 Incident

	// 3. 列表查询 (验证从 Repo 能够读出)
	list, err := svc.ListIncidents(ctx, 10, "open")
	require.NoError(t, err)
	assert.Len(t, list, 1)
	assert.Equal(t, incidents[0].ID, list[0].ID)

	// 4. 单条查询
	inc, err := svc.GetIncident(ctx, incidents[0].ID)
	require.NoError(t, err)
	assert.Equal(t, alert.IncidentStatusOpen, inc.Status)
	assert.Len(t, inc.Alerts, 2)

	// 5. 解决事件
	err = svc.ResolveIncident(ctx, incidents[0].ID)
	require.NoError(t, err)

	incResolved, err := svc.GetIncident(ctx, incidents[0].ID)
	require.NoError(t, err)
	assert.Equal(t, alert.IncidentStatusResolved, incResolved.Status)

	// 6. 测试配置更新与持久化
	newCfg := alert.AggregatorConfig{
		ProviderDedupRules: []alert.ProviderDedupRule{
			{
				ID:                 "pdedup-test",
				ProviderID:         "prov-test",
				Enabled:            true,
				DedupWindowMinutes: 6,
				FingerprintFields:  []string{"source", "name", "entity_uri"},
			},
		},
	}
	err = svc.UpdateConfig(ctx, newCfg)
	require.NoError(t, err)

	gotCfg := svc.GetConfig(ctx)
	assert.Len(t, gotCfg.ProviderDedupRules, 1)
	assert.Equal(t, 6, gotCfg.ProviderDedupRules[0].DedupWindowMinutes)

	// 7. 测试启动初始化与预热
	svc2 := service.NewAlertService(nil, repo)
	err = svc2.InitFromRepo(ctx)
	require.NoError(t, err)
	assert.Len(t, svc2.GetConfig(ctx).ProviderDedupRules, 1)
}
