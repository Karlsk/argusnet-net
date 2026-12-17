package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gitlab.com/pml/network-digital-twin/internal/assembler"
	"gitlab.com/pml/network-digital-twin/internal/connector"
	"gitlab.com/pml/network-digital-twin/internal/connector/mock"
	"gitlab.com/pml/network-digital-twin/internal/normalizer"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/snapshot"
	"gitlab.com/pml/network-digital-twin/pkg/crypto"
)

// ---------------------------------------------------------------------------
// V2-07: SyncLogRepository 集成测试
// ---------------------------------------------------------------------------

// mockSyncLogRepo 用于测试的 SyncLogRepository mock。
type mockSyncLogRepo struct {
	mu        sync.Mutex
	records   []repository.SyncLogRecord
	createErr error // 注入错误
}

var _ repository.SyncLogRepository = (*mockSyncLogRepo)(nil)

func (m *mockSyncLogRepo) Create(_ context.Context, r repository.SyncLogRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.createErr != nil {
		return m.createErr
	}
	m.records = append(m.records, r)
	return nil
}

func (m *mockSyncLogRepo) List(_ context.Context, _ int) ([]repository.SyncLogRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.records, nil
}

func (m *mockSyncLogRepo) ListByType(_ context.Context, syncType string, _ int) ([]repository.SyncLogRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var filtered []repository.SyncLogRecord
	for _, r := range m.records {
		if r.SyncType == syncType {
			filtered = append(filtered, r)
		}
	}
	return filtered, nil
}

func (m *mockSyncLogRepo) Count(_ context.Context) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return int64(len(m.records)), nil
}

// TestFullSync_WithSyncLogRepo 验证 FullSync 成功后 syncLogRepo 有记录。
func TestFullSync_WithSyncLogRepo(t *testing.T) {
	reg := loadTestOntology(t)

	dataDir := filepath.Join("..", "..", "testdata", "mock_netbox")
	if _, err := os.Stat(dataDir); os.IsNotExist(err) {
		t.Skipf("testdata/mock_netbox not found at %s, skipping", dataDir)
	}

	conn := mock.NewMockConnector("mock-netbox", dataDir, []string{
		"Device", "Interface", "ISIS", "Link", "Network_Slice",
	})
	registry := connector.NewConnectorRegistry()
	registry.Register(conn)

	norm := normalizer.NewNormalizer(reg)
	asm := assembler.NewGraphAssembler(reg)
	gdb := &mockGraphDB{}
	lock := snapshot.NewGraphLock()

	syncLog := &mockSyncLogRepo{}
	svc := NewSyncService(registry, norm, asm, gdb, lock, nopEventBus{}, nopEventBus{},
		WithSyncLogRepository(syncLog))

	_, err := svc.FullSync(context.Background())
	if err != nil {
		t.Fatalf("FullSync() error = %v", err)
	}

	// 验证 syncLogRepo 有 1 条记录
	syncLog.mu.Lock()
	defer syncLog.mu.Unlock()
	if len(syncLog.records) != 1 {
		t.Fatalf("expected 1 sync log record, got %d", len(syncLog.records))
	}

	rec := syncLog.records[0]
	if rec.SyncType != "full" {
		t.Errorf("SyncType = %q, want %q", rec.SyncType, "full")
	}
	if rec.Status != "success" {
		t.Errorf("Status = %q, want %q", rec.Status, "success")
	}
	if rec.NodesCreated != 21 {
		t.Errorf("NodesCreated = %d, want 21", rec.NodesCreated)
	}
	if rec.DurationMs < 0 {
		t.Errorf("DurationMs = %d, want >= 0", rec.DurationMs)
	}
}

// TestFullSync_SyncLogRepoError 验证 syncLogRepo.Create 失败不阻断 FullSync。
func TestFullSync_SyncLogRepoError(t *testing.T) {
	reg := loadTestOntology(t)

	registry := connector.NewConnectorRegistry()
	// 注册一个有数据的 connector
	conn := &mockConnector{
		name:        "test-conn",
		entityTypes: []string{"Device"},
		resources: map[string][]connector.Resource{
			"Device": {
				{Kind: "Device", ID: "1", Properties: map[string]any{
					"serial_number": "SN001", "hostname": "router-01", "vendor": "Huawei",
					"model": "NE40E", "status": "Up",
				}},
			},
		},
	}
	registry.Register(conn)

	norm := normalizer.NewNormalizer(reg)
	asm := assembler.NewGraphAssembler(reg)
	gdb := &mockGraphDB{}
	lock := snapshot.NewGraphLock()

	// 注入错误的 syncLogRepo
	syncLog := &mockSyncLogRepo{createErr: errors.New("pg connection lost")}
	svc := NewSyncService(registry, norm, asm, gdb, lock, nopEventBus{}, nopEventBus{},
		WithSyncLogRepository(syncLog))

	result, err := svc.FullSync(context.Background())

	// FullSync 应成功（syncLogRepo 失败仅 slog.Warn）
	if err != nil {
		t.Fatalf("FullSync() error = %v, want nil (sync log error should not block)", err)
	}
	if result.NodesCreated != 1 {
		t.Errorf("NodesCreated = %d, want 1", result.NodesCreated)
	}
}

