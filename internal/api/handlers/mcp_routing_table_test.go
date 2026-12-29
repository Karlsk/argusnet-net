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
)

// TestGetMCPTools_ReadonlyCLIMentionsRoutingTableBlock 覆盖 MCP 工具描述的双端同步：
// run_huawei_readonly_cli 的工具描述与 command 参数说明都提示无过滤的路由表全表会被拦截（审计项 02-1）。
func TestGetMCPTools_ReadonlyCLIMentionsRoutingTableBlock(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/api/v1/mcp/tools", handlers.NewMCPHandler().GetMCPTools)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/mcp/tools", nil))
	require.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Data handlers.MCPToolsResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))

	var tool *handlers.MCPToolItem
	for i := range resp.Data.Tools {
		if resp.Data.Tools[i].Name == "run_huawei_readonly_cli" {
			tool = &resp.Data.Tools[i]
		}
	}
	require.NotNil(t, tool, "missing run_huawei_readonly_cli in MCP tool catalog")
	for _, want := range []string{"routing-table", "| include"} {
		assert.Contains(t, tool.Description, want)
	}
	for _, p := range tool.Parameters {
		if p.Name == "command" {
			for _, want := range []string{"routing-table", "| include"} {
				assert.Contains(t, p.Description, want)
			}
		}
	}
}
