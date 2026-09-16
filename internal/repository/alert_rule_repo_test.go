package repository_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/alert"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

func TestMemAlertRepository_RuleDedicatedStorage(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemAlertRepository()

	// 1. 保存过滤规则
	filters := []alert.FilterRule{
		{
			ID:          "filter-1",
			Name:        "测试环境过滤",
			Enabled:     true,
			LabelMatch:  map[string]string{"env": "test"},
			Action:      "drop",
			Description: "过滤所有 env=test 告警",
		},
	}
	err := repo.SaveFilterRulesBatch(ctx, filters)
	require.NoError(t, err)

	// 2. 读取过滤规则
	loadedFilters, err := repo.ListFilterRules(ctx)
	require.NoError(t, err)
	assert.Len(t, loadedFilters, 1)
	assert.Equal(t, "filter-1", loadedFilters[0].ID)

	// 3. 保存关联收敛规则
	corrs := []alert.CorrelationRule{
		{
			ID:         "corr-1",
			Name:       "骨干链路风暴",
			Enabled:    true,
			AlertNames: []string{"LinkDown", "ISISAdjacencyLoss"},
			GroupBy:    "device",
		},
	}
	err = repo.SaveCorrelationRulesBatch(ctx, corrs)
	require.NoError(t, err)

	// 4. 读取关联规则
	loadedCorrs, err := repo.ListCorrelationRules(ctx)
	require.NoError(t, err)
	assert.Len(t, loadedCorrs, 1)
	assert.Equal(t, "corr-1", loadedCorrs[0].ID)

	// 5. 保存全套 GovernanceConfig 并测试自动聚合
	dedupRules := []alert.ProviderDedupRule{
		{
			ID:                 "pdedup-rule-test",
			ProviderID:         "prov-kafka-01",
			Enabled:            true,
			DedupWindowMinutes: 5,
			FingerprintFields:  []string{"source", "name"},
		},
	}
	cfg := alert.AggregatorConfig{
		UnmatchedAlertStrategy: alert.StrategyIgnore,
		ProviderDedupRules:     dedupRules,
		FilterRules:            filters,
		Rules:                  corrs,
	}
	err = repo.SaveGovernanceConfig(ctx, cfg)
	require.NoError(t, err)

	mergedCfg, err := repo.GetGovernanceConfig(ctx)
	require.NoError(t, err)
	require.NotNil(t, mergedCfg)
	assert.Equal(t, alert.StrategyIgnore, mergedCfg.UnmatchedAlertStrategy)
	assert.Len(t, mergedCfg.ProviderDedupRules, 1)
	assert.Equal(t, 5, mergedCfg.ProviderDedupRules[0].DedupWindowMinutes)
	assert.Len(t, mergedCfg.FilterRules, 1)
	assert.Len(t, mergedCfg.Rules, 1)
}