// TestIncrementalSync_WithSyncLogRepo 验证 IncrementalSync 成功后有同步日志。
func TestIncrementalSync_WithSyncLogRepo(t *testing.T) {
	reg := loadTestOntology(t)

	registry := connector.NewConnectorRegistry()
	norm := normalizer.NewNormalizer(reg)
	asm := assembler.NewGraphAssembler(reg)
	gdb := &mockGraphDB{}
	lock := snapshot.NewGraphLock()

	syncLog := &mockSyncLogRepo{}
	svc := NewSyncService(registry, norm, asm, gdb, lock, nopEventBus{}, nopEventBus{},
		WithSyncLogRepository(syncLog))

	event := SyncEvent{
		Action:     "update",
		EntityType: "Device",
		Data: []map[string]any{
			{"serial_number": "SN001", "hostname": "router-01", "vendor": "Huawei", "model": "NE40E", "status": "Up"},
		},
	}

	_, err := svc.IncrementalSync(context.Background(), event)
	if err != nil {
		t.Fatalf("IncrementalSync() error = %v", err)
	}

	syncLog.mu.Lock()
	defer syncLog.mu.Unlock()
	if len(syncLog.records) != 1 {
		t.Fatalf("expected 1 sync log record, got %d", len(syncLog.records))
	}

	rec := syncLog.records[0]
	if rec.SyncType != "incremental" {
		t.Errorf("SyncType = %q, want %q", rec.SyncType, "incremental")
	}
	if rec.Status != "success" {
		t.Errorf("Status = %q, want %q", rec.Status, "success")
	}
	if rec.NodesCreated != 1 {
		t.Errorf("NodesCreated = %d, want 1", rec.NodesCreated)
	}
}

// ---------------------------------------------------------------------------
// spec 04b: FullSync 设备 SSH 凭据自动同步测试
// ---------------------------------------------------------------------------

type mockCredConnector struct {
	*mockConnector
	creds    []connector.DeviceCredentialRecord
	fetchErr error
	onFetch  func()
}

var _ connector.DeviceCredentialFetcher = (*mockCredConnector)(nil)

func (m *mockCredConnector) FetchDeviceCredentials(_ context.Context) ([]connector.DeviceCredentialRecord, error) {
	if m.onFetch != nil {
		m.onFetch()
	}
	if m.fetchErr != nil {
		return nil, m.fetchErr
	}
	return m.creds, nil
}

