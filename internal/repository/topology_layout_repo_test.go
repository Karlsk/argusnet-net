package repository_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/repository"
)

func TestMemTopologyLayoutRepo(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemTopologyLayoutRepository()

	// 1. 初始查询空结果
	res, err := repo.GetLayout(ctx, "default")
	require.NoError(t, err)
	assert.Empty(t, res)

	// 2. 保存布局
	testPositions := map[string]repository.Position{
		"device:NJ-SCT-R01": {X: 100.5, Y: 200.0},
		"device:NJ-SCT-R02": {X: 400.0, Y: 200.0},
	}
	err = repo.SaveLayout(ctx, "default", testPositions)
	require.NoError(t, err)

	// 3. 读取已保存布局
	saved, err := repo.GetLayout(ctx, "default")
	require.NoError(t, err)
	assert.Len(t, saved, 2)
	assert.Equal(t, 100.5, saved["device:NJ-SCT-R01"].X)
	assert.Equal(t, 200.0, saved["device:NJ-SCT-R01"].Y)

	// 4. 更新布局
	testPositions["device:NJ-SCT-R03"] = repository.Position{X: 250.0, Y: 350.0}
	err = repo.SaveLayout(ctx, "default", testPositions)
	require.NoError(t, err)

	updated, err := repo.GetLayout(ctx, "default")
	require.NoError(t, err)
	assert.Len(t, updated, 3)
	assert.Equal(t, 250.0, updated["device:NJ-SCT-R03"].X)

	// 5. 缺省视图名称自动 fallback 到 default
	fallback, err := repo.GetLayout(ctx, "")
	require.NoError(t, err)
	assert.Len(t, fallback, 3)
}
