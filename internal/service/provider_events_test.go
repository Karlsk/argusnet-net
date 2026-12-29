package service

import (
	"context"
	"testing"
	"time"

	"github.com/IBM/sarama"
	"github.com/stretchr/testify/require"
	"gitlab.com/pml/network-digital-twin/internal/alert"
	"gitlab.com/pml/network-digital-twin/internal/provider"
	"gitlab.com/pml/network-digital-twin/internal/repository"
	"gitlab.com/pml/network-digital-twin/internal/snapshot"
)

type eventSession struct {
	sarama.ConsumerGroupSession
	marked  int
	offsets []int64
}

func (s *eventSession) Claims() map[string][]int32 { return map[string][]int32{"events": {0, 1}} }
func (s *eventSession) ResetOffset(_ string, _ int32, v int64, _ string) {
	s.offsets = append(s.offsets, v)
}
func (s *eventSession) MarkMessage(*sarama.ConsumerMessage, string) { s.marked++ }
func (s *eventSession) Context() context.Context                    { return context.Background() }

type eventClaim struct{ sarama.ConsumerGroupClaim }

func (eventClaim) Messages() <-chan *sarama.ConsumerMessage {
	ch := make(chan *sarama.ConsumerMessage, 3)
	for _, data := range []string{"{", `{"action":"update"}`, `[{"source":"controller","name":"LinkDown","entity_name":"PE","severity":"critical"}]`} {
		ch <- &sarama.ConsumerMessage{Value: []byte(data)}
	}
	close(ch)
	return ch
}

// TestProviderConsumerOffsets 验证位移重置与提交：initial offset 为 latest 时，Setup 把消费组重置到最新；
// 三条消息（解析不了的、没有动作的、能处理的）在两个类别下都能提交位移，两个类别各提交三条。
func TestProviderConsumerOffsets(t *testing.T) {
	ctx := t.Context()
	repo := repository.NewMemProviderRepository()
	p := provider.DataProvider{ID: "events", ProviderType: provider.ProviderTypeKafka}
	require.NoError(t, repo.Create(ctx, &p))
	m := NewProviderManager(repo, NewAlertService(nil, repository.NewMemAlertRepository()), newKafkaSyncService(t, &mockGraphDB{}, snapshot.NewGraphLock()))
	for _, cfg := range []string{"{", "{}"} {
		p.Config = []byte(cfg)
		m.runKafkaWorker(ctx, p)
		saved, err := repo.GetByID(ctx, p.ID)
		require.NoError(t, err)
		require.Equal(t, "ERROR", saved.Status)
	}
	h := &providerKafkaHandler{manager: m, provider: p, resetToLatest: true}
	s := &eventSession{}
	for _, category := range []provider.ProviderCategory{provider.CategoryTopology, provider.CategoryAlert} {
		h.provider.Category = category
		require.NoError(t, h.Setup(s))
		require.NoError(t, h.ConsumeClaim(s, eventClaim{}))
		require.NoError(t, h.Cleanup(s))
	}
	require.Equal(t, []int64{sarama.OffsetNewest, sarama.OffsetNewest}, s.offsets)
	require.Equal(t, 6, s.marked)
}
func TestAlertVisibility(t *testing.T) {
	ctx := t.Context()
	s := NewAlertService(nil, repository.NewMemAlertRepository())
	require.NoError(t, s.InitFromRepo(ctx))
	require.NoError(t, s.UpdateConfig(ctx, s.GetConfig(ctx)))
	s.SetIncidentHook(func(context.Context, *alert.Incident) {})
	inc, err := s.IngestAlerts(ctx, []alert.RawAlert{{Name: "LinkDown", Source: "controller", StartedAt: time.Now(), Severity: alert.SeverityCritical, EntityName: "pe1", Labels: map[string]string{"device": "pe1"}}})
	require.NoError(t, err)
	require.Len(t, inc, 1)
	list, err := s.ListAlerts(ctx, 10, "", "", "")
	require.NoError(t, err)
	require.Len(t, list, 1)
	id := list[0].ID
	require.Error(t, s.DismissAlert(ctx, "absent", "op"))
	require.Error(t, s.RestoreAlert(ctx, "absent"))
	require.NoError(t, s.DismissAlert(ctx, id, "op"))
	require.NoError(t, s.RestoreAlert(ctx, id))
	for _, ids := range [][]string{nil, {id}} {
		n, err := s.BatchDismissAlerts(ctx, ids, "op")
		require.NoError(t, err)
		require.Equal(t, len(ids), n)
		n, err = s.BatchRestoreAlerts(ctx, ids)
		require.NoError(t, err)
		require.Equal(t, len(ids), n)
	}
	_, err = s.GetIncidentStats(ctx)
	require.NoError(t, err)
	require.NoError(t, s.DeleteIncident(ctx, inc[0].ID))
}
