package handlers

import (
	"math"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/service"
)

// 07-4：limit 查询参数的解析。解析不出来的值（非数字、溢出）不再被静默当成 0，而是显式回到默认值；
// 解析出来的正数原样交给服务层，由服务层统一截断到上限，处理器不再各管一段。

func TestQueryTopology_LimitParsing(t *testing.T) {
	cases := []struct {
		name  string
		query string
		want  int
	}{
		{"缺省", "", service.DefaultTopologyLimit},
		{"正常值", "limit=50", 50},
		{"零", "limit=0", service.DefaultTopologyLimit},
		{"负数", "limit=-5", service.DefaultTopologyLimit},
		{"非数字", "limit=abc", service.DefaultTopologyLimit},
		{"小数", "limit=12.5", service.DefaultTopologyLimit},
		{"带字母", "limit=1k", service.DefaultTopologyLimit},
		{"超出 int 范围", "limit=99999999999999999999", service.DefaultTopologyLimit},
		{"最大整数加一", "limit=9223372036854775808", service.DefaultTopologyLimit},
		{"等于上限", "limit=2000", 2000},
		{"超过上限，原样交给服务层", "limit=2001", 2001},
		{"最大整数，原样交给服务层", "limit=9223372036854775807", math.MaxInt},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mock := &mockPagedAnalysisService{mockAnalysisService: mockAnalysisService{
				result: &service.TopologyResult{Nodes: []map[string]any{}, Count: 0},
			}}
			router := newTopologyTestRouter(mock, &mockTopologyDeviceService{})

			req := httptest.NewRequest(http.MethodGet, "/api/v1/topology?label=Device&"+tc.query, nil)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)

			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			assert.Equal(t, tc.want, mock.lastLimit, "传给服务层的 limit")
		})
	}
}
