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
