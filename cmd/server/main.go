//	@title			Network Digital Twin API
//	@version		2.0.0
//	@description	网络数字孪生平台 REST API 文档。
//	@BasePath		/api/v1
//	@host			localhost:8080
//	@schemes		http
//
// Package main 服务入口
package main

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"
	"time"

	"gitlab.com/pml/network-digital-twin/internal/connector/netbox"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"gitlab.com/pml/network-digital-twin/internal/alert"
	"gitlab.com/pml/network-digital-twin/internal/api"
	"gitlab.com/pml/network-digital-twin/internal/api/middleware"
	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/bastion"
	"gitlab.com/pml/network-digital-twin/internal/config"
	"gitlab.com/pml/network-digital-twin/internal/connector"
	"gitlab.com/pml/network-digital-twin/internal/connector/controller"
	"gitlab.com/pml/network-digital-twin/internal/connector/mock"
	"gitlab.com/pml/network-digital-twin/internal/events"
	"gitlab.com/pml/network-digital-twin/internal/graph"
	intmcp "gitlab.com/pml/network-digital-twin/internal/mcp"
	"gitlab.com/pml/network-digital-twin/internal/normalizer"
	"gitlab.com/pml/network-digital-twin/internal/observability"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/schema"
	"gitlab.com/pml/network-digital-twin/internal/service"
	"gitlab.com/pml/network-digital-twin/internal/snapshot"
	"gitlab.com/pml/network-digital-twin/internal/sop"
)

