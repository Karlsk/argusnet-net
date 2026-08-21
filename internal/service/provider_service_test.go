package service_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/provider"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/service"
)

func TestProviderManager_StartAndStop(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	repo := repository.NewMemProviderRepository()
	alertSvc := service.NewAlertService(nil, repository.NewMemAlertRepository())

	mgr := service.NewProviderManager(repo, alertSvc, nil)

	// 1. Start
	err := mgr.Start(ctx)
	require.NoError(t, err)

	// 2. Create and reload
	newP := &provider.DataProvider{
		ID:           "prov-test-srv",
		Name:         "测试Provider",
		ProviderType: provider.ProviderTypeKafka,
		Category:     provider.CategoryAlert,
		Enabled:      false,
		Config:       json.RawMessage(`{"brokers":"127.0.0.1:9092","topic":"test-topic"}`),
	}
	err = repo.Create(ctx, newP)
	require.NoError(t, err)

	err = mgr.ReloadProvider(ctx, "prov-test-srv")
	require.NoError(t, err)

	// 3. Stop
	mgr.StopAll()
}