func TestFullSync_CredentialSync_DedupManualProtectionAndLockReleased(t *testing.T) {
	reg := loadTestOntology(t)
	aesKey := []byte("0123456789abcdef0123456789abcdef")

	bastionRepo := repository.NewMemBastionRepository()
	// 预先创建一条运维手工凭据并绑定到 DEV-MANUAL
	manualEnc, err := crypto.EncryptAESGCM(aesKey, "ManualOnlyPass!")
	if err != nil {
		t.Fatalf("EncryptAESGCM failed: %v", err)
	}
	manualCred := &repository.SSHCredential{
		CredName:        "ops-dedicated-ro",
		SSHPort:         22,
		Username:        "ops_ro",
		AuthType:        "PASSWORD",
		EncryptedSecret: manualEnc,
		PrivilegeLevel:  "READ_ONLY",
		CreatedBy:       "ops",
	}
	if err := bastionRepo.CreateCredential(context.Background(), manualCred); err != nil {
		t.Fatalf("CreateCredential failed: %v", err)
	}
	manualID := manualCred.ID
	if err := bastionRepo.UpsertDeviceExtAttr(context.Background(), &repository.DeviceExtAttr{
		DeviceUID:       "DEV-MANUAL",
		SSHCredentialID: &manualID,
		SiteLocation:    "北京核心机房",
		UpdatedBy:       "ops",
	}); err != nil {
		t.Fatalf("UpsertDeviceExtAttr failed: %v", err)
	}

	// 构造 10 台同账号密码设备 + 1 台人工绑定设备
	creds := make([]connector.DeviceCredentialRecord, 0, 11)
	devices := make([]connector.Resource, 0, 11)
	for i := 1; i <= 10; i++ {
		uid := fmt.Sprintf("NJ-PE-%02d", i)
		devices = append(devices, connector.Resource{
			Kind: "Device", ID: uid,
			Properties: map[string]any{
				"serial_number": uid, "hostname": uid, "vendor": "Huawei", "model": "CE6881", "status": "Up",
			},
		})
		creds = append(creds, connector.DeviceCredentialRecord{
			DeviceUID:      uid,
			ConnectorName:  "ctrl-prod",
			SSHPort:        22,
			Username:       "netops",
			AuthType:       "PASSWORD",
			PlainSecret:    "SharedPass#2026",
			PrivilegeLevel: "READ_ONLY",
		})
	}
	creds = append(creds, connector.DeviceCredentialRecord{
		DeviceUID:      "DEV-MANUAL",
		ConnectorName:  "ctrl-prod",
		SSHPort:        22,
		Username:       "netops",
		AuthType:       "PASSWORD",
		PlainSecret:    "SharedPass#2026",
		PrivilegeLevel: "READ_ONLY",
	})

	lock := snapshot.NewGraphLock()
	lockWasFreeDuringFetch := false
	credConn := &mockCredConnector{
		mockConnector: &mockConnector{
			name:        "ctrl-prod",
			entityTypes: []string{"Device"},
			resources:   map[string][]connector.Resource{"Device": devices},
		},
		creds: creds,
		onFetch: func() {
			// 验证 GraphLock 写锁已释放：能够立即获取 RLock() 绝不死锁
			done := make(chan struct{})
			go func() {
				lock.RLock()
				close(done)
				lock.RUnlock()
			}()
			select {
			case <-done:
				lockWasFreeDuringFetch = true
			case <-time.After(500 * time.Millisecond):
				lockWasFreeDuringFetch = false
			}
		},
	}

	registry := connector.NewConnectorRegistry()
	registry.Register(credConn)

	svc := NewSyncService(
		registry,
		normalizer.NewNormalizer(reg),
		assembler.NewGraphAssembler(reg),
		&mockGraphDB{},
		lock,
		nopEventBus{},
		nopEventBus{},
		WithBastionCredentialSync(bastionRepo, aesKey),
	)

	res, err := svc.FullSync(context.Background())
	if err != nil {
		t.Fatalf("FullSync() error = %v", err)
	}
	if !lockWasFreeDuringFetch {
		t.Fatal("GraphLock write lock must be released before syncDeviceCredentials runs")
	}
	if res.CredentialsSynced != 10 {
		t.Errorf("CredentialsSynced = %d, want 10", res.CredentialsSynced)
	}
	if res.CredentialsSkippedManual != 1 {
		t.Errorf("CredentialsSkippedManual = %d, want 1", res.CredentialsSkippedManual)
	}

	// 验证 10 台同账号密码设备去重为 1 条 controller_sync 凭据（加原本 1 条人工凭据 = 共 2 条）
	allCreds, err := bastionRepo.ListCredentials(context.Background())
	if err != nil {
		t.Fatalf("ListCredentials failed: %v", err)
	}
	var syncedCred *repository.SSHCredential
	syncedCount := 0
	for _, c := range allCreds {
		if c.CreatedBy == "controller_sync" {
			syncedCount++
			syncedCred = c
		}
	}
	if syncedCount != 1 || syncedCred == nil {
		t.Fatalf("expected exactly 1 deduplicated controller_sync credential, got %d (total=%d)", syncedCount, len(allCreds))
	}
	if !strings.HasPrefix(syncedCred.CredName, "sync:ctrl-prod:netops:") {
		t.Errorf("unexpected credName = %q", syncedCred.CredName)
	}
	plain, err := crypto.DecryptAESGCM(aesKey, syncedCred.EncryptedSecret)
	if err != nil || plain != "SharedPass#2026" {
		t.Fatalf("DecryptAESGCM = (%q, %v), want SharedPass#2026", plain, err)
	}

	// 验证 10 台设备均绑定同一 syncedCred.ID，且 DEV-MANUAL 仍保留原 manualID
	for i := 1; i <= 10; i++ {
		uid := fmt.Sprintf("NJ-PE-%02d", i)
		ext, gErr := bastionRepo.GetDeviceExtAttr(context.Background(), uid)
		if gErr != nil || ext.SSHCredentialID == nil || *ext.SSHCredentialID != syncedCred.ID {
			t.Fatalf("device %s binding = (%+v, %v), want credID=%d", uid, ext, gErr, syncedCred.ID)
		}
	}
	manualExt, err := bastionRepo.GetDeviceExtAttr(context.Background(), "DEV-MANUAL")
	if err != nil || manualExt.SSHCredentialID == nil || *manualExt.SSHCredentialID != manualID {
		t.Fatalf("DEV-MANUAL binding must stay manualID=%d, got %+v, err=%v", manualID, manualExt, err)
	}
}