func main() {
	// 0. 初始化彩色日志（DEBUG=灰, INFO=青, WARN=黄, ERROR=红）
	slog.SetDefault(slog.New(observability.NewColorHandler(os.Stderr, slog.LevelDebug)))

	// 1. 加载配置
	cfg, err := config.Load("configs/config.yaml")
	if err != nil {
		slog.Error("failed to load config", "error", err)
		os.Exit(1)
	}

	// 1.1 初始化 OpenTelemetry TracerProvider（V2-16）
	tp, err := observability.InitTracer(context.Background(), cfg.Observability.ServiceName, cfg.Observability.OTelEndpoint)
	if err != nil {
		slog.Error("failed to init tracer", "error", err)
		os.Exit(1)
	}
	defer func() { _ = tp.Shutdown(context.Background()) }()

	// 2. 初始化 SchemaRegistry + 加载 ontology
	reg := schema.NewSchemaRegistry()
	if err := reg.Load(cfg.Schema.OntologyDir); err != nil {
		slog.Error("failed to load ontology", "dir", cfg.Schema.OntologyDir, "error", err)
		os.Exit(1)
	}

	// 2.5 Graceful shutdown context（提前初始化，供 PG17、GraphDB 及全服务生命周期使用）
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// 3. 初始化 PostgreSQL 连接池并执行迁移（前置至 GraphDB 之前，确保 000021 迁移完成）
	graphDriver := cfg.Graph.Driver
	if graphDriver == "" {
		graphDriver = "pg_memory"
	}

	var pgPool *pgxpool.Pool
	if cfg.Postgres.Enabled {
		pool, pgErr := repository.NewPGPool(ctx, repository.PGConfig{
			URL:      cfg.Postgres.URL,
			MaxConns: cfg.Postgres.MaxConns,
			MinConns: cfg.Postgres.MinConns,
		})
		if pgErr != nil {
			if graphDriver == "pg_memory" {
				slog.Error("pg_memory driver requires postgresql: connection failed", "error", pgErr)
				os.Exit(1)
			}
			slog.Warn("postgresql disabled: connection failed, falling back to memory", "error", pgErr)
		} else {
			pgPool = pool
			defer pool.Close()
			if migErr := repository.RunMigrations(pool); migErr != nil {
				if graphDriver == "pg_memory" {
					slog.Error("pg_memory driver requires postgresql migrations to succeed", "error", migErr)
					os.Exit(1)
				}
				slog.Warn("database migrations failed", "error", migErr)
			}
			slog.Info("postgresql connected")
		}
	} else if graphDriver == "pg_memory" {
		slog.Error("pg_memory driver requires postgres.enabled=true")
		os.Exit(1)
	}

	// 3.5 初始化图数据库驱动（支持 pg_memory / neo4j 一键切换，默认 pg_memory）
	var gdb graph.GraphDB
	switch graphDriver {
	case "pg_memory":
		gdb, err = graph.NewPGMemoryGraph(ctx, pgPool, cfg.Snapshot.MaxActive)
		if err != nil {
			slog.Error("failed to init pg_memory graph driver", "error", err)
			os.Exit(1)
		}
		slog.Info("graph driver initialized", "driver", "pg_memory", "max_active_dbs", cfg.Snapshot.MaxActive)
	case "neo4j":
		gdb, err = graph.NewNeo4jClient(cfg.Neo4J)
		if err != nil {
			slog.Error("failed to connect neo4j", "error", err)
			os.Exit(1)
		}
		allLabels := collectAllLabels(reg)
		if err := gdb.EnsureIndexes(ctx, allLabels); err != nil {
			slog.Error("failed to ensure indexes", "error", err)
			os.Exit(1)
		}
		slog.Info("graph driver initialized", "driver", "neo4j", "uri", cfg.Neo4J.URI)
	default:
		slog.Error("unsupported graph driver", "driver", graphDriver)
		os.Exit(1)
	}
	defer gdb.Close()

	// 4. 初始化 GraphLock、Normalizer、GraphAssembler
	lock := snapshot.NewGraphLock()
	norm := normalizer.NewNormalizer(reg)
	asm := assembler.NewGraphAssembler(reg)

	// 5. 初始化 ConnectorRegistry + ConnectorFactory（配置驱动，替代硬编码）
	connRegistry := connector.NewConnectorRegistry()
	factory := connector.NewConnectorFactory()

	// 5.1 注册内置 builder（因循环导入限制在 cmd 层注册）
	factory.RegisterBuilder("mock", func(name string, cfg map[string]any, entityTypes []string) (connector.Connector, error) {
		dataDir, _ := cfg["data_dir"].(string)
		return mock.NewMockConnector(name, dataDir, entityTypes), nil
	})
	factory.RegisterBuilder("netbox", netbox.Builder())
	factory.RegisterBuilder("controller", controller.Builder())

	// 7.0 初始化 SnapshotManager（先于 SyncService，用于 FullSync 后自动导出快照）
	var snapOpts []snapshot.Option
	if pgPool != nil {
		snapOpts = append(snapOpts, snapshot.WithSnapshotRepository(
			repository.NewPGSnapshotRepository(pgPool),
		))
		snapOpts = append(snapOpts, snapshot.WithAuditRepository(
			repository.NewPGAuditLogRepository(pgPool),
		))
		slog.Info("postgresql snapshot + audit repository enabled")
	}
	snapMgr := snapshot.NewSnapshotManager(
		gdb, lock, cfg.Snapshot.Dir, cfg.Snapshot.MaxActive, snapOpts...,
	)
	snapMgr.SetRetentionDays(cfg.Snapshot.RetentionDays) // V1-20: TTL 保留策略
	if cfg.Snapshot.RetentionDays > 0 {
		snapMgr.CleanupExpired(ctx) // 启动时清理历史超期快照
	}

	// 7.0.5 初始化 ConnectorConfigRepository 并且从 connectors.yaml 导入初始化
	var connRepo repository.ConnectorConfigRepository
	if pgPool != nil {
		connRepo = repository.NewPGConnectorRepository(pgPool)
		slog.Info("postgresql connector config repository enabled")
	} else {
		connRepo = repository.NewMemConnectorRepository()
		slog.Info("memory connector config repository enabled (fallback)")
	}

	// 将 connectors.yaml 配置同步 Upsert 写入配置仓库（如果不存在）
	defaultConnectors, err := connector.LoadConnectorConfig("configs/connectors.yaml")
	if err != nil {
		slog.Error("failed to load connectors.yaml config", "error", err)
		os.Exit(1)
	}
	for _, entry := range defaultConnectors {
		// 如果有 Auth，将其一并打包进 config 中，以便 factory 实例化解析
		fullConfig := make(map[string]any)
		for k, v := range entry.Config {
			fullConfig[k] = v
		}
		if entry.Auth.Type != "" {
			fullConfig["auth"] = entry.Auth
		}

		configJSON, _ := json.Marshal(fullConfig)
		etJSON, _ := json.Marshal(entry.EntityTypes)

		// 仅在配置不存在时写入，防止覆盖用户已通过界面更改的参数
		if _, getErr := connRepo.GetByName(ctx, entry.Name); getErr != nil {
			if upsertErr := connRepo.Upsert(ctx, repository.ConnectorConfigRecord{
				Name:        entry.Name,
				Type:        entry.Type,
				Config:      configJSON,
				EntityTypes: etJSON,
				Status:      "active",
			}); upsertErr != nil {
				slog.Warn("init default connector config in db failed", "name", entry.Name, "error", upsertErr)
			}
		}
	}

	// 从配置仓库中加载所有连接器配置，并通过 Factory 动态实例化注册
	connRecords, err := connRepo.List(ctx)
	if err != nil {
		slog.Error("failed to list connector configs from repository", "error", err)
		os.Exit(1)
	}
	for _, rec := range connRecords {
		if rec.Status == "disabled" {
			slog.Info("connector is disabled, skipping registration", "name", rec.Name, "type", rec.Type)
			continue
		}
		var configMap map[string]any
		_ = json.Unmarshal(rec.Config, &configMap)
		var ets []string
		_ = json.Unmarshal(rec.EntityTypes, &ets)

		c, err := factory.Create(connector.ConnectorConfigEntry{
			Name:        rec.Name,
			Type:        rec.Type,
			Config:      configMap,
			EntityTypes: ets,
		})
		if err != nil {
			slog.Error("failed to instantiate connector at startup", "name", rec.Name, "error", err)
			os.Exit(1)
		}
		connRegistry.Register(c)
		slog.Info("connector loaded from config repository", "name", rec.Name, "type", rec.Type)
	}

	connectorSvc := service.NewConnectorService(connRepo, connRegistry, factory)

	var configMgr *service.ConfigManager

	// 8. 初始化 ConfigRepository, SyncScheduler 与 ConfigManager
	var configRepo repository.ConfigRepository
	if pgPool != nil {
		configRepo = repository.NewPGConfigRepository(pgPool)
		slog.Info("postgresql config repository enabled")
	} else {
		configRepo = repository.NewMemConfigRepository()
		slog.Info("memory config repository enabled (fallback)")
	}

	configMgr = service.NewConfigManager(configRepo, nil, snapMgr, "configs/config.yaml", *cfg)
	if err := configMgr.LoadAndApply(ctx); err != nil {
		slog.Warn("load dynamic configurations failed, using defaults", "error", err)
	}

	// ── 从数据库动态配置覆盖 EventBus 参数 ─────────────────
	// 用 UI 保存到 PostgreSQL 的动态配置覆盖 config.yaml 默认值
	{
		dynCfg := configMgr.Get()
		cfg.EventBus.Mode = dynCfg.EventBusMode
		if dynCfg.EventBusKafkaBrokers != "" {
			cfg.EventBus.Kafka.Brokers = splitBrokers(dynCfg.EventBusKafkaBrokers)
		}
		if dynCfg.EventBusKafkaTopic != "" {
			cfg.EventBus.Kafka.Topic = dynCfg.EventBusKafkaTopic
		}
		if dynCfg.EventBusKafkaGroupID != "" {
			cfg.EventBus.Kafka.GroupID = dynCfg.EventBusKafkaGroupID
		}
		if dynCfg.ChannelBuffer > 0 {
			cfg.Channel.BufferSize = dynCfg.ChannelBuffer
		}
	}
	// 6. 初始化事件总线层（EventBus Layer）
	// EventBus 是数据源和图数据库写入之间的中间管道层。
	// cfg.EventBus.Mode 决定使用哪种实现：
	//   - "channel": 内存 Channel（默认，V1 兼容）
	//   - "kafka":   Kafka Topic（持久化）
	// Fallback 机制仅作用于 EventBus 层：Kafka 不可用时自动降级到 Channel。
	var publisher events.EventPublisher
	var consumer events.EventConsumer

	switch cfg.EventBus.Mode {
	case "kafka":
		saramaCfg, err := events.NewSaramaConfig(cfg.EventBus.Kafka.SASLUser, cfg.EventBus.Kafka.SASLPass)
		if err != nil {
			slog.Error("create sarama config", "error", err)
			os.Exit(1)
		}

		// Kafka Publisher（primary）
		kafkaPub, err := events.NewKafkaPublisher(
			cfg.EventBus.Kafka.Brokers, cfg.EventBus.Kafka.Topic, saramaCfg,
		)
		if err != nil {
			slog.Error("create kafka publisher", "error", err)
			os.Exit(1)
		}

		// Channel Publisher（fallback）：Kafka 不可用时自动降级
		channelFallbackPub, _ := events.NewChannelEventBus(cfg.Channel.BufferSize)
		publisher = events.NewFallbackPublisher(kafkaPub, channelFallbackPub, 30*time.Second)

		// EventBus Consumer（V2-03）：与 Publisher 共享同一个 Topic
		consumer, err = events.NewKafkaConsumer(
			cfg.EventBus.Kafka.Brokers,
			cfg.EventBus.Kafka.Topic,
			cfg.EventBus.Kafka.GroupID,
			saramaCfg,
		)
		if err != nil {
			slog.Error("create kafka consumer", "error", err)
			os.Exit(1)
		}
		slog.Info("event bus: Kafka mode (with Channel fallback)",
			"brokers", cfg.EventBus.Kafka.Brokers,
			"topic", cfg.EventBus.Kafka.Topic,
		)
	default: // "channel"
		pub, con := events.NewChannelEventBus(cfg.Channel.BufferSize)
		publisher = pub
		consumer = con
		slog.Info("event bus: Channel mode", "buffer_size", cfg.Channel.BufferSize)
	}

	// 6.1 数据源层（DataSource Layer）
	// 所有外部数据源（包括拓扑变更流与监控告警流）已全面升级为 Keep 风格的 Data Providers 中台体系，
	// 由下方 ProviderManager 从 data_providers 专表动态加载、按需拉起并统一调度生命周期。

	// 7.0 前置初始化 BastionRepository（SSH 凭据与设备人工扩展属性），供 SyncService FullSync 凭据同步与下游服务复用
	var bastionRepo repository.BastionRepository
	if pgPool != nil {
		bastionRepo = repository.NewPGBastionRepository(pgPool)
		slog.Info("postgresql bastion repository enabled")
	} else {
		bastionRepo = repository.NewMemBastionRepository()
		slog.Info("memory bastion repository enabled (fallback)")
	}
	if len(cfg.Bastion.AESKey) != 32 {
		slog.Warn("bastion.aes_key is not configured or not 32 bytes; SSH credential writes and FullSync credential sync will be skipped",
			"configured_len", len(cfg.Bastion.AESKey),
		)
	}

	// 7.1 初始化 SyncService
	var syncOpts []service.SyncOption
	var manualRepo, purgeRepo repository.ManualCMDBRepository
	if pgPool != nil {
		manualRepo = repository.NewPGManualCMDBRepository(pgPool)
		purgeRepo = repository.NewPGManualCMDBRepository(pgPool, true)
		syncOpts = append(syncOpts, service.WithManualCMDBRepository(manualRepo))
	}
	var deviceConfigRepo repository.DeviceConfigRepository
	if pgPool != nil {
		syncOpts = append(syncOpts, service.WithSyncLogRepository(
			repository.NewPGSyncLogRepository(pgPool),
		))
		deviceConfigRepo = repository.NewPGDeviceConfigRepository(pgPool)
		slog.Info("postgresql device config repository enabled")
	} else {
		syncOpts = append(syncOpts, service.WithSyncLogRepository(
			repository.NewMemSyncLogRepository(),
		))
		deviceConfigRepo = repository.NewMemDeviceConfigRepository()
		slog.Info("memory device config repository enabled (fallback)")
	}
	syncOpts = append(syncOpts, service.WithSnapshotManager(snapMgr))
	syncOpts = append(syncOpts, service.WithAutoCheckpointFunc(func() bool {
		if configMgr != nil {
			return configMgr.Get().AutoCheckpoint
		}
		return true // 默认值
	}))
	syncOpts = append(syncOpts, service.WithDeviceConfigRepository(deviceConfigRepo))
	syncOpts = append(syncOpts, service.WithDeviceConfigSyncFunc(func() bool {
		if configMgr != nil {
			return configMgr.Get().DeviceConfigSyncEnabled
		}
		return false
	}))
	if bastionRepo != nil && len(cfg.Bastion.AESKey) == 32 {
		syncOpts = append(syncOpts, service.WithBastionCredentialSync(bastionRepo, []byte(cfg.Bastion.AESKey)))
		slog.Info("fullsync device SSH credential sync enabled")
	}

	syncSvc := service.NewSyncService(
		connRegistry, norm, asm, gdb, lock, publisher, consumer, syncOpts...,
	)
	syncSvc.StartConsumer(ctx)
	slog.Info("sync service event consumer started")

	// 7.3 V2-08: Schema 版本追踪
	var schemaRepo repository.SchemaVersionRepository
	if pgPool != nil {
		schemaRepo = repository.NewPGSchemaVersionRepository(pgPool)
		currentVersion := computeSchemaVersion(reg)
		latest, _ := schemaRepo.Latest(ctx)
		if latest == nil || latest.Version != currentVersion {
			if err := schemaRepo.Create(ctx, &repository.SchemaVersionRecord{
				Version:       currentVersion,
				EntityTypes:   marshalEntityTypes(reg),
				RelationTypes: marshalRelationTypes(reg),
				AppliedAt:     time.Now(),
				Description:   "auto-detected schema change",
			}); err != nil {
				slog.Warn("record schema version", "error", err)
			} else {
				slog.Info("schema version recorded", "version", currentVersion)
			}
		}
	}

	scheduler := service.NewSyncScheduler(syncSvc)
	defer scheduler.Stop()
	configMgr.SetScheduler(scheduler)
	// 8.5 初始化 SnapshotService
	snapshotSvc := service.NewSnapshotService(snapMgr)

	// 10. 初始化 DeviceService（只读，不需要 GraphLock）
	deviceSvc := service.NewDeviceService(connRegistry)

	// 10.1 初始化 AlertRepository 与 AlertService (告警治理与事件中心持久化)
	var alertRepo repository.AlertRepository
	if pgPool != nil {
		alertRepo = repository.NewPGAlertRepository(pgPool)
		slog.Info("postgresql alert repository enabled")
	} else {
		alertRepo = repository.NewMemAlertRepository()
		slog.Info("memory alert repository enabled (fallback)")
	}
	// P0 修复：注入 SchemaRegistry，确保告警 EntityURI 格式与图节点 URI 严格一致。
	// keyMapper 为 nil 表示直接使用告警 labels 中的原始值作为 stableKey 值；
	// 若告警侧用 hostname 而图中以 serial_number 作为 stableKey，需在此注册转换函数。
	alertAgg := alert.NewAlertAggregatorWithSchema(alert.DefaultAggregatorConfig(), reg, nil)
	alertSvc := service.NewAlertService(alertAgg, alertRepo)
	if err := alertSvc.InitFromRepo(ctx); err != nil {
		slog.Warn("init alert service from repo failed", "error", err)
	}

	// 10.2 初始化 AnalysisService (支持快照拓扑、时间轴聚合与设备人工扩展属性自动左联)
	analysisSvc := service.NewAnalysisService(
		gdb, lock,
		service.WithAnalysisSnapshotManager(snapMgr),
		service.WithAnalysisAlertService(alertSvc),
		service.WithAnalysisBastionRepo(bastionRepo),
	)

	// 10.3 初始化 ProviderRepository 与 ProviderManager (多源数据中台，动态管理所有数据源)
	var providerRepo repository.ProviderRepository
	if pgPool != nil {
		providerRepo = repository.NewPGProviderRepository(pgPool)
		slog.Info("postgresql provider repository enabled")
	} else {
		providerRepo = repository.NewMemProviderRepository()
		slog.Info("memory provider repository enabled (fallback)")
	}
	providerMgr := service.NewProviderManager(providerRepo, alertSvc, syncSvc)
	if err := providerMgr.Start(ctx); err != nil {
		slog.Warn("provider manager start failed", "error", err)
	}
	defer providerMgr.StopAll()

	// 10.4 初始化 Bastion 受控只读 SSH 执行网关（AI 专属池 + 1+8 队列 + 白名单 + 全量审计）
	bastionGW := bastion.NewGateway(
		bastionRepo,
		bastion.NewGraphDeviceLocator(gdb),
		cfg.Bastion,
		bastion.NewDefaultSSHDialer(),
		nil,
	)
	defer func() { _ = bastionGW.Close() }()

	// 10.4.5 初始化人类 WebSSH 一次性票据存储与后台 .cast 过期/磁盘配额清理任务（与 AI 池 100% 物理隔离）
	webSSHTickets := bastion.NewTicketStore(bastion.DefaultTicketTTL)
	defer webSSHTickets.Close()
	castStore := bastion.NewCastStore(cfg.Bastion.CastDir)
	go func() {
		runCastMaintenance := func(stage string) {
			if removed, err := castStore.CleanupExpiredCasts(cfg.Bastion.CastRetentionDays); err != nil {
				slog.Warn("bastion cast expiration cleanup failed", "stage", stage, "error", err)
			} else if removed > 0 {
				slog.Info("bastion cast expiration cleanup completed", "stage", stage, "removed", removed)
			}
			if cfg.Bastion.CastMaxTotalMB > 0 {
				maxBytes := int64(cfg.Bastion.CastMaxTotalMB) * 1024 * 1024
				if removed, freed, err := castStore.EnforceCastDiskQuota(maxBytes); err != nil {
					slog.Warn("bastion cast disk quota cleanup failed", "stage", stage, "error", err)
				} else if removed > 0 {
					slog.Warn("bastion cast disk quota cleanup completed", "stage", stage, "removed", removed, "freed_bytes", freed)
				}
			}
		}

		runCastMaintenance("startup")
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				runCastMaintenance("scheduled")
			}
		}
	}()

	// 11. 构建 MCP Server 并注册工具（通过 MCPOption 条件注入 BastionGateway）
	mcpServer := intmcp.NewNetworkTwinServer(
		analysisSvc, snapshotSvc, syncSvc, deviceSvc,
		intmcp.WithBastionGateway(bastionGW),
	)

	// 11.2 初始化 SOP 客户端与 RCA 根因排查服务
	var rcaRepo repository.RCARepository
	if pgPool != nil {
		rcaRepo = repository.NewPGRCARepository(pgPool)
		slog.Info("postgresql rca report repository enabled")
	} else {
		rcaRepo = repository.NewMemRCARepository()
		slog.Info("memory rca report repository enabled (fallback)")
	}
	sopClient := sop.NewHTTPClient(cfg.SOP)
	rcaSvc := service.NewRCAService(alertRepo, rcaRepo, sopClient)
	rcaSvc.SetConfigManager(configMgr)

	// 11.3 串联全局事件自动化排障 Hook（根据系统设置的动态策略自动调度后台排查）
	alertSvc.SetIncidentHook(func(ctx context.Context, inc *alert.Incident) {
		if configMgr == nil || inc == nil {
			return
		}
		dynCfg := configMgr.Get()
		if !dynCfg.RCAAutoAnalyze {
			return
		}
		// 校验触发严重度策略
		switch dynCfg.RCATriggerSeverity {
		case "critical_only":
			if inc.Severity != alert.SeverityCritical {
				return
			}
		case "major_critical":
			if inc.Severity != alert.SeverityCritical && inc.Severity != alert.SeverityMajor {
				return
			}
		}
		if err := rcaSvc.StartAutoAnalysis(ctx, inc); err != nil {
			slog.Warn("auto analyze incident failed", "incident_id", inc.ID, "error", err)
		}
	})

	// 11.5 初始化 UserRepository 与 AuthService
	var userRepo repository.UserRepository
	if pgPool != nil {
		userRepo = repository.NewPGUserRepository(pgPool)
		slog.Info("postgresql user repository enabled")
	} else {
		userRepo = repository.NewMemUserRepository()
		slog.Info("memory user repository enabled (fallback)")
	}
	authSvc := service.NewAuthService(cfg.Auth, userRepo)
	if err := authSvc.EnsureDefaultAdmin(ctx); err != nil {
		slog.Warn("ensure default admin user failed", "err", err)
	}

	// 11.6 初始化 TopologyLayoutRepository (全局拓扑坐标持久化)
	var topologyLayoutRepo repository.TopologyLayoutRepository
	if pgPool != nil {
		topologyLayoutRepo = repository.NewPGTopologyLayoutRepository(pgPool)
		slog.Info("postgresql topology layout repository enabled")
	} else {
		topologyLayoutRepo = repository.NewMemTopologyLayoutRepository()
		slog.Info("memory topology layout repository enabled (fallback)")
	}

	// 12. 创建 Gin HTTP API Server（V2-11）
	apiServer := api.NewServer()
	apiServer.RegisterRoutes(&api.HandlerDeps{
		SyncSvc:        syncSvc,
		ManualCMDBRepo: manualRepo, ManualCMDBPurge: purgeRepo,
		SnapshotSvc:        snapshotSvc,
		AnalysisSvc:        analysisSvc,
		DeviceSvc:          deviceSvc,
		ConfigMgr:          configMgr,
		ConnectorSvc:       connectorSvc,
		AlertSvc:           alertSvc,
		RCASvc:             rcaSvc,
		ProviderRepo:       providerRepo,
		ProviderMgr:        providerMgr,
		DeviceConfigRepo:   deviceConfigRepo,
		TopologyLayoutRepo: topologyLayoutRepo,
		AuthSvc:            authSvc,
		AuthConfig:         cfg.Auth,
		GraphDB:            gdb,
		SnapMgr:            snapMgr,
		GraphLock:          lock,
		BastionRepo:        bastionRepo,
		BastionConfig:      cfg.Bastion,
		BastionGateway:     bastionGW,
		WebSSHTicketStore:  webSSHTickets,
		CastStore:          castStore,
		WebSSHDialer:       bastion.NewDefaultInteractiveDialer(),
	})

	// 12.1 MCP 路由嵌入 Gin（同时挂载 /mcp 与 /mcp/*path 避免 POST /mcp 307 重定向丢失 Body，强制鉴权）
	mcpHandler := mcpsdk.NewStreamableHTTPHandler(
		func(_ *http.Request) *mcpsdk.Server { return mcpServer }, nil,
	)
	mcpAuth := middleware.Auth(cfg.Auth)
	apiServer.Engine().Any("/mcp", mcpAuth, gin.WrapH(mcpHandler))
	apiServer.Engine().Any("/mcp/*path", mcpAuth, gin.WrapH(mcpHandler))

	// 13. 启动 Gin HTTP API Server（统一端口 8080）
	addr := fmt.Sprintf(":%d", cfg.Server.Port)
	serverErr := make(chan error, 1)
	go func() {
		serverErr <- apiServer.Run(ctx, addr)
	}()

	// 14. 等待退出信号或服务器错误
	select {
	case <-ctx.Done():
		slog.Info("received shutdown signal")
	case err := <-serverErr:
		if err != nil {
			slog.Error("HTTP API server error", "error", err)
		}
	}

	// 15. 优雅退出：先停 consumer，再停 publisher
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()

	slog.Info("shutting down event bus...")
	if err := consumer.Close(); err != nil {
		slog.Error("close consumer", "error", err)
	}
	if err := publisher.Close(); err != nil {
		slog.Error("close publisher", "error", err)
	}
	slog.Info("shutdown complete", "timeout", shutdownCtx)
}

