package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/repository"
)

func setupTestRouter(repo repository.DeviceConfigRepository) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h := NewDeviceConfigHandler(repo)

	v1 := r.Group("/api/v1")
	{
		v1.GET("/devices/config/latest", h.GetLatestConfig)
		v1.GET("/devices/config/history", h.GetConfigHistory)
		v1.GET("/devices/config/blob/:hash", h.GetConfigByHash)
		v1.GET("/devices/config/diff", h.DiffConfigs)
	}
	return r
}

func TestDeviceConfigHandler_Endpoints(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemDeviceConfigRepository()

	// 插入两份不同配置
	blob1 := &repository.DeviceConfigBlob{
		ConfigHash:  "hash1111",
		Content:     "sysname R1\ninterface GE0/1\n ip address 10.1.1.1 24\n",
		ContentSize: 50,
		LineCount:   3,
		CreatedAt:   time.Now(),
	}
	hist1 := &repository.DeviceConfigHistory{
		DeviceURI:    "device:R1",
		DeviceName:   "R1",
		SnapshotName: "snap-1",
		ConfigHash:   "hash1111",
		CollectedAt:  time.Now(),
	}
	require.NoError(t, repo.SaveConfig(ctx, blob1, hist1))

	blob2 := &repository.DeviceConfigBlob{
		ConfigHash:  "hash2222",
		Content:     "sysname R1\ninterface GE0/1\n ip address 10.1.1.2 24\n",
		ContentSize: 50,
		LineCount:   3,
		CreatedAt:   time.Now().Add(5 * time.Minute),
	}
	hist2 := &repository.DeviceConfigHistory{
		DeviceURI:    "device:R1",
		DeviceName:   "R1",
		SnapshotName: "snap-2",
		ConfigHash:   "hash2222",
		CollectedAt:  time.Now().Add(5 * time.Minute),
	}
	require.NoError(t, repo.SaveConfig(ctx, blob2, hist2))

	router := setupTestRouter(repo)

	// 1. GET /api/v1/devices/config/latest?uri=device:R1
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/api/v1/devices/config/latest?uri=device:R1", nil)
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	var resp struct {
		Code int                           `json:"code"`
		Data repository.DeviceConfigRecord `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, 0, resp.Code)
	assert.Equal(t, "hash2222", resp.Data.ConfigHash)

	// 2. GET /api/v1/devices/config/history?uri=device:R1
	w = httptest.NewRecorder()
	req, _ = http.NewRequest("GET", "/api/v1/devices/config/history?uri=device:R1", nil)
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)

	// 3. GET /api/v1/devices/config/blob/hash1111
	w = httptest.NewRecorder()
	req, _ = http.NewRequest("GET", "/api/v1/devices/config/blob/hash1111", nil)
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)

	// 4. GET /api/v1/devices/config/diff?a=hash1111&b=hash2222
	w = httptest.NewRecorder()
	req, _ = http.NewRequest("GET", "/api/v1/devices/config/diff?a=hash1111&b=hash2222", nil)
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	var diffResp struct {
		Code int `json:"code"`
		Data struct {
			IsEqual  bool   `json:"is_equal"`
			DiffText string `json:"diff_text"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &diffResp))
	assert.False(t, diffResp.Data.IsEqual)
	assert.Contains(t, diffResp.Data.DiffText, "10.1.1.1")
	assert.Contains(t, diffResp.Data.DiffText, "10.1.1.2")
}
