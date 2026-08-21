package handlers_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/api/handlers"
	"gitlab.com/pml/network-digital-twin/internal/provider"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/service"
)

func setupProviderRouter() (*gin.Engine, repository.ProviderRepository) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	repo := repository.NewMemProviderRepository()
	mgr := service.NewProviderManager(repo, nil, nil)
	h := handlers.NewProviderHandler(repo, mgr)

	r.GET("/api/v1/providers", h.ListProviders)
	r.GET("/api/v1/providers/:id", h.GetProvider)
	r.POST("/api/v1/providers", h.CreateProvider)
	r.PUT("/api/v1/providers/:id", h.UpdateProvider)
	r.DELETE("/api/v1/providers/:id", h.DeleteProvider)
	r.POST("/api/v1/providers/:id/test", h.TestProvider)
	return r, repo
}

func TestProviderHandler_Endpoints(t *testing.T) {
	router, _ := setupProviderRouter()

	// 1. List
	req, _ := http.NewRequest(http.MethodGet, "/api/v1/providers", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)

	// 2. Create
	body := handlers.CreateProviderRequest{
		Name:         "新测试Kafka告警源",
		ProviderType: provider.ProviderTypeKafka,
		Category:     provider.CategoryAlert,
		Enabled:      true,
		Config:       json.RawMessage(`{"brokers":"127.0.0.1:9092","topic":"alert-test"}`),
	}
	bodyBytes, _ := json.Marshal(body)
	req, _ = http.NewRequest(http.MethodPost, "/api/v1/providers", bytes.NewBuffer(bodyBytes))
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Code int                   `json:"code"`
		Data provider.DataProvider `json:"data"`
	}
	err := json.Unmarshal(w.Body.Bytes(), &resp)
	require.NoError(t, err)
	assert.Equal(t, 0, resp.Code)
	assert.Equal(t, "新测试Kafka告警源", resp.Data.Name)
	createdID := resp.Data.ID

	// 3. Get
	req, _ = http.NewRequest(http.MethodGet, "/api/v1/providers/"+createdID, nil)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)

	// 4. Update
	body.Name = "更新后的名称"
	bodyBytes, _ = json.Marshal(body)
	req, _ = http.NewRequest(http.MethodPut, "/api/v1/providers/"+createdID, bytes.NewBuffer(bodyBytes))
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)

	// 5. Delete
	req, _ = http.NewRequest(http.MethodDelete, "/api/v1/providers/"+createdID, nil)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
}
