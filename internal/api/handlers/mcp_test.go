package handlers_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/api/handlers"
	"gitlab.com/pml/network-digital-twin/internal/api/response"
)

func TestGetMCPTools(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()

	h := handlers.NewMCPHandler()
	r.GET("/api/v1/mcp/tools", h.GetMCPTools)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/mcp/tools", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Code    int                       `json:"code"`
		Message string                    `json:"message"`
		Data    handlers.MCPToolsResponse `json:"data"`
	}
	err := json.Unmarshal(w.Body.Bytes(), &resp)
	require.NoError(t, err)

	assert.Equal(t, response.CodeSuccess, response.ErrorCode(resp.Code))
	assert.Equal(t, 7, resp.Data.TotalTools)
	assert.Equal(t, 5, resp.Data.ReadOnlyCount)
	assert.Equal(t, 2, resp.Data.WriteCount)
	assert.Len(t, resp.Data.Tools, 7)
	assert.NotEmpty(t, resp.Data.ClientConfigs)
}
