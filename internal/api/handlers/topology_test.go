package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/api/response"
	"gitlab.com/pml/network-digital-twin/internal/connector"
	"gitlab.com/pml/network-digital-twin/internal/engine"
	"gitlab.com/pml/network-digital-twin/internal/service"
)

// ── mock analysisService ──

type mockAnalysisService struct {
	result       *service.TopologyResult
	err          error
	timelineRes  *service.TopologyTimelineResult
	timelineErr  error
	blastResult  *engine.ImpactResult
	blastErr     error
	// 捕获调用参数
	lastLabel         string
	lastLimit         int
	lastSnapshot      string
	lastBlastSnapshot string
	lastBlastURI      string
	lastBlastDepth    int
}

func (m *mockAnalysisService) QueryTopology(ctx context.Context, label string, limit int) (*service.TopologyResult, error) {
	m.lastLabel = label
	m.lastLimit = limit
	return m.result, m.err
}

func (m *mockAnalysisService) QueryTopologyWithSnapshot(ctx context.Context, snapshotName string, label string, limit int) (*service.TopologyResult, error) {
	m.lastLabel = label
	m.lastLimit = limit
	m.lastSnapshot = snapshotName
	return m.result, m.err
}

func (m *mockAnalysisService) GetTopologyTimeline(ctx context.Context, startTime, endTime string, limit int) (*service.TopologyTimelineResult, error) {
	if m.timelineRes != nil || m.timelineErr != nil {
		return m.timelineRes, m.timelineErr
	}
	return &service.TopologyTimelineResult{
		Timeline: []service.TimelineItem{
			{SnapshotName: "snap-1", NodeCount: 10},
		},
		Events: []service.TimelineEvent{
			{ID: "inc-1", Title: "test incident"},
		},
	}, nil
}

func (m *mockAnalysisService) EvaluateBlastRadius(ctx context.Context, snapshotName, nodeURI string, depth int) (*engine.ImpactResult, error) {
	m.lastBlastSnapshot = snapshotName
	m.lastBlastURI = nodeURI
	m.lastBlastDepth = depth
	return m.blastResult, m.blastErr
}

// ── mock deviceService（供 TopologyHandler.QueryTopologyLive 使用）──

type mockTopologyDeviceService struct {
	result any
	err    error
	// 捕获调用参数
	lastReq service.DeviceInfoRequest
}

func (m *mockTopologyDeviceService) QueryDeviceInfo(ctx context.Context, req service.DeviceInfoRequest) (any, error) {
	m.lastReq = req
	return m.result, m.err
}

func (m *mockTopologyDeviceService) QueryMonitor(ctx context.Context, req service.MonitorRequest) (any, error) {
	return nil, nil
}

// ── newTopologyTestRouter 创建测试用路由 ──

func newTopologyTestRouter(a analysisService, d *mockTopologyDeviceService) *gin.Engine {
	engine := gin.New()
	h := NewTopologyHandler(a, d)
	engine.GET("/api/v1/topology", h.QueryTopology)
	engine.GET("/api/v1/topology/timeline", h.QueryTopologyTimeline)
	engine.GET("/api/v1/topology/blast-radius", h.EvaluateBlastRadius)
	engine.GET("/api/v1/topology/live", h.QueryTopologyLive)
	engine.GET("/api/v1/topology/layout", h.GetTopologyLayout)
	engine.POST("/api/v1/topology/layout", h.SaveTopologyLayout)
	return engine
}

// ── QueryTopology 测试 ──

func TestQueryTopology_Success(t *testing.T) {
	nodes := []map[string]any{
		{"uri": "urn:device:1", "name": "R1"},
		{"uri": "urn:device:2", "name": "R2"},
	}
	mock := &mockAnalysisService{
		result: &service.TopologyResult{Nodes: nodes, Count: 2},
	}
	engine := newTopologyTestRouter(mock, &mockTopologyDeviceService{})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/topology?label=Interface&limit=50", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var body response.Response
	err := json.Unmarshal(w.Body.Bytes(), &body)
	require.NoError(t, err)

	assert.Equal(t, response.CodeSuccess, body.Code)
	assert.Equal(t, "success", body.Message)
	assert.NotNil(t, body.Data)

	// 验证参数传递
	assert.Equal(t, "Interface", mock.lastLabel)
	assert.Equal(t, 50, mock.lastLimit)

	// 验证 data 结构包含 nodes 和 count
	dataMap, ok := body.Data.(map[string]any)
	require.True(t, ok)
	assert.Equal(t, float64(2), dataMap["count"])
}

func TestQueryTopology_DefaultParams(t *testing.T) {
	mock := &mockAnalysisService{
		result: &service.TopologyResult{Nodes: []map[string]any{}, Count: 0},
	}
	engine := newTopologyTestRouter(mock, &mockTopologyDeviceService{})

	// 不传 label 和 limit，应使用默认值 "Device" 和 100
	req := httptest.NewRequest(http.MethodGet, "/api/v1/topology", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "Device", mock.lastLabel)
	assert.Equal(t, 100, mock.lastLimit)
}

