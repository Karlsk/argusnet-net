package handlers_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/api/handlers"
	"gitlab.com/pml/network-digital-twin/internal/service"
)

// 07-4：MCP 工具清单里 query_topology 的 limit 说明要跟着服务层的默认值和上限走。
// 这段文字和 internal/mcp/tools.go 的 jsonschema 标签是同一句话的两份拷贝，各由所在包的用例对照常量校验。
func TestGetMCPTools_TopologyLimitMatchesService(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/api/v1/mcp/tools", handlers.NewMCPHandler().GetMCPTools)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/mcp/tools", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Data handlers.MCPToolsResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))

	var limit *handlers.MCPParameter
	for _, tool := range resp.Data.Tools {
		if tool.Name != "query_topology" {
			continue
		}
		for i := range tool.Parameters {
			if tool.Parameters[i].Name == "limit" {
				limit = &tool.Parameters[i]
			}
		}
	}
	require.NotNil(t, limit, "query_topology 应有 limit 参数")

	want := fmt.Sprintf("返回节点数上限，默认 %d，最大 %d", service.DefaultTopologyLimit, service.MaxTopologyLimit)
	require.Equal(t, want, limit.Description)
}
