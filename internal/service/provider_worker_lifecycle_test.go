package service

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gitlab.com/pml/network-digital-twin/internal/provider"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

// 本文件钉住数据源 Worker 的登记与生命周期归属：
//  1. Start 只为启用的 Kafka 数据源登记 Worker，StopAll 取消登记的每个 Worker、清空登记且可以重复调用；
//  2. ReloadProvider 拉起的 Worker 归管理器的生命周期上下文，不随触发重载的请求结束。

// invalidKafkaConfig 是解析不了的 Kafka 配置：Worker 启动后立刻以 ERROR 退出，不连接任何 broker。
const invalidKafkaConfig = `{`

// registeredWorkers 返回管理器当前登记的 Worker 对应的数据源 ID，按字典序。
func registeredWorkers(m *ProviderManager) []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ids := make([]string, 0, len(m.workers))
	for id := range m.workers {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// managerLifecycleErr 返回管理器生命周期上下文已有的取消或超时错误，没有时为 nil。
func managerLifecycleErr(m *ProviderManager) error {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.parentCtx.Err()
}

// requireProviderStatus 等数据源状态变成 want。
func requireProviderStatus(t *testing.T, repo repository.ProviderRepository, id, want string) {
	t.Helper()
	require.Eventually(t, func() bool {
		saved, err := repo.GetByID(t.Context(), id)
		return err == nil && saved != nil && saved.Status == want
	}, 5*time.Second, 10*time.Millisecond, "provider %s must become %s", id, want)
}

// TestProviderManager_StartRegistersWorkersAndStopAllClears 钉住 Start 与 StopAll：
// 只有启用的 Kafka 数据源会登记 Worker；Worker 的生命周期挂在 Start 的上下文上，
// 它退出原因的状态写入继承 Start 上下文的取值；StopAll 取消登记的每个 Worker、结束生命周期上下文并清空登记，重复调用不出错。
func TestProviderManager_StartRegistersWorkersAndStopAllClears(t *testing.T) {
	repo := ctxAwareProviderRepo{ProviderRepository: repository.NewMemProviderRepository(), writeLog: newWriteLog()}
	providers := []provider.DataProvider{
		{ID: "kafka-enabled", ProviderType: provider.ProviderTypeKafka, Enabled: true, Config: []byte(invalidKafkaConfig)},
		{ID: "kafka-disabled", ProviderType: provider.ProviderTypeKafka, Enabled: false, Config: []byte(invalidKafkaConfig)},
		{ID: "influx-on-demand", ProviderType: provider.ProviderTypeInfluxDB, Enabled: true},
	}
	for i := range providers {
		require.NoError(t, repo.Create(t.Context(), &providers[i]))
	}

	mgr := NewProviderManager(repo, nil, nil)
	startCtx, cancelStart := context.WithCancel(traceCtx(t.Context(), "trace-start"))
	defer cancelStart()
	require.NoError(t, mgr.Start(startCtx))
	require.NoError(t, managerLifecycleErr(mgr))

	assert.Equal(t, []string{"kafka-enabled"}, registeredWorkers(mgr))
	requireProviderStatus(t, repo, "kafka-enabled", "ERROR")
	writes := drainWrites(repo.writeLog)
	assert.Len(t, writes, 1, "only the worker of the enabled Kafka provider writes its status")
	requireLiveWrites(t, writes)
	requireInheritedWrites(t, writes, "trace-start")

	// 上面这个 Worker 已经自己退出了。StopAll 会不会取消还在运行的 Worker，要靠一个留在登记表里的探针来钉：
	// Start 起的 Worker 挂在 Start 的上下文上，只结束管理器的生命周期上下文并不会连带取消它们。
	probeCtx, cancelProbe := context.WithCancel(startCtx)
	defer cancelProbe()
	mgr.mu.Lock()
	mgr.workers["probe-still-running"] = cancelProbe
	mgr.mu.Unlock()
	require.NoError(t, probeCtx.Err(), "probe worker must still be running before StopAll")

	mgr.StopAll()
	mgr.StopAll() // 重复调用不出错
	assert.ErrorIs(t, probeCtx.Err(), context.Canceled, "StopAll must cancel workers that are still running")
	assert.Empty(t, registeredWorkers(mgr))
	assert.ErrorIs(t, managerLifecycleErr(mgr), context.Canceled, "StopAll must end the manager's lifecycle context")
}

// TestProviderManager_ReloadProviderWorkerOutlivesRequest 钉住热重载拉起的 Worker 的归属：
// Worker 要活过触发重载的请求，挂在管理器的生命周期上下文上——请求已经结束也不影响它，
// 它的状态写入继承 Start 上下文的取值，而不是请求的。
func TestProviderManager_ReloadProviderWorkerOutlivesRequest(t *testing.T) {
	repo := ctxAwareProviderRepo{ProviderRepository: repository.NewMemProviderRepository(), writeLog: newWriteLog()}
	p := provider.DataProvider{ID: "reloaded", ProviderType: provider.ProviderTypeKafka, Enabled: false, Config: []byte(invalidKafkaConfig)}
	require.NoError(t, repo.Create(t.Context(), &p))

	mgr := NewProviderManager(repo, nil, nil)
	startCtx, cancelStart := context.WithCancel(traceCtx(t.Context(), "trace-start"))
	defer cancelStart()
	require.NoError(t, mgr.Start(startCtx)) // 数据源此时未启用，没有 Worker
	require.Empty(t, registeredWorkers(mgr))

	// 运维启用了数据源后请求重载；请求一发出客户端就断开
	p.Enabled = true
	require.NoError(t, repo.Update(t.Context(), &p))
	reqCtx, cancelReq := context.WithCancel(traceCtx(t.Context(), "trace-request"))
	cancelReq()
	require.NoError(t, mgr.ReloadProvider(reqCtx, p.ID))

	assert.Equal(t, []string{"reloaded"}, registeredWorkers(mgr))
	requireProviderStatus(t, repo, p.ID, "ERROR")
	writes := drainWrites(repo.writeLog)
	require.Len(t, writes, 1)
	requireLiveWrites(t, writes)
	requireInheritedWrites(t, writes, "trace-start")
	assert.NotEqual(t, "trace-request", writes[0].trace, "the worker must not belong to the request that triggered the reload")

	// 再次重载：先停旧 Worker 再拉起新的，登记始终只有这一条
	require.NoError(t, mgr.ReloadProvider(t.Context(), p.ID))
	assert.Equal(t, []string{"reloaded"}, registeredWorkers(mgr))

	mgr.StopAll()
	assert.Empty(t, registeredWorkers(mgr))
}