func TestQueryTopology_ServiceError(t *testing.T) {
	mock := &mockAnalysisService{
		err: errors.New("neo4j connection failed"),
	}
	engine := newTopologyTestRouter(mock, &mockTopologyDeviceService{})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/topology?label=Device", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	assert.Equal(t, http.StatusInternalServerError, w.Code)

	var body response.Response
	err := json.Unmarshal(w.Body.Bytes(), &body)
	require.NoError(t, err)

	assert.Equal(t, response.CodeTopologyQueryFailed, body.Code)
	assert.Contains(t, body.Message, "neo4j connection failed")
}

// ── QueryTopologyLive 测试 ──

func TestQueryTopologyLive_Success(t *testing.T) {
	liveResult := &connector.TopologyLiveResult{
		Nodes: []map[string]any{{"id": "node-1"}},
		Links: []map[string]any{{"src": "node-1", "dst": "node-2"}},
	}
	deviceMock := &mockTopologyDeviceService{result: liveResult}
	engine := newTopologyTestRouter(&mockAnalysisService{}, deviceMock)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/topology/live?connector=controller-1", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var body response.Response
	err := json.Unmarshal(w.Body.Bytes(), &body)
	require.NoError(t, err)
	assert.Equal(t, response.CodeSuccess, body.Code)
	assert.NotNil(t, body.Data)

	// 验证 QueryDeviceInfo 被调用，QueryType=topology
	assert.Equal(t, "controller-1", deviceMock.lastReq.ConnectorName)
	assert.Equal(t, "topology", deviceMock.lastReq.QueryType)
}

func TestQueryTopologyLive_MissingConnector(t *testing.T) {
	engine := newTopologyTestRouter(&mockAnalysisService{}, &mockTopologyDeviceService{})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/topology/live", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)

	var body response.Response
	err := json.Unmarshal(w.Body.Bytes(), &body)
	require.NoError(t, err)

	assert.Equal(t, response.CodeTopologyBadRequest, body.Code)
	assert.Contains(t, body.Message, "connector")
}

func TestQueryTopologyLive_ServiceError(t *testing.T) {
	deviceMock := &mockTopologyDeviceService{
		err: errors.New("connector \"unknown-1\" not found"),
	}
	engine := newTopologyTestRouter(&mockAnalysisService{}, deviceMock)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/topology/live?connector=unknown-1", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	assert.Equal(t, http.StatusInternalServerError, w.Code)

	var body response.Response
	err := json.Unmarshal(w.Body.Bytes(), &body)
	require.NoError(t, err)

	assert.Equal(t, response.CodeTopologyQueryFailed, body.Code)
	assert.Contains(t, body.Message, "not found")
}

func TestQueryTopology_WithSnapshot(t *testing.T) {
	mock := &mockAnalysisService{
		result: &service.TopologyResult{Nodes: []map[string]any{{"uri": "node-1"}}, Count: 1},
	}
	engine := newTopologyTestRouter(mock, &mockTopologyDeviceService{})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/topology?label=Device&limit=20&snapshot=fullsync-20260909", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "fullsync-20260909", mock.lastSnapshot)

	var body response.Response
	err := json.Unmarshal(w.Body.Bytes(), &body)
	require.NoError(t, err)

	dataMap, ok := body.Data.(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "fullsync-20260909", dataMap["snapshot"])
}

type mockPagedAnalysisService struct {
	mockAnalysisService
	lastOffset int
}

func (m *mockPagedAnalysisService) QueryTopologyPaged(ctx context.Context, snapshotName string, label string, limit int, offset int) (*service.TopologyResult, error) {
	m.lastSnapshot = snapshotName
	m.lastLabel = label
	m.lastLimit = limit
	m.lastOffset = offset
	return m.result, m.err
}

func TestQueryTopology_WithPaginationOffset(t *testing.T) {
	mock := &mockPagedAnalysisService{
		mockAnalysisService: mockAnalysisService{
			result: &service.TopologyResult{Nodes: []map[string]any{{"uri": "node-10"}}, Count: 1},
		},
	}
	engine := newTopologyTestRouter(mock, &mockTopologyDeviceService{})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/topology?label=Device&limit=10&offset=20", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, 20, mock.lastOffset)
	assert.Equal(t, 10, mock.lastLimit)
	assert.Equal(t, "Device", mock.lastLabel)

	var body response.Response
	err := json.Unmarshal(w.Body.Bytes(), &body)
	require.NoError(t, err)

	dataMap, ok := body.Data.(map[string]any)
	require.True(t, ok)
	assert.Equal(t, float64(20), dataMap["offset"])
}

func TestQueryTopologyTimeline_Success(t *testing.T) {
	mock := &mockAnalysisService{}
	engine := newTopologyTestRouter(mock, &mockTopologyDeviceService{})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/topology/timeline?limit=30", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var body response.Response
	err := json.Unmarshal(w.Body.Bytes(), &body)
	require.NoError(t, err)
	assert.Equal(t, response.CodeSuccess, body.Code)

	dataMap, ok := body.Data.(map[string]any)
	require.True(t, ok)
	assert.NotNil(t, dataMap["timeline"])
	assert.NotNil(t, dataMap["events"])
}