// collectAllLabels 遍历所有 EntityType，收集包含基类在内的所有 Label（去重）。
func collectAllLabels(reg schema.SchemaRegistry) []string {
	seen := make(map[string]bool)
	var labels []string
	for _, et := range reg.ListEntityTypes() {
		for _, label := range reg.GetLabels(et.Metadata.Name) {
			if !seen[label] {
				seen[label] = true
				labels = append(labels, label)
			}
		}
	}
	return labels
}

// computeSchemaVersion 基于所有 EntityType 名称排序后计算 SHA256 哈希，取前 4 字节转为 int。
func computeSchemaVersion(reg schema.SchemaRegistry) int {
	names := make([]string, 0, len(reg.ListEntityTypes()))
	for _, et := range reg.ListEntityTypes() {
		names = append(names, et.Metadata.Name)
	}
	sort.Strings(names)
	h := sha256.Sum256([]byte(strings.Join(names, ",")))
	return int(binary.BigEndian.Uint32(h[:4]))
}

// marshalEntityTypes 将所有 EntityType 序列化为 JSON。
func marshalEntityTypes(reg schema.SchemaRegistry) []byte {
	type etSummary struct {
		Name   string   `json:"name"`
		Labels []string `json:"labels,omitempty"`
	}
	items := make([]etSummary, 0, len(reg.ListEntityTypes()))
	for _, et := range reg.ListEntityTypes() {
		items = append(items, etSummary{
			Name:   et.Metadata.Name,
			Labels: et.Metadata.Labels,
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	data, _ := json.Marshal(items)
	return data
}

// marshalRelationTypes 将所有 RelationType 序列化为 JSON。
func marshalRelationTypes(reg schema.SchemaRegistry) []byte {
	type rtSummary struct {
		Name   string   `json:"name"`
		Source []string `json:"source"`
		Target []string `json:"target"`
	}
	items := make([]rtSummary, 0, len(reg.ListRelationTypes()))
	for _, rt := range reg.ListRelationTypes() {
		items = append(items, rtSummary{
			Name:   rt.Metadata.Name,
			Source: rt.Spec.Source,
			Target: rt.Spec.Target,
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	data, _ := json.Marshal(items)
	return data
}

// splitBrokers 将逗号分隔的 broker 字符串转为 []string，供 Kafka 配置覆盖使用。
func splitBrokers(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}
