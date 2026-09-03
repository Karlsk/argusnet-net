package repository

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func hashContent(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

func TestMemDeviceConfigRepository_CASDeduplication(t *testing.T) {
	ctx := context.Background()
	repo := NewMemDeviceConfigRepository()

	config1 := "sysname NJ-SCT-R01\ninterface GigabitEthernet0/1\n ip address 10.1.1.1 24\n"
	hash1 := hashContent(config1)

	blob1 := &DeviceConfigBlob{
		ConfigHash:  hash1,
		Content:     config1,
		ContentSize: len(config1),
		LineCount:   strings.Count(config1, "\n"),
		CreatedAt:   time.Now(),
	}

	hist1 := &DeviceConfigHistory{
		DeviceURI:    "device:NJ-SCT-R01",
		DeviceName:   "NJ-SCT-R01",
		SnapshotName: "snap-01",
		SyncID:       "sync-100",
		ConfigHash:   hash1,
		CollectedAt:  time.Now(),
	}

	// 1. 首次保存
	err := repo.SaveConfig(ctx, blob1, hist1)
	require.NoError(t, err)
	assert.Equal(t, int64(1), hist1.ID)

	// 2. 第二次同步相同配置（不同快照名） -> Blob 复用去重，新增一条历史记录
	hist2 := &DeviceConfigHistory{
		DeviceURI:    "device:NJ-SCT-R01",
		DeviceName:   "NJ-SCT-R01",
		SnapshotName: "snap-02",
		SyncID:       "sync-200",
		ConfigHash:   hash1,
		CollectedAt:  time.Now().Add(10 * time.Minute),
	}
	err = repo.SaveConfig(ctx, blob1, hist2)
	require.NoError(t, err)
	assert.Equal(t, int64(2), hist2.ID)

	// 验证 Blobs 仅有 1 份
	assert.Len(t, repo.blobs, 1, "相同 Hash 必须去重只存 1 份 Blob")
	assert.Len(t, repo.history, 2, "历史版本表记录 2 次同步引用")

	// 3. 配置发生修改
	config2 := "sysname NJ-SCT-R01\ninterface GigabitEthernet0/1\n ip address 10.1.1.2 24\n"
	hash2 := hashContent(config2)
	blob2 := &DeviceConfigBlob{
		ConfigHash:  hash2,
		Content:     config2,
		ContentSize: len(config2),
		LineCount:   strings.Count(config2, "\n"),
		CreatedAt:   time.Now(),
	}
	hist3 := &DeviceConfigHistory{
		DeviceURI:    "device:NJ-SCT-R01",
		DeviceName:   "NJ-SCT-R01",
		SnapshotName: "snap-03",
		SyncID:       "sync-300",
		ConfigHash:   hash2,
		CollectedAt:  time.Now().Add(20 * time.Minute),
	}
	err = repo.SaveConfig(ctx, blob2, hist3)
	require.NoError(t, err)

	assert.Len(t, repo.blobs, 2, "不同 Hash 存储新 Blob")
	assert.Len(t, repo.history, 3)

	// 4. 查询最新配置
	latest, err := repo.GetLatestConfig(ctx, "device:NJ-SCT-R01")
	require.NoError(t, err)
	assert.Equal(t, hash2, latest.ConfigHash)
	assert.Equal(t, config2, latest.Content)
	assert.Equal(t, "snap-03", latest.SnapshotName)

	// 5. 按 Hash 获取 Blob
	b1, err := repo.GetConfigByHash(ctx, hash1)
	require.NoError(t, err)
	assert.Equal(t, config1, b1.Content)

	// 6. 获取历史列表
	histList, err := repo.ListConfigHistory(ctx, "device:NJ-SCT-R01", 10)
	require.NoError(t, err)
	assert.Len(t, histList, 3)
	assert.Equal(t, "snap-03", histList[0].SnapshotName, "按时间倒序排列")

	// 7. 快照关联查询
	snapConfigs, err := repo.ListSnapshotConfigs(ctx, "snap-02")
	require.NoError(t, err)
	assert.Len(t, snapConfigs, 1)
	assert.Equal(t, hash1, snapConfigs[0].ConfigHash)
}