func TestFullSync_CredentialSync_SkipWhenNoAESKeyDisabledOrFetchError(t *testing.T) {
	reg := loadTestOntology(t)
	aesKey := []byte("0123456789abcdef0123456789abcdef")

	baseDevice := []connector.Resource{{
		Kind: "Device", ID: "R1",
		Properties: map[string]any{
			"serial_number": "R1", "hostname": "R1", "vendor": "Huawei", "model": "NE40E", "status": "Up",
		},
	}}

	// 1. 未配置 32 字节 AES Key -> 平滑跳过，FullSync 正常完成
	t.Run("missing_aes_key", func(t *testing.T) {
		bastionRepo := repository.NewMemBastionRepository()
		registry := connector.NewConnectorRegistry()
		registry.Register(&mockCredConnector{
			mockConnector: &mockConnector{name: "c1", entityTypes: []string{"Device"}, resources: map[string][]connector.Resource{"Device": baseDevice}},
			creds:         []connector.DeviceCredentialRecord{{DeviceUID: "R1", ConnectorName: "c1", Username: "u", PlainSecret: "p"}},
		})
		svc := NewSyncService(registry, normalizer.NewNormalizer(reg), assembler.NewGraphAssembler(reg), &mockGraphDB{}, snapshot.NewGraphLock(), nopEventBus{}, nopEventBus{},
			WithBastionCredentialSync(bastionRepo, []byte("short-key")),
		)
		res, err := svc.FullSync(context.Background())
		if err != nil {
			t.Fatalf("FullSync error = %v", err)
		}
		if res.NodesCreated != 1 || res.CredentialsSynced != 0 {
			t.Fatalf("unexpected result: %+v", res)
		}
		creds, _ := bastionRepo.ListCredentials(context.Background())
		if len(creds) != 0 {
			t.Fatalf("expected 0 credentials without valid AES key, got %d", len(creds))
		}
	})

	// 2. 动态开关关闭 -> 跳过
	t.Run("disabled_by_func", func(t *testing.T) {
		bastionRepo := repository.NewMemBastionRepository()
		registry := connector.NewConnectorRegistry()
		registry.Register(&mockCredConnector{
			mockConnector: &mockConnector{name: "c1", entityTypes: []string{"Device"}, resources: map[string][]connector.Resource{"Device": baseDevice}},
			creds:         []connector.DeviceCredentialRecord{{DeviceUID: "R1", ConnectorName: "c1", Username: "u", PlainSecret: "p"}},
		})
		svc := NewSyncService(registry, normalizer.NewNormalizer(reg), assembler.NewGraphAssembler(reg), &mockGraphDB{}, snapshot.NewGraphLock(), nopEventBus{}, nopEventBus{},
			WithBastionCredentialSync(bastionRepo, aesKey),
			WithCredentialSyncFunc(func() bool { return false }),
		)
		res, err := svc.FullSync(context.Background())
		if err != nil || res.CredentialsSynced != 0 {
			t.Fatalf("unexpected result=(%+v, %v)", res, err)
		}
	})

	// 3. 连接器拉取凭据失败 -> 降级 Warning，绝不阻断 FullSync
	t.Run("fetch_error_non_blocking", func(t *testing.T) {
		bastionRepo := repository.NewMemBastionRepository()
		registry := connector.NewConnectorRegistry()
		registry.Register(&mockCredConnector{
			mockConnector: &mockConnector{name: "c-err", entityTypes: []string{"Device"}, resources: map[string][]connector.Resource{"Device": baseDevice}},
			fetchErr:      errors.New("controller credential endpoint timeout"),
		})
		svc := NewSyncService(registry, normalizer.NewNormalizer(reg), assembler.NewGraphAssembler(reg), &mockGraphDB{}, snapshot.NewGraphLock(), nopEventBus{}, nopEventBus{},
			WithBastionCredentialSync(bastionRepo, aesKey),
		)
		res, err := svc.FullSync(context.Background())
		if err != nil {
			t.Fatalf("FullSync must not fail on credential fetch error: %v", err)
		}
		foundWarn := false
		for _, w := range res.Warnings {
			if w.Type == "credential_sync_error" {
				foundWarn = true
			}
		}
		if !foundWarn {
			t.Fatalf("expected credential_sync_error warning, got %+v", res.Warnings)
		}
	})
}
