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
	assert.Equal(t, 9, resp.Data.TotalTools)
	assert.Equal(t, 7, resp.Data.ReadOnlyCount)
	assert.Equal(t, 2, resp.Data.WriteCount)
	assert.Equal(t, "Streamable HTTP / JSON-RPC 2.0", resp.Data.Protocol)
	assert.Len(t, resp.Data.Tools, 9)
	assert.NotEmpty(t, resp.Data.ClientConfigs)

	names := make(map[string]bool, len(resp.Data.Tools))
	for _, tool := range resp.Data.Tools {
		names[tool.Name] = true
	}
	assert.True(t, names["evaluate_blast_radius"], "missing evaluate_blast_radius in MCP tool catalog")
	assert.True(t, names["run_huawei_readonly_cli"], "missing run_huawei_readonly_cli in MCP tool catalog")
}
