// Package api 提供 Gin HTTP API 服务器封装和路由注册
package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"

	"gitlab.com/pml/network-digital-twin/internal/api/handlers"
	"gitlab.com/pml/network-digital-twin/internal/api/middleware"
	"gitlab.com/pml/network-digital-twin/internal/api/response"
	"gitlab.com/pml/network-digital-twin/internal/bastion"
	"gitlab.com/pml/network-digital-twin/internal/config"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/service"
	"gitlab.com/pml/network-digital-twin/internal/snapshot"
	"gitlab.com/pml/network-digital-twin/internal/webfs"
)

// Server Gin HTTP API 服务器。
type Server struct {
	engine *gin.Engine
	router *gin.RouterGroup
}

// NewServer 创建 Gin Server。
func NewServer() *Server {
	if os.Getenv("GIN_MODE") == "" {
		gin.SetMode(gin.ReleaseMode)
	}
	engine := gin.New()

	// 全局中间件链：Recovery → CORS → RequestID → Logger → Tracing → Metrics → RateLimit → CircuitBreaker
	engine.Use(
		middleware.Recovery(),       // panic 恢复
		middleware.CORS(),           // 跨域
		middleware.RequestID(),      // 请求 ID
		middleware.Logger(),         // 请求日志
		middleware.Tracing(),        // OpenTelemetry 追踪
		middleware.Metrics(),        // Prometheus 指标
		middleware.RateLimit(),      // 动态限流
		middleware.CircuitBreaker(), // 动态熔断
	)

	// /metrics 端点（Prometheus 抓取）
	engine.GET("/metrics", gin.WrapH(promhttp.Handler()))

	// Swagger UI 路由（通过环境变量 SWAGGER_ENABLED=false 关闭）
	if os.Getenv("SWAGGER_ENABLED") != "false" {
		engine.GET("/swagger/*any", ginSwagger.WrapHandler(swaggerFiles.Handler))
		slog.Info("swagger UI enabled", "path", "/swagger/index.html")
	}

	v1 := engine.Group("/api/v1")
	return &Server{engine: engine, router: v1}
}

// Engine 返回 gin.Engine，供外部注册路由（如 MCP）。
func (s *Server) Engine() *gin.Engine { return s.engine }

// V1 返回 /api/v1 路由组。
func (s *Server) V1() *gin.RouterGroup { return s.router }

// HandlerDeps 注入 Service 层依赖。
type HandlerDeps struct {
	ManualCMDBRepo     repository.ManualCMDBRepository
	ManualCMDBPurge    repository.ManualCMDBRepository
	SyncSvc            *service.SyncService
	SnapshotSvc        *service.SnapshotService
	AnalysisSvc        *service.AnalysisService
	DeviceSvc          *service.DeviceService
	ConfigMgr          *service.ConfigManager
	ConnectorSvc       *service.ConnectorService
	AlertSvc           *service.AlertService
	RCASvc             *service.RCAService
	ProviderRepo       repository.ProviderRepository
	ProviderMgr        *service.ProviderManager
	DeviceConfigRepo   repository.DeviceConfigRepository
	TopologyLayoutRepo repository.TopologyLayoutRepository
	AuthSvc            *service.AuthService
	AuthConfig         config.AuthConfig
	// Batfish 仿真导出依赖
	GraphDB   graph.GraphDB
	SnapMgr   *snapshot.SnapshotManager
	GraphLock *snapshot.GraphLock
	// Bastion 凭据、设备人工扩展属性、AI 只读执行网关与人类 WebSSH 终端依赖
	BastionRepo       repository.BastionRepository
	BastionConfig     config.BastionConfig
	BastionGateway    *bastion.Gateway
	WebSSHTicketStore *bastion.TicketStore
	WebSSHDialer      bastion.InteractiveDialer
	CastStore         *bastion.CastStore
}

