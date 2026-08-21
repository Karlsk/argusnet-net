package repository_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/provider"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

func TestMemProviderRepository_CRUD(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemProviderRepository()

	// 1. List
	list, err := repo.List(ctx)
	require.NoError(t, err)
	assert.NotEmpty(t, list)

	// 2. Create
	newP := &provider.DataProvider{
		ID:           "prov-test-custom",
		Name:         "测试自定义数据源",
		ProviderType: provider.ProviderTypeKafka,
		Category:     provider.CategoryAlert,
		Enabled:      true,
		Config:       json.RawMessage(`{"brokers":"127.0.0.1:9092","topic":"test-topic"}`),
	}
	err = repo.Create(ctx, newP)
	require.NoError(t, err)

	// 3. GetByID
	got, err := repo.GetByID(ctx, "prov-test-custom")
	require.NoError(t, err)
	assert.Equal(t, "测试自定义数据源", got.Name)
	assert.Equal(t, provider.CategoryAlert, got.Category)

	// 4. Update
	got.Name = "更新后的数据源名称"
	got.Enabled = false
	err = repo.Update(ctx, got)
	require.NoError(t, err)

	updated, err := repo.GetByID(ctx, "prov-test-custom")
	require.NoError(t, err)
	assert.Equal(t, "更新后的数据源名称", updated.Name)
	assert.False(t, updated.Enabled)

	// 5. UpdateStatus
	now := time.Now()
	err = repo.UpdateStatus(ctx, "prov-test-custom", "HEALTHY", &now, "")
	require.NoError(t, err)

	statusChecked, err := repo.GetByID(ctx, "prov-test-custom")
	require.NoError(t, err)
	assert.Equal(t, "HEALTHY", statusChecked.Status)
	assert.NotNil(t, statusChecked.LastSyncAt)

	// 6. Delete
	err = repo.Delete(ctx, "prov-test-custom")
	require.NoError(t, err)

	_, err = repo.GetByID(ctx, "prov-test-custom")
	assert.ErrorIs(t, err, repository.ErrProviderNotFound)
}
