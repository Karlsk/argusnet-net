//go:build integration

// Kafka 数据源集成测试（需 Docker 环境，通过 -tags=integration 触发）。
// 用真实 Kafka 验证位移规则：落库失败的消息不提交位移，重新投递后落库、状态写回 HEALTHY。
package service

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IBM/sarama"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go/modules/kafka"

	"gitlab.com/pml/network-digital-twin/internal/alert"
	"gitlab.com/pml/network-digital-twin/internal/events"
	"gitlab.com/pml/network-digital-twin/internal/provider"
	"gitlab.com/pml/network-digital-twin/internal/repository"
)

// setupServiceKafkaContainer 启动 Kafka 容器并返回 broker 地址与清理函数。
func setupServiceKafkaContainer(t *testing.T) (string, func()) {
	t.Helper()
	ctx := context.Background()
	container, err := kafka.Run(ctx, "confluentinc/confluent-local:7.6.1",
		kafka.WithClusterID("test-cluster"),
	)
	require.NoError(t, err)

	brokers, err := container.Brokers(ctx)
	require.NoError(t, err)

	// 等待 Kafka 就绪
	require.Eventually(t, func() bool {
		cfg := sarama.NewConfig()
		client, err := sarama.NewClient(brokers, cfg)
		if err != nil {
			return false
		}
		client.Close()
		return true
	}, 60*time.Second, 2*time.Second, "kafka not ready")

	return brokers[0], func() {
		_ = container.Terminate(ctx)
	}
}

// flakyAlertRepo 让第一次批量落库失败，之后恢复；其余沿用内存仓储。
type flakyAlertRepo struct {
	repository.AlertRepository
	failFirst  atomic.Bool
	alertSaves atomic.Int32 // 落库尝试次数，成败都计
}

func (r *flakyAlertRepo) SaveAlertsBatch(ctx context.Context, list []*alert.NormalizedAlert) error {
	r.alertSaves.Add(1)
	if r.failFirst.Swap(false) {
		return errors.New("storage is unavailable")
	}
	return r.AlertRepository.SaveAlertsBatch(ctx, list)
}

// TestProviderKafka_RedeliveryPersistsFailedAlert 验证落库失败的消息不提交位移：
// 同一个 Worker 在退避后重新拉起消费，消息重新投递并落库，状态写回 HEALTHY。
func TestProviderKafka_RedeliveryPersistsFailedAlert(t *testing.T) {
	broker, cleanup := setupServiceKafkaContainer(t)
	defer cleanup()

	ctx := t.Context()
	topic := "twin-alerts-it"

	// 生产一条告警消息；此时消费组还不存在，消息留在主题里等消费
	cfg, err := events.NewSaramaConfig("", "")
	require.NoError(t, err)
	cfg.Producer.Return.Successes = true
	producer, err := sarama.NewSyncProducer([]string{broker}, cfg)
	require.NoError(t, err)
	_, _, err = producer.SendMessage(&sarama.ProducerMessage{
		Topic: topic,
		Value: sarama.ByteEncoder(`[{"source":"controller","name":"LinkDown","entity_name":"PE","severity":"critical"}]`),
	})
	require.NoError(t, err)
	require.NoError(t, producer.Close())

	// 数据源 Worker：第一次落库失败
	alerts := &flakyAlertRepo{AlertRepository: repository.NewMemAlertRepository()}
	alerts.failFirst.Store(true)
	providers := repository.NewMemProviderRepository()
	kCfg := provider.KafkaConfig{Brokers: broker, Topic: topic, GroupID: "it-group"}
	cfgBytes, err := json.Marshal(kCfg)
	require.NoError(t, err)
	p := provider.DataProvider{
		ID:           "it-kafka",
		Name:         "it kafka source",
		ProviderType: provider.ProviderTypeKafka,
		Category:     provider.CategoryAlert,
		Config:       cfgBytes,
	}
	require.NoError(t, providers.Create(ctx, &p))
	m := NewProviderManager(providers, NewAlertService(nil, alerts), nil)

	workerCtx, cancelWorker := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		m.runKafkaWorker(workerCtx, p) // 默认 3 秒退避：落库失败后重新加入消费组重投
	}()
	t.Cleanup(cancelWorker)

	// 第一次尝试失败，退避后重新投递成功：恰好两次尝试、一条告警入库
	require.Eventually(t, func() bool { return alerts.alertSaves.Load() >= 2 },
		30*time.Second, 20*time.Millisecond, "the message must be delivered again after the failed save")
	stored, err := alerts.ListAlertsPaged(ctx, alert.AlertQueryParams{Page: 1, PageSize: 10})
	require.NoError(t, err)
	require.Len(t, stored.Items, 1)
	require.Equal(t, p.ID, stored.Items[0].ProviderID)

	saved, err := providers.GetByID(ctx, p.ID)
	require.NoError(t, err)
	require.Equal(t, "HEALTHY", saved.Status, "the status must recover after the redelivery succeeded")

	cancelWorker()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the worker did not stop after its context ended")
	}
}