// RegisterRoutes 注册全部 API 路由。
func (s *Server) RegisterRoutes(deps *HandlerDeps) {
	// 挂载认证鉴权中间件到 /api/v1 路由组（对 /health, /metrics, /swagger, /auth/* 等自动放行）
	s.router.Use(middleware.Auth(deps.AuthConfig))

	// 健康检查（不在 /api/v1 下）
	s.engine.GET("/health", handlers.Health)

	// 404 处理
	s.engine.NoRoute(func(c *gin.Context) {
		response.Fail(c, http.StatusNotFound, response.CodeNotFound, "not found")
	})

	// 创建 Handler 实例
	syncH := handlers.NewSyncHandler(deps.SyncSvc)
	snapshotH := handlers.NewSnapshotHandler(deps.SnapshotSvc)
	topologyH := handlers.NewTopologyHandler(deps.AnalysisSvc, deps.DeviceSvc, deps.TopologyLayoutRepo)
	deviceH := handlers.NewDeviceHandler(deps.DeviceSvc)
	configH := handlers.NewConfigHandler(deps.ConfigMgr)
	connectorH := handlers.NewConnectorHandler(deps.ConnectorSvc)
	alertH := handlers.NewAlertHandler(deps.AlertSvc)
	rcaH := handlers.NewRCAHandler(deps.RCASvc)
	mcpH := handlers.NewMCPHandler()

	// Auth 认证路由
	if deps.AuthSvc != nil {
		authH := handlers.NewAuthHandler(deps.AuthSvc)
		s.router.GET("/auth/config", authH.GetConfig)
		s.router.GET("/auth/login-url", authH.GetLoginURL)
		s.router.POST("/auth/login", authH.Login)
		s.router.POST("/auth/callback", authH.Callback)
		s.router.POST("/auth/dev-login", authH.DevLogin)
		s.router.GET("/auth/me", authH.GetCurrentUser)
		s.router.POST("/auth/change-password", authH.ChangePassword)

		// 用户管理接口（仅管理员角色可操作）
		s.router.GET("/users", authH.ListUsers)
		s.router.POST("/users", authH.CreateUser)
		s.router.PUT("/users/:id/password", authH.ResetPassword)
		s.router.PUT("/users/:id/role", authH.UpdateRole)
		s.router.DELETE("/users/:id", authH.DeleteUser)
	}

	// V1 API 路由
	// MCP Tools
	s.router.GET("/mcp/tools", mcpH.GetMCPTools)

	// RCA & SOP Stream
	s.router.GET("/rca/analyze/stream", rcaH.StreamAnalyzeIncident)
	s.router.POST("/rca/analyze/cancel", rcaH.CancelIncidentAnalysis)
	s.router.GET("/rca/reports", rcaH.ListReports)
	s.router.GET("/rca/reports/:id", rcaH.GetReportDetail)
	s.router.POST("/rca/reports/:id/feedback", rcaH.SubmitReportFeedback)
	s.router.GET("/rca/stats", rcaH.GetRCAStats)

	// Alerts & Incidents
	s.router.POST("/alerts/ingest", alertH.IngestAlerts)
	s.router.GET("/alerts/config", alertH.GetConfig)
	s.router.PUT("/alerts/config", alertH.UpdateConfig)
	s.router.GET("/alerts/feed", alertH.ListAlerts)
	s.router.GET("/alerts", alertH.ListAlerts)
	s.router.POST("/alerts/:id/dismiss", alertH.DismissAlert)
	s.router.POST("/alerts/:id/restore", alertH.RestoreAlert)
	s.router.POST("/alerts/batch-dismiss", alertH.BatchDismissAlerts)
	s.router.POST("/alerts/batch-restore", alertH.BatchRestoreAlerts)
	s.router.GET("/incidents", alertH.ListIncidents)
	s.router.GET("/incidents/stats", alertH.GetIncidentStats)
	s.router.GET("/incidents/:id", alertH.GetIncident)
	s.router.POST("/incidents/:id/resolve", alertH.ResolveIncident)
	s.router.DELETE("/incidents/:id", alertH.DeleteIncident)

	// Config
	s.router.GET("/config", configH.GetConfig)
	s.router.POST("/config", configH.SaveConfig)

	// Connector
	s.router.GET("/connectors", connectorH.ListConnectors)
	s.router.PUT("/connectors/:name", connectorH.UpdateConnector)
	s.router.PATCH("/connectors/:name/status", connectorH.ToggleStatus)
	s.router.POST("/connectors/:name/test", connectorH.TestConnector)

	// Providers (Data Sources)
	if deps.ProviderRepo != nil {
		provH := handlers.NewProviderHandler(deps.ProviderRepo, deps.ProviderMgr)
		s.router.GET("/providers", provH.ListProviders)
		s.router.GET("/providers/:id", provH.GetProvider)
		s.router.POST("/providers", provH.CreateProvider)
		s.router.PUT("/providers/:id", provH.UpdateProvider)
		s.router.DELETE("/providers/:id", provH.DeleteProvider)
		s.router.POST("/providers/:id/test", provH.TestProvider)
	}

	// Telemetry Metrics (时序遥测指标查询与迷你图)
	metricsH := handlers.NewMetricsHandler(deps.ProviderRepo)
	s.router.GET("/metrics/query", metricsH.QueryMetrics)

	// Device Config
	if deps.DeviceConfigRepo != nil {
		devCfgH := handlers.NewDeviceConfigHandler(deps.DeviceConfigRepo)
		s.router.GET("/devices/config/latest", devCfgH.GetLatestConfig)
		s.router.GET("/devices/config/history", devCfgH.GetConfigHistory)
		s.router.GET("/devices/config/blob/:hash", devCfgH.GetConfigByHash)
		s.router.GET("/devices/config/diff", devCfgH.DiffConfigs)
		s.router.GET("/devices/config/snapshot-diff", devCfgH.SnapshotDiffConfigs)
	}

	if deps.ManualCMDBRepo != nil && deps.SyncSvc != nil {
		cmdb := service.NewCMDBImportService(deps.SyncSvc, deps.ManualCMDBRepo, deps.ManualCMDBPurge, deps.BastionRepo)
		handlers.NewManualCMDBHandler(cmdb).Register(s.router)
	}
	// Bastion 凭据与设备人工扩展属性 (v5 spec_01)
	if deps.BastionRepo != nil {
		devExtH := handlers.NewDeviceExtHandler(deps.BastionRepo, deps.BastionConfig)
		s.router.GET("/bastion/credentials", devExtH.ListCredentials)
		s.router.POST("/bastion/credentials", devExtH.CreateCredential)
		s.router.PUT("/bastion/credentials/:id", devExtH.UpdateCredential)
		s.router.DELETE("/bastion/credentials/:id", devExtH.DeleteCredential)
		s.router.GET("/devices/:uid/ext", devExtH.GetDeviceExt)
		s.router.PUT("/devices/:uid/ext", devExtH.UpsertDeviceExt)
	}

	// Bastion 受控只读执行与审计查询 (v5 spec_02)
	if deps.BastionGateway != nil || deps.BastionRepo != nil {
		bastionH := handlers.NewBastionHandler(deps.BastionGateway, deps.BastionRepo)
		s.router.POST("/exec/readonly-cli", bastionH.ExecReadonlyCLI)
		s.router.GET("/bastion/audits", bastionH.ListAudits)
	}

	// Bastion WebSSH 独立直连终端、一次性票据与 .cast 录像下载 (v5 spec_04)
	if deps.BastionRepo != nil && deps.WebSSHTicketStore != nil {
		webSSHH := handlers.NewWebSSHHandler(
			deps.BastionRepo,
			bastion.NewGraphDeviceLocator(deps.GraphDB),
			deps.WebSSHTicketStore,
			deps.BastionConfig,
			deps.WebSSHDialer,
			handlers.WithCastStore(deps.CastStore),
		)
		s.router.POST("/webssh/tickets", webSSHH.IssueTicket)
		s.router.GET("/webssh/:device_uid", webSSHH.ServeWebSSH)
		// 显式匹配尾斜杠，避免 Gin 在进入中间件前将含票据的重定向地址写入调试日志。
		s.router.GET("/webssh/:device_uid/", webSSHH.ServeWebSSH)
		s.router.GET("/bastion/audits/:id/cast", webSSHH.DownloadAuditCast)
	}

	// Sync
	s.router.POST("/sync", syncH.FullSync)
	s.router.POST("/sync/webhook", syncH.Webhook)
	s.router.GET("/sync/logs", syncH.GetSyncLogs)

	// Snapshot
	s.router.GET("/snapshot", snapshotH.ListSnapshots)
	s.router.POST("/snapshot", snapshotH.CreateSnapshot)
	s.router.PUT("/snapshot/:name", snapshotH.UpdateSnapshotDescription)
	s.router.DELETE("/snapshot/:name", snapshotH.DeleteSnapshot)
	s.router.POST("/snapshot/restore", snapshotH.RestoreSnapshot)
	s.router.GET("/snapshot/diff", snapshotH.DiffSnapshots)

	// Batfish 仿真包导出
	if deps.GraphDB != nil {
		batfishH := handlers.NewBatfishExportHandler(deps.GraphDB, deps.SnapMgr, deps.DeviceConfigRepo, deps.GraphLock)
		s.router.GET("/snapshot/:name/batfish-export", batfishH.ExportBatfishZip)
	}

	// Audit
	s.router.GET("/audit", snapshotH.QueryAudit)

	// Topology
	s.router.GET("/topology", topologyH.QueryTopology)
	s.router.GET("/topology/timeline", topologyH.QueryTopologyTimeline)
	s.router.GET("/topology/blast-radius", topologyH.EvaluateBlastRadius)
	s.router.GET("/topology/live", topologyH.QueryTopologyLive)
	s.router.GET("/topology/layout", topologyH.GetTopologyLayout)
	s.router.POST("/topology/layout", topologyH.SaveTopologyLayout)

	// Device / Monitor
	s.router.GET("/device/:connector/:query_type", deviceH.QueryDeviceInfo)
	s.router.GET("/monitor/:connector/:query_type", deviceH.QueryMonitor)

	// 挂载内嵌前端静态资源与 SPA 路由兜底
	staticFS := webfs.GetFileSystem()
	fileServer := http.FileServer(staticFS)

	s.engine.NoRoute(func(c *gin.Context) {
		path := c.Request.URL.Path

		// 未匹配的后端 API 或 MCP 路由直接返回 404 JSON，避免返回 HTML
		if strings.HasPrefix(path, "/api/") || strings.HasPrefix(path, "/mcp/") {
			response.Fail(c, http.StatusNotFound, response.CodeNotFound, "endpoint not found")
			return
		}

		// 检查对应静态资源是否存在（如 /assets/*.js, /favicon.ico 等）
		relPath := strings.TrimPrefix(path, "/")
		if relPath != "" && webfs.Exists(relPath) {
			fileServer.ServeHTTP(c.Writer, c.Request)
			return
		}

		// 其余前端页面路由（如 /login, /topology, /users, / 等）返回 index.html 由 React Router 解析
		htmlData, err := webfs.ReadIndexHTML()
		if err != nil {
			c.String(http.StatusInternalServerError, "failed to load web ui")
			return
		}
		c.Data(http.StatusOK, "text/html; charset=utf-8", htmlData)
	})
}

// Run 启动 HTTP 服务器。
func (s *Server) Run(ctx context.Context, addr string) error {
	srv := &http.Server{
		Addr:              addr,
		Handler:           s.engine,
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		slog.Info("HTTP API server starting", "addr", addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		slog.Info("HTTP API server shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second) //nolint:contextcheck // 新 context 用于 shutdown，不应继承已取消的父 context
		defer cancel()
		return srv.Shutdown(shutdownCtx) //nolint:contextcheck // shutdownCtx 是新 context，不继承已取消的父 context
	case err := <-errCh:
		return err
	}
}