func TestTopologyLayout_GetAndSave(t *testing.T) {
	mock := &mockAnalysisService{}
	engine := newTopologyTestRouter(mock, &mockTopologyDeviceService{})

	// 1. 初始获取布局（应为空）
	req := httptest.NewRequest(http.MethodGet, "/api/v1/topology/layout?view=default", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)

	var getBody response.Response
	err := json.Unmarshal(w.Body.Bytes(), &getBody)
	require.NoError(t, err)
	assert.Equal(t, response.CodeSuccess, getBody.Code)

	// 2. 保存拓扑坐标
	savePayload := map[string]any{
		"view": "default",
		"positions": map[string]any{
			"device:NJ-SCT-R01": map[string]float64{"x": 100, "y": 200},
			"device:NJ-SCT-R02": map[string]float64{"x": 300, "y": 200},
		},
	}
	bodyBytes, _ := json.Marshal(savePayload)
	saveReq := httptest.NewRequest(http.MethodPost, "/api/v1/topology/layout", strings.NewReader(string(bodyBytes)))
	saveReq.Header.Set("Content-Type", "application/json")
	saveW := httptest.NewRecorder()
	engine.ServeHTTP(saveW, saveReq)
	assert.Equal(t, http.StatusOK, saveW.Code)

	// 3. 再次获取验证保存生效
	getReq2 := httptest.NewRequest(http.MethodGet, "/api/v1/topology/layout?view=default", nil)
	getW2 := httptest.NewRecorder()
	engine.ServeHTTP(getW2, getReq2)
	assert.Equal(t, http.StatusOK, getW2.Code)

	var getBody2 response.Response
	err = json.Unmarshal(getW2.Body.Bytes(), &getBody2)
	require.NoError(t, err)
	dataMap, ok := getBody2.Data.(map[string]any)
	require.True(t, ok)
	positions, ok := dataMap["positions"].(map[string]any)
	require.True(t, ok)
	assert.Len(t, positions, 2)
	assert.NotNil(t, positions["device:NJ-SCT-R01"])
}

// ── EvaluateBlastRadius 测试 ──

func TestEvaluateBlastRadius_Success(t *testing.T) {
	mockResult := &engine.ImpactResult{
		SourceNode:       "device:NJ-SCT-R01",
		SourceLabel:      "Device",
		BlastRadiusLevel: "CRITICAL",
		RiskScore:        85,
		MaxDepth:         3,
		Summary: engine.ImpactSummary{
			TotalDevices:     3,
			TotalInterfaces:  6,
			TotalLinks:       4,
			InterruptedCount: 1,
		},
		SPOFRisks:        []string{"device:NJ-SCT-R02"},
		SuggestedActions: []string{"切流保护"},
	}

	mock := &mockAnalysisService{
		blastResult: mockResult,
	}
	engine := newTopologyTestRouter(mock, &mockTopologyDeviceService{})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/topology/blast-radius?uri=device:NJ-SCT-R01&depth=3&snapshot=snap-1", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var body response.Response
	err := json.Unmarshal(w.Body.Bytes(), &body)
	require.NoError(t, err)
	assert.Equal(t, response.CodeSuccess, body.Code)

	assert.Equal(t, "device:NJ-SCT-R01", mock.lastBlastURI)
	assert.Equal(t, 3, mock.lastBlastDepth)
	assert.Equal(t, "snap-1", mock.lastBlastSnapshot)

	dataMap, ok := body.Data.(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "CRITICAL", dataMap["blast_radius_level"])
	assert.Equal(t, float64(85), dataMap["risk_score"])
}

func TestEvaluateBlastRadius_MissingURI(t *testing.T) {
	mock := &mockAnalysisService{}
	engine := newTopologyTestRouter(mock, &mockTopologyDeviceService{})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/topology/blast-radius", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
	var body response.Response
	err := json.Unmarshal(w.Body.Bytes(), &body)
	require.NoError(t, err)
	assert.Equal(t, response.CodeBadRequest, body.Code)
}

func TestEvaluateBlastRadius_NotFound(t *testing.T) {
	mock := &mockAnalysisService{
		blastErr: engine.ErrNodeNotFound,
	}
	engine := newTopologyTestRouter(mock, &mockTopologyDeviceService{})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/topology/blast-radius?uri=device:not-found", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	assert.Equal(t, http.StatusNotFound, w.Code)
	var body response.Response
	err := json.Unmarshal(w.Body.Bytes(), &body)
	require.NoError(t, err)
	assert.Equal(t, response.CodeNotFound, body.Code)
}

func TestEvaluateBlastRadius_InternalError(t *testing.T) {
	mock := &mockAnalysisService{
		blastErr: errors.New("database timeout"),
	}
	engine := newTopologyTestRouter(mock, &mockTopologyDeviceService{})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/topology/blast-radius?uri=device:err", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	assert.Equal(t, http.StatusInternalServerError, w.Code)
	var body response.Response
	err := json.Unmarshal(w.Body.Bytes(), &body)
	require.NoError(t, err)
	assert.Equal(t, response.CodeTopologyQueryFailed, body.Code)
}

