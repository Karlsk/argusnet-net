package service

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gitlab.com/pml/network-digital-twin/internal/config"
	"gitlab.com/pml/network-digital-twin/internal/connector"
	"gitlab.com/pml/network-digital-twin/internal/provider"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

func TestSchedulerSettingsRoundTrip(t *testing.T) {
	ctx := t.Context()
	repo := repository.NewMemConfigRepository()
	s := NewSyncScheduler(nil)
	defer s.Stop()
	m := NewConfigManager(repo, nil, nil, "", config.Config{})
	m.SetScheduler(s)
	require.NoError(t, m.LoadAndApply(ctx))
	cfg := m.Get()
	cfg.SyncEnabled = true
	cfg.SyncInterval = time.Hour * 3
	cfg.RCAStrategy = ""
	cfg.RCATriggerSeverity = ""
	cfg.RCAMaxConcurrentTasks = 0
	cfg.RCATimeoutSeconds = 0
	require.NoError(t, m.SaveAndApply(ctx, cfg))
	require.NoError(t, m.LoadAndApply(ctx))
	require.Equal(t, "sop", m.Get().RCAStrategy)
	require.Equal(t, cfg.SyncInterval, s.period)
	require.Error(t, json.Unmarshal([]byte(`{"sync_interval":"bad"}`), &cfg))
	require.NoError(t, repo.Set(ctx, "system.all", []byte("[]")))
	require.Error(t, m.LoadAndApply(ctx))
}
func TestConnectorHotReload(t *testing.T) {
	ctx := t.Context()
	repo := repository.NewMemConnectorRepository()
	reg := connector.NewConnectorRegistry()
	f := connector.NewConnectorFactory()
	f.RegisterBuilder("mock", func(name string, _ map[string]any, types []string) (connector.Connector, error) {
		return &mockConnector{name: name, entityTypes: types}, nil
	})
	s := NewConnectorService(repo, reg, f)
	cfg, types := []byte("{}"), []byte(`["Device"]`)
	require.Error(t, s.ToggleStatus(ctx, "missing", true))
	require.Error(t, s.UpdateConfig(ctx, "missing", cfg, types, 0))
	for _, kind := range []string{"mock", "unknown"} {
		require.NoError(t, repo.Upsert(ctx, repository.ConnectorConfigRecord{Name: kind, Type: kind}))
		for _, pair := range [][2][]byte{{types, types}, {cfg, cfg}, {cfg, types}} {
			bad := kind == "unknown" || string(pair[0]) != "{}" || string(pair[1]) == "{}"
			for _, err := range []error{s.UpdateConfig(ctx, kind, pair[0], pair[1], 1), s.ToggleStatus(ctx, kind, true), s.TestConnection(ctx, kind, kind, pair[0], pair[1])} {
				require.Equal(t, bad, err != nil, "%v", err)
			}
		}
		require.NoError(t, s.ToggleStatus(ctx, kind, false))
	}
	list, err := s.List(ctx)
	require.NoError(t, err)
	require.Len(t, list, 2)
	require.Equal(t, "disabled", list[0].Status)
}
func TestProviderReload(t *testing.T) {
	ctx := t.Context()
	repo := repository.NewMemProviderRepository()
	m := NewProviderManager(repo, nil, nil)
	defer m.StopAll()
	p := &provider.DataProvider{ID: "test", ProviderType: provider.ProviderTypeInfluxDB, Enabled: true}
	require.NoError(t, repo.Create(ctx, p))
	require.NoError(t, m.Start(ctx))
	require.NoError(t, m.ReloadProvider(ctx, p.ID))
	require.Error(t, m.ReloadProvider(ctx, "missing"))
	require.Equal(t, []string{"a", "b"}, splitBrokers("a, , b"))
}

// TestProviderReloadBeforeStart 钉住管理器尚未启动时的重载不 panic 也不拉起 Worker：
// 此时没有可供 Worker 挂靠的生命周期上下文。
func TestProviderReloadBeforeStart(t *testing.T) {
	ctx := t.Context()
	repo := repository.NewMemProviderRepository()
	m := NewProviderManager(repo, nil, nil)
	p := &provider.DataProvider{ID: "early", ProviderType: provider.ProviderTypeKafka, Enabled: true, Config: []byte("{}")}
	require.NoError(t, repo.Create(ctx, p))

	require.NotPanics(t, func() { require.NoError(t, m.ReloadProvider(ctx, p.ID)) })
	require.Empty(t, m.workers)
}
